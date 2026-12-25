// Package service owns the background polling loop and immutable snapshot publication.
package service

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"d2rradar/internal/reader"
)

const (
	// DefaultInterval is used when the configured polling interval is non-positive.
	DefaultInterval = 500 * time.Millisecond
	// PollUnitLimit bounds the stored snapshot so API queries up to max limit are served from store.
	PollUnitLimit = 1024
	// genericLastError is the only refresh error string exposed by the service (never raw process errors).
	genericLastError = "snapshot refresh failed"
	// defaultErrorCode is reported when a refresh error exposes no safe coded error code.
	defaultErrorCode = "core_read_failed"
	// noMainPlayerCode reports a successful poll whose snapshot has no resolved main player.
	noMainPlayerCode = "no_main_player"
)

// Snapshotter captures a read-only snapshot and releases its underlying resources.
// *reader.Reader satisfies this interface.
type Snapshotter interface {
	Snapshot(ctx context.Context, types []uint32, limit int) (reader.Snapshot, error)
	Close() error
}

// SessionsProvider is an optional interface exposing immutable per-process session snapshots.
type SessionsProvider interface {
	Sessions() []reader.SessionSnapshot
}

// Store is the read-only view of published state consumed by presentation layers.
type Store interface {
	Status() Status
	Snapshot() *reader.Snapshot
}

// Status is the observable health/attach state of the worker.
type Status struct {
	Attached           bool       `json:"attached"`
	LastSuccess        *time.Time `json:"lastSuccess"`
	LastError          string     `json:"lastError"`
	LastErrorCode      string     `json:"lastErrorCode,omitempty"`
	Stale              bool       `json:"stale"`
	ProcessID          uint32     `json:"processId,omitempty"`
	PollsTotal         uint64     `json:"pollsTotal"`
	PollFailuresTotal  uint64     `json:"pollFailuresTotal"`
	ReattachesTotal    uint64     `json:"reattachesTotal"`
	LastPollDurationMs int64      `json:"lastPollDurationMs"`
}

// Worker is a single-owner polling worker: only its loop goroutine touches s
// while running. Published snapshots are immutable once stored.
type Worker struct {
	s        Snapshotter
	interval time.Duration

	mu           sync.Mutex
	started      bool
	closed       bool
	status       Status
	cancel       context.CancelFunc
	done         chan struct{}
	everAttached bool
	lastPID      uint32

	last   atomic.Pointer[reader.Snapshot]
	closeC sync.Once
	closeE error
}

// NewWorker creates a worker over s with the given poll interval (<=0 uses DefaultInterval).
func NewWorker(s Snapshotter, interval time.Duration) *Worker {
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Worker{
		s:        s,
		interval: interval,
		status:   Status{Stale: true},
		done:     make(chan struct{}),
	}
}

// Start launches the single polling goroutine. It is non-blocking and idempotent.
func (w *Worker) Start(ctx context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.started || w.closed {
		return
	}
	loopCtx, cancel := context.WithCancel(ctx)
	w.started = true
	w.cancel = cancel
	go w.loop(loopCtx)
}

// Snapshot returns the latest immutable published snapshot, or nil if none succeeded yet.
func (w *Worker) Snapshot() *reader.Snapshot {
	return w.last.Load()
}

// Sessions forwards per-process snapshots when the underlying Snapshotter supports them.
func (w *Worker) Sessions() []reader.SessionSnapshot {
	if sp, ok := w.s.(SessionsProvider); ok {
		return sp.Sessions()
	}
	return nil
}

// Status returns a point-in-time copy of worker status.
func (w *Worker) Status() Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.status
}

// Close cancels polling, waits for the worker goroutine to exit, and closes the
// underlying Snapshotter exactly once. Safe to call concurrently or repeatedly.
func (w *Worker) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		<-w.done
		return w.closeErr()
	}
	w.closed = true
	cancel := w.cancel
	started := w.started
	w.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if started {
		<-w.done
	} else {
		w.finish()
	}
	return w.closeErr()
}

func (w *Worker) closeErr() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.closeE
}

func (w *Worker) finish() {
	w.closeC.Do(func() {
		err := w.s.Close()
		w.mu.Lock()
		w.closeE = err
		w.mu.Unlock()
		close(w.done)
	})
}

func (w *Worker) loop(ctx context.Context) {
	defer w.finish()
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	w.poll(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.poll(ctx)
		}
	}
}

func (w *Worker) poll(ctx context.Context) {
	start := time.Now()
	snap, err := w.s.Snapshot(ctx, nil, PollUnitLimit)
	if ctx.Err() != nil {
		return
	}
	durationMs := time.Since(start).Milliseconds()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	w.status.PollsTotal++
	w.status.LastPollDurationMs = durationMs
	if err != nil {
		// Release handle so the next poll reattaches from scratch.
		_ = w.s.Close()
		w.status.PollFailuresTotal++
		w.status.Attached = false
		w.status.Stale = true
		w.status.LastError = genericLastError
		w.status.LastErrorCode = defaultErrorCode
		if ce, ok := err.(interface{ ErrorCode() string }); ok && ce.ErrorCode() != "" {
			w.status.LastErrorCode = ce.ErrorCode()
		}
		w.status.ProcessID = 0
		return
	}
	pid := uint32(0)
	if ps, ok := w.s.(interface{ ProcessID() uint32 }); ok {
		pid = ps.ProcessID()
	}
	if w.everAttached && (!w.status.Attached || (pid != 0 && w.lastPID != 0 && pid != w.lastPID)) {
		w.status.ReattachesTotal++
	}
	w.everAttached = true
	if pid != 0 {
		w.lastPID = pid
	}
	w.status.ProcessID = pid
	if snap.Units == nil {
		snap.Units = []reader.Unit{}
	}
	if snap.Warnings == nil {
		snap.Warnings = []string{}
	}
	now := time.Now().UTC()
	w.last.Store(&snap)
	w.status.Attached = true
	w.status.Stale = false
	w.status.LastError = ""
	w.status.LastErrorCode = ""
	if snap.MainPlayer == nil {
		w.status.LastErrorCode = noMainPlayerCode
	}
	w.status.LastSuccess = &now
}
