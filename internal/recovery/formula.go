package recovery

import (
	"encoding/binary"
	"fmt"
	"math"
	"regexp"
	"strconv"
)

// RuleKind identifies how a matched pattern address maps to an RVA.
type RuleKind string

const (
	RuleRIPRelative  RuleKind = "rip_relative"  // hit + InsnSize + int32(u32 @ hit+DispOffset)
	RuleDirectU32    RuleKind = "direct_u32"    // uint32(@hit+DispOffset) - Subtract
	RuleAnchorDirect RuleKind = "anchor_direct" // hit - AOBOffset
)

// Rule describes a strictly validated address resolution formula.
type Rule struct {
	Kind       RuleKind
	InsnSize   uint64
	DispOffset uint64
	Subtract   uint64
	AOBOffset  uint64
}

var (
	reRIPFormula = regexp.MustCompile(`^rva\+([0-9]+)\+disp32\(@rva\+([0-9]+)\)(?:\s+\([^)]*\))?$`)
	reU32Formula = regexp.MustCompile(`^u32@rva\+([0-9]+)(?:\s*-\s*([0-9]+))?$`)
)

// parseAOBFormula translates only exact, machine-checkable aobSignatures
// formula strings into Rules. Semantic/prose formulas and non-RVA displacement
// evidence kinds are rejected rather than guessed.
func parseAOBFormula(formula, evidence string) (Rule, error) {
	if evidence == "struct_displacement_not_rva" {
		return Rule{}, fmt.Errorf("evidence kind %q is a structure displacement, not a global RVA", evidence)
	}
	if m := reRIPFormula.FindStringSubmatch(formula); m != nil {
		insn, _ := strconv.ParseUint(m[1], 10, 64)
		off, _ := strconv.ParseUint(m[2], 10, 64)
		if insn < 1 || insn > 256 || off > 4096 {
			return Rule{}, fmt.Errorf("RIP formula offsets out of safe bounds (insn=%d off=%d)", insn, off)
		}
		return Rule{Kind: RuleRIPRelative, InsnSize: insn, DispOffset: off}, nil
	}
	if m := reU32Formula.FindStringSubmatch(formula); m != nil {
		off, _ := strconv.ParseUint(m[1], 10, 64)
		var sub uint64
		if m[2] != "" {
			sub, _ = strconv.ParseUint(m[2], 10, 64)
		}
		if off > 4096 {
			return Rule{}, fmt.Errorf("u32 formula offset %d out of safe bounds", off)
		}
		return Rule{Kind: RuleDirectU32, DispOffset: off, Subtract: sub}, nil
	}
	return Rule{}, fmt.Errorf("unsupported AOB formula %q (no safe machine-checked rule)", formula)
}

func ruleFromLocator(loc *Locator) (Rule, string, error) {
	switch loc.Mode {
	case "rip_ref":
		if loc.DispOffset < 0 || loc.DispOffset > 4096 || loc.DispInsnSize < 1 || loc.DispInsnSize > 256 {
			return Rule{}, "unsupported_locator_mode", fmt.Errorf("rip_ref locator offsets invalid: dispOffset=%d dispInsnSize=%d", loc.DispOffset, loc.DispInsnSize)
		}
		return Rule{Kind: RuleRIPRelative, DispOffset: uint64(loc.DispOffset), InsnSize: uint64(loc.DispInsnSize)}, "", nil
	case "direct":
		if loc.AOBOffset < 0 || loc.AOBOffset > 0x100000 {
			return Rule{}, "unsupported_locator_mode", fmt.Errorf("direct locator aobOffset invalid: %d", loc.AOBOffset)
		}
		return Rule{Kind: RuleAnchorDirect, AOBOffset: uint64(loc.AOBOffset)}, "", nil
	default:
		return Rule{}, "unsupported_locator_mode", fmt.Errorf("unsupported locator mode %q", loc.Mode)
	}
}

// resolve computes the target RVA for one unique pattern hit. On failure it
// returns failStatus ("operand_out_of_bounds" or "target_out_of_bounds") and
// a human-readable reason. It never reads past a section's mapped raw span.
func (r Rule) resolve(img *Image, hitRva uint64) (uint64, string, string) {
	switch r.Kind {
	case RuleRIPRelative, RuleDirectU32:
		if hitRva > math.MaxUint64-r.DispOffset-4 {
			return 0, "operand_out_of_bounds", "operand address overflow"
		}
		b, err := img.ReadAtRVA(hitRva+r.DispOffset, 4)
		if err != nil {
			return 0, "operand_out_of_bounds", err.Error()
		}
		v := binary.LittleEndian.Uint32(b)
		var target int64
		if r.Kind == RuleRIPRelative {
			target = int64(hitRva) + int64(r.InsnSize) + int64(int32(v))
		} else {
			u := uint64(v)
			if r.Subtract > u {
				return 0, "target_out_of_bounds", fmt.Sprintf("u32 value %#x minus %#x underflows", u, r.Subtract)
			}
			target = int64(u - r.Subtract)
		}
		if target <= 0 || target >= int64(img.SizeOfImage) {
			return 0, "target_out_of_bounds", fmt.Sprintf("computed RVA %#x outside image range (1..%#x)", target, img.SizeOfImage-1)
		}
		return uint64(target), "", ""
	case RuleAnchorDirect:
		if r.AOBOffset > hitRva {
			return 0, "target_out_of_bounds", fmt.Sprintf("hit RVA %#x minus aobOffset %#x underflows", hitRva, r.AOBOffset)
		}
		target := hitRva - r.AOBOffset
		if target == 0 || target >= uint64(img.SizeOfImage) {
			return 0, "target_out_of_bounds", fmt.Sprintf("anchor target RVA %#x outside image bounds", target)
		}
		return target, "", ""
	default:
		return 0, "unsupported_locator_mode", fmt.Sprintf("unknown rule kind %q", r.Kind)
	}
}
