package d2rradar

import (
	"reflect"
	"strings"
	"testing"

	"d2rradar/internal/httpapi"
	"d2rradar/internal/reader"
	"d2rradar/internal/service"
)

func TestOpenAPIContractsCoverReaderDTOs(t *testing.T) {
	document := httpapi.OpenAPIDocument()
	components := document["components"].(map[string]any)
	schemas := components["schemas"].(map[string]any)
	cases := []struct {
		schema string
		typeOf reflect.Type
	}{
		{"SnapshotResponse", reflect.TypeOf(reader.Snapshot{})},
		{"Client", reflect.TypeOf(reader.Client{})},
		{"Hover", reflect.TypeOf(reader.Hover{})},
		{"Unit", reflect.TypeOf(reader.Unit{})},
		{"Stat", reflect.TypeOf(reader.Stat{})},
		{"Skill", reflect.TypeOf(reader.Skill{})},
		{"StateInfo", reflect.TypeOf(reader.StateInfo{})},
		{"SkillRef", reflect.TypeOf(reader.SkillRef{})},
		{"Item", reflect.TypeOf(reader.Item{})},
		{"CorpseInfo", reflect.TypeOf(reader.CorpseInfo{})},
		{"MercenaryInfo", reflect.TypeOf(reader.MercenaryInfo{})},
		{"MercUnitInfo", reflect.TypeOf(reader.MercUnitInfo{})},
		{"QuestState", reflect.TypeOf(reader.QuestState{})},
		{"WaypointData", reflect.TypeOf(reader.WaypointData{})},
		{"RosterMember", reflect.TypeOf(reader.RosterMember{})},
		{"KeyBinding", reflect.TypeOf(reader.KeyBinding{})},
		{"HotbarSlot", reflect.TypeOf(reader.HotbarSlot{})},
		{"SessionSnapshot", reflect.TypeOf(reader.SessionSnapshot{})},
		{"Status", reflect.TypeOf(service.Status{})},
	}
	for _, tc := range cases {
		t.Run(tc.schema, func(t *testing.T) {
			schema, ok := schemas[tc.schema].(map[string]any)
			if !ok {
				t.Fatalf("missing component schema %s", tc.schema)
			}
			properties := schema["properties"].(map[string]any)
			for name := range flattenDTOFields(tc.typeOf) {
				property, ok := properties[name].(map[string]any)
				if !ok {
					t.Errorf("Go field %s is missing from OpenAPI", name)
					continue
				}
				if description, _ := property["description"].(string); strings.TrimSpace(description) == "" {
					t.Errorf("Go field %s has no OpenAPI description", name)
				}
			}
		})
	}

	healthProps := schemas["Health"].(map[string]any)["properties"].(map[string]any)
	for name := range flattenDTOFields(reflect.TypeOf(service.Status{})) {
		p, ok := healthProps[name].(map[string]any)
		if !ok {
			t.Errorf("Health missing service.Status field %s", name)
			continue
		}
		if desc, _ := p["description"].(string); strings.TrimSpace(desc) == "" {
			t.Errorf("Health.%s missing description", name)
		}
	}
}

func flattenDTOFields(t reflect.Type) map[string]reflect.StructField {
	out := map[string]reflect.StructField{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name := strings.Split(f.Tag.Get("json"), ",")[0]
		if name == "-" {
			continue
		}
		if name == "" && f.Anonymous {
			ft := f.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			for k, v := range flattenDTOFields(ft) {
				out[k] = v
			}
			continue
		}
		if name == "" {
			name = f.Name
		}
		out[name] = f
	}
	return out
}

func TestOpenAPISchemasHaveDescriptionsAndRouteReferences(t *testing.T) {
	document := httpapi.OpenAPIDocument()
	schemas := document["components"].(map[string]any)["schemas"].(map[string]any)
	for name, raw := range schemas {
		schema := raw.(map[string]any)
		if description, _ := schema["description"].(string); strings.TrimSpace(description) == "" {
			t.Errorf("schema %s has no description", name)
		}
		properties, _ := schema["properties"].(map[string]any)
		for propertyName, rawProperty := range properties {
			property := rawProperty.(map[string]any)
			if property["$ref"] == nil {
				if description, _ := property["description"].(string); strings.TrimSpace(description) == "" {
					t.Errorf("%s.%s has no description", name, propertyName)
				}
			}
		}
	}
	paths := document["paths"].(map[string]any)
	for path, raw := range paths {
		operations := raw.(map[string]any)
		get := operations["get"].(map[string]any)
		if operations["head"] == nil {
			t.Errorf("%s missing HEAD operation", path)
		}
		responses := get["responses"].(map[string]any)
		success := responses["200"].(map[string]any)
		content := success["content"].(map[string]any)
		mediaType := "application/json"
		if path == "/api/v1/events" {
			mediaType = "text/event-stream"
		}
		jsonContent, ok := content[mediaType].(map[string]any)
		if !ok || jsonContent["schema"] == nil {
			t.Errorf("%s has no 200 %s response schema", path, mediaType)
		}
	}
}

func TestOpenAPIModernAPIContracts(t *testing.T) {
	document := httpapi.OpenAPIDocument()
	paths := document["paths"].(map[string]any)
	schemas := document["components"].(map[string]any)["schemas"].(map[string]any)

	// New routes, schemas, and error codes.
	expectedSchemas := map[string][]string{
		"PlayerResponse":       {"snapshotId", "capturedAt", "stale", "mainPlayer"},
		"PlayerStatsResponse":  {"snapshotId", "capturedAt", "stale", "stats", "statValues"},
		"PlayerSkillsResponse": {"snapshotId", "capturedAt", "stale", "skills", "skillList"},
		"SessionsResponse":     {"sessions", "stale"},
	}
	for name, fields := range expectedSchemas {
		raw := schemas[name].(map[string]any)
		props := raw["properties"].(map[string]any)
		for _, f := range fields {
			p, ok := props[f].(map[string]any)
			if !ok {
				t.Errorf("schema %s missing property %s", name, f)
				continue
			}
			if p["$ref"] == nil {
				if desc, _ := p["description"].(string); desc == "" {
					t.Errorf("schema %s.%s missing description", name, f)
				}
			}
		}
	}
	playerProps := schemas["PlayerStatsResponse"].(map[string]any)["properties"].(map[string]any)
	if playerProps["stats"].(map[string]any)["items"].(map[string]any)["$ref"] != "#/components/schemas/Stat" {
		t.Errorf("PlayerStatsResponse.stats must reference Stat")
	}
	statValues := playerProps["statValues"].(map[string]any)
	statValProps, _ := statValues["properties"].(map[string]any)
	if _, bad := statValProps["additionalProperties"]; bad || statValues["additionalProperties"] == nil {
		t.Errorf("PlayerStatsResponse.statValues must put additionalProperties at top level, got %v", statValues)
	}
	if ap, ok := statValues["additionalProperties"].(map[string]any); !ok || ap["type"] != "integer" {
		t.Errorf("PlayerStatsResponse.statValues additionalProperties must be integer map, got %v", statValues["additionalProperties"])
	}
	skillProps := schemas["PlayerSkillsResponse"].(map[string]any)["properties"].(map[string]any)
	if skillProps["skillList"].(map[string]any)["items"].(map[string]any)["$ref"] != "#/components/schemas/Skill" {
		t.Errorf("PlayerSkillsResponse.skillList must reference Skill")
	}
	skillsMap := skillProps["skills"].(map[string]any)
	skillMapProps, _ := skillsMap["properties"].(map[string]any)
	if _, bad := skillMapProps["additionalProperties"]; bad || skillsMap["additionalProperties"] == nil {
		t.Errorf("PlayerSkillsResponse.skills must put additionalProperties at top level, got %v", skillsMap)
	}
	if ap, ok := skillsMap["additionalProperties"].(map[string]any); !ok || ap["$ref"] != "#/components/schemas/Skill" {
		t.Errorf("PlayerSkillsResponse.skills additionalProperties must ref Skill, got %v", skillsMap["additionalProperties"])
	}
	errDesc := schemas["Error"].(map[string]any)["properties"].(map[string]any)["code"].(map[string]any)["description"].(string)
	for _, code := range []string{"snapshot_unavailable", "sessions_unavailable", "player_not_found", "invalid_active_only", "invalid_corpses", "forbidden_host", "method_not_allowed", "not_found", "sse_client_limit", "stream_unsupported", "encode_error", "invalid_limit", "invalid_types", "invalid_type"} {
		if !strings.Contains(errDesc, code) {
			t.Errorf("Error.code description missing %s", code)
		}
	}

	// Path operations: query params, headers, and status codes.
	pathChecks := map[string]struct {
		params   []string
		codes    []string
		resp200  string
		isEvents bool
	}{
		"/api/v1/player":        {params: []string{"If-None-Match"}, codes: []string{"200", "304", "403", "404", "405", "500", "503"}, resp200: "PlayerResponse"},
		"/api/v1/player/stats":  {params: []string{"If-None-Match"}, codes: []string{"200", "304", "403", "404", "405", "500", "503"}, resp200: "PlayerStatsResponse"},
		"/api/v1/player/skills": {params: []string{"If-None-Match"}, codes: []string{"200", "304", "403", "404", "405", "500", "503"}, resp200: "PlayerSkillsResponse"},
		"/api/v1/snapshot":      {params: []string{"types", "limit", "activeOnly", "corpses", "If-None-Match"}, codes: []string{"200", "304", "400", "403", "405", "500", "503"}, resp200: "SnapshotResponse"},
		"/api/v1/units":         {params: []string{"type", "limit", "activeOnly", "corpses", "If-None-Match"}, codes: []string{"200", "304", "400", "403", "405", "500", "503"}, resp200: "UnitsResponse"},
		"/api/v1/profile":       {params: []string{"If-None-Match"}, codes: []string{"200", "304", "403", "405"}, resp200: "ProfileInfo"},
		"/api/v1/catalog":       {params: []string{"Accept-Encoding", "If-None-Match"}, codes: []string{"200", "304", "403", "405"}},
		"/api/v1/sessions":      {params: []string{"If-None-Match"}, codes: []string{"200", "304", "403", "405", "500", "503"}, resp200: "SessionsResponse"},
		"/api/v1/events":        {codes: []string{"200", "429", "403", "405", "500"}, isEvents: true},
	}
	opIDs := map[string]bool{}
	for p, want := range pathChecks {
		item, ok := paths[p].(map[string]any)
		if !ok {
			t.Errorf("missing path %s", p)
			continue
		}
		for _, method := range []string{"get", "head"} {
			op, ok := item[method].(map[string]any)
			if !ok {
				t.Errorf("path %s missing %s", p, method)
				continue
			}
			id, _ := op["operationId"].(string)
			if id == "" || opIDs[id] {
				t.Errorf("path %s %s has missing/duplicate operationId %q", p, method, id)
			}
			opIDs[id] = true
		}
		get := item["get"].(map[string]any)
		params, _ := get["parameters"].([]map[string]any)
		byName := map[string]map[string]any{}
		for _, p := range params {
			byName[p["name"].(string)] = p
		}
		for _, pname := range want.params {
			param, ok := byName[pname]
			if !ok {
				t.Errorf("%s missing parameter %s", p, pname)
				continue
			}
			if param["description"] == nil || param["description"] == "" {
				t.Errorf("%s param %s missing description", p, pname)
			}
			if pname == "If-None-Match" || pname == "Accept-Encoding" {
				if param["in"] != "header" {
					t.Errorf("%s param %s must be in header", p, pname)
				}
			} else if param["in"] != "query" {
				t.Errorf("%s param %s must be in query", p, pname)
			}
		}
		if ao, ok := byName["activeOnly"]; ok {
			if ao["schema"].(map[string]any)["default"] != false {
				t.Errorf("activeOnly default must be false")
			}
		}
		if cp, ok := byName["corpses"]; ok {
			if cp["schema"].(map[string]any)["default"] != true {
				t.Errorf("corpses default must be true")
			}
		}
		responses := get["responses"].(map[string]any)
		for _, code := range want.codes {
			codeStr := code
			r, ok := responses[codeStr].(map[string]any)
			if !ok {
				t.Errorf("%s missing response %s", p, codeStr)
				continue
			}
			if code != "200" && code != "304" {
				ref := r["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)["$ref"]
				if ref != "#/components/schemas/ErrorResponse" {
					t.Errorf("%s response %s must use ErrorResponse schema, got %v", p, code, ref)
				}
			}
		}
		r200 := responses["200"].(map[string]any)
		if !want.isEvents {
			headers := r200["headers"].(map[string]any)
			if headers["ETag"] == nil {
				t.Errorf("%s 200 missing ETag response header", p)
			}
			r304 := responses["304"].(map[string]any)
			if r304["content"] != nil {
				t.Errorf("%s 304 must not define a response body", p)
			}
			if h, ok := r304["headers"].(map[string]any); !ok || h["ETag"] == nil {
				t.Errorf("%s 304 missing ETag header", p)
			}
		}
		if want.resp200 != "" {
			ref := r200["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)["$ref"]
			if ref != "#/components/schemas/"+want.resp200 {
				t.Errorf("%s 200 schema ref = %v, want %s", p, ref, want.resp200)
			}
		}
		if p == "/api/v1/catalog" {
			if r200["headers"].(map[string]any)["Vary"] == nil {
				t.Errorf("catalog 200 missing Vary header")
			}
		}
		if want.isEvents {
			ct := r200["content"].(map[string]any)["text/event-stream"].(map[string]any)
			sch := ct["schema"].(map[string]any)
			if sch["type"] != "string" {
				t.Errorf("events 200 text/event-stream schema must be string")
			}
			desc := r200["description"].(string)
			for _, term := range []string{"snapshot", "id", "heartbeat"} {
				if !strings.Contains(strings.ToLower(desc), term) {
					t.Errorf("events 200 description missing %q: %s", term, desc)
				}
			}
		}
	}
}
