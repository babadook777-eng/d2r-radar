package recovery

import (
	"encoding/json"
	"math/rand"
	"testing"

	"d2rradar/internal/profile"
)

func TestParsePEMutationNeverPanics(t *testing.T) {
	seed := buildSynthPE(t, synthPEOpts{fileVersion: "3.4.95041"})
	rng := rand.New(rand.NewSource(42))
	for i := 0; i < 500; i++ {
		b := append([]byte(nil), seed...)
		for j := 0; j < 1+i%8; j++ {
			off := rng.Intn(len(b))
			b[off] ^= byte(1 << uint(rng.Intn(8)))
		}
		// Occasionally truncate as well.
		if i%10 == 0 {
			b = b[:rng.Intn(len(b))]
		}
		_, _ = ParsePE(b) // must return error or image, never panic
	}
}

func TestRecoverMaxHitSamplesCap(t *testing.T) {
	text := make([]byte, 0x1000)
	for _, off := range []int{0x100, 0x200, 0x300} {
		copy(text[off:], []byte{0xDE, 0xAD, 0xBE, 0xEF})
	}
	exe := buildSynthPE(t, synthPEOpts{
		sizeOfImage: 0x10000, fileVersion: "3.4.95041",
		sections: []synthSection{{name: ".text", rva: 0x1000, vsize: 0x1000, raw: text, chars: testTextChars}},
	})
	profJSON := synthProfileJSON(t, 0x10000, map[string]profile.Global{
		"UnitTable": gAvail(0x5000, "direct"),
	})
	catJSON, _ := json.Marshal(map[string]any{
		"aobSignatures": []map[string]any{
			{"name": "UnitTable", "patternHex": "DE AD BE EF", "formula": "u32@rva+0", "evidence": "aob_rip_target_verified"},
		},
	})
	rep, _, err := Recover(exe, profJSON, catJSON, Options{MaxHitSamples: 1})
	if err != nil {
		t.Fatal(err)
	}
	r := findResult(t, rep, "UnitTable")
	if r.HitCount != 3 || len(r.HitRvas) != 1 || r.Status != "ambiguous" {
		t.Fatalf("expected exact HitCount=3 with 1 sampled RVA: %+v", r)
	}
}
