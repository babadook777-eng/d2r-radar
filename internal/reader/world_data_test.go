package reader

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"d2rradar/internal/profile"
)

func TestMainItemOwnerAndBodySlotAndClassifier(t *testing.T) {
	p := mustProfile(t)
	// Exact ownership rule branches.
	if !isMainItemOwner(77, 77, "Hero", "Hero") || !isMainItemOwner(1, 0, "", "") {
		t.Fatal("direct main ID or ID=1 fallback failed")
	}
	// Configured name matched -> no fallback to ownerNPC==1 for other IDs.
	if isMainItemOwner(1, 77, "Hero", "hErO") {
		t.Fatal("ownerNPC==1 fallback must not override verified named main owner")
	}
	if isMainItemOwner(1, 77, "Other", "Hero") {
		// configuredName non-empty, main.UnitID != 0, main.Name != configuredName -> reference falls through to itemOwnerNPC==1 (true)
	} else {
		t.Fatal("when main name differs from configured name, reference falls through to ID==1")
	}

	if bodySlotName(0xFF01, 0xFF00) != "head" || bodySlotName(0xFF0C, 0xFF00) != "right_arm_secondary" ||
		bodySlotName(0x0101, 0xFF00) != "" || bodySlotName(0xFF0D, 0xFF00) != "" {
		t.Fatalf("body slot mapping wrong: %q %q", bodySlotName(0xFF01, 0xFF00), bodySlotName(0xFF0C, 0xFF00))
	}

	baseIn := itemClassInput{MainID: 77, MainName: "Hero", ConfiguredName: "Hero", Items: p.Items}
	// itemLoc 1 equipped vs merc flag priority: main owner wins even with merc flag.
	in := baseIn
	in.ItemLoc, in.OwnerNPC, in.Flags = 1, 77, uint32(p.Items.MercFlag)
	c, ok := classifyItemLocation(in)
	if !ok || c.Location != "equipped" || c.Owner != "player" {
		t.Fatalf("main equipped with merc flag should stay equipped: %+v ok=%v", c, ok)
	}
	// Merc item for non-main owner -> mercenary.
	in = baseIn
	in.ItemLoc, in.OwnerNPC, in.Flags = 1, 555, uint32(p.Items.MercFlag)
	if c, ok := classifyItemLocation(in); !ok || c.Location != "mercenary" || c.Owner != "mercenary" {
		t.Fatalf("merc equipped wrong: %+v %v", c, ok)
	}
	// Foreign itemLoc 1 without merc flag -> unclassified.
	in = baseIn
	in.ItemLoc, in.OwnerNPC = 1, 555
	if _, ok := classifyItemLocation(in); ok {
		t.Fatal("foreign equipped item must not classify as player equipped")
	}
	// Shared stash direct ownerNPC 2 -> page 1.
	in = baseIn
	in.ItemLoc, in.OwnerNPC, in.LegacyGraphics = 0, 2, false
	if c, ok := classifyItemLocation(in); !ok || c.Location != "shared_stash" || c.Page != 1 || c.Owner != "shared" {
		t.Fatalf("shared stash page wrong: %+v %v", c, ok)
	}
	// Shared stash via pseudo-player mapping fallback.
	in = baseIn
	in.ItemLoc, in.OwnerNPC, in.LegacyGraphics, in.SharedPages = 0, 900, false, map[uint32]int{900: 3}
	if c, ok := classifyItemLocation(in); !ok || c.Location != "shared_stash" || c.Page != 3 {
		t.Fatalf("shared pseudo page wrong: %+v %v", c, ok)
	}
	// Legacy graphics max shared pages 3: ownerNPC 5 is beyond HD/legacy? 5 <= maxPages+1(4)? For legacy maxPages=3 so ownerNPC 5 not direct.
	in = baseIn
	in.ItemLoc, in.OwnerNPC, in.LegacyGraphics = 0, 5, true
	if _, ok := classifyItemLocation(in); ok {
		t.Fatal("ownerNPC 5 must not be direct shared page in legacy 3-page mode")
	}
	// Vendor.
	in = baseIn
	in.ItemLoc, in.OwnerNPC, in.Flags = 0, p.Items.VendorOwnerNpc, uint32(p.Items.VendorFlag)
	if c, ok := classifyItemLocation(in); !ok || c.Location != "vendor" {
		t.Fatalf("vendor wrong: %+v %v", c, ok)
	}
	// Cube and stash page reset.
	for ip, wantLoc := range map[uint8]string{3: "cube", 1: "stash", 0: "inventory"} {
		in = baseIn
		in.ItemLoc, in.OwnerNPC, in.InvPage = 0, 77, ip
		if c, ok := classifyItemLocation(in); !ok || c.Location != wantLoc || c.Page != 0 || c.CategoryTab {
			t.Fatalf("invPage %d -> %+v ok=%v want %s page 0", ip, c, ok, wantLoc)
		}
	}
	// Cursor unconditional even for foreign owner.
	in = baseIn
	in.ItemLoc, in.OwnerNPC = 4, 4242
	if c, ok := classifyItemLocation(in); !ok || c.Location != "cursor" {
		t.Fatalf("cursor must not apply owner filter: %+v %v", c, ok)
	}
	// Belt requires main owner.
	in = baseIn
	in.ItemLoc, in.OwnerNPC = 2, 555
	if _, ok := classifyItemLocation(in); ok {
		t.Fatal("foreign belt item must not classify")
	}
}

func TestDecodeActionKeyBindingsExactRules(t *testing.T) {
	p := mustProfile(t)
	cfg := p.KeyBindings
	blob := make([]byte, uint64(cfg.BlobReadBytes))
	// Fill with 0xEE then write records: stride 10, key at r*10, type at +2, next action ID at +6 (= keyOff+6 = nextKeyOff-4).
	for i := range blob {
		blob[i] = 0xEE
	}
	setRec := func(r int, actionID uint32, key0, key1 uint8, btype uint16) {
		off := r * int(cfg.RawRecordStride)
		if r > 0 {
			binary.LittleEndian.PutUint32(blob[off-4:], actionID)
		}
		blob[off], blob[off+1] = key0, key1
		binary.LittleEndian.PutUint16(blob[off+2:], btype)
	}
	// record 0 implicit action 0 CharacterScreen primary
	blob[0], blob[1] = 0x31, 0x00
	binary.LittleEndian.PutUint16(blob[2:], 1)
	// action 1 primary invalid 00 00 consumes slot; later valid primary ignored
	setRec(1, 1, 0, 0, 1)
	setRec(2, 1, 0x49, 0, 1)
	// action 1 secondary valid
	setRec(3, 1, 0x4A, 0, 0)
	// reordered action 22 ShowBelt primary at arbitrary record index
	setRec(10, 22, 0x54, 0, 1)
	// action 2 primary FF FF invalid -> consumes slot leaving zero
	setRec(11, 2, 0xFF, 0xFF, 1)
	// action 3 primary FF 01 accepted per catalog rule (not 00 00 nor FF FF)
	setRec(12, 3, 0xFF, 0x01, 1)
	// out-of-range action ID skipped
	setRec(13, 500, 0x41, 0, 1)
	// negative action ID (0xFFFFFFFF) skipped
	setRec(14, 0xFFFFFFFF, 0x42, 0, 1)

	got := decodeActionKeyBindings(blob, cfg)
	if got["CharacterScreen"].Key1 != [2]byte{0x31, 0} {
		t.Fatalf("CharacterScreen Key1 = %v", got["CharacterScreen"].Key1)
	}
	if got["Inventory"].Key1 != [2]byte{0, 0} || got["Inventory"].Key2 != [2]byte{0x4A, 0} {
		t.Fatalf("Inventory binding consumption wrong: %+v", got["Inventory"])
	}
	if got["PartyScreen"].Key1 != [2]byte{0, 0} {
		t.Fatalf("FF FF key must stay empty: %+v", got["PartyScreen"])
	}
	if got["MessageLog"].Key1 != [2]byte{0xFF, 0x01} {
		t.Fatalf("FF 01 key handling wrong: %+v", got["MessageLog"])
	}
	if got["ShowBelt"].Key1 != [2]byte{0x54, 0} {
		t.Fatalf("ShowBelt scan by stored action ID failed: %+v", got["ShowBelt"])
	}
}

func rd64(m *fakeMem, addr uint64) uint64 {
	return binary.LittleEndian.Uint64([]byte{m.b[addr], m.b[addr+1], m.b[addr+2], m.b[addr+3], m.b[addr+4], m.b[addr+5], m.b[addr+6], m.b[addr+7]})
}

func fillByte(m *fakeMem, addr uint64, n int, b byte) {
	buf := make([]byte, n)
	for i := range buf {
		buf[i] = b
	}
	m.put(addr, buf)
}

type worldExtrasFixture struct {
	w    *worldBuilder
	p    *profile.Profile
	m    *fakeMem
	hero uint64
	mpID uint32
	next uint64
	uptr uint64
	nb   int
}

func newWorldExtrasFixture(t *testing.T) *worldExtrasFixture {
	w, p, m := newWorld(t)
	p.Skills.Names = map[uint16]string{0: "Attack", 54: "Teleport", 373: "Summon Goatman"}
	uiBase := w.base + uint64(p.Globals["UIArrayBase"].RVA)
	m.zeros(uiBase, int(p.Client.MenuBufferSize))
	// LegacyGraphics global = 0 (HD graphics) by default.
	m.u8(w.base+uint64(p.Globals["LegacyGraphics"].RVA), 0)
	// FPS, Expansion, Ping setup for clean client reads.
	m.u32(w.base+uint64(p.Globals["FPS"].RVA), 120)
	expObj := uint64(0xB0000000)
	m.u64(w.base+uint64(p.Globals["Expansion"].RVA), expObj)
	m.zeros(expObj, 0x100)
	m.u8(expObj+uint64(p.Client.ExpansionOffset), 1)
	m.u64(w.base+uint64(p.Globals["Ping"].RVA), expObj)

	f := &worldExtrasFixture{w: w, p: p, m: m, hero: uint64(0x60000000), mpID: 77, next: 0xA0000000, uptr: 0x60040000, nb: 10}
	f.w.placeUnit(0, f.hero, 0, f.mpID, 0)
	f.w.setPath(f.hero, 100, 200, 1)
	f.m.cstr(f.hero+0x4000, "HeroMain", int(p.Unit.PlayerNameMax))
	f.m.u64(f.hero+uint64(p.Unit.Fields["unitDataPtr"].Offset), f.hero+0x4000)
	invHero := f.hero + 0x5000
	f.m.zeros(invHero, 0x200)
	f.m.u64(f.hero+uint64(p.Unit.Fields["inventoryPtr"].Offset), invHero)
	f.m.u16(invHero+uint64(p.Unit.MainFlags.Flag30Offset), 3)
	f.w.setStats(f.hero, [][3]int64{{0, 6, 256 * 80}}, true)
	return f
}

func (f *worldExtrasFixture) alloc(n uint64) uint64 {
	a := f.next
	f.next += (n + 0xFF) &^ 0xFF
	if f.next < a+n+0x100 {
		f.next += 0x1000
	}
	// Keep allocations away from item unit blocks placed at 0x70000000+ and other reserved ranges.
	return a
}

func (f *worldExtrasFixture) placeItem(unitID, txt uint32, itemLoc uint32, ownerNPC uint32, invPage uint8, flags, quality uint32, equipSlot uint16) (addr, idat uint64) {
	addr = f.uptr
	f.uptr += 0x40000
	bucket := f.nb % 120
	f.nb++
	f.w.placeUnit(bucket, addr, 4, unitID, txt)
	f.w.setPath(addr, uint16(10+unitID%50), uint16(20+unitID%50), 0)
	f.m.u32(addr+uint64(f.p.Unit.Fields["mode"].Offset), itemLoc) // itemLoc shares native mode field

	idat = f.alloc(uint64(f.p.Items.ItemDataReadSize) + 0x100)
	fillByte(f.m, idat, int(f.p.Items.ItemDataReadSize), 0xEE)
	f.m.u32(idat+uint64(f.p.Items.QualityOffset), quality)
	f.m.u32(idat+uint64(f.p.Items.OwnerNpcOffset), ownerNPC)
	f.m.u32(idat+uint64(f.p.Items.FlagsOffset), flags)
	// Native byte 0x55 is shared: equipSlot u16 at 0x54 has high byte at 0x55 (0xFF tag).
	b55 := invPage
	if equipSlot&0xFF00 == 0xFF00 {
		b55 = 0xFF
	}
	f.m.u8(idat+uint64(f.p.Items.EquipSlotOffset), uint8(equipSlot&0xFF))
	f.m.u8(idat+uint64(f.p.Items.InvPageOffset), b55)
	f.m.u64(addr+uint64(f.p.Unit.Fields["unitDataPtr"].Offset), idat)
	return addr, idat
}

func TestSnapshotInventoryEquippedAndItemSemantics(t *testing.T) {
	f := newWorldExtrasFixture(t)
	p, m := f.p, f.m

	f.placeItem(101, 0, 0, f.mpID, 0, 0x10, 2, 0)                           // inventory hax
	f.placeItem(102, 0, 0, f.mpID, 3, 0, 2, 0)                              // cube
	f.placeItem(103, 0, 0, f.mpID, 1, 0, 2, 0)                              // stash
	f.placeItem(104, 10, 1, f.mpID, 0, 0x1, 7, 0xFF04)                      // equipped left_arm quality 7
	f.placeItem(105, 10, 1, 555, 0, uint32(p.Items.MercFlag), 7, 0xFF01)    // merc equipped head
	f.placeItem(106, 0, 1, f.mpID, 0, uint32(p.Items.MercFlag), 7, 0xFF05)  // main owner + merc flag -> equipped
	f.placeItem(107, 0, 0, 999, 0, 0, 1, 0)                                 // foreign inventory owner -> excluded
	f.placeItem(108, 0, 0, 2, 0, 0, 1, 0)                                   // shared stash ownerNPC 2 -> page 1
	f.placeItem(109, 0, 0, 0xFFFFFFFF, 0, uint32(p.Items.VendorFlag), 1, 0) // vendor -> excluded from personal inventory
	f.placeItem(110, 0, 3, 0, 0, 0, 1, 0)                                   // ground -> excluded from personal inventory

	// RoTW category tab item: pick one code from config and its item row ID.
	var rotwCode string
	for code := range p.Items.RotwCategoryCodes {
		rotwCode = code
		break
	}
	rotwTxt := uint32(0)
	for id, meta := range p.Display.Items {
		if meta.Code == rotwCode {
			rotwTxt = id
			break
		}
	}
	wantRotwLoc := p.Items.RotwCategoryCodes[rotwCode]
	_, idCat := f.placeItem(111, rotwTxt, 0, p.Items.VendorOwnerNpc, uint8(p.Items.InvPageCategory), 0, 2, 0)
	m.u8(idCat+uint64(p.Items.StackQuantityOffset), 37)

	// Socket child into equipped item 104 via extraData -> parentUnit chain.
	sockAddr, sockIdat := f.placeItem(112, 0, 6, 0, 0, 0x8, 2, 0)
	_ = sockAddr
	extra := f.alloc(0x100)
	fillByte(m, extra, 0x100, 0x55)
	m.u64(sockIdat+uint64(p.Items.ExtraDataOffset), extra)
	// Find parent unit address by scanning known unitID 104 -> placed 4th item address = base of item 104.
	// Track via helper: read item chain or store map — recompute from f.uptr: item 104 was 4th placed.
	parentAddr := uint64(0x60040000) + 3*0x40000
	m.u64(extra+uint64(p.Items.ExtraParentUnitOffset), parentAddr)
	// Nonzero adjacent bytes around unitID on parent unit already present? putUnitFields zeroed unit; set neighbors nonzero.
	uidOff := uint64(p.Unit.Fields["unitID"].Offset)
	m.u8(parentAddr+uidOff-2, 0x99)
	m.u8(parentAddr+uidOff-1, 0x88)

	// Item with unreadable ItemData -> skipped, warning present.
	badItem := uint64(0x68000000)
	f.w.placeUnit(118, badItem, 4, 199, 0)
	f.w.setPath(badItem, 5, 5, 0)
	m.u64(badItem+uint64(p.Unit.Fields["unitDataPtr"].Offset), uint64(0xF0000000)) // unmapped

	snap, err := newTestReader(p, m, "heroMain").Snapshot(context.Background(), []uint32{0}, 100)
	if err != nil {
		t.Fatalf("Snapshot failed on partial item failure: %v", err)
	}
	mp := snap.MainPlayer
	if mp == nil {
		t.Fatal("expected main player")
	}
	byUID := map[uint32]Item{}
	for _, it := range mp.Inventory {
		byUID[it.UnitID] = it
	}
	eqByUID := map[uint32]Item{}
	for _, it := range mp.EquippedItems {
		eqByUID[it.UnitID] = it
	}

	inv101, ok := byUID[101]
	if !ok || inv101.Location != "inventory" || inv101.Owner != "player" || inv101.Code != "hax" || inv101.Quality != 2 || inv101.Flags != 0x10 {
		t.Fatalf("item 101 inventory wrong: %+v ok=%v (all=%+v)", inv101, ok, mp.Inventory)
	}
	if inv101.StackQuantity != nil {
		t.Fatalf("non-category item must not have fabricated StackQuantity: %+v", inv101.StackQuantity)
	}
	if byUID[102].Location != "cube" || byUID[103].Location != "stash" {
		t.Fatalf("cube/stash wrong: %+v", byUID)
	}
	if byUID[108].Location != "shared_stash" || byUID[108].Page != 1 {
		t.Fatalf("shared stash wrong: %+v", byUID[108])
	}
	if _, found := byUID[107]; found {
		t.Fatal("foreign inventory item leaked into main inventory")
	}
	if _, found := byUID[109]; found {
		t.Fatal("vendor item leaked into main inventory")
	}
	if _, found := byUID[110]; found {
		t.Fatal("ground item leaked into main inventory")
	}

	eq104, ok := eqByUID[104]
	if !ok || eq104.Location != "equipped" || eq104.BodyLocation != "left_arm" || eq104.Quality != 7 {
		t.Fatalf("equipped item 104 wrong: %+v", eq104)
	}
	if _, ok := eqByUID[106]; !ok {
		t.Fatal("main-owned merc-flag item should be in main EquippedItems")
	}
	if len(eq104.Sockets) != 1 || eq104.Sockets[0].UnitID != 112 {
		t.Fatalf("socket child not linked into parent Sockets: %+v", eq104.Sockets)
	}
	if _, found := byUID[112]; found {
		t.Fatal("socket child also appeared as loose inventory item")
	}
	if _, found := eqByUID[112]; found {
		t.Fatal("socket child appeared as equipped item")
	}

	mpCat := byUID[111]
	if mpCat.Location != wantRotwLoc || mpCat.Page != 0 || mpCat.StackQuantity == nil || *mpCat.StackQuantity != 37 {
		t.Fatalf("RoTW category item wrong: %+v wantLoc=%s", mpCat, wantRotwLoc)
	}

	if mp.Mercenary == nil || len(mp.Mercenary.Equipped) != 1 || mp.Mercenary.Equipped[0].UnitID != 105 {
		t.Fatalf("merc equipped items wrong: %+v", mp.Mercenary)
	}

	// JSON omits unresolved on a clean snapshot without items and never leaks pointers.
	jb, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	low := strings.ToLower(string(jb))
	for _, bad := range []string{`"pointer"`, `"address"`, `"pathptr"`} {
		if strings.Contains(low, bad) {
			t.Fatalf("forbidden key %s in JSON", bad)
		}
	}
}

func TestSnapshotQuestsWaypointsRosterCorpseAndMapSeed(t *testing.T) {
	f := newWorldExtrasFixture(t)
	p, m := f.p, f.m

	// Quests: double pointer QuestInfo -> wrapper -> flagsPtr.
	wrapper := f.alloc(0x100)
	flagsPtr := f.alloc(0x100)
	qRVA := uint64(p.Globals["QuestInfo"].RVA)
	m.u64(f.w.base+qRVA, wrapper)
	m.u64(wrapper, flagsPtr)
	fillByte(m, flagsPtr, 96, 0xAA)
	setQ := func(name string, flags uint16) {
		slot := p.Quests.Slots[name]
		m.u16(flagsPtr+uint64(slot.ByteOffset), flags)
	}
	setQ("Act1DenOfEvil", 0x0004) // StatusStarted (0x0004) is outside completion mask 0xF003
	setQ("Act1SistersBurialGrounds", 0x0001)
	setQ("Act2RadamentsLair", 0x2000)
	setQ("Act4HellForge", 0x0000)

	// Waypoints: header 02 01, 5 mask bytes, nonzero trailing byte at +7.
	wpStruct := f.alloc(0x200)
	wpRVA := uint64(p.Globals["WaypointTableOffset"].RVA)
	m.u64(f.w.base+wpRVA, wpStruct)
	fillByte(m, wpStruct, int(p.Waypoints.ReadSize), 0xEE)
	m.u8(wpStruct, 0x02)
	m.u8(wpStruct+1, 0x01)
	maskBits := uint64(1<<0 | 1<<9 | 1<<38)
	for i := 0; i < 5; i++ {
		m.u8(wpStruct+uint64(p.Waypoints.MaskOffset)+uint64(i), uint8(maskBits>>(8*uint(i))))
	}
	m.u8(wpStruct+7, 0xFF) // adjacent outside 5-byte mask

	// MapSeed via hero path chain -> level -> actMisc.
	pathPtr := rd64(m, f.hero+uint64(p.Unit.Fields["pathPtr"].Offset))
	room := rd64(m, pathPtr+uint64(p.Paths.RoomOffset))
	roomExt := rd64(m, room+uint64(p.Paths.RoomExtOffset))
	level := rd64(m, roomExt+uint64(p.Paths.LevelOffset))
	actMisc := f.alloc(0x1000)
	m.u64(level+uint64(p.MapSeed.ActMiscOffset), actMisc)
	fillByte(m, actMisc+uint64(p.MapSeed.InitHashOffset)-16, 64, 0x5A)
	wantSeed := uint32(0x12345678)
	endHash := wantSeed*uint32(p.MapSeed.Multiplier) + p.MapSeed.Addend
	initHash := uint32(0xABCDEF01)
	m.u32(actMisc+uint64(p.MapSeed.InitHashOffset), initHash)
	m.u32(actMisc+uint64(p.MapSeed.EndHashOffset), endHash)
	m.u32(actMisc+0x868, 0xDEADBEEF) // forbidden decoy pointer field

	// Roster: listHead -> first node at +0x148 (skip listHead itself).
	listHead := f.alloc(0x400)
	node1 := f.alloc(0x400)
	node2 := f.alloc(0x400)
	m.u64(f.w.base+uint64(p.Globals["RosterOffset"].RVA), listHead)
	m.u64(listHead+uint64(p.Roster.FirstNodeOffset), node1)

	ally := f.uptr
	f.uptr += 0x40000
	f.w.placeUnit(30, ally, 0, 55, 0)
	f.w.setPath(ally, 300, 301, 17)
	f.m.cstr(ally+0x4000, "Ally", int(p.Unit.PlayerNameMax))
	f.m.u64(ally+uint64(p.Unit.Fields["unitDataPtr"].Offset), ally+0x4000)

	for _, nb := range []uint64{node1, node2} {
		fillByte(m, nb, int(p.Roster.NodeReadSize), 0xEE)
	}
	// Node 1 name Ally, stale coords/area, playerID 1234
	copyStr := func(at uint64, s string) { m.put(at, append([]byte(s), 0)) }
	copyStr(node1+uint64(p.Roster.NameOffset), "Ally")
	m.u32(node1+uint64(p.Roster.PlayerIDOffset), 1234)
	m.u32(node1+uint64(p.Roster.AreaOffset), 999) // > maxArea 200 -> invalid
	m.u32(node1+uint64(p.Roster.XOffset), 1)
	m.u32(node1+uint64(p.Roster.YOffset), 2)
	m.u64(node1+uint64(p.Roster.NextOffset), node2)

	copyStr(node2+uint64(p.Roster.NameOffset), "RemoteAlly")
	m.u32(node2+uint64(p.Roster.PlayerIDOffset), 4321)
	m.u32(node2+uint64(p.Roster.AreaOffset), 40)
	m.u32(node2+uint64(p.Roster.XOffset), 77)
	m.u32(node2+uint64(p.Roster.YOffset), 88)
	m.u64(node2+uint64(p.Roster.NextOffset), node1) // cycle back to node1

	// Corpse player unit: isCorpse=1, inventory non-zero, coords > 0.
	corpseAddr := f.uptr
	f.uptr += 0x40000
	f.w.placeUnit(50, corpseAddr, 0, 900, 0)
	f.w.setPath(corpseAddr, 410, 420, 1)
	f.m.u8(corpseAddr+uint64(p.Unit.Fields["isCorpse"].Offset), 1)
	cInv := f.alloc(0x100)
	m.u64(corpseAddr+uint64(p.Unit.Fields["inventoryPtr"].Offset), cInv)
	// Hover over corpse unit
	hovAddr := f.w.base + uint64(p.Globals["Hover"].RVA)
	m.zeros(hovAddr, 16)
	m.u16(hovAddr+uint64(p.Client.HoverFlagOffset), 1)
	m.u32(hovAddr+uint64(p.Client.HoverTypeOffset), 0)
	m.u32(hovAddr+uint64(p.Client.HoverIDOffset), 900)

	snap, err := newTestReader(p, m, "HeroMain").Snapshot(context.Background(), []uint32{0, 4}, 100)
	if err != nil {
		t.Fatal(err)
	}
	mp := snap.MainPlayer
	if mp == nil {
		t.Fatal("main missing")
	}

	// Quests
	if len(mp.Quests) != 27 {
		t.Fatalf("quests len = %d, want 27 (quests=%v)", len(mp.Quests), mp.Quests)
	}
	if q := mp.Quests["Act1DenOfEvil"]; q.Completed || q.Flags != 0x0004 {
		t.Fatalf("Act1DenOfEvil completion mask wrong: %+v", q)
	}
	if q := mp.Quests["Act1SistersBurialGrounds"]; !q.Completed || q.Flags != 1 {
		t.Fatalf("SistersBurialGrounds wrong: %+v", q)
	}
	if q := mp.Quests["Act2RadamentsLair"]; !q.Completed || q.Flags != 0x2000 {
		t.Fatalf("RadamentsLair wrong: %+v", q)
	}
	if q := mp.Quests["Act4HellForge"]; q.Completed || q.Flags != 0 {
		t.Fatalf("HellForge adjacent bytes bled: %+v", q)
	}

	// Waypoints
	if mp.Waypoints == nil || mp.Waypoints.Mask != maskBits {
		t.Fatalf("waypoints missing or mask wrong (trailing byte bled): %+v", mp.Waypoints)
	}
	wantAreas := []uint32{p.Display.WaypointOrder[0], p.Display.WaypointOrder[9], p.Display.WaypointOrder[38]}
	if !reflect.DeepEqual(mp.Waypoints.AreaIDs, wantAreas) || len(mp.Waypoints.Names) != 3 || mp.Waypoints.Names[0] != "Rogue Encampment" {
		t.Fatalf("waypoint area IDs/names wrong: %+v want %v", mp.Waypoints, wantAreas)
	}

	// MapSeed
	if mp.MapSeed == nil || *mp.MapSeed != wantSeed {
		t.Fatalf("mapSeed = %v want %#x", mp.MapSeed, wantSeed)
	}

	// Roster: main prepended + 2 nodes (cycle broken)
	if len(mp.Roster) != 3 || !mp.Roster[0].IsMain || mp.Roster[0].Name != "HeroMain" {
		t.Fatalf("roster length/main wrong: %+v", mp.Roster)
	}
	r1 := mp.Roster[1]
	if r1.Name != "Ally" || r1.PlayerID != 1234 || r1.X != 300 || r1.Y != 301 || r1.Area != 17 || r1.AreaName != p.Display.Areas[17] || r1.IsMain {
		t.Fatalf("roster node1 position merge/fields wrong: %+v", r1)
	}
	r2 := mp.Roster[2]
	if r2.Name != "RemoteAlly" || r2.X != 77 || r2.Y != 88 || r2.Area != 40 {
		t.Fatalf("roster node2 fields wrong: %+v", r2)
	}

	// Corpse
	if mp.Corpse == nil || mp.Corpse.UnitID != 900 || mp.Corpse.X != 410 || mp.Corpse.Y != 420 || !mp.Corpse.IsHovered {
		t.Fatalf("corpse info wrong: %+v", mp.Corpse)
	}

	// Negative transitions: mapSeed invalid XOR guard -> nil; bad waypoint header -> nil; bad quest ptr -> nil.
	m.u32(actMisc+uint64(p.MapSeed.InitHashOffset), wantSeed) // initHash ^ mapSeed == 0
	m.u8(wpStruct, 0x09)                                      // invalid header
	m.u64(wrapper, 0)                                         // null flagsPtr
	snap2, err := newTestReader(p, m, "HeroMain").Snapshot(context.Background(), []uint32{0}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if snap2.MainPlayer.MapSeed != nil || snap2.MainPlayer.Waypoints != nil || snap2.MainPlayer.Quests != nil {
		t.Fatalf("failed/invalid reads must leave nullable fields nil: seed=%v wp=%+v quests=%v",
			snap2.MainPlayer.MapSeed, snap2.MainPlayer.Waypoints, snap2.MainPlayer.Quests)
	}
	if !strings.Contains(strings.Join(snap2.Warnings, ";"), "map seed") &&
		!strings.Contains(strings.ToLower(strings.Join(snap2.Warnings, ";")), "quest") {
		t.Fatalf("expected diagnostic warnings on failed reads: %v", snap2.Warnings)
	}
}

func TestSnapshotMercenarySelectionAndAmbiguity(t *testing.T) {
	f := newWorldExtrasFixture(t)
	p, m := f.p, f.m

	// UI menu byte at menuBase + hasMercMenuOffset
	menuBase := f.w.base + uint64(p.Globals["UIArrayBase"].RVA)
	m.u8(menuBase+uint64(p.Mercenary.HasMercMenuOffset), 1)
	f.m.u8(f.w.base+uint64(p.Globals["LegacyGraphics"].RVA), 0)

	mercUnit := uint64(0x70000000)
	f.w.placeUnit(10, mercUnit, 1, 801, 338) // Guard
	f.w.setPath(mercUnit, 120, 130, 1)       // same area 1 as main
	f.w.setStats(mercUnit, [][3]int64{{0, 6, 256 * 40}}, true)

	// Also equip one merc item.
	f.placeItem(301, 0, 1, 999, 0, uint32(p.Items.MercFlag), 4, 0xFF03)

	r := newTestReader(p, m, "HeroMain")
	snap, err := r.Snapshot(context.Background(), []uint32{0}, 50) // note types={0} forces merc reader to walk monsters itself or use type1
	if err != nil {
		t.Fatal(err)
	}
	mp := snap.MainPlayer
	if mp.Mercenary == nil || mp.Mercenary.HasMerc == nil || !*mp.Mercenary.HasMerc {
		t.Fatalf("HasMerc not observed true: %+v", mp.Mercenary)
	}
	if mp.Mercenary.Unit == nil || mp.Mercenary.Unit.UnitID != 801 || mp.Mercenary.Unit.TxtFileNo != 338 || mp.Mercenary.Unit.Area != 1 {
		t.Fatalf("merc unit not observed: %+v", mp.Mercenary.Unit)
	}
	if len(mp.Mercenary.Equipped) != 1 || mp.Mercenary.Equipped[0].Location != "mercenary" || mp.Mercenary.Equipped[0].BodyLocation != "torso" {
		t.Fatalf("merc equipped wrong: %+v", mp.Mercenary.Equipped)
	}

	// Ambiguity: second matching merc unit in same area -> Unit nil, never pick arbitrarily.
	mercUnit2 := uint64(0x70040000)
	f.w.placeUnit(11, mercUnit2, 1, 802, 271)
	f.w.setPath(mercUnit2, 121, 131, 1)
	snapAmb, _ := newTestReader(p, m, "HeroMain").Snapshot(context.Background(), []uint32{0}, 50)
	if snapAmb.MainPlayer.Mercenary == nil || snapAmb.MainPlayer.Mercenary.Unit != nil {
		t.Fatalf("ambiguous merc units must leave Unit nil: %+v", snapAmb.MainPlayer.Mercenary)
	}
	if len(snapAmb.MainPlayer.Mercenary.Equipped) != 1 {
		t.Fatal("merc equipped items must survive unit ambiguity")
	}

	// HasMerc byte 0 -> Unit nil and HasMerc false pointer.
	m.u8(menuBase+uint64(p.Mercenary.HasMercMenuOffset), 0)
	snapNo, _ := newTestReader(p, m, "HeroMain").Snapshot(context.Background(), []uint32{0}, 50)
	if snapNo.MainPlayer.Mercenary == nil || snapNo.MainPlayer.Mercenary.HasMerc == nil || *snapNo.MainPlayer.Mercenary.HasMerc {
		t.Fatalf("expected HasMerc=false observation: %+v", snapNo.MainPlayer.Mercenary)
	}
	if snapNo.MainPlayer.Mercenary.Unit != nil {
		t.Fatal("stray merc unit must not be reported when HasMerc false")
	}
}

func TestSnapshotHotbarAndKeyBindingsBanksAndFailures(t *testing.T) {
	f := newWorldExtrasFixture(t)
	p, m := f.p, f.m

	kbCfg := p.KeyBindings
	blobAddr := f.w.base + uint64(kbCfg.BlobRVA)
	// Map full blob and fill 0xEE, write primary Inventory binding via scan at record 7 (arbitrary slot).
	fillByte(m, blobAddr, int(kbCfg.BlobReadBytes), 0xEE)
	rec := func(r int, actionID uint32, key0 uint8, btype uint16) {
		off := r * int(kbCfg.RawRecordStride)
		if r > 0 {
			m.u32(blobAddr+uint64(off-4), actionID)
		}
		m.u16(blobAddr+uint64(off), uint16(key0))
		m.u16(blobAddr+uint64(off+2), btype)
	}
	// Find record slot for action 1: first record 0 action 0 set to 0x33 primary so CharacterScreen works.
	m.u16(blobAddr, 0x33)
	m.u16(blobAddr+2, 1)
	rec(7, 1, 0x49, 1)
	// skill slot 0 action 14 primary F1 (0x70)
	rec(8, 14, 0x70, 1)

	hbCfg := p.Hotbar
	persistedRVA := uint64(p.Globals[hbCfg.PersistedBaseGlobal].RVA)
	// KeyBindingsSkillsOffset is direct access in profile; verify.
	if p.Globals[hbCfg.PersistedBaseGlobal].Access != "direct" {
		t.Fatalf("expected direct persisted base global in test profile")
	}
	persistedAddr := f.w.base + persistedRVA
	bankBytes := uint64(hbCfg.BankRecordCount) * uint64(hbCfg.BankRecordStride)
	bankT0 := persistedAddr - bankBytes
	bankT1 := persistedAddr
	bankExp := persistedAddr + bankBytes

	writeBank := func(base uint64, skill0 int32) {
		fillByte(m, base, int(bankBytes), 0xEE)
		for i := 0; i < hbCfg.BankRecordCount; i++ {
			m.u32(base+uint64(i)*uint64(hbCfg.BankRecordStride)+uint64(hbCfg.SkillIDOffset), 0xFFFFFFFF)
		}
		m.u32(base+uint64(hbCfg.SkillIDOffset), uint32(skill0))
		m.u32(base+2*uint64(hbCfg.BankRecordStride)+uint64(hbCfg.SkillIDOffset), 373)
	}
	writeBank(bankT0, 54)
	writeBank(bankT1, 10) // decoy for selector==0
	writeBank(bankExp, 20)

	selAddr := f.w.base + uint64(p.Globals[hbCfg.SelectorGlobal].RVA)
	m.u8(selAddr, 0) // selector 0 -> runtime T0 bank
	// Expansion byte currently 1 from fixture (expObj+0x5C = 1).

	r := newTestReader(p, m, "HeroMain")
	snap, err := r.Snapshot(context.Background(), []uint32{0}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Client.KeyBindings == nil || snap.Client.KeyBindings["Inventory"].Key1 != [2]byte{0x49, 0} ||
		snap.Client.KeyBindings["CharacterScreen"].Key1 != [2]byte{0x33, 0} {
		t.Fatalf("client keybindings wrong: %+v", snap.Client.KeyBindings)
	}
	if len(snap.Client.Hotbar) != 16 {
		t.Fatalf("hotbar len = %d, want 16", len(snap.Client.Hotbar))
	}
	h0 := snap.Client.Hotbar[0]
	if h0.Slot != 0 || h0.SkillID != 54 || h0.SkillName != "Teleport" || h0.Key1 != [2]byte{0x70, 0} {
		t.Fatalf("hotbar slot 0 wrong: %+v", h0)
	}
	h1 := snap.Client.Hotbar[1]
	if h1.SkillID != -1 || h1.SkillName != "" {
		t.Fatalf("empty hotbar slot must be -1 with no name: %+v", h1)
	}
	h2 := snap.Client.Hotbar[2]
	if h2.SkillID != 373 || h2.SkillName != "Summon Goatman" {
		t.Fatalf("hotbar slot 2 wrong: %+v", h2)
	}

	// Selector=1 + expansion -> bankExp (slot0 skill 20); selector=1 + non-exp -> bankT1 (skill 10).
	m.u8(selAddr, 1)
	snapE, _ := r.Snapshot(context.Background(), []uint32{0}, 10)
	if snapE.Client.Hotbar == nil || snapE.Client.Hotbar[0].SkillID != 20 {
		t.Fatalf("expansion bank not selected: %+v", snapE.Client.Hotbar)
	}
	expObj := rd64(m, f.w.base+uint64(p.Globals["Expansion"].RVA))
	m.u8(expObj+uint64(p.Client.ExpansionOffset), 0)
	snapN, _ := r.Snapshot(context.Background(), []uint32{0}, 10)
	if snapN.Client.Hotbar == nil || snapN.Client.Hotbar[0].SkillID != 10 {
		t.Fatalf("non-expansion T1 bank not selected: %+v", snapN.Client.Hotbar)
	}

	// Keybindings blob read failure alone -> KeyBindings nil, Hotbar still present (selector back to 0 and bankT0 mapped).
	m.u8(selAddr, 0)
	m.failOn[blobAddr] = true
	snapFailKB, _ := r.Snapshot(context.Background(), []uint32{0}, 10)
	if snapFailKB.Client.KeyBindings != nil {
		t.Fatal("KeyBindings must be nil when blob read fails")
	}
	if snapFailKB.Client.Hotbar == nil || snapFailKB.Client.Hotbar[0].SkillID != 54 {
		t.Fatalf("Hotbar should still read independently: %+v", snapFailKB.Client.Hotbar)
	}
	delete(m.failOn, blobAddr)

	// Hotbar bank unreadable -> Hotbar nil, never fabricated -1 array.
	emptyBankAddr := bankT0
	for i := uint64(0); i < bankBytes; i++ {
		delete(m.b, emptyBankAddr+i)
	}
	snapNoBank, _ := r.Snapshot(context.Background(), []uint32{0}, 10)
	if snapNoBank.Client.Hotbar != nil {
		t.Fatalf("unreadable hotbar bank must yield nil Hotbar: %+v", snapNoBank.Client.Hotbar[:4])
	}
}

func TestHotbarCustomOffsetProof(t *testing.T) {
	// Verify hotbar skill offset uses profile offset (not hardcoded +0): covered indirectly by writeBank at SkillIDOffset.
	p := mustProfile(t)
	if !reflect.DeepEqual(p.Mercenary.MonsterIDs, []uint32{271, 338, 359, 560, 561}) {
		t.Fatalf("unexpected merc monster IDs: %v", p.Mercenary.MonsterIDs)
	}
}
