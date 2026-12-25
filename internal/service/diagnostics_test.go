package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"d2rradar/internal/reader"
)

type pidStep struct {
	pid   uint32
	err   error
	delay time.Duration
}

type scriptedPIDSnapshotter struct {
	mu     sync.Mutex
	steps  []pidStep
	idx    int
	curPID uint32
	closes int
}

func (s *scriptedPIDSnapshotter) Snapshot(ctx context.Context, types []uint32, limit int) (reader.Snapshot, error) {
	s.mu.Lock()
	step := s.steps[s.idx%len(s.steps)]
	s.idx++
	s.mu.Unlock()

	if step.delay > 0 {
		timer := time.NewTimer(step.delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return reader.Snapshot{}, ctx.Err()
		case <-timer.C:
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if step.err != nil {
		return reader.Snapshot{}, step.err
	}
	s.curPID = step.pid
	return reader.Snapshot{SnapshotID: uint64(s.idx)}, nil
}

func (s *scriptedPIDSnapshotter) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closes++
	s.curPID = 0
	return nil
}

func (s *scriptedPIDSnapshotter) ProcessID() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.curPID
}

func (s *scriptedPIDSnapshotter) closeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closes
}

func TestStatusJSONSafeDiagnosticsKeys(t *testing.T) {
	w := NewWorker(&fakeSnapshotter{behaviors: []fakeResult{{snap: reader.Snapshot{}}}}, time.Hour)
	defer w.Close()
	b, err := json.Marshal(w.Status())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"pollsTotal", "pollFailuresTotal", "reattachesTotal", "lastPollDurationMs"} {
		v, ok := m[key]
		if !ok || v != float64(0) {
			t.Fatalf("expected %s=0 in initial status JSON, got %v (keys=%v)", key, v, m)
		}
	}
	if _, ok := m["processId"]; ok {
		t.Fatalf("processId must be omitted when zero: %v", m)
	}
	for _, forbidden := range []string{"handle", "moduleHandle", "base", "moduleBase", "baseAddress"} {
		if _, ok := m[forbidden]; ok {
			t.Fatalf("forbidden key %s exposed in status JSON", forbidden)
		}
	}
}

func TestWorkerInitialAttachFailureCloseReattachAndChangedPID(t *testing.T) {
	s := &scriptedPIDSnapshotter{steps: []pidStep{
		{pid: 100, delay: 25 * time.Millisecond},
		{err: errors.New(`C:\secret\handle 0x123 failed`)},
		{pid: 100},
		{pid: 200},
		{pid: 200},
	}}
	w := NewWorker(s, time.Hour)
	defer w.Close()
	ctx := context.Background()

	w.poll(ctx)
	st := w.Status()
	if st.PollsTotal != 1 || st.PollFailuresTotal != 0 || st.ReattachesTotal != 0 {
		t.Fatalf("initial attach counters = %+v", st)
	}
	if st.ProcessID != 100 || !st.Attached || st.Stale {
		t.Fatalf("initial attach status = %+v", st)
	}
	if st.LastPollDurationMs < 10 {
		t.Fatalf("LastPollDurationMs = %d, want >=10 for 25ms poll", st.LastPollDurationMs)
	}
	b, _ := json.Marshal(st)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if m["processId"] != float64(100) {
		t.Fatalf("JSON processId = %v, want 100", m["processId"])
	}

	// Failure -> worker closes Snapshotter -> detached, processId omitted.
	w.poll(ctx)
	st = w.Status()
	if st.PollsTotal != 2 || st.PollFailuresTotal != 1 || st.ReattachesTotal != 0 {
		t.Fatalf("failure counters = %+v", st)
	}
	if st.Attached || !st.Stale || st.ProcessID != 0 || st.LastError != genericLastError {
		t.Fatalf("failure status = %+v", st)
	}
	if s.closeCount() < 1 {
		t.Fatalf("expected Close on poll failure, closes=%d", s.closeCount())
	}
	b, _ = json.Marshal(st)
	m = map[string]any{}
	_ = json.Unmarshal(b, &m)
	if _, ok := m["processId"]; ok {
		t.Fatalf("processId must be omitted when unattached: %v", m)
	}
	if strings.Contains(string(b), "0x123") || strings.Contains(string(b), "secret") {
		t.Fatalf("raw error leaked in status JSON: %s", b)
	}

	// Successful reattach after error->Close with same PID counts as reattach, not initial attach.
	w.poll(ctx)
	st = w.Status()
	if st.PollsTotal != 3 || st.PollFailuresTotal != 1 || st.ReattachesTotal != 1 {
		t.Fatalf("recovery reattach counters = %+v", st)
	}
	if st.ProcessID != 100 || !st.Attached || st.Stale || st.LastError != "" {
		t.Fatalf("recovery status = %+v", st)
	}

	// Changed PID while continuously attached is a genuine reattach.
	w.poll(ctx)
	st = w.Status()
	if st.PollsTotal != 4 || st.PollFailuresTotal != 1 || st.ReattachesTotal != 2 || st.ProcessID != 200 {
		t.Fatalf("changed PID status = %+v", st)
	}

	// Steady state does not inflate reattaches.
	w.poll(ctx)
	st = w.Status()
	if st.PollsTotal != 5 || st.PollFailuresTotal != 1 || st.ReattachesTotal != 2 || st.ProcessID != 200 {
		t.Fatalf("steady state status = %+v", st)
	}
}

func TestWorkerPIDOptionalInterfaceAndConcurrency(t *testing.T) {
	// Without ProcessID() support, processId stays 0/omitted but reattach tracking still works.
	f := &fakeSnapshotter{behaviors: []fakeResult{
		{snap: reader.Snapshot{SnapshotID: 1}},
		{err: errors.New("boom")},
		{snap: reader.Snapshot{SnapshotID: 2}},
	}}
	w := NewWorker(f, time.Hour)
	w.poll(context.Background())
	w.poll(context.Background())
	w.poll(context.Background())
	st := w.Status()
	if st.ProcessID != 0 || st.PollsTotal != 3 || st.PollFailuresTotal != 1 || st.ReattachesTotal != 1 {
		t.Fatalf("non-PID snapshotter status = %+v", st)
	}

	// Concurrent Status readers while polling with changing PIDs (race-detector check).
	s := &scriptedPIDSnapshotter{steps: []pidStep{{pid: 11}, {pid: 12}, {err: errors.New("x")}}}
	w2 := NewWorker(s, time.Hour)
	defer w2.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 60; i++ {
			w2.poll(context.Background())
		}
	}()
	for i := 0; i < 200; i++ {
		cur := w2.Status()
		_, _ = json.Marshal(cur)
		if cur.ProcessID != 0 && cur.ProcessID != 11 && cur.ProcessID != 12 {
			t.Fatalf("torn ProcessID read: %d", cur.ProcessID)
		}
	}
	<-done
	if st := w2.Status(); st.PollsTotal != 60 {
		t.Fatalf("PollsTotal = %d, want 60", st.PollsTotal)
	}
}
