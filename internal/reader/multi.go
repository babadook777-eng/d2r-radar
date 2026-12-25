package reader

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"d2rradar/internal/profile"
)

// multiSnapshotReader is the subset of *Reader used by MultiReader.
type multiSnapshotReader interface {
	Snapshot(ctx context.Context, types []uint32, limit int) (Snapshot, error)
	Close() error
	ProcessID() uint32
}

type readerFactory func(p *profile.Profile, characterName string, pid uint32) (multiSnapshotReader, error)

// MultiReader tries the active profile first and falls back to other runtime
// profiles when validated attach or snapshot fails. Selection relies solely on
// Reader's module identity validation, never on mutating offsets.
type MultiReader struct {
	mu          sync.Mutex
	profiles    []*profile.Profile
	character   string
	pid         uint32
	factory     readerFactory
	active      multiSnapshotReader
	activeIndex int
}

// NewMulti creates a reader that selects among runtime profiles by validated attach.
func NewMulti(profiles []*profile.Profile, character string, pid uint32) (*MultiReader, error) {
	return newMultiReader(profiles, character, pid, func(p *profile.Profile, characterName string, pid uint32) (multiSnapshotReader, error) {
		return New(p, characterName, pid)
	})
}

func newMultiReader(profiles []*profile.Profile, character string, pid uint32, factory readerFactory) (*MultiReader, error) {
	if len(profiles) == 0 {
		return nil, errors.New("at least one runtime profile is required")
	}
	for _, p := range profiles {
		if p == nil {
			return nil, errors.New("runtime profile candidate is nil")
		}
	}
	if factory == nil {
		return nil, errors.New("reader factory is nil")
	}
	copied := append([]*profile.Profile(nil), profiles...)
	return &MultiReader{
		profiles:    copied,
		character:   character,
		pid:         pid,
		factory:     factory,
		activeIndex: -1,
	}, nil
}

// ProcessID returns the configured PID or the auto-discovered active PID.
func (m *MultiReader) ProcessID() uint32 {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pid != 0 {
		return m.pid
	}
	if m.active != nil {
		return m.active.ProcessID()
	}
	return 0
}

// ActiveProfile returns the currently selected profile, or the first candidate
// before a successful attach. The returned pointer is owned by the caller of NewMulti.
func (m *MultiReader) ActiveProfile() *profile.Profile {
	if m == nil || len(m.profiles) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.activeIndex >= 0 && m.activeIndex < len(m.profiles) {
		return m.profiles[m.activeIndex]
	}
	return m.profiles[0]
}

// Snapshot captures from the active profile first, switching profiles on failure.
func (m *MultiReader) Snapshot(ctx context.Context, types []uint32, limit int) (Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var errs []error
	if m.active != nil {
		snap, err := m.active.Snapshot(ctx, types, limit)
		if err == nil {
			snap.Build = m.profiles[m.activeIndex].Build
			return snap, nil
		}
		errs = append(errs, err)
		_ = m.active.Close()
		m.active = nil
		m.activeIndex = -1
	}

	for i, p := range m.profiles {
		r, err := m.factory(p, m.character, m.pid)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		snap, err := r.Snapshot(ctx, types, limit)
		if err != nil {
			errs = append(errs, err)
			_ = r.Close()
			continue
		}
		m.active = r
		m.activeIndex = i
		snap.Build = p.Build
		return snap, nil
	}
	if len(errs) == 0 {
		return Snapshot{}, errors.New("no runtime profile candidates")
	}
	return Snapshot{}, fmt.Errorf("all runtime profiles failed: %w", errors.Join(errs...))
}

// Close releases the active reader. It is idempotent and safe for concurrent use.
func (m *MultiReader) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == nil {
		return nil
	}
	err := m.active.Close()
	m.active = nil
	m.activeIndex = -1
	return err
}
