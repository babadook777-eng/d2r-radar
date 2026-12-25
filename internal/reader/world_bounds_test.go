package reader

import (
	"testing"

	"d2rradar/internal/profile"
)

func TestActionKeyBindingsUseConfiguredStrideAndTypes(t *testing.T) {
	cfg := profile.KeyBindingsConfig{
		BlobReadBytes:        0x400,
		RawRecordCount:       4,
		RawRecordStride:      0x0E, // custom stride, not 0x0A
		ActionIDCount:        8,
		PrimaryBindingType:   7,
		SecondaryBindingType: 9,
		ActionIDs:            map[string]uint32{"Act2": 2},
		SkillSlotActionIDs:   map[string]uint32{"Slot0": 3},
	}
	blob := make([]byte, cfg.BlobReadBytes)
	for i := range blob {
		blob[i] = 0xA7
	}
	// Record 2: keyOff = 2*0x0E = 0x1C; actionID u32 at keyOff-4 = 0x18, key u16 at 0x1C, type u16 at 0x1E.
	keyOff := uint64(2) * uint64(cfg.RawRecordStride)
	// actionID 3 primary type 7
	putU32LE(blob[keyOff-4:], 3)
	blob[keyOff], blob[keyOff+1] = 0x41, 0x00
	putU16LE(blob[keyOff+2:], 7)
	// record 3 same action 3 secondary type 9 (record 2 second slot ignored later)
	keyOff3 := uint64(3) * uint64(cfg.RawRecordStride)
	putU32LE(blob[keyOff3-4:], 3)
	blob[keyOff3], blob[keyOff3+1] = 0x42, 0x00
	putU16LE(blob[keyOff3+2:], 9)

	out := decodeActionKeyBindings(blob, cfg)
	if out["Slot0"].Key1 != [2]byte{0x41, 0} || out["Slot0"].Key2 != [2]byte{0x42, 0} {
		t.Fatalf("custom stride/bindingType decode failed: %+v", out)
	}
	if out["Act2"].Key1 != [2]byte{0, 0} {
		t.Fatalf("unset action should have zero binding: %+v", out["Act2"])
	}
}

func putU32LE(b []byte, v uint32) {
	b[0], b[1], b[2], b[3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
}
func putU16LE(b []byte, v uint16) { b[0], b[1] = byte(v), byte(v>>8) }

func TestRosterNodeCapAndPartialFailureDoNotFabricate(t *testing.T) {
	f := newWorldExtrasFixture(t)
	p, m := f.p, f.m
	p.Roster.MaxNodes = 3
	listHead := f.alloc(0x200)
	m.u64(f.w.base+uint64(p.Globals["RosterOffset"].RVA), listHead)
	baseNode := uint64(0xB5000000)
	m.u64(listHead+uint64(p.Roster.FirstNodeOffset), baseNode)
	for i := uint64(0); i < 6; i++ {
		nb := baseNode + i*0x1000
		fillByte(m, nb, int(p.Roster.NodeReadSize), 0x11)
		name := []byte{byte('N'), byte('0' + i), 0}
		m.put(nb+uint64(p.Roster.NameOffset), name)
		m.u64(nb+uint64(p.Roster.NextOffset), nb+0x1000)
	}
	r := newTestReader(p, m, "HeroMain")
	ros, warns := r.readRoster(&Unit{UnitID: f.mpID, Name: "HeroMain", X: 10, Y: 20, Area: 1}, nil)
	// Main + at most MaxNodes (3) list entries.
	if len(ros) != 4 || ros[0].Name != "HeroMain" || ros[1].Name != "N0" {
		t.Fatalf("roster MaxNodes cap wrong: %+v warns=%v", ros, warns)
	}
	joined := ""
	for _, w := range warns {
		joined += w + " "
	}
	if joined == "" {
		t.Fatal("expected warning on MaxNodes bound")
	}

	// Unreadable node chain stops after first readable node; never synthesizes later names.
	p.Roster.MaxNodes = 10
	m.u64(baseNode+uint64(p.Roster.NextOffset), uint64(0xEEEE0000))
	ros2, warns2 := r.readRoster(&Unit{UnitID: f.mpID, Name: "HeroMain"}, nil)
	if len(ros2) != 2 || ros2[1].Name != "N0" || len(warns2) == 0 {
		t.Fatalf("partial roster failure handling wrong: %+v %v", ros2, warns2)
	}
}
