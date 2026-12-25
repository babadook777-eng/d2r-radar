// Command aobcheck validates catalog AOB patternHex signatures offline and can
// optionally scan an offline binary dump file. It never opens game processes.
package main

import (
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
)

// NamedPattern is a validated AOB signature from a catalog.
type NamedPattern struct {
	Name    string
	Pattern []byte
	Mask    []byte // 0xff = exact byte, 0x00 = wildcard
}

// ParsePattern parses space-separated hex byte tokens (e.g. "48 8B ?? ?? 90").
// Each token must be two hex digits or a wildcard "?" / "??".
func ParsePattern(s string) (pat []byte, mask []byte, err error) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return nil, nil, fmt.Errorf("empty AOB pattern")
	}
	pat = make([]byte, len(fields))
	mask = make([]byte, len(fields))
	for i, tok := range fields {
		if tok == "?" || tok == "??" {
			pat[i], mask[i] = 0, 0
			continue
		}
		if len(tok) != 2 {
			return nil, nil, fmt.Errorf("token %d %q must be 2 hex digits or ??", i, tok)
		}
		b, err := hex.DecodeString(tok)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid hex token %q", tok)
		}
		pat[i], mask[i] = b[0], 0xff
	}
	return pat, mask, nil
}

// FindAll returns ascending byte offsets where pat/mask matches haystack, capped at maxHits (<=0 = unlimited).
func FindAll(haystack, pat, mask []byte, maxHits int) []int {
	if len(pat) == 0 || len(pat) != len(mask) || len(haystack) < len(pat) {
		return nil
	}
	hits := []int{}
	for start := 0; start+len(pat) <= len(haystack); start++ {
		match := true
		for j := range pat {
			if mask[j] != 0 && haystack[start+j] != pat[j] {
				match = false
				break
			}
		}
		if match {
			hits = append(hits, start)
			if maxHits > 0 && len(hits) >= maxHits {
				break
			}
		}
	}
	return hits
}

type catalogDoc struct {
	AOBSignatures []struct {
		Name       string `json:"name"`
		PatternHex string `json:"patternHex"`
	} `json:"aobSignatures"`
}

// LoadCatalogPatterns decodes and validates aobSignatures from catalog JSON.
func LoadCatalogPatterns(data []byte) ([]NamedPattern, error) {
	var doc catalogDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("decode catalog: %w", err)
	}
	if len(doc.AOBSignatures) == 0 {
		return nil, fmt.Errorf("catalog has no aobSignatures")
	}
	out := make([]NamedPattern, 0, len(doc.AOBSignatures))
	for _, entry := range doc.AOBSignatures {
		if entry.Name == "" {
			return nil, fmt.Errorf("aobSignatures entry with empty name")
		}
		pat, mask, err := ParsePattern(entry.PatternHex)
		if err != nil {
			return nil, fmt.Errorf("pattern %q: %w", entry.Name, err)
		}
		out = append(out, NamedPattern{Name: entry.Name, Pattern: pat, Mask: mask})
	}
	return out, nil
}

func run(args []string) error {
	fs := flag.NewFlagSet("aobcheck", flag.ContinueOnError)
	catalogPath := fs.String("catalog", "profiles/95041.catalog.json", "catalog JSON file")
	dumpPath := fs.String("dump", "", "optional offline binary dump file to scan")
	maxHits := fs.Int("max-hits", 16, "max hits reported per pattern")
	if err := fs.Parse(args); err != nil {
		return err
	}
	data, err := os.ReadFile(*catalogPath)
	if err != nil {
		return err
	}
	patterns, err := LoadCatalogPatterns(data)
	if err != nil {
		return err
	}
	var dump []byte
	if *dumpPath != "" {
		dump, err = os.ReadFile(*dumpPath)
		if err != nil {
			return err
		}
	}
	for _, np := range patterns {
		if dump == nil {
			fmt.Printf("%-32s %d bytes OK\n", np.Name, len(np.Pattern))
			continue
		}
		hits := FindAll(dump, np.Pattern, np.Mask, *maxHits)
		fmt.Printf("%-32s hits=%v\n", np.Name, hits)
	}
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "aobcheck:", err)
		os.Exit(1)
	}
}
