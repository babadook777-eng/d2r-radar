package reader

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strconv"

	"d2rradar/internal/profile"
)

type walkedUnit struct {
	u        Unit
	addr     uint64
	invPtr   uint64
	pathPtr  uint64
	dataPtr  uint64
	levelPtr uint64
}

func fieldValue(buf []byte, f profile.Field) uint64 {
	off := uint64(f.Offset)
	w := f.Width()
	bufLen := uint64(len(buf))
	if w == 0 || off > bufLen || uint64(w) > bufLen-off {
		return 0
	}
	switch w {
	case 1:
		return uint64(buf[off])
	case 2:
		return uint64(binary.LittleEndian.Uint16(buf[off:]))
	case 4:
		return uint64(binary.LittleEndian.Uint32(buf[off:]))
	default:
		return binary.LittleEndian.Uint64(buf[off:])
	}
}

func (r *Reader) fieldU64(buf []byte, name string) uint64 {
	return fieldValue(buf, r.p.Unit.Fields[name])
}

// walkUnitType iterates all configured buckets of a unit category with visited,
// per-bucket maxNodesPerBucket and limit bounds, checking each node's unitType.
func (r *Reader) walkUnitType(ctx context.Context, unitType uint32, limit int, sess *snapshotSession) ([]walkedUnit, []string, bool) {
	out := []walkedUnit{}
	var warns []string
	ut := r.p.UnitTable

	g, ok := r.p.Globals[ut.Global]
	if !ok || !g.Available() {
		return out, []string{"unit table global is missing or unavailable"}, false
	}
	tableAddr, err := r.globalAddr(g, sess)
	if err != nil {
		return out, []string{fmt.Sprintf("unit table global resolve failed: %v", err)}, false
	}
	catBytes := uint64(unitType) * uint64(ut.CategoryStride)
	if uint64(unitType) != 0 && catBytes/uint64(unitType) != uint64(ut.CategoryStride) {
		return out, []string{"unit category offset overflow"}, false
	}
	catBase := tableAddr + catBytes
	bucketSize := uint64(ut.Buckets) * 8
	var heads []byte
	if sess != nil && catBase == sess.utPreflightAddr && uint64(len(sess.utPreflightHeads)) == bucketSize {
		heads = sess.utPreflightHeads
	} else {
		heads, err = r.read(catBase, int(bucketSize))
		if err != nil {
			return out, []string{fmt.Sprintf("unit table category %d bucket array read failed", unitType)}, false
		}
	}

	nextField := r.p.Unit.Fields[ut.NextField]
	readSize := int(r.p.Unit.ReadSize)
	visited := make(map[uint64]struct{})
	truncated := false

	for b := 0; b < ut.Buckets; b++ {
		ptr := binary.LittleEndian.Uint64(heads[b*8:])
		steps := 0
		for ptr != 0 {
			if ctx.Err() != nil {
				return out, warns, truncated
			}
			if limit > 0 && len(out) >= limit {
				return out, warns, true
			}
			if steps >= ut.MaxNodesPerBucket {
				warns = append(warns, fmt.Sprintf("unit category %d bucket %d exceeded maxNodesPerBucket", unitType, b))
				break
			}
			if _, seen := visited[ptr]; seen {
				warns = append(warns, fmt.Sprintf("unit list cycle/duplicate link detected in category %d bucket %d", unitType, b))
				break
			}
			visited[ptr] = struct{}{}
			steps++

			ub, err := r.read(ptr, readSize)
			if err != nil {
				warns = append(warns, fmt.Sprintf("unit node read failed in category %d", unitType))
				break
			}
			nextPtr := fieldValue(ub, nextField)
			rawType := uint32(fieldValue(ub, r.p.Unit.Fields["unitType"]))
			if rawType != unitType {
				// Wrong-type node in this category chain: follow next pointer only.
				ptr = nextPtr
				continue
			}
			u, levelPtr, warnsU := r.parseUnit(ub)
			warns = append(warns, warnsU...)
			invPtr := r.fieldU64(ub, "inventoryPtr")
			out = append(out, walkedUnit{
				u:        u,
				addr:     ptr,
				invPtr:   invPtr,
				pathPtr:  r.fieldU64(ub, "pathPtr"),
				dataPtr:  r.fieldU64(ub, "unitDataPtr"),
				levelPtr: levelPtr,
			})
			ptr = nextPtr
		}
	}
	return out, warns, truncated
}

func unitIsCorpse(unitType uint32, flag, inventoryPtr uint64, x, y int) bool {
	if unitType == 0 {
		return flag == 1 && inventoryPtr != 0 && x > 0 && y > 0
	}
	return flag != 0
}

func (r *Reader) parseUnit(ub []byte) (Unit, uint64, []string) {
	var warns []string
	var levelPtr uint64
	corpseFlag := r.fieldU64(ub, "isCorpse")
	u := Unit{
		UnitType:   uint32(r.fieldU64(ub, "unitType")),
		TxtFileNo:  uint32(r.fieldU64(ub, "txtFileNo")),
		UnitID:     uint32(r.fieldU64(ub, "unitID")),
		Mode:       uint32(r.fieldU64(ub, "mode")),
		Class:      uint32(r.fieldU64(ub, "class")),
		Stats:      []Stat{},
		StatValues: map[string]int32{},
		StateMasks: []uint32{},
		StateIDs:   []uint16{},
		Skills:     map[uint16]Skill{},
		SkillList:  []Skill{},
		UnitData: UnitData{
			StateNames: map[uint16]string{},
			StateList:  []StateInfo{},
		},
	}
	if u.UnitType == 2 {
		if mask := uint32(r.p.Unit.ObjectTxtMask); mask != 0 {
			u.TxtFileNo &= mask
		}
	}
	switch u.UnitType {
	case 1:
		u.Name = r.p.Display.Monsters[u.TxtFileNo]
	case 2:
		u.Name = r.p.Display.Objects[u.TxtFileNo]
	case 4:
		if im, ok := r.p.Display.Items[u.TxtFileNo]; ok {
			u.ItemCode = im.Code
			u.ItemName = im.Name
		}
	}

	// Player names from unit data C-string.
	if u.UnitType == 0 {
		dataPtr := r.fieldU64(ub, "unitDataPtr")
		if dataPtr != 0 {
			name, err := r.readCString(dataPtr, r.p.Unit.PlayerNameMax)
			if err != nil {
				warns = append(warns, "player name string read failed")
			} else {
				u.Name = name
			}
		}
	}

	// Coordinates: player/monster dynamic, others (object/item/entrance) static.
	pathPtr := r.fieldU64(ub, "pathPtr")
	if pathPtr != 0 {
		ps := r.p.Paths
		pb, err := r.read(pathPtr, int(ps.ReadSize))
		if err != nil {
			warns = append(warns, "unit path block read failed")
		} else if x, y, err := parsePathCoords(pb, ps, u.UnitType == 0 || u.UnitType == 1); err == nil {
			u.X, u.Y = x, y
		}
		// Player area pointer chain: path -> room -> roomExt -> level -> area u32.
		if u.UnitType == 0 {
			u.Area, levelPtr = r.readPlayerAreaLevel(pathPtr)
		}
	}
	u.AreaName = areaDisplayName(r.p.Display.Areas, u.Area)
	u.ClassName = classDisplayName(u.UnitType, u.Class, r.p.Display.Classes)
	u.ModeName = modeDisplayName(u.UnitType, u.Mode, r.p.Display)

	u.IsCorpse = unitIsCorpse(u.UnitType, corpseFlag, r.fieldU64(ub, "inventoryPtr"), u.X, u.Y)

	// Stats (full preferred then base) and state bitmasks from StatListEx.
	if stEx := r.fieldU64(ub, "statsListExPtr"); stEx != 0 {
		stats, sWarns := r.readStats(stEx)
		warns = append(warns, sWarns...)
		u.Stats = stats
		u.StatValues = buildStatValuesMap(stats, r.statNamesMap())
		applyStatSummaries(&u, stats, r.p.Stats.IDs)

		words := r.p.States.Words
		if sb, err := r.read(stEx+uint64(r.p.States.Offset), words*4); err == nil {
			u.StateMasks, u.StateIDs = parseStates(sb, words)
			u.StateNames, u.StateList = buildStateDisplay(u.StateIDs, r.p.Display.States)
		} else {
			warns = append(warns, "unit states read failed")
		}
	}

	if sl := r.fieldU64(ub, "skillListPtr"); sl != 0 {
		sk, sWarns := r.readSkills(sl)
		u.Skills = sk
		u.SkillList = buildSkillList(sk)
		warns = append(warns, sWarns...)
		left, right, lrWarns := r.readLeftRightSkills(sl)
		u.LeftSkill, u.RightSkill = left, right
		warns = append(warns, lrWarns...)
	}
	return u, levelPtr, warns
}

func (r *Reader) readPlayerArea(pathPtr uint64) uint32 {
	area, _ := r.readPlayerAreaLevel(pathPtr)
	return area
}

func (r *Reader) readPlayerAreaLevel(pathPtr uint64) (uint32, uint64) {
	ps := r.p.Paths
	readPtrStep := func(addr uint64, off profile.Hex) (uint64, bool) {
		v, err := r.readU64(addr + uint64(off))
		if err != nil || v == 0 {
			return 0, false
		}
		return v, true
	}
	room, ok := readPtrStep(pathPtr, ps.RoomOffset)
	if !ok {
		return 0, 0
	}
	roomExt, ok := readPtrStep(room, ps.RoomExtOffset)
	if !ok {
		return 0, 0
	}
	level, ok := readPtrStep(roomExt, ps.LevelOffset)
	if !ok {
		return 0, 0
	}
	area, err := r.readU32(level + uint64(ps.AreaOffset))
	if err != nil {
		return 0, level
	}
	return area, level
}

func (r *Reader) readStats(stEx uint64) ([]Stat, []string) {
	s := r.p.Stats
	var warns []string
	rs := s.RecordSize

	fPtr, _, fCnt, _ := r.readPairU64(stEx, s.FullPtr, s.FullCount)
	var chosenPtr, chosenCnt uint64
	if validStatList(fPtr, fCnt, s.MaxCount, rs) {
		chosenPtr, chosenCnt = fPtr, fCnt
	} else {
		if fPtr != 0 && fCnt > uint64(s.MaxCount) {
			warns = append(warns, "full stat list count exceeds maxCount; fell back to base list")
		}
		bPtr, _, bCnt, _ := r.readPairU64(stEx, s.BasePtr, s.BaseCount)
		if !validStatList(bPtr, bCnt, s.MaxCount, rs) {
			return []Stat{}, warns
		}
		chosenPtr, chosenCnt = bPtr, bCnt
	}
	n := int(chosenCnt) * rs
	buf, err := r.read(chosenPtr, n)
	if err != nil {
		return []Stat{}, append(warns, "stat list records read failed")
	}
	stats := parseStatRecords(buf, rs, r.shiftByID)
	applyStatNamesMap(stats, r.statNamesMap())
	return stats, warns
}

// readPairU64 reads two nearby u64 fields with one native read when their byte
// span is bounded and small, falling back to independent reads to preserve
// partial-failure behavior.
func (r *Reader) readPairU64(base uint64, offA, offB profile.Hex) (uint64, error, uint64, error) {
	a, b := uint64(offA), uint64(offB)
	if a <= b && b-a <= 56 {
		if buf, err := r.read(base+a, int(b-a)+8); err == nil && len(buf) >= int(b-a)+8 {
			return binary.LittleEndian.Uint64(buf[0:]), nil, binary.LittleEndian.Uint64(buf[b-a:]), nil
		}
	} else if b < a && a-b <= 56 {
		if buf, err := r.read(base+b, int(a-b)+8); err == nil && len(buf) >= int(a-b)+8 {
			return binary.LittleEndian.Uint64(buf[a-b:]), nil, binary.LittleEndian.Uint64(buf[0:]), nil
		}
	}
	va, errA := r.readU64(base + a)
	vb, errB := r.readU64(base + b)
	return va, errA, vb, errB
}

// readPairU32 reads two nearby u32 fields in one bounded read (span <= 64 bytes),
// falling back to independent reads on failure or wide separation.
func (r *Reader) readPairU32(base uint64, offA, offB profile.Hex) (uint32, error, uint32, error) {
	a, b := uint64(offA), uint64(offB)
	if a <= b && b-a <= 60 {
		if buf, err := r.read(base+a, int(b-a)+4); err == nil && len(buf) >= int(b-a)+4 {
			return binary.LittleEndian.Uint32(buf[0:]), nil, binary.LittleEndian.Uint32(buf[b-a:]), nil
		}
	} else if b < a && a-b <= 60 {
		if buf, err := r.read(base+b, int(a-b)+4); err == nil && len(buf) >= int(a-b)+4 {
			return binary.LittleEndian.Uint32(buf[a-b:]), nil, binary.LittleEndian.Uint32(buf[0:]), nil
		}
	}
	va, errA := r.readU32(base + a)
	vb, errB := r.readU32(base + b)
	return va, errA, vb, errB
}

func skillDisplayName(id uint16, names map[uint16]string) string {
	if name := names[id]; name != "" {
		return name
	}
	return "skill_" + strconv.Itoa(int(id))
}

func buildSkillList(skills map[uint16]Skill) []Skill {
	out := make([]Skill, 0, len(skills))
	for id, skill := range skills {
		skill.ID = id
		out = append(out, skill)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func shouldStoreSkill(previous Skill, exists bool, incoming Skill) bool {
	return !exists || previous.Charges != 0 && incoming.Charges == 0
}

func (r *Reader) readSkills(skillList uint64) (map[uint16]Skill, []string) {
	out := map[uint16]Skill{}
	sk := r.p.Skills
	var warns []string

	nodeSize := uint64(0)
	for _, span := range []struct {
		off profile.Hex
		w   uint64
	}{
		{sk.NextOffset, 8}, {sk.TextPtrOffset, 8}, {sk.LevelOffset, 2},
		{sk.QuantityOffset, 2}, {sk.ChargesOffset, 2},
	} {
		if end := uint64(span.off) + span.w; end > nodeSize {
			nodeSize = end
		}
	}
	nodeSize = (nodeSize + 7) &^ 7
	if nodeSize < 8 || nodeSize > 65536 {
		return out, []string{"skill node size unreasonable"}
	}

	node, err := r.readU64(skillList + uint64(sk.HeadOffset))
	if err != nil || node == 0 {
		return out, nil
	}
	visited := map[uint64]bool{}
	for i := 0; i < sk.MaxNodes && node != 0; i++ {
		if visited[node] {
			break
		}
		visited[node] = true
		buf, err := r.read(node, int(nodeSize))
		if err != nil {
			warns = append(warns, "skill node read failed")
			break
		}
		next := binary.LittleEndian.Uint64(buf[uint64(sk.NextOffset):])
		txtPtr := binary.LittleEndian.Uint64(buf[uint64(sk.TextPtrOffset):])
		if txtPtr != 0 {
			idb, err := r.read(txtPtr, 2)
			if err == nil {
				id := binary.LittleEndian.Uint16(idb)
				entry := Skill{
					ID:       id,
					Name:     skillDisplayName(id, r.p.Skills.Names),
					Level:    binary.LittleEndian.Uint16(buf[uint64(sk.LevelOffset):]),
					Quantity: binary.LittleEndian.Uint16(buf[uint64(sk.QuantityOffset):]),
					Charges:  binary.LittleEndian.Uint16(buf[uint64(sk.ChargesOffset):]),
				}
				// Match reference client: a charged duplicate must not hide the base skill level.
				if prev, exists := out[id]; shouldStoreSkill(prev, exists, entry) {
					out[id] = entry
				}
			}
		}
		node = next
	}
	return out, warns
}

func (r *Reader) readCString(addr uint64, maxLen int) (string, error) {
	if addr == 0 || maxLen <= 0 {
		return "", errors.New("invalid C-string arguments")
	}
	out := make([]byte, 0, min(maxLen, 64))
	for len(out) < maxLen {
		want := min(64, maxLen-len(out))
		chunk, err := r.read(addr+uint64(len(out)), want)
		if err != nil {
			return "", err
		}
		if i := bytes.IndexByte(chunk, 0); i >= 0 {
			return string(append(out, chunk[:i]...)), nil
		}
		out = append(out, chunk...)
	}
	return "", errors.New("C-string unterminated within bound")
}
