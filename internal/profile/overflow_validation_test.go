package profile

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

func TestValidationRejectsOverflowingOffsetSpans(t *testing.T) {
	raw := validJSON(t)
	mutate := func(fn func(map[string]any)) []byte {
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		fn(doc)
		b, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	obj := func(v any) map[string]any { return v.(map[string]any) }
	const maxHex = "0xffffffffffffffff"

	cases := []struct {
		name string
		fn   func(map[string]any)
	}{
		{"items qualityOffset", func(d map[string]any) { obj(d["items"])["qualityOffset"] = maxHex }},
		{"items ownerNpcOffset", func(d map[string]any) { obj(d["items"])["ownerNpcOffset"] = maxHex }},
		{"items flagsOffset", func(d map[string]any) { obj(d["items"])["flagsOffset"] = maxHex }},
		{"items equipSlotOffset", func(d map[string]any) { obj(d["items"])["equipSlotOffset"] = maxHex }},
		{"items invPageOffset", func(d map[string]any) { obj(d["items"])["invPageOffset"] = maxHex }},
		{"items stackQuantityOffset", func(d map[string]any) { obj(d["items"])["stackQuantityOffset"] = maxHex }},
		{"items extraDataOffset", func(d map[string]any) { obj(d["items"])["extraDataOffset"] = maxHex }},
		{"items extraParentUnitOffset", func(d map[string]any) { obj(d["items"])["extraParentUnitOffset"] = maxHex }},
		{"items stashOrderOffset", func(d map[string]any) { obj(d["items"])["stashOrderOffset"] = maxHex }},
		{"quests byteOffset wrap", func(d map[string]any) {
			slot := obj(obj(obj(d["quests"])["slots"])["Act1DenOfEvil"])
			slot["byteOffset"] = "0xfffffffffffffffe"
			slot["wordIndex"] = int64(0x7fffffffffffffff)
		}},
		{"waypoints maskOffset", func(d map[string]any) { obj(d["waypoints"])["maskOffset"] = maxHex }},
		{"roster nextOffset", func(d map[string]any) { obj(d["roster"])["nextOffset"] = maxHex }},
		{"roster nameOffset", func(d map[string]any) { obj(d["roster"])["nameOffset"] = maxHex }},
		{"roster playerIdOffset", func(d map[string]any) { obj(d["roster"])["playerIdOffset"] = maxHex }},
		{"roster areaOffset", func(d map[string]any) { obj(d["roster"])["areaOffset"] = maxHex }},
		{"roster xOffset", func(d map[string]any) { obj(d["roster"])["xOffset"] = maxHex }},
		{"roster yOffset", func(d map[string]any) { obj(d["roster"])["yOffset"] = maxHex }},
		{"mapSeed actMiscOffset", func(d map[string]any) { obj(d["mapSeed"])["actMiscOffset"] = maxHex }},
		{"mapSeed initHashOffset", func(d map[string]any) { obj(d["mapSeed"])["initHashOffset"] = maxHex }},
		{"mapSeed endHashOffset", func(d map[string]any) { obj(d["mapSeed"])["endHashOffset"] = maxHex }},
		{"hotbar skillIdOffset", func(d map[string]any) { obj(d["hotbar"])["skillIdOffset"] = maxHex }},
		{"mercenary hasMercMenuOffset", func(d map[string]any) { obj(d["mercenary"])["hasMercMenuOffset"] = maxHex }},
		{"unit field offset", func(d map[string]any) { obj(obj(obj(d["unit"])["fields"])["unitType"])["offset"] = maxHex }},
		{"paths dynamicX", func(d map[string]any) { obj(d["paths"])["dynamicX"] = maxHex }},
		{"client hoverFlagOffset", func(d map[string]any) { obj(d["client"])["hoverFlagOffset"] = "0xfffffffffffffffe" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("panicked on max-Hex offset: %v", r)
				}
			}()
			if _, err := Parse(mutate(tc.fn)); err == nil {
				t.Fatal("accepted overflowing offset/width")
			}
		})
	}
}

func TestWaypointsReadSizeMinimumInGoAndSchema(t *testing.T) {
	for _, readSize := range []string{"0x0", "0x1"} {
		t.Run(readSize, func(t *testing.T) {
			p, err := Parse(validJSON(t))
			if err != nil {
				t.Fatal(err)
			}
			v, _ := ParseHex(readSize)
			p.Waypoints.ReadSize = Hex(v)
			p.Waypoints.MaskOffset = 0
			p.Waypoints.MaskBytes = 1
			p.Display.WaypointOrder = p.Display.WaypointOrder[:8]
			if err := p.Validate(); err == nil {
				t.Fatalf("Validate accepted waypoints.readSize=%s", readSize)
			}
		})
	}

	schemaBytes, err := os.ReadFile("../../profiles/schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(schemaBytes, &schema); err != nil {
		t.Fatal(err)
	}
	readSizeSchema := schema["properties"].(map[string]any)["waypoints"].(map[string]any)["properties"].(map[string]any)["readSize"].(map[string]any)
	pattern, ok := readSizeSchema["pattern"].(string)
	if !ok {
		t.Fatal("schema waypoints.readSize has no minimum pattern constraint")
	}
	re := regexp.MustCompile(pattern)
	for _, bad := range []string{"0x0", "0x00", "0x1", "0x01"} {
		if re.MatchString(bad) {
			t.Errorf("schema pattern accepted %s", bad)
		}
	}
	for _, good := range []string{"0x2", "0x10", "0x100"} {
		if !re.MatchString(good) {
			t.Errorf("schema pattern rejected %s", good)
		}
	}
}
