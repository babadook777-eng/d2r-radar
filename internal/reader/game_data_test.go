package reader

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestProcessIDAccessor(t *testing.T) {
	var nilR *Reader
	if nilR.ProcessID() != 0 {
		t.Fatal("nil reader ProcessID must be 0")
	}
	p := mustProfile(t)
	r, err := New(p, "", 16672)
	if err != nil {
		t.Fatal(err)
	}
	if r.ProcessID() != 16672 {
		t.Fatalf("ProcessID = %d, want 16672", r.ProcessID())
	}
	r0, err := New(p, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if r0.ProcessID() != 0 {
		t.Fatalf("unattached ProcessID = %d, want 0", r0.ProcessID())
	}
}

func TestDisplayHelpersExactNamesAndSortedStates(t *testing.T) {
	p := mustProfile(t)
	names := map[uint16]string{0: "None", 2: "Poison", 32: "State32"}
	sn, sl := buildStateDisplay([]uint16{32, 0, 2}, names)
	if len(sl) != 3 || sl[0].ID != 0 || sl[1].ID != 2 || sl[2].ID != 32 {
		t.Fatalf("stateList not sorted by ID: %+v", sl)
	}
	if sl[0].Name != "None" || sl[1].Name != "Poison" || sn[32] != "State32" {
		t.Fatalf("state names wrong: %+v %v", sl, sn)
	}
	// Unknown active state keeps numeric ID without inventing a name.
	sn2, sl2 := buildStateDisplay([]uint16{999}, names)
	if len(sl2) != 1 || sl2[0].ID != 999 || sl2[0].Name != "" || len(sn2) != 0 {
		t.Fatalf("unknown state fabricated name: %+v %v", sl2, sn2)
	}
	if buildStateDisplayEmpty := func() bool { a, b := buildStateDisplay(nil, names); return a == nil || b == nil }(); buildStateDisplayEmpty {
		t.Fatal("empty state display must be non-nil")
	}

	if areaDisplayName(p.Display.Areas, 1) != "Rogue Encampment" || areaDisplayName(p.Display.Areas, 0) != "" ||
		areaDisplayName(p.Display.Areas, 99999) != "" {
		t.Fatal("areaDisplayName mismatch or area 0 fabricated")
	}
	if classDisplayName(0, 7, p.Display.Classes) != "Warlock" || classDisplayName(1, 7, p.Display.Classes) != "" ||
		classDisplayName(0, 999, p.Display.Classes) != "" {
		t.Fatal("classDisplayName scope or unknown handling wrong")
	}
	if modeDisplayName(0, 3, p.Display) != p.Display.PlayerModes[3] ||
		modeDisplayName(1, 3, p.Display) != p.Display.NPCModes[3] ||
		modeDisplayName(2, 2, p.Display) != "Opened" ||
		modeDisplayName(4, 3, p.Display) != "" || modeDisplayName(0, 9999, p.Display) != "" {
		t.Fatalf("modeDisplayName mismatch: %q %q %q", modeDisplayName(0, 3, p.Display), modeDisplayName(1, 3, p.Display), modeDisplayName(2, 2, p.Display))
	}
}

func putLeftRightChain(m *fakeMem, sl uint64, offL, offR uint64, p1L, p2L, p1R, p2R uint64, idL, idR uint16) {
	m.zeros(sl, 0x40)
	m.u64(sl+offL, p1L)
	m.u64(p1L, p2L)
	m.u16(p2L, idL)
	m.u8(p2L+2, 0xAB) // nonzero adjacent byte: reading u32 here would corrupt ID
	m.u64(sl+offR, p1R)
	m.u64(p1R, p2R)
	m.u16(p2R, idR)
	m.u8(p2R+2, 0xCD)
}

func TestSnapshotUnitDisplayAndLeftRightSkills(t *testing.T) {
	w, p, m := newWorld(t)
	hero := uint64(0x50000000)
	w.placeUnit(127, hero, 0, 77, 2)
	w.setPath(hero, 111, 222, 1) // area 1 Rogue Encampment
	w.m.u32(hero+uint64(p.Unit.Fields["class"].Offset), 7)
	w.m.u32(hero+uint64(p.Unit.Fields["mode"].Offset), 3)
	w.m.cstr(hero+0x4000, "WarHero", int(p.Unit.PlayerNameMax))
	w.m.u64(hero+uint64(p.Unit.Fields["unitDataPtr"].Offset), hero+0x4000)
	invHero := hero + 0x5000
	w.m.zeros(invHero, 0x200)
	w.m.u64(hero+uint64(p.Unit.Fields["inventoryPtr"].Offset), invHero)
	w.setStats(hero, [][3]int64{{0, 12, 50}}, true)
	w.setPath(hero, 111, 222, 1)

	p.Skills.Names = map[uint16]string{0: "Attack", 54: "Teleport"}
	sl := hero + 0x600000
	w.m.u64(hero+uint64(p.Unit.Fields["skillListPtr"].Offset), sl)
	leftP1, leftP2, rightP1, rightP2 := sl+0x10000, sl+0x20000, sl+0x30000, sl+0x40000
	// Attack skill 0 is a valid left skill ID and must not be treated as missing.
	putLeftRightChain(m, sl, uint64(p.Skills.LeftOffset), uint64(p.Skills.RightOffset), leftP1, leftP2, rightP1, rightP2, 0, 54)
	// Keep skill-list node area away from our manual chain offsets: place node list far away? HeadOffset is 0 so ensure sl[0] stays 0.

	mon := uint64(0x50200000)
	w.placeUnit(0, mon, 1, 501, 29) // SandRaider
	w.setPath(mon, 333, 444, 0)
	w.m.u32(mon+uint64(p.Unit.Fields["mode"].Offset), 2)

	obj := uint64(0x50300000)
	w.placeUnit(5, obj, 2, 601, 0xFF000034) // masked to 0x34 by customProfile mask 0xFF
	w.setPath(obj, 55, 66, 0)
	w.m.u32(obj+uint64(p.Unit.Fields["mode"].Offset), 2)

	item := uint64(0x50500000)
	w.placeUnit(9, item, 4, 701, 0)
	w.setPath(item, 12, 34, 0)

	unknownMon := uint64(0x50700000)
	w.placeUnit(2, unknownMon, 1, 502, 60000) // not in monsters table

	r := newTestReader(p, m, "warhero")
	snap, err := r.Snapshot(context.Background(), []uint32{0, 1, 2, 4}, 100)
	if err != nil {
		t.Fatal(err)
	}
	mp := snap.MainPlayer
	if mp == nil {
		t.Fatal("expected main player")
	}
	if mp.AreaName != "Rogue Encampment" || mp.ClassName != "Warlock" || mp.ModeName != p.Display.PlayerModes[3] {
		t.Fatalf("main names wrong: area=%q class=%q mode=%q", mp.AreaName, mp.ClassName, mp.ModeName)
	}
	if len(mp.StateList) != 3 || mp.StateList[0].ID != 0 || mp.StateList[1].ID != 2 || mp.StateList[2].ID != 32 {
		t.Fatalf("main StateList not sorted/present: %+v", mp.StateList)
	}
	if mp.StateNames[2] != "Poison" || mp.StateList[0].Name != p.Display.States[0] {
		t.Fatalf("state names missing: %+v %v", mp.StateList, mp.StateNames)
	}
	if mp.LeftSkill == nil || mp.LeftSkill.ID != 0 || mp.LeftSkill.Name != "Attack" {
		t.Fatalf("left skill wrong (ID 0 valid): %+v", mp.LeftSkill)
	}
	if mp.RightSkill == nil || mp.RightSkill.ID != 54 || mp.RightSkill.Name != "Teleport" {
		t.Fatalf("right skill wrong: %+v", mp.RightSkill)
	}

	byID := map[uint32]Unit{}
	for _, u := range snap.Units {
		byID[u.UnitID] = u
	}
	mu := byID[501]
	if mu.Name != p.Display.Monsters[29] || mu.Name == "" || mu.ModeName != p.Display.NPCModes[2] || mu.ClassName != "" {
		t.Fatalf("monster name/mode wrong: name=%q mode=%q class=%q", mu.Name, mu.ModeName, mu.ClassName)
	}
	ou := byID[601]
	if ou.Name != p.Display.Objects[0x34] || ou.Name == "" || ou.ModeName != "Opened" {
		t.Fatalf("object name/mode wrong: name=%q mode=%q", ou.Name, ou.ModeName)
	}
	iu := byID[701]
	if iu.ItemCode != "hax" || iu.ItemName != p.Display.Items[0].Name || iu.ModeName != "" {
		t.Fatalf("item code/name wrong: code=%q name=%q mode=%q", iu.ItemCode, iu.ItemName, iu.ModeName)
	}
	um := byID[502]
	if um.Name != "" {
		t.Fatalf("unknown monster ID must leave Name empty, got %q", um.Name)
	}

	// Unreadable left chain step -> nil left skill, right still resolved, never skill 0 fabricated.
	m.u64(leftP1, 0xDEAD0000) // unmapped target for u64[p1]
	snap2, err := r.Snapshot(context.Background(), []uint32{0}, 10)
	if err != nil || snap2.MainPlayer == nil {
		t.Fatalf("snapshot failed: %v", err)
	}
	if snap2.MainPlayer.LeftSkill != nil {
		t.Fatalf("unreadable left chain must yield nil leftSkill: %+v", snap2.MainPlayer.LeftSkill)
	}
	if snap2.MainPlayer.RightSkill == nil || snap2.MainPlayer.RightSkill.ID != 54 {
		t.Fatalf("right skill should still resolve: %+v", snap2.MainPlayer.RightSkill)
	}
	// Null intermediate pointer -> absent leftSkill, not pointer to 0.
	m.u64(leftP1, 0)
	snap3, _ := r.Snapshot(context.Background(), []uint32{0}, 10)
	if snap3.MainPlayer.LeftSkill != nil {
		t.Fatalf("null left chain must yield nil: %+v", snap3.MainPlayer.LeftSkill)
	}
}

func TestUnitDataJSONFlattensAndOmitsUnresolved(t *testing.T) {
	u := Unit{Name: "P", UnitData: UnitData{AreaName: "Rogue Encampment", StateNames: map[uint16]string{}, StateList: []StateInfo{}}}
	b, err := json.Marshal(u)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `"areaName":"Rogue Encampment"`) || !strings.Contains(s, `"stateList":[]`) {
		t.Fatalf("embedded JSON fields not flattened: %s", s)
	}
	for _, forbidden := range []string{`"unitData"`, `"leftSkill"`, `"mapSeed"`, `"inventory"`} {
		if strings.Contains(s, forbidden) {
			t.Fatalf("omitempty failed for %s: %s", forbidden, s)
		}
	}
}
