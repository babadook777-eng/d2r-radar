package recovery

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"d2rradar/internal/profile"
)

func loadRealProfile(t *testing.T) *profile.Profile {
	t.Helper()
	p, err := profile.Load(filepath.Join("..", "..", "profiles", "95041.runtime.json"))
	if err != nil {
		t.Fatalf("load real runtime profile: %v", err)
	}
	return p
}

func synthProfileJSON(t *testing.T, sizeOfImage uint32, globals map[string]profile.Global) []byte {
	t.Helper()
	p := loadRealProfile(t).Clone()
	p.SizeOfImage = profile.Hex(sizeOfImage)
	p.Globals = globals
	// Ensure unitTable.global exists and is available so base profile is valid.
	if _, ok := globals[p.UnitTable.Global]; !ok {
		p.Globals["UnitTable"] = profile.Global{
			RVA: 0x5000, Access: "direct", ValueType: "inlineTable",
			Description: "unit table", Evidence: "synthetic",
		}
	}
	// Sections in a reduced synthetic global map must only reference globals
	// present (and available) in that map so the base profile passes Parse.
	availName := func(name string) string {
		if g, ok := globals[name]; ok && g.Available() {
			return name
		}
		return p.UnitTable.Global
	}
	p.Quests.Global = availName(p.Quests.Global)
	p.Waypoints.Global = availName(p.Waypoints.Global)
	p.Roster.Global = availName(p.Roster.Global)
	p.Hotbar.PersistedBaseGlobal = availName(p.Hotbar.PersistedBaseGlobal)
	p.Hotbar.SelectorGlobal = availName(p.Hotbar.SelectorGlobal)
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func gAvail(rva uint64, access string) profile.Global {
	return profile.Global{
		RVA: profile.Hex(rva), Access: access, ValueType: "ptr",
		Description: "synthetic global", Evidence: "static+live",
	}
}

func putPatternAt(text []byte, off int, hexPat string) {
	p, err := ParsePattern(hexPat)
	if err != nil {
		panic(err)
	}
	copy(text[off:], p.Bytes)
}

func findResult(t *testing.T, rep *Report, name string) ResultEntry {
	t.Helper()
	for _, r := range rep.Results {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("result %q not found in %d results", name, len(rep.Results))
	return ResultEntry{}
}

func TestRecoverPositiveDirectRIPAndNibble(t *testing.T) {
	text := make([]byte, 0x2000)
	// UnitTable direct u32 at hit+7; pattern is 7 bytes.
	putPatternAt(text, 0x100, "48 03 C7 49 8B 8C C6")
	binary.LittleEndian.PutUint32(text[0x100+7:], 0x9000)
	// RIP-relative positive disp at hit 0x1200.
	putPatternAt(text, 0x200, "48 8B 05 ?? ?? ?? ?? 48 85 C0")
	target1 := uint64(0xA000)
	disp1 := int64(target1) - int64(0x1200+7)
	binary.LittleEndian.PutUint32(text[0x200+3:], uint32(int32(disp1)))
	// Nibble wildcard ?5 matching 15 (low nibble 5, high nibble free): pattern 48 8D ?5 ... at 0x1300.
	putPatternAt(text, 0x300, "48 8D ?5 ?? ?? ?? ??")
	text[0x300+2] = 0x15
	target2 := uint64(0xB234)
	disp2 := int64(target2) - int64(0x1300+7)
	binary.LittleEndian.PutUint32(text[0x300+3:], uint32(int32(disp2)))

	exe := buildSynthPE(t, synthPEOpts{
		sizeOfImage: 0x10000, fileVersion: "3.4.95041",
		sections: []synthSection{{name: ".text", rva: 0x1000, vsize: 0x2000, raw: text, chars: testTextChars}},
	})
	profJSON := synthProfileJSON(t, 0x10000, map[string]profile.Global{
		"UnitTable":  gAvail(0x1111, "direct"),
		"RIPOne":     gAvail(0x2222, "pointer"),
		"NibbleGlob": gAvail(0x3333, "direct"),
		"MissingLoc": gAvail(0x4444, "direct"),
		"AlreadyOff": {Access: "unavailable", ValueType: "unavailable", Description: "off", Evidence: "old"},
	})
	cat := map[string]any{
		"aobSignatures": []map[string]any{
			{"name": "UnitTable", "patternHex": "48 03 C7 49 8B 8C C6", "formula": "u32@rva+7", "value": "0x9000", "evidence": "aob_rip_target_verified"},
			{"name": "RIPOne", "patternHex": "48 8B 05 ?? ?? ?? ?? 48 85 C0", "formula": "rva+7+disp32(@rva+3)", "value": "0xA000", "evidence": "aob_rip_target_verified"},
			{"name": "NibbleGlob", "patternHex": "48 8D ?5 ?? ?? ?? ??", "formula": "rva+7+disp32(@rva+3)", "value": "0xDEAD", "evidence": "aob_rip_target_verified"},
		},
	}
	catJSON, _ := json.Marshal(cat)

	rep, candBytes, err := Recover(exe, profJSON, catJSON, Options{})
	if err != nil {
		t.Fatalf("Recover err: %v", err)
	}
	if !rep.Identity.Matched || rep.SemanticVerified {
		t.Fatalf("identity/semantic flags wrong: %+v", rep.Identity)
	}
	if findResult(t, rep, "UnitTable").Status != "resolved" || findResult(t, rep, "UnitTable").ResolvedRVA != "0x9000" {
		t.Fatalf("UnitTable result: %+v", findResult(t, rep, "UnitTable"))
	}
	if findResult(t, rep, "NibbleGlob").ResolvedRVA != "0xb234" {
		t.Fatalf("NibbleGlob result: %+v", findResult(t, rep, "NibbleGlob"))
	}
	ng := findResult(t, rep, "NibbleGlob")
	if ng.CatalogRVAEqual == nil || *ng.CatalogRVAEqual {
		t.Fatal("expected CatalogRVAEqual=false for differing reference value")
	}

	cand, err := profile.Parse(candBytes)
	if err != nil {
		t.Fatalf("candidate must pass strict profile.Parse: %v", err)
	}
	if cand.Globals["UnitTable"].RVA != profile.Hex(0x9000) || cand.Globals["RIPOne"].RVA != profile.Hex(0xA000) {
		t.Fatalf("candidate RVAs not applied: %+v", cand.Globals)
	}
	if cand.Globals["NibbleGlob"].Evidence == "static+live" {
		t.Fatal("candidate must not carry forward static+live evidence for AOB-only offset")
	}
	// Unrecovered previously-available global must NOT keep stale RVA.
	if g := cand.Globals["MissingLoc"]; g.Access != "unavailable" || g.RVA != 0 {
		t.Fatalf("unrecovered global kept stale address: %+v", g)
	}
	if g := cand.Globals["AlreadyOff"]; g.Access != "unavailable" {
		t.Fatalf("already-unavailable global changed: %+v", g)
	}
	if rep.Candidate.Complete {
		t.Fatal("candidate with MissingLoc unresolved must not be Complete")
	}
}

func TestRecoverZeroHitAndMultiHitAmbiguity(t *testing.T) {
	text := make([]byte, 0x2000)
	putPatternAt(text, 0x100, "DE AD BE EF CA FE")
	putPatternAt(text, 0x400, "DE AD BE EF CA FE")
	// Expansion-like 2-hit pattern with FIRST-hit formula note.
	putPatternAt(text, 0x800, "48 8B 05 ?? ?? ?? ?? 48 85 C0")
	putPatternAt(text, 0x900, "48 8B 05 ?? ?? ?? ?? 48 85 C0")

	exe := buildSynthPE(t, synthPEOpts{
		sizeOfImage: 0x10000, fileVersion: "3.4.95041",
		sections: []synthSection{{name: ".text", rva: 0x1000, vsize: 0x2000, raw: text, chars: testTextChars}},
	})
	profJSON := synthProfileJSON(t, 0x10000, map[string]profile.Global{
		"UnitTable":  gAvail(0x5000, "direct"),
		"Multi":      gAvail(0x1100, "direct"),
		"ExpansionX": gAvail(0x1800, "pointer"),
	})
	// UnitTable has no locator here -> unitTable.global would become unavailable!
	// Give UnitTable a resolvable direct pattern so profile.Validate passes.
	putPatternAt(text, 0x50, "48 03 C7 49 8B 8C C6")
	binary.LittleEndian.PutUint32(text[0x50+7:], 0x7000)
	exe = buildSynthPE(t, synthPEOpts{
		sizeOfImage: 0x10000, fileVersion: "3.4.95041",
		sections: []synthSection{{name: ".text", rva: 0x1000, vsize: 0x2000, raw: text, chars: testTextChars}},
	})

	catJSON, _ := json.Marshal(map[string]any{
		"aobSignatures": []map[string]any{
			{"name": "UnitTable", "patternHex": "48 03 C7 49 8B 8C C6", "formula": "u32@rva+7", "evidence": "aob_rip_target_verified"},
			{"name": "Zero", "patternHex": "AA BB CC DD 99", "formula": "rva+5+disp32(@rva+1)", "evidence": "aob_rip_target_verified"},
			{"name": "Multi", "patternHex": "DE AD BE EF CA FE", "formula": "rva+7+disp32(@rva+3)", "evidence": "aob_rip_target_verified"},
			{"name": "ExpansionX", "patternHex": "48 8B 05 ?? ?? ?? ?? 48 85 C0", "formula": "rva+7+disp32(@rva+3) (FIRST hit only: second hit unrelated)", "evidence": "aob_rip_target_verified"},
		},
	})

	rep, candBytes, err := Recover(exe, profJSON, catJSON, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if r := findResult(t, rep, "Zero"); r.Status != "zero_hit" || r.HitCount != 0 {
		t.Fatalf("Zero result: %+v", r)
	}
	if r := findResult(t, rep, "Multi"); r.Status != "ambiguous" || r.HitCount != 2 || len(r.HitRvas) != 2 {
		t.Fatalf("Multi result: %+v", r)
	}
	if r := findResult(t, rep, "ExpansionX"); r.Status != "ambiguous" {
		t.Fatalf("FIRST-hit note must still flag multi-hit as ambiguous: %+v", r)
	}
	cand, err := profile.Parse(candBytes)
	if err != nil {
		t.Fatalf("candidate should stay schema-valid when UnitTable resolves: %v", err)
	}
	if cand.Globals["Multi"].Access != "unavailable" || cand.Globals["Multi"].RVA != 0 {
		t.Fatalf("ambiguous global must not pick first hit: %+v", cand.Globals["Multi"])
	}
}

func TestRecoverIdentityMismatchFailClosed(t *testing.T) {
	baseProf := synthProfileJSON(t, 0x10000, map[string]profile.Global{
		"UnitTable": gAvail(0x5000, "direct"),
	})
	catJSON := []byte(`{"aobSignatures":[]}`)

	cases := []struct {
		name string
		exe  []byte
	}{
		{"wrong_file_version", buildSynthPE(t, synthPEOpts{sizeOfImage: 0x10000, fileVersion: "3.4.99999"})},
		{"missing_file_version", buildSynthPE(t, synthPEOpts{sizeOfImage: 0x10000, omitVersionResource: true})},
		{"wrong_size_of_image", buildSynthPE(t, synthPEOpts{sizeOfImage: 0x20000, fileVersion: "3.4.95041"})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep, candBytes, err := Recover(tc.exe, baseProf, catJSON, Options{})
			if err == nil {
				t.Fatal("expected identity error")
			}
			if candBytes != nil {
				t.Fatal("candidate bytes must NOT be produced on identity mismatch")
			}
			if rep == nil || rep.Identity.Matched || len(rep.Identity.Errors) == 0 {
				t.Fatalf("expected report with identity errors, got %+v", rep)
			}
		})
	}
}

func TestRecoverRIPBoundaryCases(t *testing.T) {
	buildWithText := func(text []byte, extra []synthSection) []byte {
		secs := []synthSection{{name: ".text", rva: 0x1000, vsize: 0x100, raw: text, chars: testTextChars}}
		secs = append(secs, extra...)
		return buildSynthPE(t, synthPEOpts{sizeOfImage: 0x10000, fileVersion: "3.4.95041", sections: secs})
	}
	profJSON := synthProfileJSON(t, 0x10000, map[string]profile.Global{
		"Edge": gAvail(0x1234, "direct"),
	})
	runOne := func(exe []byte, patternHex string) ResultEntry {
		catJSON, _ := json.Marshal(map[string]any{
			"aobSignatures": []map[string]any{
				{"name": "Edge", "patternHex": patternHex, "formula": "rva+7+disp32(@rva+3)", "evidence": "aob_rip_target_verified"},
			},
		})
		rep, _, err := Recover(exe, profJSON, catJSON, Options{})
		if err != nil {
			t.Fatalf("Recover: %v", err)
		}
		return findResult(t, rep, "Edge")
	}

	// 1. Hit at 0x10FA (3-byte pattern fits inside 0x1000..0x1100), disp32 at 0x10FD spans 0x10FD..0x1101 crossing .text end.
	text := make([]byte, 0x100)
	copy(text[0xFA:], []byte{0x48, 0x8B, 0x05})
	adjacentData := make([]byte, 0x20)
	binary.LittleEndian.PutUint32(adjacentData, 0x00008000) // decoy bytes right after section
	r := runOne(buildWithText(text, []synthSection{{name: ".data", rva: 0x1100, vsize: 0x20, raw: adjacentData, chars: testDataChars}}), "48 8B 05")
	if r.Status != "operand_out_of_bounds" {
		t.Fatalf("cross-section disp operand must fail: %+v", r)
	}

	// 2. Target equals SizeOfImage (0x10000) -> out of bounds.
	text = make([]byte, 0x100)
	copy(text[0x20:], []byte{0x48, 0x8B, 0x05})
	disp := uint32(int32(0x10000 - (0x1020 + 7)))
	binary.LittleEndian.PutUint32(text[0x23:], disp)
	r = runOne(buildWithText(text, nil), "48 8B 05")
	if r.Status != "target_out_of_bounds" {
		t.Fatalf("target == SizeOfImage must be out of bounds: %+v", r)
	}

	// 3. Negative target -> out of bounds.
	negTargetDisp := int32(-0x2000)
	binary.LittleEndian.PutUint32(text[0x23:], uint32(negTargetDisp))
	r = runOne(buildWithText(text, nil), "48 8B 05")
	if r.Status != "target_out_of_bounds" {
		t.Fatalf("negative target must be out of bounds: %+v", r)
	}

	// 4. Target SizeOfImage-1 -> resolved.
	dispLast := uint32(int32(int64(0x10000-1) - int64(0x1020+7)))
	binary.LittleEndian.PutUint32(text[0x23:], dispLast)
	r = runOne(buildWithText(text, nil), "48 8B 05")
	if r.Status != "resolved" || r.ResolvedRVA != "0xffff" {
		t.Fatalf("target SizeOfImage-1 should resolve: %+v", r)
	}
}

func TestRecoverCatalogKindsLocatorsAndAliases(t *testing.T) {
	text := make([]byte, 0x2000)
	// Engine rip_ref global: dispOffset 2, dispInsnSize 7.
	pat := "83 05 ?? ?? ?? ?? 28"
	putPatternAt(text, 0x100, pat)
	// hit = 0x1100; target 0xB000 -> disp = 0xB000 - (0x1100+7).
	binary.LittleEndian.PutUint32(text[0x100+2:], uint32(int32(0xB000-(0x1100+7))))

	// Function anchor mode direct: hit at 0x1202, aobOffset 2 -> target 0x1200.
	putPatternAt(text, 0x202, "40 53 41 56")

	// Unsupported evidence kind: struct displacement, 1 hit.
	putPatternAt(text, 0x300, "42 C6 84 28")

	exe := buildSynthPE(t, synthPEOpts{
		sizeOfImage: 0x10000, fileVersion: "3.4.95041",
		sections: []synthSection{{name: ".text", rva: 0x1000, vsize: 0x2000, raw: text, chars: testTextChars}},
	})
	profJSON := synthProfileJSON(t, 0x10000, map[string]profile.Global{
		"UnitTable": gAvail(0x5000, "direct"),
	})
	catJSON, _ := json.Marshal(map[string]any{
		"aobSignatures": []map[string]any{
			{"name": "DispNotRva", "patternHex": "42 C6 84 28", "formula": "u32@rva+4", "value": "0x1234", "evidence": "struct_displacement_not_rva"},
			{"name": "ProseFormula", "patternHex": "40 53 41 56", "formula": "Computed as rva+7+disp32 at handler RVA 0xFC580", "evidence": "site_rip_target_verified"},
		},
		"engineAddressCatalog": map[string]any{
			"globals": map[string]any{
				"engTimer": map[string]any{
					"rva": "0xB000", "role": "global", "evidence": "aob_rip_target_verified",
					"locator": map[string]any{"patternHex": pat, "mode": "rip_ref", "dispOffset": 2, "dispInsnSize": 7},
				},
				"engSiteOnly": map[string]any{"rva": "0x9999", "role": "global", "evidence": "site_rip_target_verified"},
			},
			"functionAnchors": map[string]any{
				"fnAnchor": map[string]any{
					"rva": "0x1200", "role": "function",
					"locator": map[string]any{"patternHex": "40 53 41 56", "mode": "direct", "aobOffset": 2},
				},
			},
			"aliases": map[string]any{
				"eng_timer_alias": "/engineAddressCatalog/globals/engTimer",
				"deep_leaf_alias": "/engineAddressCatalog/globals/engTimer/rva",
				"broken_alias":    "/engineAddressCatalog/globals/doesNotExist",
			},
		},
	})

	rep, _, err := Recover(exe, profJSON, catJSON, Options{})
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if r := findResult(t, rep, "engTimer"); r.Status != "resolved" || r.ResolvedRVA != "0xb000" {
		t.Fatalf("engTimer: %+v", r)
	}
	if r := findResult(t, rep, "engSiteOnly"); r.Status != "no_locator" || r.ResolvedRVA != "" {
		t.Fatalf("site-only entry must NOT use hardcoded RVA: %+v", r)
	}
	if r := findResult(t, rep, "fnAnchor"); r.Status != "resolved" || r.ResolvedRVA != "0x1200" || r.Kind != "anchor_direct" || r.AppliedToCandidate {
		t.Fatalf("fnAnchor: %+v", r)
	}
	if r := findResult(t, rep, "DispNotRva"); r.Status != "unsupported_formula" {
		t.Fatalf("DispNotRva: %+v", r)
	}
	if r := findResult(t, rep, "ProseFormula"); r.Status != "unsupported_formula" {
		t.Fatalf("ProseFormula: %+v", r)
	}

	aliases := map[string]AliasEntry{}
	for _, a := range rep.Aliases {
		aliases[a.Alias] = a
	}
	if a := aliases["eng_timer_alias"]; a.Status != "resolved" || a.CanonicalName != "engTimer" || a.ResolvedRVA != "0xb000" {
		t.Fatalf("eng_timer_alias: %+v", a)
	}
	if a := aliases["deep_leaf_alias"]; a.Status != "unsupported_target" {
		t.Fatalf("deep_leaf_alias: %+v", a)
	}
	if a := aliases["broken_alias"]; a.Status != "broken_pointer" {
		t.Fatalf("broken_alias: %+v", a)
	}
}

func TestRecoverRealCatalogFormulasIntegration(t *testing.T) {
	prof := loadRealProfile(t)
	catPath := filepath.Join("..", "..", "profiles", "95041.catalog.json")
	catBytes, err := os.ReadFile(catPath)
	if err != nil {
		t.Fatal(err)
	}
	var rawCat struct {
		AOB []struct {
			Name       string `json:"name"`
			PatternHex string `json:"patternHex"`
			Formula    string `json:"formula"`
			Value      string `json:"value"`
			HitCount   int    `json:"hitCount"`
		} `json:"aobSignatures"`
	}
	if err := json.Unmarshal(catBytes, &rawCat); err != nil {
		t.Fatal(err)
	}

	sizeOfImage := uint32(prof.SizeOfImage)
	text := make([]byte, 0x40000) // 256 KiB of synthetic .text at RVA 0x1000
	curOff := 0x100
	expectedResolved := map[string]uint64{}
	for _, sig := range rawCat.AOB {
		if sig.Name == "UI" || sig.Name == "QuestCompletionInfo" || sig.Name == "Quests_disp_not_rva" {
			continue // known semantic/ambiguous/prose cases left unresolved
		}
		p, err := ParsePattern(sig.PatternHex)
		if err != nil {
			t.Fatalf("real pattern %s: %v", sig.Name, err)
		}
		val, err := profile.ParseHex(sig.Value)
		if err != nil {
			t.Fatal(err)
		}
		hitRva := uint64(0x1000 + curOff)
		copy(text[curOff:], p.Bytes)
		switch sig.Name {
		case "UnitTable":
			// u32@rva+7 -> absolute u32 RVA after 7-byte pattern.
			binary.LittleEndian.PutUint32(text[curOff+7:], uint32(val))
		case "Hover":
			// u32@rva+3 - 1
			binary.LittleEndian.PutUint32(text[curOff+3:], uint32(val+1))
		default:
			// RIP formulas rva+7+disp32(@rva+3), rva+6+disp32(@rva+2), rva+11+disp32(@rva+7).
			rule, err := parseAOBFormula(sig.Formula, "aob_rip_target_verified")
			if err != nil {
				t.Fatalf("unexpected formula %q for %s: %v", sig.Formula, sig.Name, err)
			}
			disp := int64(val) - int64(hitRva+rule.InsnSize)
			binary.LittleEndian.PutUint32(text[curOff+int(rule.DispOffset):], uint32(int32(disp)))
		}
		expectedResolved[sig.Name] = val
		curOff += 0x100
	}

	exe := buildSynthPE(t, synthPEOpts{
		sizeOfImage: sizeOfImage, fileVersion: prof.FileVersion,
		sections: []synthSection{{name: ".text", rva: 0x1000, vsize: 0x40000, raw: text, chars: testTextChars}},
	})
	profBytes, _ := os.ReadFile(filepath.Join("..", "..", "profiles", "95041.runtime.json"))
	rep, candBytes, err := Recover(exe, profBytes, catBytes, Options{})
	if err != nil {
		t.Fatalf("Recover real catalog: %v", err)
	}
	for name, wantRVA := range expectedResolved {
		r := findResult(t, rep, name)
		if r.Status != "resolved" {
			t.Errorf("real formula %s did not resolve: %+v", name, r)
		} else if fmt.Sprintf("0x%x", wantRVA) != r.ResolvedRVA {
			t.Errorf("%s resolved %s, want %#x", name, r.ResolvedRVA, wantRVA)
		}
	}
	if findResult(t, rep, "UI").Status != "unsupported_formula" {
		t.Errorf("UI semantic formula must not be blindly resolved: %+v", findResult(t, rep, "UI"))
	}
	if _, err := profile.Parse(candBytes); err != nil {
		t.Fatalf("candidate with UnitTable resolved must pass profile.Parse: %v", err)
	}
}
