package reader

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"d2rradar/internal/profile"
	"d2rradar/internal/winmem"
)

const (
	codeProcessNotFound        = "process_not_found"
	codeUnsupportedVersion     = "unsupported_version"
	codeModuleIdentityMismatch = "module_identity_mismatch"
	codeCoreReadFailed         = "core_read_failed"
)

// multiReadError carries a safe machine-readable code separate from internal detail.
// ErrorCode is stable and path-free; Error may retain internal details for logs.
type multiReadError struct {
	code  string
	cause error
}

func (e *multiReadError) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %v", e.code, e.cause)
	}
	return e.code
}

func (e *multiReadError) ErrorCode() string { return e.code }

func (e *multiReadError) Unwrap() error { return e.cause }

// multiSnapshotReader is the subset of *Reader used by MultiReader.
type multiSnapshotReader interface {
	Snapshot(ctx context.Context, types []uint32, limit int) (Snapshot, error)
	Close() error
	ProcessID() uint32
}

type readerFactory func(p *profile.Profile, characterName string, pid uint32) (multiSnapshotReader, error)

// identityProvider abstracts process identity discovery for testing.
type identityProvider interface {
	FindProcessIdentities(processName, moduleName string) ([]winmem.ProcessIdentity, error)
	QueryProcessIdentity(pid uint32, moduleName string) (winmem.ProcessIdentity, error)
}

type winIdentityProvider struct{}

func (winIdentityProvider) FindProcessIdentities(processName, moduleName string) ([]winmem.ProcessIdentity, error) {
	return winmem.FindProcessIdentities(processName, moduleName)
}

func (winIdentityProvider) QueryProcessIdentity(pid uint32, moduleName string) (winmem.ProcessIdentity, error) {
	return winmem.QueryProcessIdentity(pid, moduleName)
}

type trackedProcessReader struct {
	reader      multiSnapshotReader
	prof        *profile.Profile
	sizeOfImage uint32
	fileVersion string
}

type processCandidate struct {
	pid         uint32
	prof        *profile.Profile
	sizeOfImage uint32
	fileVersion string
	snap        Snapshot
}

// MultiReader maintains one validated reader per matching D2R process and
// publishes immutable per-process sessions alongside a ranked primary snapshot.
type MultiReader struct {
	mu          sync.Mutex
	profiles    []*profile.Profile
	character   string
	pid         uint32
	factory     readerFactory
	identities  identityProvider
	readers     map[uint32]*trackedProcessReader
	sessions    []SessionSnapshot
	primaryPID  uint32
	primaryProf *profile.Profile
}

// NewMulti creates a multi-process reader that selects among runtime profiles
// by exact SizeOfImage and FileVersion identity match.
func NewMulti(profiles []*profile.Profile, character string, pid uint32) (*MultiReader, error) {
	return newMultiReader(profiles, character, pid, func(p *profile.Profile, characterName string, pid uint32) (multiSnapshotReader, error) {
		return New(p, characterName, pid)
	})
}

func newMultiReader(profiles []*profile.Profile, character string, pid uint32, factory readerFactory, providers ...identityProvider) (*MultiReader, error) {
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
	var ids identityProvider = winIdentityProvider{}
	if len(providers) > 0 && providers[0] != nil {
		ids = providers[0]
	}
	copied := append([]*profile.Profile(nil), profiles...)
	return &MultiReader{
		profiles:   copied,
		character:  character,
		pid:        pid,
		factory:    factory,
		identities: ids,
		readers:    make(map[uint32]*trackedProcessReader),
		sessions:   []SessionSnapshot{},
	}, nil
}

// ProcessID returns the primary session PID, or the configured explicit PID
// before a primary session has been selected.
func (m *MultiReader) ProcessID() uint32 {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.primaryPID != 0 {
		return m.primaryPID
	}
	return m.pid
}

// ActiveProfile returns the primary session's profile, or the first candidate
// before a successful selection. The returned pointer is owned by NewMulti's caller.
func (m *MultiReader) ActiveProfile() *profile.Profile {
	if m == nil || len(m.profiles) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.primaryProf != nil {
		return m.primaryProf
	}
	return m.profiles[0]
}

// Sessions returns an immutable copy of the latest published per-process sessions,
// ordered with the primary session first and the rest by PID ascending.
func (m *MultiReader) Sessions() []SessionSnapshot {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]SessionSnapshot, len(m.sessions))
	copy(out, m.sessions)
	return out
}

func (m *MultiReader) matchProfile(id winmem.ProcessIdentity) *profile.Profile {
	for _, p := range m.profiles {
		if uint32(p.SizeOfImage) == id.SizeOfImage && p.FileVersion == id.FileVersion {
			return p
		}
	}
	return nil
}

func (m *MultiReader) closeReaderLocked(pid uint32) {
	if tr, ok := m.readers[pid]; ok {
		_ = tr.reader.Close()
		delete(m.readers, pid)
	}
}

func (m *MultiReader) closeAllReadersLocked() {
	for pid := range m.readers {
		m.closeReaderLocked(pid)
	}
}

func (m *MultiReader) clearPublicationLocked() {
	m.sessions = []SessionSnapshot{}
	m.primaryPID = 0
	m.primaryProf = nil
}

func sessionRank(s Snapshot, character string) int {
	if s.MainPlayer != nil {
		if character != "" && strings.EqualFold(s.MainPlayer.Name, character) {
			return 3
		}
		return 2
	}
	if s.Client.InGame {
		return 1
	}
	return 0
}

// Snapshot runs one discovery pass, reconciles per-PID readers, polls every
// current reader once, and publishes the ranked primary plus session snapshots.
func (m *MultiReader) Snapshot(ctx context.Context, types []uint32, limit int) (Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	processName := m.profiles[0].ProcessName
	if processName == "" {
		processName = "d2r.exe"
	}
	moduleName := m.profiles[0].ModuleName
	if moduleName == "" {
		moduleName = "D2R.exe"
	}

	var (
		identities []winmem.ProcessIdentity
		discErr    error
	)
	if m.pid != 0 {
		id, err := m.identities.QueryProcessIdentity(m.pid, moduleName)
		if err != nil {
			discErr = err
		} else {
			identities = []winmem.ProcessIdentity{id}
		}
	} else {
		identities, discErr = m.identities.FindProcessIdentities(processName, moduleName)
	}

	if discErr != nil {
		if m.pid != 0 || errors.Is(discErr, winmem.ErrProcessNotFound) {
			m.closeAllReadersLocked()
			m.clearPublicationLocked()
			return Snapshot{}, &multiReadError{code: codeProcessNotFound, cause: discErr}
		}
		// Auto discovery failed: only existing readers that still produce a viable snapshot save this pass.
		if len(m.readers) > 0 {
			snap, ok, _ := m.pollExistingLocked(ctx, types, limit, nil)
			if ok {
				return snap, nil
			}
		}
		m.clearPublicationLocked()
		return Snapshot{}, &multiReadError{code: codeCoreReadFailed, cause: discErr}
	}

	targets := make(map[uint32]winmem.ProcessIdentity, len(identities))
	profByPID := make(map[uint32]*profile.Profile, len(identities))
	for _, id := range identities {
		if m.pid != 0 && id.PID != m.pid {
			continue
		}
		p := m.matchProfile(id)
		if p == nil {
			continue
		}
		if _, dup := targets[id.PID]; !dup {
			targets[id.PID] = id
			profByPID[id.PID] = p
		}
	}

	// Close readers for vanished processes, changed identities, or unmatched profiles.
	for pid, tr := range m.readers {
		id, ok := targets[pid]
		if !ok || tr.sizeOfImage != id.SizeOfImage || tr.fileVersion != id.FileVersion || tr.prof != profByPID[pid] {
			m.closeReaderLocked(pid)
		}
	}

	if len(targets) == 0 {
		m.clearPublicationLocked()
		if m.pid != 0 {
			return Snapshot{}, &multiReadError{code: codeModuleIdentityMismatch, cause: errors.New("explicit process identity does not match any runtime profile")}
		}
		if len(identities) == 0 {
			return Snapshot{}, &multiReadError{code: codeProcessNotFound, cause: errors.New("no D2R process identities found")}
		}
		return Snapshot{}, &multiReadError{code: codeUnsupportedVersion, cause: errors.New("no D2R process identity matches configured runtime profiles")}
	}

	// Create readers only for new (or just-removed/reconnecting) PIDs.
	pids := make([]uint32, 0, len(targets))
	for pid := range targets {
		pids = append(pids, pid)
	}
	sort.Slice(pids, func(i, j int) bool { return pids[i] < pids[j] })

	var errs []error
	for _, pid := range pids {
		if _, exists := m.readers[pid]; exists {
			continue
		}
		id := targets[pid]
		p := profByPID[pid]
		r, err := m.factory(p, m.character, pid)
		if err != nil {
			errs = append(errs, fmt.Errorf("pid %d attach: %w", pid, err))
			continue
		}
		if r == nil {
			errs = append(errs, fmt.Errorf("pid %d factory returned nil reader", pid))
			continue
		}
		m.readers[pid] = &trackedProcessReader{
			reader:      r,
			prof:        p,
			sizeOfImage: id.SizeOfImage,
			fileVersion: id.FileVersion,
		}
	}

	snap, ok, pollErrs := m.pollExistingLocked(ctx, types, limit, errs)
	if !ok {
		return Snapshot{}, &multiReadError{code: codeCoreReadFailed, cause: errors.Join(pollErrs...)}
	}
	return snap, nil
}

// pollExistingLocked polls every current reader once, drops failed readers, and
// publishes immutable sessions when at least one reader succeeds.
func (m *MultiReader) pollExistingLocked(ctx context.Context, types []uint32, limit int, priorErrs []error) (Snapshot, bool, []error) {
	pids := make([]uint32, 0, len(m.readers))
	for pid := range m.readers {
		pids = append(pids, pid)
	}
	sort.Slice(pids, func(i, j int) bool { return pids[i] < pids[j] })

	errs := append([]error(nil), priorErrs...)
	cands := make([]processCandidate, 0, len(pids))
	for _, pid := range pids {
		tr := m.readers[pid]
		snap, err := tr.reader.Snapshot(ctx, types, limit)
		if err != nil {
			errs = append(errs, fmt.Errorf("pid %d snapshot: %w", pid, err))
			_ = tr.reader.Close()
			delete(m.readers, pid)
			continue
		}
		snap.Build = tr.prof.Build
		cands = append(cands, processCandidate{
			pid:         pid,
			prof:        tr.prof,
			sizeOfImage: tr.sizeOfImage,
			fileVersion: tr.fileVersion,
			snap:        snap,
		})
	}

	if len(cands) == 0 {
		m.clearPublicationLocked()
		if len(errs) == 0 {
			errs = append(errs, errors.New("no viable D2R readers"))
		}
		return Snapshot{}, false, errs
	}

	bestIdx := 0
	bestRank := sessionRank(cands[0].snap, m.character)
	for i := 1; i < len(cands); i++ {
		if rk := sessionRank(cands[i].snap, m.character); rk > bestRank {
			bestIdx = i
			bestRank = rk
		}
	}
	// Keep incumbent primary on ties so equal-rank sessions do not flap.
	if m.primaryPID != 0 {
		for i, c := range cands {
			if c.pid == m.primaryPID && sessionRank(c.snap, m.character) == bestRank {
				bestIdx = i
				break
			}
		}
	}

	primary := cands[bestIdx]
	ordered := make([]SessionSnapshot, 0, len(cands))
	ordered = append(ordered, SessionSnapshot{
		ProcessID:   primary.pid,
		Build:       primary.prof.Build,
		FileVersion: primary.fileVersion,
		Primary:     true,
		Snapshot:    primary.snap,
	})
	for i, c := range cands {
		if i == bestIdx {
			continue
		}
		ordered = append(ordered, SessionSnapshot{
			ProcessID:   c.pid,
			Build:       c.prof.Build,
			FileVersion: c.fileVersion,
			Primary:     false,
			Snapshot:    c.snap,
		})
	}
	m.sessions = ordered
	m.primaryPID = primary.pid
	m.primaryProf = primary.prof
	return primary.snap, true, errs
}

// Close releases all per-process readers. It is idempotent, returns joined
// close errors once, and allows later Snapshot calls to reconnect cleanly.
func (m *MultiReader) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var errs []error
	for pid, tr := range m.readers {
		if err := tr.reader.Close(); err != nil {
			errs = append(errs, err)
		}
		delete(m.readers, pid)
	}
	m.clearPublicationLocked()
	return errors.Join(errs...)
}
