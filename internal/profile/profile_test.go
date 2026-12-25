package profile

import (
	"encoding/json"
	"os"
	"testing"
)

func TestLoadShippedRuntimeProfile(t *testing.T) {
	p, err := Load("../../profiles/3.4.95041.runtime.json")
	if err != nil {
		t.Fatalf("Load shipped: %v", err)
	}
	if p.Build != "3.4.95041" || p.SchemaVersion != 1 || p.Kind != "d2rradar.runtimeProfile" {
		t.Fatalf("unexpected identity: %+v", p)
	}
	if uint64(p.SizeOfImage) != 0x279B000 {
		t.Fatalf("SizeOfImage = %#x", uint64(p.SizeOfImage))
	}
	if p.UnitTable.Buckets != 128 || uint64(p.UnitTable.CategoryStride) != 0x400 {
		t.Fatalf("unexpected unitTable: %+v", p.UnitTable)
	}
	ut, ok := p.Globals["UnitTable"]
	if !ok || !ut.Available() || uint64(ut.RVA) != 0x1EBD5F0 {
		t.Fatalf("unexpected UnitTable global: %+v", ut)
	}
	kb := p.Globals["KeyBindingsOffset"]
	if kb.Available() || kb.Access != "unavailable" {
		t.Fatalf("KeyBindingsOffset should be unavailable: %+v", kb)
	}
	if p.Stats.IDs["Life"] != 6 || p.Stats.FixedPointShift["Life"] != 8 {
		t.Fatalf("unexpected stats config: %+v", p.Stats)
	}
	if p.Unit.Fields["pathPtr"].Offset != 0x38 || p.Paths.AreaOffset != 0x1F8 {
		t.Fatalf("offsets parsed incorrectly")
	}
}

func TestHexJSON(t *testing.T) {
	var h Hex
	if err := json.Unmarshal([]byte(`"0x1Af"`), &h); err != nil || uint64(h) != 0x1af {
		t.Fatalf("hex parse: %v %x", err, uint64(h))
	}
	for _, bad := range []string{`123`, `"123"`, `"0x"`, `"-0x10"`, `"0X10"`, `"0xZZ"`} {
		if err := json.Unmarshal([]byte(bad), &h); err == nil {
			t.Fatalf("expected error for %s", bad)
		}
	}
	if err := json.Unmarshal([]byte(`"0x10"`), &h); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(h)
	if err != nil || string(b) != `"0x10"` {
		t.Fatalf("marshal = %s, %v", b, err)
	}
	if _, err := ParseHex("dead"); err == nil {
		t.Fatal("expected missing 0x prefix error")
	}
	if v, err := ParseHex("0x0"); err != nil || v != 0 {
		t.Fatalf("zero hex: %v %v", v, err)
	}
}

func validJSON(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../profiles/3.4.95041.runtime.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestStrictJSONAndValidation(t *testing.T) {
	raw := validJSON(t)
	if _, err := Parse(raw); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	mutate := func(fn func(map[string]any)) []byte {
		var document map[string]any
		if err := json.Unmarshal(raw, &document); err != nil {
			t.Fatal(err)
		}
		fn(document)
		data, err := json.Marshal(document)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	nested := func(document map[string]any, keys ...string) map[string]any {
		current := document
		for _, key := range keys {
			current = current[key].(map[string]any)
		}
		return current
	}

	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"top unknown", mutate(func(d map[string]any) { d["bogus"] = 1 })},
		{"nested unknown", mutate(func(d map[string]any) { nested(d, "stats")["bogus"] = 1 })},
		{"trailing json", append(append([]byte{}, raw...), []byte(` {}`)...)},
		{"bad hex pattern", mutate(func(d map[string]any) { d["sizeOfImage"] = "123456" })},
		{"schema version", mutate(func(d map[string]any) { d["schemaVersion"] = 2 })},
		{"kind", mutate(func(d map[string]any) { d["kind"] = "other" })},
		{"missing buckets", mutate(func(d map[string]any) { delete(nested(d, "unitTable"), "buckets") })},
		{"zero buckets", mutate(func(d map[string]any) { nested(d, "unitTable")["buckets"] = 0 })},
		{"zero rva available", mutate(func(d map[string]any) { nested(d, "globals", "UnitTable")["rva"] = "0x0" })},
		{"bad access", mutate(func(d map[string]any) { nested(d, "globals", "UnitTable")["access"] = "write" })},
		{"bad unit field type", mutate(func(d map[string]any) { nested(d, "unit", "fields", "pathPtr")["type"] = "u128" })},
		{"missing required unit field", mutate(func(d map[string]any) { delete(nested(d, "unit", "fields"), "pathPtr") })},
		{"missing global ref", mutate(func(d map[string]any) { nested(d, "unitTable")["global"] = "Nope" })},
		{"menu out of buffer", mutate(func(d map[string]any) { nested(d, "client", "menus")["MapShown"] = "0x999" })},
		{"hover offset out of block", mutate(func(d map[string]any) { nested(d, "client")["hoverIDOffset"] = "0xFF" })},
		{"record size", mutate(func(d map[string]any) { nested(d, "stats")["recordSize"] = 10 })},
		{"shift too large", mutate(func(d map[string]any) { nested(d, "stats", "fixedPointShift")["Life"] = 32 })},
		{"missing fileVersion", mutate(func(d map[string]any) { d["fileVersion"] = "" })},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse(tc.data); err == nil {
				t.Fatalf("expected validation error, got nil")
			}
		})
	}

	// Unavailable zero address is valid and description present.
	if _, err := Parse(raw); err != nil {
		t.Fatalf("shipped profile with unavailable globals must pass: %v", err)
	}
}

func TestValidationMessagesAndCopy(t *testing.T) {
	p, err := Load("../../profiles/3.4.95041.runtime.json")
	if err != nil {
		t.Fatal(err)
	}
	p2 := p.Clone()
	p2.Unit.Fields["pathPtr"] = Field{Offset: 0x99, Type: "u64"}
	if p.Unit.Fields["pathPtr"].Offset != 0x38 {
		t.Fatal("Clone must deep copy maps")
	}
	if p2.Paths.DynamicX != p.Paths.DynamicX {
		t.Fatal("Clone changed scalar")
	}
	if _, err := p.Global("Nope"); err == nil {
		t.Fatal("expected missing global error")
	}
}
