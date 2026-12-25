package d2rradar

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

type listedPkg struct {
	ImportPath string
	Standard   bool
	Imports    []string
	Deps       []string
}

func runGoList(t *testing.T, args ...string) []listedPkg {
	t.Helper()
	base := []string{"list", "-mod=readonly"}
	cmd := exec.Command("go", append(base, args...)...)
	cmd.Env = append(cmd.Environ(), "GOFLAGS=-mod=readonly")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go %v failed: %v\n%s", args, err, out)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	var pkgs []listedPkg
	for dec.More() {
		var p listedPkg
		if err := dec.Decode(&p); err != nil {
			t.Fatalf("decode go list json: %v", err)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

func violationsFor(pkg string, direct, transitive []string, std map[string]bool, module string) []string {
	var out []string
	for _, imp := range direct {
		if std[imp] {
			continue
		}
		if imp == module || strings.HasPrefix(imp, module+"/") {
			continue
		}
		if imp == "golang.org/x/sys" || strings.HasPrefix(imp, "golang.org/x/sys/") {
			continue
		}
		out = append(out, pkg+" imports non-allowlisted dependency "+imp)
	}

	isSub := func(name string) bool { return impIn(name, direct) }
	forbidDirect := func(forbidden string) {
		if isSub(forbidden) {
			out = append(out, pkg+" has forbidden import edge -> "+forbidden)
		}
	}
	forbidTransitive := func(forbidden string) {
		if impIn(forbidden, transitive) {
			out = append(out, pkg+" has forbidden transitive dependency "+forbidden)
		}
	}

	switch pkg {
	case module + "/internal/httpapi":
		// Handlers must read the published store only, never live reader/winmem directly.
		forbidDirect(module + "/internal/reader")
		forbidDirect(module + "/internal/winmem")
	case module + "/internal/winmem", module + "/internal/profile":
		// Low-level/profile packages must not know about game reader, HTTP or service.
		for _, f := range []string{
			"net/http", module + "/internal/httpapi", module + "/internal/service",
			module + "/internal/reader", module + "/game", module + "/internal/game",
		} {
			forbidTransitive(f)
		}
		for _, tr := range transitive {
			if strings.HasSuffix(tr, "/game") || strings.Contains(tr, "/game/") {
				out = append(out, pkg+" has forbidden game dependency "+tr)
			}
		}
	}
	return out
}

func impIn(needle string, list []string) bool {
	for _, s := range list {
		if s == needle {
			return true
		}
	}
	return false
}

func TestArchitectureCheckerSynthetic(t *testing.T) {
	const mod = "d2rradar"
	std := map[string]bool{"context": true, "net/http": true, "os": true, "sync": true, "encoding/json": true}

	// Positive cases.
	if v := violationsFor(mod+"/internal/httpapi", []string{"context", "net/http", mod + "/internal/service", "golang.org/x/sys/windows"}, nil, std, mod); len(v) != 0 {
		t.Errorf("unexpected positive httpapi violations: %v", v)
	}
	if v := violationsFor(mod+"/internal/profile", []string{"context", "encoding/json"}, []string{"context", "encoding/json", "internal/abi"}, std, mod); len(v) != 0 {
		t.Errorf("unexpected positive profile violations: %v", v)
	}

	// Negative cases.
	negCases := []struct {
		pkg    string
		direct []string
		trans  []string
	}{
		{mod + "/internal/httpapi", []string{"net/http", mod + "/internal/reader"}, nil},
		{mod + "/internal/httpapi", []string{"net/http", mod + "/internal/winmem"}, nil},
		{mod + "/internal/httpapi", []string{"net/http", "github.com/some/external"}, nil},
		{mod + "/internal/profile", []string{"net/http"}, []string{"net/http"}},
		{mod + "/internal/winmem", []string{mod + "/internal/reader"}, []string{mod + "/internal/reader"}},
		{mod + "/internal/winmem", []string{mod + "/internal/service"}, []string{mod + "/internal/service"}},
		{mod + "/internal/profile", nil, []string{"example.com/evil/game/parser"}},
	}
	for i, tc := range negCases {
		if v := violationsFor(tc.pkg, tc.direct, tc.trans, std, mod); len(v) == 0 {
			t.Errorf("negative case %d (%+v) produced no violations", i, tc)
		}
	}
}

func TestArchitectureRealGraph(t *testing.T) {
	cmd := exec.Command("go", "list", "-mod=readonly", "-m", "-f", "{{.Path}}")
	cmd.Env = append(cmd.Environ(), "GOFLAGS=-mod=readonly")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list module path: %v\n%s", err, out)
	}
	modulePath := strings.TrimSpace(string(out))

	pkgs := runGoList(t, "-deps", "-json", "./cmd/d2rradar", "./internal/...")
	if len(pkgs) == 0 {
		t.Fatal("go list -deps returned no packages")
	}
	std := make(map[string]bool, len(pkgs))
	byPath := make(map[string]listedPkg, len(pkgs))
	for _, p := range pkgs {
		byPath[p.ImportPath] = p
		if p.Standard {
			std[p.ImportPath] = true
		}
	}

	wantPkgs := []string{
		modulePath + "/internal/profile",
		modulePath + "/internal/winmem",
		modulePath + "/internal/reader",
		modulePath + "/internal/service",
		modulePath + "/internal/httpapi",
		modulePath + "/cmd/d2rradar",
	}
	for _, wp := range wantPkgs {
		p, ok := byPath[wp]
		if !ok {
			t.Errorf("expected package %s missing from go list -deps", wp)
			continue
		}
		if v := violationsFor(p.ImportPath, p.Imports, p.Deps, std, modulePath); len(v) > 0 {
			for _, msg := range v {
				t.Error(msg)
			}
		}
	}
}
