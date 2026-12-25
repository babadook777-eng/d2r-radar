package profile

import (
	"encoding/json"
	"os"
	"testing"
)

func TestShippedProfileHasExpansionSections(t *testing.T) {
	p, err := Load("../../profiles/3.4.95041.runtime.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Display.States) != 188 || len(p.Display.Areas) == 0 || len(p.Display.Monsters) == 0 ||
		len(p.Display.Objects) == 0 || len(p.Display.Items) != 692 || len(p.Display.WaypointOrder) != 39 {
		t.Fatalf("display metadata incomplete: states=%d items=%d wp=%d", len(p.Display.States), len(p.Display.Items), len(p.Display.WaypointOrder))
	}
	if p.Display.Classes[7] != "Warlock" || p.Display.Classes[0] != "Amazon" {
		t.Fatalf("unexpected classes: %v", p.Display.Classes[7])
	}
	if len(p.Items.RotwCategoryCodes) != 91 {
		t.Fatalf("rotw category codes = %d, want 91", len(p.Items.RotwCategoryCodes))
	}
	if p.Quests.RecordBytes != 96 || len(p.Quests.Slots) != 27 {
		t.Fatalf("quest config wrong: %+v", p.Quests)
	}
	if uint64(p.KeyBindings.BlobRVA) != 0x19E85E4 || p.KeyBindings.RawRecordCount != 138 {
		t.Fatalf("keybinding config wrong: %+v", p.KeyBindings)
	}
	// The quarantined legacy KeyBindingsOffset global must remain unavailable.
	if kb := p.Globals["KeyBindingsOffset"]; kb.Available() {
		t.Fatalf("KeyBindingsOffset must remain unavailable: %+v", kb)
	}
}

func TestExpansionConfigValidationAndClone(t *testing.T) {
	p, err := Load("../../profiles/3.4.95041.runtime.json")
	if err != nil {
		t.Fatal(err)
	}
	// Deep copy checks for every new map/slice.
	c := p.Clone()
	c.Display.States[1] = "MUTATED"
	c.Display.Items[0] = ItemMeta{Code: "ZZZ", Name: "Mut"}
	c.Items.RotwCategoryCodes["zzz"] = "gems_tab"
	c.Quests.Slots["Bad"] = QuestSlot{WordIndex: 99}
	c.KeyBindings.ActionIDs["Bad"] = 999
	c.KeyBindings.SkillSlotActionIDs["Bad"] = 999
	c.Display.WaypointOrder[0] = 99999
	if p.Display.States[1] == "MUTATED" || p.Display.Items[0].Code == "ZZZ" ||
		p.Items.RotwCategoryCodes["zzz"] != "" || p.Quests.Slots["Bad"].WordIndex == 99 ||
		p.KeyBindings.ActionIDs["Bad"] == 999 || p.KeyBindings.SkillSlotActionIDs["Bad"] == 999 ||
		p.Display.WaypointOrder[0] == 99999 {
		t.Fatal("Clone shared new maps/slices")
	}
	if _, ok := p.KeyBindings.ActionIDs["Bad"]; ok {
		t.Fatal("Clone leaked map entry")
	}

	base := validJSON(t)
	mutate := func(fn func(d map[string]any)) []byte {
		var doc map[string]any
		if err := json.Unmarshal(base, &doc); err != nil {
			t.Fatal(err)
		}
		fn(doc)
		b, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	obj := func(d map[string]any, k string) map[string]any { return d[k].(map[string]any) }

	badCases := map[string][]byte{
		"unknown display key": mutate(func(d map[string]any) { obj(d, "display")["bogus"] = 1 }),
		"missing display":     mutate(func(d map[string]any) { delete(d, "display") }),
		"empty states":        mutate(func(d map[string]any) { obj(obj(d, "display"), "states")["1"] = "" }),
		"waypoint dup": mutate(func(d map[string]any) {
			wpo := d["display"].(map[string]any)["waypointOrder"].([]any)
			wpo[1] = wpo[0]
		}),
		"waypoint too many":        mutate(func(d map[string]any) { obj(d, "waypoints")["maskBytes"] = 1 }),
		"item offset exceeds read": mutate(func(d map[string]any) { obj(d, "items")["extraDataOffset"] = "0xB4" }),
		"bad rotw category": mutate(func(d map[string]any) {
			m := obj(obj(d, "items"), "rotwCategoryCodes")
			for k := range m {
				m[k] = "invalid_tab"
				break
			}
		}),
		"quest bad offset": mutate(func(d map[string]any) {
			s := obj(obj(d, "quests"), "slots")["Act1DenOfEvil"].(map[string]any)
			s["byteOffset"] = "0x200"
		}),
		"quest unknown global":           mutate(func(d map[string]any) { obj(d, "quests")["global"] = "NoSuchGlobal" }),
		"waypoint bad mask range":        mutate(func(d map[string]any) { obj(d, "waypoints")["maskOffset"] = "0x100" }),
		"roster field outside node read": mutate(func(d map[string]any) { obj(d, "roster")["nextOffset"] = "0x200" }),
		"mapseed bad inverse":            mutate(func(d map[string]any) { obj(d, "mapSeed")["multiplierInverse"] = "0x123" }),
		"keybind record past blob":       mutate(func(d map[string]any) { obj(d, "keyBindings")["rawRecordCount"] = 1000 }),
		"keybind duplicate action id": mutate(func(d map[string]any) {
			obj(obj(d, "keyBindings"), "actionIds")["InventoryCopy"] = obj(obj(d, "keyBindings"), "actionIds")["Inventory"]
		}),
		"hotbar bad stride": mutate(func(d map[string]any) { obj(d, "hotbar")["bankRecordStride"] = "0x01" }),
		"merc duplicate id": mutate(func(d map[string]any) {
			mi := obj(d, "mercenary")["monsterIds"].([]any)
			mi[1] = mi[0]
		}),
		"merc menu offset out of buffer": mutate(func(d map[string]any) { obj(d, "mercenary")["hasMercMenuOffset"] = "0x2000" }),
	}
	for name, data := range badCases {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse(data); err == nil {
				t.Fatalf("expected validation error for %s", name)
			}
		})
	}
}

func TestSchemaAndCatalogCoverExpansion(t *testing.T) {
	schemaBytes, err := os.ReadFile("../../profiles/schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(schemaBytes, &schema); err != nil {
		t.Fatal(err)
	}
	props := schema["properties"].(map[string]any)
	reqList := schema["required"].([]any)
	reqSet := map[string]bool{}
	for _, r := range reqList {
		reqSet[r.(string)] = true
	}
	for _, k := range []string{"display", "items", "quests", "waypoints", "roster", "mapSeed", "keyBindings", "hotbar", "mercenary"} {
		if props[k] == nil || !reqSet[k] {
			t.Errorf("schema missing required property %s", k)
		}
	}
}
