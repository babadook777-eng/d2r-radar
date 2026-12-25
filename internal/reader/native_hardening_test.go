package reader

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"d2rradar/internal/profile"
	"d2rradar/internal/winmem"
)

func TestGlobalAddrCacheSeparatesAccessSemanticsAtSharedSlot(t *testing.T) {
	p := mustProfile(t)
	m := newFakeMem()
	const (
		base    = uint64(0x10000000)
		slotRVA = uint64(0x5000)
		lvl1    = uint64(0x20000000)
		final   = uint64(0x30000000)
	)
	slot := base + slotRVA
	m.u64(slot, lvl1)
	m.u64(lvl1, final)

	for _, order := range [][2]string{{"pointer", "doublePointer"}, {"doublePointer", "pointer"}} {
		r := &Reader{p: p, base: base, readMem: m.read}
		sess := &snapshotSession{slots: make(map[slotCacheKey]uint64)}
		for _, access := range order {
			got, err := r.globalAddr(profile.Global{RVA: profile.Hex(slotRVA), Access: access}, sess)
			if err != nil {
				t.Fatalf("access %s: %v", access, err)
			}
			want := lvl1
			if access == "doublePointer" {
				want = final
			}
			if got != want {
				t.Fatalf("order %v access %s resolved %#x, want %#x", order, access, got, want)
			}
		}
	}
}

func TestReadWaypointsRejectsShortBufferWithoutPanic(t *testing.T) {
	for _, tc := range []struct {
		name     string
		readSize profile.Hex
		readLen  int
	}{
		{"readSize one", 1, 1},
		{"short read result", 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := mustProfile(t)
			p.Waypoints.ReadSize = tc.readSize
			p.Waypoints.MaskOffset = 0
			p.Waypoints.MaskBytes = 1
			p.Waypoints.HeaderByte0 = 0
			g := p.Globals[p.Waypoints.Global]
			g.Access = "direct"
			g.RVA = 0x700000
			p.Globals[p.Waypoints.Global] = g

			r := &Reader{p: p, base: 0, readMem: func(addr uint64, size int) ([]byte, error) {
				return make([]byte, tc.readLen), nil
			}}
			defer func() {
				if rec := recover(); rec != nil {
					t.Fatalf("readWaypoints panicked: %v", rec)
				}
			}()
			_, warns := r.readWaypoints()
			if len(warns) == 0 || !strings.Contains(warns[0], "short") {
				t.Fatalf("expected short-buffer warning, got %v", warns)
			}
		})
	}
}

func TestFieldAndKeyBindingOffsetsDoNotWrap(t *testing.T) {
	t.Run("fieldValue max offset", func(t *testing.T) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("fieldValue panicked: %v", r)
			}
		}()
		if got := fieldValue(make([]byte, 16), profile.Field{Offset: profile.Hex(^uint64(0)), Type: "u64"}); got != 0 {
			t.Fatalf("fieldValue returned %#x for overflowing offset", got)
		}
	})
	t.Run("keybinding max stride", func(t *testing.T) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("decodeActionKeyBindings panicked: %v", r)
			}
		}()
		cfg := profile.KeyBindingsConfig{
			RawRecordCount: 3, RawRecordStride: profile.Hex(^uint64(0) >> 1), ActionIDCount: 2,
			ActionIDs: map[string]uint32{"a": 0}, SkillSlotActionIDs: map[string]uint32{"s": 1},
		}
		_ = decodeActionKeyBindings(make([]byte, 16), cfg)
	})
}

func TestPreflightFailureResetsRealHandleButPreservesFakeSeam(t *testing.T) {
	p := mustProfile(t)
	unitTable := p.Globals["UnitTable"]
	unitTable.Access = "direct"
	unitTable.RVA = 0x10
	p.Globals["UnitTable"] = unitTable

	t.Run("real handle closed and reset", func(t *testing.T) {
		proc, err := winmem.OpenPID(uint32(os.Getpid()), "")
		if err != nil {
			t.Fatalf("open self: %v", err)
		}
		defer proc.Close()
		r := &Reader{p: p, proc: proc, base: 1}
		_, err = r.Snapshot(context.Background(), nil, 1)
		if err == nil || !strings.Contains(err.Error(), "core UnitTable read failed") {
			t.Fatalf("Snapshot error = %v, want core preflight failure", err)
		}
		if r.proc != nil || r.base != 0 {
			t.Fatalf("real handle state retained after preflight failure: proc=%p base=%#x", r.proc, r.base)
		}
		if _, err := proc.ReadUint8(uintptr(proc.Base())); err == nil || !strings.Contains(err.Error(), "process handle is closed") {
			t.Fatalf("process handle was not closed: %v", err)
		}
		// A retry with an unopenable PID must go through attach again rather than
		// reusing the dead handle.
		r.pid = 0xffffffff
		if _, err := r.Snapshot(context.Background(), nil, 1); err == nil || !strings.Contains(err.Error(), "attach failed") {
			t.Fatalf("retry did not re-attach cleanly: %v", err)
		}
	})

	t.Run("fake read seam unchanged", func(t *testing.T) {
		proc, err := winmem.OpenPID(uint32(os.Getpid()), "")
		if err != nil {
			t.Fatalf("open self: %v", err)
		}
		defer proc.Close()
		r := &Reader{
			p: p, proc: proc, base: 0x1234,
			readMem: func(uint64, int) ([]byte, error) { return nil, errors.New("synthetic preflight failure") },
		}
		_, err = r.Snapshot(context.Background(), nil, 1)
		if err == nil {
			t.Fatal("expected preflight error")
		}
		if r.proc != proc || r.base != 0x1234 {
			t.Fatalf("fake seam handle state modified: proc=%p base=%#x", r.proc, r.base)
		}
		if _, err := proc.ReadUint8(uintptr(proc.Base())); err != nil {
			t.Fatalf("fake seam closed real handle: %v", err)
		}
	})
}
