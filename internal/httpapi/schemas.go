package httpapi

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

func openAPISchemas() map[string]any {
	text := func(description string) map[string]any { return schemaProperty("string", description) }
	integer := func(description string) map[string]any { return schemaProperty("integer", description) }
	boolean := func(description string) map[string]any { return schemaProperty("boolean", description) }
	return map[string]any{
		"Error": schemaObject("Safe public error without local paths, handles or memory addresses.", map[string]any{
			"code":    text("Stable emitted code: forbidden_host, method_not_allowed, not_found, invalid_limit, invalid_types, invalid_type, invalid_active_only, invalid_corpses, snapshot_unavailable, or player_not_found."),
			"message": text("Short human-readable explanation safe for API consumers."),
		}),
		"ErrorResponse": schemaObject("Uniform error envelope used by non-2xx responses.", map[string]any{
			"error": refSchema("Error"),
		}),
		"Health": schemaObject("Daemon and polling-worker state. HTTP health is independent from game attachment.", map[string]any{
			"status":         text("ok when a fresh snapshot is attached; degraded when no fresh game data is available."),
			"build":          integer("Numeric build from the selected runtime profile, currently 95041."),
			"fileVersion":    text("Expected PE StringFileInfo version, currently 3.4.95041."),
			"attached":       boolean("True when the latest polling cycle successfully read game data."),
			"lastSuccess":    schemaNullable(text("RFC3339 timestamp of the last successful snapshot; null before first success.")),
			"lastError":      schemaNullable(text("Generic sanitized last polling error; null after success. Never includes local paths or raw process errors.")),
			"stale":          boolean("True when no fresh data is available. A retained snapshot remains explicitly stale after a later failure."),
			"serviceVersion": text("Optional service build/version label supplied by the embedding application; omitted when empty."),
		}),
		"ProfileInfo": schemaObject("Sanitized active profile identity. No module base address or process handle is exposed.", map[string]any{
			"schemaVersion": integer("Runtime profile schema version."),
			"kind":          text("Profile document kind, d2rradar.runtimeProfile."),
			"build":         integer("Numeric game build used for identity validation."),
			"fileVersion":   text("Required PE StringFileInfo FileVersion."),
			"processName":   text("Process executable name used for automatic attachment."),
			"moduleName":    text("Module whose base and SizeOfImage are validated."),
			"sizeOfImage":   text("Required module SizeOfImage as a hexadecimal string."),
		}),
		"Hover": schemaObject("Native hover record from the stored snapshot.", map[string]any{
			"isHovered": boolean("True when the native hover flag is nonzero."),
			"unitType":  integer("Hovered native unit type; zero when no hover is active."),
			"unitId":    integer("Hovered native UnitID; zero when no hover is active."),
		}),
		"Client": schemaObject("Client-wide state associated with a snapshot. It is not proof of server authority.", map[string]any{
			"inGame":         boolean("True only when a ready main player was found with nonzero UnitID, coordinates and area."),
			"ping":           schemaNullable(integer("Native ping in milliseconds when readable; null on read failure. Zero can be valid and does not alone prove connection state.")),
			"fps":            schemaNullable(integer("Native frames-per-second counter when readable; null on read failure.")),
			"expansion":      schemaNullable(integer("Raw expansion/profile byte when readable; null on read failure. This is a native value, not a boolean.")),
			"legacyGraphics": schemaNullable(boolean("True for classic graphics, false for HD graphics, null on read failure.")),
			"menus": schemaObject("Named native UI bytes converted to booleans. True means set at capture time; false means zero, closed or inactive.", map[string]any{
				"additionalProperties": boolean("State of the named UI flag."),
			}),
			"hover": refSchema("Hover"),
		}),
		"Stat": schemaObject("One native 8-byte stat record after decoding. Multiple records may share an ID with different layers.", map[string]any{
			"id":    integer("Native uint16 stat ID. The build profile names 368 IDs for 95041."),
			"name":  text("Readable lower-camel stat name from the selected profile; unknown IDs use stat_<id>."),
			"layer": integer("Native uint16 layer. Its meaning depends on the stat; layer zero is commonly the base layer."),
			"raw":   integer("Signed raw int32 value exactly as stored by the game."),
			"value": integer("Normalized signed value. Configured fixed-point stats use arithmetic right shift; other stats equal raw."),
		}),
		"Skill": schemaObject("One native skill entry. Charged duplicates do not hide the base skill level.", map[string]any{
			"id":       integer("Native uint16 skill ID."),
			"name":     text("Human-readable build-specific skill name; unknown IDs use skill_<id>."),
			"level":    integer("Native skill level for ordinary/class skills."),
			"quantity": integer("Native quantity field; some item or scroll pseudo-skills use it as a count."),
			"charges":  integer("Native charged-skill count; zero for ordinary non-charged skills."),
		}),
		"Unit": schemaObject("Logical game unit without process addresses or pointers. Snapshot reads are observational, not authoritative server state.", map[string]any{
			"unitType":   integer("Native type: 0 player, 1 monster, 2 object, 3 missile, 4 item, 5 entrance."),
			"txtFileNo":  integer("Native table/row number. Meaning depends on unitType; item row IDs require versioned mapping."),
			"unitId":     integer("Native UnitID; zero can appear in inactive records."),
			"mode":       integer("Native unit mode/state number. Interpret according to unitType and versioned tables."),
			"name":       text("Player name for player-type records; empty where no validated name table is available."),
			"class":      integer("Native class value for players; zero or type-specific otherwise."),
			"x":          integer("Native X coordinate from the dynamic or static path layout."),
			"y":          integer("Native Y coordinate from the dynamic or static path layout."),
			"area":       integer("Current area ID for players when the pointer chain succeeds; zero for inactive or unresolved records."),
			"isCorpse":   boolean("Corpse classification. Players require native value 1, inventory and nonzero coordinates; monsters retain native nonzero semantics."),
			"isMain":     boolean("True only for the selected main player. Same-name player-category records are not necessarily separate real players."),
			"level":      integer("Normalized Level stat when available; otherwise zero."),
			"experience": integer("Normalized Experience stat when available; otherwise zero."),
			"life":       integer("Normalized current Life stat; zero if unavailable."),
			"maxLife":    integer("Normalized MaxLife stat; zero if unavailable."),
			"mana":       integer("Normalized current Mana stat; zero if unavailable."),
			"maxMana":    integer("Normalized MaxMana stat; zero if unavailable."),
			"stamina":    integer("Normalized current Stamina stat; zero if unavailable."),
			"maxStamina": integer("Normalized MaxStamina stat; zero if unavailable."),
			"stats":      schemaArray("All decoded native stat records in source order, preserving duplicate IDs and layers.", refSchema("Stat")),
			"statValues": schemaObject("Convenience map of the first normalized value per stat ID. It is not a sum of layers; stats is authoritative for layer-aware logic.", map[string]any{
				"additionalProperties": integer("Normalized value for the readable stat name."),
			}),
			"stateMasks": schemaArray("Native state bitset words. For 95041, six u32 words represent state IDs 0..191; stateID=32*wordIndex+bit.", integer("One native u32 state-mask word.")),
			"stateIds":   schemaArray("Decoded set bits from stateMasks. Empty when no native state bits are set.", integer("Numeric native state ID.")),
			"skills": schemaObject("Skill map keyed by decimal native ID for programmatic lookup. Values also contain id and name.", map[string]any{
				"additionalProperties": refSchema("Skill"),
			}),
			"skillList": schemaArray("The same deduplicated skills sorted numerically by ID for human inspection and UI rendering.", refSchema("Skill")),
		}),
		"SnapshotResponse": schemaObject("Latest immutable worker snapshot plus HTTP stale metadata. Filtering affects only this response.", map[string]any{
			"snapshotId": integer("Monotonically increasing local snapshot identifier."),
			"capturedAt": text("RFC3339 capture timestamp. It defines observation time; memory is not transactional."),
			"build":      integer("Game build used for this capture."),
			"client":     refSchema("Client"),
			"mainPlayer": schemaNullable(refSchema("Unit")),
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
			"mainPlayer": refSchema("Unit"),
		}),
		"PlayerStatsResponse": schemaObject("Full ordered stat records and first-value-per-name convenience map of the current main player. 503 when no snapshot; 404 when no main player.", map[string]any{
			"snapshotId": integer("Snapshot identifier from which stats were read."),
			"capturedAt": text("RFC3339 capture timestamp of the stored snapshot."),
			"stale":      boolean("True when the retained snapshot is stale after a polling failure."),
			"stats":      schemaArray("All decoded native stat records in source order, preserving duplicate IDs and layers.", refSchema("Stat")),
			"statValues": schemaObject("Convenience map of normalized stat name to first value; stats is authoritative for layers.", map[string]any{
				"additionalProperties": integer("Normalized value for the named stat."),
			}),
		}),
		"PlayerSkillsResponse": schemaObject("Skill map keyed by decimal native ID plus the same skills sorted numerically by ID in skillList. 503 when no snapshot; 404 when no main player.", map[string]any{
			"snapshotId": integer("Snapshot identifier from which skills were read."),
			"capturedAt": text("RFC3339 capture timestamp of the stored snapshot."),
			"stale":      boolean("True when the retained snapshot is stale after a polling failure."),
			"skills": schemaObject("Skill map keyed by decimal native skill ID.", map[string]any{
				"additionalProperties": refSchema("Skill"),
			}),
			"skillList": schemaArray("Skills sorted numerically by native ID for UI rendering.", refSchema("Skill")),
		}),
	}
}
