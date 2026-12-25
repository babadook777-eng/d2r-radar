package recovery

import (
	"encoding/binary"
	"testing"
)

func TestParseAOBFormulaStrictGrammar(t *testing.T) {
	r, err := parseAOBFormula("rva+7+disp32(@rva+3)", "aob_rip_target_verified")
	if err != nil || r.Kind != RuleRIPRelative || r.InsnSize != 7 || r.DispOffset != 3 {
		t.Fatalf("rip formula: %+v err=%v", r, err)
	}
	// Trailing parenthetical note is tolerated; first-hit semantics are NOT trusted by scanner.
	r2, err := parseAOBFormula("rva+7+disp32(@rva+3) (FIRST hit only: second hit unrelated)", "aob_rip_target_verified")
	if err != nil || r2.Kind != RuleRIPRelative {
		t.Fatalf("rip formula with note: %+v err=%v", r2, err)
	}
	r3, err := parseAOBFormula("u32@rva+7", "aob_rip_target_verified")
	if err != nil || r3.Kind != RuleDirectU32 || r3.DispOffset != 7 {
		t.Fatalf("direct u32 formula: %+v err=%v", r3, err)
	}
	r4, err := parseAOBFormula("u32@rva+3 - 1", "aob_rip_target_verified")
	if err != nil || r4.Kind != RuleDirectU32 || r4.Subtract != 1 {
		t.Fatalf("u32 minus formula: %+v err=%v", r4, err)
	}

	bad := []struct{ f, ev string }{
		{"rva+10+disp32(@rva+6) = arrayBase + screenID; anchor screenID=0x0A", "aob_semantic_verified"},
		{"Computed as rva+7+disp32 at handler RVA 0xFC580; no separate named AOB constant is published.", "site_rip_target_verified"},
		{"u32@rva+4 + 1", "struct_displacement_not_rva"},
		{"u32@rva+4", "struct_displacement_not_rva"}, // evidence kind forbids treating as global RVA
	}
	for _, tc := range bad {
		if _, err := parseAOBFormula(tc.f, tc.ev); err == nil {
			t.Errorf("expected unsupported formula error for %+v", tc)
		}
	}
}

func TestRuleResolveBoundsAndNegativeDisp(t *testing.T) {
	text := make([]byte, 0x100)
	// RIP-relative with negative displacement: hit 0x1010, insnSize 7, disp -> target 0x1001.
	img, err := ParsePE(buildSynthPE(t, synthPEOpts{
		sizeOfImage: 0x10000,
		sections:    []synthSection{{name: ".text", rva: 0x1000, vsize: 0x100, raw: text, chars: testTextChars}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	// Write operand into image data via fresh PE buffer.
	text[0x10+3] = 0
	negDisp := int32(-0x16)
	binary.LittleEndian.PutUint32(text[0x13:], uint32(negDisp)) // 0x1010+7 - 0x16 = 0x1001
	img, err = ParsePE(buildSynthPE(t, synthPEOpts{
		sizeOfImage: 0x10000,
		sections:    []synthSection{{name: ".text", rva: 0x1000, vsize: 0x100, raw: text, chars: testTextChars}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	r := Rule{Kind: RuleRIPRelative, InsnSize: 7, DispOffset: 3}
	target, status, reason := r.resolve(img, 0x1010)
	if status != "" || target != 0x1001 {
		t.Fatalf("negative disp resolve: target=%#x status=%s reason=%s", target, status, reason)
	}

	// direct u32 underflow.
	rDirect := Rule{Kind: RuleDirectU32, DispOffset: 0, Subtract: 5}
	binary.LittleEndian.PutUint32(text[0x20:], 3)
	img, _ = ParsePE(buildSynthPE(t, synthPEOpts{
		sizeOfImage: 0x10000,
		sections:    []synthSection{{name: ".text", rva: 0x1000, vsize: 0x100, raw: text, chars: testTextChars}},
	}))
	if _, status, _ := rDirect.resolve(img, 0x1020); status != "target_out_of_bounds" {
		t.Fatalf("expected underflow target_out_of_bounds, got %s", status)
	}

	// anchor direct underflow: hitRva 0x1000 - aobOffset 0x2000.
	rAnchor := Rule{Kind: RuleAnchorDirect, AOBOffset: 0x2000}
	if _, status, _ := rAnchor.resolve(img, 0x1000); status != "target_out_of_bounds" {
		t.Fatalf("expected anchor underflow target_out_of_bounds, got %s", status)
	}
}
