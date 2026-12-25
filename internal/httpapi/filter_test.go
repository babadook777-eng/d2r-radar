package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"d2rradar/internal/reader"
	"d2rradar/internal/service"
)

func newRequestWithHeader(target, key, val string) *http.Request {
	r := httptest.NewRequest("GET", target, nil)
	r.Host = "127.0.0.1:8765"
	r.Header.Set(key, val)
	return r
}

func serveReq(srv http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	return w
}

func filterFixtureSnapshot() *reader.Snapshot {
	snap := sampleSnapshot()
	snap.Units = []reader.Unit{
		{UnitType: 0, UnitID: 1, X: 10, Y: 20, Area: 5},                 // active player
		{UnitType: 0, UnitID: 2, X: 0, Y: 20, Area: 5},                  // placeholder player x==0
		{UnitType: 1, UnitID: 3, X: 10, Y: 20, Area: 0},                 // active monster, area unresolved
		{UnitType: 1, UnitID: 4, X: 10, Y: 20, Area: 5, IsCorpse: true}, // active monster corpse
		{UnitType: 2, UnitID: 5, X: 10, Y: 20, Area: 0, IsCorpse: true}, // object (area 0 irrelevant)
		{UnitType: 1, UnitID: 6, X: 0, Y: 20, Area: 5},                  // placeholder monster x==0
	}
	return snap
}

func unitIDsFromBody(t *testing.T, body []byte) []uint64 {
	t.Helper()
	m := decodeMap(t, body)
	var ids []uint64
	for _, u := range m["units"].([]any) {
		ids = append(ids, uint64(u.(map[string]any)["unitId"].(float64)))
	}
	return ids
}

func TestActiveOnlyAndCorpsesFiltering(t *testing.T) {
	snap := filterFixtureSnapshot()
	store := &fakeStore{st: service.Status{Attached: true}, snap: snap}
	srv := newTestServer(t, store)

	// Default preserves all records including placeholders and corpses.
	rec := doReq(srv, "GET", "/api/v1/snapshot", "127.0.0.1:8765")
	if got := unitIDsFromBody(t, rec.Body.Bytes()); len(got) != 6 {
		t.Fatalf("default snapshot ids = %v, want 6", got)
	}

	// activeOnly drops missing-coordinate placeholders, not monsters with unresolved area.
	rec = doReq(srv, "GET", "/api/v1/snapshot?activeOnly=true", "127.0.0.1:8765")
	got := unitIDsFromBody(t, rec.Body.Bytes())
	if len(got) != 4 || got[0] != 1 || got[1] != 3 || got[2] != 4 || got[3] != 5 {
		t.Fatalf("activeOnly=true snapshot ids = %v, want [1 3 4 5]", got)
	}

	// corpses=false drops ids 4 and 5; combined with activeOnly keeps 1 and 3.
	rec = doReq(srv, "GET", "/api/v1/snapshot?activeOnly=true&corpses=false", "127.0.0.1:8765")
	if got := unitIDsFromBody(t, rec.Body.Bytes()); len(got) != 2 || got[0] != 1 || got[1] != 3 {
		t.Fatalf("activeOnly+corpses=false snapshot ids = %v, want [1 3]", got)
	}

	// Units endpoint filters before count/limit.
	rec = doReq(srv, "GET", "/api/v1/units?type=1&activeOnly=true&corpses=false", "127.0.0.1:8765")
	m := decodeMap(t, rec.Body.Bytes())
	if rec.Code != http.StatusOK || m["count"].(float64) != 1 || len(m["units"].([]any)) != 1 || m["truncated"] != false {
		t.Fatalf("filtered units body = %v", m)
	}
	rec = doReq(srv, "GET", "/api/v1/units?type=1&activeOnly=true", "127.0.0.1:8765")
	m = decodeMap(t, rec.Body.Bytes())
	if m["count"].(float64) != 2 || m["units"].([]any)[0].(map[string]any)["unitId"].(float64) != 3 {
		t.Fatalf("activeOnly type=1 units body = %v", m)
	}

	// Stored snapshot order and contents unmutated.
	if len(store.snap.Units) != 6 || store.snap.Units[1].UnitID != 2 || !store.snap.Units[3].IsCorpse {
		t.Fatalf("stored snapshot mutated: %+v", store.snap.Units)
	}

	// Invalid booleans -> 400 with specific error codes.
	for _, tc := range []struct{ q, code string }{
		{"activeOnly=yes", "invalid_active_only"},
		{"activeOnly=", "invalid_active_only"},
		{"activeOnly=true&activeOnly=false", "invalid_active_only"},
		{"corpses=0", "invalid_corpses"},
		{"corpses=", "invalid_corpses"},
		{"corpses=false&corpses=true", "invalid_corpses"},
	} {
		for _, base := range []string{"/api/v1/snapshot?", "/api/v1/units?type=0&"} {
			rec := doReq(srv, "GET", base+tc.q, "127.0.0.1:8765")
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s%s status=%d want 400", base, tc.q, rec.Code)
			}
			if code := decodeMap(t, rec.Body.Bytes())["error"].(map[string]any)["code"]; code != tc.code {
				t.Fatalf("code=%v want %s", code, tc.code)
			}
		}
	}
}

func TestSnapshotAndUnitsWeakETags(t *testing.T) {
	st := service.Status{Attached: true}
	store := &fakeStore{st: st, snap: filterFixtureSnapshot()}
	srv := newTestServer(t, store)

	r1 := doReq(srv, "GET", "/api/v1/snapshot?corpses=false", "127.0.0.1:8765")
	r2 := doReq(srv, "GET", "/api/v1/snapshot", "127.0.0.1:8765")
	e1, e2 := r1.Header().Get("ETag"), r2.Header().Get("ETag")
	if e1 == "" || e2 == "" || e1 == e2 {
		t.Fatalf("expected distinct weak ETags per filtered representation: %q vs %q", e1, e2)
	}

	req := newRequestWithHeader("/api/v1/snapshot?corpses=false", "If-None-Match", e2)
	rec := serveReq(srv, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("cross-filter If-None-Match status=%d, want 200", rec.Code)
	}
	req = newRequestWithHeader("/api/v1/snapshot?corpses=false", "If-None-Match", e1)
	rec = serveReq(srv, req)
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("matching If-None-Match status=%d want 304", rec.Code)
	}

	// Stale transition changes ETag even with identical snapshot pointer.
	store.st = service.Status{Attached: false, Stale: true}
	rec = doReq(srv, "GET", "/api/v1/snapshot?corpses=false", "127.0.0.1:8765")
	if rec.Header().Get("ETag") == e1 || rec.Code != http.StatusOK {
		t.Fatalf("stale transition did not change ETag: %q vs %q", rec.Header().Get("ETag"), e1)
	}

	uRec := doReq(srv, "GET", "/api/v1/units?type=0&corpses=false", "127.0.0.1:8765")
	ue := uRec.Header().Get("ETag")
	if ue == "" {
		t.Fatal("units ETag missing")
	}
	ureq := newRequestWithHeader("/api/v1/units?type=0&corpses=false", "If-None-Match", ue)
	urec := serveReq(srv, ureq)
	if urec.Code != http.StatusNotModified || urec.Body.Len() != 0 {
		t.Fatalf("units If-None-Match status=%d want 304", urec.Code)
	}
}
