package recovery

import (
	"encoding/binary"
	"encoding/json"
	"testing"

	"d2rradar/internal/profile"
)

func TestExplicitDuplicateSectionsAreScannedOnce(t *testing.T) {
	text := make([]byte, 0x200)
	copy(text[0x20:], []byte{0x48, 0x03, 0xC7, 0x49, 0x8B, 0x8C, 0xC6})
	binary.LittleEndian.PutUint32(text[0x20+7:], 0x9100)
	exe := buildSynthPE(t, synthPEOpts{
		sizeOfImage: 0x10000, fileVersion: "3.4.95041",
		sections: []synthSection{{name: ".text", rva: 0x1000, vsize: 0x200, raw: text, chars: testTextChars}},
	})

	img, err := ParsePE(exe)
	if err != nil {
		t.Fatal(err)
	}
	secs, err := img.ScannableSections([]string{".text", ".TEXT", ".text"})
	if err != nil {
		t.Fatal(err)
	}
	if len(secs) != 1 || secs[0].RVA != 0x1000 {
		t.Fatalf("ScannableSections returned duplicates: %+v", secs)
	}

	profJSON := synthProfileJSON(t, 0x10000, map[string]profile.Global{
		"UnitTable": gAvail(0x1111, "direct"),
	})
	cat := map[string]any{
		"aobSignatures": []map[string]any{
			{"name": "UnitTable", "patternHex": "48 03 C7 49 8B 8C C6", "formula": "u32@rva+7", "value": "0x9100"},
		},
	}
	catJSON, err := json.Marshal(cat)
	if err != nil {
		t.Fatal(err)
	}
	rep, _, err := Recover(exe, profJSON, catJSON, Options{Sections: []string{".text", ".text", ".TEXT"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.ScannedSections) != 1 {
		t.Fatalf("repeated -section scanned section %d times: %+v", len(rep.ScannedSections), rep.ScannedSections)
	}
	result := findResult(t, rep, "UnitTable")
	if result.HitCount != 1 || result.Status != "resolved" {
		t.Fatalf("duplicate section inflated hits or broke resolution: %+v", result)
	}
}
