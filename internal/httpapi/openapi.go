package httpapi

import "net/http"

// OpenAPIDocument returns the complete OpenAPI contract used by the HTTP endpoint and contract tests.
func OpenAPIDocument() map[string]any {
	return openAPIDoc()
}

func openAPIDoc() map[string]any {
	intParam := func(name string, required bool, def any, min, max int) map[string]any {
		description := map[string]string{
			"type":  "Required native unit type: 0 player, 1 monster, 2 object, 3 missile, 4 item, 5 entrance.",
			"limit": "Maximum units returned after response filtering; it does not change worker capture bounds or trigger memory reads.",
		}[name]
		schema := map[string]any{"type": "integer", "minimum": min, "maximum": max, "description": description}
		if def != nil {
			schema["default"] = def
		}
		p := map[string]any{"name": name, "in": "query", "required": required, "description": description, "schema": schema}
		return p
	}
	typesParam := map[string]any{
		"name": "types", "in": "query", "required": false,
		"description": "Comma-separated unit types (0..5)",
		"schema":      map[string]any{"type": "string"},
	}
	resp := func(desc string) map[string]any {
		return map[string]any{"description": desc, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object"}}}}
	}
	respSchema := func(desc string, schema map[string]any) map[string]any {
		return map[string]any{"description": desc, "content": map[string]any{"application/json": map[string]any{"schema": schema}}}
	}
	stdResponses := func(codes ...int) map[string]any {
		m := map[string]any{}
		for _, c := range codes {
			if c == 200 {
				m[itoa(c)] = resp(http.StatusText(c))
			} else {
				m[itoa(c)] = respSchema(http.StatusText(c)+"; structured API error", refSchema("ErrorResponse"))
			}
		}
		return m
	}
	op := func(id, summary string, params []map[string]any, codes ...int) map[string]any {
		m := map[string]any{
			"operationId": id,
			"summary":     summary,
			"responses":   stdResponses(codes...),
		}
		if params != nil {
			m["parameters"] = params
		}
		return m
	}
	opSchema := func(id, summary string, params []map[string]any, successSchema map[string]any, codes ...int) map[string]any {
		m := op(id, summary, params, codes...)
		m["responses"].(map[string]any)["200"] = respSchema("Successful read-only response", successSchema)
		return m
	}
	withGetHead := func(get map[string]any) map[string]any {
		h := map[string]any{
			"summary":     get["summary"],
			"operationId": get["operationId"].(string) + "Head",
			"responses":   get["responses"],
		}
		if p, ok := get["parameters"]; ok {
			h["parameters"] = p
		}
		return map[string]any{"get": get, "head": h}
	}

	return map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":       "d2rradar local read-only API",
			"version":     "1.1.0",
			"description": "Loopback-only GET/HEAD API served from immutable worker snapshots. components.schemas documents every DTO field; no route reads memory directly or writes game state.",
		},
		"servers": []map[string]any{{"url": "/"}},
		"paths": map[string]any{
			"/health":              withGetHead(opSchema("getHealth", "Service health and game attach state", nil, refSchema("Health"), 200, 403, 405)),
			"/api/v1/profile":      withGetHead(opSchema("getProfile", "Sanitized active build identity", nil, refSchema("ProfileInfo"), 200, 403, 405)),
			"/api/v1/catalog":      withGetHead(opSchema("getCatalog", "Full versioned offset, structure, evidence and engine-address catalog", nil, map[string]any{"type": "object", "description": "Versioned catalog; see docs/OFFSETS_95041.md and docs/STRUCTURES.md."}, 200, 403, 405)),
			"/api/v1/snapshot":     withGetHead(opSchema("getSnapshot", "Latest stored snapshot with optional response filtering", []map[string]any{typesParam, intParam("limit", false, 256, 1, 1024)}, refSchema("SnapshotResponse"), 200, 400, 403, 405, 503)),
			"/api/v1/units":        withGetHead(opSchema("getUnits", "Latest stored units filtered by required type", []map[string]any{intParam("type", true, nil, 0, 5), intParam("limit", false, 256, 1, 1024)}, refSchema("UnitsResponse"), 200, 400, 403, 405, 503)),
			"/api/v1/openapi.json": withGetHead(opSchema("getOpenAPI", "This OpenAPI 3 specification", nil, map[string]any{"type": "object", "description": "OpenAPI 3.0.3 document with all DTO schemas."}, 200, 403, 405)),
		},
		"components": map[string]any{"schemas": openAPISchemas()},
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
