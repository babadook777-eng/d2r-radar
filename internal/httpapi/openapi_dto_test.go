package httpapi

import (
	"encoding/json"
	"testing"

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
