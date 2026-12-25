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
				"snapshotId": 1, "build": 95041, "stale": true,
				"mainPlayer": map[string]any{"name": "Hero", "level": 10},
				"units":      []any{map[string]any{"unitType": 0, "name": "Decoy"}},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"snapshotId": 2, "build": 95041, "stale": false,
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
