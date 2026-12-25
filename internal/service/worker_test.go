package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"d2rradar/internal/reader"
)

type fakeSnapshotter struct {
	mu        sync.Mutex
	calls     int
	closes    int
	behaviors []fakeResult
	cur       int
	notify    chan struct{}
	blockCh   <-chan struct{}
}

type fakeResult struct {
	snap reader.Snapshot
	err  error
}

func (f *fakeSnapshotter) Snapshot(ctx context.Context, types []uint32, limit int) (reader.Snapshot, error) {
	f.mu.Lock()
	f.calls++
	f.cur++
	idx := (f.cur - 1) % len(f.behaviors)
	res := f.behaviors[idx]
	notify := f.notify
	f.mu.Unlock()
	if notify != nil {
		select {
		case notify <- struct{}{}:
		default:
		}
	}
	if f.blockCh != nil {
		select {
		case <-ctx.Done():
			return reader.Snapshot{}, ctx.Err()
		case <-f.blockCh:
		}
	}
	return res.snap, res.err
}

func (f *fakeSnapshotter) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closes++
	return nil
}

func (f *fakeSnapshotter) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls, f.closes
}

func TestNewWorkerDefaultsInterval(t *testing.T) {
	w := NewWorker(&fakeSnapshotter{behaviors: []fakeResult{{snap: reader.Snapshot{}}}}, 0)
	defer w.Close()
	if w.interval != DefaultInterval {
		t.Fatalf("interval = %v, want %v", w.interval, DefaultInterval)
	}
}

func TestWorkerImmediatePollAndPublish(t *testing.T) {
	f := &fakeSnapshotter{
		behaviors: []fakeResult{{snap: reader.Snapshot{SnapshotID: 7, Build: "3.4.95041"}}},
		notify:    make(chan struct{}, 4),
	}
	w := NewWorker(f, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.Start(ctx)
	defer w.Close()

	select {
	case <-f.notify:
	case <-time.After(2 * time.Second):
		t.Fatal("no immediate poll")
	}
	deadline := time.Now().Add(time.Second)
	for w.Snapshot() == nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	snap := w.Snapshot()
	if snap == nil || snap.SnapshotID != 7 {
		t.Fatalf("snapshot = %+v, want SnapshotID 7", snap)
	}
	if snap.Units == nil || snap.Warnings == nil {
		t.Fatalf("expected non-nil slices for JSON: %+v", snap)
	}
	st := w.Status()
	if !st.Attached || st.Stale || st.LastError != "" || st.LastSuccess == nil {
		t.Fatalf("status = %+v, want healthy attached", st)
	}
}

func TestWorkerFailureMarksStaleClosesAndKeepsLastSnapshot(t *testing.T) {
	f := &fakeSnapshotter{
		behaviors: []fakeResult{
			{snap: reader.Snapshot{SnapshotID: 1, Units: []reader.Unit{{UnitType: 1, UnitID: 11}}}},
			{err: errors.New(`open C:\Users\secret\file.dll failed`)},
			{snap: reader.Snapshot{SnapshotID: 3}},
		},
		notify: make(chan struct{}, 8),
	}
	w := NewWorker(f, 40*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.Start(ctx)
	defer w.Close()

	waitFor := func(cond func() bool, msg string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal(msg)
	}

	waitFor(func() bool { return w.Snapshot() != nil }, "first snapshot not published")
	waitFor(func() bool { return w.Status().Stale }, "status never became stale")
	st := w.Status()
	if st.Attached || st.LastError == "" || st.LastSuccess == nil {
		t.Fatalf("stale status = %+v", st)
	}
	if got := w.Snapshot(); got == nil || got.SnapshotID != 1 {
		t.Fatalf("expected last good snapshot 1, got %+v", got)
	}
	_, closesBefore := f.counts()
	if closesBefore < 1 {
		t.Fatalf("expected reader closed on failed refresh, closes=%d", closesBefore)
	}
	// Recovers on next poll without manual intervention (reattach).
	waitFor(func() bool { return !w.Status().Stale && w.Snapshot() != nil && w.Snapshot().SnapshotID == 3 }, "did not recover after failure")
	st = w.Status()
	if !st.Attached || st.LastError != "" {
		t.Fatalf("recovered status = %+v", st)
	}
}

func TestWorkerStaleBeforeFirstSnapshot(t *testing.T) {
	f := &fakeSnapshotter{behaviors: []fakeResult{{err: errors.New("game not running")}}}
	w := NewWorker(f, time.Hour)
	w.Start(context.Background())
	defer w.Close()
	deadline := time.Now().Add(time.Second)
	for w.Status().LastError == "" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	st := w.Status()
	if !st.Stale || st.Attached || st.LastSuccess != nil || st.LastError == "" {
		t.Fatalf("status before first success = %+v", st)
	}
	if w.Snapshot() != nil {
		t.Fatal("snapshot should be nil before first success")
	}
}

func TestWorkerCancelAndCloseNoLeakNoDoubleClose(t *testing.T) {
	var active int32
	f := &fakeSnapshotter{
		behaviors: []fakeResult{{snap: reader.Snapshot{SnapshotID: 1}}},
		blockCh:   make(chan struct{}),
	}
	// Wrap Snapshot to count concurrent calls.
	w := NewWorker(&countingSnapshotter{f: f, active: &active}, time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	w.Start(ctx)
	cancel()
	doneCh := make(chan struct{})
	go func() {
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); _ = w.Close() }()
		}
		wg.Wait()
		close(doneCh)
	}()
	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("concurrent Close deadlocked")
	}
	if _, closes := f.counts(); closes != 1 {
		t.Fatalf("expected exactly 1 underlying Close, got %d", closes)
	}
	// Close before Start also safe.
	w2 := NewWorker(f, time.Millisecond)
	if err := w2.Close(); err != nil {
		t.Fatalf("Close before Start: %v", err)
	}
}

type countingSnapshotter struct {
	f      *fakeSnapshotter
	active *int32
}

func (c *countingSnapshotter) Snapshot(ctx context.Context, types []uint32, limit int) (reader.Snapshot, error) {
	cur := atomic.AddInt32(c.active, 1)
	if cur > 1 {
		c.f.mu.Lock()
		c.f.calls += 100 // flag concurrent calls
		c.f.mu.Unlock()
	}
	defer atomic.AddInt32(c.active, -1)
	return c.f.Snapshot(ctx, types, limit)
}

func (c *countingSnapshotter) Close() error { return c.f.Close() }
