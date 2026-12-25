package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"d2rradar/internal/reader"
	"d2rradar/internal/service"
)

type sessionFakeStore struct {
	*fakeStore
	sessions []reader.SessionSnapshot
}

func (s *sessionFakeStore) Sessions() []reader.SessionSnapshot { return s.sessions }

func sampleSessionSnapshots() []reader.SessionSnapshot {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	return []reader.SessionSnapshot{
		{
			ProcessID:   111,
			Build:       "3.4.95041",
			FileVersion: "3.4.95041",
			Primary:     true,
			Snapshot: reader.Snapshot{
				SnapshotID: 10,
				CapturedAt: now,
				Build:      "3.4.95041",
				Client:     reader.Client{InGame: true, Menus: map[string]bool{}},
				MainPlayer: &reader.Unit{
					UnitID: 1, Name: "Hero", Life: 400, MaxLife: 500,
					Stats: []reader.Stat{}, StatValues: map[string]int32{}, StateMasks: []uint32{}, StateIDs: []uint16{}, Skills: map[uint16]reader.Skill{}, SkillList: []reader.Skill{},
					UnitData: reader.UnitData{StateNames: map[uint16]string{}, StateList: []reader.StateInfo{}},
				},
				Units:    []reader.Unit{},
				Warnings: []string{},
			},
		},
		{
			ProcessID:   222,
			Build:       "3.4.95032",
			FileVersion: "3.4.95032",
			Primary:     false,
			Snapshot: reader.Snapshot{
				SnapshotID: 11,
				CapturedAt: now,
				Build:      "3.4.95032",
				Client:     reader.Client{InGame: false, Menus: map[string]bool{}},
				MainPlayer: nil,
				Units:      []reader.Unit{},
				Warnings:   []string{"quest read failed"},
			},
		},
	}
}

func TestSessionsEndpointUnavailable503(t *testing.T) {
	schemas := openAPIDoc()["components"].(map[string]any)["schemas"].(map[string]any)
	for _, store := range []service.Store{
		&fakeStore{st: service.Status{Attached: true}}, // Store without Sessions support.
		&sessionFakeStore{fakeStore: &fakeStore{st: service.Status{Attached: true}}},
		&sessionFakeStore{fakeStore: &fakeStore{st: service.Status{Attached: true}}, sessions: []reader.SessionSnapshot{}},
	} {
		srv := newTestServer(t, store)
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			rec := doReq(srv, method, "/api/v1/sessions", "127.0.0.1:8765")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s status = %d, want 503 (body=%s)", method, rec.Code, rec.Body.String())
			}
			if method == http.MethodHead {
				if rec.Body.Len() != 0 {
					t.Fatalf("HEAD body = %q, want empty", rec.Body.String())
				}
				continue
			}
			body := decodeMap(t, rec.Body.Bytes())
			errObj, _ := body["error"].(map[string]any)
			if errObj == nil || errObj["code"] != "sessions_unavailable" {
				t.Fatalf("503 error = %v, want code sessions_unavailable", body)
			}
			var decoded any
			_ = json.Unmarshal(rec.Body.Bytes(), &decoded)
			assertValueMatchesSchema(t, schemas, schemas["ErrorResponse"].(map[string]any), decoded, "ErrorResponse")
		}
	}
}

func TestSessionsEndpointSuccessETagStaleAndHead(t *testing.T) {
	st := service.Status{Attached: true, Stale: false}
	store := &sessionFakeStore{fakeStore: &fakeStore{st: st, snap: &reader.Snapshot{Build: "3.4.95041"}}, sessions: sampleSessionSnapshots()}
	srv := newTestServer(t, store)
	schemas := openAPIDoc()["components"].(map[string]any)["schemas"].(map[string]any)

	rec := doReq(srv, http.MethodGet, "/api/v1/sessions", "127.0.0.1:8765")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d body=%s", rec.Code, rec.Body.String())
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("missing ETag/Content-Type: %#v", rec.Header())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body) != 2 || body["stale"] != false {
		t.Fatalf("body keys/stale = %v", body)
	}
	sessions, ok := body["sessions"].([]any)
	if !ok || len(sessions) != 2 {
		t.Fatalf("sessions = %v", body["sessions"])
	}
	assertValueMatchesSchema(t, schemas, schemas["SessionsResponse"].(map[string]any), body, "SessionsResponse")

	notMod := httptestRequestWithHeader(srv, http.MethodGet, "/api/v1/sessions", "If-None-Match", etag)
	if notMod.Code != http.StatusNotModified || notMod.Body.Len() != 0 || notMod.Header().Get("ETag") != etag {
		t.Fatalf("conditional GET = %d body=%q headers=%v", notMod.Code, notMod.Body.String(), notMod.Header())
	}
	head := doReq(srv, http.MethodHead, "/api/v1/sessions", "127.0.0.1:8765")
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("ETag") != etag {
		t.Fatalf("HEAD = %d body=%q headers=%v", head.Code, head.Body.String(), head.Header())
	}

	store.st.Stale = true
	staleRec := doReq(srv, http.MethodGet, "/api/v1/sessions", "127.0.0.1:8765")
	staleBody := decodeMap(t, staleRec.Body.Bytes())
	if staleRec.Code != http.StatusOK || staleBody["stale"] != true || staleRec.Header().Get("ETag") == etag {
		t.Fatalf("stale response = %d body=%v etag=%s", staleRec.Code, staleBody["stale"], staleRec.Header().Get("ETag"))
	}

	post := doReq(srv, http.MethodPost, "/api/v1/sessions", "127.0.0.1:8765")
	if post.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", post.Code)
	}
}

func httptestRequestWithHeader(srv http.Handler, method, target, key, val string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Host = "127.0.0.1:8765"
	req.Header.Set(key, val)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func TestHealthLastErrorCodeOptionalAndSchemaValid(t *testing.T) {
	schemas := openAPIDoc()["components"].(map[string]any)["schemas"].(map[string]any)
	healthSchema := schemas["Health"].(map[string]any)

	srv := newTestServer(t, &fakeStore{st: service.Status{Attached: true, Stale: false, LastErrorCode: "no_main_player"}})
	rec := doReq(srv, http.MethodGet, "/health", "127.0.0.1:8765")
	m := decodeMap(t, rec.Body.Bytes())
	if m["lastErrorCode"] != "no_main_player" {
		t.Fatalf("health lastErrorCode = %v, want no_main_player", m["lastErrorCode"])
	}
	assertValueMatchesSchema(t, schemas, healthSchema, m, "Health")

	emptySrv := newTestServer(t, &fakeStore{st: service.Status{Attached: true, Stale: false}})
	m = decodeMap(t, doReq(emptySrv, http.MethodGet, "/health", "127.0.0.1:8765").Body.Bytes())
	if _, ok := m["lastErrorCode"]; ok {
		t.Fatalf("empty lastErrorCode must be omitted: %v", m)
	}
	assertValueMatchesSchema(t, schemas, healthSchema, m, "Health")
}
