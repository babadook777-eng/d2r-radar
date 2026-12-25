package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"

	"d2rradar/internal/profile"
	"d2rradar/internal/recovery"
)

func putU16(b []byte, off int, v uint16) { binary.LittleEndian.PutUint16(b[off:], v) }
func putU32(b []byte, off int, v uint32) { binary.LittleEndian.PutUint32(b[off:], v) }

func u16z(s string) []byte {
	u := append(utf16.Encode([]rune(s)), 0)
	out := make([]byte, len(u)*2)
	for i, c := range u {
		binary.LittleEndian.PutUint16(out[i*2:], c)
	}
	return out
}

func vsBlock(key string, val []byte, text bool, kids ...[]byte) []byte {
	kb := u16z(key)
	body := make([]byte, 6+len(kb))
	copy(body[6:], kb)
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	body = append(body, val...)
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	for _, k := range kids {
		body = append(body, k...)
	}
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	putU16(body, 0, uint16(len(body)))
	wvl := len(val)
	if text {
		wvl /= 2
	}
	putU16(body, 2, uint16(wvl))
	if text {
		putU16(body, 4, 1)
	}
	return body
}

func cliVersionResource(ver string, rsrcRVA uint32) []byte {
	fixed := make([]byte, 52)
	putU32(fixed, 0, 0xFEEF04BD)
	fstr := vsBlock("FileVersion", u16z(ver), true)
	stbl := vsBlock("040904B0", nil, false, fstr)
	sfi := vsBlock("StringFileInfo", nil, false, stbl)
	root := vsBlock("VS_VERSION_INFO", fixed, false, sfi)
	buf := make([]byte, 0x100+len(root))
	putU16(buf, 14, 1)
	putU32(buf, 16, 16)
	putU32(buf, 20, 0x80000000|0x20)
	putU16(buf, 0x2E, 1)
	putU32(buf, 0x30, 1)
	putU32(buf, 0x34, 0x80000000|0x40)
	putU16(buf, 0x4E, 1)
	putU32(buf, 0x50, 0x0409)
	putU32(buf, 0x54, 0x80)
	putU32(buf, 0x80, rsrcRVA+0x100)
	putU32(buf, 0x84, uint32(len(root)))
	copy(buf[0x100:], root)
	return buf
}

func cliTestPE(t *testing.T, ver string, sizeOfImage uint32, text []byte) []byte {
	t.Helper()
	if text == nil {
		text = make([]byte, 0x200)
	}
	rsrcRVA := uint32(0x4000)
	rsrc := cliVersionResource(ver, rsrcRVA)
	buf := make([]byte, 0x2400+0x1000)
	copy(buf[0:], "MZ")
	putU32(buf, 0x3C, 0x80)
	copy(buf[0x80:], "PE\x00\x00")
	coff := 0x84
	putU16(buf, coff, 0x8664)
	putU16(buf, coff+2, 2)
	putU16(buf, coff+16, 0xF0)
	opt := coff + 20
	putU16(buf, opt, 0x20B)
	putU32(buf, opt+56, sizeOfImage)
	putU32(buf, opt+108, 16)
	// Section 1: .text
	h1 := buf[opt+0xF0:]
	copy(h1, ".text")
	putU32(h1, 8, 0x200)
	putU32(h1, 12, 0x1000)
	putU32(h1, 16, 0x200)
	putU32(h1, 20, 0x400)
	putU32(h1, 36, 0x60000020)
	// Section 2: .rsrc
	h2 := buf[opt+0xF0+40:]
	copy(h2, ".rsrc")
	putU32(h2, 8, uint32(len(rsrc)))
	putU32(h2, 12, rsrcRVA)
	putU32(h2, 16, uint32(len(rsrc)))
	putU32(h2, 20, 0x600)
	putU32(h2, 36, 0x40000040)
	putU32(buf, opt+112+16, rsrcRVA)
	putU32(buf, opt+112+20, uint32(len(rsrc)))
	copy(buf[0x400:], text)
	copy(buf[0x600:], rsrc)
	return buf
}

type cliFixture struct {
	dir      string
	exe      string
	prof     string
	cat      string
	out      string
	report   string
	baseProf *profile.Profile
}

func setupCLIFixture(t *testing.T, ver string, sizeOfImage uint32, text []byte, extraGlobals map[string]profile.Global) cliFixture {
	t.Helper()
	p, err := profile.Load(filepath.Join("..", "..", "profiles", "95041.runtime.json"))
	if err != nil {
		t.Fatal(err)
	}
	c := p.Clone()
	c.FileVersion = "3.4.95041"
	c.SizeOfImage = profile.Hex(sizeOfImage)
	utG := profile.Global{RVA: 0x7000, Access: "direct", ValueType: "inlineTable", Description: "ut", Evidence: "test"}
	c.Globals = map[string]profile.Global{"UnitTable": utG}
	for k, v := range extraGlobals {
		c.Globals[k] = v
	}
	// Reduced synthetic globals must satisfy section global references.
	p.Quests.Global = "UnitTable"
	p.Waypoints.Global = "UnitTable"
	p.Roster.Global = "UnitTable"
	p.Hotbar.PersistedBaseGlobal = "UnitTable"
	p.Hotbar.SelectorGlobal = "UnitTable"
	c.Quests = p.Quests
	c.Waypoints = p.Waypoints
	c.Roster = p.Roster
	c.Hotbar = p.Hotbar
	profBytes, _ := json.Marshal(c)
	catBytes, _ := json.Marshal(map[string]any{
		"aobSignatures": []map[string]any{
			{"name": "UnitTable", "patternHex": "48 03 C7 49 8B 8C C6", "formula": "u32@rva+7", "evidence": "aob_rip_target_verified"},
			{"name": "MissingGlob", "patternHex": "AA BB CC DD 99", "formula": "rva+5+disp32(@rva+1)", "evidence": "aob_rip_target_verified"},
		},
	})
	d := t.TempDir()
	f := cliFixture{
		dir: d, exe: filepath.Join(d, "D2R.exe"), prof: filepath.Join(d, "base.json"),
		cat: filepath.Join(d, "cat.json"), out: filepath.Join(d, "candidate.json"), report: filepath.Join(d, "report.json"),
		baseProf: c,
	}
	for path, b := range map[string][]byte{f.exe: cliTestPE(t, ver, sizeOfImage, text), f.prof: profBytes, f.cat: catBytes} {
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f cliFixture) args() []string {
	return []string{"-exe", f.exe, "-profile", f.prof, "-catalog", f.cat, "-out", f.out, "-report", f.report}
}

func TestCLISuccessExitZero(t *testing.T) {
	text := make([]byte, 0x200)
	copy(text[0x20:], []byte{0x48, 0x03, 0xC7, 0x49, 0x8B, 0x8C, 0xC6})
	putU32(text, 0x20+7, 0x9100)
	f := setupCLIFixture(t, "3.4.95041", 0x10000, text, nil)

	var stderr bytes.Buffer
	rc := run(f.args(), &stderr)
	if rc != 0 {
		t.Fatalf("expected exit 0, got %d stderr=%s", rc, stderr.String())
	}
	cb, err := os.ReadFile(f.out)
	if err != nil {
		t.Fatalf("candidate file not written: %v", err)
	}
	cand, err := profile.Parse(cb)
	if err != nil {
		t.Fatalf("candidate invalid: %v", err)
	}
	if uint64(cand.Globals["UnitTable"].RVA) != 0x9100 {
		t.Fatalf("UnitTable RVA = %#x", uint64(cand.Globals["UnitTable"].RVA))
	}
	rb, err := os.ReadFile(f.report)
	if err != nil {
		t.Fatal(err)
	}
	var rep map[string]any
	if err := json.Unmarshal(rb, &rep); err != nil {
		t.Fatal(err)
	}
	if rep["semanticVerified"] != false || rep["kind"] != "d2rradar.recoveryReport" {
		t.Fatalf("unexpected report flags: %v", rep["semanticVerified"])
	}
}

func TestCLIPartialExitTwoWritesBoth(t *testing.T) {
	text := make([]byte, 0x200)
	copy(text[0x20:], []byte{0x48, 0x03, 0xC7, 0x49, 0x8B, 0x8C, 0xC6})
	putU32(text, 0x20+7, 0x9100)
	f := setupCLIFixture(t, "3.4.95041", 0x10000, text, map[string]profile.Global{
		"MissingGlob": {RVA: 0x5555, Access: "direct", ValueType: "ptr", Description: "m", Evidence: "old"},
	})
	var stderr bytes.Buffer
	rc := run(f.args(), &stderr)
	if rc != 2 {
		t.Fatalf("expected exit 2 for unresolved globals, got %d stderr=%s", rc, stderr.String())
	}
	cand, err := profile.Load(f.out)
	if err != nil {
		t.Fatalf("candidate load: %v", err)
	}
	if g := cand.Globals["MissingGlob"]; g.Access != "unavailable" || g.RVA != 0 {
		t.Fatalf("unresolved global must be marked unavailable with rva 0: %+v", g)
	}
	rb, _ := os.ReadFile(f.report)
	var rep recovery.Report
	if err := json.Unmarshal(rb, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Candidate.Complete || len(rep.Candidate.UnresolvedGlobals) != 1 || rep.Candidate.UnresolvedGlobals[0] != "MissingGlob" {
		t.Fatalf("report candidate summary: %+v", rep.Candidate)
	}
}

func TestCLINeverOverwritesInputsOrExistingWithoutForce(t *testing.T) {
	f := setupCLIFixture(t, "3.4.95041", 0x10000, nil, nil)
	origProf, _ := os.ReadFile(f.prof)
	origExe, _ := os.ReadFile(f.exe)

	for _, badOut := range []string{f.prof, f.exe, f.cat} {
		args := append(f.args(), "-force")
		// Replace -out argument value.
		for i := range args {
			if args[i] == "-out" {
				args[i+1] = badOut
			}
		}
		rc := run(args, &bytes.Buffer{})
		if rc != 1 {
			t.Fatalf("-out=%s -force should be refused with exit 1, got %d", badOut, rc)
		}
	}
	nowProf, _ := os.ReadFile(f.prof)
	nowExe, _ := os.ReadFile(f.exe)
	if !bytes.Equal(origProf, nowProf) || !bytes.Equal(origExe, nowExe) {
		t.Fatal("input files were modified!")
	}

	// -report == -profile must be refused.
	args := f.args()
	for i := range args {
		if args[i] == "-report" {
			args[i+1] = f.prof
		}
	}
	if rc := run(args, &bytes.Buffer{}); rc != 1 {
		t.Fatalf("-report=input must exit 1, got %d", rc)
	}
	if b, _ := os.ReadFile(f.prof); !bytes.Equal(origProf, b) {
		t.Fatal("profile input overwritten via -report")
	}

	// Existing -out without -force is refused and left intact.
	if err := os.WriteFile(f.out, []byte("KEEP"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rc := run(f.args(), &bytes.Buffer{}); rc != 1 {
		t.Fatalf("existing -out without -force should exit 1, got %d", rc)
	}
	if b, _ := os.ReadFile(f.out); string(b) != "KEEP" {
		t.Fatalf("existing output clobbered without -force: %q", b)
	}
}

func TestCLIBadIdentityReportOnlyNoCandidate(t *testing.T) {
	f := setupCLIFixture(t, "3.4.99999", 0x10000, nil, nil)
	rc := run(f.args(), &bytes.Buffer{})
	if rc != 1 {
		t.Fatalf("bad version should exit 1, got %d", rc)
	}
	if _, err := os.Stat(f.out); !os.IsNotExist(err) {
		t.Fatalf("candidate must NOT exist on identity mismatch (stat err=%v)", err)
	}
	rb, err := os.ReadFile(f.report)
	if err != nil {
		t.Fatalf("report should be written on identity mismatch: %v", err)
	}
	var rep recovery.Report
	if err := json.Unmarshal(rb, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Identity.Matched || len(rep.Identity.Errors) == 0 {
		t.Fatalf("expected identity mismatch details in report: %+v", rep.Identity)
	}
}

func TestCLIForceAndSectionFlag(t *testing.T) {
	text := make([]byte, 0x200)
	copy(text[0x20:], []byte{0x48, 0x03, 0xC7, 0x49, 0x8B, 0x8C, 0xC6})
	putU32(text, 0x20+7, 0x9100)
	f := setupCLIFixture(t, "3.4.95041", 0x10000, text, nil)

	// Pre-existing output without -force refused; with -force replaced.
	if err := os.WriteFile(f.out, []byte("OLD"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rc := run(append(f.args(), "-force", "-section", ".text", "-section", ".rsrc"), &bytes.Buffer{}); rc != 0 {
		t.Fatalf("expected -force with -section to succeed, got %d", rc)
	}
	b, _ := os.ReadFile(f.out)
	if string(b) == "OLD" {
		t.Fatal("output not replaced with -force")
	}

	// Unknown section name is an operator error -> exit 1.
	unknown := append(f.args(), "-force", "-section", ".does_not_exist")
	if rc := run(unknown, &bytes.Buffer{}); rc != 1 {
		t.Fatalf("expected unknown -section to exit 1, got %d", rc)
	}
}

func TestCLIDisabledQuestSurfaceExitTwoSchemaValidAndReported(t *testing.T) {
	text := make([]byte, 0x200)
	copy(text[0x20:], []byte{0x48, 0x03, 0xC7, 0x49, 0x8B, 0x8C, 0xC6})
	putU32(text, 0x20+7, 0x9100)
	f := setupCLIFixture(t, "3.4.95041", 0x10000, text, map[string]profile.Global{
		"MissingQuestGlobal": {RVA: 0x7777, Access: "doublePointer", ValueType: "questRecord96", Description: "q", Evidence: "old"},
	})
	f.baseProf.Quests.Global = "MissingQuestGlobal"
	profBytes, err := json.Marshal(f.baseProf)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.prof, profBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	if rc := run(f.args(), &stderr); rc != 2 {
		t.Fatalf("expected exit 2, got %d stderr=%s", rc, stderr.String())
	}
	cand, err := profile.Load(f.out)
	if err != nil {
		t.Fatalf("partial candidate must pass strict profile.Load: %v", err)
	}
	if cand.Quests.Global != "RecoveryDisabledGlobal" {
		t.Fatalf("quests.global = %q, want disabled sink", cand.Quests.Global)
	}
	if g := cand.Globals["MissingQuestGlobal"]; g.Access != "unavailable" || g.RVA != 0 {
		t.Fatalf("unresolved quest global retained stale RVA: %+v", g)
	}
	rb, err := os.ReadFile(f.report)
	if err != nil {
		t.Fatal(err)
	}
	var rep recovery.Report
	if err := json.Unmarshal(rb, &rep); err != nil {
		t.Fatal(err)
	}
	if !rep.Candidate.SchemaValid || rep.Candidate.Complete {
		t.Fatalf("unexpected candidate report flags: %+v", rep.Candidate)
	}
	found := false
	for _, ds := range rep.Candidate.DisabledSurfaces {
		if ds.Surface == "quests" && len(ds.Dependencies) == 1 && ds.Dependencies[0] == "MissingQuestGlobal" {
			found = true
		}
	}
	if !found {
		t.Fatalf("quests disabled surface missing from report: %+v", rep.Candidate)
	}
	afterProf, _ := os.ReadFile(f.prof)
	if !bytes.Equal(afterProf, profBytes) {
		t.Fatal("base profile input file modified")
	}
}
