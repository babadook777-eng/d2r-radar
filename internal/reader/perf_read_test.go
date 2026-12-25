package reader

import (
	"context"
	"testing"

	"d2rradar/internal/profile"
)

func TestSnapshotReadsEachUnitAndCategoryHeadsOnce(t *testing.T) {
	w, p, m := newWorld(t)
	types := []uint32{0, 1, 2, 4, 5}
	wantBlockReads := map[uint64]int{}
	for typIdx, typ := range types {
		count := 3
		if typ == 0 {
			count = 2
		}
		for i := 0; i < count; i++ {
			addr := uint64(0x51000000 + typIdx*0x100000 + i*0x10000)
			w.placeUnit(typIdx*16+i, addr, typ, uint32(1000+typIdx*100+i), uint32(100+i))
			w.setPath(addr, uint16(10+i), uint16(20+i), uint32(5+i))
			if typ == 0 {
				nameAddr := addr + 0x4000
				w.m.cstr(nameAddr, "Player", int(p.Unit.PlayerNameMax))
				w.m.u64(addr+uint64(p.Unit.Fields["unitDataPtr"].Offset), nameAddr)
			}
			wantBlockReads[addr] = 0
		}
	}
	// Pointer globals for Ping/Expansion share a singleton in the default profile layout.
	base := w.base
	m.u64(base+uint64(p.Globals["Ping"].RVA), base+0x600000)

	blockReads := map[uint64]int{}
	innerRead := m.read
	mReader := func(addr uint64, size int) ([]byte, error) {
		for unitAddr := range wantBlockReads {
			if addr == unitAddr {
				blockReads[unitAddr]++
			}
		}
		return innerRead(addr, size)
	}
	r := newTestReader(p, m, "Player")
	r.readMem = mReader
	snap, err := r.Snapshot(context.Background(), types, 100)
	if err != nil {
		t.Fatal(err)
	}
	if snap.MainPlayer == nil {
		t.Fatal("expected main player")
	}
	for unitAddr := range wantBlockReads {
		if blockReads[unitAddr] != 1 {
			t.Errorf("unit block %#x read %d times, want exactly 1", unitAddr, blockReads[unitAddr])
		}
	}
	tableBase := base + uint64(p.Globals["UnitTable"].RVA)
	// Re-run counting category-0 bucket array head reads at tableBase.
	headReads := 0
	r.readMem = func(addr uint64, size int) ([]byte, error) {
		if addr == tableBase {
			headReads++
		}
		return innerRead(addr, size)
	}
	if _, err := r.Snapshot(context.Background(), types, 100); err != nil {
		t.Fatal(err)
	}
	if headReads != 1 {
		t.Errorf("category-0 bucket array (and preflight) at %#x read %d times, want 1", tableBase, headReads)
	}
}

func TestSnapshotDoesNotCacheDynamicStateAcrossSnapshots(t *testing.T) {
	w, p, m := newWorld(t)
	hero := uint64(0x52000000)
	w.placeUnit(0, hero, 0, 77, 2)
	w.setPath(hero, 111, 222, 17)
	w.m.cstr(hero+0x4000, "HeroOne", int(p.Unit.PlayerNameMax))
	w.m.u64(hero+uint64(p.Unit.Fields["unitDataPtr"].Offset), hero+0x4000)
	w.setStats(hero, [][3]int64{{0, int64(p.Stats.IDs["Life"]), 50 * 256}}, true)
	w.m.u16(hero+0x5000+uint64(p.Unit.MainFlags.Flag30Offset), 7)
	w.m.zeros(hero+0x5000, 0x100)
	w.m.u64(hero+uint64(p.Unit.Fields["inventoryPtr"].Offset), hero+0x5000)
	w.m.u16(hero+0x5000+uint64(p.Unit.MainFlags.Flag30Offset), uint16(p.Unit.MainFlags.LegacyValue))

	r := newTestReader(p, m, "HeroOne")
	s1, err := r.Snapshot(context.Background(), nil, 100)
	if err != nil || s1.MainPlayer == nil || s1.MainPlayer.Life != 50 {
		t.Fatalf("snapshot 1 unexpected: main=%+v err=%v", s1.MainPlayer, err)
	}
	lifeRec := stExLifeRecordAddr(hero+0x20000, p, 0)
	m.u32(lifeRec, 99*256)
	w.setPath(hero, 333, 444, 17)

	s2, err := r.Snapshot(context.Background(), nil, 100)
	if err != nil || s2.MainPlayer == nil {
		t.Fatalf("snapshot 2 failed: %v", err)
	}
	if s2.MainPlayer.Life != 99 || s2.MainPlayer.X != 333 || s2.MainPlayer.Y != 444 {
		t.Fatalf("dynamic values cached across snapshots: life=%d x=%d y=%d", s2.MainPlayer.Life, s2.MainPlayer.X, s2.MainPlayer.Y)
	}
}

func stExLifeRecordAddr(stEx uint64, p *profile.Profile, idx uint64) uint64 {
	return stEx + 0x1000 + idx*uint64(p.Stats.RecordSize) + 4
}

func TestFixedNativePairsBatchedIntoSingleReads(t *testing.T) {
	w, p, m := newWorld(t)
	unit := uint64(0x53000000)
	w.placeUnit(0, unit, 0, 42, 0)
	w.setPath(unit, 5, 6, 7)
	w.setStats(unit, [][3]int64{{0, int64(p.Stats.IDs["Life"]), 256 * 25}}, true)

	r := newTestReader(p, m, "")
	stEx := unit + 0x20000
	rangeCalls := 0
	inner := m.read
	r.readMem = func(addr uint64, size int) ([]byte, error) {
		start := stEx + uint64(p.Stats.FullPtr)
		if addr < start+16 && start < addr+uint64(size) {
			rangeCalls++
		}
		return inner(addr, size)
	}
	if _, warns := r.readStats(stEx); len(warns) != 0 {
		t.Fatalf("unexpected stats warnings: %v", warns)
	}
	if rangeCalls != 1 {
		t.Errorf("full stat ptr/count read in %d calls, want 1 batched read", rangeCalls)
	}

	sl := unit + 0x60000
	w.m.zeros(sl, 0x100)
	rangeCalls = 0
	leftOff, rightOff := uint64(p.Skills.LeftOffset), uint64(p.Skills.RightOffset)
	if leftOff > rightOff {
		leftOff, rightOff = rightOff, leftOff
	}
	r.readMem = func(addr uint64, size int) ([]byte, error) {
		start := sl + leftOff
		end := sl + rightOff + 8
		if addr < end && start < addr+uint64(size) {
			rangeCalls++
		}
		return inner(addr, size)
	}
	r.readLeftRightSkills(sl)
	if rangeCalls != 1 {
		t.Errorf("left/right skill slots read in %d calls, want 1 batched read", rangeCalls)
	}
}

func TestPairReadsFallbackForWideOrPartiallyUnmappedSpans(t *testing.T) {
	_, p, m := newWorld(t)
	base := uint64(0x54000000)
	m.zeros(base, 0x400)
	m.u64(base+0x10, 0x123456789abcdef0)
	m.u64(base+0x100, 0x0fedcba987654321)
	r := newTestReader(p, m, "")
	v1, e1, v2, e2 := r.readPairU64(base, 0x10, 0x100)
	if e1 != nil || e2 != nil || v1 != 0x123456789abcdef0 || v2 != 0x0fedcba987654321 {
		t.Fatalf("wide pair values wrong: %x %x %v %v", v1, v2, e1, e2)
	}

	m.u64(base+0x200, 0x1111111122222222)
	m.u64(base+0x208, 0x3333333344444444)
	m.failOn[base+0x208] = true
	_, _, _, eB := r.readPairU64(base, 0x200, 0x208)
	if eB == nil {
		t.Fatal("expected second field read error after batch fallback")
	}
	vRev1, eR1, vRev2, eR2 := r.readPairU64(base, 0x100, 0x10)
	if eR1 != nil || eR2 != nil || vRev1 != 0x0fedcba987654321 || vRev2 != 0x123456789abcdef0 {
		t.Fatalf("reversed pair values wrong: %x %x %v %v", vRev1, vRev2, eR1, eR2)
	}
}

func TestSnapshotItemsOnlyAndExactPlayerLimit(t *testing.T) {
	w, p, m := newWorld(t)
	for i := 0; i < 2; i++ {
		addr := uint64(0x55000000 + i*0x10000)
		w.placeUnit(i, addr, 0, uint32(500+i), 1)
		w.setPath(addr, uint16(10+i), uint16(20+i), 5)
		w.m.cstr(addr+0x4000, "HeroA", int(p.Unit.PlayerNameMax))
		w.m.u64(addr+uint64(p.Unit.Fields["unitDataPtr"].Offset), addr+0x4000)
	}
	for i := 0; i < 2; i++ {
		addr := uint64(0x56000000 + i*0x10000)
		w.placeUnit(i, addr, 4, uint32(700+i), 524)
		w.setPath(addr, 1, 2, 0)
		db := addr + 0x8000
		m.zeros(db, int(p.Items.ItemDataReadSize))
		m.u32(db+uint64(p.Items.QualityOffset), 1)
		m.u32(db+uint64(p.Items.OwnerNpcOffset), 1)
		m.u64(addr+uint64(p.Unit.Fields["unitDataPtr"].Offset), db)
	}
	r := newTestReader(p, m, "HeroA")
	snapItems, err := r.Snapshot(context.Background(), []uint32{4}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapItems.Units) != 2 {
		t.Fatalf("items-only snapshot units = %d, want 2", len(snapItems.Units))
	}

	snapLimit, err := r.Snapshot(context.Background(), []uint32{0}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapLimit.Units) != 2 {
		t.Fatalf("limit=2 players units = %d, want 2", len(snapLimit.Units))
	}
}
