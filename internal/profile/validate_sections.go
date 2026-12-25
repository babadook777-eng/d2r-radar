package profile

import "fmt"

const maxSectionStringLen = 256

func validateDisplay(d DisplayConfig) error {
	if len(d.States) == 0 || len(d.Areas) == 0 || len(d.Classes) == 0 || len(d.PlayerModes) == 0 ||
		len(d.NPCModes) == 0 || len(d.ObjectModes) == 0 || len(d.Monsters) == 0 || len(d.Objects) == 0 || len(d.Items) == 0 {
		return fmt.Errorf("display name tables must not be empty")
	}
	for label, m := range map[string]map[uint32]string{"areas": d.Areas, "classes": d.Classes, "playerModes": d.PlayerModes, "npcModes": d.NPCModes, "objectModes": d.ObjectModes, "monsters": d.Monsters, "objects": d.Objects} {
		for id, s := range m {
			if s == "" || len(s) > maxSectionStringLen {
				return fmt.Errorf("display.%s has invalid name at ID %d", label, id)
			}
		}
	}
	for id, s := range d.States {
		if s == "" || len(s) > maxSectionStringLen {
			return fmt.Errorf("display.states has invalid name at ID %d", id)
		}
	}
	for id, it := range d.Items {
		if it.Code == "" || len(it.Code) > 16 || it.Name == "" || len(it.Name) > maxSectionStringLen {
			return fmt.Errorf("display.items has invalid code/name at ID %d", id)
		}
	}
	if len(d.WaypointOrder) == 0 || len(d.WaypointOrder) > 64 {
		return fmt.Errorf("display.waypointOrder length %d out of range", len(d.WaypointOrder))
	}
	seenWP := make(map[uint32]bool, len(d.WaypointOrder))
	for _, areaID := range d.WaypointOrder {
		if _, ok := d.Areas[areaID]; !ok {
			return fmt.Errorf("waypointOrder area %d missing from display.areas", areaID)
		}
		if seenWP[areaID] {
			return fmt.Errorf("duplicate waypointOrder area %d", areaID)
		}
		seenWP[areaID] = true
	}
	return nil
}

func (p *Profile) validateSections() error {
	if err := validateDisplay(p.Display); err != nil {
		return err
	}
	w := p.Waypoints
	if len(p.Display.WaypointOrder) > w.MaskBytes*8 {
		return fmt.Errorf("waypointOrder length %d exceeds waypoint mask bits %d", len(p.Display.WaypointOrder), w.MaskBytes*8)
	}

	it := p.Items
	if it.ItemDataReadSize == 0 || it.ItemDataReadSize > 0x1000 || it.MaxItems < 1 || it.MaxItems > 16384 {
		return fmt.Errorf("invalid items bounds: readSize=%#x maxItems=%d", it.ItemDataReadSize, it.MaxItems)
	}
	for _, field := range []struct {
		label string
		off   Hex
		width uint64
	}{
		{"qualityOffset", it.QualityOffset, 4}, {"ownerNpcOffset", it.OwnerNpcOffset, 4},
		{"flagsOffset", it.FlagsOffset, 4}, {"equipSlotOffset", it.EquipSlotOffset, 2},
		{"invPageOffset", it.InvPageOffset, 1}, {"stackQuantityOffset", it.StackQuantityOffset, 1},
		{"extraDataOffset", it.ExtraDataOffset, 8},
	} {
		if !fitsSpan(uint64(field.off), field.width, uint64(it.ItemDataReadSize)) {
			return fmt.Errorf("items.%s exceeds itemDataReadSize %#x", field.label, it.ItemDataReadSize)
		}
	}
	if !fitsSpan(uint64(it.ExtraParentUnitOffset), 8, 0x1000) || !fitsSpan(uint64(it.StashOrderOffset), 8, uint64(p.Unit.ReadSize)) {
		return fmt.Errorf("items extraParentUnitOffset or stashOrderOffset out of range")
	}
	if it.MaxSharedPagesHD < 1 || it.MaxSharedPagesHD > 64 || it.MaxSharedPagesLegacy < 1 || it.MaxSharedPagesLegacy > 64 {
		return fmt.Errorf("invalid maxSharedPages values")
	}
	for label, v := range map[string]Hex{"equipSlotTag": it.EquipSlotTag, "mercFlag": it.MercFlag, "vendorFlag": it.VendorFlag} {
		if v == 0 || uint64(v) > 0xffffffff {
			return fmt.Errorf("items.%s invalid mask %#x", label, v)
		}
	}
	if it.InvPageInventory < 0 || it.InvPageCube < 0 || it.InvPageCategory < 0 ||
		(it.InvPageInventory == it.InvPageCube) || (it.InvPageInventory == it.InvPageCategory) || (it.InvPageCube == it.InvPageCategory) {
		return fmt.Errorf("items invPage values must be non-negative and distinct")
	}
	if len(it.RotwCategoryCodes) == 0 || len(it.RotwCategoryCodes) > 512 {
		return fmt.Errorf("items.rotwCategoryCodes count %d out of range", len(it.RotwCategoryCodes))
	}
	for code, loc := range it.RotwCategoryCodes {
		if code == "" || len(code) > 16 {
			return fmt.Errorf("invalid rotwCategoryCodes code %q", code)
		}
		switch loc {
		case "gems_tab", "materials_tab", "runes_tab":
		default:
			return fmt.Errorf("items.rotwCategoryCodes[%q] has unsupported tab %q", code, loc)
		}
	}

	q := p.Quests
	if err := p.requireAvailableGlobal(q.Global, "quests.global"); err != nil {
		return err
	}
	if q.RecordBytes < 2 || q.RecordBytes > 65536 || q.CompletionMask == 0 || uint64(q.CompletionMask) > 0xffff || len(q.Slots) == 0 {
		return fmt.Errorf("invalid quests configuration")
	}
	seenQOff := map[Hex]bool{}
	for name, slot := range q.Slots {
		if name == "" || slot.WordIndex < 0 || uint64(slot.WordIndex) > uint64(q.RecordBytes) ||
			uint64(slot.ByteOffset) != uint64(slot.WordIndex)*2 ||
			!fitsSpan(uint64(slot.ByteOffset), 2, uint64(q.RecordBytes)) {
			return fmt.Errorf("quests.slots[%q] inconsistent wordIndex/byteOffset", name)
		}
		if seenQOff[slot.ByteOffset] {
			return fmt.Errorf("duplicate quest byteOffset %#x", slot.ByteOffset)
		}
		seenQOff[slot.ByteOffset] = true
	}

	if err := p.requireAvailableGlobal(w.Global, "waypoints.global"); err != nil {
		return err
	}
	if w.ReadSize < 2 || w.ReadSize > 0x10000 || w.MaskBytes < 1 || w.MaskBytes > 8 ||
		!fitsSpan(uint64(w.MaskOffset), uint64(w.MaskBytes), uint64(w.ReadSize)) {
		return fmt.Errorf("waypoints mask/readSize configuration invalid")
	}

	r := p.Roster
	if err := p.requireAvailableGlobal(r.Global, "roster.global"); err != nil {
		return err
	}
	if r.NodeReadSize == 0 || r.NodeReadSize > 0x10000 || r.NameMax < 1 || r.NameMax > 64 ||
		r.MaxNodes < 1 || r.MaxNodes > 4096 || r.MinArea > r.MaxArea {
		return fmt.Errorf("roster bounds invalid")
	}
	for _, field := range []struct {
		label string
		off   Hex
		width uint64
	}{
		{"nextOffset", r.NextOffset, 8}, {"nameOffset", r.NameOffset, uint64(r.NameMax)},
		{"playerIdOffset", r.PlayerIDOffset, 4}, {"areaOffset", r.AreaOffset, 4},
		{"xOffset", r.XOffset, 4}, {"yOffset", r.YOffset, 4},
	} {
		if !fitsSpan(uint64(field.off), field.width, uint64(r.NodeReadSize)) {
			return fmt.Errorf("roster.%s exceeds nodeReadSize", field.label)
		}
	}

	ms := p.MapSeed
	if !fitsSpan(uint64(ms.ActMiscOffset), 8, 0x100000) || !fitsSpan(uint64(ms.InitHashOffset), 4, 0x100000) || !fitsSpan(uint64(ms.EndHashOffset), 4, 0x100000) ||
		ms.InitHashOffset == ms.EndHashOffset {
		return fmt.Errorf("mapSeed offsets invalid")
	}
	if ms.Multiplier == 0 || ms.MultiplierInverse == 0 || uint64(ms.Multiplier) > 0xffffffff || uint64(ms.MultiplierInverse) > 0xffffffff ||
		uint32(ms.Multiplier)*uint32(ms.MultiplierInverse) != 1 {
		return fmt.Errorf("mapSeed multiplier/inverse are not 32-bit modular inverses")
	}

	kb := p.KeyBindings
	if kb.BlobRVA == 0 || kb.BlobReadBytes < 16 || kb.BlobReadBytes > 0x100000 ||
		kb.RawRecordCount < 1 || kb.RawRecordCount > 4096 || kb.RawRecordStride < 6 || kb.RawRecordStride > 64 {
		return fmt.Errorf("keyBindings bounds invalid")
	}
	lastRecordOff := uint64(kb.RawRecordCount-1) * uint64(kb.RawRecordStride)
	if !fitsSpan(lastRecordOff, 4, uint64(kb.BlobReadBytes)) {
		return fmt.Errorf("keyBindings last record exceeds blobReadBytes %#x", kb.BlobReadBytes)
	}
	if kb.ActionIDCount < 1 || kb.ActionIDCount > 4096 || kb.PrimaryBindingType == kb.SecondaryBindingType ||
		len(kb.ActionIDs) == 0 || len(kb.SkillSlotActionIDs) == 0 {
		return fmt.Errorf("keyBindings action/bindingType configuration invalid")
	}
	seenAction := map[uint32]bool{}
	for label, m := range map[string]map[string]uint32{"actionIds": kb.ActionIDs, "skillSlotActionIds": kb.SkillSlotActionIDs} {
		for name, id := range m {
			if name == "" || int(id) >= kb.ActionIDCount {
				return fmt.Errorf("keyBindings.%s entry %q has out-of-range action ID %d", label, name, id)
			}
			if seenAction[id] {
				return fmt.Errorf("duplicate keyBindings action ID %d", id)
			}
			seenAction[id] = true
		}
	}

	hb := p.Hotbar
	if err := p.requireAvailableGlobal(hb.PersistedBaseGlobal, "hotbar.persistedBaseGlobal"); err != nil {
		return err
	}
	if err := p.requireAvailableGlobal(hb.SelectorGlobal, "hotbar.selectorGlobal"); err != nil {
		return err
	}
	if hb.BankRecordCount < 1 || hb.BankRecordCount > 256 || !fitsSpan(uint64(hb.SkillIDOffset), 4, uint64(hb.BankRecordStride)) || hb.BankRecordStride > 0x1000 {
		return fmt.Errorf("hotbar bank layout invalid")
	}

	mc := p.Mercenary
	if len(mc.MonsterIDs) == 0 || mc.MaxMonsterScan < 1 || mc.MaxMonsterScan > 65536 ||
		!fitsSpan(uint64(mc.HasMercMenuOffset), 1, uint64(p.Client.MenuBufferSize)) {
		return fmt.Errorf("mercenary configuration invalid")
	}
	seenMerc := map[uint32]bool{}
	for _, id := range mc.MonsterIDs {
		if seenMerc[id] {
			return fmt.Errorf("duplicate mercenary monster ID %d", id)
		}
		seenMerc[id] = true
	}
	return nil
}

func (p *Profile) requireAvailableGlobal(name, label string) error {
	if name == "" {
		return fmt.Errorf("%s must not be empty", label)
	}
	g, ok := p.Globals[name]
	if !ok || !g.Available() {
		return fmt.Errorf("%s references missing or unavailable global %q", label, name)
	}
	return nil
}

func cloneUint16Map(in map[uint16]string) map[uint16]string {
	if in == nil {
		return nil
	}
	out := make(map[uint16]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneUint32StringMap(in map[uint32]string) map[uint32]string {
	if in == nil {
		return nil
	}
	out := make(map[uint32]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (c *Profile) cloneSections(p *Profile) {
	d := p.Display
	c.Display = d
	c.Display.States = cloneUint16Map(d.States)
	c.Display.Areas = cloneUint32StringMap(d.Areas)
	c.Display.Classes = cloneUint32StringMap(d.Classes)
	c.Display.PlayerModes = cloneUint32StringMap(d.PlayerModes)
	c.Display.NPCModes = cloneUint32StringMap(d.NPCModes)
	c.Display.ObjectModes = cloneUint32StringMap(d.ObjectModes)
	c.Display.Monsters = cloneUint32StringMap(d.Monsters)
	c.Display.Objects = cloneUint32StringMap(d.Objects)
	c.Display.Items = make(map[uint32]ItemMeta, len(d.Items))
	for k, v := range d.Items {
		c.Display.Items[k] = v
	}
	c.Display.WaypointOrder = append([]uint32(nil), d.WaypointOrder...)

	c.Items = p.Items
	c.Items.RotwCategoryCodes = make(map[string]string, len(p.Items.RotwCategoryCodes))
	for k, v := range p.Items.RotwCategoryCodes {
		c.Items.RotwCategoryCodes[k] = v
	}

	c.Quests = p.Quests
	c.Quests.Slots = make(map[string]QuestSlot, len(p.Quests.Slots))
	for k, v := range p.Quests.Slots {
		c.Quests.Slots[k] = v
	}

	c.KeyBindings = p.KeyBindings
	c.KeyBindings.ActionIDs = make(map[string]uint32, len(p.KeyBindings.ActionIDs))
	for k, v := range p.KeyBindings.ActionIDs {
		c.KeyBindings.ActionIDs[k] = v
	}
	c.KeyBindings.SkillSlotActionIDs = make(map[string]uint32, len(p.KeyBindings.SkillSlotActionIDs))
	for k, v := range p.KeyBindings.SkillSlotActionIDs {
		c.KeyBindings.SkillSlotActionIDs[k] = v
	}

	c.Mercenary = p.Mercenary
	c.Mercenary.MonsterIDs = append([]uint32(nil), p.Mercenary.MonsterIDs...)
}
