package httpapi

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"testing"
)

func httptestHeadGzip() *http.Request {
	r, _ := http.NewRequest(http.MethodHead, "http://127.0.0.1:8765/api/v1/catalog", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	return r
}

func TestCatalogAndProfilePrecomputedETagsAndGzip(t *testing.T) {
	srv := newTestServer(t, nil)

	prof := doReq(srv, "GET", "/api/v1/profile", "127.0.0.1:8765")
	profETag := prof.Header().Get("ETag")
	if profETag == "" || prof.Code != http.StatusOK {
		t.Fatalf("profile ETag=%q code=%d", profETag, prof.Code)
	}
	preq := newRequestWithHeader("/api/v1/profile", "If-None-Match", profETag)
	p304 := serveReq(srv, preq)
	if p304.Code != http.StatusNotModified || p304.Body.Len() != 0 || p304.Header().Get("ETag") != profETag {
		t.Fatalf("profile 304 mismatch: code=%d etag=%q", p304.Code, p304.Header().Get("ETag"))
	}

	plain := doReq(srv, "GET", "/api/v1/catalog", "127.0.0.1:8765")
	catETag := plain.Header().Get("ETag")
	if catETag == "" || plain.Code != http.StatusOK {
		t.Fatalf("catalog ETag=%q code=%d", catETag, plain.Code)
	}
	if !strings.Contains(plain.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("catalog Vary = %q, want Accept-Encoding", plain.Header().Get("Vary"))
	}
	if plain.Header().Get("Content-Encoding") != "" {
		t.Fatalf("unexpected Content-Encoding on identity: %q", plain.Header().Get("Content-Encoding"))
	}

	// gzip accepted (including wildcard and case-insensitive, q=0 rejected).
	for _, accept := range []string{"gzip", "GZIP", "br, *;q=0.5", "gzip;q=1"} {
		r := newRequestWithHeader("/api/v1/catalog", "Accept-Encoding", accept)
		rec := serveReq(srv, r)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("Accept-Encoding %q code=%d ce=%q", accept, rec.Code, rec.Header().Get("Content-Encoding"))
		}
		if rec.Header().Get("ETag") != catETag {
			t.Fatalf("gzip ETag %q != identity ETag %q", rec.Header().Get("ETag"), catETag)
		}
		zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
		if err != nil {
			t.Fatalf("gzip reader: %v", err)
		}
		dec, err := io.ReadAll(zr)
		_ = zr.Close()
		if err != nil || !bytes.Equal(dec, srv.catalogJSON) {
			t.Fatalf("decompressed catalog mismatch: err=%v len=%d want=%d", err, len(dec), len(srv.catalogJSON))
		}
	}

	for _, accept := range []string{"gzip;q=0", "gzip;q=0, *;q=1", "identity", "br"} {
		rec := serveReq(srv, newRequestWithHeader("/api/v1/catalog", "Accept-Encoding", accept))
		if rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("Accept-Encoding %q must not gzip", accept)
		}
	}

	// If-None-Match on gzip request -> 304, no body, ETag and Vary present, no Content-Encoding.
	r := newRequestWithHeader("/api/v1/catalog", "Accept-Encoding", "gzip")
	r.Header.Set("If-None-Match", catETag)
	rec304 := serveReq(srv, r)
	if rec304.Code != http.StatusNotModified || rec304.Body.Len() != 0 || rec304.Header().Get("ETag") != catETag {
		t.Fatalf("catalog 304: code=%d etag=%q len=%d", rec304.Code, rec304.Header().Get("ETag"), rec304.Body.Len())
	}
	if rec304.Header().Get("Content-Encoding") != "" || !strings.Contains(rec304.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("catalog 304 encoding/vary headers: %v", rec304.Header())
	}

	// HEAD with gzip mirrors headers with zero body.
	hr := httptestHeadGzip()
	hrec := serveReq(srv, hr)
	if hrec.Code != http.StatusOK || hrec.Body.Len() != 0 || hrec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("HEAD catalog gzip: code=%d len=%d ce=%q", hrec.Code, hrec.Body.Len(), hrec.Header().Get("Content-Encoding"))
	}
}
