package reader

import (
	"context"
	"errors"
	"sync"
	"testing"

	"d2rradar/internal/profile"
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

func testProfiles() []*profile.Profile {
	return []*profile.Profile{
		{Build: "3.4.95041", SizeOfImage: profile.Hex(0x279B000)},
		{Build: "3.4.95032", SizeOfImage: profile.Hex(0x279C000)},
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
		t.Fatalf("ProcessID = %d, want 4242", m.ProcessID())
	}
}

func TestMultiReaderProcessIDUsesActiveAutoAttach(t *testing.T) {
	m, err := newMultiReader(testProfiles(), "", 0, func(p *profile.Profile, _ string, _ uint32) (multiSnapshotReader, error) {
		return &fakeMultiReader{prof: p, pid: 4242}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := m.ProcessID(); got != 0 {
		t.Fatalf("ProcessID before attach = %d, want 0", got)
	}
	if _, err := m.Snapshot(context.Background(), nil, 1); err != nil {
		t.Fatal(err)
	}
	if got := m.ProcessID(); got != 4242 {
		t.Fatalf("ProcessID after auto attach = %d, want 4242", got)
	}
}

func TestMultiReaderFallbackAndActiveReuse(t *testing.T) {
	ps := testProfiles()
	var created []*fakeMultiReader
	factory := func(p *profile.Profile, character string, pid uint32) (multiSnapshotReader, error) {
		if character != "hero" || pid != 77 {
			t.Fatalf("factory args character=%q pid=%d", character, pid)
		}
		r := &fakeMultiReader{prof: p, pid: pid}
		if p.Build == "3.4.95041" {
			r.snapErr = errors.New("module SizeOfImage mismatch")
		} else {
			r.snap = Snapshot{SnapshotID: 9}
		}
		created = append(created, r)
		return r, nil
	}
	m, err := newMultiReader(ps, "hero", 77, factory)
	if err != nil {
		t.Fatalf("newMultiReader: %v", err)
	}
	ctx := context.Background()
	snap, err := m.Snapshot(ctx, nil, 10)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.Build != "3.4.95032" {
		t.Fatalf("snap.Build = %q, want 3.4.95032", snap.Build)
	}
	if m.ActiveProfile().Build != "3.4.95032" {
		t.Fatalf("ActiveProfile = %q", m.ActiveProfile().Build)
	}
	if len(created) != 2 || created[0].closes != 1 {
		t.Fatalf("expected failed first candidate closed once, got %+v", created)
	}

	// Next snapshot reuses active reader without calling factory again.
	snap, err = m.Snapshot(ctx, nil, 10)
	if err != nil || snap.Build != "3.4.95032" {
		t.Fatalf("second Snapshot = %v, %v", snap, err)
	}
	if len(created) != 2 {
		t.Fatalf("expected active reuse, got %d created", len(created))
	}
	if created[1].snapCalls != 2 {
		t.Fatalf("active snapCalls = %d, want 2", created[1].snapCalls)
	}

	// Active failure closes active and switches to another version.
	created[1].snapErr = errors.New("read failed")
	factory = func(p *profile.Profile, character string, pid uint32) (multiSnapshotReader, error) {
		r := &fakeMultiReader{prof: p, pid: pid, snap: Snapshot{SnapshotID: 10}}
		if p.Build == "3.4.95032" {
			r.snapErr = errors.New("still broken")
		}
		created = append(created, r)
		return r, nil
	}
	m.factory = factory
	snap, err = m.Snapshot(ctx, nil, 10)
	if err != nil || snap.Build != "3.4.95041" {
		t.Fatalf("switch Snapshot = %+v, %v", snap, err)
	}
	if created[1].closes != 1 {
		t.Fatalf("failed active closes = %d, want 1", created[1].closes)
	}
	if m.ActiveProfile().Build != "3.4.95041" {
		t.Fatalf("ActiveProfile after switch = %q", m.ActiveProfile().Build)
	}
}

func TestMultiReaderFactoryAndAllFailAndClose(t *testing.T) {
	ps := testProfiles()
	errFactory := errors.New("factory boom")
	m, err := newMultiReader(ps, "hero", 5, func(p *profile.Profile, _ string, _ uint32) (multiSnapshotReader, error) {
		return nil, errFactory
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Snapshot(context.Background(), nil, 10); !errors.Is(err, errFactory) {
		t.Fatalf("expected factory error, got %v", err)
	}
	if m.ActiveProfile() != ps[0] {
		t.Fatal("expected default ActiveProfile after failed attach")
	}

	var readers []*fakeMultiReader
	m2, err := newMultiReader(ps, "hero", 5, func(p *profile.Profile, _ string, _ uint32) (multiSnapshotReader, error) {
		r := &fakeMultiReader{prof: p, snapErr: errors.New("bad module"), closeErr: errors.New("close err")}
		readers = append(readers, r)
		return r, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m2.Snapshot(context.Background(), nil, 10); err == nil {
		t.Fatal("expected error when all candidates fail")
	}
	for i, r := range readers {
		if r.closes != 1 {
			t.Fatalf("reader %d closes = %d, want 1", i, r.closes)
		}
	}
	if err := m2.Close(); err != nil {
		t.Fatalf("Close with no active: %v", err)
	}

	// Close releases active once and is idempotent.
	single, _ := newMultiReader(ps, "hero", 5, func(p *profile.Profile, _ string, _ uint32) (multiSnapshotReader, error) {
		r := &fakeMultiReader{prof: p, closeErr: errors.New("close failed")}
		readers = append(readers, r)
		return r, nil
	})
	if _, err := single.Snapshot(context.Background(), nil, 10); err != nil {
		t.Fatal(err)
	}
	last := readers[len(readers)-1]
	if err := single.Close(); err == nil {
		t.Fatal("expected close error to propagate")
	}
	if err := single.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}
	if last.closes != 1 {
		t.Fatalf("active closes = %d, want 1", last.closes)
	}
}

func TestMultiReaderConcurrentAccess(t *testing.T) {
	ps := testProfiles()
	m, err := newMultiReader(ps, "", 1, func(p *profile.Profile, _ string, _ uint32) (multiSnapshotReader, error) {
		return &fakeMultiReader{prof: p}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%3 == 0 {
				_ = m.Close()
				return
			}
			_, _ = m.Snapshot(context.Background(), nil, 1)
			_ = m.ActiveProfile()
			_ = m.ProcessID()
		}(i)
	}
	wg.Wait()
	_ = m.Close()
}
