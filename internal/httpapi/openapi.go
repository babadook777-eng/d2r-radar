package httpapi

import "net/http"

// OpenAPIDocument returns the complete OpenAPI contract used by the HTTP endpoint and contract tests.
func OpenAPIDocument() map[string]any { return openAPIDoc() }

func openAPIDoc() map[string]any {
	intParam := func(name string, required bool, def any, min, max int) map[string]any {
		description := map[string]string{
			"type":  "Required native unit type: 0 player, 1 monster, 2 object, 3 missile, 4 item, 5 entrance.",
			"limit": "Maximum units returned after response filtering (1..1024); it never triggers memory reads or changes worker capture bounds.",
		}[name]
		schema := map[string]any{"type": "integer", "minimum": min, "maximum": max, "description": description}
		if def != nil {
			schema["default"] = def
		}
		return map[string]any{"name": name, "in": "query", "required": required, "description": description, "schema": schema}
	}
	typesParam := map[string]any{
		"name": "types", "in": "query", "required": false,
		"description": "Comma-separated unit types (0..5) applied before activeOnly/corpses filtering and limit.",
		"schema":      map[string]any{"type": "string"},
	}
	activeOnlyParam := map[string]any{
		"name": "activeOnly", "in": "query", "required": false,
		"description": "When true, exclude placeholder players and monsters with x==0 or y==0; players also require area!=0. Monsters with nonzero coordinates remain active even when area is unresolved (0). Applied before limit on a copy; other unit types are unaffected.",
		"schema":      map[string]any{"type": "boolean", "default": false},
	}
	corpsesParam := map[string]any{
		"name": "corpses", "in": "query", "required": false,
		"description": "When false, exclude units with isCorpse=true (applied before limit alongside types/type and activeOnly). Default true preserves all records. Stored snapshots are never mutated.",
		"schema":      map[string]any{"type": "boolean", "default": true},
	}
	ifNoneMatchParam := map[string]any{
		"name": "If-None-Match", "in": "header", "required": false,
		"description": "Weak or strong ETag(s) from a prior response (comma-separated or *). Matching GET/HEAD requests return 304 with an empty body and the current ETag.",
		"schema":      map[string]any{"type": "string"},
	}
	acceptEncodingParam := map[string]any{
		"name": "Accept-Encoding", "in": "header", "required": false,
		"description": "When gzip (or * with q>0) is accepted and not explicitly disabled by q=0, the precompressed catalog is returned with Content-Encoding: gzip.",
		"schema":      map[string]any{"type": "string"},
	}

	etagHeader := func() map[string]any {
		return map[string]any{
			"ETag": map[string]any{
				"description": "Weak entity tag W/\"...\" identifying this representation (including stale flag and active filters).",
				"schema":      map[string]any{"type": "string"},
			},
		}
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
			switch c {
			case 200:
				m[itoa(c)] = resp(http.StatusText(c))
			case 304:
				m[itoa(c)] = map[string]any{"description": "Not Modified; If-None-Match matched the current ETag. Body is empty.", "headers": etagHeader()}
			case 429:
				m[itoa(c)] = respSchema("Too Many Requests; concurrent SSE client limit exceeded (error code sse_client_limit). Retry after another stream closes.", refSchema("ErrorResponse"))
			case 500:
				m[itoa(c)] = respSchema("Internal Server Error; structured API error (error code encode_error on JSON encoding failure, or stream_unsupported when the writer cannot stream SSE).", refSchema("ErrorResponse"))
			default:
				m[itoa(c)] = respSchema(http.StatusText(c)+"; structured API error", refSchema("ErrorResponse"))
			}
		}
		return m
	}
	op := func(id, summary string, params []map[string]any, codes ...int) map[string]any {
		m := map[string]any{"operationId": id, "summary": summary, "responses": stdResponses(codes...)}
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
	// withETag adds weak ETag header on 200/304 and If-None-Match request parameter.
	withETag := func(get map[string]any) map[string]any {
		r200 := get["responses"].(map[string]any)["200"].(map[string]any)
		r200["headers"] = etagHeader()
		p, _ := get["parameters"].([]map[string]any)
		get["parameters"] = append(p, ifNoneMatchParam)
		return get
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
	withETagGetHead := func(get map[string]any) map[string]any { return withGetHead(withETag(get)) }

	catalog200 := respSchema("Versioned catalog as compact JSON (identity) or gzip-compressed JSON when Accept-Encoding permits gzip.", map[string]any{
		"type":        "object",
		"description": "Versioned catalog; see docs/OFFSETS_3.4.95041.md and docs/STRUCTURES.md.",
	})
	catalog200["headers"] = map[string]any{
		"ETag":             etagHeader()["ETag"],
		"Vary":             map[string]any{"description": "Always includes Accept-Encoding so caches separate identity and gzip variants.", "schema": map[string]any{"type": "string"}},
		"Content-Encoding": map[string]any{"description": "Present and equal to gzip only when a gzip-encoded body is returned; absent for identity and 304.", "schema": map[string]any{"type": "string"}},
	}
	catalogGet := op("getCatalog", "Full versioned catalog with precomputed ETag and optional precompressed gzip", []map[string]any{acceptEncodingParam, ifNoneMatchParam}, 200, 304, 403, 405)
	catalogGet["responses"].(map[string]any)["200"] = catalog200

	events200 := map[string]any{
		"description": "Server-Sent Events stream. Immediately emits `event: snapshot` with `id: <snapshotId>` and compact JSON snapshot payload (`data: {...}` including stale) if a snapshot is available; then emits a snapshot event only when snapshotId changes, and periodic `: heartbeat` comment lines when idle. Closes cleanly on client disconnect or server shutdown. Returns 429 sse_client_limit when the concurrent SSE client cap (default 8) is full; HEAD is never counted against the cap.",
		"content": map[string]any{
			"text/event-stream": map[string]any{
				"schema":  map[string]any{"type": "string", "description": "SSE frames: `event: snapshot\\nid: <snapshotId>\\ndata: <JSON SnapshotResponse>\\n\\n` and `: heartbeat` comment lines."},
				"example": "event: snapshot\nid: 42\ndata: {\"snapshotId\":42,\"stale\":false,...}\n\n",
			},
		},
	}
	eventsGet := op("getEvents", "Server-Sent Events stream of changed snapshot IDs with heartbeats", nil, 200, 403, 405, 429, 500)
	eventsGet["responses"].(map[string]any)["200"] = events200

	return map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":       "d2rradar local read-only API",
			"version":     "1.2.0",
			"description": "Loopback-only GET/HEAD API served from immutable worker snapshots. Supports weak ETags/If-None-Match 304, catalog gzip with Vary, player views, activeOnly/corpses filters, and SSE snapshot events. Handlers never read game memory directly.",
		},
		"servers": []map[string]any{{"url": "/"}},
		"paths": map[string]any{
			"/health":               withGetHead(opSchema("getHealth", "Service health and game attach state", nil, refSchema("Health"), 200, 403, 405)),
			"/api/v1/profile":       withETagGetHead(opSchema("getProfile", "Sanitized active build identity with precomputed ETag", nil, refSchema("ProfileInfo"), 200, 304, 403, 405)),
			"/api/v1/catalog":       withGetHead(catalogGet),
			"/api/v1/snapshot":      withETagGetHead(opSchema("getSnapshot", "Latest stored snapshot with optional response filtering", []map[string]any{typesParam, intParam("limit", false, 256, 1, 1024), activeOnlyParam, corpsesParam}, refSchema("SnapshotResponse"), 200, 304, 400, 403, 405, 500, 503)),
			"/api/v1/sessions":      withETagGetHead(opSchema("getSessions", "Immutable per-process session snapshots with build, PID, primary flag and stale metadata (503 sessions_unavailable before any sessions or when unsupported)", nil, refSchema("SessionsResponse"), 200, 304, 403, 405, 500, 503)),
			"/api/v1/units":         withETagGetHead(opSchema("getUnits", "Latest stored units filtered by required type, activeOnly and corpses", []map[string]any{intParam("type", true, nil, 0, 5), intParam("limit", false, 256, 1, 1024), activeOnlyParam, corpsesParam}, refSchema("UnitsResponse"), 200, 304, 400, 403, 405, 500, 503)),
			"/api/v1/player":        withETagGetHead(opSchema("getPlayer", "Main player plus stale status (503 no snapshot, 404 no main player)", nil, refSchema("PlayerResponse"), 200, 304, 403, 404, 405, 500, 503)),
			"/api/v1/player/stats":  withETagGetHead(opSchema("getPlayerStats", "Main player full stats and statValues (503 no snapshot, 404 no main player)", nil, refSchema("PlayerStatsResponse"), 200, 304, 403, 404, 405, 500, 503)),
			"/api/v1/player/skills": withETagGetHead(opSchema("getPlayerSkills", "Main player skills map and named skillList (503 no snapshot, 404 no main player)", nil, refSchema("PlayerSkillsResponse"), 200, 304, 403, 404, 405, 500, 503)),
			"/api/v1/events":        withGetHead(eventsGet),
			"/api/v1/openapi.json":  withGetHead(opSchema("getOpenAPI", "This OpenAPI 3 specification", nil, map[string]any{"type": "object", "description": "OpenAPI 3.0.3 document with all DTO schemas."}, 200, 403, 405)),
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
