package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"d2rradar/internal/reader"
	"d2rradar/internal/service"
)

func playerSampleSnapshot() *reader.Snapshot {
	snap := sampleSnapshot()
	snap.MainPlayer = &reader.Unit{
		UnitType: 0,
		UnitID:   99,
		Name:     "Hero",
		Area:     17,
		X:        100,
		Y:        200,
		IsMain:   true,
		Stats:    []reader.Stat{{ID: 7, Name: "level", Value: 42}},
		StatValues: map[string]int32{
			"level": 42,
		},
		Skills: map[uint16]reader.Skill{
			1: {ID: 1, Name: "bash", Level: 5},
		},
		SkillList: []reader.Skill{{ID: 1, Name: "bash", Level: 5}},
	}
	return snap
}

func TestPlayerEndpoints(t *testing.T) {
	// No snapshot -> 503 snapshot_unavailable on all three.
	emptySrv := newTestServer(t, &fakeStore{st: service.Status{Stale: true}})
	for _, path := range []string{"/api/v1/player", "/api/v1/player/stats", "/api/v1/player/skills"} {
		rec := doReq(emptySrv, "GET", path, "127.0.0.1:8765")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s empty status = %d, want 503", path, rec.Code)
		}
		if code := decodeMap(t, rec.Body.Bytes())["error"].(map[string]any)["code"]; code != "snapshot_unavailable" {
			t.Fatalf("%s error code = %v", path, code)
		}
	}

	// Snapshot exists without main player -> 404 player_not_found.
	noMain := sampleSnapshot()
	noMain.MainPlayer = nil
	noMainSrv := newTestServer(t, &fakeStore{st: service.Status{Attached: true}, snap: noMain})
	for _, path := range []string{"/api/v1/player", "/api/v1/player/stats", "/api/v1/player/skills"} {
		rec := doReq(noMainSrv, "GET", path, "127.0.0.1:8765")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s no-main status = %d, want 404", path, rec.Code)
		}
		if code := decodeMap(t, rec.Body.Bytes())["error"].(map[string]any)["code"]; code != "player_not_found" {
			t.Fatalf("%s error code = %v, want player_not_found", path, code)
		}
	}

	store := &fakeStore{st: service.Status{Attached: false, Stale: true}, snap: playerSampleSnapshot()}
	srv := newTestServer(t, store)

	rec := doReq(srv, "GET", "/api/v1/player", "127.0.0.1:8765")
	if rec.Code != http.StatusOK {
		t.Fatalf("/player status = %d body=%s", rec.Code, rec.Body.String())
	}
	m := decodeMap(t, rec.Body.Bytes())
	if m["stale"] != true || m["mainPlayer"].(map[string]any)["name"] != "Hero" || m["snapshotId"].(float64) != 42 {
		t.Fatalf("/player body = %v", m)
	}
	etag := rec.Header().Get("ETag")
	if !strings.HasPrefix(etag, `W/"`) {
		t.Fatalf("/player weak ETag missing: %q", etag)
	}

	rec = doReq(srv, "GET", "/api/v1/player/stats", "127.0.0.1:8765")
	if rec.Code != http.StatusOK {
		t.Fatalf("/player/stats status = %d", rec.Code)
	}
	m = decodeMap(t, rec.Body.Bytes())
	if m["stale"] != true || len(m["stats"].([]any)) != 1 || m["statValues"].(map[string]any)["level"].(float64) != 42 {
		t.Fatalf("/player/stats body = %v", m)
	}

	rec = doReq(srv, "GET", "/api/v1/player/skills", "127.0.0.1:8765")
	if rec.Code != http.StatusOK {
		t.Fatalf("/player/skills status = %d", rec.Code)
	}
	m = decodeMap(t, rec.Body.Bytes())
	if m["stale"] != true || m["skills"].(map[string]any)["1"].(map[string]any)["name"] != "bash" || len(m["skillList"].([]any)) != 1 {
		t.Fatalf("/player/skills body = %v", m)
	}

	// HEAD has same ETag and empty body.
	rec = doReq(srv, "HEAD", "/api/v1/player", "127.0.0.1:8765")
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("ETag") != etag {
		t.Fatalf("HEAD /player code=%d len=%d etag=%q", rec.Code, rec.Body.Len(), rec.Header().Get("ETag"))
	}

	// If-None-Match 304 with weak and strong comparison.
	for _, inm := range []string{etag, strings.TrimPrefix(etag, "W/"), `"other", ` + etag, "*"} {
		reqTarget := "/api/v1/player"
		r := httptest.NewRequest("GET", reqTarget, nil)
		r.Host = "127.0.0.1:8765"
		r.Header.Set("If-None-Match", inm)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
			t.Fatalf("If-None-Match %q status=%d len=%d, want 304 empty", inm, w.Code, w.Body.Len())
		}
		if w.Header().Get("ETag") == "" {
			t.Fatalf("304 missing ETag")
		}
	}
}

func TestDynamicEndpointETagsVaryByRepresentation(t *testing.T) {
	srv := newTestServer(t, &fakeStore{st: service.Status{Attached: true}, snap: playerSampleSnapshot()})
	paths := []string{"/api/v1/player", "/api/v1/player/stats", "/api/v1/player/skills"}
	etags := map[string]bool{}
	for _, p := range paths {
		rec := doReq(srv, "GET", p, "127.0.0.1:8765")
		e := rec.Header().Get("ETag")
		if e == "" || etags[e] {
			t.Fatalf("missing or duplicate ETag %q for %s", e, p)
		}
		etags[e] = true
	}
}
