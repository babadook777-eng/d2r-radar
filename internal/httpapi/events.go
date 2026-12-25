package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

// acquireSSE atomically reserves one concurrent SSE GET slot or reports the cap is full.
func (s *Server) acquireSSE() bool {
	for {
		cur := s.sseActive.Load()
		if cur >= s.sseMaxClients {
			return false
		}
		if s.sseActive.CompareAndSwap(cur, cur+1) {
			return true
		}
	}
}

// handleEvents streams stored snapshots from service.Store only. It never touches
// game memory and spawns no goroutines: one loop selects on request cancellation,
// server shutdown, store poll ticks, and heartbeat ticks.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	if _, ok := w.(http.Flusher); !ok {
		writeError(w, http.StatusInternalServerError, "stream_unsupported", "streaming is not supported")
		return
	}
	if !s.acquireSSE() {
		writeError(w, http.StatusTooManyRequests, "sse_client_limit", "concurrent SSE client limit reached")
		return
	}
	defer s.sseActive.Add(-1)

	// Each SSE write/flush gets its own bounded deadline instead of clearing the
	// connection write deadline forever.
	rc := http.NewResponseController(w)
	setDeadline := func() {
		_ = rc.SetWriteDeadline(time.Now().Add(s.sseWriteTimeout))
	}
	flush := func() error {
		setDeadline()
		return rc.Flush()
	}

	setDeadline()
	w.WriteHeader(http.StatusOK)
	if err := flush(); err != nil {
		return
	}

	poll := time.NewTicker(s.ssePoll)
	defer poll.Stop()
	hb := time.NewTicker(s.sseHeartbeat)
	defer hb.Stop()

	var lastID uint64
	haveLast := false
	emitChanged := func() error {
		snap := s.store.Snapshot()
		if snap == nil {
			return nil
		}
		if haveLast && snap.SnapshotID == lastID {
			return nil
		}
		st := s.store.Status()
		payload := snapshotResponse{
			SnapshotID: snap.SnapshotID,
			CapturedAt: snap.CapturedAt,
			Build:      snap.Build,
			Client:     snap.Client,
			MainPlayer: snap.MainPlayer,
			Units:      nonNilSlice(snap.Units),
			Warnings:   nonNilSlice(snap.Warnings),
			Stale:      st.Stale,
		}
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		frame := make([]byte, 0, len(data)+64)
		frame = append(frame, "event: snapshot\nid: "...)
		frame = strconv.AppendUint(frame, snap.SnapshotID, 10)
		frame = append(frame, "\ndata: "...)
		frame = append(frame, data...)
		frame = append(frame, '\n', '\n')
		setDeadline()
		if _, err := w.Write(frame); err != nil {
			return err
		}
		if err := flush(); err != nil {
			return err
		}
		lastID = snap.SnapshotID
		haveLast = true
		return nil
	}

	// Immediate current snapshot event if one is already published.
	if err := emitChanged(); err != nil {
		return
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.sseDone:
			return
		case <-poll.C:
			if err := emitChanged(); err != nil {
				return
			}
		case <-hb.C:
			setDeadline()
			if _, err := w.Write([]byte(": heartbeat\n\n")); err != nil {
				return
			}
			if err := flush(); err != nil {
				return
			}
		}
	}
}
