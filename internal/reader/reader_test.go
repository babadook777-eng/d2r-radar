package reader

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"d2rradar/internal/profile"
)

// fakeMem is a sparse byte-addressable memory fixture; reads touching unmapped
// addresses fail, mimicking partial ReadProcessMemory failures.
type fakeMem struct {
	b      map[uint64]byte
	reads  int
	failOn map[uint64]bool
}

func newFakeMem() *fakeMem {
	return &fakeMem{b: make(map[uint64]byte), failOn: make(map[uint64]bool)}
}

func (m *fakeMem) put(addr uint64, b []byte) {
	for i, v := range b {
		m.b[addr+uint64(i)] = v
	}
}

func (m *fakeMem) zeros(addr uint64, n int) { m.put(addr, make([]byte, n)) }

func (m *fakeMem) u8(addr uint64, v uint8) { m.b[addr] = v }
func (m *fakeMem) u16(addr uint64, v uint16) {
	m.put(addr, []byte{byte(v), byte(v >> 8)})
}
func (m *fakeMem) u32(addr uint64, v uint32) {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	m.put(addr, b)
}
func (m *fakeMem) u64(addr uint64, v uint64) {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, v)
	m.put(addr, b)
}

func (m *fakeMem) read(addr uint64, size int) ([]byte, error) {
	m.reads++
	if size < 0 {
		return nil, errors.New("negative read")
	}
	out := make([]byte, size)
	for i := 0; i < size; i++ {
		v, ok := m.b[addr+uint64(i)]
		if !ok || m.failOn[addr+uint64(i)] {
			return nil, fmt.Errorf("unmapped read at %#x size %d (byte %d)", addr, size, i)
		}
		out[i] = v
	}
	return out, nil
}

func (m *fakeMem) cstr(addr uint64, s string, max int) {
	buf := make([]byte, max)
	copy(buf, s)
	m.put(addr, buf)
}

func mustProfile(t *testing.T) *profile.Profile {
	t.Helper()
	p, err := profile.Load("../../profiles/3.4.95041.runtime.json")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// customProfile shifts offsets away from canonical 3.4.95041 values so tests catch
// any hardcoded offset or version address in the reader.
func customProfile(t *testing.T) *profile.Profile {
	t.Helper()
	p := mustProfile(t).Clone()
	p.Build = "7.7.77777"
	p.Unit.ReadSize = 0x400
	for name, f := range p.Unit.Fields {
		f.Offset += 0x40
		p.Unit.Fields[name] = f
	}
	p.UnitTable.CategoryStride = 0x800
	p.Unit.ObjectTxtMask = 0xFF
	p.Unit.MainFlags = profile.MainFlags{Flag30Offset: 0x50, Flag70Offset: 0x90, Mask: 0x4, LegacyValue: 7}

	p.Paths = profile.Paths{
		ReadSize: 0x100, DynamicX: 0x12, DynamicY: 0x1A, StaticX: 0x30, StaticY: 0x38,
		RoomOffset: 0x50, RoomExtOffset: 0x60, LevelOffset: 0x70, AreaOffset: 0x120,
	}

	p.Stats.BasePtr = 0x140
	p.Stats.BaseCount = 0x148
	p.Stats.FullPtr = 0x150
	p.Stats.FullCount = 0x158
	p.Stats.MaxCount = 64
	p.Stats.IDs["Level"] = 12
	p.Stats.IDs["Experience"] = 13

	p.States.Offset = 0x200
	p.States.Words = 4

	p.Skills = profile.Skills{
		HeadOffset: 0x10, NextOffset: 0x18, TextPtrOffset: 0x08, LevelOffset: 0x50,
		QuantityOffset: 0x58, ChargesOffset: 0x60, LeftOffset: 0x28, RightOffset: 0x30, MaxNodes: 8,
	}
	p.Client.PingOffset = 0x44
	p.Client.ExpansionOffset = 0x6C
	p.Client.HoverReadSize = 16
	p.Client.HoverFlagOffset = 0x04
	p.Client.HoverTypeOffset = 0x08
	p.Client.HoverIDOffset = 0x0C
	p.Client.MenuBufferSize = 0x200
	newMenus := make(map[string]profile.Hex, len(p.Client.Menus))
	for k, v := range p.Client.Menus {
		newMenus[k] = v + 0x20
	}
	p.Client.Menus = newMenus

	rvas := map[string]profile.Hex{
		"UnitTable": 0x3000000, "UIArrayBase": 0x3010000, "UI": 0x301000A,
		"Hover": 0x3020000, "Expansion": 0x3030000, "Ping": 0x3030000,
		"FPS": 0x3040000, "LegacyGraphics": 0x3050000,
	}
	for k, rva := range rvas {
		g := p.Globals[k]
		g.RVA = rva
		p.Globals[k] = g
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("custom profile invalid: %v", err)
	}
	return p
}

type worldBuilder struct {
	t    *testing.T
	p    *profile.Profile
	m    *fakeMem
	base uint64
}

func newWorld(t *testing.T) (*worldBuilder, *profile.Profile, *fakeMem) {
	p := customProfile(t)
	m := newFakeMem()
	base := uint64(0x10000000)
	w := &worldBuilder{t: t, p: p, m: m, base: base}
	utRVA := uint64(p.Globals["UnitTable"].RVA)
	m.zeros(base+utRVA, int(8*uint64(p.UnitTable.CategoryStride)*16))
	return w, p, m
}

func (w *worldBuilder) unitAddr(typ uint32) uint64 {
	return w.base + uint64(w.p.Globals["UnitTable"].RVA) + uint64(typ)*uint64(w.p.UnitTable.CategoryStride)
}

func (w *worldBuilder) putUnitFields(addr uint64, typ uint32, id uint32, txt uint32) {
	u := w.p.Unit
	w.m.zeros(addr, int(u.ReadSize))
	w.m.u32(addr+uint64(u.Fields["unitType"].Offset), typ)
	w.m.u32(addr+uint64(u.Fields["txtFileNo"].Offset), txt)
	w.m.u32(addr+uint64(u.Fields["unitID"].Offset), id)
	w.m.u32(addr+uint64(u.Fields["mode"].Offset), 3)
	w.m.u32(addr+uint64(u.Fields["class"].Offset), 2)
}

// placeUnit links a synthetic unit into the given category bucket head and populates fields.
func (w *worldBuilder) placeUnit(bucket int, addr uint64, typ uint32, id uint32, txt uint32) {
	w.putUnitFields(addr, typ, id, txt)
	w.m.u64(w.unitAddr(typ)+uint64(bucket*8), addr)
}

func (w *worldBuilder) linkNext(unitAddr, next uint64) {
	w.m.u64(unitAddr+uint64(w.p.Unit.Fields["nextUnit"].Offset), next)
}

var pathSeq uint64 = 0x20000000

func (w *worldBuilder) setPath(unitAddr uint64, x, y uint16, area uint32) uint64 {
	pathSeq += 0x10000
	path := pathSeq
	ps := w.p.Paths
	w.m.zeros(path, 0x5000)
	// Decoys at canonical 3.4.95041 offsets (0x02/0x06) to prove configured offsets win.
	w.m.u16(path+0x02, 999)
	w.m.u16(path+0x06, 999)
	w.m.u16(path+uint64(ps.DynamicX), x)
	w.m.u16(path+uint64(ps.DynamicY), y)
	w.m.u16(path+uint64(ps.StaticX), x)
	w.m.u16(path+uint64(ps.StaticY), y)
	room, roomExt, level := path+0x1000, path+0x2000, path+0x3000
	w.m.u64(path+uint64(ps.RoomOffset), room)
	w.m.u64(room+uint64(ps.RoomExtOffset), roomExt)
	w.m.u64(roomExt+uint64(ps.LevelOffset), level)
	w.m.u32(level+uint64(ps.AreaOffset), area)
	w.m.u64(unitAddr+uint64(w.p.Unit.Fields["pathPtr"].Offset), path)
	return path
}

func (w *worldBuilder) setStats(unitAddr uint64, records [][3]int64, full bool) {
	s := w.p.Stats
	stEx := unitAddr + 0x20000
	w.m.zeros(stEx, 0x400)
	w.m.u64(unitAddr+uint64(w.p.Unit.Fields["statsListExPtr"].Offset), stEx)
	recordsAddr := stEx + 0x1000
	for i, r := range records {
		rec := recordsAddr + uint64(i*8)
		w.m.u16(rec+0, uint16(r[0]))
		w.m.u16(rec+2, uint16(r[1]))
		w.m.u32(rec+4, uint32(int32(r[2])))
	}
	ptrOff, cntOff := s.BasePtr, s.BaseCount
	if full {
		ptrOff, cntOff = s.FullPtr, s.FullCount
	}
	if len(records) > 0 {
		w.m.u64(stEx+uint64(ptrOff), recordsAddr)
		w.m.u64(stEx+uint64(cntOff), uint64(len(records)))
	}
	stBuf := make([]byte, w.p.States.Words*4)
	binary.LittleEndian.PutUint32(stBuf[0:4], 0x5) // bits 0 and 2 -> state IDs 0, 2
	binary.LittleEndian.PutUint32(stBuf[4:8], 0x1) // word 1 bit 0 -> state ID 32
	w.m.put(stEx+uint64(w.p.States.Offset), stBuf)
}

func newTestReader(p *profile.Profile, m *fakeMem, name string) *Reader {
	return &Reader{
		p:             p,
		characterName: name,
		base:          0x10000000,
		readMem:       m.read,
		shiftByID:     shiftMap(p),
	}
}

func TestPureParsers(t *testing.T) {
	shift := map[uint16]uint{6: 8}
	buf := make([]byte, 16)
	binary.LittleEndian.PutUint16(buf[0:], 1)
	binary.LittleEndian.PutUint16(buf[2:], 6)
	neg300 := int32(-300)
	binary.LittleEndian.PutUint32(buf[4:], uint32(neg300)) // -300 >> 8 == -2
	binary.LittleEndian.PutUint16(buf[8:], 0)
	binary.LittleEndian.PutUint16(buf[10:], 6)
	binary.LittleEndian.PutUint32(buf[12:], 256*59)
	stats := parseStatRecords(buf, 8, shift)
	if len(stats) != 2 {
		t.Fatalf("expected 2 layer records, got %d", len(stats))
	}
	if stats[0].Layer != 1 || stats[0].Raw != -300 || stats[0].Value != -2 {
		t.Fatalf("layer/signed fixed point wrong: %+v", stats[0])
	}
	if stats[1].Layer != 0 || stats[1].Value != 59 {
		t.Fatalf("second layer wrong: %+v", stats[1])
	}

	masks, ids := parseStates([]byte{0x05, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x02, 0, 0, 0}, 4)
	if len(masks) != 4 || masks[0] != 5 || masks[3] != 2 {
		t.Fatalf("masks wrong: %v", masks)
	}
	wantIDs := []uint16{0, 2, 97}
	if fmt.Sprint(ids) != fmt.Sprint(wantIDs) {
		t.Fatalf("state IDs = %v want %v", ids, wantIDs)
	}

	ps := profile.Paths{DynamicX: 0x12, DynamicY: 0x1A, StaticX: 0x30, StaticY: 0x38}
	pb := make([]byte, 0x40)
	binary.LittleEndian.PutUint16(pb[0x12:], 123)
	binary.LittleEndian.PutUint16(pb[0x1A:], 456)
	binary.LittleEndian.PutUint16(pb[0x30:], 77)
	binary.LittleEndian.PutUint16(pb[0x38:], 88)
	if x, y, err := parsePathCoords(pb, ps, true); err != nil || x != 123 || y != 456 {
		t.Fatalf("dynamic coords: %d %d %v", x, y, err)
	}
	if x, y, err := parsePathCoords(pb, ps, false); err != nil || x != 77 || y != 88 {
		t.Fatalf("static coords: %d %d %v", x, y, err)
	}
	if _, _, err := parsePathCoords(pb[:0x15], ps, true); err == nil {
		t.Fatal("short dynamic path buffer must error")
	}

	mf := profile.MainFlags{Mask: 0x4, LegacyValue: 7}
	if !isNativeMain(7, 0, mf) || !isNativeMain(4, 0, mf) || !isNativeMain(1, 0xC, mf) {
		t.Fatal("expected native main flags to match mask/legacy")
	}
	if isNativeMain(1, 1, mf) {
		t.Fatal("flag 1 must not be main")
	}
	legacyOnly := profile.MainFlags{Mask: 0, LegacyValue: 3}
	if !isNativeMain(0, 3, legacyOnly) || isNativeMain(2, 0, legacyOnly) {
		t.Fatal("legacy-only flag check wrong")
	}

	if isReadyMain(nil) || isReadyMain(&Unit{UnitType: 1, UnitID: 1, X: 5, Y: 5, Area: 2}) ||
		isReadyMain(&Unit{UnitType: 0, UnitID: 0, X: 5, Y: 5, Area: 2}) ||
		isReadyMain(&Unit{UnitType: 0, UnitID: 5, X: 0, Y: 5, Area: 2}) ||
		isReadyMain(&Unit{UnitType: 0, UnitID: 5, X: 5, Y: 5, Area: 0}) {
		t.Fatal("unready main accepted")
	}
	if !isReadyMain(&Unit{UnitType: 0, UnitID: 5, X: 5, Y: 5, Area: 2}) {
		t.Fatal("ready main rejected")
	}
}

func TestSnapshotUsesCustomOffsetsAndClient(t *testing.T) {
	w, p, m := newWorld(t)

	hero := uint64(0x50000000)
	w.placeUnit(127, hero, 0, 77, 2)
	w.setPath(hero, 111, 222, 17)
	namePtr := hero + 0x4000
	w.m.cstr(namePtr, "HeroOne", int(p.Unit.PlayerNameMax))
	w.m.u64(hero+uint64(p.Unit.Fields["unitDataPtr"].Offset), namePtr)
	invHero := hero + 0x5000
	w.m.zeros(invHero, 0x200)
	w.m.u64(hero+uint64(p.Unit.Fields["inventoryPtr"].Offset), invHero)

	ids := p.Stats.IDs
	w.setStats(hero, [][3]int64{
		{0, int64(ids["Life"]), 59 * 256},
		{0, int64(ids["MaxLife"]), 100 * 256},
		{0, int64(ids["Mana"]), -256},
		{0, int64(ids["MaxMana"]), 50 * 256},
		{0, int64(ids["Stamina"]), 70 * 256},
		{0, int64(ids["MaxStamina"]), 80 * 256},
		{0, int64(ids["Level"]), 42},
		{0, int64(ids["Experience"]), 123456},
		{0, 39, -7},
		{1, 39, 11},
	}, true)

	sl := hero + 0x600000
	sn1, sn2, sn3, sn4, sn5 := sl+0x1000, sl+0x2000, sl+0x3000, sl+0x4000, sl+0x5000
	w.m.zeros(sl, 0x2000)
	w.m.u64(hero+uint64(p.Unit.Fields["skillListPtr"].Offset), sl)
	w.m.u64(sl+uint64(p.Skills.HeadOffset), sn1)
	sk := p.Skills
	type skSpec struct{ lvl, q, ch, id uint16 }
	specs := map[uint64]skSpec{
		sn1: {5, 2, 0, 10},
		sn2: {3, 8, 4, 10},
		sn3: {9, 1, 1, 20},
		sn4: {1, 1, 6, 30},
		sn5: {9, 9, 0, 30},
	}
	for addr, s := range specs {
		w.m.zeros(addr, 0x100)
		w.m.u16(addr+uint64(sk.LevelOffset), s.lvl)
		w.m.u16(addr+uint64(sk.QuantityOffset), s.q)
		w.m.u16(addr+uint64(sk.ChargesOffset), s.ch)
		txt := addr + 0x800
		w.m.u16(txt, s.id)
		w.m.u64(addr+uint64(sk.TextPtrOffset), txt)
	}
	w.m.u64(sn1+uint64(sk.NextOffset), sn2)
	w.m.u64(sn2+uint64(sk.NextOffset), sn3)
	w.m.u64(sn3+uint64(sk.NextOffset), sn4)
	w.m.u64(sn4+uint64(sk.NextOffset), sn5)
	w.m.u64(sn5+uint64(sk.NextOffset), sn1) // cycle across whole skill list

	other := uint64(0x50100000)
	w.placeUnit(3, other, 0, 88, 1)
	w.setPath(other, 10, 20, 5)
	invOther := other + 0x5000
	w.m.zeros(invOther, 0x200)
	w.m.u64(other+uint64(p.Unit.Fields["inventoryPtr"].Offset), invOther)
	w.m.u16(invOther+uint64(p.Unit.MainFlags.Flag30Offset), 7)
	w.m.cstr(other+0x4000, "OtherGuy", int(p.Unit.PlayerNameMax))
	w.m.u64(other+uint64(p.Unit.Fields["unitDataPtr"].Offset), other+0x4000)

	mon := uint64(0x50200000)
	w.placeUnit(0, mon, 1, 501, 300)
	w.setPath(mon, 333, 444, 0)

	obj := uint64(0x50300000)
	w.placeUnit(5, obj, 2, 601, 0x1234)
	objPath := w.setPath(obj, 55, 66, 0)
	m.u16(objPath+uint64(p.Paths.DynamicX), 888)
	m.u16(objPath+uint64(p.Paths.DynamicY), 888)

	// Wrong-type node linked into category 2 bucket 9 (unitType=1) must be filtered out.
	wrongType := uint64(0x50400000)
	w.putUnitFields(wrongType, 1, 602, 999)
	w.m.u64(w.unitAddr(2)+9*8, wrongType)

	item := uint64(0x50500000)
	w.placeUnit(9, item, 4, 701, 524)
	w.setPath(item, 12, 34, 0)

	base := w.base
	m.u32(base+uint64(p.Globals["FPS"].RVA), 144)
	m.u64(base+uint64(p.Globals["Ping"].RVA), base+0x600000)
	m.u32(base+0x600000+uint64(p.Client.PingOffset), 37)
	m.u64(base+uint64(p.Globals["Expansion"].RVA), base+0x600000)
	m.u8(base+0x600000+uint64(p.Client.ExpansionOffset), 1)
	m.u8(base+uint64(p.Globals["LegacyGraphics"].RVA), 1)

	uiBase := base + uint64(p.Globals["UIArrayBase"].RVA)
	m.zeros(uiBase, int(p.Client.MenuBufferSize))
	m.u8(uiBase+uint64(p.Client.Menus["Inventory"]), 1)
	m.u8(uiBase+uint64(p.Client.Menus["MapShown"]), 1)

	hov := base + uint64(p.Globals["Hover"].RVA)
	m.zeros(hov, 16)
	m.u16(hov+uint64(p.Client.HoverFlagOffset), 1)
	m.u32(hov+uint64(p.Client.HoverTypeOffset), 2)
	m.u32(hov+uint64(p.Client.HoverIDOffset), 601)

	r := newTestReader(p, m, "hErOoNe")
	snap, err := r.Snapshot(context.Background(), []uint32{0, 1, 2, 4}, 100)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.Build != "7.7.77777" || snap.SnapshotID == 0 || snap.CapturedAt.IsZero() {
		t.Fatalf("snapshot metadata wrong: %+v", snap)
	}
	if snap.MainPlayer == nil || snap.MainPlayer.Name != "HeroOne" || !snap.MainPlayer.IsMain {
		t.Fatalf("main not selected by case-insensitive name: %+v", snap.MainPlayer)
	}
	mp := snap.MainPlayer
	if mp.UnitID != 77 || mp.X != 111 || mp.Y != 222 || mp.Area != 17 || mp.Class != 2 {
		t.Fatalf("main fields wrong: %+v", mp)
	}
	if mp.Life != 59 || mp.MaxLife != 100 || mp.Mana != -1 || mp.MaxMana != 50 || mp.Stamina != 70 || mp.MaxStamina != 80 ||
		mp.Level != 42 || mp.Experience != 123456 {
		t.Fatalf("main stats summary wrong: %+v", mp)
	}
	var foundNeg, foundLayer1 bool
	for _, s := range mp.Stats {
		if s.ID == 39 && s.Layer == 0 && s.Raw == -7 && s.Value == -7 {
			foundNeg = true
		}
		if s.ID == 39 && s.Layer == 1 && s.Value == 11 {
			foundLayer1 = true
		}
	}
	if !foundNeg || !foundLayer1 {
		t.Fatalf("stats layers/negative missing: %+v", mp.Stats)
	}
	if fmt.Sprint(mp.StateIDs) != fmt.Sprint([]uint16{0, 2, 32}) {
		t.Fatalf("StateIDs = %v", mp.StateIDs)
	}
	if mp.Skills[10].Level != 5 || mp.Skills[10].Charges != 0 || mp.Skills[10].Quantity != 2 ||
		mp.Skills[20].Level != 9 || mp.Skills[20].Charges != 1 || mp.Skills[30].Level != 9 || mp.Skills[30].Charges != 0 || mp.Skills[30].Quantity != 9 {
		t.Fatalf("skills dedup must prefer base over charged: %+v", mp.Skills)
	}
	if !snap.Client.InGame {
		t.Fatal("expected InGame=true for ready main player")
	}
	if snap.Client.Ping == nil || *snap.Client.Ping != 37 || snap.Client.FPS == nil || *snap.Client.FPS != 144 ||
		snap.Client.Expansion == nil || *snap.Client.Expansion != 1 || snap.Client.LegacyGraphics == nil || !*snap.Client.LegacyGraphics {
		t.Fatalf("client fields wrong: %+v", snap.Client)
	}
	if !snap.Client.Menus["Inventory"] || !snap.Client.Menus["MapShown"] || snap.Client.Menus["Stash"] {
		t.Fatalf("menus wrong: %+v", snap.Client.Menus)
	}
	if !snap.Client.Hover.IsHovered || snap.Client.Hover.UnitType != 2 || snap.Client.Hover.UnitID != 601 {
		t.Fatalf("hover wrong: %+v", snap.Client.Hover)
	}

	byID := map[uint32]Unit{}
	for _, u := range snap.Units {
		byID[u.UnitID] = u
	}
	if len(byID) != 5 || byID[501].X != 333 || byID[601].X != 55 || byID[601].Y != 66 || byID[601].TxtFileNo != 0x34 || byID[701].X != 12 {
		t.Fatalf("unit list/filter/coords wrong: %+v (len=%d, all=%+v)", byID, len(byID), snap.Units)
	}
	if !byID[77].IsMain {
		t.Fatal("main unit in Units should have IsMain=true")
	}

	jb, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	js := strings.ToLower(string(jb))
	for _, forbidden := range []string{`"position"`, `"pathptr"`, `"address"`, `"addr"`, `"unitptr"`, `"pointer"`} {
		if strings.Contains(js, forbidden) {
			t.Fatalf("forbidden field %s in JSON", forbidden)
		}
	}

	snap2, err := r.Snapshot(context.Background(), []uint32{2}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if snap2.SnapshotID <= snap.SnapshotID || len(snap2.Units) != 1 || snap2.Units[0].UnitID != 601 || snap2.MainPlayer == nil {
		t.Fatalf("second snapshot wrong: units=%d id=%d", len(snap2.Units), snap2.SnapshotID)
	}
}

func TestUnitListCycleDescendingLimitAndBucket128(t *testing.T) {
	p := mustProfile(t).Clone()
	m := newFakeMem()
	base := uint64(0x10000000)
	w := &worldBuilder{t: t, p: p, m: m, base: base}
	m.zeros(base+uint64(p.Globals["UnitTable"].RVA), int(8*uint64(p.UnitTable.CategoryStride)*16))

	aHigh, aMid, aLow := uint64(0x900000), uint64(0x800000), uint64(0x700000)
	w.placeUnit(0, aHigh, 0, 1, 0)
	w.placeUnit(64, aMid, 0, 2, 0)
	w.placeUnit(127, aLow, 0, 3, 0)
	w.setPath(aHigh, 11, 12, 3)
	w.setPath(aMid, 21, 22, 3)
	w.setPath(aLow, 31, 32, 3)
	aDown := aHigh - 0x1000
	w.putUnitFields(aDown, 0, 9, 0)
	w.setPath(aDown, 1, 2, 3)
	w.linkNext(aHigh, aDown)
	w.linkNext(aDown, aHigh) // direct cycle back to aHigh

	snap, err := newTestReader(p, m, "").Snapshot(context.Background(), []uint32{0}, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Units) != 4 {
		t.Fatalf("expected 4 units from cyclic list across 128 buckets, got %d: %+v", len(snap.Units), snap.Units)
	}
	order := []uint32{snap.Units[0].UnitID, snap.Units[1].UnitID, snap.Units[2].UnitID, snap.Units[3].UnitID}
	if fmt.Sprint(order) != fmt.Sprint([]uint32{1, 9, 2, 3}) {
		t.Fatalf("deterministic bucket/chain order wrong: %v", order)
	}
	if !strings.Contains(strings.ToLower(strings.Join(snap.Warnings, " ")), "cycle") {
		t.Fatalf("expected cycle warning, got %v", snap.Warnings)
	}

	p2 := mustProfile(t).Clone()
	p2.UnitTable.MaxNodesPerBucket = 3
	m2 := newFakeMem()
	m2.zeros(base+uint64(p2.Globals["UnitTable"].RVA), int(8*uint64(p2.UnitTable.CategoryStride)*16))
	w2 := &worldBuilder{t: t, p: p2, m: m2, base: base}
	for i := 0; i < 10; i++ {
		addr := uint64(0xA00000) - uint64(i)*0x100
		w2.putUnitFields(addr, 0, uint32(i+1), 0)
		if i == 0 {
			m2.u64(base+uint64(p2.Globals["UnitTable"].RVA), addr)
		} else {
			w2.linkNext(addr+0x100, addr)
		}
		w2.setPath(addr, uint16(i+1), 1, 2)
	}
	s2, err := newTestReader(p2, m2, "").Snapshot(context.Background(), []uint32{0}, 50)
	if err != nil || len(s2.Units) != 3 {
		t.Fatalf("maxNodesPerBucket not enforced: len=%d err=%v", len(s2.Units), err)
	}
	if !strings.Contains(strings.ToLower(strings.Join(s2.Warnings, " ")), "maxnodes") {
		t.Fatalf("expected maxNodes warning, got %v", s2.Warnings)
	}

	s3, err := newTestReader(p, m, "").Snapshot(context.Background(), []uint32{0}, 1)
	if err != nil || len(s3.Units) != 1 {
		t.Fatalf("limit not enforced: len=%d err=%v", len(s3.Units), err)
	}
	if !strings.Contains(strings.ToLower(strings.Join(s3.Warnings, " ")), "limit") {
		t.Fatalf("expected limit/truncation warning, got %v", s3.Warnings)
	}
}

func TestMainFallbackNativeFlagsAndReadiness(t *testing.T) {
	w, p, m := newWorld(t)
	p1 := uint64(0x60010000)
	p2 := uint64(0x60020000)
	w.placeUnit(1, p1, 0, 10, 0)
	w.setPath(p1, 10, 10, 4)
	w.placeUnit(2, p2, 0, 20, 0)
	w.setPath(p2, 30, 30, 8)
	for _, u := range []uint64{p1, p2} {
		inv := u + 0x8000
		w.m.zeros(inv, 0x200)
		w.m.u64(u+uint64(p.Unit.Fields["inventoryPtr"].Offset), inv)
	}
	w.m.u16(p2+0x8000+uint64(p.Unit.MainFlags.Flag30Offset), 0x14)

	snap, err := newTestReader(p, m, "").Snapshot(context.Background(), []uint32{0}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if snap.MainPlayer == nil || snap.MainPlayer.UnitID != 20 || !snap.Client.InGame {
		t.Fatalf("native flag fallback failed: %+v", snap.MainPlayer)
	}

	sm, _ := newTestReader(p, m, "NotHere").Snapshot(context.Background(), []uint32{1}, 10)
	if sm.MainPlayer == nil || sm.MainPlayer.UnitID != 20 {
		t.Fatalf("expected fallback to native main when configured name absent, got %+v", sm.MainPlayer)
	}

	w.setPath(p2, 30, 30, 0)
	snr, _ := newTestReader(p, m, "").Snapshot(context.Background(), []uint32{0}, 10)
	if snr.Client.InGame {
		t.Fatal("Area=0 main must not be InGame")
	}
}

func TestStatsFallbackBaseAndPartialReads(t *testing.T) {
	w, p, m := newWorld(t)
	unit := uint64(0x70010000)
	w.placeUnit(0, unit, 0, 42, 0)
	w.setPath(unit, 5, 6, 7)
	w.m.cstr(unit+0x4000, "Plyr", int(p.Unit.PlayerNameMax))
	w.m.u64(unit+uint64(p.Unit.Fields["unitDataPtr"].Offset), unit+0x4000)
	w.setStats(unit, [][3]int64{{0, int64(p.Stats.IDs["Life"]), 256 * 25}}, false)
	inv := unit + 0x80000
	w.m.zeros(inv, 0x200)
	w.m.u64(unit+uint64(p.Unit.Fields["inventoryPtr"].Offset), inv)
	w.m.u16(inv+uint64(p.Unit.MainFlags.Flag30Offset), uint16(p.Unit.MainFlags.LegacyValue))

	snap, err := newTestReader(p, m, "").Snapshot(context.Background(), []uint32{0}, 10)
	if err != nil || snap.MainPlayer == nil || snap.MainPlayer.Life != 25 {
		t.Fatalf("base stats fallback failed: %+v err=%v", snap.MainPlayer, err)
	}

	stEx := unit + 0x20000
	w.m.u64(stEx+uint64(p.Stats.FullCount), 9999)
	w.m.u64(stEx+uint64(p.Stats.FullPtr), stEx+0x1000)
	snap2, _ := newTestReader(p, m, "").Snapshot(context.Background(), []uint32{0}, 10)
	if snap2.MainPlayer == nil || snap2.MainPlayer.Life != 25 {
		t.Fatalf("oversized full stats count must fall back to base: %+v", snap2.MainPlayer)
	}

	nameAddr := unit + 0x4000
	for i := 0; i < 64; i++ {
		m.failOn[nameAddr+uint64(i)] = true
	}
	snap3, err := newTestReader(p, m, "").Snapshot(context.Background(), []uint32{0}, 10)
	if err != nil {
		t.Fatalf("unit-level read failure should degrade to warnings, got %v", err)
	}
	if len(snap3.Warnings) == 0 {
		t.Fatal("expected warnings for failed name read")
	}
}

func TestNewLazyAttachValidationAndClose(t *testing.T) {
	if _, err := New(nil, "x", 1); err == nil {
		t.Fatal("New(nil) must error")
	}
	p := mustProfile(t)
	p.Build = ""
	if _, err := New(p, "x", 1); err == nil {
		t.Fatal("New must reject invalid profile")
	}
	// Lazy attach: New succeeds for an unattainable PID, Snapshot returns an error.
	r, err := New(mustProfile(t), "", 0x7FFFFFFE)
	if err != nil {
		t.Fatalf("New should not attach eagerly: %v", err)
	}
	if _, err := r.Snapshot(context.Background(), []uint32{0}, 10); err == nil {
		t.Fatal("Snapshot must fail when target process cannot be opened")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("double Close must be nil: %v", err)
	}

	// Real attach fail-closed on SizeOfImage mismatch for current process.
	exe, _ := os.Executable()
	pWrong := mustProfile(t).Clone()
	pWrong.SizeOfImage += 0x1000
	rw, err := New(pWrong, "", uint32(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	rw.p.ModuleName = filepath.Base(exe)
	if _, err := rw.Snapshot(context.Background(), []uint32{0}, 1); err == nil {
		t.Fatal("SizeOfImage mismatch must fail closed")
	}
	rw.Close()

	// Cancelled context aborts Snapshot.
	rc, err := New(mustProfile(t), "", 1)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := rc.Snapshot(ctx, nil, 10); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestPlayerCorpseRequiresValidatedRecord(t *testing.T) {
	if unitIsCorpse(0, 2, 0x10000, 10, 20) {
		t.Fatal("non-corpse player flag value was accepted")
	}
	if unitIsCorpse(0, 1, 0, 10, 20) {
		t.Fatal("player corpse without inventory was accepted")
	}
	if unitIsCorpse(0, 1, 0x10000, 0, 0) {
		t.Fatal("player corpse without position was accepted")
	}
	if !unitIsCorpse(0, 1, 0x10000, 10, 20) {
		t.Fatal("valid player corpse was rejected")
	}
	if unitIsCorpse(0, 0, 0x10000, 10, 20) {
		t.Fatal("living player was marked as corpse")
	}
	if !unitIsCorpse(1, 2, 0, 10, 20) {
		t.Fatal("monster corpse semantics must remain nonzero")
	}
}

func TestSkillDuplicatesPreferBaseSkillOverCharges(t *testing.T) {
	base := Skill{Level: 20, Charges: 0}
	charged := Skill{Level: 1, Charges: 3}
	if !shouldStoreSkill(Skill{}, false, charged) {
		t.Fatal("first skill entry was rejected")
	}
	if shouldStoreSkill(base, true, charged) {
		t.Fatal("charged duplicate replaced base skill")
	}
	if !shouldStoreSkill(charged, true, base) {
		t.Fatal("base skill did not replace charged duplicate")
	}
	if shouldStoreSkill(base, true, base) {
		t.Fatal("duplicate base entry should keep the first record")
	}
}

func TestBuildStatValuesUsesReadableProfileNames(t *testing.T) {
	ids := map[string]uint16{"Strength": 0, "Dexterity": 2, "Life": 6, "FireResist": 39}
	stats := []Stat{
		{ID: 0, Layer: 0, Raw: 27, Value: 27},
		{ID: 2, Layer: 0, Raw: 26, Value: 26},
		{ID: 6, Layer: 0, Raw: 15104, Value: 59},
		{ID: 39, Layer: 0, Raw: 12, Value: 12},
		{ID: 0, Layer: 1, Raw: 5, Value: 5},
		{ID: 99, Layer: 0, Raw: 123, Value: 123},
	}
	values := buildStatValues(stats, ids)
	if values["strength"] != 27 || values["dexterity"] != 26 || values["life"] != 59 || values["fireResist"] != 12 || values["stat_99"] != 123 {
		t.Fatalf("readable stat values are wrong: %+v", values)
	}
	if len(values) != 5 {
		t.Fatalf("unexpected stat summary records: %+v", values)
	}
	named := append([]Stat(nil), stats...)
	applyStatNames(named, ids)
	if named[0].Name != "strength" || named[3].Name != "fireResist" || named[5].Name != "stat_99" {
		t.Fatalf("stat record names are wrong: %+v", named)
	}
	if empty := buildStatValues(nil, ids); empty == nil || len(empty) != 0 {
		t.Fatalf("empty summary must be a non-nil empty map: %#v", empty)
	}
}

func TestSkillNamesAndSortedList(t *testing.T) {
	names := map[uint16]string{0: "Attack", 6: "Magic Arrow", 217: "Scroll of Identify"}
	if skillDisplayName(6, names) != "Magic Arrow" || skillDisplayName(999, names) != "skill_999" {
		t.Fatal("skill display name resolution failed")
	}
	list := buildSkillList(map[uint16]Skill{
		217: {Name: skillDisplayName(217, names), Level: 1},
		0:   {Name: skillDisplayName(0, names), Level: 1},
		6:   {Name: skillDisplayName(6, names), Level: 20},
	})
	if len(list) != 3 || list[0].ID != 0 || list[1].ID != 6 || list[2].ID != 217 {
		t.Fatalf("skill list is not sorted by native ID: %+v", list)
	}
	if list[0].Name != "Attack" || list[1].Name != "Magic Arrow" || list[2].Name != "Scroll of Identify" {
		t.Fatalf("skill list names are wrong: %+v", list)
	}
	if empty := buildSkillList(nil); empty == nil || len(empty) != 0 {
		t.Fatalf("empty skill list must be non-nil: %#v", empty)
	}
}

func TestSelectProcessCandidateSkipsUnreadable(t *testing.T) {
	var tried []uint32
	err := selectProcessCandidate([]uint32{11, 22, 33}, func(pid uint32) error {
		tried = append(tried, pid)
		if pid != 22 {
			return errors.New("unreadable")
		}
		return nil
	})
	if err != nil || fmt.Sprint(tried) != "[11 22]" {
		t.Fatalf("candidate selection tried %v, err=%v", tried, err)
	}
	if err := selectProcessCandidate([]uint32{11, 22}, func(uint32) error { return errors.New("unreadable") }); err == nil {
		t.Fatal("all unreadable candidates must fail attachment")
	}
}

func TestSnapshotFailsWhenUnitTableUnreadable(t *testing.T) {
	p := customProfile(t)
	m := newFakeMem()
	r := newTestReader(p, m, "")
	snap, err := r.Snapshot(context.Background(), nil, 10)
	if err == nil {
		t.Fatalf("unreadable core UnitTable must fail the snapshot instead of publishing empty fresh data: %+v", snap)
	}
}
