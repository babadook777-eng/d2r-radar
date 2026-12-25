package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"d2rradar/internal/reader"
	"d2rradar/internal/service"
)

type syncStore struct {
	mu   sync.RWMutex
	st   service.Status
	snap *reader.Snapshot
}

func (s *syncStore) Status() service.Status {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.st
}

func (s *syncStore) Snapshot() *reader.Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snap
}

func (s *syncStore) set(snap *reader.Snapshot, stale bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap = snap
	s.st.Stale = stale
	s.st.Attached = !stale
}

func newSSEServer(t *testing.T, store service.Store, poll, hb time.Duration) *Server {
	t.Helper()
	srv, err := New(Config{
		Profile:         testProfile(t),
		Catalog:         testCatalog(t),
		Store:           store,
		ListenAddr:      "127.0.0.1:8765",
		SSEPollInterval: poll,
		SSEHeartbeat:    hb,
	})
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

type sseEvent struct {
	id   string
	data string
}

func readSSEFrames(r *bufio.Reader) <-chan string {
	ch := make(chan string, 32)
	go func() {
		defer close(ch)
		var block []string
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			trimmed := strings.TrimRight(line, "\r\n")
			if trimmed == "" {
				if len(block) > 0 {
					ch <- strings.Join(block, "\n")
					block = nil
				}
				continue
			}
			block = append(block, trimmed)
		}
	}()
	return ch
}

func parseFrame(block string) (sseEvent, bool) {
	var ev sseEvent
	for _, line := range strings.Split(block, "\n") {
		if strings.HasPrefix(line, "id:") {
			ev.id = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
		} else if strings.HasPrefix(line, "data:") {
			ev.data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		}
	}
	return ev, ev.id != "" || ev.data != ""
}

func waitFrame(t *testing.T, ch <-chan string, timeout time.Duration, wantPred func(string) bool) string {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case b, ok := <-ch:
			if !ok {
				t.Fatal("SSE stream closed unexpectedly")
			}
			if wantPred(b) {
				return b
			}
		case <-deadline:
			t.Fatal("timed out waiting for matching SSE frame")
			return ""
		}
	}
}

func TestSSEImmediateChangedOnlyHeartbeatAndDisconnect(t *testing.T) {
	store := &syncStore{st: service.Status{Attached: true}, snap: filterFixtureSnapshot()} // ID 42
	srv := newSSEServer(t, store, 15*time.Millisecond, 50*time.Millisecond)

	hs := httptest.NewServer(srv)
	defer hs.Close()
	srv.SetListenAddr(hs.Listener.Addr().String())

	resp, err := http.Get(hs.URL + "/api/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE status=%d ct=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("SSE safety headers wrong: %v", resp.Header)
	}
	frames := readSSEFrames(bufio.NewReader(resp.Body))

	// Immediate current snapshot event.
	b := waitFrame(t, frames, time.Second, func(s string) bool { return strings.HasPrefix(s, "event: snapshot") })
	ev, _ := parseFrame(b)
	if ev.id != "42" || !strings.Contains(ev.data, `"snapshotId":42`) || !strings.Contains(ev.data, `"stale":false`) {
		t.Fatalf("immediate frame = %+v raw=%q", ev, b)
	}

	// Heartbeat arrives without new snapshot IDs.
	waitFrame(t, frames, time.Second, func(s string) bool { return strings.HasPrefix(s, ":") })

	// Same SnapshotID (even on new pointer) is NOT re-emitted.
	sameID := filterFixtureSnapshot()
	sameID.CapturedAt = sameID.CapturedAt.Add(time.Second)
	store.set(sameID, false)
	drainUntil := time.After(60 * time.Millisecond)
	for {
		select {
		case b := <-frames:
			if strings.Contains(b, "event: snapshot") {
				t.Fatalf("unchanged SnapshotID re-emitted: %q", b)
			}
		case <-drainUntil:
			goto checkedSameID
		}
	}
checkedSameID:
	// New changed ID IS emitted exactly once with JSON payload.
	next := filterFixtureSnapshot()
	next.SnapshotID = 43
	store.set(next, true)
	b = waitFrame(t, frames, time.Second, func(s string) bool { return strings.Contains(s, "id: 43") })
	if strings.Count(b, "event: snapshot") != 1 || !strings.Contains(b, `"stale":true`) {
		t.Fatalf("changed frame = %q", b)
	}
	select {
	case extra := <-frames:
		if strings.Contains(extra, "id: 43") {
			t.Fatalf("duplicate emission for unchanged ID: %q", extra)
		}
	case <-time.After(80 * time.Millisecond):
	}

	// Client disconnect -> handler returns and active counter drops to zero.
	_ = resp.Body.Close()
	deadline := time.Now().Add(2 * time.Second)
	for srv.sseActive.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if srv.sseActive.Load() != 0 {
		t.Fatalf("SSE handler goroutine leaked after client disconnect: active=%d", srv.sseActive.Load())
	}
}

func TestSSEStartsEmptyThenEmitsAndHead(t *testing.T) {
	store := &syncStore{st: service.Status{Stale: true}}
	srv := newSSEServer(t, store, 10*time.Millisecond, 40*time.Millisecond)

	// HEAD returns immediately with headers and no body.
	hrec := doReq(srv, http.MethodHead, "/api/v1/events", "127.0.0.1:8765")
	if hrec.Code != http.StatusOK || hrec.Body.Len() != 0 || !strings.Contains(hrec.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("HEAD /events code=%d ct=%q", hrec.Code, hrec.Header().Get("Content-Type"))
	}
	// Host and method restrictions apply.
	if r := doReq(srv, "GET", "/api/v1/events", "evil.example"); r.Code != http.StatusForbidden {
		t.Fatalf("bad host status=%d", r.Code)
	}
	if r := doReq(srv, "POST", "/api/v1/events", "127.0.0.1:8765"); r.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status=%d", r.Code)
	}

	hs := httptest.NewServer(srv)
	defer hs.Close()
	srv.SetListenAddr(hs.Listener.Addr().String())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", hs.URL+"/api/v1/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	frames := readSSEFrames(bufio.NewReader(resp.Body))
	// Heartbeat while empty (no snapshot event).
	b := waitFrame(t, frames, time.Second, func(s string) bool { return strings.HasPrefix(s, ":") })
	if strings.Contains(b, "event: snapshot") {
		t.Fatalf("unexpected snapshot before one exists: %q", b)
	}
	snap := filterFixtureSnapshot()
	snap.SnapshotID = 7
	store.set(snap, true)
	b = waitFrame(t, frames, time.Second, func(s string) bool { return strings.Contains(s, "id: 7") })
	ev, _ := parseFrame(b)
	if ev.data == "" {
		t.Fatalf("snapshot event missing JSON data: %q", b)
	}
	cancel()
	_ = resp.Body.Close()
}

func TestSSEServerShutdownClean(t *testing.T) {
	store := &syncStore{st: service.Status{Attached: true}, snap: filterFixtureSnapshot()}
	srv := newSSEServer(t, store, 20*time.Millisecond, 100*time.Millisecond)
	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hs := NewHTTPServer(ln.Addr().String(), srv)
	srv.SetListenAddr(ln.Addr().String())
	errCh := make(chan error, 1)
	go func() { errCh <- hs.Serve(ln) }()

	resp, err := http.Get("http://" + ln.Addr().String() + "/api/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(resp.Body)
	// Consume until first full event arrives.
	readOne := make(chan struct{})
	go func() {
		defer close(readOne)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			if strings.TrimSpace(line) == "" {
				return
			}
		}
	}()
	select {
	case <-readOne:
	case <-time.After(2 * time.Second):
		t.Fatal("did not receive initial SSE snapshot before shutdown")
	}

	shCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := hs.Shutdown(shCtx); err != nil {
		t.Fatalf("http.Server.Shutdown blocked on SSE stream: %v", err)
	}
	_ = resp.Body.Close()
	select {
	case <-errCh:
	case <-time.After(time.Second):
		t.Fatal("Serve did not return after Shutdown")
	}
}

type failingWriter struct {
	header http.Header
	calls  int
}

func (f *failingWriter) Header() http.Header {
	if f.header == nil {
		f.header = http.Header{}
	}
	return f.header
}
func (f *failingWriter) WriteHeader(int) {}
func (f *failingWriter) Flush()          {}
func (f *failingWriter) Write(p []byte) (int, error) {
	f.calls++
	return 0, errors.New("broken pipe")
}

func TestSSEWriteFailureReturnsAndUnwraps(t *testing.T) {
	store := &syncStore{st: service.Status{Attached: true}, snap: filterFixtureSnapshot()}
	srv := newSSEServer(t, store, 10*time.Millisecond, 20*time.Millisecond)
	fw := &failingWriter{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		req := httptest.NewRequest("GET", "/api/v1/events", nil)
		req.Host = "127.0.0.1:8765"
		srv.ServeHTTP(fw, req)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("SSE handler did not return on write failure (goroutine leak)")
	}
	if fw.calls != 1 {
		t.Fatalf("writes after failure = %d, want 1", fw.calls)
	}
	if srv.sseActive.Load() != 0 {
		t.Fatalf("sseActive not decremented on write failure")
	}
	_ = io.EOF
}

func TestSSEDefaultLimits(t *testing.T) {
	srv, err := New(Config{
		Profile: testProfile(t), Catalog: testCatalog(t), Store: &syncStore{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if DefaultSSEWriteTimeout <= 0 || srv.sseWriteTimeout != DefaultSSEWriteTimeout {
		t.Errorf("default sseWriteTimeout = %v, want %v", srv.sseWriteTimeout, DefaultSSEWriteTimeout)
	}
	if DefaultSSEMaxClients != 8 || srv.sseMaxClients != DefaultSSEMaxClients {
		t.Errorf("sseMaxClients = %d, want default %d", srv.sseMaxClients, DefaultSSEMaxClients)
	}
}

type orderedDeadlineWriter struct {
	mu         sync.Mutex
	header     http.Header
	ops        []string
	deadlines  []time.Time
	zeroSet    int
	flushCount int
}

func (w *orderedDeadlineWriter) Header() http.Header {
	if w.header == nil {
		w.header = http.Header{}
	}
	return w.header
}
func (w *orderedDeadlineWriter) WriteHeader(int) {}
func (w *orderedDeadlineWriter) Flush() {
	w.mu.Lock()
	w.ops = append(w.ops, "flush")
	w.flushCount++
	w.mu.Unlock()
}
func (w *orderedDeadlineWriter) SetWriteDeadline(t time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ops = append(w.ops, "deadline")
	w.deadlines = append(w.deadlines, t)
	if t.IsZero() {
		w.zeroSet++
	}
	return nil
}
func (w *orderedDeadlineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.ops = append(w.ops, "write")
	w.mu.Unlock()
	return len(p), nil
}

func TestSSEBoundedWriteDeadlinesBeforeEveryWriteAndFlush(t *testing.T) {
	store := &syncStore{st: service.Status{Attached: true}, snap: filterFixtureSnapshot()}
	srv, err := New(Config{
		Profile: testProfile(t), Catalog: testCatalog(t), Store: store,
		SSEPollInterval: 15 * time.Millisecond, SSEHeartbeat: 20 * time.Millisecond,
		SSEWriteTimeout: 250 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	w := &orderedDeadlineWriter{}
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", "/api/v1/events", nil).WithContext(ctx)
	req.Host = "127.0.0.1:8765"
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.ServeHTTP(w, req)
	}()
	time.Sleep(95 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("SSE handler did not exit after cancel")
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.flushCount < 3 {
		t.Fatalf("expected multiple flushes (initial + snapshot + heartbeat), got %d", w.flushCount)
	}
	if w.zeroSet != 0 {
		t.Fatalf("write deadline was cleared to zero %d times", w.zeroSet)
	}
	for i, op := range w.ops {
		if (op == "write" || op == "flush") && (i == 0 || w.ops[i-1] != "deadline") {
			t.Fatalf("%s at op %d not preceded by SetWriteDeadline: %v", op, i, w.ops)
		}
	}
	var lastDeadline time.Time
	for _, d := range w.deadlines {
		if d.IsZero() {
			t.Fatalf("zero deadline recorded")
		}
		if d.After(lastDeadline) {
			lastDeadline = d
		}
	}
	if lastDeadline.Before(time.Now().Add(srv.sseWriteTimeout - 50*time.Millisecond)) {
		t.Fatalf("last deadline %v not renewed near now+SSEWriteTimeout", lastDeadline)
	}
	maxWant := time.Now().Add(srv.sseWriteTimeout + 100*time.Millisecond)
	if lastDeadline.After(maxWant) {
		t.Fatalf("deadline %v exceeds configured SSEWriteTimeout bound %v", lastDeadline, maxWant)
	}
	if srv.sseActive.Load() != 0 {
		t.Fatalf("sseActive leaked: %d", srv.sseActive.Load())
	}
}

func TestSSEWriteTimeoutSurvivesHTTPServerWriteTimeout(t *testing.T) {
	store := &syncStore{st: service.Status{Attached: true}} // no snapshot -> only heartbeats
	srv := newSSEServer(t, store, 50*time.Millisecond, 60*time.Millisecond)
	srv.sseWriteTimeout = 2 * time.Second
	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: srv, ReadHeaderTimeout: time.Second, WriteTimeout: 120 * time.Millisecond}
	srv.SetListenAddr(ln.Addr().String())
	defer func() {
		srv.Shutdown()
		_ = hs.Close()
	}()
	go func() { _ = hs.Serve(ln) }()

	resp, err := http.Get("http://" + ln.Addr().String() + "/api/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	frames := readSSEFrames(bufio.NewReader(resp.Body))
	for i := 0; i < 4; i++ {
		waitFrame(t, frames, time.Second, func(s string) bool { return strings.HasPrefix(s, ":") })
	}
}

func TestSSEClientCapHEADUncountedAndReleaseOnCloseAndShutdown(t *testing.T) {
	store := &syncStore{st: service.Status{Attached: true}, snap: filterFixtureSnapshot()}
	srv, err := New(Config{
		Profile: testProfile(t), Catalog: testCatalog(t), Store: store,
		SSEPollInterval: 20 * time.Millisecond, SSEHeartbeat: 100 * time.Millisecond,
		SSEMaxClients: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(srv)
	defer hs.Close()
	srv.SetListenAddr(hs.Listener.Addr().String())

	r1, err := http.Get(hs.URL + "/api/v1/events")
	if err != nil || r1.StatusCode != http.StatusOK {
		t.Fatalf("stream 1 status=%v err=%v", r1, err)
	}
	r2, err := http.Get(hs.URL + "/api/v1/events")
	if err != nil || r2.StatusCode != http.StatusOK {
		t.Fatalf("stream 2 status=%v err=%v", r2, err)
	}
	waitActive := func(want int64) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for srv.sseActive.Load() != want && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if srv.sseActive.Load() != want {
			t.Fatalf("sseActive = %d, want %d", srv.sseActive.Load(), want)
		}
	}
	waitActive(2)

	hrec := doReq(srv, http.MethodHead, "/api/v1/events", hs.Listener.Addr().String())
	if hrec.Code != http.StatusOK || srv.sseActive.Load() != 2 {
		t.Fatalf("HEAD at cap: code=%d active=%d", hrec.Code, srv.sseActive.Load())
	}

	r3, err := http.Get(hs.URL + "/api/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	if r3.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("excess SSE status = %d, want 429", r3.StatusCode)
	}
	if ct := r3.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("429 Content-Type = %q", ct)
	}
	body, _ := io.ReadAll(r3.Body)
	_ = r3.Body.Close()
	var env map[string]any
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("429 JSON: %v body=%s", err, body)
	}
	if env["error"].(map[string]any)["code"] != "sse_client_limit" {
		t.Fatalf("429 error body = %s", body)
	}
	schemas := openAPIDoc()["components"].(map[string]any)["schemas"].(map[string]any)
	assertValueMatchesSchema(t, schemas, schemas["ErrorResponse"].(map[string]any), env, "ErrorResponse")
	if srv.sseActive.Load() != 2 {
		t.Fatalf("rejected request changed active count: %d", srv.sseActive.Load())
	}

	_ = r1.Body.Close()
	waitActive(1)
	r4, err := http.Get(hs.URL + "/api/v1/events")
	if err != nil || r4.StatusCode != http.StatusOK {
		t.Fatalf("replacement stream err=%v", err)
	}
	waitActive(2)

	srv.Shutdown()
	waitActive(0)
	_ = r2.Body.Close()
	_ = r4.Body.Close()
}

func TestSSEConcurrentClientCapAtomicBurst(t *testing.T) {
	srv, err := New(Config{
		Profile: testProfile(t), Catalog: testCatalog(t), Store: &syncStore{},
		SSEPollInterval: time.Second, SSEHeartbeat: time.Second, SSEMaxClients: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(srv)
	defer hs.Close()
	defer srv.Shutdown()
	srv.SetListenAddr(hs.Listener.Addr().String())

	const total = 24
	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make(chan *http.Response, total)
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			resp, err := http.Get(hs.URL + "/api/v1/events")
			if err == nil {
				results <- resp
			}
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	var okCount, limited int
	var bodies []*http.Response
	for r := range results {
		bodies = append(bodies, r)
		switch r.StatusCode {
		case http.StatusOK:
			okCount++
		case http.StatusTooManyRequests:
			limited++
		}
	}
	if okCount != 4 || limited != total-4 {
		t.Fatalf("burst statuses: 200=%d 429=%d, want 4 and %d", okCount, limited, total-4)
	}
	deadline := time.Now().Add(2 * time.Second)
	for srv.sseActive.Load() != 4 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if srv.sseActive.Load() != 4 {
		t.Fatalf("active after burst = %d, want 4", srv.sseActive.Load())
	}
	for _, r := range bodies {
		_ = r.Body.Close()
	}
	deadline = time.Now().Add(2 * time.Second)
	for srv.sseActive.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if srv.sseActive.Load() != 0 {
		t.Fatalf("active after closing burst = %d, want 0", srv.sseActive.Load())
	}
}
