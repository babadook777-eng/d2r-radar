package recovery

import (
	"reflect"
	"testing"
)

func TestParsePatternNibblesAndWildcards(t *testing.T) {
	p, err := ParsePattern("48 8B ?F A? ?? ?")
	if err != nil {
		t.Fatalf("ParsePattern failed: %v", err)
	}
	if len(p.Bytes) != 6 || len(p.Mask) != 6 {
		t.Fatalf("unexpected pattern length: %d", len(p.Bytes))
	}
	if !p.matchByte(0, 0x48) || p.matchByte(0, 0x49) {
		t.Fatal("exact byte match failed")
	}
	if !p.matchByte(2, 0xAF) || p.matchByte(2, 0xAE) || !p.matchByte(2, 0x0F) {
		t.Fatal("low nibble wildcard ?F failed")
	}
	if !p.matchByte(3, 0xA5) || p.matchByte(3, 0xB5) {
		t.Fatal("high nibble wildcard A? failed")
	}
	if !p.matchByte(4, 0x00) || !p.matchByte(4, 0xFF) || !p.matchByte(5, 0x37) {
		t.Fatal("full wildcard failed")
	}
}

func TestParsePatternRejectsInvalid(t *testing.T) {
	for _, s := range []string{"", "   ", "4", "123", "GG", "0x48", "?? ?? ??", "? ?"} {
		if _, err := ParsePattern(s); err == nil {
			t.Errorf("expected error for pattern %q", s)
		}
	}
}

func TestScanSectionsBoundedAndNibbleMatch(t *testing.T) {
	// .text RVA 0x1000, VirtualSize 0x20, RawSize 0x40.
	// Place marker at offset 0x1E (fits last 2 bytes), a straddler at 0x1E of 4 bytes, and padding copy at 0x22.
	text := make([]byte, 0x40)
	pat, err := ParsePattern("4? ?? ?B")
	if err != nil {
		t.Fatal(err)
	}
	// Valid at 0x10: 41 FF 3B? ?B matches 3B yes.
	copy(text[0x10:], []byte{0x41, 0xFF, 0x3B})
	// Straddler starting at 0x1F (would need bytes 0x1F..0x21, past vsize 0x20).
	copy(text[0x1F:], []byte{0x42, 0xAA, 0xAB})
	// Copy in raw padding beyond VirtualSize (0x20..0x3F).
	copy(text[0x22:], []byte{0x48, 0x00, 0xCB})

	img, err := ParsePE(buildSynthPE(t, synthPEOpts{
		sections: []synthSection{{name: ".text", rva: 0x1000, vsize: 0x20, raw: text, rawSize: 0x40, chars: testTextChars}},
	}))
	if err != nil {
		t.Fatalf("ParsePE: %v", err)
	}
	secs, err := img.ScannableSections(nil)
	if err != nil {
		t.Fatalf("ScannableSections: %v", err)
	}
	hits, total, err := ScanSections(img, pat, secs, 16)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || !reflect.DeepEqual(hits, []uint64{0x1010}) {
		t.Fatalf("expected single bounded hit at 0x1010, got total=%d hits=%x", total, hits)
	}
}

func TestScanSectionsOverlappingAndCapSamples(t *testing.T) {
	text := make([]byte, 0x100)
	for i := 0; i < 4; i++ {
		copy(text[i*4:], []byte{0xDE, 0xAD, 0xBE, 0xEF})
	}
	// Also overlapping AA AA AA.
	pat, _ := ParsePattern("DE AD")
	img, err := ParsePE(buildSynthPE(t, synthPEOpts{
		sections: []synthSection{{name: ".text", rva: 0x1000, vsize: 0x100, raw: text, chars: testTextChars}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	secs, _ := img.ScannableSections(nil)
	hits, total, err := ScanSections(img, pat, secs, 2)
	if err != nil {
		t.Fatal(err)
	}
	if total != 4 || len(hits) != 2 || hits[0] != 0x1000 || hits[1] != 0x1004 {
		t.Fatalf("unexpected hits total=%d hits=%v", total, hits)
	}
}
