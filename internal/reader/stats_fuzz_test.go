package reader

import (
	"context"
	"encoding/binary"
	"fmt"
	"sync"
	"testing"
	"time"

	"d2rradar/internal/profile"
)

var (
	fuzzRelProfOnce sync.Once
	fuzzRelProf     *profile.Profile
	fuzzRelProfErr  error
)

func fuzzRelLoadProfile() (*profile.Profile, error) {
	fuzzRelProfOnce.Do(func() {
		p, err := profile.Load("../../profiles/3.4.95041.runtime.json")
		if err != nil {
			fuzzRelProfErr = err
			return
		}
		// Keep fuzz iterations fast while exercising cycle, bucket, node and stat caps.
		p.UnitTable.Buckets = 4
		p.UnitTable.MaxNodesPerBucket = 32
		p.Stats.MaxCount = 128
		p.Skills.MaxNodes = 32
		p.Unit.PlayerNameMax = 32
		fuzzRelProf = p
	})
	return fuzzRelProf, fuzzRelProfErr
}

func FuzzStatRecordsStatesAndBounds(f *testing.F) {
	f.Add([]byte{1, 0, 7, 0, 0x00, 0x10, 0x00, 0x00}, 8, uint32(4), uint32(4))
	f.Add([]byte{0xff, 0xff, 0x02, 0x00, 0xff, 0xff, 0xff, 0xff}, 8, uint32(63), uint32(3))
	f.Add([]byte{}, 0, uint32(0), uint32(0))

	f.Fuzz(func(t *testing.T, buf []byte, recordSize int, shiftRaw uint32, wordsRaw uint32) {
		if recordSize < 0 || recordSize > 256 || len(buf) > 65536 {
			return
		}
		shift := map[uint16]uint{7: uint(shiftRaw % 64)}
		stats := parseStatRecords(buf, recordSize, shift)
		wantCount := 0
		if recordSize >= 8 {
			wantCount = len(buf) / recordSize
		}
		if len(stats) != wantCount {
			t.Fatalf("stat count = %d, want %d (len=%d recSize=%d)", len(stats), wantCount, len(buf), recordSize)
		}
		for i, s := range stats {
			off := i * recordSize
			layer := binary.LittleEndian.Uint16(buf[off:])
			id := binary.LittleEndian.Uint16(buf[off+2:])
			raw := int32(binary.LittleEndian.Uint32(buf[off+4:]))
			wantVal := raw
			if id == 7 {
				wantVal = raw >> uint(shiftRaw%64)
			}
			if s.Layer != layer || s.ID != id || s.Raw != raw || s.Value != wantVal {
				t.Fatalf("record %d mismatch: %+v", i, s)
			}
		}

		words := int(wordsRaw % 129) // valid non-negative domain (profile validation bounds words to 1..64)
		masks, ids := parseStates(buf, words)
		wantWords := words
		if maxW := len(buf) / 4; wantWords > maxW {
			wantWords = maxW
		}
		if len(masks) != wantWords {
			t.Fatalf("state words = %d, want %d", len(masks), wantWords)
		}
		wantIDs := 0
		for _, w := range masks {
			for b := 0; b < 32; b++ {
				if w&(1<<uint(b)) != 0 {
					wantIDs++
				}
			}
		}
		if len(ids) != wantIDs {
			t.Fatalf("state ids len = %d, want %d", len(ids), wantIDs)
		}
		for i := 1; i < len(ids); i++ {
			if ids[i] <= ids[i-1] {
				t.Fatalf("state ids not strictly ascending: %v", ids)
			}
		}

		// validStatList must reject zero ptr/count and enforce count/maxCount caps without dividing by zero.
		if recordSize == 0 {
			return
		}
		for _, ptr := range []uint64{0, 1, 0x100000} {
			for _, count := range []uint64{0, 1, 1000} {
				got := validStatList(ptr, count, 1000, recordSize)
				want := ptr != 0 && count > 0 && count <= 1000 && count <= uint64(64<<20)/uint64(recordSize)
				if got != want {
					t.Fatalf("validStatList(%d,%d,1000,%d)=%v want %v", ptr, count, recordSize, got, want)
				}
			}
		}
	})
}

func fuzzRelSeedArena(p *profile.Profile) []byte {
	const arenaSize = uint64(1 << 20)
	arena := make([]byte, arenaSize)
	base := uint64(0x20000000)
	put64 := func(off, v uint64) { binary.LittleEndian.PutUint64(arena[off:], v) }
	put32 := func(off uint64, v uint32) { binary.LittleEndian.PutUint32(arena[off:], v) }
	put16 := func(off uint64, v uint16) { binary.LittleEndian.PutUint16(arena[off:], v) }

	// UnitTable global is overridden to a direct RVA at tableOff in the fuzz target.
	tableOff := uint64(0x10000)

	unitAddr := base + 0x40000
	pathAddr := base + 0x50000
	stExAddr := base + 0x60000
	recAddr := base + 0x68000
	skillListAddr := base + 0x70000
	skillNodeAddr := base + 0x71000
	skillTxtAddr := base + 0x72000

	// Bucket 0 chain: node -> itself (cycle must terminate).
	ut := p.UnitTable
	catBase := tableOff + 0
	put64(catBase, unitAddr)

	ub := uint64(0x40000)
	put32(ub+uint64(p.Unit.Fields["unitType"].Offset), 0)
	put32(ub+uint64(p.Unit.Fields["unitID"].Offset), 123)
	nextField := p.Unit.Fields[ut.NextField]
	put64(ub+uint64(nextField.Offset), unitAddr) // self-cycle
	put64(ub+uint64(p.Unit.Fields["pathPtr"].Offset), pathAddr)
	put64(ub+uint64(p.Unit.Fields["statsListExPtr"].Offset), stExAddr)
	put64(ub+uint64(p.Unit.Fields["skillListPtr"].Offset), skillListAddr)
	put64(ub+uint64(p.Unit.Fields["inventoryPtr"].Offset), base+0x78000)
	dataOff := uint64(0x73000)
	copy(arena[dataOff:], "FuzzHero\x00")
	put64(ub+uint64(p.Unit.Fields["unitDataPtr"].Offset), base+dataOff)

	// Path block with coordinates and room->roomExt->level chain inside arena.
	ps := p.Paths
	put16(0x50000+uint64(ps.DynamicX), 100)
	put16(0x50000+uint64(ps.DynamicY), 200)
	put64(0x50000+uint64(ps.RoomOffset), base+0x54000)
	put64(0x54000+uint64(ps.RoomExtOffset), base+0x55000)
	put64(0x55000+uint64(ps.LevelOffset), base+0x56000)
	put32(0x56000+uint64(ps.AreaOffset), 1)

	// StatListEx full list with 4 records (ID 0 strength, ID 7 life etc.).
	s := p.Stats
	put64(0x60000+uint64(s.FullPtr), recAddr)
	put64(0x60000+uint64(s.FullCount), 4)
	for i := 0; i < 4; i++ {
		rec := 0x68000 + uint64(i*8)
		put16(rec, 0)
		put16(rec+2, uint16(i))
		put32(rec+4, uint32(50+i))
	}

	// Skill list with self-cyclic node.
	put64(0x70000+uint64(p.Skills.HeadOffset), skillNodeAddr)
	put64(0x71000+uint64(p.Skills.NextOffset), skillNodeAddr)
	put64(0x71000+uint64(p.Skills.TextPtrOffset), skillTxtAddr)
	put16(0x72000, 10)

	return arena
}

func TestFuzzSeedArenaReachesDeepTraversal(t *testing.T) {
	p, err := fuzzRelLoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	snap, err := fuzzRelRunArenaSnapshot(p, fuzzRelSeedArena(p))
	if err != nil {
		t.Fatalf("seed arena snapshot failed: %v", err)
	}
	if snap.MainPlayer == nil || snap.MainPlayer.Name != "FuzzHero" {
		t.Fatalf("seed arena did not resolve main player from unitData C-string: %+v", snap.MainPlayer)
	}
	if len(snap.MainPlayer.Stats) != 4 || len(snap.MainPlayer.SkillList) != 1 {
		t.Fatalf("expected seeded stat and skill traversal: %+v", snap.MainPlayer)
	}
}

func fuzzRelRunArenaSnapshot(p *profile.Profile, arena []byte) (Snapshot, error) {
	base := uint64(0x20000000)
	pClone := *p
	// Map the UnitTable global directly into the fuzz arena so preflight and bucket walks always execute.
	utGlobal := pClone.Globals[pClone.UnitTable.Global]
	utGlobal.RVA = profile.Hex(0x10000)
	utGlobal.Access = "direct"
	pClone.Globals = map[string]profile.Global{pClone.UnitTable.Global: utGlobal}
	arenaSize := uint64(len(arena))
	readMem := func(addr uint64, size int) ([]byte, error) {
		if size < 0 || addr < base {
			return nil, fmt.Errorf("unmapped")
		}
		off := addr - base
		if off > arenaSize || uint64(size) > arenaSize-off {
			return nil, fmt.Errorf("unmapped read")
		}
		out := make([]byte, size)
		copy(out, arena[off:off+uint64(size)])
		return out, nil
	}
	r := &Reader{
		p:             &pClone,
		characterName: "FuzzHero",
		base:          base,
		shiftByID:     shiftMap(&pClone),
		readMem:       readMem,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return r.Snapshot(ctx, []uint32{0, 1}, 32)
}

func FuzzSnapshotTraversalOverFuzzedMemory(f *testing.F) {
	p, err := fuzzRelLoadProfile()
	if err != nil {
		f.Fatal(err)
	}
	seed := fuzzRelSeedArena(p)
	f.Add(seed)
	f.Add([]byte{0xff, 0xff, 0xff, 0xff})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4<<20 {
			return
		}
		arena := make([]byte, len(seed))
		copy(arena, data)
		snap, err := fuzzRelRunArenaSnapshot(p, arena)
		if err != nil {
			return // bounded read/preflight failures on corrupt memory are expected
		}
		if len(snap.Units) > 32 {
			t.Fatalf("unit limit exceeded: %d", len(snap.Units))
		}
		if len(snap.Warnings) > maxSnapshotWarns {
			t.Fatalf("warnings not capped/deduped: %d", len(snap.Warnings))
		}
		if snap.Build != p.Build {
			t.Fatalf("snapshot build changed: %s", snap.Build)
		}
	})
}
