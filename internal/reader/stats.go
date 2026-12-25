package reader

import (
	"encoding/binary"
	"errors"
	"strconv"
	"strings"

	"d2rradar/internal/profile"
)

// shiftMap converts profile stat-name shifts to ID-indexed shifts.
func shiftMap(p *profile.Profile) map[uint16]uint {
	out := make(map[uint16]uint, len(p.Stats.FixedPointShift))
	for name, sh := range p.Stats.FixedPointShift {
		if id, ok := p.Stats.IDs[name]; ok {
			out[id] = sh
		}
	}
	return out
}

// parseStatRecords decodes native stat records {layer u16, id u16, raw i32}
// preserving record order and layers. Value applies configured fixed-point shift.
func parseStatRecords(buf []byte, recordSize int, shift map[uint16]uint) []Stat {
	out := []Stat{}
	if recordSize < 8 {
		return out
	}
	for off := 0; off+recordSize <= len(buf); off += recordSize {
		layer := binary.LittleEndian.Uint16(buf[off:])
		id := binary.LittleEndian.Uint16(buf[off+2:])
		raw := int32(binary.LittleEndian.Uint32(buf[off+4:]))
		val := raw
		if sh, ok := shift[id]; ok {
			val = raw >> sh // arithmetic right shift on signed int32
		}
		out = append(out, Stat{ID: id, Layer: layer, Raw: raw, Value: val})
	}
	return out
}

func validStatList(ptr, count uint64, maxCount, recordSize int) bool {
	if ptr == 0 || count == 0 || count > uint64(maxCount) {
		return false
	}
	return count <= uint64(64<<20)/uint64(recordSize)
}

// parseStates returns raw state words and set state bit indices (word*32 + bit).
func parseStates(buf []byte, words int) ([]uint32, []uint16) {
	masks := make([]uint32, 0, words)
	ids := []uint16{}
	for i := 0; i < words && (i+1)*4 <= len(buf); i++ {
		w := binary.LittleEndian.Uint32(buf[i*4:])
		masks = append(masks, w)
		for b := 0; b < 32; b++ {
			if w&(1<<uint(b)) != 0 {
				ids = append(ids, uint16(i*32+b))
			}
		}
	}
	return masks, ids
}

func statDisplayNames(ids map[string]uint16) map[uint16]string {
	out := make(map[uint16]string, len(ids))
	for name, id := range ids {
		if name != "" {
			out[id] = strings.ToLower(name[:1]) + name[1:]
		}
	}
	return out
}

func statDisplayName(id uint16, names map[uint16]string) string {
	if name, ok := names[id]; ok {
		return name
	}
	return "stat_" + strconv.Itoa(int(id))
}

func applyStatNames(stats []Stat, ids map[string]uint16) {
	applyStatNamesMap(stats, statDisplayNames(ids))
}

func applyStatNamesMap(stats []Stat, names map[uint16]string) {
	for i := range stats {
		stats[i].Name = statDisplayName(stats[i].ID, names)
	}
}

// buildStatValues exposes the first normalized value for each native stat ID
// under a readable name. Stats remains authoritative for raw/layer data.
func buildStatValues(stats []Stat, ids map[string]uint16) map[string]int32 {
	return buildStatValuesMap(stats, statDisplayNames(ids))
}

func buildStatValuesMap(stats []Stat, names map[uint16]string) map[string]int32 {
	out := make(map[string]int32, len(stats))
	seen := make(map[uint16]bool, len(stats))
	for _, stat := range stats {
		if seen[stat.ID] {
			continue
		}
		seen[stat.ID] = true
		out[statDisplayName(stat.ID, names)] = stat.Value
	}
	return out
}

func applyStatSummaries(u *Unit, stats []Stat, ids map[string]uint16) {
	find := func(name string) (int32, bool) {
		id, ok := ids[name]
		if !ok {
			return 0, false
		}
		for _, s := range stats {
			if s.ID == id {
				return s.Value, true
			}
		}
		return 0, false
	}
	if v, ok := find("Life"); ok {
		u.Life = v
	}
	if v, ok := find("MaxLife"); ok {
		u.MaxLife = v
	}
	if v, ok := find("Mana"); ok {
		u.Mana = v
	}
	if v, ok := find("MaxMana"); ok {
		u.MaxMana = v
	}
	if v, ok := find("Stamina"); ok {
		u.Stamina = v
	}
	if v, ok := find("MaxStamina"); ok {
		u.MaxStamina = v
	}
	if v, ok := find("Level"); ok {
		u.Level = int(v)
	}
	if v, ok := find("Experience"); ok {
		u.Experience = int64(v)
	}
}

func parsePathCoords(buf []byte, ps profile.Paths, dynamic bool) (int, int, error) {
	xo, yo := ps.DynamicX, ps.DynamicY
	if !dynamic {
		xo, yo = ps.StaticX, ps.StaticY
	}
	if uint64(xo)+2 > uint64(len(buf)) || uint64(yo)+2 > uint64(len(buf)) {
		return 0, 0, errors.New("path coordinate block shorter than configured offsets")
	}
	x := binary.LittleEndian.Uint16(buf[uint64(xo):])
	y := binary.LittleEndian.Uint16(buf[uint64(yo):])
	return int(x), int(y), nil
}

func isNativeMain(flag30, flag70 uint16, mf profile.MainFlags) bool {
	if mf.LegacyValue > 0 && (int(flag30) == mf.LegacyValue || int(flag70) == mf.LegacyValue) {
		return true
	}
	if mf.Mask != 0 {
		mask := uint32(mf.Mask)
		if (uint32(flag30)&mask) != 0 || (uint32(flag70)&mask) != 0 {
			return true
		}
	}
	return false
}

func isReadyMain(u *Unit) bool {
	return u != nil && u.UnitType == 0 && u.UnitID != 0 && u.X > 0 && u.Y > 0 && u.Area != 0
}
