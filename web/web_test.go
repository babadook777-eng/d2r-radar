package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

func TestEmbeddedAssetsCompleteAndSelfContained(t *testing.T) {
	for _, name := range []string{"index.html", "styles.css", "app.js"} {
		info, err := fs.Stat(Assets, name)
		if err != nil {
			t.Fatalf("embedded file %s missing: %v", name, err)
		}
		if info.Size() == 0 {
			t.Fatalf("embedded file %s is empty", name)
		}
		data, err := fs.ReadFile(Assets, name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		text := string(data)
		if strings.Contains(text, "http://") || strings.Contains(text, "https://") {
			t.Errorf("%s contains external URL reference (runtime assets must be local)", name)
		}
		if name == "styles.css" {
			for _, forbidden := range []string{"linear-gradient", "radial-gradient", "backdrop-filter"} {
				if strings.Contains(text, forbidden) {
					t.Errorf("styles.css uses forbidden visual effect %q", forbidden)
				}
			}
		}
		if name == "app.js" {
			for _, forbidden := range []string{".innerHTML", ".outerHTML", "document.write(", "insertAdjacentHTML", "eval("} {
				if strings.Contains(text, forbidden) {
					t.Errorf("app.js uses unsafe DOM/JS API %q", forbidden)
				}
			}
		}
	}

	index, _ := fs.ReadFile(Assets, "index.html")
	idx := string(index)
	for _, want := range []string{`lang="ru"`, `href="./styles.css"`, `src="./app.js"`, `id="main"`} {
		if !strings.Contains(idx, want) {
			t.Errorf("index.html missing %q", want)
		}
	}
}

func TestHandlerServesEmbeddedIndexAndAssets(t *testing.T) {
	srv := Handler()
	for _, tc := range []struct {
		path string
		want string
	}{
		{"/", "<html"},
		{"/styles.css", "--parchment"},
		{"/app.js", "startApp"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s status = %d, want 200", tc.path, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("GET %s body missing %q", tc.path, tc.want)
		}
	}
}

func TestJavaScriptSyntaxWhenNodeAvailable(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; skipping node --check")
	}
	out, err := exec.Command(node, "--check", "app.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node --check app.js failed: %v\n%s", err, out)
	}
}
