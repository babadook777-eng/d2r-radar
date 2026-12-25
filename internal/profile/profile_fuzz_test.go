package profile

import (
	"encoding/json"
	"os"
	"sync"
	"testing"
)

var (
	fuzzValidOnce sync.Once
	fuzzValidJSON []byte
	fuzzLoadErr   error
)

func fuzzSeedProfileBytes() []byte {
	fuzzValidOnce.Do(func() {
		fuzzValidJSON, fuzzLoadErr = os.ReadFile("../../profiles/3.4.95041.runtime.json")
	})
	if fuzzLoadErr != nil {
		return []byte(`{"schemaVersion":1}`)
	}
	return fuzzValidJSON
}

func FuzzParseProfile(f *testing.F) {
	valid := fuzzSeedProfileBytes()
	f.Add(valid)
	f.Add([]byte(`{"schemaVersion":1,"kind":"d2rradar.runtimeProfile"}`))
	f.Add([]byte(`null`))
	f.Add([]byte(`{}`))

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 2<<20 {
			return
		}
		p, err := Parse(data)
		if err != nil {
			return
		}
		if err := p.Validate(); err != nil {
			t.Fatalf("Parse succeeded on invalid profile: %v", err)
		}
		encoded, err := json.Marshal(p)
		if err != nil {
			t.Fatalf("marshal parsed profile: %v", err)
		}
		p2, err := Parse(encoded)
		if err != nil {
			t.Fatalf("round-trip Parse failed: %v", err)
		}
		if p2.Build != p.Build || p2.SizeOfImage != p.SizeOfImage {
			t.Fatalf("round-trip changed identity: %+v vs %+v", p2, p)
		}
	})
}

func FuzzParseHex(f *testing.F) {
	for _, s := range []string{"0x0", "0x1ebd5f0", "0xFFFFFFFFFFFFFFFF", "0x10000000000000000", "0X10", "0x", "", "12", "0xzz"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 256 {
			return
		}
		v, err := ParseHex(s)
		if err != nil {
			return
		}
		again, err := ParseHex(jsonHexRoundTrip(t, v))
		if err != nil || again != v {
			t.Fatalf("hex round-trip failed for %q -> %d -> %d (%v)", s, v, again, err)
		}
	})
}

func jsonHexRoundTrip(t *testing.T, v uint64) string {
	t.Helper()
	b, err := Hex(v).MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("unmarshal hex string: %v", err)
	}
	return s
}
