package profile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type catalogEntry struct {
	RVA string `json:"rva"`
}

type catalogDocument struct {
	ModuleIdentity struct {
		Build               string `json:"build"`
		ClientVersionString string `json:"clientVersionString"`
		SizeOfImage         string `json:"sizeOfImage"`
	} `json:"moduleIdentity"`
	OffsetFields     map[string]catalogEntry `json:"offsetFields"`
	HardcodedGlobals map[string]catalogEntry `json:"hardcodedGlobals"`
	UnitTable        struct {
		BaseRVA             string `json:"baseRva"`
		BucketsPerCategory  int    `json:"bucketsPerCategory"`
		CategoryStrideBytes string `json:"categoryStrideBytes"`
	} `json:"unitTable"`
	Structs map[string]struct {
		Fields     map[string]json.RawMessage `json:"fields"`
		StatIDs    map[string]uint16          `json:"statIds"`
		BaseHeader struct {
			PtrOff   string `json:"ptrOff"`
			CountOff string `json:"countOff"`
		} `json:"baseHeader"`
		FullHeader struct {
			PtrOff   string `json:"ptrOff"`
			CountOff string `json:"countOff"`
		} `json:"fullHeader"`
	} `json:"structs"`
	Tables struct {
		Menus struct {
			Indices map[string]string `json:"indices"`
		} `json:"menuIndicesRelativeToUIArrayBase"`
	} `json:"tables"`
}

func loadCatalogForTest(t *testing.T, version string) catalogDocument {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "profiles", version+".catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	var catalog catalogDocument
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	return catalog
}

func requireHexEqual(t *testing.T, label, catalogText string, runtimeValue uint64) {
	t.Helper()
	catalogValue, err := ParseHex(catalogText)
	if err != nil {
		t.Fatalf("%s: invalid catalog value %q: %v", label, catalogText, err)
	}
	if catalogValue != runtimeValue {
		t.Fatalf("%s: catalog=%#x runtime=%#x", label, catalogValue, runtimeValue)
	}
}

func TestRuntimeMatchesPublicCatalog(t *testing.T) {
	for _, version := range []string{"3.4.95041", "3.4.95032"} {
		t.Run(version, func(t *testing.T) {
			runtime, err := Load(filepath.Join("..", "..", "profiles", version+".runtime.json"))
			if err != nil {
				t.Fatal(err)
			}
			catalog := loadCatalogForTest(t, version)
			if catalog.ModuleIdentity.Build != runtime.Build || catalog.ModuleIdentity.ClientVersionString != runtime.FileVersion {
				t.Fatalf("build identity mismatch: catalog=%+v runtime=%s/%s", catalog.ModuleIdentity, runtime.Build, runtime.FileVersion)
			}
			requireHexEqual(t, "SizeOfImage", catalog.ModuleIdentity.SizeOfImage, uint64(runtime.SizeOfImage))
			if version == "3.4.95032" {
				requireHexEqual(t, "Battle.net UnitTable", "0x1EBE5F0", uint64(runtime.Globals["UnitTable"].RVA))
				requireHexEqual(t, "Battle.net key binding blob", "0x19E95E4", uint64(runtime.KeyBindings.BlobRVA))
			}

			for name, global := range runtime.Globals {
				entry, ok := catalog.OffsetFields[name]
				if !ok {
					entry, ok = catalog.HardcodedGlobals[name]
				}
				if !ok {
					t.Errorf("runtime global %s missing from catalog", name)
					continue
				}
				requireHexEqual(t, "global "+name, entry.RVA, uint64(global.RVA))
			}

			requireHexEqual(t, "UnitTable base", catalog.UnitTable.BaseRVA, uint64(runtime.Globals["UnitTable"].RVA))
			requireHexEqual(t, "UnitTable category stride", firstHex(t, catalog.UnitTable.CategoryStrideBytes), uint64(runtime.UnitTable.CategoryStride))
			if catalog.UnitTable.BucketsPerCategory != runtime.UnitTable.Buckets {
				t.Fatalf("bucket count: catalog=%d runtime=%d", catalog.UnitTable.BucketsPerCategory, runtime.UnitTable.Buckets)
			}
			unit := catalog.Structs["Unit"]
			for name, field := range runtime.Unit.Fields {
				raw, ok := unit.Fields[name]
				if !ok {
					t.Errorf("unit field %s missing from catalog", name)
					continue
				}
				var catalogField struct {
					Off string `json:"off"`
				}
				if err := json.Unmarshal(raw, &catalogField); err != nil {
					t.Errorf("unit field %s has invalid catalog entry: %v", name, err)
					continue
				}
				requireHexEqual(t, "unit."+name, catalogField.Off, uint64(field.Offset))
			}

			stats := catalog.Structs["StatListEx"]
			for name, id := range runtime.Stats.IDs {
				if catalogID, ok := stats.StatIDs[name]; !ok || catalogID != id {
					t.Errorf("stat %s: catalog=%d present=%v runtime=%d", name, catalogID, ok, id)
				}
			}
			requireHexEqual(t, "stats base ptr", stats.BaseHeader.PtrOff, uint64(runtime.Stats.BasePtr))
			requireHexEqual(t, "stats base count", stats.BaseHeader.CountOff, uint64(runtime.Stats.BaseCount))
			requireHexEqual(t, "stats full ptr", stats.FullHeader.PtrOff, uint64(runtime.Stats.FullPtr))
			requireHexEqual(t, "stats full count", stats.FullHeader.CountOff, uint64(runtime.Stats.FullCount))
			for name, offset := range runtime.Client.Menus {
				catalogOffset, ok := catalog.Tables.Menus.Indices[name]
				if !ok {
					t.Errorf("menu %s missing from catalog", name)
					continue
				}
				requireHexEqual(t, "menu "+name, catalogOffset, uint64(offset))
			}
		})
	}
}

func firstHex(t *testing.T, text string) string {
	t.Helper()
	for i := 0; i+2 < len(text); i++ {
		if text[i] == '0' && text[i+1] == 'x' {
			end := i + 2
			for end < len(text) && (text[end] >= '0' && text[end] <= '9' || text[end] >= 'a' && text[end] <= 'f' || text[end] >= 'A' && text[end] <= 'F') {
				end++
			}
			return text[i:end]
		}
	}
	t.Fatalf("no hex value in %q", text)
	return ""
}

var externalCatalogReference = regexp.MustCompile(`(?i)(?:[a-z0-9_.-]+/)+[a-z0-9_.*/-]+\.(?:go|md|py|h|json)(?::[0-9.,-]+)?|\b[a-z_][a-z0-9_]*\.(?:go|md|py|h)(?::[0-9.,-]+)?`)
var externalCatalogWording = regexp.MustCompile(`(?i)d2go|reference client|inherited|upstream|experimental research|text_95041\.bin|reference-client-source|shared-engine-research|local-research-notes`)
var brokenCatalogWording = regexp.MustCompile(`(?i)verified by and|exact port of\s*$|not read by\s*$|[,;]\s*\)|\bfrom\s*$|\bin\s*$`)

func TestCatalogIsSelfContained(t *testing.T) {
	for _, version := range []string{"3.4.95041", "3.4.95032"} {
		t.Run(version, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "profiles", version+".catalog.json"))
			if err != nil {
				t.Fatal(err)
			}
			var document any
			if err := json.Unmarshal(data, &document); err != nil {
				t.Fatal(err)
			}
			var walk func(string, any)
			walk = func(path string, value any) {
				switch typed := value.(type) {
				case map[string]any:
					for key, child := range typed {
						switch strings.ToLower(key) {
						case "source", "sourcelabel", "sourcelabels", "areasource", "canonicalsources":
							t.Errorf("%s.%s: external source metadata is not self-contained", path, key)
						}
						walk(path+"."+key, child)
					}
				case []any:
					for i, child := range typed {
						walk(path+"["+strconv.Itoa(i)+"]", child)
					}
				case string:
					if strings.TrimSpace(typed) == "" {
						t.Errorf("%s: empty description/value", path)
					}
					if externalCatalogReference.MatchString(typed) || externalCatalogWording.MatchString(typed) {
						t.Errorf("%s: external reference or wording: %s", path, typed)
					}
					if brokenCatalogWording.MatchString(typed) {
						t.Errorf("%s: citation removal left broken wording: %s", path, typed)
					}
				}
			}
			walk("$", document)
		})
	}
}

func TestEngineAddressCatalogDeduplicated(t *testing.T) {
	for _, tc := range []struct {
		version string
		maxSize uint64
	}{{"3.4.95041", 0x279B000}, {"3.4.95032", 0x279C000}} {
		t.Run(tc.version, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "profiles", tc.version+".catalog.json"))
			if err != nil {
				t.Fatal(err)
			}
			var root map[string]any
			if err := json.Unmarshal(data, &root); err != nil {
				t.Fatal(err)
			}
			engine, ok := root["engineAddressCatalog"].(map[string]any)
			if !ok {
				t.Fatal("engineAddressCatalog is missing or invalid")
			}
			seen := make(map[uint64]string)
			canonicalCount := 0
			for _, section := range []string{"globals", "functionAnchors", "siteAnchors"} {
				records, ok := engine[section].(map[string]any)
				if !ok {
					t.Fatalf("%s is missing or invalid", section)
				}
				for name, raw := range records {
					record, ok := raw.(map[string]any)
					if !ok {
						t.Fatalf("%s.%s is not an object", section, name)
					}
					rvaText, _ := record["rva"].(string)
					rva, err := ParseHex(rvaText)
					if err != nil || rva == 0 || rva >= tc.maxSize {
						t.Errorf("%s.%s has invalid RVA %q", section, name, rvaText)
					}
					if previous, exists := seen[rva]; exists {
						t.Errorf("duplicate canonical RVA %#x: %s and %s.%s", rva, previous, section, name)
					}
					seen[rva] = section + "." + name
					if description, _ := record["description"].(string); strings.TrimSpace(description) == "" {
						t.Errorf("%s.%s has no self-contained description", section, name)
					}
					canonicalCount++
				}
			}
			aliases, ok := engine["aliases"].(map[string]any)
			if !ok {
				t.Fatal("engineAddressCatalog.aliases is missing or invalid")
			}
			for name, raw := range aliases {
				pointer, _ := raw.(string)
				if !strings.HasPrefix(pointer, "/") {
					t.Errorf("alias %s is not a JSON Pointer: %q", name, pointer)
					continue
				}
				resolveCatalogPointer(t, root, pointer)
			}
			if canonicalCount != 123 || len(aliases) != 118 {
				t.Fatalf("unexpected %s engine catalog counts: canonical=%d aliases=%d", tc.version, canonicalCount, len(aliases))
			}
		})
	}
}

func resolveCatalogPointer(t *testing.T, root map[string]any, pointer string) any {
	t.Helper()
	var current any = root
	for _, token := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		token = strings.ReplaceAll(strings.ReplaceAll(token, "~1", "/"), "~0", "~")
		object, ok := current.(map[string]any)
		if !ok {
			t.Fatalf("pointer %s traverses a non-object", pointer)
		}
		current, ok = object[token]
		if !ok {
			t.Fatalf("pointer %s does not resolve", pointer)
		}
	}
	return current
}
