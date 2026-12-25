package httpapi

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"d2rradar/internal/service"
)

// Note: this package intentionally never imports internal/reader or winmem.
// Snapshot DTOs are read via service.Store and serialized with their JSON tags.

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	st := s.store.Status()
	b := s.activeBundle()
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
		"status":             state,
		"build":              b.profile.Build,
		"fileVersion":        b.profile.FileVersion,
		"attached":           st.Attached,
		"lastSuccess":        st.LastSuccess,
		"stale":              st.Stale,
		"lastError":          lastErr,
		"pollsTotal":         st.PollsTotal,
		"pollFailuresTotal":  st.PollFailuresTotal,
		"reattachesTotal":    st.ReattachesTotal,
		"lastPollDurationMs": st.LastPollDurationMs,
	}
	if st.ProcessID != 0 {
		resp["processId"] = st.ProcessID
	}
	if st.LastErrorCode != "" {
		resp["lastErrorCode"] = st.LastErrorCode
	}
	if s.build != "" {
		resp["serviceVersion"] = s.build
	}
	writeJSON(w, http.StatusOK, resp)
}

type snapshotResponse struct {
	SnapshotID uint64    `json:"snapshotId"`
	CapturedAt time.Time `json:"capturedAt"`
	Build      string    `json:"build"`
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
	activeOnly, err := parseBoolQuery(r.URL.Query(), "activeOnly", false)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_active_only", "activeOnly must be true or false")
		return
	}
	corpses, err := parseBoolQuery(r.URL.Query(), "corpses", true)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_corpses", "corpses must be true or false")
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
		u := snap.Units[i]
		if types != nil && !types[u.UnitType] {
			return false
		}
		if activeOnly && (u.UnitType == 0 || u.UnitType == 1) && (u.X == 0 || u.Y == 0 || (u.UnitType == 0 && u.Area == 0)) {
			return false
		}
		if !corpses && u.IsCorpse {
			return false
		}
		return true
	})
	if len(filtered) > limit {
		filtered = filtered[:limit]
	}
	writeJSONWithETag(w, r, http.StatusOK, snapshotResponse{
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

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	sp, ok := s.store.(service.SessionsProvider)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "sessions_unavailable", "per-process sessions are not supported by this store")
		return
	}
	sessions := sp.Sessions()
	if len(sessions) == 0 {
		writeError(w, http.StatusServiceUnavailable, "sessions_unavailable", "no session snapshots available yet")
		return
	}
	st := s.store.Status()
	writeJSONWithETag(w, r, http.StatusOK, struct {
		Sessions any  `json:"sessions"`
		Stale    bool `json:"stale"`
	}{Sessions: sessions, Stale: st.Stale})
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
	activeOnly, err := parseBoolQuery(q, "activeOnly", false)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_active_only", "activeOnly must be true or false")
		return
	}
	corpses, err := parseBoolQuery(q, "corpses", true)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_corpses", "corpses must be true or false")
		return
	}
	snap := s.store.Snapshot()
	if snap == nil {
		writeError(w, http.StatusServiceUnavailable, "snapshot_unavailable", "no snapshot available yet")
		return
	}
	matched := filterIndices(snap.Units, func(i int) bool {
		u := snap.Units[i]
		if u.UnitType != typ {
			return false
		}
		if activeOnly && (u.UnitType == 0 || u.UnitType == 1) && (u.X == 0 || u.Y == 0 || (u.UnitType == 0 && u.Area == 0)) {
			return false
		}
		if !corpses && u.IsCorpse {
			return false
		}
		return true
	})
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
	writeJSONWithETag(w, r, http.StatusOK, struct {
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

// nonNilSlice and nonNilMap keep collection DTO fields JSON arrays/objects rather than null.
func nonNilSlice[T any](in []T) []T {
	if in == nil {
		return []T{}
	}
	return in
}

func nonNilMap[K comparable, V any](in map[K]V) map[K]V {
	if in == nil {
		return map[K]V{}
	}
	return in
}

func (s *Server) handlePlayer(w http.ResponseWriter, r *http.Request) {
	snap := s.store.Snapshot()
	if snap == nil {
		writeError(w, http.StatusServiceUnavailable, "snapshot_unavailable", "no snapshot available yet")
		return
	}
	if snap.MainPlayer == nil {
		writeError(w, http.StatusNotFound, "player_not_found", "main player is not present in the stored snapshot")
		return
	}
	st := s.store.Status()
	writeJSONWithETag(w, r, http.StatusOK, struct {
		SnapshotID uint64    `json:"snapshotId"`
		CapturedAt time.Time `json:"capturedAt"`
		Stale      bool      `json:"stale"`
		MainPlayer any       `json:"mainPlayer"`
	}{snap.SnapshotID, snap.CapturedAt, st.Stale, snap.MainPlayer})
}

func (s *Server) handlePlayerStats(w http.ResponseWriter, r *http.Request) {
	snap := s.store.Snapshot()
	if snap == nil {
		writeError(w, http.StatusServiceUnavailable, "snapshot_unavailable", "no snapshot available yet")
		return
	}
	if snap.MainPlayer == nil {
		writeError(w, http.StatusNotFound, "player_not_found", "main player is not present in the stored snapshot")
		return
	}
	u := snap.MainPlayer
	st := s.store.Status()
	writeJSONWithETag(w, r, http.StatusOK, struct {
		SnapshotID uint64           `json:"snapshotId"`
		CapturedAt time.Time        `json:"capturedAt"`
		Stale      bool             `json:"stale"`
		Stats      any              `json:"stats"`
		StatValues map[string]int32 `json:"statValues"`
	}{snap.SnapshotID, snap.CapturedAt, st.Stale, nonNilSlice(u.Stats), nonNilMap(u.StatValues)})
}

func (s *Server) handlePlayerSkills(w http.ResponseWriter, r *http.Request) {
	snap := s.store.Snapshot()
	if snap == nil {
		writeError(w, http.StatusServiceUnavailable, "snapshot_unavailable", "no snapshot available yet")
		return
	}
	if snap.MainPlayer == nil {
		writeError(w, http.StatusNotFound, "player_not_found", "main player is not present in the stored snapshot")
		return
	}
	u := snap.MainPlayer
	st := s.store.Status()
	writeJSONWithETag(w, r, http.StatusOK, struct {
		SnapshotID uint64    `json:"snapshotId"`
		CapturedAt time.Time `json:"capturedAt"`
		Stale      bool      `json:"stale"`
		Skills     any       `json:"skills"`
		SkillList  any       `json:"skillList"`
	}{snap.SnapshotID, snap.CapturedAt, st.Stale, nonNilMap(u.Skills), nonNilSlice(u.SkillList)})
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

func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	b := s.activeBundle()
	w.Header().Set("ETag", b.profileETag)
	if ifNoneMatch(r.Header.Values("If-None-Match"), b.profileETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b.profileJSON)
}

// acceptsGzip parses Accept-Encoding for gzip or wildcard with nonzero q.
func acceptsGzip(values []string) bool {
	explicitSeen := false
	explicitQ := 0.0
	wildcardQ := 0.0
	wildcardSeen := false
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			fields := strings.Split(strings.TrimSpace(part), ";")
			name := strings.ToLower(strings.TrimSpace(fields[0]))
			if name != "gzip" && name != "*" {
				continue
			}
			q := 1.0
			for _, param := range fields[1:] {
				param = strings.TrimSpace(param)
				if strings.HasPrefix(strings.ToLower(param), "q=") {
					qv, err := strconv.ParseFloat(strings.TrimSpace(param[2:]), 64)
					if err != nil {
						q = 0
					} else {
						q = qv
					}
				}
			}
			if name == "gzip" {
				explicitSeen = true
				explicitQ = q
			} else {
				wildcardSeen = true
				wildcardQ = q
			}
		}
	}
	if explicitSeen {
		return explicitQ > 0
	}
	return wildcardSeen && wildcardQ > 0
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	b := s.activeBundle()
	w.Header().Set("Vary", "Accept-Encoding")
	w.Header().Set("ETag", b.catalogETag)
	gzipped := acceptsGzip(r.Header.Values("Accept-Encoding"))
	if ifNoneMatch(r.Header.Values("If-None-Match"), b.catalogETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	body := b.catalogJSON
	if gzipped {
		w.Header().Set("Content-Encoding", "gzip")
		body = b.catalogGzip
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (s *Server) handleOpenAPI(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, openAPIDoc())
}
