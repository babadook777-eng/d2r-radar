package httpapi

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"d2rradar/internal/service"
)

func refSchema(name string) map[string]any {
	return map[string]any{"$ref": "#/components/schemas/" + name}
}

func schemaObject(description string, properties map[string]any) map[string]any {
	return map[string]any{"type": "object", "description": description, "properties": properties}
}

func schemaProperty(typ, description string) map[string]any {
	return map[string]any{"type": typ, "description": description}
}

func schemaNullable(schema map[string]any) map[string]any {
	out := map[string]any{}
	for key, value := range schema {
		out[key] = value
	}
	out["nullable"] = true
	return out
}

func schemaArray(description string, items map[string]any) map[string]any {
	return map[string]any{"type": "array", "description": description, "items": items}
}

var (
	timeReflectType  = reflect.TypeOf(time.Time{})
	storeReflectType = reflect.TypeOf((*service.Store)(nil)).Elem()
)

// snapshotDTOTypes resolves reader DTO reflect.Types through the service.Store
// interface signature. This keeps internal/httpapi free of a direct internal/reader
// import (architecture gate) while still deriving schemas from real DTO tags/types.
func sessionSnapshotDTOType() reflect.Type {
	method, ok := reflect.TypeOf((*service.SessionsProvider)(nil)).Elem().MethodByName("Sessions")
	if !ok || method.Type.NumOut() != 1 || method.Type.Out(0).Kind() != reflect.Slice {
		panic("service.SessionsProvider must expose Sessions() slice")
	}
	return method.Type.Out(0).Elem()
}

func snapshotDTOTypes() (clientType, unitType reflect.Type) {
	method, ok := storeReflectType.MethodByName("Snapshot")
	if !ok || method.Type.NumOut() != 1 {
		panic("service.Store must expose Snapshot()")
	}
	snapType := method.Type.Out(0)
	for snapType.Kind() == reflect.Pointer {
		snapType = snapType.Elem()
	}
	for i := 0; i < snapType.NumField(); i++ {
		f := snapType.Field(i)
		name := strings.Split(f.Tag.Get("json"), ",")[0]
		switch name {
		case "client":
			clientType = f.Type
		case "mainPlayer":
			unitType = f.Type
			for unitType.Kind() == reflect.Pointer {
				unitType = unitType.Elem()
			}
		}
	}
	if clientType == nil || unitType == nil {
		panic("service.Store snapshot DTO missing client/mainPlayer fields")
	}
	return clientType, unitType
}

type dtoSchemaReflector struct {
	components map[string]any
	building   map[reflect.Type]bool
}

func (r *dtoSchemaReflector) registerStruct(t reflect.Type) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || t == timeReflectType || t.Name() == "" {
		return
	}
	name := t.Name()
	if _, exists := r.components[name]; exists || r.building[t] {
		return
	}
	r.building[t] = true
	props, required := r.structFields(t, name)
	comp := schemaObject(componentDescription(name), props)
	if len(required) > 0 {
		comp["required"] = required
	}
	r.components[name] = comp
	delete(r.building, t)
}

func (r *dtoSchemaReflector) structFields(t reflect.Type, owner string) (map[string]any, []string) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	props := map[string]any{}
	var required []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		parts := strings.Split(tag, ",")
		name := parts[0]
		if name == "-" {
			continue
		}
		if name == "" && f.Anonymous {
			embeddedProps, embeddedReq := r.structFields(f.Type, owner)
			inserted := map[string]bool{}
			for k, v := range embeddedProps {
				if _, exists := props[k]; !exists {
					props[k] = v
					inserted[k] = true
				}
			}
			for _, reqName := range embeddedReq {
				if !inserted[reqName] {
					continue
				}
				duplicate := false
				for _, have := range required {
					if have == reqName {
						duplicate = true
						break
					}
				}
				if !duplicate {
					required = append(required, reqName)
				}
			}
			continue
		}
		if name == "" {
			name = f.Name
		}
		if _, exists := props[name]; exists {
			continue // outer field shadows embedded field per encoding/json
		}
		omitEmpty := false
		for _, opt := range parts[1:] {
			if opt == "omitempty" {
				omitEmpty = true
				break
			}
		}
		prop := r.typeSchema(f.Type)
		desc := dtoFieldDescriptions[owner+"."+name]
		if strings.TrimSpace(desc) == "" {
			desc = fmt.Sprintf("%s property of %s DTO.", name, owner)
		}
		// Shallow-copy top-level map so description does not mutate a shared map.
		merged := map[string]any{}
		for k, v := range prop {
			merged[k] = v
		}
		merged["description"] = desc
		props[name] = merged
		if !omitEmpty {
			required = append(required, name)
		}
	}
	return props, required
}

func (r *dtoSchemaReflector) typeSchema(t reflect.Type) map[string]any {
	if t.Kind() == reflect.Pointer {
		return schemaNullable(r.typeSchema(t.Elem()))
	}
	if t == timeReflectType {
		return map[string]any{"type": "string", "format": "date-time"}
	}
	switch t.Kind() {
	case reflect.Struct:
		r.registerStruct(t)
		return refSchema(t.Name())
	case reflect.Slice:
		return map[string]any{"type": "array", "items": r.typeSchema(t.Elem())}
	case reflect.Array:
		items := r.typeSchema(t.Elem())
		if t.Elem().Kind() == reflect.Uint8 {
			items["minimum"] = 0
			items["maximum"] = 255
		}
		return map[string]any{"type": "array", "minItems": t.Len(), "maxItems": t.Len(), "items": items}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": r.typeSchema(t.Elem())}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return map[string]any{"type": "integer"}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer", "minimum": 0}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	default:
		return map[string]any{"description": "Opaque JSON value."}
	}
}

func componentDescription(name string) string {
	if d, ok := dtoComponentDescriptions[name]; ok {
		return d
	}
	return fmt.Sprintf("Native %s DTO observed in read-only snapshots.", name)
}

func openAPISchemas() map[string]any {
	text := func(description string) map[string]any { return schemaProperty("string", description) }
	integer := func(description string) map[string]any { return schemaProperty("integer", description) }
	boolean := func(description string) map[string]any { return schemaProperty("boolean", description) }
	withDesc := func(s map[string]any, desc string) map[string]any {
		s["description"] = desc
		return s
	}

	schemas := map[string]any{
		"Error": schemaObject("Safe public error without local paths, handles or memory addresses.", map[string]any{
			"code":    text("Stable emitted code: forbidden_host, method_not_allowed, not_found, invalid_limit, invalid_types, invalid_type, invalid_active_only, invalid_corpses, snapshot_unavailable, sessions_unavailable, player_not_found, sse_client_limit (429 concurrent SSE cap), stream_unsupported (500 writer cannot stream), or encode_error (500 JSON encoding failure)."),
			"message": text("Short human-readable explanation safe for API consumers."),
		}),
		"ErrorResponse": schemaObject("Uniform error envelope used by non-2xx responses.", map[string]any{
			"error": withDesc(refSchema("Error"), "Structured error object with stable code and safe message."),
		}),
		"ProfileInfo": schemaObject("Sanitized identity for the latest snapshot build, or the default profile before the first snapshot. No module base address or process handle is exposed.", map[string]any{
			"schemaVersion": integer("Runtime profile schema version."),
			"kind":          text("Profile document kind, d2rradar.runtimeProfile."),
			"build":         text("Full game version used for identity validation (for example 3.4.95041)."),
			"fileVersion":   text("Required PE StringFileInfo FileVersion."),
			"processName":   text("Process executable name used for automatic attachment."),
			"moduleName":    text("Module whose base and SizeOfImage are validated."),
			"sizeOfImage":   text("Required module SizeOfImage as a hexadecimal string."),
		}),
		"SnapshotResponse": schemaObject("Latest immutable worker snapshot plus HTTP stale metadata. Filtering affects only this response.", map[string]any{
			"snapshotId": integer("Monotonically increasing local snapshot identifier."),
			"capturedAt": text("RFC3339 capture timestamp. It defines observation time; memory is not transactional."),
			"build":      text("Full game version used for this capture."),
			"client":     withDesc(refSchema("Client"), "Client-wide state (menus, hover, network counters, hotbar and key bindings) at capture time."),
			"mainPlayer": withDesc(schemaNullable(refSchema("Unit")), "Selected main player unit, or null when no main player is currently resolved. Never inferred from same-name units."),
			"units":      schemaArray("Units retained after optional response filtering. Includes inactive native records; use isMain or coordinates as appropriate.", refSchema("Unit")),
			"warnings":   schemaArray("Sanitized partial-read warnings. Empty means no recorded field/unit warning in this snapshot.", text("One sanitized warning.")),
			"stale":      boolean("True when retained after a later polling failure; stale data must not be treated as fresh."),
		}),
		"UnitsResponse": schemaObject("Deterministic one-type unit view of the latest stored snapshot.", map[string]any{
			"type":      integer("Requested native unit type."),
			"count":     integer("Total matching units after activeOnly/corpses filtering and before limit truncation."),
			"returned":  integer("Number of units in this response."),
			"limit":     integer("Effective response limit."),
			"truncated": boolean("True when count exceeds returned because of the response limit."),
			"stale":     boolean("Whether the underlying stored snapshot is stale."),
			"units":     schemaArray("Matching units sorted by UnitID, coordinates and name.", refSchema("Unit")),
		}),
		"PlayerResponse": schemaObject("Main player view from the latest stored snapshot with stale status. Returns 503 snapshot_unavailable when no snapshot exists and 404 player_not_found when no main player is selected.", map[string]any{
			"snapshotId": integer("Snapshot identifier from which mainPlayer was read."),
			"capturedAt": text("RFC3339 capture timestamp of the stored snapshot."),
			"stale":      boolean("True when the retained snapshot is stale after a polling failure."),
			"mainPlayer": withDesc(refSchema("Unit"), "Selected main player unit (non-null on HTTP 200)."),
		}),
		"PlayerStatsResponse": schemaObject("Full ordered stat records and first-value-per-name convenience map of the current main player. 503 when no snapshot; 404 when no main player.", map[string]any{
			"snapshotId": integer("Snapshot identifier from which stats were read."),
			"capturedAt": text("RFC3339 capture timestamp of the stored snapshot."),
			"stale":      boolean("True when the retained snapshot is stale after a polling failure."),
			"stats":      schemaArray("All decoded native stat records in source order, preserving duplicate IDs and layers.", refSchema("Stat")),
			"statValues": map[string]any{
				"type":                 "object",
				"description":          "Convenience map of normalized stat name to first value; stats is authoritative for layers.",
				"additionalProperties": integer("Normalized value for the named stat."),
			},
		}),
		"PlayerSkillsResponse": schemaObject("Skill map keyed by decimal native ID plus the same skills sorted numerically by ID in skillList. 503 when no snapshot; 404 when no main player.", map[string]any{
			"snapshotId": integer("Snapshot identifier from which skills were read."),
			"capturedAt": text("RFC3339 capture timestamp of the stored snapshot."),
			"stale":      boolean("True when the retained snapshot is stale after a polling failure."),
			"skills": map[string]any{
				"type":                 "object",
				"description":          "Skill map keyed by decimal native skill ID.",
				"additionalProperties": refSchema("Skill"),
			},
			"skillList": schemaArray("Skills sorted numerically by native ID for UI rendering.", refSchema("Skill")),
		}),
		"SessionsResponse": schemaObject("Immutable per-process session snapshots with build, PID, fileVersion, primary flag and full snapshot, plus worker stale metadata. Returns 503 sessions_unavailable when no sessions exist or the store has no multi-session support.", map[string]any{
			"sessions": schemaArray("Per-process session snapshots in MultiReader publication order; primary session is unchanged by /api/v1/snapshot consumers.", refSchema("SessionSnapshot")),
			"stale":    boolean("True when the worker currently marks retained data stale after a polling failure."),
		}),
	}

	reflector := &dtoSchemaReflector{components: schemas, building: map[reflect.Type]bool{}}
	clientType, unitType := snapshotDTOTypes()
	reflector.registerStruct(clientType)
	reflector.registerStruct(unitType)
	reflector.registerStruct(reflect.TypeOf(service.Status{}))
	if sessions := reflector.components["SessionsResponse"].(map[string]any); sessions != nil {
		sessions["required"] = []string{"sessions", "stale"}
	}
	sessionSnapType := sessionSnapshotDTOType()
	reflector.registerStruct(sessionSnapType)
	var snapType reflect.Type
	for i := 0; i < sessionSnapType.NumField(); i++ {
		if sessionSnapType.Field(i).Name == "Snapshot" {
			snapType = sessionSnapType.Field(i).Type
		}
	}
	if snapType == nil {
		panic("reader SessionSnapshot must expose Snapshot field")
	}
	reflector.registerStruct(snapType)

	// Health combines service.Status JSON fields with presentation fields.
	// The four worker counters are always emitted; processId is omitted when zero.
	healthProps, _ := reflector.structFields(reflect.TypeOf(service.Status{}), "Health")
	healthProps["status"] = text("ok when a fresh snapshot is attached; degraded when no fresh game data is available.")
	healthProps["build"] = text("Full game version selected from the latest snapshot; the default profile is used before the first snapshot (3.4.95041 or 3.4.95032).")
	healthProps["fileVersion"] = text("Expected PE StringFileInfo version for the selected profile (3.4.95041 or 3.4.95032).")
	healthProps["serviceVersion"] = text("Optional service build/version label supplied by the embedding application; omitted when empty.")
	healthProps["lastSuccess"] = schemaNullable(text("RFC3339 timestamp of the last successful snapshot; null before first success."))
	healthProps["lastError"] = schemaNullable(text("Sanitized non-null string while polling errors persist; null after success or when no error is recorded. Never includes local paths or raw process errors."))
	schemas["Health"] = map[string]any{
		"type":        "object",
		"description": "Daemon and polling-worker state, including worker polling/reattach diagnostics. HTTP health is independent from game attachment.",
		"properties":  healthProps,
		"required":    []string{"status", "build", "fileVersion", "attached", "lastSuccess", "lastError", "stale", "pollsTotal", "pollFailuresTotal", "reattachesTotal", "lastPollDurationMs"},
	}

	return schemas
}

var dtoComponentDescriptions = map[string]string{
	"Unit":            "Logical game unit without process addresses or pointers, flattened with display metadata, inventory, mercenary, quest, waypoint and party observations. Snapshot reads are observational, not authoritative server state.",
	"Client":          "Client-wide state associated with a snapshot, including UI menus, hover, hotbar and key bindings. It is not proof of server authority.",
	"Hover":           "Native hover record from the stored snapshot.",
	"Stat":            "One native 8-byte stat record after decoding. Multiple records may share an ID with different layers.",
	"Skill":           "One native skill entry. Charged duplicates do not hide the base skill level.",
	"StateInfo":       "Active native state ID paired with its readable profile display name.",
	"SkillRef":        "Reference to a skill bound to a mouse button (native skill ID and display name).",
	"Item":            "Observed game item with table identity, quality, location flags, stack quantity and recursively nested socketed items.",
	"CorpseInfo":      "Observed player corpse location, area, hover state and active state IDs.",
	"MercenaryInfo":   "Player mercenary summary: hired flag, equipped items and resolved mercenary unit.",
	"MercUnitInfo":    "Core identity and position fields of the resolved mercenary unit.",
	"QuestState":      "Decoded quest flag word and completion state for one quest.",
	"WaypointData":    "Waypoint unlock bitmask with ordered area IDs and readable waypoint names.",
	"RosterMember":    "Party roster member observation (name, position, area and main-player flag).",
	"KeyBinding":      "Primary and secondary key binding byte pairs [virtual-key, scan-code].",
	"HotbarSlot":      "One hotbar slot binding a skill ID and optional display name with primary/secondary hotkeys.",
	"Status":          "Observable worker status (service.Status) including attach state, timestamps and polling diagnostics.",
	"Snapshot":        "One immutable per-process point-in-time game observation (client, mainPlayer, units, warnings and capture metadata) nested inside a SessionSnapshot.",
	"SessionSnapshot": "Immutable per-process observation pairing process identity and primary selection with the full game Snapshot captured for that process.",
}

var dtoFieldDescriptions = map[string]string{
	// Unit base fields
	"Unit.unitType":   "Native type: 0 player, 1 monster, 2 object, 3 missile, 4 item, 5 entrance.",
	"Unit.txtFileNo":  "Native table/row number. Meaning depends on unitType; item row IDs require versioned mapping.",
	"Unit.unitId":     "Native UnitID; zero can appear in inactive records.",
	"Unit.mode":       "Native unit mode/state number. Interpret according to unitType and versioned tables.",
	"Unit.name":       "Player or unit name for records with a validated name; empty where unavailable.",
	"Unit.class":      "Native class value for players; zero or type-specific otherwise.",
	"Unit.x":          "Native X coordinate from the dynamic or static path layout.",
	"Unit.y":          "Native Y coordinate from the dynamic or static path layout.",
	"Unit.area":       "Current area ID for players when the pointer chain succeeds; zero for inactive or unresolved records.",
	"Unit.isCorpse":   "Corpse classification. Players require native value 1, inventory and nonzero coordinates; monsters retain native nonzero semantics.",
	"Unit.isMain":     "True only for the selected main player. Same-name player-category records are not necessarily separate real players.",
	"Unit.level":      "Normalized Level stat when available; otherwise zero.",
	"Unit.experience": "Normalized Experience stat when available; otherwise zero.",
	"Unit.life":       "Normalized current Life stat; zero if unavailable.",
	"Unit.maxLife":    "Normalized MaxLife stat; zero if unavailable.",
	"Unit.mana":       "Normalized current Mana stat; zero if unavailable.",
	"Unit.maxMana":    "Normalized MaxMana stat; zero if unavailable.",
	"Unit.stamina":    "Normalized current Stamina stat; zero if unavailable.",
	"Unit.maxStamina": "Normalized MaxStamina stat; zero if unavailable.",
	"Unit.stats":      "All decoded native stat records in source order, preserving duplicate IDs and layers.",
	"Unit.statValues": "Convenience map of the first normalized value per readable stat name. Not a sum of layers; stats is authoritative for layer-aware logic.",
	"Unit.stateMasks": "Native state bitset words. For version 3.4.95041, six u32 words represent state IDs 0..191; stateID=32*wordIndex+bit.",
	"Unit.stateIds":   "Decoded set bits from stateMasks. Empty when no native state bits are set.",
	"Unit.skills":     "Skill map keyed by decimal native ID for programmatic lookup. Values also contain id and name.",
	"Unit.skillList":  "The same deduplicated skills sorted numerically by ID for human inspection and UI rendering.",
	// UnitData embedded fields
	"Unit.areaName":      "Display name of the current area from versioned tables; omitted when empty, zero or unmapped.",
	"Unit.className":     "Display name of the player class from versioned tables; omitted for non-player or unmapped classes.",
	"Unit.modeName":      "Display name of native unit mode from versioned player/NPC/object mode tables; omitted when unmapped.",
	"Unit.stateNames":    "Map keyed by decimal native state ID string with readable state display names for active states.",
	"Unit.stateList":     "Active native states sorted by state ID, each with numeric id and display name.",
	"Unit.itemCode":      "Item table code string when unitType is 4 (item); omitted otherwise or when unresolved.",
	"Unit.itemName":      "Item display name from versioned item tables when unitType is 4; omitted when unresolved.",
	"Unit.leftSkill":     "Bound left-button skill reference (id and name) for the main player; omitted when unbound or unreadable. Nullable.",
	"Unit.rightSkill":    "Bound right-button skill reference (id and name) for the main player; omitted when unbound or unreadable. Nullable.",
	"Unit.inventory":     "Items observed in player inventory; omitted when empty or not applicable.",
	"Unit.equippedItems": "Items currently equipped on the unit; omitted when empty or not applicable.",
	"Unit.corpse":        "Corpse details when corpse data resolves; omitted otherwise. Nullable.",
	"Unit.mercenary":     "Mercenary presence flag, equipment and unit details; omitted when unobserved. Nullable.",
	"Unit.quests":        "Quest states keyed by quest name from profile quest slots; omitted when empty or unreadable.",
	"Unit.waypoints":     "Waypoint unlock bitmask plus ordered area IDs and names; omitted when unreadable. Nullable.",
	"Unit.roster":        "Party roster members observed from party list nodes; omitted when empty.",
	"Unit.mapSeed":       "Map seed value when successfully read from game structures; omitted when zero or unreadable. Nullable.",
	// Client base and ClientData embedded fields
	"Client.inGame":         "True only when a ready main player was found with nonzero UnitID, coordinates and area.",
	"Client.ping":           "Native ping in milliseconds when readable; null on read failure. Zero can be valid and does not alone prove connection state.",
	"Client.fps":            "Native frames-per-second counter when readable; null on read failure.",
	"Client.expansion":      "Raw expansion/profile byte when readable; null on read failure. This is a native value, not a boolean.",
	"Client.legacyGraphics": "True for classic graphics, false for HD graphics, null on read failure.",
	"Client.menus":          "Map of named native UI flag booleans. True means set at capture time; false means zero, closed or inactive.",
	"Client.hover":          "Native hover record (isHovered, unitType, unitId) at capture time.",
	"Client.hotbar":         "Active skill hotbar slots from the selected hotbar bank; omitted when empty or unreadable.",
	"Client.keyBindings":    "Key binding observations keyed by action name, each with key1/key2 byte pairs; omitted when unreadable.",
	// Hover / Stat / Skill
	"Hover.isHovered": "True when the native hover flag is nonzero.",
	"Hover.unitType":  "Hovered native unit type; zero when no hover is active.",
	"Hover.unitId":    "Hovered native UnitID; zero when no hover is active.",
	"Stat.id":         "Native uint16 stat ID. The selected profile names 368 IDs for version 3.4.95041.",
	"Stat.name":       "Readable lower-camel stat name from the selected profile; unknown IDs use stat_<id>.",
	"Stat.layer":      "Native uint16 layer. Its meaning depends on the stat; layer zero is commonly the base layer.",
	"Stat.raw":        "Signed raw int32 value exactly as stored by the game.",
	"Stat.value":      "Normalized signed value. Configured fixed-point stats use arithmetic right shift; other stats equal raw.",
	"Skill.id":        "Native uint16 skill ID.",
	"Skill.name":      "Human-readable build-specific skill name; unknown IDs use skill_<id>.",
	"Skill.level":     "Native skill level for ordinary/class skills.",
	"Skill.quantity":  "Native quantity field; some item or scroll pseudo-skills use it as a count.",
	"Skill.charges":   "Native charged-skill count; zero for ordinary non-charged skills.",
	// StateInfo / SkillRef
	"StateInfo.id":   "Numeric native state ID.",
	"StateInfo.name": "Display name of the state from profile tables (empty when unknown).",
	"SkillRef.id":    "Native skill ID referenced by the mouse button binding.",
	"SkillRef.name":  "Display name of the referenced skill (skill_<id> when unknown).",
	// Item
	"Item.unitId":        "Native item UnitID.",
	"Item.txtFileNo":     "Native item table row number.",
	"Item.code":          "Item table code string; omitted when unresolved.",
	"Item.name":          "Item display name; omitted when unresolved.",
	"Item.quality":       "Native item quality code (normal, magic, rare, unique, etc.).",
	"Item.flags":         "Raw native item flags bitmask.",
	"Item.ownerNpc":      "Native owner NPC index associated with the item.",
	"Item.itemLoc":       "Native item location enum value.",
	"Item.location":      "Readable item location category derived from native fields.",
	"Item.owner":         "Owner label associated with the item when available; omitted when empty.",
	"Item.page":          "Inventory or stash page index.",
	"Item.bodyLocation":  "Body/equipment slot label for equipped items; omitted when empty.",
	"Item.stackQuantity": "Stack count for stackable items; omitted when not applicable. Nullable.",
	"Item.sockets":       "Socketed child items inserted into this item; omitted when none.",
	// CorpseInfo
	"CorpseInfo.unitId":    "Native corpse unit ID.",
	"CorpseInfo.x":         "Corpse X coordinate.",
	"CorpseInfo.y":         "Corpse Y coordinate.",
	"CorpseInfo.area":      "Area ID where the corpse was observed.",
	"CorpseInfo.areaName":  "Area display name; omitted when unmapped or zero.",
	"CorpseInfo.isHovered": "True when this corpse is currently hovered.",
	"CorpseInfo.stateIds":  "Native state IDs applied to the corpse.",
	// MercenaryInfo / MercUnitInfo
	"MercenaryInfo.hasMerc":  "Whether the mercenary hired flag is set; omitted when unreadable. Nullable.",
	"MercenaryInfo.equipped": "Mercenary equipped items; omitted when empty.",
	"MercenaryInfo.unit":     "Observed mercenary unit details; omitted when no mercenary unit resolves. Nullable.",
	"MercUnitInfo.unitId":    "Native mercenary unit ID.",
	"MercUnitInfo.txtFileNo": "Native monster table row ID for the mercenary.",
	"MercUnitInfo.x":         "Mercenary X coordinate.",
	"MercUnitInfo.y":         "Mercenary Y coordinate.",
	"MercUnitInfo.area":      "Area ID where the mercenary was observed.",
	"MercUnitInfo.areaName":  "Area display name; omitted when unmapped or empty.",
	"MercUnitInfo.isCorpse":  "True when the mercenary unit is classified as a corpse.",
	// QuestState / WaypointData / RosterMember
	"QuestState.wordIndex":  "Index of the u16 quest flag word within the quest record.",
	"QuestState.flags":      "Raw u16 quest flag bitmask.",
	"QuestState.completed":  "True when the quest completed flag bit is set.",
	"WaypointData.mask":     "Raw waypoint unlock bitmask (up to 64 bits, encoded as a JSON integer).",
	"WaypointData.areaIds":  "Waypoint area IDs in canonical profile order.",
	"WaypointData.names":    "Readable waypoint names aligned with areaIds.",
	"RosterMember.name":     "Party member character name.",
	"RosterMember.playerId": "Native player ID of the party member; omitted when zero or unavailable.",
	"RosterMember.area":     "Area ID reported for the party member.",
	"RosterMember.areaName": "Area display name; omitted when unmapped or empty.",
	"RosterMember.x":        "Party member X coordinate.",
	"RosterMember.y":        "Party member Y coordinate.",
	"RosterMember.isMain":   "True when this roster entry represents the local main player.",
	// KeyBinding / HotbarSlot
	"KeyBinding.key1":      "Primary key binding encoded as a two-element array [virtual-key, scan-code] of bytes.",
	"KeyBinding.key2":      "Secondary key binding encoded as a two-element array [virtual-key, scan-code] of bytes.",
	"HotbarSlot.slot":      "Zero-based hotbar slot index.",
	"HotbarSlot.skillId":   "Bound native skill ID (signed 32-bit integer).",
	"HotbarSlot.skillName": "Display name of the bound skill; omitted when empty or unmapped.",
	"HotbarSlot.key1":      "Primary hotkey encoded as a two-element array [virtual-key, scan-code].",
	"HotbarSlot.key2":      "Secondary hotkey encoded as a two-element array [virtual-key, scan-code].",
	// Health / service.Status fields
	"Health.attached":             "True when the latest polling cycle successfully read game data.",
	"Health.lastSuccess":          "RFC3339 timestamp of the last successful snapshot; null before first success.",
	"Health.lastError":            "Sanitized last polling error state; null after success.",
	"Health.lastErrorCode":        "Stable machine-readable worker error code (for example process_not_found, unsupported_version, module_identity_mismatch, core_read_failed, no_main_player); omitted when empty.",
	"Status.lastErrorCode":        "Stable machine-readable worker error code or no_main_player on a fresh lobby snapshot; omitted when empty.",
	"SessionSnapshot.processId":   "OS process ID of the D2R client process observed for this session.",
	"SessionSnapshot.build":       "Full game build string selected for this session's profile.",
	"SessionSnapshot.fileVersion": "PE StringFileInfo FileVersion of the session executable/profile.",
	"SessionSnapshot.primary":     "True when this session is the primary session returned by /api/v1/snapshot.",
	"SessionSnapshot.snapshot":    "Latest full Snapshot captured for this specific process; mainPlayer may be null while in lobby.",
	"Snapshot.snapshotId":         "Monotonically increasing local snapshot identifier within this session.",
	"Snapshot.capturedAt":         "RFC3339 capture timestamp; observation time of a non-transactional memory read.",
	"Snapshot.build":              "Full game version used for this capture.",
	"Snapshot.client":             "Client-wide state (menus, hover, network counters, hotbar and key bindings) at capture time.",
	"Snapshot.mainPlayer":         "Selected main player unit, or null when in lobby or unresolved.",
	"Snapshot.units":              "Captured game units up to the worker capture limit.",
	"Snapshot.warnings":           "Sanitized partial-read warnings recorded during capture; empty array when none.",
	"Health.stale":                "True when no fresh data is available. A retained snapshot remains explicitly stale after a later failure.",
	"Health.processId":            "Current target D2R process ID; omitted when zero or unattached.",
	"Health.pollsTotal":           "Total completed polling cycles executed by the background worker; always present.",
	"Health.pollFailuresTotal":    "Total failed polling cycles recorded by the background worker; always present.",
	"Health.reattachesTotal":      "Total automatic reattachment cycles performed by the background worker; always present.",
	"Health.lastPollDurationMs":   "Duration in milliseconds of the most recent polling cycle; always present.",
	// Status (service.Status) fields
	"Status.attached":           "True when the latest polling cycle successfully read game data.",
	"Status.lastSuccess":        "RFC3339 timestamp of the last successful snapshot; null before first success.",
	"Status.lastError":          "Sanitized last polling error message in worker status (empty string when none); /health maps it to a string or null.",
	"Status.stale":              "True when no fresh data is available; retained snapshots are marked stale.",
	"Status.processId":          "Configured or attached target process ID; omitted when zero due to omitempty.",
	"Status.pollsTotal":         "Total polling cycles executed by the background worker.",
	"Status.pollFailuresTotal":  "Total failed polling cycles recorded by the background worker.",
	"Status.reattachesTotal":    "Total automatic reattachment cycles performed by the background worker.",
	"Status.lastPollDurationMs": "Duration in milliseconds of the most recent polling cycle.",
}
