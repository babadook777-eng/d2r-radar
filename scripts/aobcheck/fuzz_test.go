package main

import "testing"

func FuzzParsePatternAndFind(f *testing.F) {
	f.Add("48 03 C7 ?? ?? 66", "00 00 00 48 03 C7 AA BB 66 48 03 C7 11 22 66")
	f.Add("?? ?? ?? ??", "de ad be ef ca fe")
	f.Add("", "")
	f.Add("GG 12", "12 34")

	f.Fuzz(func(t *testing.T, patternHex, hayHex string) {
		if len(patternHex) > 4096 || len(hayHex) > 32768 {
			return
		}
		pat, mask, err := ParsePattern(patternHex)
		if err != nil {
			return
		}
		// Build a byte haystack derived deterministically from hayHex so arbitrary strings map to bytes.
		hay := make([]byte, 0, len(hayHex)/2+1)
		for i := 0; i+1 < len(hayHex); i += 2 {
			hay = append(hay, byte(hayHex[i])^byte(hayHex[i+1])<<1)
		}
		const maxHits = 32
		hits := FindAll(hay, pat, mask, maxHits)
		if len(hits) > maxHits {
			t.Fatalf("got %d hits, exceeds maxHits %d", len(hits), maxHits)
		}
		for i, h := range hits {
			if h < 0 || h+len(pat) > len(hay) {
				t.Fatalf("hit %d out of range: idx=%d hay=%d pat=%d", i, h, len(hay), len(pat))
			}
			if i > 0 && h <= hits[i-1] {
				t.Fatalf("hits not strictly increasing: %v", hits)
			}
			for j := range pat {
				if mask[j] != 0 && hay[h+j] != pat[j] {
					t.Fatalf("hit at %d fails byte check at offset %d", h, j)
				}
			}
		}
	})
}
