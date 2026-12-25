package profile

import (
	"encoding/json"
	"os"
	"testing"
)

func TestExpansionRuntimeMatchesCatalogTables(t *testing.T) {
	rt, err := Load("../../profiles/3.4.95041.runtime.json")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../profiles/3.4.95041.catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Structs map[string]map[string]json.RawMessage `json:"structs"`
		Tables  struct {
			KeyBindings struct {
				ActionIDs          map[string]uint32 `json:"actionIds"`
				SkillSlotActionIDs map[string]uint32 `json:"skillSlotActionIds"`
			} `json:"keyBindings"`
			Quests struct {
				RecordBytes       int `json:"recordBytes"`
				CompletionMaskHex string
				Slots             map[string]struct {
					WordIndex  int `json:"wordIndex"`
					ByteOffset int `json:"byteOffset"`
				} `json:"slots"`
			} `json:"quests"`
			MapSeed struct {
				ActMiscOffset  string `json:"actMiscOffset"`
				InitHashOffset string `json:"initHashOffset"`
				EndHashOffset  string `json:"endHashOffset"`
				Multiplier     string `json:"multiplier"`
				Addend         uint32 `json:"addend"`
				Inv            string `json:"multiplierInverse"`
			} `json:"mapSeed"`
			Merc struct {
				MonsterIDs []uint32 `json:"monsterIds"`
			} `json:"mercenaryRules"`
			DisplaySummary struct {
				Counts map[string]int `json:"counts"`
			} `json:"displayMetadataSummary"`
		} `json:"tables"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}

	if len(rt.KeyBindings.ActionIDs) != len(doc.Tables.KeyBindings.ActionIDs) {
		t.Fatalf("actionIds count mismatch")
	}
	for name, id := range doc.Tables.KeyBindings.ActionIDs {
		if rt.KeyBindings.ActionIDs[name] != id {
			t.Errorf("actionIds[%s]: runtime=%d catalog=%d", name, rt.KeyBindings.ActionIDs[name], id)
		}
	}
	for name, id := range doc.Tables.KeyBindings.SkillSlotActionIDs {
		if rt.KeyBindings.SkillSlotActionIDs[name] != id {
			t.Errorf("skillSlotActionIds[%s] mismatch", name)
		}
	}

	if uint64(rt.Quests.RecordBytes) != uint64(doc.Tables.Quests.RecordBytes) || len(rt.Quests.Slots) != len(doc.Tables.Quests.Slots) {
		t.Fatalf("quest record/slot count mismatch")
	}
	for name, cs := range doc.Tables.Quests.Slots {
		rs, ok := rt.Quests.Slots[name]
		if !ok || rs.WordIndex != cs.WordIndex || uint64(rs.ByteOffset) != uint64(cs.ByteOffset) {
			t.Errorf("quest slot %s mismatch: runtime=%+v catalog=%+v", name, rs, cs)
		}
	}

	if uint64(rt.MapSeed.ActMiscOffset) != parseHexT(t, doc.Tables.MapSeed.ActMiscOffset) ||
		uint64(rt.MapSeed.InitHashOffset) != parseHexT(t, doc.Tables.MapSeed.InitHashOffset) ||
		uint64(rt.MapSeed.EndHashOffset) != parseHexT(t, doc.Tables.MapSeed.EndHashOffset) ||
		uint64(rt.MapSeed.Multiplier) != parseHexT(t, doc.Tables.MapSeed.Multiplier) ||
		uint64(rt.MapSeed.MultiplierInverse) != parseHexT(t, doc.Tables.MapSeed.Inv) ||
		rt.MapSeed.Addend != doc.Tables.MapSeed.Addend {
		t.Fatalf("mapSeed runtime and catalog mismatch")
	}

	gotWPCounts := map[string]int{
		"states": len(rt.Display.States), "areas": len(rt.Display.Areas), "classes": len(rt.Display.Classes),
		"playerModes": len(rt.Display.PlayerModes), "npcModes": len(rt.Display.NPCModes), "objectModes": len(rt.Display.ObjectModes),
		"monsters": len(rt.Display.Monsters), "objects": len(rt.Display.Objects), "items": len(rt.Display.Items),
		"waypointOrder": len(rt.Display.WaypointOrder), "rotwCategoryCodes": len(rt.Items.RotwCategoryCodes),
	}
	for k, v := range gotWPCounts {
		if doc.Tables.DisplaySummary.Counts[k] != v {
			t.Errorf("displayMetadataSummary count %s: catalog=%d runtime=%d", k, doc.Tables.DisplaySummary.Counts[k], v)
		}
	}
}

func parseHexT(t *testing.T, s string) uint64 {
	t.Helper()
	v, err := ParseHex(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
