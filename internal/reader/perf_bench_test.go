package reader

import (
	"context"
	"encoding/binary"
	"fmt"
	"testing"

	"d2rradar/internal/profile"
)

// benchMem is a sparse block-backed synthetic address space that counts native
// ReadBytes-equivalent calls and bytes requested, like RPM on a process handle.
type benchMem struct {
	blocks     map[uint64][]byte
	calls      int64
	bytes      int64
	allocBlock uint64
}

const benchBlockSize = uint64(0x10000)

func newBenchMem() *benchMem {
	return &benchMem{blocks: make(map[uint64][]byte), allocBlock: 0x70000000}
}

func (m *benchMem) alloc(n int) uint64 {
	if n <= 0 {
		n = 1
	}
	addr := (m.allocBlock + benchBlockSize - 1) &^ (benchBlockSize - 1)
	m.allocBlock = addr + uint64(n)
	for off := uint64(0); off < uint64(n); off += benchBlockSize {
		base := addr + off
		b := make([]byte, benchBlockSize)
		m.blocks[base>>16] = b
	}
	return addr
}

func (m *benchMem) put(addr uint64, data []byte) {
	for len(data) > 0 {
		idx := addr >> 16
		b, ok := m.blocks[idx]
		if !ok {
			b = make([]byte, benchBlockSize)
			m.blocks[idx] = b
		}
		off := addr & (benchBlockSize - 1)
		n := copy(b[off:], data)
		addr += uint64(n)
		data = data[n:]
	}
}

func (m *benchMem) u8(addr uint64, v uint8)   { m.put(addr, []byte{v}) }
func (m *benchMem) u16(addr uint64, v uint16) { m.put(addr, []byte{byte(v), byte(v >> 8)}) }
func (m *benchMem) u32(addr uint64, v uint32) {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	m.put(addr, b[:])
}
func (m *benchMem) u64(addr uint64, v uint64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	m.put(addr, b[:])
}

func (m *benchMem) read(addr uint64, size int) ([]byte, error) {
	m.calls++
	m.bytes += int64(size)
	out := make([]byte, size)
	rem := out
	for len(rem) > 0 {
		b, ok := m.blocks[addr>>16]
		if !ok {
			return nil, fmt.Errorf("unmapped synthetic read at %#x", addr)
		}
		off := addr & (benchBlockSize - 1)
		n := copy(rem, b[off:])
		addr += uint64(n)
		rem = rem[n:]
	}
	return out, nil
}

type benchWorldSpec struct {
	players  int
	monsters int
	objects  int
	items    int
	entrance int
}

func buildBenchReader(b *testing.B, spec benchWorldSpec) (*Reader, *benchMem) {
	b.Helper()
	loaded, err := profile.Load("../../profiles/3.4.95041.runtime.json")
	if err != nil {
		b.Fatal(err)
	}
	p := loaded.Clone()
	m := newBenchMem()
	base := uint64(0x10000000)
	// Map image/global span so direct globals and menu/quest/waypoint tables read cleanly.
	for page := base; page < base+0x2200000; page += benchBlockSize {
		m.blocks[page>>16] = make([]byte, benchBlockSize)
	}
	utAddr := base + uint64(p.Globals["UnitTable"].RVA)
	stride := uint64(p.UnitTable.CategoryStride)
	categoryHeads := func(typ uint32) uint64 { return utAddr + uint64(typ)*stride }

	nextUnitOff := uint64(p.Unit.Fields["nextUnit"].Offset)
	unitField := func(addr uint64, name string, val uint64) {
		f := p.Unit.Fields[name]
		switch f.Width() {
		case 1:
			m.u8(addr+uint64(f.Offset), uint8(val))
		case 2:
			m.u16(addr+uint64(f.Offset), uint16(val))
		case 4:
			m.u32(addr+uint64(f.Offset), uint32(val))
		default:
			m.u64(addr+uint64(f.Offset), val)
		}
	}
	tails := map[uint32]uint64{}
	link := func(typ uint32, addr uint64, bucket int) {
		head := categoryHeads(typ) + uint64(bucket*8)
		if tails[typ] != 0 {
			m.u64(tails[typ]+nextUnitOff, addr)
		} else {
			m.u64(head, addr)
		}
		tails[typ] = addr
	}

	ps := p.Paths
	st := p.Stats
	sk := p.Skills
	ic := p.Items

	putPath := func(typ uint32, id uint32) uint64 {
		path := m.alloc(0x2000)
		m.u16(path+uint64(ps.DynamicX), uint16(10+id%200))
		m.u16(path+uint64(ps.DynamicY), uint16(20+id%200))
		m.u16(path+uint64(ps.StaticX), uint16(30+id%200))
		m.u16(path+uint64(ps.StaticY), uint16(40+id%200))
		room := m.alloc(0x200)
		roomExt := m.alloc(0x200)
		level := m.alloc(0x1000)
		actMisc := m.alloc(0x1000)
		m.u64(path+uint64(ps.RoomOffset), room)
		m.u64(room+uint64(ps.RoomExtOffset), roomExt)
		m.u64(roomExt+uint64(ps.LevelOffset), level)
		m.u32(level+uint64(ps.AreaOffset), 4+id%40)
		m.u64(level+uint64(p.MapSeed.ActMiscOffset), actMisc)
		seed := uint32(10000 + id)
		endHash := seed*uint32(p.MapSeed.Multiplier) + uint32(p.MapSeed.Addend)
		m.u32(actMisc+uint64(p.MapSeed.InitHashOffset), seed^0x1234)
		m.u32(actMisc+uint64(p.MapSeed.EndHashOffset), endHash)
		return path
	}
	putStats := func(addr uint64, id uint32) {
		stEx := m.alloc(0x400)
		unitField(addr, "statsListExPtr", stEx)
		const n = 12
		recs := m.alloc(n * st.RecordSize)
		statIDs := []uint16{6, 7, 8, 9, 10, 11, 12, 13, 0, 1, 2, 3}
		for i := 0; i < n; i++ {
			ro := recs + uint64(i*st.RecordSize)
			m.u16(ro, 0)
			m.u16(ro+2, statIDs[i])
			val := int32(1000 + int(id))
			if i >= 6 && i <= 7 {
				val = 60 + int32(id%10)
			}
			m.u32(ro+4, uint32(val<<8))
		}
		m.u64(stEx+uint64(st.FullPtr), recs)
		m.u64(stEx+uint64(st.FullCount), n)
		m.u32(stEx+uint64(p.States.Offset), uint32(1<<6|1<<10))
	}
	putSkills := func(addr uint64, id uint32) {
		sl := m.alloc(0x100)
		unitField(addr, "skillListPtr", sl)
		leftPtr := m.alloc(0x10)
		rightPtr := m.alloc(0x10)
		leftTxt := m.alloc(0x10)
		rightTxt := m.alloc(0x10)
		m.u16(leftTxt, 6)
		m.u16(rightTxt, 49)
		m.u64(leftPtr, leftTxt)
		m.u64(rightPtr, rightTxt)
		m.u64(sl+uint64(sk.LeftOffset), leftPtr)
		m.u64(sl+uint64(sk.RightOffset), rightPtr)

		var prev uint64
		for i := 0; i < 6; i++ {
			node := m.alloc(0x80)
			txt := m.alloc(0x10)
			sid := uint16((int(id)+i)%200 + 1)
			m.u16(txt, sid)
			m.u64(node+uint64(sk.TextPtrOffset), txt)
			m.u16(node+uint64(sk.LevelOffset), uint16(10+i))
			m.u16(node+uint64(sk.QuantityOffset), 2)
			m.u16(node+uint64(sk.ChargesOffset), 0)
			if prev != 0 {
				m.u64(prev+uint64(sk.NextOffset), node)
			} else {
				m.u64(sl+uint64(sk.HeadOffset), node)
			}
			prev = node
		}
	}

	uid := uint32(1)
	makeUnit := func(typ uint32, i int) uint64 {
		addr := m.alloc(int(p.Unit.ReadSize))
		unitField(addr, "unitType", uint64(typ))
		txt := uint64(100 + i%300)
		if typ == 4 {
			txt = uint64(100 + i%20)
		}
		unitField(addr, "txtFileNo", txt)
		unitField(addr, "unitID", uint64(uid))
		unitField(addr, "mode", map[uint32]uint64{0: 5, 1: 5, 2: 1, 4: 0}[typ])
		unitField(addr, "class", uint64(i%7))
		// Distribute nodes round-robin across configured buckets.
		link(typ, addr, int(uint64(i)%uint64(p.UnitTable.Buckets)))
		unitID := uid
		uid++
		if typ == 0 || typ == 1 || typ == 2 || typ == 4 {
			unitField(addr, "pathPtr", putPath(typ, unitID))
		}
		if typ == 0 {
			dataPtr := m.alloc(64)
			name := fmt.Sprintf("Hero%04d", i)
			buf := make([]byte, 32)
			copy(buf, name)
			m.put(dataPtr, buf)
			unitField(addr, "unitDataPtr", dataPtr)
			inv := m.alloc(0x200)
			unitField(addr, "inventoryPtr", inv)
			if i == 0 {
				mf := p.Unit.MainFlags
				m.u16(inv+uint64(mf.Flag30Offset), uint16(mf.LegacyValue))
			}
			putStats(addr, unitID)
			putSkills(addr, unitID)
		} else if typ == 1 {
			putStats(addr, unitID)
			putSkills(addr, unitID)
		} else if typ == 4 {
			unitField(addr, "mode", uint64(i%5))
			db := m.alloc(int(ic.ItemDataReadSize))
			unitField(addr, "unitDataPtr", db)
			m.u32(db+uint64(ic.QualityOffset), 4)
			m.u32(db+uint64(ic.OwnerNpcOffset), 1)
			m.u8(db+uint64(ic.InvPageOffset), uint8(i%4))
		}
		return addr
	}

	for i := 0; i < spec.players; i++ {
		makeUnit(0, i)
	}
	for i := 0; i < spec.monsters; i++ {
		makeUnit(1, i)
	}
	for i := 0; i < spec.objects; i++ {
		makeUnit(2, i)
	}
	for i := 0; i < spec.items; i++ {
		makeUnit(4, i)
	}
	for i := 0; i < spec.entrance; i++ {
		makeUnit(5, i)
	}

	// Client globals: point Ping/Expansion client singletons and hotbar globals at mapped structs.
	clientStruct := m.alloc(0x1000)
	m.u8(clientStruct+uint64(p.Client.ExpansionOffset), 1)
	m.u32(clientStruct+uint64(p.Client.PingOffset), 42)
	for _, g := range p.Globals {
		gAddr := base + uint64(g.RVA)
		switch g.Access {
		case "pointer":
			m.u64(gAddr, clientStruct)
		case "doublePointer":
			m.u64(gAddr, clientStruct)
		}
	}
	m.u8(base+uint64(p.Globals["LegacyGraphics"].RVA), 1)
	uiBase := base + uint64(p.Globals["UIArrayBase"].RVA)
	m.u8(uiBase+uint64(p.Client.Menus["MercInventory"]), 0)

	r := &Reader{
		p:             p,
		characterName: "Hero0000",
		base:          base,
		readMem:       m.read,
		shiftByID:     shiftMap(p),
	}
	return r, m
}

func runSnapshotBench(b *testing.B, types []uint32, minUnits int) {
	r, m := buildBenchReader(b, benchWorldSpec{players: 32, monsters: 120, objects: 60, items: 180, entrance: 20})
	ctx := context.Background()
	snap, err := r.Snapshot(ctx, types, 1024)
	if err != nil {
		b.Fatal(err)
	}
	if snap.MainPlayer == nil || len(snap.Units) < minUnits || snap.Client.FPS == nil {
		b.Fatalf("weak synthetic snapshot fixture: main=%v units=%d warnings=%v", snap.MainPlayer != nil, len(snap.Units), snap.Warnings)
	}
	b.ResetTimer()
	var totalCalls, totalBytes int64
	for i := 0; i < b.N; i++ {
		m.calls, m.bytes = 0, 0
		snap, err := r.Snapshot(ctx, types, 1024)
		if err != nil {
			b.Fatal(err)
		}
		if snap.MainPlayer == nil || snap.MainPlayer.Life == 0 {
			b.Fatal("lost main stats during benchmark")
		}
		totalCalls += m.calls
		totalBytes += m.bytes
	}
	b.StopTimer()
	b.ReportMetric(float64(totalCalls)/float64(b.N), "read_calls/op")
	b.ReportMetric(float64(totalBytes)/float64(b.N), "read_bytes/op")
}

func BenchmarkSnapshotReaderSynthetic(b *testing.B) {
	runSnapshotBench(b, nil, 300)
}

func BenchmarkSnapshotReaderItemsOnly(b *testing.B) {
	runSnapshotBench(b, []uint32{4}, 150)
}
