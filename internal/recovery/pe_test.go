package recovery

import (
	"encoding/binary"
	"testing"
)

func TestParsePESyntheticIdentityAndSections(t *testing.T) {
	text := make([]byte, 0x200)
	copy(text, []byte{0x90, 0x90, 0xC3})
	raw := buildSynthPE(t, synthPEOpts{
		sizeOfImage: 0x50000,
		fileVersion: "3.4.95041",
		sections:    []synthSection{{name: ".text", rva: 0x1000, vsize: 0x200, raw: text, chars: testTextChars}},
	})
	img, err := ParsePE(raw)
	if err != nil {
		t.Fatalf("ParsePE: %v", err)
	}
	if img.SizeOfImage != 0x50000 {
		t.Errorf("SizeOfImage = %#x, want 0x50000", img.SizeOfImage)
	}
	if img.FileVersion != "3.4.95041" {
		t.Errorf("FileVersion = %q, want 3.4.95041", img.FileVersion)
	}
	secs, err := img.ScannableSections(nil)
	if err != nil || len(secs) != 1 || secs[0].Name != ".text" {
		t.Fatalf("default executable sections = %+v err=%v", secs, err)
	}
	secs, err = img.ScannableSections([]string{".rsrc"})
	if err != nil || len(secs) != 1 || secs[0].Name != ".rsrc" {
		t.Fatalf("explicit .rsrc sections = %+v err=%v", secs, err)
	}
	if _, err := img.ScannableSections([]string{".missing"}); err == nil {
		t.Fatal("expected error for missing section name")
	}
}

func TestParsePENotPE32PlusOrTruncated(t *testing.T) {
	base := buildSynthPE(t, synthPEOpts{})

	badMZ := append([]byte(nil), base...)
	badMZ[0] = 'X'
	if _, err := ParsePE(badMZ); err == nil {
		t.Fatal("expected MZ error")
	}

	badPE := append([]byte(nil), base...)
	badPE[0x80] = 'X'
	if _, err := ParsePE(badPE); err == nil {
		t.Fatal("expected PE sig error")
	}

	badMagic := append([]byte(nil), base...)
	binary.LittleEndian.PutUint16(badMagic[0x80+4+20:], 0x10B) // PE32, not PE32+
	if _, err := ParsePE(badMagic); err == nil {
		t.Fatal("expected PE32+ magic error")
	}

	if _, err := ParsePE(base[:0x60]); err == nil {
		t.Fatal("expected truncation error")
	}
}

func TestReadAtRVANeverCrossesSectionEnd(t *testing.T) {
	// Contiguous .text (0x1000..0x1010) and .data (0x1010..0x1020).
	text := make([]byte, 0x10)
	data := []byte{0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, 0x99, 0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF, 0x10}
	for i := range text {
		text[i] = 0xAA
	}
	img, err := ParsePE(buildSynthPE(t, synthPEOpts{
		sections: []synthSection{
			{name: ".text", rva: 0x1000, vsize: 0x10, raw: text, chars: testTextChars},
			{name: ".data", rva: 0x1010, vsize: 0x10, raw: data, chars: testDataChars},
		},
	}))
	if err != nil {
		t.Fatal(err)
	}
	b, err := img.ReadAtRVA(0x100C, 4)
	if err != nil {
		t.Fatalf("last 4 bytes of section should be readable: %v", err)
	}
	if b[0] != 0xAA {
		t.Fatalf("unexpected bytes %x", b)
	}
	if _, err := img.ReadAtRVA(0x100E, 4); err == nil {
		t.Fatal("cross-section operand read must fail even when next section is contiguous")
	}
	if _, err := img.ReadAtRVA(0xFFFFFFFF, 4); err == nil {
		t.Fatal("overflowing/huge RVA must fail")
	}
}

func TestMissingFileVersionResourceYieldsEmptyToken(t *testing.T) {
	img, err := ParsePE(buildSynthPE(t, synthPEOpts{omitVersionResource: true}))
	if err != nil {
		t.Fatalf("PE without resource directory should still parse structurally: %v", err)
	}
	if img.FileVersion != "" {
		t.Fatalf("expected empty FileVersion, got %q", img.FileVersion)
	}
}
