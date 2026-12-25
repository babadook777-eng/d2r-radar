package profile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// Hex is an unsigned integer encoded as a "0x..." hexadecimal JSON string.
type Hex uint64

func ParseHex(s string) (uint64, error) {
	if !strings.HasPrefix(s, "0x") || len(s) <= 2 {
		return 0, fmt.Errorf("invalid hex address %q: expected 0x prefix", s)
	}
	for _, c := range s[2:] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return 0, fmt.Errorf("invalid hex digit %q in %q", c, s)
		}
	}
	v, err := strconv.ParseUint(s[2:], 16, 64)
	if err != nil {
		return 0, fmt.Errorf("parse hex %q: %w", s, err)
	}
	return v, nil
}

func (h *Hex) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("hex address must be a string: %w", err)
	}
	v, err := ParseHex(s)
	if err != nil {
		return err
	}
	*h = Hex(v)
	return nil
}

func (h Hex) MarshalJSON() ([]byte, error) {
	return []byte(fmt.Sprintf(`"0x%x"`, uint64(h))), nil
}

type Global struct {
	RVA         Hex    `json:"rva"`
	Access      string `json:"access"`
	ValueType   string `json:"valueType"`
	Description string `json:"description"`
	Evidence    string `json:"evidence"`
}

func (g Global) Available() bool { return g.Access != "unavailable" }

type Field struct {
	Offset Hex    `json:"offset"`
	Type   string `json:"type"`
}

// Width returns the byte width of a profile field type.
func (f Field) Width() int {
	switch f.Type {
	case "u8":
		return 1
	case "u16":
		return 2
	case "u32", "i32":
		return 4
	case "u64":
		return 8
	default:
		return 0
	}
}

type UnitTable struct {
	Global            string `json:"global"`
	CategoryStride    Hex    `json:"categoryStride"`
	Buckets           int    `json:"buckets"`
	NextField         string `json:"nextField"`
	MaxNodesPerBucket int    `json:"maxNodesPerBucket"`
}

type MainFlags struct {
	Flag30Offset Hex `json:"flag30Offset"`
	Flag70Offset Hex `json:"flag70Offset"`
	Mask         Hex `json:"mask"`
	LegacyValue  int `json:"legacyValue"`
}

type UnitLayout struct {
	ReadSize      Hex              `json:"readSize"`
	Fields        map[string]Field `json:"fields"`
	PlayerNameMax int              `json:"playerNameMax"`
	ObjectTxtMask Hex              `json:"objectTxtMask"`
	MainFlags     MainFlags        `json:"mainFlags"`
}

type Paths struct {
	ReadSize      Hex `json:"readSize"`
	DynamicX      Hex `json:"dynamicX"`
	DynamicY      Hex `json:"dynamicY"`
	StaticX       Hex `json:"staticX"`
	StaticY       Hex `json:"staticY"`
	RoomOffset    Hex `json:"roomOffset"`
	RoomExtOffset Hex `json:"roomExtOffset"`
	LevelOffset   Hex `json:"levelOffset"`
	AreaOffset    Hex `json:"areaOffset"`
}

type Stats struct {
	BasePtr         Hex               `json:"basePtr"`
	BaseCount       Hex               `json:"baseCount"`
	FullPtr         Hex               `json:"fullPtr"`
	FullCount       Hex               `json:"fullCount"`
	RecordSize      int               `json:"recordSize"`
	MaxCount        int               `json:"maxCount"`
	IDs             map[string]uint16 `json:"ids"`
	FixedPointShift map[string]uint   `json:"fixedPointShift"`
}

type States struct {
	Offset Hex `json:"offset"`
	Words  int `json:"words"`
}

type Skills struct {
	HeadOffset     Hex               `json:"headOffset"`
	NextOffset     Hex               `json:"nextOffset"`
	TextPtrOffset  Hex               `json:"textPtrOffset"`
	LevelOffset    Hex               `json:"levelOffset"`
	QuantityOffset Hex               `json:"quantityOffset"`
	ChargesOffset  Hex               `json:"chargesOffset"`
	LeftOffset     Hex               `json:"leftOffset"`
	RightOffset    Hex               `json:"rightOffset"`
	MaxNodes       int               `json:"maxNodes"`
	Names          map[uint16]string `json:"names"`
}

type ClientConfig struct {
	PingOffset      Hex            `json:"pingOffset"`
	ExpansionOffset Hex            `json:"expansionOffset"`
	HoverReadSize   int            `json:"hoverReadSize"`
	HoverFlagOffset Hex            `json:"hoverFlagOffset"`
	HoverTypeOffset Hex            `json:"hoverTypeOffset"`
	HoverIDOffset   Hex            `json:"hoverIDOffset"`
	MenuBufferSize  Hex            `json:"menuBufferSize"`
	Menus           map[string]Hex `json:"menus"`
}

type Profile struct {
	SchemaVersion int               `json:"schemaVersion"`
	Kind          string            `json:"kind"`
	Build         string            `json:"build"`
	FileVersion   string            `json:"fileVersion"`
	ProcessName   string            `json:"processName"`
	ModuleName    string            `json:"moduleName"`
	SizeOfImage   Hex               `json:"sizeOfImage"`
	Globals       map[string]Global `json:"globals"`
	UnitTable     UnitTable         `json:"unitTable"`
	Unit          UnitLayout        `json:"unit"`
	Paths         Paths             `json:"paths"`
	Stats         Stats             `json:"stats"`
	States        States            `json:"states"`
	Skills        Skills            `json:"skills"`
	Client        ClientConfig      `json:"client"`
	Display       DisplayConfig     `json:"display"`
	Items         ItemsConfig       `json:"items"`
	Quests        QuestsConfig      `json:"quests"`
	Waypoints     WaypointsConfig   `json:"waypoints"`
	Roster        RosterConfig      `json:"roster"`
	MapSeed       MapSeedConfig     `json:"mapSeed"`
	KeyBindings   KeyBindingsConfig `json:"keyBindings"`
	Hotbar        HotbarConfig      `json:"hotbar"`
	Mercenary     MercenaryConfig   `json:"mercenary"`
}

// Load reads and strictly validates a runtime profile from path.
func Load(path string) (*Profile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read profile: %w", err)
	}
	return Parse(b)
}

// Parse decodes strict JSON (rejecting unknown fields and trailing data) and validates it.
func Parse(data []byte) (*Profile, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var p Profile
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("decode profile: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("profile contains trailing JSON value")
		}
		return nil, fmt.Errorf("profile trailing data: %w", err)
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

func (p *Profile) Global(name string) (Global, error) {
	g, ok := p.Globals[name]
	if !ok {
		return Global{}, fmt.Errorf("global %q not found in profile", name)
	}
	return g, nil
}

// Clone returns a deep copy of the profile so tests and callers can adjust offsets safely.
func (p *Profile) Clone() *Profile {
	c := *p
	c.Globals = make(map[string]Global, len(p.Globals))
	for k, v := range p.Globals {
		c.Globals[k] = v
	}
	c.Unit.Fields = make(map[string]Field, len(p.Unit.Fields))
	for k, v := range p.Unit.Fields {
		c.Unit.Fields[k] = v
	}
	c.Stats.IDs = make(map[string]uint16, len(p.Stats.IDs))
	for k, v := range p.Stats.IDs {
		c.Stats.IDs[k] = v
	}
	c.Stats.FixedPointShift = make(map[string]uint, len(p.Stats.FixedPointShift))
	for k, v := range p.Stats.FixedPointShift {
		c.Stats.FixedPointShift[k] = v
	}
	c.Skills.Names = make(map[uint16]string, len(p.Skills.Names))
	for k, v := range p.Skills.Names {
		c.Skills.Names[k] = v
	}
	c.Client.Menus = make(map[string]Hex, len(p.Client.Menus))
	for k, v := range p.Client.Menus {
		c.Client.Menus[k] = v
	}
	c.cloneSections(p)
	return &c
}
