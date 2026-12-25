package recovery

import (
	"encoding/binary"
	"testing"
	"unicode/utf16"
)

const (
	testTextChars  = 0x60000020 // IMAGE_SCN_CNT_CODE | MEM_EXECUTE | MEM_READ
	testDataChars  = 0x40000040 // IMAGE_SCN_CNT_INITIALIZED_DATA | MEM_READ
	testRDataChars = 0x40000040
)

type synthSection struct {
	name    string
	rva     uint32
	vsize   uint32
	raw     []byte
	rawSize uint32 // optional override; defaults to len(raw)
	chars   uint32
}

type synthPEOpts struct {
	sizeOfImage         uint32
	sections            []synthSection
	fileVersion         string
	omitVersionResource bool
}

func buildSynthPE(t *testing.T, o synthPEOpts) []byte {
	t.Helper()
	if o.sizeOfImage == 0 {
		o.sizeOfImage = 0x10000
	}
	sections := append([]synthSection(nil), o.sections...)
	if !o.omitVersionResource {
		// Pick an RVA above existing sections for .rsrc if not already provided.
		var maxEnd uint32 = 0x1000
		hasRsrc := false
		for _, s := range sections {
			if s.name == ".rsrc" {
				hasRsrc = true
			}
			end := s.rva + s.vsize
			if end > maxEnd {
				maxEnd = end
			}
		}
		if !hasRsrc {
			rva := (maxEnd + 0xFFF) &^ 0xFFF
			if rva < 0x4000 {
				rva = 0x4000
			}
			sections = append(sections, synthSection{
				name: ".rsrc", rva: rva, vsize: 0x1000,
				raw: buildVersionResource(o.fileVersion, rva), chars: testDataChars,
			})
		}
	}
	if len(sections) == 0 {
		sections = append(sections, synthSection{
			name: ".text", rva: 0x1000, vsize: 0x200, raw: make([]byte, 0x200), chars: testTextChars,
		})
	}

	const rawBase = 0x400
	// Compute raw offsets first so headers are exact.
	type placed struct {
		synthSection
		rawOff uint32
		rawLen uint32
	}
	placedSecs := make([]placed, len(sections))
	cur := uint32(rawBase)
	for i, s := range sections {
		rawLen := uint32(len(s.raw))
		if s.rawSize != 0 {
			rawLen = s.rawSize
		}
		if rawLen == 0 {
			rawLen = 0x200
		}
		if uint32(len(s.raw)) > rawLen {
			t.Fatalf("section %s raw len %d exceeds rawSize %d", s.name, len(s.raw), rawLen)
		}
		placedSecs[i] = placed{synthSection: s, rawOff: cur, rawLen: rawLen}
		cur += (rawLen + 0x1FF) &^ 0x1FF
	}
	if o.sizeOfImage < maxSectionEnd(sections) {
		o.sizeOfImage = (maxSectionEnd(sections) + 0xFFF) &^ 0xFFF
	}

	buf := make([]byte, cur)
	copy(buf[0:2], "MZ")
	binary.LittleEndian.PutUint32(buf[0x3C:], 0x80) // e_lfanew
	peOff := uint32(0x80)
	copy(buf[peOff:], "PE\x00\x00")
	coff := peOff + 4
	binary.LittleEndian.PutUint16(buf[coff:], 0x8664) // AMD64
	binary.LittleEndian.PutUint16(buf[coff+2:], uint16(len(sections)))
	optSize := uint16(0xF0)
	binary.LittleEndian.PutUint16(buf[coff+16:], optSize)

	opt := coff + 20
	binary.LittleEndian.PutUint16(buf[opt:], 0x20B) // PE32+
	binary.LittleEndian.PutUint64(buf[opt+24:], 0x140000000)
	binary.LittleEndian.PutUint32(buf[opt+56:], o.sizeOfImage)
	binary.LittleEndian.PutUint32(buf[opt+60:], 0x1000) // SectionAlignment
	binary.LittleEndian.PutUint32(buf[opt+64:], 0x200)  // FileAlignment
	binary.LittleEndian.PutUint32(buf[opt+108:], 16)    // NumberOfRvaAndSizes

	secHdr := opt + uint32(optSize)
	for i, p := range placedSecs {
		h := buf[secHdr+uint32(i*40):]
		copy(h[0:8], p.name)
		vs := p.vsize
		if vs == 0 {
			vs = uint32(len(p.raw))
		}
		binary.LittleEndian.PutUint32(h[8:], vs)
		binary.LittleEndian.PutUint32(h[12:], p.rva)
		binary.LittleEndian.PutUint32(h[16:], p.rawLen)
		binary.LittleEndian.PutUint32(h[20:], p.rawOff)
		binary.LittleEndian.PutUint32(h[36:], p.chars)
		copy(buf[p.rawOff:], p.raw)
	}

	// Fill resource data directory (index 2) pointing at .rsrc.
	if !o.omitVersionResource {
		for _, p := range placedSecs {
			if p.name == ".rsrc" {
				dd := opt + 112 + 2*8
				binary.LittleEndian.PutUint32(buf[dd:], p.rva)
				binary.LittleEndian.PutUint32(buf[dd+4:], p.vsize)
			}
		}
	}
	return buf
}

func maxSectionEnd(secs []synthSection) uint32 {
	var m uint32
	for _, s := range secs {
		vs := s.vsize
		if vs < uint32(len(s.raw)) {
			vs = uint32(len(s.raw))
		}
		if e := s.rva + vs; e > m {
			m = e
		}
	}
	return m
}

type vsNode struct {
	key    string
	value  []byte // raw bytes (already UTF-16LE with NUL for strings)
	isText bool
	kids   []*vsNode
}

func align4(n int) int { return (n + 3) &^ 3 }

func utf16z(s string) []byte {
	u := append(utf16.Encode([]rune(s)), 0)
	out := make([]byte, len(u)*2)
	for i, c := range u {
		binary.LittleEndian.PutUint16(out[i*2:], c)
	}
	return out
}

func encodeVS(n *vsNode) []byte {
	keyB := utf16z(n.key)
	body := make([]byte, 6+len(keyB))
	copy(body[6:], keyB)
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	body = append(body, n.value...)
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	for _, k := range n.kids {
		body = append(body, encodeVS(k)...)
	}
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	binary.LittleEndian.PutUint16(body[0:], uint16(len(body)))
	wvl := uint16(len(n.value))
	if n.isText {
		wvl = uint16(len(n.value) / 2)
	}
	binary.LittleEndian.PutUint16(body[2:], wvl)
	if n.isText {
		binary.LittleEndian.PutUint16(body[4:], 1)
	}
	return body
}

func buildVSVersionInfo(fileVersion string) []byte {
	fixed := make([]byte, 52)
	binary.LittleEndian.PutUint32(fixed[0:], 0xFEEF04BD) // dwSignature
	binary.LittleEndian.PutUint32(fixed[4:], 0x00010000)
	// MS: 3.4, LS: 0x7361.0000 -> fixed version informational only.
	binary.LittleEndian.PutUint32(fixed[8:], (3<<16)|4)
	binary.LittleEndian.PutUint32(fixed[12:], (0x7361<<16)|0)

	root := &vsNode{
		key:    "VS_VERSION_INFO",
		value:  fixed,
		isText: false,
		kids: []*vsNode{
			{
				key: "StringFileInfo",
				kids: []*vsNode{
					{
						key: "040904B0",
						kids: []*vsNode{
							{key: "FileVersion", value: utf16z(fileVersion), isText: true},
						},
					},
				},
			},
		},
	}
	return encodeVS(root)
}

func buildVersionResource(fileVersion string, rsrcRVA uint32) []byte {
	const dataOff = 0x100
	if fileVersion == "" {
		fileVersion = "3.4.95041"
	}
	vs := buildVSVersionInfo(fileVersion)
	buf := make([]byte, dataOff+len(vs))

	// Root directory at 0x00: 1 ID entry -> type dir at 0x20.
	binary.LittleEndian.PutUint16(buf[14:], 1)
	binary.LittleEndian.PutUint32(buf[16:], 16) // RT_VERSION
	binary.LittleEndian.PutUint32(buf[20:], 0x80000000|0x20)

	// Type directory at 0x20 -> name/id dir at 0x40.
	binary.LittleEndian.PutUint16(buf[0x20+14:], 1)
	binary.LittleEndian.PutUint32(buf[0x20+16:], 1)
	binary.LittleEndian.PutUint32(buf[0x20+20:], 0x80000000|0x40)

	// Language directory at 0x40 -> data entry at 0x80.
	binary.LittleEndian.PutUint16(buf[0x40+14:], 1)
	binary.LittleEndian.PutUint32(buf[0x40+16:], 0x0409)
	binary.LittleEndian.PutUint32(buf[0x40+20:], 0x80)

	// Data entry at 0x80.
	binary.LittleEndian.PutUint32(buf[0x80:], rsrcRVA+dataOff)
	binary.LittleEndian.PutUint32(buf[0x84:], uint32(len(vs)))
	copy(buf[dataOff:], vs)
	return buf
}
