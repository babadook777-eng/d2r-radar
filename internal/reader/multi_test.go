package reader

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"d2rradar/internal/profile"
	"d2rradar/internal/winmem"
)

type fakeMultiReader struct {
	prof      *profile.Profile
	pid       uint32
	snap      Snapshot
	snapErr   error
	closeErr  error
	snapCalls int
	closes    int
}

func (f *fakeMultiReader) Snapshot(ctx context.Context, types []uint32, limit int) (Snapshot, error) {
	f.snapCalls++
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if f.snapErr != nil {
		return Snapshot{}, f.snapErr
	}
	s := f.snap
	s.Build = f.prof.Build
	return s, nil
}

func (f *fakeMultiReader) Close() error {
	f.closes++
	return f.closeErr
}

func (f *fakeMultiReader) ProcessID() uint32 { return f.pid }

type fakeIdentityProvider struct {
	mu         sync.Mutex
	identities []winmem.ProcessIdentity
	findErr    error
	queryErr   error
	findCalls  int
	queryCalls []uint32
}

func (f *fakeIdentityProvider) FindProcessIdentities(processName, moduleName string) ([]winmem.ProcessIdentity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.findCalls++
	if f.findErr != nil {
		return nil, f.findErr
	}
	return append([]winmem.ProcessIdentity(nil), f.identities...), nil
}

func (f *fakeIdentityProvider) QueryProcessIdentity(pid uint32, moduleName string) (winmem.ProcessIdentity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queryCalls = append(f.queryCalls, pid)
	if f.queryErr != nil {
		return winmem.ProcessIdentity{}, f.queryErr
	}
	for _, id := range f.identities {
		if id.PID == pid {
			return id, nil
		}
	}
	return winmem.ProcessIdentity{}, errors.New("pid not found")
}

func (f *fakeIdentityProvider) set(ids ...winmem.ProcessIdentity) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.identities = ids
}

func testProfiles() []*profile.Profile {
	return []*profile.Profile{
		{
			Build:       "3.4.95041",
			FileVersion: "3.4.95041",
			ProcessName: "d2r.exe",
			ModuleName:  "D2R.exe",
			SizeOfImage: profile.Hex(0x279B000),
		},
		{
			Build:       "3.4.95032",
			FileVersion: "3.4.95032",
			ProcessName: "d2r.exe",
			ModuleName:  "D2R.exe",
			SizeOfImage: profile.Hex(0x279C000),
		},
	}
}

func ident(pid uint32, p *profile.Profile) winmem.ProcessIdentity {
	return winmem.ProcessIdentity{
		PID:         pid,
		SizeOfImage: uint32(p.SizeOfImage),
		FileVersion: p.FileVersion,
		ModulePath:  `C:\SecretPath\D2R.exe`,
	}
}

type recordingFactory struct {
	mu      sync.Mutex
	readers map[uint32]*fakeMultiReader
	created []*fakeMultiReader
	calls   int
	err     error
	onNew   func(pid uint32, r *fakeMultiReader)
}

func newRecordingFactory() *recordingFactory {
	return &recordingFactory{readers: map[uint32]*fakeMultiReader{}}
}

func (rf *recordingFactory) factory(p *profile.Profile, character string, pid uint32) (multiSnapshotReader, error) {
	rf.mu.Lock()
	defer rf.mu.Unlock()
	rf.calls++
	if rf.err != nil {
		return nil, rf.err
	}
	r := &fakeMultiReader{prof: p, pid: pid}
	r.snap = Snapshot{SnapshotID: uint64(pid)*100 + uint64(rf.calls), MainPlayer: &Unit{Name: character}}
	r.snap.Client.InGame = true
	if rf.onNew != nil {
		rf.onNew(pid, r)
	}
	rf.readers[pid] = r
	rf.created = append(rf.created, r)
	return r, nil
}

func (rf *recordingFactory) get(pid uint32) *fakeMultiReader {
	rf.mu.Lock()
	defer rf.mu.Unlock()
	return rf.readers[pid]
}

func errorCodeOf(err error) string {
	if ce, ok := err.(interface{ ErrorCode() string }); ok {
		return ce.ErrorCode()
	}
	return ""
}

func assertErrorCode(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %q, got nil error", want)
	}
	if got := errorCodeOf(err); got != want {
		t.Fatalf("ErrorCode() = %q, want %q (err=%v)", got, want, err)
	}
	for _, bad := range []string{`\`, `/`, `.exe`, `SecretPath`} {
		if strings.Contains(errorCodeOf(err), bad) {
			t.Fatalf("ErrorCode %q leaks detail %q", errorCodeOf(err), bad)
		}
	}
}

func assertSessionOrder(t *testing.T, sessions []SessionSnapshot, wantPIDs ...uint32) {
	t.Helper()
	if len(sessions) != len(wantPIDs) {
		t.Fatalf("sessions len = %d, want %d (%+v)", len(sessions), len(wantPIDs), sessions)
	}
	primaryCount := 0
	for i, s := range sessions {
		if s.ProcessID != wantPIDs[i] {
			t.Fatalf("sessions[%d].ProcessID = %d, want %d", i, s.ProcessID, wantPIDs[i])
		}
		if s.Primary {
			primaryCount++
			if i != 0 {
				t.Fatalf("primary session at index %d, want index 0", i)
			}
		}
	}
	if len(wantPIDs) > 0 && primaryCount != 1 {
		t.Fatalf("primary count = %d, want exactly 1", primaryCount)
	}
	if len(wantPIDs) == 0 && primaryCount != 0 {
		t.Fatal("unexpected primary")
	}
}

func TestNewMultiValidation(t *testing.T) {
	if _, err := NewMulti(nil, "hero", 123); err == nil {
		t.Fatal("expected error for nil profiles")
	}
	if _, err := NewMulti([]*profile.Profile{}, "hero", 123); err == nil {
		t.Fatal("expected error for empty profiles")
	}
	if _, err := NewMulti([]*profile.Profile{nil}, "hero", 123); err == nil {
		t.Fatal("expected error for nil profile candidate")
	}
	if _, err := newMultiReader(testProfiles(), "hero", 1, nil); err == nil {
		t.Fatal("expected error for nil factory")
	}
	ps := testProfiles()
	m, err := NewMulti(ps, "hero", 4242)
	if err != nil {
		t.Fatalf("NewMulti: %v", err)
	}
	defer m.Close()
	if m.ActiveProfile() != ps[0] {
		t.Fatalf("default ActiveProfile = %+v, want first candidate", m.ActiveProfile())
	}
	if m.ProcessID() != 4242 {
		t.Fatalf("ProcessID before attach = %d, want configured 4242", m.ProcessID())
	}
	if got := m.Sessions(); len(got) != 0 {
		t.Fatalf("initial Sessions = %+v, want empty", got)
	}
}

func TestMultiReaderOneIdentityCallPerDiscoveryNotPerProfile(t *testing.T) {
	ps := testProfiles()
	ps = append(ps, &profile.Profile{Build: "other", FileVersion: "9.9", ProcessName: "d2r.exe", ModuleName: "D2R.exe", SizeOfImage: ps[0].SizeOfImage})

	autoIDs := &fakeIdentityProvider{}
	autoIDs.set(ident(101, ps[0]), ident(102, ps[1]))
	rf := newRecordingFactory()
	m, err := newMultiReader(ps, "hero", 0, rf.factory, autoIDs)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for cycle := 1; cycle <= 3; cycle++ {
		if _, err := m.Snapshot(context.Background(), nil, 10); err != nil {
			t.Fatalf("cycle %d Snapshot: %v", cycle, err)
		}
		if autoIDs.findCalls != cycle {
			t.Fatalf("auto findCalls = %d, want %d", autoIDs.findCalls, cycle)
		}
		if len(autoIDs.queryCalls) != 0 {
			t.Fatalf("auto mode called QueryProcessIdentity: %v", autoIDs.queryCalls)
		}
	}
	if rf.calls != 2 {
		t.Fatalf("factory calls = %d, want 2 (one per matching PID, reused)", rf.calls)
	}

	expIDs := &fakeIdentityProvider{}
	expIDs.set(ident(77, ps[1]))
	rf2 := newRecordingFactory()
	m2, err := newMultiReader(ps, "hero", 77, rf2.factory, expIDs)
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	for cycle := 1; cycle <= 3; cycle++ {
		snap, err := m2.Snapshot(context.Background(), nil, 10)
		if err != nil {
			t.Fatalf("explicit cycle %d: %v", cycle, err)
		}
		if snap.Build != ps[1].Build {
			t.Fatalf("snap.Build = %q, want %q", snap.Build, ps[1].Build)
		}
		if len(expIDs.queryCalls) != cycle || expIDs.queryCalls[cycle-1] != 77 {
			t.Fatalf("queryCalls = %v, want one per cycle for pid 77", expIDs.queryCalls)
		}
		if expIDs.findCalls != 0 {
			t.Fatalf("explicit mode called FindProcessIdentities %d times", expIDs.findCalls)
		}
	}
}

func TestMultiReaderProfileMatchRequiresSizeAndFileVersion(t *testing.T) {
	ps := testProfiles()
	badVer := winmem.ProcessIdentity{PID: 11, SizeOfImage: uint32(ps[0].SizeOfImage), FileVersion: "3.4.95099", ModulePath: `C:\SecretPath\D2R.exe`}
	badSize := winmem.ProcessIdentity{PID: 12, SizeOfImage: uint32(ps[0].SizeOfImage) + 0x1000, FileVersion: ps[0].FileVersion, ModulePath: `C:\SecretPath\D2R.exe`}

	autoIDs := &fakeIdentityProvider{}
	autoIDs.set(badVer, badSize)
	rf := newRecordingFactory()
	m, err := newMultiReader(ps, "hero", 0, rf.factory, autoIDs)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	_, err = m.Snapshot(context.Background(), nil, 10)
	assertErrorCode(t, err, "unsupported_version")
	if rf.calls != 0 {
		t.Fatalf("factory called %d times for non-matching profiles; want fail closed", rf.calls)
	}

	autoIDs.set(badVer, ident(13, ps[1]))
	if _, err := m.Snapshot(context.Background(), nil, 10); err != nil {
		t.Fatalf("mixed Snapshot: %v", err)
	}
	assertSessionOrder(t, m.Sessions(), 13)
	if m.Sessions()[0].FileVersion != ps[1].FileVersion || m.Sessions()[0].Build != ps[1].Build {
		t.Fatalf("session identity = %+v", m.Sessions()[0])
	}

	expIDs := &fakeIdentityProvider{}
	expIDs.set(ident(50, ps[0]))
	rfExp := newRecordingFactory()
	me, err := newMultiReader(ps, "hero", 50, rfExp.factory, expIDs)
	if err != nil {
		t.Fatal(err)
	}
	defer me.Close()
	if _, err := me.Snapshot(context.Background(), nil, 10); err != nil {
		t.Fatalf("initial explicit Snapshot: %v", err)
	}
	r0 := rfExp.get(50)
	mismatched := badVer
	mismatched.PID = 50
	expIDs.set(mismatched)
	_, err = me.Snapshot(context.Background(), nil, 10)
	assertErrorCode(t, err, "module_identity_mismatch")
	if r0.closes != 1 {
		t.Fatalf("mismatched explicit reader closes = %d, want 1", r0.closes)
	}
	if len(me.Sessions()) != 0 {
		t.Fatalf("mismatch left sessions: %+v", me.Sessions())
	}
}

func TestMultiReaderTwoVersionsSimultaneously(t *testing.T) {
	ps := testProfiles()
	ids := &fakeIdentityProvider{}
	ids.set(ident(102, ps[1]), ident(101, ps[0]))
	rf := newRecordingFactory()
	m, err := newMultiReader(ps, "hero", 0, rf.factory, ids)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	snap, err := m.Snapshot(context.Background(), nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	assertSessionOrder(t, m.Sessions(), 101, 102)
	if snap.SnapshotID != m.Sessions()[0].Snapshot.SnapshotID || snap.Build != ps[0].Build {
		t.Fatalf("backward Snapshot = %+v, want primary session snapshot", snap)
	}
	if m.ProcessID() != 101 || m.ActiveProfile() != ps[0] {
		t.Fatalf("ProcessID=%d ActiveProfile=%+v, want primary 101/%s", m.ProcessID(), m.ActiveProfile(), ps[0].Build)
	}
	sessions := m.Sessions()
	if sessions[0].Build != ps[0].Build || sessions[1].Build != ps[1].Build {
		t.Fatalf("build metadata not per-process: %+v", sessions)
	}
	if rf.get(101).snapCalls != 1 || rf.get(102).snapCalls != 1 {
		t.Fatalf("expected each reader polled once, got %d and %d", rf.get(101).snapCalls, rf.get(102).snapCalls)
	}

	// Second cycle reuses both readers and polls each once.
	if _, err := m.Snapshot(context.Background(), nil, 10); err != nil {
		t.Fatal(err)
	}
	if rf.calls != 2 {
		t.Fatalf("factory calls = %d, want 2", rf.calls)
	}
	if rf.get(101).snapCalls != 2 || rf.get(102).snapCalls != 2 {
		t.Fatalf("second cycle snapCalls = %d, %d, want 2, 2", rf.get(101).snapCalls, rf.get(102).snapCalls)
	}
}

func TestMultiReaderPrimaryRankingAndLobbyFallback(t *testing.T) {
	ps := testProfiles()
	ids := &fakeIdentityProvider{}
	ids.set(ident(10, ps[0]))
	rf := newRecordingFactory()
	rf.onNew = func(pid uint32, r *fakeMultiReader) {
		switch pid {
		case 10: // lobby: no player, not in game
			r.snap.MainPlayer = nil
			r.snap.Client.InGame = false
		case 20: // in game but player unresolved
			r.snap.MainPlayer = nil
			r.snap.Client.InGame = true
		case 30: // mainPlayer present, other name
			r.snap.MainPlayer = &Unit{Name: "OtherHero"}
		case 40: // exact case-insensitive character match
			r.snap.MainPlayer = &Unit{Name: "hErO"}
		}
	}
	m, err := newMultiReader(ps, "Hero", 0, rf.factory, ids)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ctx := context.Background()

	// Only lobby available: fallback succeeds with nil mainPlayer (worker emits no_main_player).
	snap, err := m.Snapshot(ctx, nil, 10)
	if err != nil {
		t.Fatalf("lobby fallback Snapshot must succeed, got %v", err)
	}
	if snap.MainPlayer != nil || m.ProcessID() != 10 {
		t.Fatalf("expected lobby fallback primary pid 10, got pid=%d snap=%+v", m.ProcessID(), snap)
	}
	assertSessionOrder(t, m.Sessions(), 10)

	ids.set(ident(10, ps[0]), ident(20, ps[0]))
	if _, err := m.Snapshot(ctx, nil, 10); err != nil {
		t.Fatal(err)
	}
	if m.ProcessID() != 20 {
		t.Fatalf("inGame should beat lobby, primary=%d", m.ProcessID())
	}
	ids.set(ident(10, ps[0]), ident(20, ps[0]), ident(30, ps[0]))
	if _, err := m.Snapshot(ctx, nil, 10); err != nil {
		t.Fatal(err)
	}
	if m.ProcessID() != 30 {
		t.Fatalf("mainPlayer should beat inGame, primary=%d", m.ProcessID())
	}
	ids.set(ident(10, ps[0]), ident(20, ps[0]), ident(30, ps[0]), ident(40, ps[0]))
	if _, err := m.Snapshot(ctx, nil, 10); err != nil {
		t.Fatal(err)
	}
	if m.ProcessID() != 40 {
		t.Fatalf("exact character should beat other mainPlayer, primary=%d", m.ProcessID())
	}
	assertSessionOrder(t, m.Sessions(), 40, 10, 20, 30)

	// Best session vanishes: primary falls back to next-best (30), not PID-first lobby (10).
	ids.set(ident(10, ps[0]), ident(20, ps[0]), ident(30, ps[0]))
	if _, err := m.Snapshot(ctx, nil, 10); err != nil {
		t.Fatal(err)
	}
	if m.ProcessID() != 30 {
		t.Fatalf("after exact match leaves, primary=%d want 30", m.ProcessID())
	}
	assertSessionOrder(t, m.Sessions(), 30, 10, 20)
	if m.ActiveProfile() != ps[0] {
		t.Fatalf("ActiveProfile = %v, want ps[0]", m.ActiveProfile())
	}
}

func TestMultiReaderProcessAppearsDisappearsAndIdentityChange(t *testing.T) {
	ps := testProfiles()
	ids := &fakeIdentityProvider{}
	ids.set(ident(101, ps[0]))
	rf := newRecordingFactory()
	m, err := newMultiReader(ps, "hero", 0, rf.factory, ids)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ctx := context.Background()
	if _, err := m.Snapshot(ctx, nil, 10); err != nil {
		t.Fatal(err)
	}
	r101 := rf.get(101)

	ids.set(ident(101, ps[0]), ident(202, ps[1]))
	if _, err := m.Snapshot(ctx, nil, 10); err != nil {
		t.Fatal(err)
	}
	r202 := rf.get(202)
	assertSessionOrder(t, m.Sessions(), 101, 202)

	// 101 disappears, 202 remains reused (not recreated).
	ids.set(ident(202, ps[1]))
	if _, err := m.Snapshot(ctx, nil, 10); err != nil {
		t.Fatal(err)
	}
	if r101.closes != 1 {
		t.Fatalf("vanished reader closes = %d, want 1", r101.closes)
	}
	assertSessionOrder(t, m.Sessions(), 202)

	// PID reused by process with changed identity: close old reader; fail closed (unsupported_version).
	ids.set(winmem.ProcessIdentity{PID: 202, SizeOfImage: uint32(ps[1].SizeOfImage), FileVersion: "9.9.9"})
	_, err = m.Snapshot(ctx, nil, 10)
	assertErrorCode(t, err, "unsupported_version")
	if r202.closes != 1 {
		t.Fatalf("changed-identity reader closes = %d, want 1", r202.closes)
	}
	if len(m.Sessions()) != 0 {
		t.Fatalf("Sessions after identity change = %+v", m.Sessions())
	}
}

func TestMultiReaderActiveFailureReconnectAndAllFail(t *testing.T) {
	ps := testProfiles()
	ids := &fakeIdentityProvider{}
	ids.set(ident(101, ps[0]), ident(102, ps[0]))
	rf := newRecordingFactory()
	rf.onNew = func(pid uint32, r *fakeMultiReader) {
		if pid == 101 {
			r.snap.MainPlayer = &Unit{Name: "hero"}
		} else {
			r.snap.MainPlayer = &Unit{Name: "other"}
		}
	}
	m, err := newMultiReader(ps, "hero", 0, rf.factory, ids)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ctx := context.Background()
	if _, err := m.Snapshot(ctx, nil, 10); err != nil {
		t.Fatal(err)
	}
	if m.ProcessID() != 101 {
		t.Fatalf("initial primary = %d, want 101 (exact character)", m.ProcessID())
	}
	r101 := rf.get(101)
	r101.snapErr = errors.New("read failed for pid 101")
	r101.closeErr = errors.New("close failed detail")

	// Failed active reader is closed; surviving session remains viable.
	snap, err := m.Snapshot(ctx, nil, 10)
	if err != nil {
		t.Fatalf("expected surviving session to succeed, got %v", err)
	}
	if m.ProcessID() != 102 || snap.MainPlayer.Name != "other" {
		t.Fatalf("expected primary switch to 102, got %d", m.ProcessID())
	}
	if r101.closes != 1 || r101.snapCalls != 2 {
		t.Fatalf("failed reader closes=%d snapCalls=%d, want 1 and 2", r101.closes, r101.snapCalls)
	}
	assertSessionOrder(t, m.Sessions(), 102)

	// Next cycle reconnects failed PID with a fresh reader; better match (101) takes primary.
	if _, err := m.Snapshot(ctx, nil, 10); err != nil {
		t.Fatal(err)
	}
	if rf.get(101) == r101 {
		t.Fatal("expected a fresh reader for reconnect")
	}
	if m.ProcessID() != 101 {
		t.Fatalf("reconnected better session should become primary, got %d", m.ProcessID())
	}
	assertSessionOrder(t, m.Sessions(), 101, 102)

	// All readers fail -> core_read_failed and failed readers closed.
	for _, r := range rf.created {
		r.snapErr = errors.New("boom")
	}
	_, err = m.Snapshot(ctx, nil, 10)
	assertErrorCode(t, err, "core_read_failed")
	for _, r := range rf.created {
		if r.closes != 1 {
			t.Fatalf("reader pid %d closes = %d, want 1", r.pid, r.closes)
		}
	}
	if len(m.Sessions()) != 0 {
		t.Fatalf("Sessions after total failure = %+v", m.Sessions())
	}
}

func TestMultiReaderErrorCodesDiscoveryAndFactory(t *testing.T) {
	ps := testProfiles()
	ids := &fakeIdentityProvider{}
	rf := newRecordingFactory()
	m, err := newMultiReader(ps, "hero", 0, rf.factory, ids)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ctx := context.Background()

	// No D2R identities -> process_not_found.
	_, err = m.Snapshot(ctx, nil, 10)
	assertErrorCode(t, err, "process_not_found")

	// A real process-not-found sentinel maps to the dedicated safe code.
	ids.findErr = winmem.ErrProcessNotFound
	_, err = m.Snapshot(ctx, nil, 10)
	assertErrorCode(t, err, "process_not_found")
	ids.findErr = nil

	// Discovery error -> core_read_failed.
	ids.findErr = errors.New(`Toolhelp snapshot C:\Games\d2r.exe failed`)
	_, err = m.Snapshot(ctx, nil, 10)
	assertErrorCode(t, err, "core_read_failed")
	ids.findErr = nil

	// Explicit PID query failure (process gone) -> process_not_found and prior reader closed.
	expIDs := &fakeIdentityProvider{}
	expIDs.set(ident(55, ps[0]))
	rfExp := newRecordingFactory()
	me, err := newMultiReader(ps, "hero", 55, rfExp.factory, expIDs)
	if err != nil {
		t.Fatal(err)
	}
	defer me.Close()
	if _, err := me.Snapshot(ctx, nil, 10); err != nil {
		t.Fatal(err)
	}
	r55 := rfExp.get(55)
	expIDs.queryErr = errors.New("OpenProcess failed: access denied C:\\Games\\D2R.exe")
	_, err = me.Snapshot(ctx, nil, 10)
	assertErrorCode(t, err, "process_not_found")
	if r55.closes != 1 {
		t.Fatalf("explicit vanished reader closes = %d, want 1", r55.closes)
	}

	// Factory errors for matching readers all failing -> core_read_failed.
	ids.set(ident(60, ps[0]))
	rf.err = errors.New("factory attach failure")
	mf, err := newMultiReader(ps, "hero", 0, rf.factory, ids)
	if err != nil {
		t.Fatal(err)
	}
	defer mf.Close()
	_, err = mf.Snapshot(ctx, nil, 10)
	assertErrorCode(t, err, "core_read_failed")
}

func TestMultiReaderSessionsImmutableAndPublishedFresh(t *testing.T) {
	ps := testProfiles()
	ids := &fakeIdentityProvider{}
	ids.set(ident(30, ps[0]), ident(10, ps[0]), ident(20, ps[0]))
	rf := newRecordingFactory()
	m, err := newMultiReader(ps, "hero", 0, rf.factory, ids)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ctx := context.Background()
	if _, err := m.Snapshot(ctx, nil, 10); err != nil {
		t.Fatal(err)
	}
	first := m.Sessions()
	assertSessionOrder(t, first, 10, 20, 30)

	// Mutating returned slice must not mutate internal state or future returns.
	first[0].ProcessID = 999
	first[0].Build = "mutated"
	first[0].Primary = false
	second := m.Sessions()
	assertSessionOrder(t, second, 10, 20, 30)
	if second[0].Build == "mutated" {
		t.Fatal("Sessions() returned mutable internal slice storage")
	}
	snapshotCopy := second[0]

	// A subsequent poll publishes a fresh slice and does not mutate previously returned values.
	if _, err := m.Snapshot(ctx, nil, 10); err != nil {
		t.Fatal(err)
	}
	third := m.Sessions()
	assertSessionOrder(t, third, 10, 20, 30)
	if second[0].ProcessID != snapshotCopy.ProcessID || second[0].Build != snapshotCopy.Build || second[0].Primary != snapshotCopy.Primary || second[0].Snapshot.SnapshotID != snapshotCopy.Snapshot.SnapshotID {
		t.Fatalf("previous Sessions() result mutated: %+v != %+v", second[0], snapshotCopy)
	}
}

func TestMultiReaderCloseIdempotentAndReuse(t *testing.T) {
	ps := testProfiles()
	ids := &fakeIdentityProvider{}
	ids.set(ident(101, ps[0]), ident(102, ps[1]))
	rf := newRecordingFactory()
	m, err := newMultiReader(ps, "hero", 0, rf.factory, ids)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := m.Snapshot(ctx, nil, 10); err != nil {
		t.Fatal(err)
	}
	r101, r102 := rf.get(101), rf.get(102)
	r101.closeErr = errors.New("close 101 failed")

	if err := m.Close(); err == nil {
		t.Fatal("expected first Close to report close error")
	}
	if r101.closes != 1 || r102.closes != 1 {
		t.Fatalf("closes = %d, %d, want 1, 1", r101.closes, r102.closes)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("second Close = %v, want nil", err)
	}
	if r101.closes != 1 || r102.closes != 1 {
		t.Fatal("second Close closed readers again")
	}

	// Close followed by Snapshot reattaches (worker calls Close after poll errors).
	if _, err := m.Snapshot(ctx, nil, 10); err != nil {
		t.Fatalf("Snapshot after Close: %v", err)
	}
	if rf.get(101) == r101 || r101.snapCalls != 1 {
		t.Fatal("expected fresh readers after Close reuse")
	}
	_ = m.Close()

	var nilM *MultiReader
	if err := nilM.Close(); err != nil {
		t.Fatal(err)
	}
	_ = nilM.Sessions()
}

func TestMultiReaderConcurrentAccess(t *testing.T) {
	ps := testProfiles()
	ids := &fakeIdentityProvider{}
	ids.set(ident(1, ps[0]), ident(2, ps[1]))
	m, err := newMultiReader(ps, "hero", 0, newRecordingFactory().factory, ids)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if (i+j)%7 == 0 {
					_ = m.Close()
					continue
				}
				_, _ = m.Snapshot(context.Background(), nil, 1)
				_ = m.ActiveProfile()
				_ = m.ProcessID()
				_ = m.Sessions()
			}
		}(i)
	}
	wg.Wait()
	_ = m.Close()
}

func TestMultiReaderExplicitVanishReconnectAndAutoDiscoveryFailureWithViableReader(t *testing.T) {
	ps := testProfiles()
	ctx := context.Background()

	// Explicit PID vanishes -> process_not_found; reappears -> reconnect with fresh reader.
	expIDs := &fakeIdentityProvider{}
	expIDs.set(ident(88, ps[0]))
	rfExp := newRecordingFactory()
	me, err := newMultiReader(ps, "hero", 88, rfExp.factory, expIDs)
	if err != nil {
		t.Fatal(err)
	}
	defer me.Close()
	if _, err := me.Snapshot(ctx, nil, 10); err != nil {
		t.Fatal(err)
	}
	r1 := rfExp.get(88)
	expIDs.set()
	_, err = me.Snapshot(ctx, nil, 10)
	assertErrorCode(t, err, "process_not_found")
	if r1.closes != 1 {
		t.Fatalf("vanished explicit closes = %d, want 1", r1.closes)
	}
	expIDs.set(ident(88, ps[0]))
	if _, err := me.Snapshot(ctx, nil, 10); err != nil {
		t.Fatalf("explicit reconnect Snapshot: %v", err)
	}
	if rfExp.get(88) == r1 || me.ProcessID() != 88 {
		t.Fatal("expected fresh explicit reader after reconnect")
	}

	// Auto discovery transiently fails but an existing healthy reader is still viable.
	autoIDs := &fakeIdentityProvider{}
	autoIDs.set(ident(99, ps[1]))
	rfAuto := newRecordingFactory()
	ma, err := newMultiReader(ps, "hero", 0, rfAuto.factory, autoIDs)
	if err != nil {
		t.Fatal(err)
	}
	defer ma.Close()
	if _, err := ma.Snapshot(ctx, nil, 10); err != nil {
		t.Fatal(err)
	}
	autoIDs.findErr = errors.New("toolhelp transient failure")
	snap, err := ma.Snapshot(ctx, nil, 10)
	if err != nil || snap.Build != ps[1].Build {
		t.Fatalf("viable existing session during discovery error = %+v, %v", snap, err)
	}
	assertSessionOrder(t, ma.Sessions(), 99)
}
