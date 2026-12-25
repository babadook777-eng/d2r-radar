package reader

import "time"

// Snapshot is a point-in-time read-only observation. Memory is not transactional:
// partial read failures are reported in Warnings and CapturedAt marks capture time.
type Snapshot struct {
	SnapshotID uint64    `json:"snapshotId"`
	CapturedAt time.Time `json:"capturedAt"`
	Build      string    `json:"build"`
	Client     Client    `json:"client"`
	MainPlayer *Unit     `json:"mainPlayer"`
	Units      []Unit    `json:"units"`
	Warnings   []string  `json:"warnings"`
}

// SessionSnapshot is an immutable per-process observation published by a multi-session source.
type SessionSnapshot struct {
	ProcessID   uint32   `json:"processId"`
	Build       string   `json:"build"`
	FileVersion string   `json:"fileVersion"`
	Primary     bool     `json:"primary"`
	Snapshot    Snapshot `json:"snapshot"`
}

type Client struct {
	InGame         bool            `json:"inGame"`
	Ping           *int            `json:"ping"`
	FPS            *int            `json:"fps"`
	Expansion      *uint8          `json:"expansion"`
	LegacyGraphics *bool           `json:"legacyGraphics"`
	Menus          map[string]bool `json:"menus"`
	Hover          Hover           `json:"hover"`
	ClientData
}

type Hover struct {
	IsHovered bool   `json:"isHovered"`
	UnitType  uint32 `json:"unitType"`
	UnitID    uint32 `json:"unitId"`
}

type Unit struct {
	UnitType   uint32           `json:"unitType"`
	TxtFileNo  uint32           `json:"txtFileNo"`
	UnitID     uint32           `json:"unitId"`
	Mode       uint32           `json:"mode"`
	Name       string           `json:"name"`
	Class      uint32           `json:"class"`
	X          int              `json:"x"`
	Y          int              `json:"y"`
	Area       uint32           `json:"area"`
	IsCorpse   bool             `json:"isCorpse"`
	IsMain     bool             `json:"isMain"`
	Level      int              `json:"level"`
	Experience int64            `json:"experience"`
	Life       int32            `json:"life"`
	MaxLife    int32            `json:"maxLife"`
	Mana       int32            `json:"mana"`
	MaxMana    int32            `json:"maxMana"`
	Stamina    int32            `json:"stamina"`
	MaxStamina int32            `json:"maxStamina"`
	Stats      []Stat           `json:"stats"`
	StatValues map[string]int32 `json:"statValues"`
	StateMasks []uint32         `json:"stateMasks"`
	StateIDs   []uint16         `json:"stateIds"`
	Skills     map[uint16]Skill `json:"skills"`
	SkillList  []Skill          `json:"skillList"`
	UnitData
}

type Stat struct {
	ID    uint16 `json:"id"`
	Name  string `json:"name"`
	Layer uint16 `json:"layer"`
	Raw   int32  `json:"raw"`
	Value int32  `json:"value"`
}

type Skill struct {
	ID       uint16 `json:"id"`
	Name     string `json:"name"`
	Level    uint16 `json:"level"`
	Quantity uint16 `json:"quantity"`
	Charges  uint16 `json:"charges"`
}
