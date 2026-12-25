package main

import (
	"os"
	"testing"
)

func TestParsePatternExactAndWildcards(t *testing.T) {
	pat, mask, err := ParsePattern("48 03 C7 ?? ? 66")
	if err != nil {
		t.Fatal(err)
	}
	if len(pat) != 6 || len(mask) != 6 {
		t.Fatalf("lengths = %d/%d, want 6", len(pat), len(mask))
	}
	wantPat := []byte{0x48, 0x03, 0xC7, 0x00, 0x00, 0x66}
	wantMask := []byte{0xff, 0xff, 0xff, 0x00, 0x00, 0xff}
	for i := range pat {
		if pat[i] != wantPat[i] || mask[i] != wantMask[i] {
			t.Fatalf("byte %d = (%#x,%#x), want (%#x,%#x)", i, pat[i], mask[i], wantPat[i], wantMask[i])
		}
	}

	bad := []string{"", "   ", "4", "GG", "0x12", "?F", "12 ?? 3", "1234"}
	for _, s := range bad {
		if _, _, err := ParsePattern(s); err == nil {
			t.Errorf("expected error for %q", s)
		}
	}
}

func TestFindAllBoundsAndLimit(t *testing.T) {
	buf := []byte{0xAA, 0x11, 0xAA, 0x22, 0xAA}
	pat := []byte{0xAA, 0x00}
	mask := []byte{0xff, 0x00}
	hits := FindAll(buf, pat, mask, 10)
	if len(hits) != 2 || hits[0] != 0 || hits[1] != 2 {
		t.Fatalf("hits = %v", hits)
	}
	if got := FindAll(buf, pat, mask, 1); len(got) != 1 || got[0] != 0 {
		t.Fatalf("maxHits=1 result = %v", got)
	}
	if got := FindAll(buf, []byte{1, 2}, nil, 5); got != nil {
		t.Fatalf("mismatched mask must return nil, got %v", got)
	}
}

func TestShippedCatalogAOBsParse(t *testing.T) {
	data, err := os.ReadFile("../../profiles/95041.catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	named, err := LoadCatalogPatterns(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(named) != 15 {
		t.Fatalf("catalog patterns = %d, want 15", len(named))
	}
	seenWildcard := false
	for _, np := range named {
		if np.Name == "" || len(np.Pattern) == 0 || len(np.Pattern) != len(np.Mask) {
			t.Fatalf("bad catalog pattern %+v", np)
		}
		for _, m := range np.Mask {
			if m == 0 {
				seenWildcard = true
			}
		}
	}
	if !seenWildcard {
		t.Fatal("expected wildcard AOB signatures in shipped catalog")
	}
}
