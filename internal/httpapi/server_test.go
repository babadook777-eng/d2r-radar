package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"d2rradar/internal/profile"
	"d2rradar/internal/reader"
	"d2rradar/internal/service"
)

type fakeStore struct {
	st   service.Status
	snap *reader.Snapshot
}

func (f *fakeStore) Status() service.Status     { return f.st }
func (f *fakeStore) Snapshot() *reader.Snapshot { return f.snap }

func testProfile(t *testing.T) *profile.Profile {
	t.Helper()
	p, err := profile.Load("../../profiles/3.4.95041.runtime.json")
	if err != nil {
		t.Fatalf("load profile: %v", err)
	}
	return p
}

func testCatalog(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../profiles/3.4.95041.catalog.json")
	if err != nil {
		t.Fatalf("read catalog: %v", err)
	}
	return b
}

func newTestServer(t *testing.T, store service.Store) *Server {
	t.Helper()
	if store == nil {
		store = &fakeStore{}
	}
	srv, err := New(Config{
		Profile:    testProfile(t),
		Catalog:    testCatalog(t),
		Store:      store,
		ListenAddr: "127.0.0.1:8765",
	})
	if err != nil {
		t.Fatalf("New server: %v", err)
	}
	return srv
}

func doReq(srv http.Handler, method, target, host string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if host != "" {
		req.Host = host
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func decodeMap(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("invalid JSON %q: %v", b, err)
	}
	return m
}

func TestDashboardAndDocsRoutes(t *testing.T) {
	srv := newTestServer(t, nil)
	for _, target := range []string{"/", "/app.js", "/styles.css", "/docs", "/docs.js", "/docs.css"} {
		rec := doReq(srv, http.MethodGet, target, "127.0.0.1:8765")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", target, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("GET %s lost security headers: %#v", target, rec.Header())
		}
		if rec.Body.Len() == 0 {
			t.Fatalf("GET %s returned an empty asset", target)
		}
	}
	if rec := doReq(srv, http.MethodHead, "/styles.css", "127.0.0.1:8765"); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD static asset status=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec := doReq(srv, http.MethodPost, "/", "127.0.0.1:8765"); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST dashboard status=%d", rec.Code)
	}
	if rec := doReq(srv, http.MethodGet, "/", "evil.example"); rec.Code != http.StatusForbidden {
		t.Fatalf("dashboard forbidden host status=%d", rec.Code)
	}
	if rec := doReq(srv, http.MethodGet, "/missing", "127.0.0.1:8765"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("unknown route changed: status=%d headers=%#v", rec.Code, rec.Header())
	}
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	p := testProfile(t)
	cat := testCatalog(t)
	if _, err := New(Config{Profile: nil, Catalog: cat, Store: &fakeStore{}, ListenAddr: "127.0.0.1:8765"}); err == nil {
		t.Fatal("expected nil profile error")
	}
	if _, err := New(Config{Profile: p, Catalog: []byte("not json"), Store: &fakeStore{}, ListenAddr: "127.0.0.1:8765"}); err == nil {
		t.Fatal("expected invalid catalog error")
	}
	if _, err := New(Config{Profile: p, Catalog: cat, Store: &fakeStore{}, ListenAddr: "0.0.0.0:8765"}); err == nil {
		t.Fatal("expected non-loopback listen rejection")
	}
}

func TestValidateListenAddr(t *testing.T) {
	for _, ok := range []string{"127.0.0.1:8765", "127.0.0.1:0", "[::1]:8765", "localhost:8765", "LOCALHOST:1234"} {
		if err := ValidateListenAddr(ok); err != nil {
			t.Errorf("ValidateListenAddr(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"", "0.0.0.0:8765", "[::]:8765", ":8765", "192.168.1.10:8765", "example.com:8765", "127.0.0.1", "localhost", "127.0.0.1:99999"} {
		if err := ValidateListenAddr(bad); err == nil {
			t.Errorf("ValidateListenAddr(%q) = nil, want error", bad)
		}
	}
	if ln, err := Listen("0.0.0.0:0"); err == nil {
		ln.Close()
		t.Fatal("Listen on 0.0.0.0 succeeded")
	}
	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen loopback: %v", err)
	}
	ln.Close()
}

func TestServerSafetyHeadersHostAndMethods(t *testing.T) {
	srv := newTestServer(t, &fakeStore{st: service.Status{Attached: true}})
	for _, target := range []string{"/health", "/api/v1/openapi.json", "/unknown"} {
		for _, method := range []string{"GET", "HEAD", "POST", "PUT", "DELETE", "OPTIONS", "PATCH"} {
			rec := doReq(srv, method, target, "127.0.0.1:8765")
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("%s %s Cache-Control = %q", method, target, got)
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("%s %s nosniff missing", method, target)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Errorf("CORS header set: %q", got)
			}
			if method != "GET" && method != "HEAD" {
				if rec.Code != http.StatusMethodNotAllowed {
					t.Errorf("%s %s status = %d, want 405", method, target, rec.Code)
				}
				if allow := rec.Header().Get("Allow"); !strings.Contains(allow, "GET") || !strings.Contains(allow, "HEAD") {
					t.Errorf("Allow = %q", allow)
				}
				m := decodeMap(t, rec.Body.Bytes())
				if _, ok := m["error"]; !ok {
					t.Errorf("error envelope missing: %v", m)
				}
			}
		}
	}

	// Host allowlist for ALL requests (including /health, 405, unknown).
	for _, badHost := range []string{"evil.example", "0.0.0.0:8765", "192.168.1.5:8765", "127.0.0.1:9999", "localhost:1"} {
		for _, method := range []string{"GET", "POST"} {
			rec := doReq(srv, method, "/health", badHost)
			if rec.Code != http.StatusForbidden {
				t.Errorf("host %q %s = %d, want 403", badHost, method, rec.Code)
			}
		}
	}
	for _, goodHost := range []string{"127.0.0.1:8765", "localhost:8765", "[::1]:8765", "LOCALHOST:8765", "127.0.0.2:8765"} {
		rec := doReq(srv, "GET", "/health", goodHost)
		if rec.Code != http.StatusOK {
			t.Errorf("good host %q = %d body=%s, want 200", goodHost, rec.Code, rec.Body.String())
		}
	}

	// HEAD must have zero body even on error and on success.
	for _, target := range []string{"/health", "/api/v1/snapshot"} {
		rec := doReq(srv, "HEAD", target, "127.0.0.1:8765")
		if rec.Body.Len() != 0 {
			t.Errorf("HEAD %s body not empty: %q", target, rec.Body.String())
		}
	}
}

func TestHealthAlways200Sanitized(t *testing.T) {
	p := newTestServer(t, &fakeStore{st: service.Status{Attached: false, Stale: true, LastError: `C:\secret\path handle=0x1234 failed`}})
	rec := doReq(p, "GET", "/health", "localhost:8765")
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, `C:\secret`) || strings.Contains(body, "0x1234") {
		t.Fatalf("health leaked raw error: %s", body)
	}
	m := decodeMap(t, rec.Body.Bytes())
	for _, k := range []string{"status", "build", "attached", "lastSuccess", "stale"} {
		if _, ok := m[k]; !ok {
			t.Errorf("health missing key %q: %v", k, m)
		}
	}
	if m["build"].(string) != "3.4.95041" {
		t.Errorf("build = %v", m["build"])
	}
	if m["stale"] != true || m["attached"] != false {
		t.Errorf("unexpected health stale/attached: %v", m)
	}

	okSrv := newTestServer(t, &fakeStore{st: service.Status{Attached: true, Stale: false}})
	rec = doReq(okSrv, "GET", "/health", "localhost:8765")
	m = decodeMap(t, rec.Body.Bytes())
	if m["stale"] != false || m["attached"] != true || m["status"] != "ok" {
		t.Errorf("healthy body = %v", m)
	}
}

func TestHealthDiagnostics(t *testing.T) {
	srv := newTestServer(t, &fakeStore{st: service.Status{
		Attached: true, ProcessID: 16672, PollsTotal: 20, PollFailuresTotal: 2,
		ReattachesTotal: 1, LastPollDurationMs: 7,
	}})
	rec := doReq(srv, http.MethodGet, "/health", "127.0.0.1:8765")
	m := decodeMap(t, rec.Body.Bytes())
	for key, want := range map[string]float64{
		"processId": 16672, "pollsTotal": 20, "pollFailuresTotal": 2,
		"reattachesTotal": 1, "lastPollDurationMs": 7,
	} {
		if got := m[key]; got != want {
			t.Errorf("health %s=%v, want %v (body=%v)", key, got, want, m)
		}
	}
}

func TestProfileAndCatalog(t *testing.T) {
	srv := newTestServer(t, nil)
	rec := doReq(srv, "GET", "/api/v1/profile", "127.0.0.1:8765")
	if rec.Code != http.StatusOK {
		t.Fatalf("profile status %d", rec.Code)
	}
	body := rec.Body.String()
	m := decodeMap(t, rec.Body.Bytes())
	if m["build"].(string) != "3.4.95041" || m["fileVersion"] != "3.4.95041" {
		t.Errorf("profile identity = %v", m)
	}
	if strings.Contains(body, "UnitTable") || strings.Contains(body, "rva") {
		t.Errorf("profile endpoint leaked offsets/globals: %s", body[:200])
	}

	rec = doReq(srv, "GET", "/api/v1/catalog", "127.0.0.1:8765")
	if rec.Code != http.StatusOK || !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("catalog status=%d valid=%v", rec.Code, json.Valid(rec.Body.Bytes()))
	}
	cm := decodeMap(t, rec.Body.Bytes())
	if cm["kind"] != "d2rradar.offsetProfile" {
		t.Errorf("catalog kind = %v", cm["kind"])
	}
}

func sampleSnapshot() *reader.Snapshot {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	return &reader.Snapshot{
		SnapshotID: 42,
		CapturedAt: now,
		Build:      "3.4.95041",
		Client:     reader.Client{InGame: true},
		MainPlayer: &reader.Unit{UnitType: 0, UnitID: 99, Name: "Hero"},
		Units: []reader.Unit{
			{UnitType: 1, UnitID: 20, Name: "B"},
			{UnitType: 0, UnitID: 10, Name: "A"},
			{UnitType: 2, UnitID: 30, Name: "C"},
			{UnitType: 0, UnitID: 5, Name: "Z"},
		},
		Warnings: []string{},
	}
}

func TestSnapshotEndpoint(t *testing.T) {
	emptySrv := newTestServer(t, &fakeStore{st: service.Status{Stale: true}})
	rec := doReq(emptySrv, "GET", "/api/v1/snapshot", "127.0.0.1:8765")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no snapshot status = %d, want 503", rec.Code)
	}
	if m := decodeMap(t, rec.Body.Bytes()); m["error"] == nil {
		t.Fatalf("503 envelope missing: %v", m)
	}

	store := &fakeStore{st: service.Status{Attached: true}, snap: sampleSnapshot()}
	srv := newTestServer(t, store)

	// Default limit 256 + flat fields + stale.
	rec = doReq(srv, "GET", "/api/v1/snapshot", "127.0.0.1:8765")
	if rec.Code != http.StatusOK {
		t.Fatalf("snapshot status = %d", rec.Code)
	}
	m := decodeMap(t, rec.Body.Bytes())
	if m["snapshotId"].(float64) != 42 || m["stale"] != false || m["client"] == nil {
		t.Errorf("snapshot flat response wrong: %v", m)
	}

	// Filter types + limit.
	rec = doReq(srv, "GET", "/api/v1/snapshot?types=0,1&limit=1", "127.0.0.1:8765")
	m = decodeMap(t, rec.Body.Bytes())
	units := m["units"].([]any)
	if len(units) != 1 {
		t.Fatalf("expected 1 unit after limit=1, got %d", len(units))
	}
	// Ensure published snapshot was NOT mutated.
	if len(store.snap.Units) != 4 {
		t.Fatalf("published snapshot mutated! len=%d", len(store.snap.Units))
	}

	// Invalid queries -> 400.
	for _, q := range []string{"types=", "types=abc", "types=0,,1", "types=-1", "types=6", "types=99", "limit=0", "limit=-1", "limit=1025", "limit=abc", "limit=1&limit=2"} {
		rec := doReq(srv, "GET", "/api/v1/snapshot?"+q, "127.0.0.1:8765")
		if rec.Code != http.StatusBadRequest {
			t.Errorf("/snapshot?%s status = %d, want 400", q, rec.Code)
		}
	}

	// Stale stored snapshot still served 200 with stale=true.
	staleSrv := newTestServer(t, &fakeStore{st: service.Status{Attached: false, Stale: true, LastError: "x"}, snap: sampleSnapshot()})
	rec = doReq(staleSrv, "GET", "/api/v1/snapshot", "127.0.0.1:8765")
	if rec.Code != http.StatusOK || decodeMap(t, rec.Body.Bytes())["stale"] != true {
		t.Fatalf("stale snapshot response: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestUnitsEndpoint(t *testing.T) {
	snap := sampleSnapshot()
	// Add 3 more type-1 units to test deterministic sort & truncation.
	snap.Units = append(snap.Units, reader.Unit{UnitType: 1, UnitID: 3}, reader.Unit{UnitType: 1, UnitID: 10}, reader.Unit{UnitType: 1, UnitID: 7})
	store := &fakeStore{st: service.Status{Attached: true}, snap: snap}
	srv := newTestServer(t, store)

	// Missing type / invalid types -> 400.
	for _, target := range []string{"/api/v1/units", "/api/v1/units?type=", "/api/v1/units?type=6", "/api/v1/units?type=-1", "/api/v1/units?type=abc", "/api/v1/units?type=0&type=1"} {
		rec := doReq(srv, "GET", target, "127.0.0.1:8765")
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400", target, rec.Code)
		}
	}
	// Valid type 0..5 boundary: type=5 is valid.
	if rec := doReq(srv, "GET", "/api/v1/units?type=5", "127.0.0.1:8765"); rec.Code != http.StatusOK {
		t.Errorf("type=5 status = %d, want 200", rec.Code)
	}

	rec := doReq(srv, "GET", "/api/v1/units?type=1&limit=2", "127.0.0.1:8765")
	if rec.Code != http.StatusOK {
		t.Fatalf("units status = %d", rec.Code)
	}
	m := decodeMap(t, rec.Body.Bytes())
	units := m["units"].([]any)
	if len(units) != 2 || m["truncated"] != true || m["type"].(float64) != 1 {
		t.Fatalf("units response = %v", m)
	}
	// Deterministic order by UnitID: 3 then 10 (IDs: 20,3,10,7 -> sorted 3,7,10,20; first 2 -> 3,7).
	first := units[0].(map[string]any)
	second := units[1].(map[string]any)
	if first["unitId"].(float64) != 3 || second["unitId"].(float64) != 7 {
		t.Fatalf("unexpected order: %v, %v", first["unitId"], second["unitId"])
	}

	// Repeat request -> identical body (deterministic).
	rec2 := doReq(srv, "GET", "/api/v1/units?type=1&limit=2", "127.0.0.1:8765")
	if rec.Body.String() != rec2.Body.String() {
		t.Fatal("units response not deterministic")
	}

	// No snapshot -> 503.
	noSnap := newTestServer(t, &fakeStore{})
	if r := doReq(noSnap, "GET", "/api/v1/units?type=0", "127.0.0.1:8765"); r.Code != http.StatusServiceUnavailable {
		t.Fatalf("units without snapshot = %d, want 503", r.Code)
	}
}

func TestOpenAPI(t *testing.T) {
	srv := newTestServer(t, nil)
	rec := doReq(srv, "GET", "/api/v1/openapi.json", "127.0.0.1:8765")
	if rec.Code != http.StatusOK {
		t.Fatalf("openapi status = %d", rec.Code)
	}
	doc := decodeMap(t, rec.Body.Bytes())
	if !strings.HasPrefix(doc["openapi"].(string), "3.") {
		t.Errorf("openapi version = %v", doc["openapi"])
	}
	paths := doc["paths"].(map[string]any)
	for _, p := range []string{"/health", "/api/v1/profile", "/api/v1/catalog", "/api/v1/snapshot", "/api/v1/units", "/api/v1/openapi.json"} {
		pm, ok := paths[p].(map[string]any)
		if !ok || pm["get"] == nil {
			t.Errorf("openapi missing GET %s", p)
		}
	}
	unitsGet := paths["/api/v1/units"].(map[string]any)["get"].(map[string]any)
	params := unitsGet["parameters"].([]any)
	if len(params) < 2 {
		t.Errorf("units parameters missing: %v", params)
	}
}

func TestUnknownRoute404(t *testing.T) {
	srv := newTestServer(t, nil)
	rec := doReq(srv, "GET", "/api/v2/nope", "127.0.0.1:8765")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestRealLoopbackHTTPServerSelftest(t *testing.T) {
	srv := newTestServer(t, nil)
	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hs := NewHTTPServer(ln.Addr().String(), srv)
	if hs.ReadHeaderTimeout <= 0 || hs.IdleTimeout <= 0 || hs.MaxHeaderBytes <= 0 {
		t.Fatalf("timeouts/header limits not configured: %+v", hs)
	}
	errCh := make(chan error, 1)
	go func() { errCh <- hs.Serve(ln) }()
	defer hs.Close()

	// Set expected port from actual listener so Host check allows real port.
	srv.SetListenAddr(ln.Addr().String())
	base := "http://" + ln.Addr().String()
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(base + "/health")
	if err != nil {
		t.Fatalf("GET /health over real socket: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("real /health = %d", resp.StatusCode)
	}
	// Host with wrong port rejected on real socket too.
	u, _ := url.Parse(base)
	_ = u
	req, _ := http.NewRequest("GET", base+"/health", nil)
	req.Host = "127.0.0.1:1"
	resp2, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusForbidden {
		t.Fatalf("spoofed Host status = %d, want 403", resp2.StatusCode)
	}
}
