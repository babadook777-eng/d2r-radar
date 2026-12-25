package recovery

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"d2rradar/internal/profile"
)

const expectedDisabledGlobal = "RecoveryDisabledGlobal"

type reportedDisabledSurface struct {
	Surface      string
	Dependencies []string
}

func disabledSurfacesFromReport(t *testing.T, rep *Report) []reportedDisabledSurface {
	t.Helper()
	raw, err := json.Marshal(rep.Candidate)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		DisabledSurfaces []struct {
			Surface      string   `json:"surface"`
			Dependencies []string `json:"dependencies"`
		} `json:"disabledSurfaces"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	out := make([]reportedDisabledSurface, 0, len(wire.DisabledSurfaces))
	for _, ds := range wire.DisabledSurfaces {
		out = append(out, reportedDisabledSurface{Surface: ds.Surface, Dependencies: ds.Dependencies})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Surface < out[j].Surface })
	return out
}

// runSingleDependencyCase builds a minimal valid base whose UnitTable resolves
// uniquely, then lets configure add and reference the dependency under test.
func runSingleDependencyCase(t *testing.T, configure func(*profile.Profile)) (*Report, *profile.Profile, *profile.Profile) {
	t.Helper()
	base := loadRealProfile(t).Clone()
	base.SizeOfImage = 0x10000
	base.Globals = map[string]profile.Global{"UnitTable": gAvail(0x1111, "direct")}
	base.UnitTable.Global = "UnitTable"
	base.Quests.Global = "UnitTable"
	base.Waypoints.Global = "UnitTable"
	base.Roster.Global = "UnitTable"
	base.Hotbar.PersistedBaseGlobal = "UnitTable"
	base.Hotbar.SelectorGlobal = "UnitTable"
	configure(base)
	baseBefore := base.Clone()
	profJSON, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := profile.Parse(profJSON); err != nil {
		t.Fatalf("test base profile invalid: %v", err)
	}
	profCopyBefore := append([]byte(nil), profJSON...)

	text := make([]byte, 0x2000)
	putPatternAt(text, 0x100, "48 03 C7 49 8B 8C C6")
	binary.LittleEndian.PutUint32(text[0x100+7:], 0x9000)
	exe := buildSynthPE(t, synthPEOpts{
		sizeOfImage: 0x10000, fileVersion: base.FileVersion,
		sections: []synthSection{{name: ".text", rva: 0x1000, vsize: 0x2000, raw: text, chars: testTextChars}},
	})
	catJSON, _ := json.Marshal(map[string]any{"aobSignatures": []map[string]any{
		{"name": "UnitTable", "patternHex": "48 03 C7 49 8B 8C C6", "formula": "u32@rva+7", "evidence": "aob_rip_target_verified"},
	}})

	rep, candBytes, err := Recover(exe, profJSON, catJSON, Options{})
	if err != nil {
		t.Fatalf("Recover failed: %v", err)
	}
	if !bytes.Equal(profJSON, profCopyBefore) {
		t.Fatal("Recover mutated input profile bytes")
	}
	cand, err := profile.Parse(candBytes)
	if err != nil {
		t.Fatalf("candidate must pass strict profile.Parse: %v", err)
	}
	return rep, cand, baseBefore
}

func findReportedSurface(t *testing.T, rep *Report, surface string) reportedDisabledSurface {
	t.Helper()
	for _, ds := range disabledSurfacesFromReport(t, rep) {
		if ds.Surface == surface {
			return ds
		}
	}
	t.Fatalf("disabled surface %q missing from %+v", surface, disabledSurfacesFromReport(t, rep))
	return reportedDisabledSurface{}
}

func assertSentinelGlobal(t *testing.T, cand *profile.Profile) {
	t.Helper()
	g, ok := cand.Globals[expectedDisabledGlobal]
	if !ok {
		t.Fatalf("candidate missing %s sink global", expectedDisabledGlobal)
	}
	if uint64(g.RVA) != math.MaxUint64 || g.Access != "direct" {
		t.Fatalf("sentinel must use overflow-guaranteed direct RVA: %+v", g)
	}
	// Production globalAddr rejects base+RVA when the unsigned sum wraps below base.
	for _, base := range []uint64{0x10000, 0x7ff600000000, 0xfffffffffff00000} {
		if sum := base + uint64(g.RVA); sum >= base {
			t.Fatalf("sentinel RVA did not overflow for base %#x: %#x", base, sum)
		}
	}
}

func TestUnresolvedDependentSectionsFailClosedAndStaySchemaValid(t *testing.T) {
	cases := []struct {
		name         string
		surface      string
		wantDep      string
		configure    func(*profile.Profile)
		checkBinding func(*testing.T, *profile.Profile)
	}{
		{
			name: "QuestInfo", surface: "quests", wantDep: "QuestInfo",
			configure: func(p *profile.Profile) {
				p.Globals["QuestInfo"] = gAvail(0x123456, "doublePointer")
				p.Quests.Global = "QuestInfo"
			},
			checkBinding: func(t *testing.T, c *profile.Profile) {
				if c.Quests.Global != expectedDisabledGlobal {
					t.Fatalf("quests.global = %q, want disabled sink", c.Quests.Global)
				}
				if g := c.Globals["QuestInfo"]; g.Access != "unavailable" || g.RVA != 0 {
					t.Fatalf("QuestInfo retained stale RVA: %+v", g)
				}
			},
		},
		{
			name: "WaypointTableOffset", surface: "waypoints", wantDep: "WaypointTableOffset",
			configure: func(p *profile.Profile) {
				p.Globals["WaypointTableOffset"] = gAvail(0x234567, "pointer")
				p.Waypoints.Global = "WaypointTableOffset"
			},
			checkBinding: func(t *testing.T, c *profile.Profile) {
				if c.Waypoints.Global != expectedDisabledGlobal {
					t.Fatalf("waypoints.global = %q, want disabled sink", c.Waypoints.Global)
				}
				if g := c.Globals["WaypointTableOffset"]; g.Access != "unavailable" || g.RVA != 0 {
					t.Fatalf("WaypointTableOffset retained stale RVA: %+v", g)
				}
			},
		},
		{
			name: "RosterOffset", surface: "roster", wantDep: "RosterOffset",
			configure: func(p *profile.Profile) {
				p.Globals["RosterOffset"] = gAvail(0x345678, "pointer")
				p.Roster.Global = "RosterOffset"
			},
			checkBinding: func(t *testing.T, c *profile.Profile) {
				if c.Roster.Global != expectedDisabledGlobal {
					t.Fatalf("roster.global = %q, want disabled sink", c.Roster.Global)
				}
				if g := c.Globals["RosterOffset"]; g.Access != "unavailable" || g.RVA != 0 {
					t.Fatalf("RosterOffset retained stale RVA: %+v", g)
				}
			},
		},
		{
			name: "SkillBindingsSelector", surface: "hotbar", wantDep: "SkillBindingsSelector",
			configure: func(p *profile.Profile) {
				p.Globals["SkillBindingsSelector"] = gAvail(0x456789, "direct")
				p.Hotbar.SelectorGlobal = "SkillBindingsSelector"
			},
			checkBinding: func(t *testing.T, c *profile.Profile) {
				if c.Hotbar.SelectorGlobal != expectedDisabledGlobal || c.Hotbar.PersistedBaseGlobal != "UnitTable" {
					t.Fatalf("hotbar selector binding wrong: %+v", c.Hotbar)
				}
				if g := c.Globals["SkillBindingsSelector"]; g.Access != "unavailable" || g.RVA != 0 {
					t.Fatalf("SkillBindingsSelector retained stale RVA: %+v", g)
				}
			},
		},
		{
			name: "KeyBindingsSkillsOffset", surface: "hotbar", wantDep: "KeyBindingsSkillsOffset",
			configure: func(p *profile.Profile) {
				p.Globals["KeyBindingsSkillsOffset"] = gAvail(0x567890, "pointer")
				p.Hotbar.PersistedBaseGlobal = "KeyBindingsSkillsOffset"
			},
			checkBinding: func(t *testing.T, c *profile.Profile) {
				if c.Hotbar.PersistedBaseGlobal != expectedDisabledGlobal || c.Hotbar.SelectorGlobal != "UnitTable" {
					t.Fatalf("hotbar persisted binding wrong: %+v", c.Hotbar)
				}
				if g := c.Globals["KeyBindingsSkillsOffset"]; g.Access != "unavailable" || g.RVA != 0 {
					t.Fatalf("KeyBindingsSkillsOffset retained stale RVA: %+v", g)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep, cand, baseBefore := runSingleDependencyCase(t, tc.configure)
			if !rep.Candidate.SchemaValid || rep.Candidate.ValidationError != "" {
				t.Fatalf("candidate should be schema valid: %+v", rep.Candidate)
			}
			if rep.Candidate.Complete {
				t.Fatal("partial candidate must not be Complete")
			}
			assertSentinelGlobal(t, cand)
			tc.checkBinding(t, cand)
			ds := findReportedSurface(t, rep, tc.surface)
			if len(ds.Dependencies) != 1 || ds.Dependencies[0] != tc.wantDep {
				t.Fatalf("reported dependencies = %v, want [%s]", ds.Dependencies, tc.wantDep)
			}
			if baseBefore.Globals[tc.wantDep].RVA == 0 {
				t.Fatal("test setup lost nonzero stale RVA fixture")
			}
		})
	}
}

func TestUnresolvedUnitTableRebindsAndStaysSchemaValid(t *testing.T) {
	p := loadRealProfile(t).Clone()
	p.SizeOfImage = 0x10000
	p.Globals = map[string]profile.Global{"UnitTable": gAvail(0x1111, "direct")}
	p.UnitTable.Global = "UnitTable"
	p.Quests.Global = "UnitTable"
	p.Waypoints.Global = "UnitTable"
	p.Roster.Global = "UnitTable"
	p.Hotbar.PersistedBaseGlobal = "UnitTable"
	p.Hotbar.SelectorGlobal = "UnitTable"
	profJSON, _ := json.Marshal(p)
	exe := buildSynthPE(t, synthPEOpts{
		sizeOfImage: 0x10000, fileVersion: p.FileVersion,
		sections: []synthSection{{name: ".text", rva: 0x1000, vsize: 0x100, raw: make([]byte, 0x100), chars: testTextChars}},
	})
	rep, candBytes, err := Recover(exe, profJSON, []byte(`{"aobSignatures":[]}`), Options{})
	if err != nil {
		t.Fatal(err)
	}
	cand, err := profile.Parse(candBytes)
	if err != nil {
		t.Fatalf("candidate must pass strict profile.Parse: %v", err)
	}
	if !rep.Candidate.SchemaValid || rep.Candidate.Complete {
		t.Fatalf("unexpected candidate flags: %+v", rep.Candidate)
	}
	assertSentinelGlobal(t, cand)
	if cand.UnitTable.Global != expectedDisabledGlobal {
		t.Fatalf("unitTable.global = %q, want disabled sink", cand.UnitTable.Global)
	}
	seen := map[string]bool{}
	for _, ds := range disabledSurfacesFromReport(t, rep) {
		seen[ds.Surface] = true
	}
	for _, s := range []string{"unitTable", "quests", "waypoints", "roster", "hotbar"} {
		if !seen[s] {
			t.Fatalf("expected disabled surface %q, got %v", s, seen)
		}
	}
}

func TestResolvedDependenciesAreNotDisabled(t *testing.T) {
	p := loadRealProfile(t).Clone()
	profJSON, _ := json.Marshal(p)

	deps := []string{"UnitTable", "QuestInfo", "WaypointTableOffset", "RosterOffset", "KeyBindingsSkillsOffset", "SkillBindingsSelector"}
	text := make([]byte, 0x10000)
	sigs := make([]map[string]any, 0, len(deps))
	for i, name := range deps {
		off := 0x100 + i*0x100
		pat := fmt.Sprintf("48 03 C7 49 8B 8C %02X", i+1)
		putPatternAt(text, off, pat)
		binary.LittleEndian.PutUint32(text[off+7:], uint32(0x9000+i*0x100))
		sigs = append(sigs, map[string]any{
			"name": name, "patternHex": pat,
			"formula": "u32@rva+7", "evidence": "aob_rip_target_verified",
		})
	}
	exe := buildSynthPE(t, synthPEOpts{
		sizeOfImage: uint32(p.SizeOfImage), fileVersion: p.FileVersion,
		sections: []synthSection{{name: ".text", rva: 0x1000, vsize: uint32(len(text)), raw: text, chars: testTextChars}},
	})
	catJSON, _ := json.Marshal(map[string]any{"aobSignatures": sigs})
	rep, candBytes, err := Recover(exe, profJSON, catJSON, Options{})
	if err != nil {
		t.Fatal(err)
	}
	cand, err := profile.Parse(candBytes)
	if err != nil {
		t.Fatalf("candidate invalid: %v", err)
	}
	if got := disabledSurfacesFromReport(t, rep); len(got) != 0 {
		t.Fatalf("resolved dependencies must not disable surfaces: %+v results=%+v", got, rep.Results)
	}
	if cand.Quests.Global != "QuestInfo" || cand.Waypoints.Global != "WaypointTableOffset" ||
		cand.Roster.Global != "RosterOffset" || cand.Hotbar.PersistedBaseGlobal != "KeyBindingsSkillsOffset" ||
		cand.Hotbar.SelectorGlobal != "SkillBindingsSelector" {
		t.Fatalf("resolved section bindings changed: %+v", cand)
	}
}

func TestRealRuntimeProfileOnDiskUnchanged(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "profiles", "95041.runtime.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := profile.Parse(b); err != nil {
		t.Fatalf("real runtime profile changed or invalid: %v", err)
	}
	if loadRealProfile(t).Quests.Global != "QuestInfo" {
		t.Fatal("unexpected real Quests.Global")
	}
}
