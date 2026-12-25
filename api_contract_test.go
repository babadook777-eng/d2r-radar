package d2rradar

import (
	"reflect"
	"strings"
	"testing"

	"d2rradar/internal/httpapi"
	"d2rradar/internal/reader"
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
	}
	for _, tc := range cases {
		t.Run(tc.schema, func(t *testing.T) {
			schema := schemas[tc.schema].(map[string]any)
			properties := schema["properties"].(map[string]any)
			for i := 0; i < tc.typeOf.NumField(); i++ {
				name := strings.Split(tc.typeOf.Field(i).Tag.Get("json"), ",")[0]
				if name == "" || name == "-" {
					continue
				}
				property, ok := properties[name].(map[string]any)
				if !ok {
					t.Errorf("Go field %s is missing from OpenAPI", name)
					continue
				}
				if property["$ref"] == nil {
					if description, _ := property["description"].(string); strings.TrimSpace(description) == "" {
						t.Errorf("Go field %s has no OpenAPI description", name)
					}
				}
			}
		})
	}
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
		responses := get["responses"].(map[string]any)
		success := responses["200"].(map[string]any)
		content := success["content"].(map[string]any)
		jsonContent := content["application/json"].(map[string]any)
		if jsonContent["schema"] == nil {
			t.Errorf("%s has no success response schema", path)
		}
	}
}
