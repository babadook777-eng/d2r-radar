package recovery

import (
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"
)

const (
	imageScnMemExecute = 0x20000000
	rtVersion          = 16
)

// Section describes a PE section header and its bounded file mapping.
type Section struct {
	Name             string
	RVA              uint32
	VirtualSize      uint32
	SizeOfRawData    uint32
	PointerToRawData uint32
	Characteristics  uint32
}

// MappedSize returns the number of on-disk bytes that map into the image
// (min(VirtualSize, SizeOfRawData), or SizeOfRawData when VirtualSize==0).
func (s Section) MappedSize() uint32 {
	if s.VirtualSize == 0 {
		return s.SizeOfRawData
	}
	if s.SizeOfRawData < s.VirtualSize {
		return s.SizeOfRawData
	}
	return s.VirtualSize
}

// Image is a parsed, read-only PE32+ image held in memory.
type Image struct {
	SizeOfImage  uint32
	Machine      uint16
	Sections     []Section
	FileVersion  string
	FixedVersion string
	data         []byte
}

// ParsePE parses a Windows x64 PE32+ image from raw file bytes, extracts
// section bounds, SizeOfImage, and the StringFileInfo FileVersion token.
func ParsePE(data []byte) (*Image, error) {
	if len(data) < 0x40 || data[0] != 'M' || data[1] != 'Z' {
		return nil, fmt.Errorf("not an MZ executable")
	}
	eLfanew := uint64(binary.LittleEndian.Uint32(data[0x3C:0x40]))
	if eLfanew+24 > uint64(len(data)) || eLfanew > 0x1000000 {
		return nil, fmt.Errorf("e_lfanew %#x out of bounds", eLfanew)
	}
	pe := int(eLfanew)
	if string(data[pe:pe+4]) != "PE\x00\x00" {
		return nil, fmt.Errorf("missing PE signature")
	}
	coff := pe + 4
	machine := binary.LittleEndian.Uint16(data[coff : coff+2])
	if machine != 0x8664 {
		return nil, fmt.Errorf("unsupported PE machine %#x (want AMD64 0x8664)", machine)
	}
	numSections := int(binary.LittleEndian.Uint16(data[coff+2 : coff+4]))
	if numSections < 1 || numSections > 96 {
		return nil, fmt.Errorf("invalid NumberOfSections %d", numSections)
	}
	optSize := int(binary.LittleEndian.Uint16(data[coff+16 : coff+18]))
	opt := coff + 20
	if optSize < 112 || opt+optSize > len(data) {
		return nil, fmt.Errorf("optional header size %d invalid/truncated", optSize)
	}
	if binary.LittleEndian.Uint16(data[opt:opt+2]) != 0x20B {
		return nil, fmt.Errorf("optional header is not PE32+ (magic != 0x20b)")
	}
	sizeOfImage := binary.LittleEndian.Uint32(data[opt+56 : opt+60])
	if sizeOfImage == 0 {
		return nil, fmt.Errorf("SizeOfImage is zero")
	}
	numDirs := binary.LittleEndian.Uint32(data[opt+108 : opt+112])

	secOff := opt + optSize
	if uint64(secOff)+uint64(numSections)*40 > uint64(len(data)) {
		return nil, fmt.Errorf("section table truncated")
	}
	img := &Image{SizeOfImage: sizeOfImage, Machine: machine, data: data}
	for i := 0; i < numSections; i++ {
		h := data[secOff+i*40 : secOff+(i+1)*40]
		name := string(h[:8])
		if idx := strings.IndexByte(name, 0); idx >= 0 {
			name = name[:idx]
		}
		s := Section{
			Name:             name,
			VirtualSize:      binary.LittleEndian.Uint32(h[8:12]),
			RVA:              binary.LittleEndian.Uint32(h[12:16]),
			SizeOfRawData:    binary.LittleEndian.Uint32(h[16:20]),
			PointerToRawData: binary.LittleEndian.Uint32(h[20:24]),
			Characteristics:  binary.LittleEndian.Uint32(h[36:40]),
		}
		rawEnd := uint64(s.PointerToRawData) + uint64(s.SizeOfRawData)
		if rawEnd > uint64(len(data)) {
			return nil, fmt.Errorf("section %q raw data [%#x,%#x) outside file size %#x", name, s.PointerToRawData, rawEnd, len(data))
		}
		span := uint64(s.MappedSize())
		if uint64(s.RVA)+span > uint64(sizeOfImage) {
			return nil, fmt.Errorf("section %q mapped span exceeds SizeOfImage %#x", name, sizeOfImage)
		}
		img.Sections = append(img.Sections, s)
	}

	if numDirs >= 3 {
		dd := opt + 112 + 2*8
		if dd+8 <= opt+optSize {
			resRVA := binary.LittleEndian.Uint32(data[dd : dd+4])
			resSize := binary.LittleEndian.Uint32(data[dd+4 : dd+8])
			if resRVA != 0 && resSize != 0 {
				fv, fx, err := img.parseVersionResource(uint64(resRVA))
				if err != nil {
					return nil, fmt.Errorf("version resource: %w", err)
				}
				img.FileVersion = fv
				img.FixedVersion = fx
			}
		}
	}
	return img, nil
}

func (s Section) mappedBytes(data []byte) []byte {
	n := s.MappedSize()
	start := uint64(s.PointerToRawData)
	return data[start : start+uint64(n)]
}

func (img *Image) sectionBytes(s Section) ([]byte, error) {
	// Locate canonical section entry so stale caller copies cannot widen bounds.
	for _, own := range img.Sections {
		if own.RVA == s.RVA && own.PointerToRawData == s.PointerToRawData {
			return own.mappedBytes(img.data), nil
		}
	}
	return nil, fmt.Errorf("section RVA %#x is not part of image", s.RVA)
}

// ScannableSections returns sections to scan: explicit names when provided,
// otherwise all executable sections with non-zero mapped bytes, sorted by RVA.
func (img *Image) ScannableSections(names []string) ([]Section, error) {
	var out []Section
	if len(names) > 0 {
		seenRVA := make(map[uint32]bool, len(names))
		for _, want := range names {
			found := false
			for _, s := range img.Sections {
				if strings.EqualFold(s.Name, want) {
					if !seenRVA[s.RVA] {
						out = append(out, s)
						seenRVA[s.RVA] = true
					}
					found = true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("requested section %q not found in PE", want)
			}
		}
	} else {
		for _, s := range img.Sections {
			if s.Characteristics&imageScnMemExecute != 0 && s.MappedSize() > 0 {
				out = append(out, s)
			}
		}
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].RVA < out[i].RVA {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no non-empty sections selected for scanning")
	}
	return out, nil
}

// ReadAtRVA reads n bytes starting at RVA strictly within one section's mapped
// raw span. It never crosses a section boundary even into a contiguous section.
func (img *Image) ReadAtRVA(rva uint64, n int) ([]byte, error) {
	if n < 0 {
		return nil, fmt.Errorf("negative read length %d", n)
	}
	end := rva + uint64(n)
	if end < rva || end > uint64(img.SizeOfImage) {
		return nil, fmt.Errorf("RVA range [%#x,%#x) outside SizeOfImage", rva, end)
	}
	for _, s := range img.Sections {
		sStart := uint64(s.RVA)
		sEnd := sStart + uint64(s.MappedSize())
		if rva >= sStart && end <= sEnd {
			off := uint64(s.PointerToRawData) + (rva - sStart)
			return img.data[off : off+uint64(n)], nil
		}
	}
	return nil, fmt.Errorf("RVA range [%#x,%#x) not wholly inside mapped section bytes", rva, end)
}

func (img *Image) parseVersionResource(resRVA uint64) (string, string, error) {
	// Resource directory entries must live within resource section mapped bytes;
	// find containing section for base-relative offsets.
	var base Section
	found := false
	for _, s := range img.Sections {
		st := uint64(s.RVA)
		en := st + uint64(s.MappedSize())
		if resRVA >= st && resRVA < en {
			base = s
			found = true
			break
		}
	}
	if !found {
		return "", "", fmt.Errorf("resource directory RVA %#x not in mapped section", resRVA)
	}
	baseOff := uint64(base.RVA)
	dirRead := func(off uint64) ([]byte, error) {
		if off > uint64(base.MappedSize()) {
			return nil, fmt.Errorf("resource directory offset %#x out of range", off)
		}
		return img.ReadAtRVA(baseOff+off, 16)
	}
	readEntries := func(dirOff uint64) ([][]byte, error) {
		hdr, err := dirRead(dirOff)
		if err != nil {
			return nil, err
		}
		nNamed := uint64(binary.LittleEndian.Uint16(hdr[12:14]))
		nIDs := uint64(binary.LittleEndian.Uint16(hdr[14:16]))
		count := nNamed + nIDs
		if count > 1024 {
			return nil, fmt.Errorf("resource directory entry count %d unreasonably large", count)
		}
		out := make([][]byte, 0, count)
		for i := uint64(0); i < count; i++ {
			e, err := img.ReadAtRVA(baseOff+dirOff+16+i*8, 8)
			if err != nil {
				return nil, err
			}
			out = append(out, e)
		}
		return out, nil
	}

	rootEntries, err := readEntries(0)
	if err != nil {
		return "", "", err
	}
	var typeDirOff uint64
	hasType := false
	for _, e := range rootEntries {
		name := binary.LittleEndian.Uint32(e[0:4])
		off := binary.LittleEndian.Uint32(e[4:8])
		if name&0x80000000 == 0 && name == rtVersion && off&0x80000000 != 0 {
			typeDirOff = uint64(off & 0x7FFFFFFF)
			hasType = true
			break
		}
	}
	if !hasType {
		return "", "", nil // no version resource -> empty token, handled by identity check
	}

	// Level 2: first child of type directory. Level 3: first child of language dir.
	pickFirstDir := func(dirOff uint64) (childOff uint64, isDir bool, err error) {
		entries, err := readEntries(dirOff)
		if err != nil {
			return 0, false, err
		}
		if len(entries) == 0 {
			return 0, false, fmt.Errorf("empty resource subdirectory at %#x", dirOff)
		}
		off := binary.LittleEndian.Uint32(entries[0][4:8])
		return uint64(off & 0x7FFFFFFF), off&0x80000000 != 0, nil
	}
	nameSub, isDir, err := pickFirstDir(typeDirOff)
	if err != nil {
		return "", "", err
	}
	if !isDir {
		return "", "", fmt.Errorf("RT_VERSION name entry does not reference a directory")
	}
	langData, isDir, err := pickFirstDir(nameSub)
	if err != nil {
		return "", "", err
	}
	if isDir {
		return "", "", fmt.Errorf("RT_VERSION language entry is a directory, expected data entry")
	}
	dataHdr, err := img.ReadAtRVA(baseOff+langData, 16)
	if err != nil {
		return "", "", err
	}
	dataRVA := binary.LittleEndian.Uint32(dataHdr[0:4])
	dataSize := binary.LittleEndian.Uint32(dataHdr[4:8])
	if dataSize == 0 || dataSize > 16*1024*1024 {
		return "", "", fmt.Errorf("version data size %#x invalid", dataSize)
	}
	blob, err := img.ReadAtRVA(uint64(dataRVA), int(dataSize))
	if err != nil {
		return "", "", fmt.Errorf("version data RVA %#x size %#x: %w", dataRVA, dataSize, err)
	}
	return parseVSVersionInfo(blob)
}

func align4Rel(off int) int { return (off + 3) &^ 3 }

// vsBlock parses one VS_VERSIONINFO block header from b[start:].
func vsBlock(b []byte, start int) (wLength, wValLen, wType int, key string, valStart, blockEnd int, err error) {
	if start < 0 || start+6 > len(b) {
		return 0, 0, 0, "", 0, 0, fmt.Errorf("version block header out of bounds at %d", start)
	}
	wLength = int(binary.LittleEndian.Uint16(b[start : start+2]))
	wValLen = int(binary.LittleEndian.Uint16(b[start+2 : start+4]))
	wType = int(binary.LittleEndian.Uint16(b[start+4 : start+6]))
	if wLength < 6 || start+wLength > len(b) {
		return 0, 0, 0, "", 0, 0, fmt.Errorf("version block length %d invalid at %d (len %d)", wLength, start, len(b))
	}
	blockEnd = start + wLength
	pos := start + 6
	var runes []uint16
	terminated := false
	for pos+2 <= blockEnd {
		c := binary.LittleEndian.Uint16(b[pos : pos+2])
		pos += 2
		if c == 0 {
			terminated = true
			break
		}
		runes = append(runes, c)
	}
	if !terminated {
		return 0, 0, 0, "", 0, 0, fmt.Errorf("unterminated version block key at %d", start)
	}
	key = string(utf16.Decode(runes))
	valStart = start + align4Rel(pos-start)
	if valStart > blockEnd {
		return 0, 0, 0, "", 0, 0, fmt.Errorf("version block value start past end at %d", start)
	}
	return wLength, wValLen, wType, key, valStart, blockEnd, nil
}

func parseVSVersionInfo(b []byte) (string, string, error) {
	_, rootValLen, _, rootKey, rootVal, rootEnd, err := vsBlock(b, 0)
	if err != nil {
		return "", "", err
	}
	if rootKey != "VS_VERSION_INFO" {
		return "", "", fmt.Errorf("root version key is %q, want VS_VERSION_INFO", rootKey)
	}
	var fixed string
	if rootValLen >= 52 && rootVal+52 <= rootEnd {
		if binary.LittleEndian.Uint32(b[rootVal:rootVal+4]) == 0xFEEF04BD {
			ms := binary.LittleEndian.Uint32(b[rootVal+8 : rootVal+12])
			ls := binary.LittleEndian.Uint32(b[rootVal+12 : rootVal+16])
			fixed = fmt.Sprintf("%d.%d.%d.%d", ms>>16, ms&0xFFFF, ls>>16, ls&0xFFFF)
		}
	}

	versions := map[string]bool{}
	var walk func(start, end, depth int, inStringInfo bool) error
	walk = func(start, end, depth int, inStringInfo bool) error {
		if depth > 8 {
			return fmt.Errorf("version block nesting too deep")
		}
		pos := start
		for pos+6 <= end {
			wLength, wValLen, wType, key, valStart, blockEnd, err := vsBlock(b, pos)
			if err != nil {
				return err
			}
			if blockEnd > end {
				return fmt.Errorf("child version block %q exceeds parent end", key)
			}
			valBytes := wValLen
			if wType == 1 {
				valBytes = wValLen * 2
			}
			if valBytes < 0 || valStart+valBytes > blockEnd {
				return fmt.Errorf("version block %q value out of bounds", key)
			}
			nowInStr := inStringInfo || key == "StringFileInfo"
			if nowInStr && key == "FileVersion" && wType == 1 && valBytes > 0 {
				units := make([]uint16, 0, valBytes/2)
				for j := 0; j+1 < valBytes; j += 2 {
					u := binary.LittleEndian.Uint16(b[valStart+j : valStart+j+2])
					if u != 0 {
						units = append(units, u)
					}
				}
				val := strings.TrimSpace(string(utf16.Decode(units)))
				if val != "" {
					versions[val] = true
				}
			}
			childStart := valStart + align4Rel(valBytes)
			if err := walk(childStart, blockEnd, depth+1, nowInStr); err != nil {
				return err
			}
			pos = pos + align4Rel(wLength)
		}
		return nil
	}
	valLen := rootValLen
	if valLen < 0 {
		valLen = 0
	}
	childStart := rootVal + align4Rel(valLen)
	if childStart < rootVal || childStart > rootEnd {
		childStart = rootEnd
	}
	if err := walk(childStart, rootEnd, 1, false); err != nil {
		return "", "", err
	}
	if len(versions) > 1 {
		return "", "", fmt.Errorf("multiple conflicting FileVersion strings in StringFileInfo")
	}
	for v := range versions {
		return v, fixed, nil
	}
	return "", fixed, nil
}
