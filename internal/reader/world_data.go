package reader

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"sort"
	"strings"

	"d2rradar/internal/profile"
)

type itemClassification struct {
	Location    string
	Owner       string
	Page        int
	CategoryTab bool
}

type itemClassInput struct {
	ItemLoc        uint32
	OwnerNPC       uint32
	Flags          uint32
	InvPage        uint8
	Code           string
	MainID         uint32
	MainName       string
	ConfiguredName string
	LegacyGraphics bool
	SharedPages    map[uint32]int // pseudo-player stash unitID -> 1-based shared page
	Items          profile.ItemsConfig
}

func isMainItemOwner(ownerNPC, mainID uint32, mainName, configuredName string) bool {
	if mainID != 0 && ownerNPC == mainID {
		return true
	}
	if configuredName != "" && mainID != 0 && strings.EqualFold(mainName, configuredName) {
		return false
	}
	return ownerNPC == 1
}

func bodySlotName(equipSlot uint16, tag uint16) string {
	if tag == 0 || equipSlot&tag != tag {
		return ""
	}
	switch uint8(equipSlot & 0xFF) {
	case 0x01:
		return "head"
	case 0x02:
		return "neck"
	case 0x03:
		return "torso"
	case 0x04:
		return "left_arm"
	case 0x05:
		return "right_arm"
	case 0x06:
		return "left_ring"
	case 0x07:
		return "right_ring"
	case 0x08:
		return "belt"
	case 0x09:
		return "feet"
	case 0x0A:
		return "gloves"
	case 0x0B:
		return "left_arm_secondary"
	case 0x0C:
		return "right_arm_secondary"
	default:
		return ""
	}
}

func classifyItemLocation(in itemClassInput) (itemClassification, bool) {
	cfg := in.Items
	invPage := in.InvPage
	rawPage := int(invPage)
	isMain := func() bool {
		return isMainItemOwner(in.OwnerNPC, in.MainID, in.MainName, in.ConfiguredName)
	}

	switch in.ItemLoc {
	case 0:
		// Ordered rules: RoTW category tab, shared stash, vendor, main-owner storage.
		if !in.LegacyGraphics && in.Code != "" && in.OwnerNPC == cfg.VendorOwnerNpc &&
			in.Flags&uint32(cfg.VendorFlag) == 0 && int(invPage) == cfg.InvPageCategory {
			if tab, ok := cfg.RotwCategoryCodes[in.Code]; ok {
				return itemClassification{Location: tab, Page: 0, CategoryTab: true}, true
			}
		}
		maxPages := cfg.MaxSharedPagesLegacy
		if !in.LegacyGraphics {
			maxPages = cfg.MaxSharedPagesHD
		}
		if in.OwnerNPC >= 2 && uint64(in.OwnerNPC) <= uint64(maxPages+1) {
			return itemClassification{Location: "shared_stash", Owner: "shared", Page: int(in.OwnerNPC) - 1}, true
		}
		if in.SharedPages != nil {
			if page, ok := in.SharedPages[in.OwnerNPC]; ok {
				return itemClassification{Location: "shared_stash", Owner: "shared", Page: page}, true
			}
		}
		if in.Flags&uint32(cfg.VendorFlag) != 0 && in.OwnerNPC == cfg.VendorOwnerNpc {
			return itemClassification{Location: "vendor", Owner: "vendor", Page: rawPage}, true
		}
		if isMain() {
			switch int(invPage) {
			case cfg.InvPageInventory:
				return itemClassification{Location: "inventory", Owner: "player", Page: 0}, true
			case cfg.InvPageCube:
				return itemClassification{Location: "cube", Owner: "player", Page: 0}, true
			default:
				return itemClassification{Location: "stash", Owner: "player", Page: 0}, true
			}
		}
		return itemClassification{}, false
	case 1:
		// Main owner check precedes mercenary flag handling.
		if isMain() {
			return itemClassification{Location: "equipped", Owner: "player", Page: rawPage}, true
		}
		if in.Flags&uint32(cfg.MercFlag) != 0 {
			return itemClassification{Location: "mercenary", Owner: "mercenary", Page: rawPage}, true
		}
		return itemClassification{}, false
	case 2:
		if isMain() {
			return itemClassification{Location: "belt", Owner: "player", Page: rawPage}, true
		}
		return itemClassification{}, false
	case 3, 5:
		return itemClassification{Location: "ground", Page: rawPage}, true
	case 4:
		return itemClassification{Location: "cursor", Page: rawPage}, true
	case 6:
		return itemClassification{Location: "socket", Page: rawPage}, true
	default:
		return itemClassification{}, false
	}
}

func decodeActionKeyBindings(blob []byte, cfg profile.KeyBindingsConfig) map[string]KeyBinding {
	actionKeys := make([]KeyBinding, cfg.ActionIDCount)
	primSeen := make([]bool, cfg.ActionIDCount)
	secSeen := make([]bool, cfg.ActionIDCount)
	stride := uint64(cfg.RawRecordStride)

	for record := 0; record < cfg.RawRecordCount; record++ {
		if stride != 0 && uint64(record) > ^uint64(0)/stride {
			break
		}
		keyOff := uint64(record) * stride
		blobLen := uint64(len(blob))
		if keyOff > blobLen || 4 > blobLen-keyOff {
			break
		}
		var actionID uint32
		if record > 0 {
			actionID = binary.LittleEndian.Uint32(blob[keyOff-4:])
		}
		if actionID >= uint32(cfg.ActionIDCount) {
			continue
		}
		bindingType := binary.LittleEndian.Uint16(blob[keyOff+2:])
		key := [2]byte{blob[keyOff], blob[keyOff+1]}
		valid := key != [2]byte{0, 0} && key != [2]byte{0xFF, 0xFF}
		switch bindingType {
		case cfg.PrimaryBindingType:
			if primSeen[actionID] {
				continue
			}
			primSeen[actionID] = true
			if valid {
				actionKeys[actionID].Key1 = key
			}
		case cfg.SecondaryBindingType:
			if secSeen[actionID] {
				continue
			}
			secSeen[actionID] = true
			if valid {
				actionKeys[actionID].Key2 = key
			}
		}
	}

	out := make(map[string]KeyBinding, len(cfg.ActionIDs)+len(cfg.SkillSlotActionIDs))
	for name, id := range cfg.ActionIDs {
		if int(id) < len(actionKeys) {
			out[name] = actionKeys[id]
		}
	}
	for name, id := range cfg.SkillSlotActionIDs {
		if int(id) < len(actionKeys) {
			out[name] = actionKeys[id]
		}
	}
	return out
}

func buildCorpseInfo(players []walkedUnit, hover Hover, disp profile.DisplayConfig) *CorpseInfo {
	for _, pw := range players {
		if !pw.u.IsCorpse {
			continue
		}
		return &CorpseInfo{
			UnitID:    pw.u.UnitID,
			X:         pw.u.X,
			Y:         pw.u.Y,
			Area:      pw.u.Area,
			AreaName:  areaDisplayName(disp.Areas, pw.u.Area),
			IsHovered: hover.IsHovered && hover.UnitType == 0 && hover.UnitID == pw.u.UnitID,
			StateIDs:  append([]uint16{}, pw.u.StateIDs...),
		}
	}
	return nil
}

type socketEntry struct {
	item Item
	posX int
}

func (r *Reader) readInventoryItems(ctx context.Context, legacyGraphics bool, main *Unit, players []walkedUnit, preItems []walkedUnit, preItemsComplete bool, sess *snapshotSession) (inv, equipped, mercEquipped []Item, warns []string) {
	ic := r.p.Items
	var mainID uint32
	var mainName string
	if main != nil {
		mainID = main.UnitID
		mainName = main.Name
	}

	// Shared stash pseudo-player pages ordered by native stashOrder key, bounded to maxPages.
	maxPages := ic.MaxSharedPagesLegacy
	if !legacyGraphics {
		maxPages = ic.MaxSharedPagesHD
	}
	type pseudo struct {
		order  uint64
		unitID uint32
	}
	var pseudos []pseudo
	for _, pw := range players {
		if !hasStateID(pw.u.StateIDs, ic.SharedStashStateID) {
			continue
		}
		order, err := r.readU64(pw.addr + uint64(ic.StashOrderOffset))
		if err != nil {
			warns = append(warns, "shared stash order key read failed")
			continue
		}
		pseudos = append(pseudos, pseudo{order: order, unitID: pw.u.UnitID})
	}
	sort.Slice(pseudos, func(i, j int) bool {
		if pseudos[i].order != pseudos[j].order {
			return pseudos[i].order < pseudos[j].order
		}
		return pseudos[i].unitID < pseudos[j].unitID
	})
	sharedPages := map[uint32]int{}
	for i, ps := range pseudos {
		if i >= maxPages {
			break
		}
		sharedPages[ps.unitID] = i + 1
	}

	var walked []walkedUnit
	if preItemsComplete && ic.MaxItems > len(preItems) {
		// The requested-types walk already traversed the full item category
		// without reaching its limit (or inventory's larger MaxItems bound).
		walked = preItems
	} else {
		var wWarns []string
		walked, wWarns, _ = r.walkUnitType(ctx, 4, ic.MaxItems, sess)
		warns = append(warns, wWarns...)
	}

	var entries []Item
	parentIdx := map[uint32]int{}
	socketChildren := map[uint32][]socketEntry{}
	skippedRead := 0
	unitIDOff := uint64(r.p.Unit.Fields["unitID"].Offset)

	for _, w := range walked {
		if ctx.Err() != nil {
			return inv, equipped, mercEquipped, warns
		}
		if w.dataPtr < minPointer {
			skippedRead++
			continue
		}
		db, err := r.read(w.dataPtr, int(ic.ItemDataReadSize))
		if err != nil {
			skippedRead++
			continue
		}
		quality := binary.LittleEndian.Uint32(db[uint64(ic.QualityOffset):])
		ownerNPC := binary.LittleEndian.Uint32(db[uint64(ic.OwnerNpcOffset):])
		flags := binary.LittleEndian.Uint32(db[uint64(ic.FlagsOffset):])
		equipSlot := binary.LittleEndian.Uint16(db[uint64(ic.EquipSlotOffset):])
		invPage := db[uint64(ic.InvPageOffset)]

		var code, name string
		if im, ok := r.p.Display.Items[w.u.TxtFileNo]; ok {
			code, name = im.Code, im.Name
		}
		cls, ok := classifyItemLocation(itemClassInput{
			ItemLoc:        w.u.Mode,
			OwnerNPC:       ownerNPC,
			Flags:          flags,
			InvPage:        invPage,
			Code:           code,
			MainID:         mainID,
			MainName:       mainName,
			ConfiguredName: r.characterName,
			LegacyGraphics: legacyGraphics,
			SharedPages:    sharedPages,
			Items:          ic,
		})
		if !ok {
			continue
		}
		it := Item{
			UnitID:       w.u.UnitID,
			TxtFileNo:    w.u.TxtFileNo,
			Code:         code,
			Name:         name,
			Quality:      quality,
			Flags:        flags,
			OwnerNPC:     ownerNPC,
			ItemLoc:      w.u.Mode,
			Location:     cls.Location,
			Owner:        cls.Owner,
			Page:         cls.Page,
			BodyLocation: bodySlotName(equipSlot, uint16(ic.EquipSlotTag)),
		}
		if cls.CategoryTab {
			sq := db[uint64(ic.StackQuantityOffset)]
			it.StackQuantity = &sq
		}

		if cls.Location == "socket" {
			extraPtr := binary.LittleEndian.Uint64(db[uint64(ic.ExtraDataOffset):])
			if extraPtr >= minPointer {
				parentUnit, err := r.readU64(extraPtr + uint64(ic.ExtraParentUnitOffset))
				if err == nil && parentUnit >= minPointer {
					parentUID, err := r.readU32(parentUnit + unitIDOff)
					if err == nil {
						socketChildren[parentUID] = append(socketChildren[parentUID], socketEntry{item: it, posX: w.u.X})
					}
				}
			}
			continue
		}
		if _, exists := parentIdx[it.UnitID]; !exists {
			parentIdx[it.UnitID] = len(entries)
		}
		entries = append(entries, it)
	}

	// Link socketed children to collected base items in socket position (X) order.
	for parentUID, children := range socketChildren {
		idx, ok := parentIdx[parentUID]
		if !ok || len(children) == 0 {
			continue
		}
		sort.SliceStable(children, func(i, j int) bool { return children[i].posX < children[j].posX })
		linked := make([]Item, 0, len(children))
		for _, ch := range children {
			linked = append(linked, ch.item)
		}
		entries[idx].Sockets = linked
	}

	personalLoc := map[string]bool{
		"inventory": true, "cube": true, "belt": true, "stash": true,
		"shared_stash": true, "gems_tab": true, "materials_tab": true, "runes_tab": true, "cursor": true,
	}
	for _, it := range entries {
		switch it.Location {
		case "equipped":
			equipped = append(equipped, it)
		case "mercenary":
			mercEquipped = append(mercEquipped, it)
		default:
			if personalLoc[it.Location] {
				inv = append(inv, it)
			}
		}
	}
	sortByUnitID := func(s []Item) {
		sort.Slice(s, func(i, j int) bool { return s[i].UnitID < s[j].UnitID })
	}
	sortByUnitID(inv)
	sortByUnitID(equipped)
	sortByUnitID(mercEquipped)

	if skippedRead > 0 {
		warns = append(warns, fmt.Sprintf("inventory: %d item records skipped due to item data read failure", skippedRead))
	}
	return inv, equipped, mercEquipped, warns
}

func hasStateID(ids []uint16, want uint16) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

func (r *Reader) readQuests() (map[string]QuestState, []string) {
	q := r.p.Quests
	addr, err := r.namedGlobalAddr(q.Global, nil)
	if err != nil || addr < minPointer {
		return nil, []string{"quest flags global unavailable or unresolved"}
	}
	buf, err := r.read(addr, q.RecordBytes)
	if err != nil {
		return nil, []string{"quest flags record read failed"}
	}
	out := make(map[string]QuestState, len(q.Slots))
	for name, slot := range q.Slots {
		flags := binary.LittleEndian.Uint16(buf[uint64(slot.ByteOffset):])
		out[name] = QuestState{
			WordIndex: slot.WordIndex,
			Flags:     flags,
			Completed: flags&uint16(q.CompletionMask) != 0,
		}
	}
	return out, nil
}

func (r *Reader) readWaypoints() (*WaypointData, []string) {
	w := r.p.Waypoints
	structAddr, err := r.namedGlobalAddr(w.Global, nil)
	if err != nil || structAddr < minPointer {
		return nil, []string{"waypoint table pointer unavailable"}
	}
	buf, err := r.read(structAddr, int(w.ReadSize))
	if err != nil {
		return nil, []string{"waypoint table read failed"}
	}
	if len(buf) < 2 {
		return nil, []string{"waypoint table short read: header requires 2 bytes"}
	}
	if buf[0] != w.HeaderByte0 || buf[1] != w.HeaderByte1 {
		return nil, []string{"waypoint table header mismatch"}
	}
	var mask uint64
	for i := 0; i < w.MaskBytes; i++ {
		mask |= uint64(buf[uint64(w.MaskOffset)+uint64(i)]) << (8 * uint(i))
	}
	areaIDs := make([]uint32, 0)
	names := make([]string, 0)
	limit := len(r.p.Display.WaypointOrder)
	if maxBits := w.MaskBytes * 8; limit > maxBits {
		limit = maxBits
	}
	for idx := 0; idx < limit; idx++ {
		if mask&(1<<uint(idx)) == 0 {
			continue
		}
		areaID := r.p.Display.WaypointOrder[idx]
		areaIDs = append(areaIDs, areaID)
		names = append(names, r.p.Display.Areas[areaID])
	}
	return &WaypointData{Mask: mask, AreaIDs: areaIDs, Names: names}, nil
}

func (r *Reader) readRoster(main *Unit, players []walkedUnit) ([]RosterMember, []string) {
	rc := r.p.Roster
	var warns []string
	listHead, err := r.namedGlobalAddr(rc.Global, nil)
	if err != nil || listHead < minPointer {
		return nil, []string{"roster list global unavailable or invalid"}
	}
	node, err := r.readU64(listHead + uint64(rc.FirstNodeOffset))
	if err != nil {
		return nil, []string{"roster first node read failed"}
	}

	var members []RosterMember
	visited := map[uint64]bool{}
	steps := 0
	for node != 0 {
		if steps >= rc.MaxNodes {
			warns = append(warns, "roster maxNodes bound reached")
			break
		}
		if visited[node] {
			warns = append(warns, "roster cycle detected; traversal stopped")
			break
		}
		visited[node] = true
		steps++

		nb, err := r.read(node, int(rc.NodeReadSize))
		if err != nil {
			warns = append(warns, "roster node read failed")
			break
		}
		next := binary.LittleEndian.Uint64(nb[uint64(rc.NextOffset):])
		nameBytes := nb[uint64(rc.NameOffset) : uint64(rc.NameOffset)+uint64(rc.NameMax)]
		if nul := bytes.IndexByte(nameBytes, 0); nul >= 0 {
			nameBytes = nameBytes[:nul]
		}
		name := string(nameBytes)
		if name != "" {
			playerID := binary.LittleEndian.Uint32(nb[uint64(rc.PlayerIDOffset):])
			areaRaw := binary.LittleEndian.Uint32(nb[uint64(rc.AreaOffset):])
			xi := int(binary.LittleEndian.Uint32(nb[uint64(rc.XOffset):]))
			yi := int(binary.LittleEndian.Uint32(nb[uint64(rc.YOffset):]))
			var area uint32
			if areaRaw >= rc.MinArea && areaRaw <= rc.MaxArea {
				area = areaRaw
			}
			for _, pw := range players {
				if pw.u.Name == name { // exact case-sensitive merge per native roster rule
					xi, yi, area = pw.u.X, pw.u.Y, pw.u.Area
					break
				}
			}
			members = append(members, RosterMember{
				Name:     name,
				PlayerID: playerID,
				Area:     area,
				AreaName: areaDisplayName(r.p.Display.Areas, area),
				X:        xi,
				Y:        yi,
			})
		}
		node = next
	}

	if main != nil && main.UnitID != 0 {
		an := main.AreaName
		if an == "" {
			an = areaDisplayName(r.p.Display.Areas, main.Area)
		}
		mainMember := RosterMember{
			Name:     main.Name,
			Area:     main.Area,
			AreaName: an,
			X:        main.X,
			Y:        main.Y,
			IsMain:   true,
		}
		members = append([]RosterMember{mainMember}, members...)
	}
	if len(members) == 0 {
		return nil, warns
	}
	return members, warns
}

func (r *Reader) readMapSeed(pathPtr, knownLevel uint64) (*uint32, []string) {
	ms := r.p.MapSeed
	ps := r.p.Paths
	step := func(base uint64, off profile.Hex) (uint64, bool) {
		if base < minPointer {
			return 0, false
		}
		v, err := r.readU64(base + uint64(off))
		if err != nil || v < minPointer {
			return 0, false
		}
		return v, true
	}
	var level uint64
	if knownLevel >= minPointer {
		// Reuse the already-walked level pointer from this snapshot's player pass.
		level = knownLevel
	} else {
		room, ok := step(pathPtr, ps.RoomOffset)
		if !ok {
			return nil, []string{"map seed chain read failed at room"}
		}
		roomExt, ok := step(room, ps.RoomExtOffset)
		if !ok {
			return nil, []string{"map seed chain read failed at roomExt"}
		}
		level, ok = step(roomExt, ps.LevelOffset)
		if !ok {
			return nil, []string{"map seed chain read failed at level"}
		}
	}
	actMisc, ok := step(level, ms.ActMiscOffset)
	if !ok {
		return nil, []string{"map seed chain read failed at actMisc"}
	}
	initHash, err1, endHash, err2 := r.readPairU32(actMisc, ms.InitHashOffset, ms.EndHashOffset)
	if err1 != nil || err2 != nil {
		return nil, []string{"map seed hash read failed"}
	}
	seed := (endHash - ms.Addend) * uint32(ms.MultiplierInverse)
	if (seed*uint32(ms.Multiplier)+ms.Addend) != endHash || (initHash^seed) == 0 {
		return nil, []string{"map seed verification failed"}
	}
	return &seed, nil
}

func (r *Reader) readKeyBindings() (map[string]KeyBinding, []string) {
	kb := r.p.KeyBindings
	if kb.BlobRVA == 0 {
		return nil, []string{"keybinding blob RVA is zero"}
	}
	blob, err := r.read(r.base+uint64(kb.BlobRVA), int(kb.BlobReadBytes))
	if err != nil {
		return nil, []string{"keybinding action blob read failed"}
	}
	return decodeActionKeyBindings(blob, kb), nil
}

func (r *Reader) readHotbar(kb map[string]KeyBinding, knownExpansion *uint8, sess *snapshotSession) ([]HotbarSlot, []string) {
	hb := r.p.Hotbar
	persistedBase, err := r.namedGlobalAddr(hb.PersistedBaseGlobal, sess)
	if err != nil || persistedBase < minPointer {
		return nil, []string{"hotbar persisted base unavailable"}
	}
	selAddr, err := r.namedGlobalAddr(hb.SelectorGlobal, sess)
	if err != nil {
		return nil, []string{"hotbar bank selector global unavailable"}
	}
	selector, err := r.readU8(selAddr)
	if err != nil {
		return nil, []string{"hotbar bank selector read failed"}
	}
	expansion := false
	if knownExpansion != nil {
		expansion = *knownExpansion == 1
	} else if expAddr, err := r.namedGlobalAddr("Expansion", sess); err == nil {
		if v, err := r.readU8(expAddr + uint64(r.p.Client.ExpansionOffset)); err == nil {
			expansion = v == 1
		}
	}

	stride := uint64(hb.BankRecordStride)
	bankBytes := uint64(hb.BankRecordCount) * stride
	var bankAddr uint64
	switch {
	case selector == 0:
		if persistedBase < bankBytes {
			return nil, []string{"hotbar bank address underflow"}
		}
		bankAddr = persistedBase - bankBytes
	case expansion:
		bankAddr = persistedBase + bankBytes
	default:
		bankAddr = persistedBase
	}
	buf, err := r.read(bankAddr, int(bankBytes))
	if err != nil {
		return nil, []string{"hotbar skill bank read failed"}
	}
	slots := make([]HotbarSlot, 0, hb.BankRecordCount)
	for i := 0; i < hb.BankRecordCount; i++ {
		recOff := uint64(i) * stride
		rawID := binary.LittleEndian.Uint32(buf[recOff+uint64(hb.SkillIDOffset):])
		slot := HotbarSlot{Slot: i, SkillID: int32(rawID)}
		if rawID != hb.EmptySkillID && rawID <= 0xFFFF {
			if name := r.p.Skills.Names[uint16(rawID)]; name != "" {
				slot.SkillName = name
			}
		}
		slotName := fmt.Sprintf("skillSlot%d", i)
		if _, ok := r.p.KeyBindings.SkillSlotActionIDs[slotName]; ok {
			if binding, ok := kb[slotName]; ok {
				slot.Key1, slot.Key2 = binding.Key1, binding.Key2
			}
		}
		slots = append(slots, slot)
	}
	return slots, nil
}

func (r *Reader) readMercenary(ctx context.Context, main *Unit, mercEquipped []Item, type1 []walkedUnit, type1Walked bool, sess *snapshotSession) (*MercenaryInfo, []string) {
	mc := r.p.Mercenary
	mi := &MercenaryInfo{}
	if len(mercEquipped) > 0 {
		mi.Equipped = append([]Item(nil), mercEquipped...)
	}
	var warns []string
	if mb, err := r.menuBaseAddr(sess); err == nil {
		if v, err := r.readU8(mb + uint64(mc.HasMercMenuOffset)); err == nil {
			b := v != 0
			mi.HasMerc = &b
		} else {
			warns = append(warns, "merc hasMerc byte read failed")
		}
	} else {
		warns = append(warns, "merc menu base unavailable")
	}

	if (mi.HasMerc == nil || *mi.HasMerc) && main != nil && main.Area != 0 {
		units := type1
		if !type1Walked {
			w, wWarns, _ := r.walkUnitType(ctx, 1, mc.MaxMonsterScan, sess)
			units = w
			warns = append(warns, wWarns...)
		}
		typeSet := make(map[uint32]bool, len(mc.MonsterIDs))
		for _, id := range mc.MonsterIDs {
			typeSet[id] = true
		}
		type cand struct {
			w    walkedUnit
			area uint32
		}
		var matches []cand
		for _, wu := range units {
			if !typeSet[wu.u.TxtFileNo] {
				continue
			}
			candArea := wu.u.Area
			if candArea == 0 && wu.pathPtr != 0 {
				candArea = r.readPlayerArea(wu.pathPtr)
			}
			if candArea == main.Area {
				matches = append(matches, cand{w: wu, area: candArea})
			}
		}
		if len(matches) == 1 {
			m := matches[0]
			mi.Unit = &MercUnitInfo{
				UnitID:    m.w.u.UnitID,
				TxtFileNo: m.w.u.TxtFileNo,
				X:         m.w.u.X,
				Y:         m.w.u.Y,
				Area:      m.area,
				AreaName:  areaDisplayName(r.p.Display.Areas, m.area),
				IsCorpse:  m.w.u.IsCorpse,
			}
		} else if len(matches) > 1 {
			warns = append(warns, "mercenary unit match ambiguous; unit omitted")
		}
	}

	if mi.HasMerc == nil && mi.Unit == nil && len(mi.Equipped) == 0 {
		return nil, warns
	}
	return mi, warns
}
