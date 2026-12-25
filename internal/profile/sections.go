package profile

// ItemMeta is the versioned base code and base name for a native item row ID.
type ItemMeta struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// DisplayConfig holds versioned, build-specific name tables and waypoint bit order.
type DisplayConfig struct {
	States        map[uint16]string   `json:"states"`
	Areas         map[uint32]string   `json:"areas"`
	Classes       map[uint32]string   `json:"classes"`
	PlayerModes   map[uint32]string   `json:"playerModes"`
	NPCModes      map[uint32]string   `json:"npcModes"`
	ObjectModes   map[uint32]string   `json:"objectModes"`
	Monsters      map[uint32]string   `json:"monsters"`
	Objects       map[uint32]string   `json:"objects"`
	Items         map[uint32]ItemMeta `json:"items"`
	WaypointOrder []uint32            `json:"waypointOrder"`
}

// ItemsConfig describes native ItemData field offsets and storage classification rules.
type ItemsConfig struct {
	ItemDataReadSize      Hex               `json:"itemDataReadSize"`
	MaxItems              int               `json:"maxItems"`
	QualityOffset         Hex               `json:"qualityOffset"`
	OwnerNpcOffset        Hex               `json:"ownerNpcOffset"`
	FlagsOffset           Hex               `json:"flagsOffset"`
	EquipSlotOffset       Hex               `json:"equipSlotOffset"`
	InvPageOffset         Hex               `json:"invPageOffset"`
	StackQuantityOffset   Hex               `json:"stackQuantityOffset"`
	ExtraDataOffset       Hex               `json:"extraDataOffset"`
	ExtraParentUnitOffset Hex               `json:"extraParentUnitOffset"`
	StashOrderOffset      Hex               `json:"stashOrderOffset"`
	SharedStashStateID    uint16            `json:"sharedStashStateId"`
	MaxSharedPagesHD      int               `json:"maxSharedPagesHD"`
	MaxSharedPagesLegacy  int               `json:"maxSharedPagesLegacy"`
	EquipSlotTag          Hex               `json:"equipSlotTag"`
	MercFlag              Hex               `json:"mercFlag"`
	VendorFlag            Hex               `json:"vendorFlag"`
	VendorOwnerNpc        uint32            `json:"vendorOwnerNpc"`
	InvPageInventory      int               `json:"invPageInventory"`
	InvPageCube           int               `json:"invPageCube"`
	InvPageCategory       int               `json:"invPageCategory"`
	RotwCategoryCodes     map[string]string `json:"rotwCategoryCodes"`
}

// QuestSlot locates one named quest status u16 word within the native quest record.
type QuestSlot struct {
	WordIndex  int `json:"wordIndex"`
	ByteOffset Hex `json:"byteOffset"`
}

// QuestsConfig describes the primary double-dereferenced quest flag record.
type QuestsConfig struct {
	Global         string               `json:"global"`
	RecordBytes    int                  `json:"recordBytes"`
	CompletionMask Hex                  `json:"completionMask"`
	Slots          map[string]QuestSlot `json:"slots"`
}

// WaypointsConfig describes the waypoint header and 40-bit unlock mask.
type WaypointsConfig struct {
	Global      string `json:"global"`
	ReadSize    Hex    `json:"readSize"`
	HeaderByte0 uint8  `json:"headerByte0"`
	HeaderByte1 uint8  `json:"headerByte1"`
	MaskOffset  Hex    `json:"maskOffset"`
	MaskBytes   int    `json:"maskBytes"`
}

// RosterConfig describes one party roster node layout and list bounds.
type RosterConfig struct {
	Global          string `json:"global"`
	NodeReadSize    Hex    `json:"nodeReadSize"`
	FirstNodeOffset Hex    `json:"firstNodeOffset"`
	NextOffset      Hex    `json:"nextOffset"`
	NameOffset      Hex    `json:"nameOffset"`
	NameMax         int    `json:"nameMax"`
	PlayerIDOffset  Hex    `json:"playerIdOffset"`
	AreaOffset      Hex    `json:"areaOffset"`
	XOffset         Hex    `json:"xOffset"`
	YOffset         Hex    `json:"yOffset"`
	MaxNodes        int    `json:"maxNodes"`
	MinArea         uint32 `json:"minArea"`
	MaxArea         uint32 `json:"maxArea"`
}

// MapSeedConfig describes act-misc hash fields and the 32-bit reverse-hash formula.
type MapSeedConfig struct {
	ActMiscOffset     Hex    `json:"actMiscOffset"`
	InitHashOffset    Hex    `json:"initHashOffset"`
	EndHashOffset     Hex    `json:"endHashOffset"`
	Multiplier        Hex    `json:"multiplier"`
	Addend            uint32 `json:"addend"`
	MultiplierInverse Hex    `json:"multiplierInverse"`
}

// KeyBindingsConfig describes the scanned native action hotkey record array.
type KeyBindingsConfig struct {
	BlobRVA              Hex               `json:"blobRva"`
	BlobReadBytes        Hex               `json:"blobReadBytes"`
	RawRecordCount       int               `json:"rawRecordCount"`
	RawRecordStride      Hex               `json:"rawRecordStride"`
	ActionIDCount        int               `json:"actionIdCount"`
	PrimaryBindingType   uint16            `json:"primaryBindingType"`
	SecondaryBindingType uint16            `json:"secondaryBindingType"`
	ActionIDs            map[string]uint32 `json:"actionIds"`
	SkillSlotActionIDs   map[string]uint32 `json:"skillSlotActionIds"`
}

// HotbarConfig describes the 16-slot active skill hotbar bank and its selector.
type HotbarConfig struct {
	PersistedBaseGlobal string `json:"persistedBaseGlobal"`
	SelectorGlobal      string `json:"selectorGlobal"`
	BankRecordCount     int    `json:"bankRecordCount"`
	BankRecordStride    Hex    `json:"bankRecordStride"`
	SkillIDOffset       Hex    `json:"skillIdOffset"`
	EmptySkillID        uint32 `json:"emptySkillId"`
}

// MercenaryConfig describes mercenary monster row IDs and the UI hired-flag byte.
type MercenaryConfig struct {
	MonsterIDs        []uint32 `json:"monsterIds"`
	HasMercMenuOffset Hex      `json:"hasMercMenuOffset"`
	MaxMonsterScan    int      `json:"maxMonsterScan"`
}
