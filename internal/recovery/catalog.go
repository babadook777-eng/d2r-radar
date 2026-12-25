package recovery

import (
	"encoding/json"
	"fmt"
	"strings"
)

// AOBSig is one entry of catalog aobSignatures.
type AOBSig struct {
	Name            string `json:"name"`
	PatternHex      string `json:"patternHex"`
	HitCount        int    `json:"hitCount"`
	ExpectedSiteRVA string `json:"expectedSiteRva"`
	Formula         string `json:"formula"`
	Value           string `json:"value"`
	Evidence        string `json:"evidence"`
}

// Locator is a structured locator from engineAddressCatalog records.
type Locator struct {
	PatternHex   string `json:"patternHex"`
	Mode         string `json:"mode"`
	HitCount     int    `json:"hitCount"`
	DispOffset   int    `json:"dispOffset"`
	DispInsnSize int    `json:"dispInsnSize"`
	AOBOffset    int    `json:"aobOffset"`
	Formula      string `json:"formula"`
}

// EngineEntry is an entry of engineAddressCatalog globals/function/site maps.
type EngineEntry struct {
	RVA      string   `json:"rva"`
	Role     string   `json:"role"`
	Evidence string   `json:"evidence"`
	Locator  *Locator `json:"locator"`
}

type engineCatalog struct {
	Globals         map[string]EngineEntry `json:"globals"`
	FunctionAnchors map[string]EngineEntry `json:"functionAnchors"`
	SiteAnchors     map[string]EngineEntry `json:"siteAnchors"`
	Aliases         map[string]string      `json:"aliases"`
}

// Catalog is the subset of the offset catalog used for offline recovery.
type Catalog struct {
	AOBSignatures []AOBSig       `json:"aobSignatures"`
	Engine        engineCatalog  `json:"engineAddressCatalog"`
	Raw           map[string]any `json:"-"`
}

// ParseCatalog decodes catalog JSON into the recovery-relevant fields while
// retaining the raw document for RFC 6901 engine alias pointer resolution.
func ParseCatalog(data []byte) (*Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("decode catalog JSON: %w", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode catalog raw JSON: %w", err)
	}
	c.Raw = raw
	return &c, nil
}

func parsePointerTokens(ptr string) ([]string, bool) {
	if !strings.HasPrefix(ptr, "/") {
		return nil, false
	}
	parts := strings.Split(ptr[1:], "/")
	tokens := make([]string, len(parts))
	for i, p := range parts {
		p = strings.ReplaceAll(p, "~1", "/")
		p = strings.ReplaceAll(p, "~0", "~")
		tokens[i] = p
	}
	return tokens, true
}

func resolveJSONPointer(root map[string]any, ptr string) (any, bool) {
	tokens, ok := parsePointerTokens(ptr)
	if !ok {
		return nil, false
	}
	var cur any = root
	for _, tok := range tokens {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[tok]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}
