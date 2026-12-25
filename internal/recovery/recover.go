package recovery

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"d2rradar/internal/profile"
)

const VerificationNotice = "Offline AOB and RIP-relative byte matching locates byte sequences only. It is NOT semantic, instruction-meaning, or live-runtime verification. Candidate profiles require independent review and runtime verification before use; never auto-apply."

// DisabledGlobalName is the candidate-only sink global used in place of a
// section's unavailable dependency. Its max-uint64 direct RVA always overflows
// module-base addition (base-1 < base), which production globalAddr rejects before
// any process-memory read. Keeping section globals non-empty and pointing at a
// validator-accepted entry satisfies existing profile validation without stale
// RVAs or reusing an unrelated live global's address.
const DisabledGlobalName = "RecoveryDisabledGlobal"

// Options controls an offline recovery run.
type Options struct {
	Sections      []string // explicit section names; empty scans executable sections
	MaxHitSamples int      // max hit RVAs stored per result; default 32, capped at 4096
}

type InputDigests struct {
	ExeSHA256     string `json:"exeSha256"`
	ExeSize       int    `json:"exeSize"`
	ProfileSHA256 string `json:"profileSha256"`
	CatalogSHA256 string `json:"catalogSha256"`
}

type IdentityReport struct {
	ExpectedFileVersion string   `json:"expectedFileVersion"`
	ActualFileVersion   string   `json:"actualFileVersion"`
	FixedFileVersion    string   `json:"fixedFileVersion,omitempty"`
	ExpectedSizeOfImage string   `json:"expectedSizeOfImage"`
	ActualSizeOfImage   string   `json:"actualSizeOfImage"`
	Matched             bool     `json:"matched"`
	Errors              []string `json:"errors,omitempty"`
}

type ScannedSection struct {
	Name string `json:"name"`
	RVA  string `json:"rva"`
	Size uint32 `json:"size"`
}

type ResultEntry struct {
	Name               string   `json:"name"`
	Source             string   `json:"source"`
	ProfileGlobal      string   `json:"profileGlobal,omitempty"`
	Role               string   `json:"role,omitempty"`
	Kind               string   `json:"kind,omitempty"`
	Evidence           string   `json:"evidence,omitempty"`
	PatternHex         string   `json:"patternHex,omitempty"`
	Formula            string   `json:"formula,omitempty"`
	DispOffset         uint64   `json:"dispOffset,omitempty"`
	InsnSize           uint64   `json:"insnSize,omitempty"`
	AOBOffset          uint64   `json:"aobOffset,omitempty"`
	Status             string   `json:"status"`
	HitCount           int      `json:"hitCount"`
	CatalogHitCount    int      `json:"catalogHitCount,omitempty"`
	HitRvas            []string `json:"hitRvas,omitempty"`
	ResolvedRVA        string   `json:"resolvedRva,omitempty"`
	CatalogRVA         string   `json:"catalogRva,omitempty"`
	CatalogRVAEqual    *bool    `json:"catalogRvaEqual,omitempty"`
	AppliedToCandidate bool     `json:"appliedToCandidate"`
	Reason             string   `json:"reason,omitempty"`
}

type SummaryCounts struct {
	TotalResults int            `json:"totalResults"`
	ByStatus     map[string]int `json:"byStatus"`
}

type AliasEntry struct {
	Alias         string `json:"alias"`
	Pointer       string `json:"pointer"`
	CanonicalName string `json:"canonicalName,omitempty"`
	TargetSource  string `json:"targetSource,omitempty"`
	Status        string `json:"status"`
	ResolvedRVA   string `json:"resolvedRva,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

type DisabledSurface struct {
	Surface      string   `json:"surface"`
	Dependencies []string `json:"dependencies"`
}

type CandidateInfo struct {
	AppliedGlobals         []string          `json:"appliedGlobals"`
	UnresolvedGlobals      []string          `json:"unresolvedGlobals"`
	KeptUnavailableGlobals []string          `json:"keptUnavailableGlobals,omitempty"`
	DisabledSurfaces       []DisabledSurface `json:"disabledSurfaces,omitempty"`
	DisabledGlobal         string            `json:"disabledGlobal,omitempty"`
	SchemaValid            bool              `json:"schemaValid"`
	ValidationError        string            `json:"validationError,omitempty"`
	Complete               bool              `json:"complete"`
}

// Report is the machine-readable recovery report.
type Report struct {
	SchemaVersion      int              `json:"schemaVersion"`
	Kind               string           `json:"kind"`
	SemanticVerified   bool             `json:"semanticVerified"` // always false
	VerificationNotice string           `json:"verificationNotice"`
	Inputs             InputDigests     `json:"inputs"`
	Identity           IdentityReport   `json:"identity"`
	ScannedSections    []ScannedSection `json:"scannedSections,omitempty"`
	Summary            SummaryCounts    `json:"summary"`
	Results            []ResultEntry    `json:"results"`
	Aliases            []AliasEntry     `json:"aliases,omitempty"`
	Candidate          CandidateInfo    `json:"candidate"`
}

type locatorSpec struct {
	name        string
	source      string
	role        string
	evidence    string
	patternHex  string
	formulaText string
	catHitCount int
	catalogRVA  string
	ruleFn      func() (Rule, string, error)
	noLocator   bool
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Recover runs offline recovery from raw input file bytes.
//
// Returns (report, candidateJSON, nil) once identity matched and scan ran,
// even if some patterns were unresolved or ambiguous (check report.Candidate.Complete).
// On PE/profile/catalog structural errors returns (nil, nil, err). On PE
// identity mismatch (FileVersion token or SizeOfImage) returns (report, nil, err)
// and never produces candidate bytes.
func Recover(exeData, profileData, catalogData []byte, opts Options) (*Report, []byte, error) {
	prof, err := profile.Parse(profileData)
	if err != nil {
		return nil, nil, fmt.Errorf("load runtime profile: %w", err)
	}
	cat, err := ParseCatalog(catalogData)
	if err != nil {
		return nil, nil, err
	}
	img, err := ParsePE(exeData)
	if err != nil {
		return nil, nil, fmt.Errorf("parse PE32+ image: %w", err)
	}
	maxHits := opts.MaxHitSamples
	if maxHits <= 0 {
		maxHits = 32
	}
	if maxHits > 4096 {
		maxHits = 4096
	}

	rep := &Report{
		SchemaVersion:      1,
		Kind:               "d2rradar.recoveryReport",
		SemanticVerified:   false,
		VerificationNotice: VerificationNotice,
		Inputs: InputDigests{
			ExeSHA256: sha256Hex(exeData), ExeSize: len(exeData),
			ProfileSHA256: sha256Hex(profileData), CatalogSHA256: sha256Hex(catalogData),
		},
		Identity: IdentityReport{
			ExpectedFileVersion: prof.FileVersion,
			ActualFileVersion:   img.FileVersion,
			FixedFileVersion:    img.FixedVersion,
			ExpectedSizeOfImage: fmt.Sprintf("0x%x", uint64(prof.SizeOfImage)),
			ActualSizeOfImage:   fmt.Sprintf("0x%x", uint64(img.SizeOfImage)),
		},
	}

	// Fail closed on module identity mismatch before any candidate is produced.
	if img.FileVersion == "" {
		rep.Identity.Errors = append(rep.Identity.Errors, "PE StringFileInfo FileVersion token is missing")
	} else if img.FileVersion != prof.FileVersion {
		rep.Identity.Errors = append(rep.Identity.Errors, fmt.Sprintf("FileVersion mismatch: PE=%q profile=%q", img.FileVersion, prof.FileVersion))
	}
	if uint64(img.SizeOfImage) != uint64(prof.SizeOfImage) {
		rep.Identity.Errors = append(rep.Identity.Errors, fmt.Sprintf("SizeOfImage mismatch: PE=%s profile=%s", rep.Identity.ActualSizeOfImage, rep.Identity.ExpectedSizeOfImage))
	}
	if len(rep.Identity.Errors) > 0 {
		rep.Identity.Matched = false
		return rep, nil, fmt.Errorf("module identity mismatch: %s", strings.Join(rep.Identity.Errors, "; "))
	}
	rep.Identity.Matched = true

	secs, err := img.ScannableSections(opts.Sections)
	if err != nil {
		return rep, nil, err
	}
	for _, s := range secs {
		rep.ScannedSections = append(rep.ScannedSections, ScannedSection{Name: s.Name, RVA: fmt.Sprintf("0x%x", s.RVA), Size: s.MappedSize()})
	}

	// Build locator specifications from all catalog sections.
	var specs []locatorSpec
	aobByName := map[string][]int{} // spec index by name for aobSignatures
	for _, sig := range cat.AOBSignatures {
		s := sig
		aobByName[s.Name] = append(aobByName[s.Name], len(specs))
		specs = append(specs, locatorSpec{
			name: s.Name, source: "aobSignatures", role: "global",
			evidence: s.Evidence, patternHex: s.PatternHex, formulaText: s.Formula,
			catHitCount: s.HitCount, catalogRVA: s.Value,
			ruleFn: func() (Rule, string, error) {
				r, err := parseAOBFormula(s.Formula, s.Evidence)
				if err != nil {
					return Rule{}, "unsupported_formula", err
				}
				return r, "", nil
			},
		})
	}
	engineSections := []struct {
		label string
		role  string
		m     map[string]EngineEntry
	}{
		{"engineAddressCatalog.globals", "global", cat.Engine.Globals},
		{"engineAddressCatalog.functionAnchors", "function", cat.Engine.FunctionAnchors},
		{"engineAddressCatalog.siteAnchors", "site", cat.Engine.SiteAnchors},
	}
	engGlobalResultIdx := map[string]int{}
	for _, es := range engineSections {
		for _, name := range sortedKeys(es.m) {
			e := es.m[name]
			base := locatorSpec{
				name: name, source: es.label, role: e.Role, evidence: e.Evidence, catalogRVA: e.RVA,
			}
			if base.role == "" {
				base.role = es.role
			}
			if e.Locator == nil {
				base.noLocator = true
			} else {
				loc := *e.Locator
				base.patternHex = loc.PatternHex
				base.formulaText = loc.Formula
				base.catHitCount = loc.HitCount
				base.ruleFn = func() (Rule, string, error) { return ruleFromLocator(&loc) }
			}
			idx := len(specs)
			specs = append(specs, base)
			if es.label == "engineAddressCatalog.globals" {
				engGlobalResultIdx[name] = idx
			}
		}
	}

	entries := make([]*ResultEntry, len(specs))
	engResultByKey := map[string]*ResultEntry{}
	for i, sp := range specs {
		e := &ResultEntry{
			Name: sp.name, Source: sp.source, Role: sp.role, Evidence: sp.evidence,
			PatternHex: sp.patternHex, Formula: sp.formulaText, CatalogRVA: sp.catalogRVA,
			CatalogHitCount: sp.catHitCount,
		}
		entries[i] = e
		engResultByKey[sp.source+"\x00"+sp.name] = e

		if sp.noLocator {
			e.Status = "no_locator"
			e.Reason = "entry has no AOB locator (site proofs or fixed RVAs are not recovered by pattern scan)"
			continue
		}
		rule, failStatus, ruleErr := sp.ruleFn()
		pat, patErr := ParsePattern(sp.patternHex)
		if patErr != nil {
			e.Status = "invalid_pattern"
			e.Reason = patErr.Error()
			continue
		}
		hits, total, scanErr := ScanSections(img, pat, secs, maxHits)
		e.HitCount = total
		for _, h := range hits {
			e.HitRvas = append(e.HitRvas, fmt.Sprintf("0x%x", h))
		}
		if scanErr != nil {
			e.Status = "scan_error"
			e.Reason = scanErr.Error()
			continue
		}
		if ruleErr != nil {
			e.Status = failStatus
			e.Reason = ruleErr.Error()
			continue
		}
		e.Kind = string(rule.Kind)
		e.DispOffset = rule.DispOffset
		e.InsnSize = rule.InsnSize
		e.AOBOffset = rule.AOBOffset
		switch {
		case total == 0:
			e.Status = "zero_hit"
			e.Reason = "pattern matched 0 times in scanned sections"
		case total > 1:
			e.Status = "ambiguous"
			e.Reason = fmt.Sprintf("pattern matched %d times (first hit is never auto-selected; use explicit disambiguation)", total)
		default:
			target, badStatus, reason := rule.resolve(img, hits[0])
			if badStatus != "" {
				e.Status = badStatus
				e.Reason = reason
				break
			}
			e.Status = "resolved"
			e.ResolvedRVA = fmt.Sprintf("0x%x", target)
			if sp.catalogRVA != "" {
				if cv, err := profile.ParseHex(sp.catalogRVA); err == nil {
					eq := uint64(cv) == target
					e.CatalogRVAEqual = &eq
				}
			}
		}
	}

	// Map catalog locators onto runtime profile globals into candidate clone.
	cand := prof.Clone()
	ci := CandidateInfo{}
	for _, name := range sortedKeys(prof.Globals) {
		g := prof.Globals[name]
		if g.Access == "unavailable" {
			ci.KeptUnavailableGlobals = append(ci.KeptUnavailableGlobals, name)
			continue
		}
		cg := g
		var chosen *ResultEntry
		if idxs := aobByName[name]; len(idxs) == 1 {
			chosen = entries[idxs[0]]
		} else if len(idxs) > 1 {
			e := &ResultEntry{Name: name, Source: "runtime.global", ProfileGlobal: name, Status: "ambiguous", Reason: "multiple catalog aobSignatures share this global name"}
			entries = append(entries, e)
			chosen = e
		} else if eIdx, ok := engGlobalResultIdx[name]; ok {
			chosen = entries[eIdx]
			chosen.ProfileGlobal = name
		} else {
			e := &ResultEntry{Name: name, Source: "runtime.global", ProfileGlobal: name, Status: "no_locator", Reason: "runtime global has no matching aobSignatures or engine global locator"}
			entries = append(entries, e)
			chosen = e
		}
		if chosen != nil && chosen.ProfileGlobal == "" {
			chosen.ProfileGlobal = name
		}

		if chosen != nil && chosen.Status == "resolved" && chosen.ResolvedRVA != "" {
			v, _ := profile.ParseHex(chosen.ResolvedRVA)
			cg.RVA = profile.Hex(v)
			cg.Evidence = fmt.Sprintf("offline_aob_candidate(%s); not_semantic_or_live_verified", chosen.Source)
			chosen.AppliedToCandidate = true
			ci.AppliedGlobals = append(ci.AppliedGlobals, name)
		} else {
			st := "unresolved"
			if chosen != nil {
				st = chosen.Status
			}
			cg.Access = "unavailable"
			cg.RVA = 0
			cg.ValueType = "unavailable"
			cg.Evidence = "unresolved_offline_aob:" + st + "; not_live_verified"
			ci.UnresolvedGlobals = append(ci.UnresolvedGlobals, name)
		}
		cand.Globals[name] = cg
	}
	sort.Strings(ci.AppliedGlobals)
	sort.Strings(ci.UnresolvedGlobals)
	sort.Strings(ci.KeptUnavailableGlobals)

	ci.DisabledSurfaces = disableUnavailableDependencies(cand)
	if len(ci.DisabledSurfaces) > 0 {
		ci.DisabledGlobal = DisabledGlobalName
	}

	candBytes, err := json.MarshalIndent(cand, "", "  ")
	if err != nil {
		return rep, nil, fmt.Errorf("marshal candidate profile: %w", err)
	}
	candBytes = append(candBytes, '\n')
	if _, verr := profile.Parse(candBytes); verr != nil {
		ci.SchemaValid = false
		ci.ValidationError = verr.Error()
	} else {
		ci.SchemaValid = true
	}
	ci.Complete = ci.SchemaValid && len(ci.UnresolvedGlobals) == 0
	rep.Candidate = ci

	// Sort results deterministically by (Source, Name).
	resVals := make([]ResultEntry, len(entries))
	for i, e := range entries {
		resVals[i] = *e
	}
	sort.SliceStable(resVals, func(i, j int) bool {
		if resVals[i].Source != resVals[j].Source {
			return resVals[i].Source < resVals[j].Source
		}
		return resVals[i].Name < resVals[j].Name
	})
	rep.Results = resVals
	rep.Summary = SummaryCounts{TotalResults: len(resVals), ByStatus: map[string]int{}}
	for _, r := range resVals {
		rep.Summary.ByStatus[r.Status]++
	}

	// Resolve engine aliases through RFC 6901 pointers onto canonical locator results.
	rep.Aliases = make([]AliasEntry, 0, len(cat.Engine.Aliases))
	for _, aliasName := range sortedKeys(cat.Engine.Aliases) {
		ptr := cat.Engine.Aliases[aliasName]
		ae := AliasEntry{Alias: aliasName, Pointer: ptr}
		_, exists := resolveJSONPointer(cat.Raw, ptr)
		tokens, tokOK := parsePointerTokens(ptr)
		if !exists || !tokOK {
			ae.Status = "broken_pointer"
			ae.Reason = "JSON pointer does not resolve in catalog document"
		} else if len(tokens) == 3 && tokens[0] == "engineAddressCatalog" {
			src := "engineAddressCatalog." + tokens[1]
			switch tokens[1] {
			case "globals", "functionAnchors", "siteAnchors":
				key := src + "\x00" + tokens[2]
				if target, ok := engResultByKey[key]; ok {
					ae.Status = target.Status
					ae.CanonicalName = tokens[2]
					ae.TargetSource = src
					ae.ResolvedRVA = target.ResolvedRVA
					ae.Reason = "mirrors canonical catalog locator result (aliases never override canonical)"
				} else {
					ae.Status = "unsupported_target"
					ae.Reason = "alias points to an unindexed engine catalog entry"
				}
			default:
				ae.Status = "unsupported_target"
			}
		} else {
			ae.Status = "unsupported_target"
			ae.Reason = "alias target is a sub-field or non-locator node, not a canonical engine record"
		}
		rep.Aliases = append(rep.Aliases, ae)
	}

	return rep, candBytes, nil
}

// disableUnavailableDependencies rebinds only section global references whose
// candidate global is unavailable or absent. Unresolved globals themselves remain
// access="unavailable", rva="0x0" and are never pointed at stale or borrowed RVAs.
func disableUnavailableDependencies(cand *profile.Profile) []DisabledSurface {
	unavailable := func(name string) bool {
		g, ok := cand.Globals[name]
		return !ok || !g.Available()
	}
	used := false
	rebind := func(name *string) (string, bool) {
		if !unavailable(*name) {
			return "", false
		}
		dep := *name
		*name = DisabledGlobalName
		used = true
		return dep, true
	}

	var disabled []DisabledSurface
	if dep, ok := rebind(&cand.UnitTable.Global); ok {
		disabled = append(disabled, DisabledSurface{Surface: "unitTable", Dependencies: []string{dep}})
	}
	if dep, ok := rebind(&cand.Quests.Global); ok {
		disabled = append(disabled, DisabledSurface{Surface: "quests", Dependencies: []string{dep}})
	}
	if dep, ok := rebind(&cand.Waypoints.Global); ok {
		disabled = append(disabled, DisabledSurface{Surface: "waypoints", Dependencies: []string{dep}})
	}
	if dep, ok := rebind(&cand.Roster.Global); ok {
		disabled = append(disabled, DisabledSurface{Surface: "roster", Dependencies: []string{dep}})
	}
	var hotbarDeps []string
	if dep, ok := rebind(&cand.Hotbar.PersistedBaseGlobal); ok {
		hotbarDeps = append(hotbarDeps, dep)
	}
	if dep, ok := rebind(&cand.Hotbar.SelectorGlobal); ok && (len(hotbarDeps) == 0 || hotbarDeps[0] != dep) {
		hotbarDeps = append(hotbarDeps, dep)
	}
	if len(hotbarDeps) > 0 {
		sort.Strings(hotbarDeps)
		disabled = append(disabled, DisabledSurface{Surface: "hotbar", Dependencies: hotbarDeps})
	}
	if !used {
		return nil
	}
	cand.Globals[DisabledGlobalName] = profile.Global{
		RVA:         profile.Hex(^uint64(0)),
		Access:      "direct",
		ValueType:   "unavailable",
		Description: "Recovery disabled-surface sink; address resolution always overflows and never reads memory",
		Evidence:    "recovery_fail_closed_dependency_sink; not_a_real_global",
	}
	sort.Slice(disabled, func(i, j int) bool { return disabled[i].Surface < disabled[j].Surface })
	return disabled
}
