package httpapi

import (
	"fmt"
	"net/http"
	"sort"
	"time"
)

// Note: this package intentionally never imports internal/reader or winmem.
// Snapshot DTOs are read via service.Store and serialized with their JSON tags.

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	st := s.store.Status()
	healthy := st.Attached && !st.Stale
	state := "degraded"
	var lastErr any
	if st.LastError != "" {
		// Never expose raw store/worker error strings; fixed non-sensitive text only.
		lastErr = "game data unavailable"
	}
	if healthy {
		state = "ok"
	}
	resp := map[string]any{
		"status":      state,
		"build":       s.profile.Build,
		"fileVersion": s.profile.FileVersion,
		"attached":    st.Attached,
		"lastSuccess": st.LastSuccess,
		"stale":       st.Stale,
		"lastError":   lastErr,
	}
	if s.build != "" {
		resp["serviceVersion"] = s.build
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleProfile(w http.ResponseWriter) {
	p := s.profile
	// Sanitized build identity only — no runtime offsets or pointer values here.
	resp := struct {
		SchemaVersion int    `json:"schemaVersion"`
		Kind          string `json:"kind"`
		Build         int    `json:"build"`
		FileVersion   string `json:"fileVersion"`
		ProcessName   string `json:"processName"`
		ModuleName    string `json:"moduleName"`
		SizeOfImage   string `json:"sizeOfImage"`
	}{
		SchemaVersion: p.SchemaVersion,
		Kind:          p.Kind,
		Build:         p.Build,
		FileVersion:   p.FileVersion,
		ProcessName:   p.ProcessName,
		ModuleName:    p.ModuleName,
		SizeOfImage:   fmt.Sprintf("0x%x", uint64(p.SizeOfImage)),
	}
	writeJSON(w, http.StatusOK, resp)
}

type snapshotResponse struct {
	SnapshotID uint64    `json:"snapshotId"`
	CapturedAt time.Time `json:"capturedAt"`
	Build      int       `json:"build"`
	Client     any       `json:"client"`
	MainPlayer any       `json:"mainPlayer"`
	Units      any       `json:"units"`
	Warnings   []string  `json:"warnings"`
	Stale      bool      `json:"stale"`
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	limit, err := parseLimit(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_limit", "limit must be an integer between 1 and 1024")
		return
	}
	types, err := parseTypes(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_types", "types must be a comma-separated list of unit types 0..5")
		return
	}
	snap := s.store.Snapshot()
	if snap == nil {
		writeError(w, http.StatusServiceUnavailable, "snapshot_unavailable", "no snapshot available yet")
		return
	}
	st := s.store.Status()
	// Filter on a freshly allocated slice so the published snapshot stays immutable.
	filtered := filterIndices(snap.Units, func(i int) bool {
		if types == nil {
			return true
		}
		return types[snap.Units[i].UnitType]
	})
	if len(filtered) > limit {
		filtered = filtered[:limit]
	}
	writeJSON(w, http.StatusOK, snapshotResponse{
		SnapshotID: snap.SnapshotID,
		CapturedAt: snap.CapturedAt,
		Build:      snap.Build,
		Client:     snap.Client,
		MainPlayer: snap.MainPlayer,
		Units:      filtered,
		Warnings:   snap.Warnings,
		Stale:      st.Stale,
	})
}

func (s *Server) handleUnits(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tvals, ok := q["type"]
	if !ok || len(tvals) != 1 {
		writeError(w, http.StatusBadRequest, "invalid_type", "exactly one type query parameter in 0..5 is required")
		return
	}
	typ, err := parseUnitType(tvals[0])
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_type", "type must be an integer in range 0..5")
		return
	}
	limit, err := parseLimit(q)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_limit", "limit must be an integer between 1 and 1024")
		return
	}
	snap := s.store.Snapshot()
	if snap == nil {
		writeError(w, http.StatusServiceUnavailable, "snapshot_unavailable", "no snapshot available yet")
		return
	}
	matched := filterIndices(snap.Units, func(i int) bool { return snap.Units[i].UnitType == typ })
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].UnitID != matched[j].UnitID {
			return matched[i].UnitID < matched[j].UnitID
		}
		if matched[i].X != matched[j].X {
			return matched[i].X < matched[j].X
		}
		if matched[i].Y != matched[j].Y {
			return matched[i].Y < matched[j].Y
		}
		return matched[i].Name < matched[j].Name
	})
	total := len(matched)
	if total > limit {
		matched = matched[:limit]
	}
	st := s.store.Status()
	writeJSON(w, http.StatusOK, struct {
		Type      uint32 `json:"type"`
		Count     int    `json:"count"`    // total matching before truncation
		Returned  int    `json:"returned"` // number of units in this response
		Limit     int    `json:"limit"`
		Truncated bool   `json:"truncated"`
		Stale     bool   `json:"stale"`
		Units     any    `json:"units"`
	}{
		Type:      typ,
		Count:     total,
		Returned:  len(matched),
		Limit:     limit,
		Truncated: total > len(matched),
		Stale:     st.Stale,
		Units:     matched,
	})
}

// filterIndices allocates a new slice of elements from in whose indices satisfy keep.
func filterIndices[T any](in []T, keep func(int) bool) []T {
	out := make([]T, 0, len(in))
	for i, v := range in {
		if keep(i) {
			out = append(out, v)
		}
	}
	return out
}

func (s *Server) handleOpenAPI(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, openAPIDoc())
}
