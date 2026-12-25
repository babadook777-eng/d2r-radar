package profile

import (
	"fmt"
	"strings"
)

// fitsSpan reports whether [offset, offset+width) lies within limit without
// performing the potentially overflowing addition.
func fitsSpan(offset, width, limit uint64) bool {
	return offset <= limit && width <= limit-offset
}

var requiredUnitFields = []string{
	"unitType", "txtFileNo", "unitID", "mode", "unitDataPtr", "pathPtr",
	"statsListExPtr", "inventoryPtr", "skillListPtr", "nextUnit", "class", "isCorpse",
}

// Validate performs semantic validation of a runtime profile. Version-specific
// values live exclusively in the profile, never in Go code.
func (p *Profile) Validate() error {
	if p.SchemaVersion != 1 {
		return fmt.Errorf("unsupported schemaVersion %d (want 1)", p.SchemaVersion)
	}
	if p.Kind != "d2rradar.runtimeProfile" {
		return fmt.Errorf("unexpected profile kind %q", p.Kind)
	}
	if strings.TrimSpace(p.Build) == "" {
		return fmt.Errorf("build version must not be empty")
	}
	if p.FileVersion == "" || p.ProcessName == "" || p.ModuleName == "" {
		return fmt.Errorf("fileVersion, processName and moduleName are required")
	}
	if p.SizeOfImage == 0 {
		return fmt.Errorf("sizeOfImage must be nonzero")
	}
	if len(p.Globals) == 0 {
		return fmt.Errorf("globals must not be empty")
	}
	for name, g := range p.Globals {
		switch g.Access {
		case "direct", "pointer", "doublePointer":
			if g.RVA == 0 {
				return fmt.Errorf("global %q has zero rva with access %q (mark unavailable instead)", name, g.Access)
			}
		case "unavailable":
		default:
			return fmt.Errorf("global %q has invalid access %q", name, g.Access)
		}
		if g.ValueType == "" || g.Description == "" || g.Evidence == "" {
			return fmt.Errorf("global %q requires valueType, description and evidence", name)
		}
	}

	ut := p.UnitTable
	g, ok := p.Globals[ut.Global]
	if ut.Global == "" || !ok {
		return fmt.Errorf("unitTable.global %q is missing from globals", ut.Global)
	}
	if !g.Available() {
		return fmt.Errorf("unitTable.global %q is unavailable", ut.Global)
	}
	if ut.CategoryStride == 0 || ut.Buckets < 1 || ut.Buckets > 4096 || ut.MaxNodesPerBucket < 1 || ut.MaxNodesPerBucket > 65536 || ut.NextField == "" {
		return fmt.Errorf("invalid unitTable bounds: %+v", ut)
	}

	u := p.Unit
	if u.ReadSize == 0 || u.ReadSize > 0x10000 || u.PlayerNameMax < 1 || u.PlayerNameMax > 4096 {
		return fmt.Errorf("invalid unit layout bounds: readSize=%#x playerNameMax=%d", u.ReadSize, u.PlayerNameMax)
	}
	if u.MainFlags.LegacyValue < 0 || u.MainFlags.LegacyValue > 65535 {
		return fmt.Errorf("invalid mainFlags.legacyValue %d", u.MainFlags.LegacyValue)
	}
	for name, f := range u.Fields {
		w := f.Width()
		if w == 0 {
			return fmt.Errorf("unit field %q has unsupported type %q", name, f.Type)
		}
		if !fitsSpan(uint64(f.Offset), uint64(w), uint64(u.ReadSize)) {
			return fmt.Errorf("unit field %q exceeds unit.readSize", name)
		}
	}
	for _, req := range requiredUnitFields {
		if _, ok := u.Fields[req]; !ok {
			return fmt.Errorf("unit.fields missing required field %q", req)
		}
	}
	if _, ok := u.Fields[ut.NextField]; !ok {
		return fmt.Errorf("unitTable.nextField %q missing in unit.fields", ut.NextField)
	}

	ps := p.Paths
	if ps.ReadSize == 0 {
		return fmt.Errorf("paths.readSize must be nonzero")
	}
	for label, off := range map[string]Hex{"dynamicX": ps.DynamicX, "dynamicY": ps.DynamicY, "staticX": ps.StaticX, "staticY": ps.StaticY} {
		if !fitsSpan(uint64(off), 2, uint64(ps.ReadSize)) {
			return fmt.Errorf("paths.%s exceeds paths.readSize", label)
		}
	}

	st := p.Stats
	if st.RecordSize != 8 {
		return fmt.Errorf("stats.recordSize must be 8, got %d", st.RecordSize)
	}
	if st.MaxCount < 1 || st.MaxCount > 65536 || len(st.IDs) == 0 {
		return fmt.Errorf("invalid stats bounds or empty ids")
	}
	if st.BaseCount == 0 || st.BasePtr == 0 || st.FullPtr == 0 || st.FullCount == 0 {
		return fmt.Errorf("stats list header offsets must be nonzero")
	}
	for name, shift := range st.FixedPointShift {
		if _, ok := st.IDs[name]; !ok {
			return fmt.Errorf("fixedPointShift references unknown stat %q", name)
		}
		if shift > 31 {
			return fmt.Errorf("fixedPointShift[%q]=%d out of range 0..31", name, shift)
		}
	}

	if p.States.Words < 1 || p.States.Words > 64 {
		return fmt.Errorf("states.words out of range: %d", p.States.Words)
	}
	if p.Skills.MaxNodes < 1 || p.Skills.MaxNodes > 4096 {
		return fmt.Errorf("skills.maxNodes out of range: %d", p.Skills.MaxNodes)
	}
	if len(p.Skills.Names) > 8192 {
		return fmt.Errorf("skills.names has too many entries: %d", len(p.Skills.Names))
	}
	for id, name := range p.Skills.Names {
		if name == "" || len(name) > 256 {
			return fmt.Errorf("invalid skills.names entry for ID %d", id)
		}
	}

	cl := p.Client
	if cl.HoverReadSize < 12 || cl.HoverReadSize > 4096 {
		return fmt.Errorf("client.hoverReadSize out of range: %d", cl.HoverReadSize)
	}
	if !fitsSpan(uint64(cl.HoverFlagOffset), 2, uint64(cl.HoverReadSize)) ||
		!fitsSpan(uint64(cl.HoverTypeOffset), 4, uint64(cl.HoverReadSize)) ||
		!fitsSpan(uint64(cl.HoverIDOffset), 4, uint64(cl.HoverReadSize)) {
		return fmt.Errorf("client hover field offsets exceed hoverReadSize")
	}
	if cl.MenuBufferSize == 0 || cl.MenuBufferSize > 0x100000 || len(cl.Menus) == 0 {
		return fmt.Errorf("client menu configuration invalid")
	}
	for name, off := range cl.Menus {
		if uint64(off) >= uint64(cl.MenuBufferSize) {
			return fmt.Errorf("client menu %q offset %#x exceeds menuBufferSize", name, off)
		}
	}
	return p.validateSections()
}
