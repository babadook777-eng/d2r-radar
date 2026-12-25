package httpapi

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"d2rradar/internal/profile"
	"d2rradar/internal/reader"
	"d2rradar/internal/service"
)

type mutableStore struct {
	mu   sync.RWMutex
	st   service.Status
	snap *reader.Snapshot
}

func (m *mutableStore) Status() service.Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.st
}

func (m *mutableStore) Snapshot() *reader.Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snap
}

func (m *mutableStore) setSnapshot(snap *reader.Snapshot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.snap = snap
}

func loadVersionPair(t *testing.T, build string) ProfileCatalog {
	t.Helper()
	p, err := profile.Load("../../profiles/" + build + ".runtime.json")
	if err != nil {
		t.Fatalf("load profile %s: %v", build, err)
	}
	cat, err := os.ReadFile("../../profiles/" + build + ".catalog.json")
	if err != nil {
		t.Fatalf("read catalog %s: %v", build, err)
	}
	return ProfileCatalog{Profile: p, Catalog: cat}
}

func TestMultiVersionSelectionAndETags(t *testing.T) {
	p41 := loadVersionPair(t, "3.4.95041")
	p32 := loadVersionPair(t, "3.4.95032")
	store := &mutableStore{}
	srv, err := New(Config{
		Profiles:   []ProfileCatalog{p41, p32},
		Store:      store,
		ListenAddr: "127.0.0.1:8765",
	})
	if err != nil {
		t.Fatalf("New multi-version: %v", err)
	}

	assertActive := func(wantBuild, wantSize string) (profETag, catETag string) {
		t.Helper()
		hc := doReq(srv, http.MethodGet, "/health", "127.0.0.1:8765")
		if hc.Code != http.StatusOK {
			t.Fatalf("/health status=%d", hc.Code)
		}
		hm := decodeMap(t, hc.Body.Bytes())
		if hm["build"] != wantBuild || hm["fileVersion"] != wantBuild {
			t.Errorf("/health identity = build:%v fileVersion:%v, want %s", hm["build"], hm["fileVersion"], wantBuild)
		}

		pr := doReq(srv, http.MethodGet, "/api/v1/profile", "127.0.0.1:8765")
		if pr.Code != http.StatusOK {
			t.Fatalf("/api/v1/profile status=%d", pr.Code)
		}
		pm := decodeMap(t, pr.Body.Bytes())
		if pm["build"] != wantBuild || pm["fileVersion"] != wantBuild || pm["sizeOfImage"] != wantSize {
			t.Errorf("profile = build:%v fileVersion:%v sizeOfImage:%v, want %s/%s/%s",
				pm["build"], pm["fileVersion"], pm["sizeOfImage"], wantBuild, wantBuild, wantSize)
		}
		profETag = pr.Header().Get("ETag")
		if profETag == "" {
			t.Errorf("profile ETag missing")
		}

		cr := doReq(srv, http.MethodGet, "/api/v1/catalog", "127.0.0.1:8765")
		if cr.Code != http.StatusOK {
			t.Fatalf("/api/v1/catalog status=%d", cr.Code)
		}
		cm := decodeMap(t, cr.Body.Bytes())
		mi, _ := cm["moduleIdentity"].(map[string]any)
		if mi == nil || mi["build"] != wantBuild {
			t.Errorf("catalog moduleIdentity = %v, want build %s", cm["moduleIdentity"], wantBuild)
		}
		catETag = cr.Header().Get("ETag")
		if catETag == "" {
			t.Errorf("catalog ETag missing")
		}
		return profETag, catETag
	}

	// Before any snapshot: first entry (3.4.95041) is default.
	pETag41, cETag41 := assertActive("3.4.95041", "0x279b000")

	// Snapshot with 3.4.95032 selects 3.4.95032.
	store.setSnapshot(&reader.Snapshot{Build: "3.4.95032"})
	pETag32, cETag32 := assertActive("3.4.95032", "0x279c000")
	if pETag32 == pETag41 || cETag32 == cETag41 {
		t.Fatalf("ETags not version-specific: profile %s/%s catalog %s/%s", pETag41, pETag32, cETag41, cETag32)
	}

	// Old If-None-Match from 95041 must NOT yield 304 while on 95032.
	req, _ := http.NewRequest(http.MethodGet, "/api/v1/profile", nil)
	req.Host = "127.0.0.1:8765"
	req.Header.Set("If-None-Match", pETag41)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("stale profile ETag got status %d, want 200", rec.Code)
	}

	// Gzip catalog matches active version and ETag.
	greq, _ := http.NewRequest(http.MethodGet, "/api/v1/catalog", nil)
	greq.Host = "127.0.0.1:8765"
	greq.Header.Set("Accept-Encoding", "gzip")
	grec := httptest.NewRecorder()
	srv.ServeHTTP(grec, greq)
	if grec.Code != http.StatusOK || grec.Header().Get("Content-Encoding") != "gzip" || grec.Header().Get("ETag") != cETag32 {
		t.Fatalf("gzip catalog mismatch: code=%d enc=%q etag=%q", grec.Code, grec.Header().Get("Content-Encoding"), grec.Header().Get("ETag"))
	}
	gz, err := gzip.NewReader(bytes.NewReader(grec.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	raw, err := io.ReadAll(gz)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	if mi := decodeMap(t, raw)["moduleIdentity"].(map[string]any); mi["build"] != "3.4.95032" {
		t.Fatalf("gzip catalog build = %v", mi["build"])
	}

	// Conditional request with matching active ETag yields 304.
	creq, _ := http.NewRequest(http.MethodGet, "/api/v1/catalog", nil)
	creq.Host = "127.0.0.1:8765"
	creq.Header.Set("If-None-Match", cETag32)
	crec := httptest.NewRecorder()
	srv.ServeHTTP(crec, creq)
	if crec.Code != http.StatusNotModified {
		t.Fatalf("matching catalog ETag got %d, want 304", crec.Code)
	}

	// Switch back to 3.4.95041.
	store.setSnapshot(&reader.Snapshot{Build: "3.4.95041"})
	if gotP, gotC := assertActive("3.4.95041", "0x279b000"); gotP != pETag41 || gotC != cETag41 {
		t.Fatalf("ETags after switch back = %s/%s, want %s/%s", gotP, gotC, pETag41, cETag41)
	}

	// Unknown build and nil snapshot fall back to default (first entry).
	store.setSnapshot(&reader.Snapshot{Build: "3.4.99999"})
	assertActive("3.4.95041", "0x279b000")
	store.setSnapshot(nil)
	assertActive("3.4.95041", "0x279b000")

	// First entry wins as default regardless of build ordering.
	srv32First, err := New(Config{
		Profiles:   []ProfileCatalog{p32, p41},
		Store:      store,
		ListenAddr: "127.0.0.1:8765",
	})
	if err != nil {
		t.Fatalf("New reversed: %v", err)
	}
	hm := decodeMap(t, doReq(srv32First, http.MethodGet, "/health", "127.0.0.1:8765").Body.Bytes())
	if hm["build"] != "3.4.95032" {
		t.Fatalf("reversed default build = %v, want 3.4.95032", hm["build"])
	}
}

func TestMultiVersionValidation(t *testing.T) {
	p41 := loadVersionPair(t, "3.4.95041")
	p32 := loadVersionPair(t, "3.4.95032")
	base := func() Config {
		return Config{Profiles: []ProfileCatalog{p41, p32}, Store: &fakeStore{}, ListenAddr: "127.0.0.1:8765"}
	}
	if _, err := New(base()); err != nil {
		t.Fatalf("valid multi config rejected: %v", err)
	}

	dup := base()
	dup.Profiles = []ProfileCatalog{p41, p41}
	if _, err := New(dup); err == nil {
		t.Fatal("duplicate builds accepted")
	}

	nilProf := base()
	nilProf.Profiles = []ProfileCatalog{{Profile: nil, Catalog: p41.Catalog}}
	if _, err := New(nilProf); err == nil {
		t.Fatal("nil profile in Profiles accepted")
	}

	badCat := base()
	badCat.Profiles = []ProfileCatalog{{Profile: p41.Profile, Catalog: []byte("[]")}}
	if _, err := New(badCat); err == nil {
		t.Fatal("non-object catalog in Profiles accepted")
	}

	// When Profiles is non-empty, single Profile/Catalog fields are not required.
	// When empty, nil top-level Profile is still rejected (existing behavior).
	singleNil := base()
	singleNil.Profiles = nil
	singleNil.Profile = nil
	singleNil.Catalog = p41.Catalog
	if _, err := New(singleNil); err == nil {
		t.Fatal("empty Profiles with nil Profile accepted")
	}
}
