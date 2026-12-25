package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientSnapshot503StaleAndPlayer(t *testing.T) {
	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch mode.Load() {
		case 0:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":"snapshot_unavailable","message":"no snapshot available yet"}}`))
		case 1:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"snapshotId": 1, "build": "3.4.95041", "stale": true,
				"mainPlayer": map[string]any{"name": "Hero", "level": 10},
				"units":      []any{map[string]any{"unitType": 0, "name": "Decoy"}},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"snapshotId": 2, "build": "3.4.95041", "stale": false,
				"mainPlayer": nil,
				"units":      []any{map[string]any{"unitType": 0, "name": "Decoy"}},
			})
		}
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_, err = c.GetSnapshot(ctx, "0,1", 10)
	var unavail *UnavailableError
	if !errors.As(err, &unavail) || unavail.Status != 503 {
		t.Fatalf("expected UnavailableError 503, got %v", err)
	}

	mode.Store(1)
	s, err := c.GetSnapshot(ctx, "", 0)
	if err != nil || !s.Stale || s.MainPlayer["name"] != "Hero" {
		t.Fatalf("stale snapshot: %+v err=%v", s, err)
	}
	if mp := s.Player(); mp == nil || mp["name"] != "Hero" {
		t.Fatalf("Player() = %v", mp)
	}

	mode.Store(2)
	s, err = c.GetSnapshot(ctx, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if s.Player() != nil {
		t.Fatalf("Player() must not guess from units when mainPlayer is null: %+v", s.Player())
	}
}

func TestValidateBaseURLRejectsNonLoopbackAndPaths(t *testing.T) {
	for _, bad := range []string{"http://example.com", "ftp://127.0.0.1", "http://127.0.0.1:8765/path"} {
		if _, err := NewClient(bad, time.Second); err == nil {
			t.Fatalf("expected rejection for %s", bad)
		}
	}
	if _, err := NewClient("http://localhost:8765", time.Second); err != nil {
		t.Fatalf("localhost should be allowed: %v", err)
	}
}

func TestWaitForFreshSnapshot(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":"snapshot_unavailable"}}`))
			return
		}
		stale := n == 2
		_ = json.NewEncoder(w).Encode(map[string]any{"snapshotId": n, "stale": stale})
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := c.WaitForFreshSnapshot(ctx, 10*time.Millisecond)
	if err != nil || s.Stale || s.SnapshotID != 3 {
		t.Fatalf("fresh snapshot=%+v err=%v", s, err)
	}
}

func TestSSEParseAndEncode(t *testing.T) {
	input := ": ping\r\nevent: snap\r\nid: 5\r\ndata: {\"a\":\r\ndata: 1}\r\n\r\nevent: nodata\n\ndata: hi\n\n"
	evs, err := ParseSSE(strings.NewReader(input), 1<<20)
	if err != nil || len(evs) != 2 {
		t.Fatalf("evs=%+v err=%v", evs, err)
	}
	if evs[0].Event != "snap" || evs[0].Data != "{\"a\":\n1}" || evs[0].ID != "5" || evs[1].Event != "message" {
		t.Fatalf("unexpected parsed SSE: %+v", evs)
	}
	if _, err := ParseSSE(strings.NewReader("data: "+strings.Repeat("x", 500)+"\n\n"), 64); err == nil {
		t.Fatal("expected size limit error")
	}

	var buf bytes.Buffer
	if err := WriteSSE(&buf, "snapshot", map[string]any{"stale": false}); err != nil {
		t.Fatal(err)
	}
	back, err := ParseSSE(&buf, 1<<20)
	if err != nil || len(back) != 1 || back[0].Event != "snapshot" || !strings.Contains(back[0].Data, `"stale":false`) {
		t.Fatalf("roundtrip back=%+v err=%v", back, err)
	}
}

func TestIterSSEStreamsBeforeEOF(t *testing.T) {
	pr, pw := io.Pipe()
	defer pr.Close()
	defer pw.Close()
	go func() {
		_, _ = io.WriteString(pw, "event: tick\ndata: 1\n\n")
	}()
	seen := make(chan SSEEvent, 1)
	go func() {
		_ = iterSSE(pr, 1024, func(ev SSEEvent) bool {
			seen <- ev
			return false
		})
	}()
	select {
	case ev := <-seen:
		if ev.Event != "tick" || ev.Data != "1" {
			t.Fatalf("unexpected event %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("event was buffered until EOF instead of delivered incrementally")
	}
}

func TestStreamNativeSSEReconnectLastEventIDDedupeAndStale(t *testing.T) {
	var calls atomic.Int32
	var lastIDs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/events" {
			t.Errorf("unexpected SSE path %s", r.URL.Path)
		}
		n := calls.Add(1)
		lastIDs = append(lastIDs, r.Header.Get("Last-Event-ID"))
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		fl, _ := w.(http.Flusher)
		if n == 1 {
			_, _ = io.WriteString(w, "event: snapshot\nid: 10\ndata: {\"snapshotId\":10,\"stale\":false}\n\n")
			if fl != nil {
				fl.Flush()
			}
			time.Sleep(120 * time.Millisecond) // exceed short per-request timeout on JSON client
			return
		}
		_, _ = io.WriteString(w,
			"event: snapshot\nid: 10\ndata: {\"snapshotId\":10,\"stale\":false}\n\n"+
				"event: snapshot\nid: 11\ndata: {\"snapshotId\":11,\"stale\":true}\n\n"+
				"event: snapshot\nid: 12\ndata: {\"snapshotId\":12,\"stale\":false}\n\n")
	}))
	defer srv.Close()

	// Short JSON timeout (50ms) must not kill long-lived native SSE connections.
	c, err := NewClient(srv.URL, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var got []SSEEvent
	err = c.StreamNativeSSE(ctx, NativeSSEOptions{
		MaxEvents: 3, MaxReconnects: 2, ReconnectDelay: time.Millisecond,
	}, func(ev SSEEvent) bool {
		got = append(got, ev)
		return len(got) < 3
	})
	if err != nil {
		t.Fatalf("StreamNativeSSE err: %v", err)
	}
	if len(got) != 3 || got[0].ID != "10" || got[1].ID != "11" || got[2].ID != "12" || !got[1].Stale || got[2].Stale {
		t.Fatalf("unexpected events: %+v", got)
	}
	if len(lastIDs) < 2 || lastIDs[0] != "" || lastIDs[1] != "10" {
		t.Fatalf("Last-Event-ID headers = %v", lastIDs)
	}

	// Fresh server state: fail on stale native snapshot returns errStaleSnapshot.
	calls.Store(0)
	err = c.StreamNativeSSE(ctx, NativeSSEOptions{
		MaxReconnects: 2, FailOnStale: true, ReconnectDelay: time.Millisecond,
	}, func(ev SSEEvent) bool {
		return true
	})
	if !errors.Is(err, errStaleSnapshot) {
		t.Fatalf("expected errStaleSnapshot, got %v", err)
	}
}

func TestSourceUsesNativeSSE(t *testing.T) {
	// Behavior-level guard: mode=sse without -sse-url hits /api/v1/events, not polling.
	var hitEvents atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/events" {
			hitEvents.Store(true)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: snapshot\nid: 1\ndata: {\"snapshotId\":1,\"stale\":false}\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"snapshotId":1,"stale":false}`)
	}))
	defer srv.Close()
	var out, errOut bytes.Buffer
	if err := run(context.Background(), []string{"-base-url", srv.URL, "-mode", "sse", "-count", "1"}, &out, &errOut); err != nil {
		t.Fatalf("run mode=sse: %v (%s)", err, errOut.String())
	}
	if !hitEvents.Load() || !strings.Contains(out.String(), "event: snapshot") {
		t.Fatalf("expected native /api/v1/events frame, got hit=%v out=%s", hitEvents.Load(), out.String())
	}
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func TestParseSSERejectsOversizedNoNewlineIncrementally(t *testing.T) {
	const maxLine = 64 * 1024
	cr := &countingReader{r: strings.NewReader(strings.Repeat("x", 32<<20))}
	_, err := ParseSSE(cr, maxLine)
	if !errors.Is(err, errSSESizeLimit) {
		t.Fatalf("expected size limit error, got %v", err)
	}
	if cr.n > maxLine*4 {
		t.Fatalf("read %d bytes before enforcing %d-byte line limit", cr.n, maxLine)
	}

	// Valid large-ish boundary line still parses, and exact fragments reassemble.
	okLine := "data: " + strings.Repeat("a", maxLine-6) + "\n\n"
	evs, err := ParseSSE(strings.NewReader(okLine), maxLine)
	if err != nil || len(evs) != 1 || len(evs[0].Data) != maxLine-6 {
		t.Fatalf("boundary line failed: len=%d err=%v", len(evs), err)
	}
}

func TestSnapshotPreservesCapturedAtClientAndUnknownFields(t *testing.T) {
	raw := `{"snapshotId":7,"build":"3.4.95041","stale":true,"capturedAt":"2026-12-25T01:02:03Z","client":{"pid":4242,"name":"D2R"},"futureField":{"nested":[1,2]},"mainPlayer":null,"units":[]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, raw)
	}))
	defer srv.Close()
	c, err := NewClient(srv.URL, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	s, err := c.GetSnapshot(context.Background(), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if got["capturedAt"] != "2026-12-25T01:02:03Z" {
		t.Fatalf("capturedAt lost: %v", got)
	}
	clientMap, ok := got["client"].(map[string]any)
	if !ok || clientMap["pid"] != float64(4242) {
		t.Fatalf("client lost: %v", got["client"])
	}
	if _, ok := got["futureField"]; !ok {
		t.Fatalf("unknown field dropped: %v", got)
	}

	var out, errOut bytes.Buffer
	if err := run(context.Background(), []string{"-base-url", srv.URL, "-mode", "snapshot"}, &out, &errOut); err != nil {
		t.Fatalf("run: %v (%s)", err, errOut.String())
	}
	var cliMap map[string]any
	if err := json.Unmarshal(out.Bytes(), &cliMap); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"capturedAt", "client", "futureField"} {
		if _, ok := cliMap[key]; !ok {
			t.Fatalf("CLI snapshot missing %q: %s", key, out.String())
		}
	}
}

func TestUserinfoRejectedInBaseAndSSEURLs(t *testing.T) {
	for _, bad := range []string{
		"http://user:pass@127.0.0.1:8765", "http://user@localhost:8765", "http://@127.0.0.1:8765",
	} {
		if _, err := NewClient(bad, time.Second); err == nil {
			t.Fatalf("expected base userinfo rejection: %s", bad)
		}
		c, err := NewClient("http://127.0.0.1:8765", time.Second)
		if err != nil {
			t.Fatal(err)
		}
		err = c.StreamNativeSSE(context.Background(), NativeSSEOptions{URL: bad + "/api/v1/events", MaxReconnects: 0}, func(SSEEvent) bool { return false })
		if err == nil || !strings.Contains(err.Error(), "userinfo") {
			t.Fatalf("expected SSE userinfo rejection for %s, got %v", bad, err)
		}
	}
	if err := validateSSEURL("http://[::1]:8765/api/v1/events"); err != nil {
		t.Fatalf("bracketed IPv6 loopback should be accepted: %v", err)
	}
}

func TestGoClientsRefuseRedirects(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {}\n\n")
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/api/v1/events", http.StatusFound)
	}))
	defer redirector.Close()
	c, err := NewClient(redirector.URL, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetSnapshot(context.Background(), "", 0); err == nil {
		t.Fatal("GetSnapshot followed redirect")
	}
	err = c.StreamNativeSSE(context.Background(), NativeSSEOptions{MaxReconnects: 0}, func(SSEEvent) bool { return true })
	if err == nil {
		t.Fatal("StreamNativeSSE followed redirect")
	}
	if targetHits.Load() != 0 {
		t.Fatalf("redirect target hit %d times", targetHits.Load())
	}
}

func TestGoSSEMediaTypeParsedStrictly(t *testing.T) {
	for _, ctype := range []string{"text/event-streaming", "text/event-stream2; charset=utf-8"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", ctype)
			_, _ = io.WriteString(w, "data: {}\n\n")
		}))
		c, err := NewClient(srv.URL, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		err = c.StreamNativeSSE(context.Background(), NativeSSEOptions{MaxEvents: 1, MaxReconnects: 0}, func(SSEEvent) bool { return false })
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), "text/event-stream") {
			t.Fatalf("expected media type rejection for %q, got %v", ctype, err)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "Text/Event-Stream; charset=utf-8")
		_, _ = io.WriteString(w, "data: {\"stale\":false}\n\n")
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, time.Second)
	if err := c.StreamNativeSSE(context.Background(), NativeSSEOptions{MaxEvents: 1, MaxReconnects: 0}, func(SSEEvent) bool { return true }); err != nil {
		t.Fatalf("valid parameterized media type rejected: %v", err)
	}
}
