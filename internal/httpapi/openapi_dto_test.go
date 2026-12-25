package httpapi

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"d2rradar/internal/reader"
	"d2rradar/internal/service"
)

func TestRuntimeDTOKeysMatchOpenAPIProperties(t *testing.T) {
	srv := newTestServer(t, &fakeStore{st: service.Status{Attached: true}, snap: playerSampleSnapshot()})
	schemas := openAPIDoc()["components"].(map[string]any)["schemas"].(map[string]any)
	cases := []struct{ path, schema string }{
		{"/api/v1/player", "PlayerResponse"},
		{"/api/v1/player/stats", "PlayerStatsResponse"},
		{"/api/v1/player/skills", "PlayerSkillsResponse"},
		{"/api/v1/snapshot", "SnapshotResponse"},
		{"/api/v1/units?type=0", "UnitsResponse"},
	}
	for _, tc := range cases {
		rec := doReq(srv, "GET", tc.path, "127.0.0.1:8765")
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s JSON: %v", tc.path, err)
		}
		props := schemas[tc.schema].(map[string]any)["properties"].(map[string]any)
		for k := range body {
			if _, ok := props[k]; !ok {
				t.Errorf("%s body key %q not documented in %s", tc.path, k, tc.schema)
			}
		}
		for k := range props {
			if _, ok := body[k]; !ok {
				t.Errorf("%s documented property %q absent from runtime body", tc.schema, k)
			}
		}
	}
}

func richDTOSnapshot() *reader.Snapshot {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	fps, ping, exp := 120, 30, uint8(1)
	legacy := false
	u8 := uint8(4)
	hasMerc := true
	seed := uint32(98765)
	return &reader.Snapshot{
		SnapshotID: 77,
		CapturedAt: now,
		Build:      "3.4.95041",
		Client: reader.Client{
			InGame: true, Ping: &ping, FPS: &fps, Expansion: &exp, LegacyGraphics: &legacy,
			Menus: map[string]bool{"inventory": true},
			ClientData: reader.ClientData{
				Hotbar:      []reader.HotbarSlot{{Slot: 0, SkillID: 20, SkillName: "Blessed Hammer", Key1: [2]byte{112, 0}, Key2: [2]byte{113, 0}}},
				KeyBindings: map[string]reader.KeyBinding{"Inventory": {Key1: [2]byte{105, 0}, Key2: [2]byte{0, 0}}},
			},
		},
		MainPlayer: &reader.Unit{
			UnitType: 0, TxtFileNo: 1, UnitID: 42, Mode: 5, Name: "Hero", Class: 4,
			X: 100, Y: 200, Area: 1, Level: 80, Experience: 123456, Life: 500, MaxLife: 600,
			Mana: 300, MaxMana: 350, Stamina: 250, MaxStamina: 260,
			Stats:      []reader.Stat{{ID: 7, Name: "level", Value: 80}},
			StatValues: map[string]int32{"level": 80},
			StateMasks: []uint32{4}, StateIDs: []uint16{2},
			Skills:    map[uint16]reader.Skill{1: {ID: 1, Name: "bash", Level: 5}},
			SkillList: []reader.Skill{{ID: 1, Name: "bash", Level: 5}},
			UnitData: reader.UnitData{
				AreaName: "Rogue Encampment", ClassName: "Paladin", ModeName: "Stand",
				StateNames: map[uint16]string{2: "Poison"}, StateList: []reader.StateInfo{{ID: 2, Name: "Poison"}},
				ItemCode: "hax", ItemName: "Runeword",
				LeftSkill:  &reader.SkillRef{ID: 20, Name: "Blessed Hammer"},
				RightSkill: &reader.SkillRef{ID: 21, Name: "Teleport"},
				Inventory: []reader.Item{{
					UnitID: 900, TxtFileNo: 77, Code: "ring", Name: "Ring", Quality: 4, Flags: 1,
					OwnerNPC: 0, ItemLoc: 0, Location: "inventory", Owner: "Hero", Page: 1,
					StackQuantity: &u8,
					Sockets:       []reader.Item{{UnitID: 901, TxtFileNo: 100, Quality: 2}},
				}},
				EquippedItems: []reader.Item{{UnitID: 902, TxtFileNo: 50, Quality: 7, Location: "equipped"}},
				Corpse:        &reader.CorpseInfo{UnitID: 43, X: 101, Y: 201, Area: 1, AreaName: "Blood Moor", IsHovered: true, StateIDs: []uint16{1}},
				Mercenary: &reader.MercenaryInfo{
					HasMerc: &hasMerc,
					Equipped: []reader.Item{
						{UnitID: 903, TxtFileNo: 51, Quality: 3, Location: "merc"},
					},
					Unit: &reader.MercUnitInfo{UnitID: 55, TxtFileNo: 271, X: 102, Y: 202, Area: 1, AreaName: "Blood Moor", IsCorpse: false},
				},
				Quests:    map[string]reader.QuestState{"q1": {WordIndex: 0, Flags: 3, Completed: true}},
				Waypoints: &reader.WaypointData{Mask: 3, AreaIDs: []uint32{1, 2}, Names: []string{"Rogue Encampment"}},
				Roster:    []reader.RosterMember{{Name: "PartyMate", PlayerID: 2, Area: 1, AreaName: "Blood Moor", X: 99, Y: 199, IsMain: false}},
				MapSeed:   &seed,
			},
		},
		Units:    []reader.Unit{},
		Warnings: []string{},
	}
}

func TestOpenAPIDTOReflectionCoversEmbeddedAndNestedTypes(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	snap := richDTOSnapshot()
	snap.Client.Ping = nil // runtime null on pointer without omitempty
	srv := newTestServer(t, &fakeStore{
		st: service.Status{
			Attached: true, LastSuccess: &now, ProcessID: 4321, PollsTotal: 10,
			PollFailuresTotal: 2, ReattachesTotal: 1, LastPollDurationMs: 17,
		},
		snap: snap,
	})
	doc := openAPIDoc()
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)

	// Validate live JSON payloads recursively against schemas (types, required, refs, items, maps, nullability).
	for _, tc := range []struct{ path, schema string }{
		{"/api/v1/snapshot", "SnapshotResponse"},
		{"/api/v1/player", "PlayerResponse"},
		{"/api/v1/player/stats", "PlayerStatsResponse"},
		{"/api/v1/player/skills", "PlayerSkillsResponse"},
		{"/health", "Health"},
	} {
		rec := doReq(srv, "GET", tc.path, "127.0.0.1:8765")
		if rec.Code != 200 {
			t.Fatalf("%s status = %d, body=%s", tc.path, rec.Code, rec.Body.String())
		}
		var body any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s JSON: %v", tc.path, err)
		}
		assertValueMatchesSchema(t, schemas, schemas[tc.schema].(map[string]any), body, tc.schema)
	}

	// Error envelopes emitted by player endpoints and SSE limit must match ErrorResponse.
	noPlayerSrv := newTestServer(t, &fakeStore{st: service.Status{Attached: true}, snap: &reader.Snapshot{SnapshotID: 78}})
	for _, ep := range []string{"/api/v1/player", "/api/v1/player/stats", "/api/v1/player/skills"} {
		rec := doReq(noPlayerSrv, "GET", ep, "127.0.0.1:8765")
		if rec.Code != 404 {
			t.Fatalf("%s (no main player) status = %d, want 404", ep, rec.Code)
		}
		var body any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s error JSON: %v", ep, err)
		}
		assertValueMatchesSchema(t, schemas, schemas["ErrorResponse"].(map[string]any), body, "ErrorResponse")
	}

	healthProps := schemas["Health"].(map[string]any)["properties"].(map[string]any)
	for _, k := range []string{"processId", "pollsTotal", "pollFailuresTotal", "reattachesTotal", "lastPollDurationMs", "lastSuccess", "lastError"} {
		if _, ok := healthProps[k]; !ok {
			t.Errorf("Health schema missing diagnostics field %s", k)
		}
	}

	unitProps := schemas["Unit"].(map[string]any)["properties"].(map[string]any)
	for _, k := range []string{
		"areaName", "className", "modeName", "stateNames", "stateList", "itemCode", "itemName",
		"leftSkill", "rightSkill", "inventory", "equippedItems", "corpse", "mercenary",
		"quests", "waypoints", "roster", "mapSeed",
	} {
		if _, ok := unitProps[k]; !ok {
			t.Errorf("Unit missing embedded UnitData field %q", k)
		}
	}
	clientProps := schemas["Client"].(map[string]any)["properties"].(map[string]any)
	for _, k := range []string{"hotbar", "keyBindings"} {
		if _, ok := clientProps[k]; !ok {
			t.Errorf("Client missing embedded ClientData field %q", k)
		}
	}

	// Component references and collection item schemas.
	refs := []struct{ name, prop, wantRef string }{
		{"Unit", "inventory", "#/components/schemas/Item"},
		{"Unit", "equippedItems", "#/components/schemas/Item"},
		{"Unit", "roster", "#/components/schemas/RosterMember"},
		{"Client", "hotbar", "#/components/schemas/HotbarSlot"},
	}
	for _, r := range refs {
		p := unitProps[r.prop]
		if r.name == "Client" {
			p = clientProps[r.prop]
		}
		items := p.(map[string]any)["items"].(map[string]any)
		if items["$ref"] != r.wantRef {
			t.Errorf("%s.%s items $ref = %v, want %s", r.name, r.prop, items["$ref"], r.wantRef)
		}
	}
	for _, r := range [][3]string{
		{"Unit", "corpse", "CorpseInfo"}, {"Unit", "mercenary", "MercenaryInfo"},
		{"Unit", "waypoints", "WaypointData"}, {"Unit", "leftSkill", "SkillRef"},
		{"Unit", "rightSkill", "SkillRef"},
	} {
		if got := unitProps[r[1]].(map[string]any)["$ref"]; got != "#/components/schemas/"+r[2] {
			t.Errorf("Unit.%s $ref = %v, want %s", r[1], got, r[2])
		}
	}
	questsAP := unitProps["quests"].(map[string]any)["additionalProperties"].(map[string]any)
	if questsAP["$ref"] != "#/components/schemas/QuestState" {
		t.Errorf("Unit.quests additionalProperties ref = %v", questsAP["$ref"])
	}
	kbAP := clientProps["keyBindings"].(map[string]any)["additionalProperties"].(map[string]any)
	if kbAP["$ref"] != "#/components/schemas/KeyBinding" {
		t.Errorf("Client.keyBindings additionalProperties ref = %v", kbAP["$ref"])
	}
	itemProps := schemas["Item"].(map[string]any)["properties"].(map[string]any)
	socketItems := itemProps["sockets"].(map[string]any)["items"].(map[string]any)
	if socketItems["$ref"] != "#/components/schemas/Item" {
		t.Errorf("Item.sockets items must ref Item, got %v", socketItems["$ref"])
	}
	for _, comp := range []string{"StateInfo", "SkillRef", "CorpseInfo", "MercenaryInfo", "MercUnitInfo", "QuestState", "WaypointData", "RosterMember", "KeyBinding", "HotbarSlot"} {
		if _, ok := schemas[comp]; !ok {
			t.Errorf("missing component schema %s", comp)
		}
	}

	// Types and nullable/optional semantics.
	for _, ptrProp := range []string{"ping", "fps", "expansion", "legacyGraphics"} {
		if clientProps[ptrProp].(map[string]any)["nullable"] != true {
			t.Errorf("Client.%s pointer must be nullable", ptrProp)
		}
	}
	for _, ptrProp := range []string{"leftSkill", "rightSkill", "corpse", "mercenary", "waypoints", "mapSeed"} {
		if unitProps[ptrProp].(map[string]any)["nullable"] != true {
			t.Errorf("Unit.%s pointer must be nullable", ptrProp)
		}
	}
	if itemProps["stackQuantity"].(map[string]any)["nullable"] != true || itemProps["stackQuantity"].(map[string]any)["type"] != "integer" {
		t.Errorf("Item.stackQuantity must be nullable integer: %v", itemProps["stackQuantity"])
	}
	k1 := schemas["KeyBinding"].(map[string]any)["properties"].(map[string]any)["key1"].(map[string]any)
	if k1["type"] != "array" || k1["minItems"] != 2 || k1["maxItems"] != 2 || k1["items"].(map[string]any)["type"] != "integer" {
		t.Errorf("key1 [2]byte schema wrong: %v", k1)
	}
	healthProps = schemas["Health"].(map[string]any)["properties"].(map[string]any)
	for _, k := range []string{"pollsTotal", "pollFailuresTotal", "reattachesTotal"} {
		if healthProps[k].(map[string]any)["type"] != "integer" {
			t.Errorf("Health.%s must be integer", k)
		}
	}
	if healthProps["lastError"].(map[string]any)["nullable"] != true || healthProps["processId"].(map[string]any)["type"] != "integer" {
		t.Errorf("Health lastError/processId schema wrong: %v / %v", healthProps["lastError"], healthProps["processId"])
	}

	// Required reflects omitempty.
	assertRequired := func(comp string, required []string, wantPresent []string, wantAbsent []string) {
		t.Helper()
		set := map[string]bool{}
		for _, r := range required {
			set[r] = true
		}
		for _, k := range wantPresent {
			if !set[k] {
				t.Errorf("%s required missing %q", comp, k)
			}
		}
		for _, k := range wantAbsent {
			if set[k] {
				t.Errorf("%s omitempty/optional field %q must not be required", comp, k)
			}
		}
	}
	assertRequired("Unit", schemaRequiredStrings(schemas, "Unit"), []string{"unitId", "stateNames", "stateList"}, []string{"areaName", "leftSkill", "inventory", "corpse", "mapSeed"})
	assertRequired("Client", schemaRequiredStrings(schemas, "Client"), []string{"inGame", "ping", "hover"}, []string{"hotbar", "keyBindings"})
	assertRequired("Item", schemaRequiredStrings(schemas, "Item"), []string{"unitId", "quality", "page"}, []string{"code", "owner", "stackQuantity", "sockets"})
	assertRequired("Health", schemaRequiredStrings(schemas, "Health"), []string{"status", "attached", "lastError", "pollsTotal", "pollFailuresTotal", "reattachesTotal", "lastPollDurationMs"}, []string{"processId", "serviceVersion"})

	// Reflective sanity: every non-omitempty JSON tag of Unit/Client is required; Health covers all Status fields.
	for _, pair := range []struct {
		comp string
		typ  reflect.Type
	}{{"Client", reflect.TypeOf(reader.Client{})}, {"Unit", reflect.TypeOf(reader.Unit{})}} {
		expected := expectedJSONFields(pair.typ)
		set := map[string]bool{}
		for _, r := range schemaRequiredStrings(schemas, pair.comp) {
			set[r] = true
		}
		for name, opt := range expected {
			if !opt.omitEmpty && !set[name] {
				t.Errorf("%s non-omitempty field %s not required", pair.comp, name)
			}
			if opt.omitEmpty && set[name] {
				t.Errorf("%s omitempty field %s marked required", pair.comp, name)
			}
		}
	}
}

type jsonFieldOpts struct{ omitEmpty bool }

func expectedJSONFields(t reflect.Type) map[string]jsonFieldOpts {
	out := map[string]jsonFieldOpts{}
	var walk func(reflect.Type)
	walk = func(cur reflect.Type) {
		for cur.Kind() == reflect.Pointer {
			cur = cur.Elem()
		}
		for i := 0; i < cur.NumField(); i++ {
			f := cur.Field(i)
			tag := f.Tag.Get("json")
			parts := strings.Split(tag, ",")
			name := parts[0]
			if name == "-" {
				continue
			}
			omit := false
			for _, o := range parts[1:] {
				if o == "omitempty" {
					omit = true
				}
			}
			if name == "" && f.Anonymous {
				walk(f.Type)
				continue
			}
			if name == "" {
				name = f.Name
			}
			out[name] = jsonFieldOpts{omitEmpty: omit}
		}
	}
	walk(t)
	return out
}

func schemaRequiredStrings(schemas map[string]any, name string) []string {
	raw, ok := schemas[name].(map[string]any)["required"].([]string)
	if ok {
		return raw
	}
	// openAPIDoc serializes through maps in-process; tolerate []any as well.
	if anyRaw, ok := schemas[name].(map[string]any)["required"].([]any); ok {
		var out []string
		for _, v := range anyRaw {
			out = append(out, v.(string))
		}
		return out
	}
	return nil
}

func assertValueMatchesSchema(t *testing.T, schemas map[string]any, schema map[string]any, value any, path string) {
	t.Helper()
	if value == nil {
		if schema["nullable"] == true {
			return
		}
		t.Errorf("%s is null but schema is not nullable (%v)", path, schema["type"])
		return
	}
	if ref, ok := schema["$ref"].(string); ok {
		name := strings.TrimPrefix(ref, "#/components/schemas/")
		target, ok := schemas[name].(map[string]any)
		if !ok {
			t.Fatalf("%s unresolved $ref %s", path, ref)
		}
		assertValueMatchesSchema(t, schemas, target, value, path+"->"+name)
		return
	}
	switch typ, _ := schema["type"].(string); typ {
	case "object":
		obj, ok := value.(map[string]any)
		if !ok {
			t.Errorf("%s expected object, got %T", path, value)
			return
		}
		for _, req := range schemaRequiredStrings(map[string]any{"x": schema}, "x") {
			if _, exists := obj[req]; !exists {
				t.Errorf("%s missing required property %q", path, req)
			}
		}
		props, _ := schema["properties"].(map[string]any)
		addProps, _ := schema["additionalProperties"].(map[string]any)
		for k, v := range obj {
			if p, ok := props[k].(map[string]any); ok {
				assertValueMatchesSchema(t, schemas, p, v, path+"."+k)
			} else if addProps != nil {
				assertValueMatchesSchema(t, schemas, addProps, v, path+"{"+k+"}")
			} else {
				t.Errorf("%s undocumented property %q", path, k)
			}
		}
	case "array":
		arr, ok := value.([]any)
		if !ok {
			t.Errorf("%s expected array, got %T", path, value)
			return
		}
		if minV, ok := schema["minItems"].(int); ok && len(arr) < minV {
			t.Errorf("%s len %d < minItems %d", path, len(arr), minV)
		}
		if maxV, ok := schema["maxItems"].(int); ok && len(arr) > maxV {
			t.Errorf("%s len %d > maxItems %d", path, len(arr), maxV)
		}
		itemSchema, _ := schema["items"].(map[string]any)
		for _, v := range arr {
			assertValueMatchesSchema(t, schemas, itemSchema, v, path+"[]")
		}
	case "string":
		if _, ok := value.(string); !ok {
			t.Errorf("%s expected string, got %T (%v)", path, value, value)
		}
	case "integer":
		f, ok := value.(float64)
		if !ok || math.Trunc(f) != f {
			t.Errorf("%s expected integer, got %T (%v)", path, value, value)
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			t.Errorf("%s expected boolean, got %T", path, value)
		}
	default:
		t.Errorf("%s schema has unsupported/missing type %q", path, typ)
	}
}
