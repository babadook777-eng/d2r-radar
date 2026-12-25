package reader

import (
	"sort"

	"d2rradar/internal/profile"
)

const minPointer = 0x10000

// UnitData extends Unit with versioned display metadata and player-scoped game data.
// Embedded without a tag so fields flatten into Unit's JSON object while the
// original named-field contract stays unchanged.
type UnitData struct {
	AreaName   string            `json:"areaName,omitempty"`
	ClassName  string            `json:"className,omitempty"`
	ModeName   string            `json:"modeName,omitempty"`
	StateNames map[uint16]string `json:"stateNames"`
	StateList  []StateInfo       `json:"stateList"`
	ItemCode   string            `json:"itemCode,omitempty"`
	ItemName   string            `json:"itemName,omitempty"`
	LeftSkill  *SkillRef         `json:"leftSkill,omitempty"`
	RightSkill *SkillRef         `json:"rightSkill,omitempty"`

	Inventory     []Item                `json:"inventory,omitempty"`
	EquippedItems []Item                `json:"equippedItems,omitempty"`
	Corpse        *CorpseInfo           `json:"corpse,omitempty"`
	Mercenary     *MercenaryInfo        `json:"mercenary,omitempty"`
	Quests        map[string]QuestState `json:"quests,omitempty"`
	Waypoints     *WaypointData         `json:"waypoints,omitempty"`
	Roster        []RosterMember        `json:"roster,omitempty"`
	MapSeed       *uint32               `json:"mapSeed,omitempty"`
}

// ClientData extends Client with hotbar and keybinding observations.
type ClientData struct {
	Hotbar      []HotbarSlot          `json:"hotbar,omitempty"`
	KeyBindings map[string]KeyBinding `json:"keyBindings,omitempty"`
}

type StateInfo struct {
	ID   uint16 `json:"id"`
	Name string `json:"name"`
}

type SkillRef struct {
	ID   uint16 `json:"id"`
	Name string `json:"name"`
}

type Item struct {
	UnitID        uint32 `json:"unitId"`
	TxtFileNo     uint32 `json:"txtFileNo"`
	Code          string `json:"code,omitempty"`
	Name          string `json:"name,omitempty"`
	Quality       uint32 `json:"quality"`
	Flags         uint32 `json:"flags"`
	OwnerNPC      uint32 `json:"ownerNpc"`
	ItemLoc       uint32 `json:"itemLoc"`
	Location      string `json:"location"`
	Owner         string `json:"owner,omitempty"`
	Page          int    `json:"page"`
	BodyLocation  string `json:"bodyLocation,omitempty"`
	StackQuantity *uint8 `json:"stackQuantity,omitempty"`
	Sockets       []Item `json:"sockets,omitempty"`
}

type CorpseInfo struct {
	UnitID    uint32   `json:"unitId"`
	X         int      `json:"x"`
	Y         int      `json:"y"`
	Area      uint32   `json:"area"`
	AreaName  string   `json:"areaName,omitempty"`
	IsHovered bool     `json:"isHovered"`
	StateIDs  []uint16 `json:"stateIds"`
}

type MercenaryInfo struct {
	HasMerc  *bool         `json:"hasMerc,omitempty"`
	Equipped []Item        `json:"equipped,omitempty"`
	Unit     *MercUnitInfo `json:"unit,omitempty"`
}

type MercUnitInfo struct {
	UnitID    uint32 `json:"unitId"`
	TxtFileNo uint32 `json:"txtFileNo"`
	X         int    `json:"x"`
	Y         int    `json:"y"`
	Area      uint32 `json:"area"`
	AreaName  string `json:"areaName,omitempty"`
	IsCorpse  bool   `json:"isCorpse"`
}

type QuestState struct {
	WordIndex int    `json:"wordIndex"`
	Flags     uint16 `json:"flags"`
	Completed bool   `json:"completed"`
}

type WaypointData struct {
	Mask    uint64   `json:"mask"`
	AreaIDs []uint32 `json:"areaIds"`
	Names   []string `json:"names"`
}

type RosterMember struct {
	Name     string `json:"name"`
	PlayerID uint32 `json:"playerId,omitempty"`
	Area     uint32 `json:"area"`
	AreaName string `json:"areaName,omitempty"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	IsMain   bool   `json:"isMain"`
}

type KeyBinding struct {
	Key1 [2]byte `json:"key1"`
	Key2 [2]byte `json:"key2"`
}

type HotbarSlot struct {
	Slot      int     `json:"slot"`
	SkillID   int32   `json:"skillId"`
	SkillName string  `json:"skillName,omitempty"`
	Key1      [2]byte `json:"key1"`
	Key2      [2]byte `json:"key2"`
}

// ProcessID returns the configured or attached target process ID for diagnostics.
func (r *Reader) ProcessID() uint32 {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pid != 0 {
		return r.pid
	}
	if r.proc != nil {
		return r.proc.PID()
	}
	return 0
}

func buildStateDisplay(ids []uint16, names map[uint16]string) (map[uint16]string, []StateInfo) {
	nameMap := make(map[uint16]string, len(ids))
	list := make([]StateInfo, 0, len(ids))
	for _, id := range ids {
		name := names[id]
		if name != "" {
			nameMap[id] = name
		}
		list = append(list, StateInfo{ID: id, Name: name})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return nameMap, list
}

func areaDisplayName(areas map[uint32]string, id uint32) string {
	if id == 0 {
		return ""
	}
	return areas[id]
}

func classDisplayName(unitType uint32, class uint32, names map[uint32]string) string {
	if unitType != 0 {
		return ""
	}
	return names[class]
}

func modeDisplayName(unitType, mode uint32, d profile.DisplayConfig) string {
	switch unitType {
	case 0:
		return d.PlayerModes[mode]
	case 1:
		return d.NPCModes[mode]
	case 2:
		return d.ObjectModes[mode]
	default:
		return ""
	}
}

func (r *Reader) readLeftRightSkills(skillList uint64) (left, right *SkillRef, warns []string) {
	if skillList == 0 {
		return nil, nil, nil
	}
	left, leftWarn := r.readButtonSkill(skillList, r.p.Skills.LeftOffset)
	if leftWarn != "" {
		warns = append(warns, leftWarn)
	}
	right, rightWarn := r.readButtonSkill(skillList, r.p.Skills.RightOffset)
	if rightWarn != "" {
		warns = append(warns, rightWarn)
	}
	return left, right, warns
}

func (r *Reader) readButtonSkill(skillList uint64, buttonOffset profile.Hex) (*SkillRef, string) {
	p1, err := r.readU64(skillList + uint64(buttonOffset))
	if err != nil {
		return nil, "bound skill pointer read failed"
	}
	if p1 < minPointer {
		return nil, ""
	}
	p2, err := r.readU64(p1)
	if err != nil {
		return nil, "bound skill text pointer read failed"
	}
	if p2 < minPointer {
		return nil, ""
	}
	id, err := r.readU16(p2)
	if err != nil {
		return nil, "bound skill ID read failed"
	}
	return &SkillRef{ID: id, Name: skillDisplayName(id, r.p.Skills.Names)}, ""
}
