package recovery

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
)

// Pattern is a parsed AOB pattern. Mask[i] is a byte bitmask: 0xF0 selects
// the high nibble, 0x0F the low nibble, 0xFF a full fixed byte, 0x00 a wildcard.
type Pattern struct {
	Bytes []byte
	Mask  []byte
}

// ParsePattern parses whitespace-separated hex tokens with '?' nibble
// wildcards (??, ?, A?, ?F). At least one fully specified byte is required
// so scanning always has a concrete anchor and patterns are never vacuous.
func ParsePattern(spec string) (Pattern, error) {
	fields := strings.Fields(spec)
	if len(fields) == 0 {
		return Pattern{}, fmt.Errorf("empty AOB pattern")
	}
	if len(fields) > 4096 {
		return Pattern{}, fmt.Errorf("AOB pattern too long: %d bytes (max 4096)", len(fields))
	}
	p := Pattern{Bytes: make([]byte, len(fields)), Mask: make([]byte, len(fields))}
	fixedNibbles := 0
	for i, tok := range fields {
		switch len(tok) {
		case 1:
			if tok[0] != '?' {
				return Pattern{}, fmt.Errorf("invalid single-char token %q at index %d", tok, i)
			}
			p.Mask[i] = 0
		case 2:
			hi, hiOK := hexNibble(tok[0])
			lo, loOK := hexNibble(tok[1])
			mask := byte(0)
			val := byte(0)
			if tok[0] == '?' {
				hiOK = true
			} else if hiOK {
				mask |= 0xF0
				val |= hi << 4
			} else {
				return Pattern{}, fmt.Errorf("invalid hex token %q at index %d", tok, i)
			}
			if tok[1] == '?' {
				loOK = true
			} else if loOK {
				mask |= 0x0F
				val |= lo
			} else {
				return Pattern{}, fmt.Errorf("invalid hex token %q at index %d", tok, i)
			}
			p.Mask[i] = mask
			p.Bytes[i] = val
			if mask != 0 {
				fixedNibbles++
			}
		default:
			return Pattern{}, fmt.Errorf("invalid token %q at index %d (want 2 hex/nibble chars or ?)", tok, i)
		}
	}
	if fixedNibbles == 0 {
		return Pattern{}, fmt.Errorf("AOB pattern must contain at least one fixed nibble")
	}
	return p, nil
}

func hexNibble(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

func (p Pattern) matchByte(i int, b byte) bool {
	return (b & p.Mask[i]) == p.Bytes[i]
}

func (p Pattern) matchAt(buf []byte, off int) bool {
	for i := range p.Bytes {
		if (buf[off+i] & p.Mask[i]) != (p.Bytes[i] & p.Mask[i]) {
			return false
		}
	}
	return true
}

// ScanSections scans the bounded mapped raw span of each given section.
// Matches never cross section mapped ends or enter raw file padding beyond
// VirtualSize. Overlapping matches are counted. total is the exact match
// count; hits contains at most maxStore hit RVAs sorted ascending.
func ScanSections(img *Image, p Pattern, sections []Section, maxStore int) ([]uint64, int, error) {
	if len(p.Bytes) == 0 || len(p.Mask) != len(p.Bytes) {
		return nil, 0, fmt.Errorf("uninitialized pattern")
	}
	anchor := 0
	for i, m := range p.Mask {
		if m == 0xFF {
			anchor = i
			break
		}
		if p.Mask[anchor] == 0 && m != 0 {
			anchor = i
		}
	}
	fullByteAnchor := p.Mask[anchor] == 0xFF
	anchorByte := p.Bytes[anchor]
	hits := make([]uint64, 0)
	total := 0
	for _, sec := range sections {
		data, err := img.sectionBytes(sec)
		if err != nil {
			return nil, 0, err
		}
		if len(data) < len(p.Bytes) {
			continue
		}
		for start := 0; start+len(p.Bytes) <= len(data); {
			if !p.matchByte(anchor, data[start+anchor]) {
				if fullByteAnchor {
					rel := bytes.IndexByte(data[start+anchor+1:], anchorByte)
					if rel < 0 {
						break
					}
					start += rel + 1
				} else {
					start++
				}
				continue
			}
			if p.matchAt(data, start) {
				total++
				if maxStore > 0 && len(hits) < maxStore {
					hits = append(hits, uint64(sec.RVA)+uint64(start))
				}
			}
			start++
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i] < hits[j] })
	return hits, total, nil
}
