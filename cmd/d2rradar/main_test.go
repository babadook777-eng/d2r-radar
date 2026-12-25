package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseFlagsDefaults(t *testing.T) {
	cfg, err := parseFlags(nil)
	if err != nil {
		t.Fatalf("parseFlags: %v", err)
	}
	if cfg.profilePath != "" || cfg.catalogPath != "" || cfg.profilesDir != "profiles" ||
		cfg.listen != "127.0.0.1:8765" ||
		cfg.pid != 0 || cfg.character != "" || cfg.interval != 500*time.Millisecond {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadBundlesDiscoversBothVersions(t *testing.T) {
	bundles, err := loadBundles(config{profilesDir: filepath.Join("..", "..", "profiles")})
	if err != nil {
		t.Fatal(err)
	}
	if len(bundles) != 2 {
		t.Fatalf("discovered %d profiles, want 2", len(bundles))
	}
	if bundles[0].profile.Build != "3.4.95041" || bundles[1].profile.Build != "3.4.95032" {
		t.Fatalf("unexpected profile order: %s, %s", bundles[0].profile.Build, bundles[1].profile.Build)
	}
	for _, bundle := range bundles {
		if len(bundle.catalog) == 0 || bundle.catalog[0] != '{' {
			t.Fatalf("%s catalog is missing or invalid", bundle.profile.Build)
		}
	}
}

func TestLoadBundlesExplicitProfileDisablesDiscovery(t *testing.T) {
	root := filepath.Join("..", "..")
	bundles, err := loadBundles(config{
		profilePath: filepath.Join(root, "profiles", "3.4.95032.runtime.json"),
		catalogPath: filepath.Join(root, "profiles", "3.4.95032.catalog.json"),
		profilesDir: filepath.Join(root, "profiles"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bundles) != 1 || bundles[0].profile.Build != "3.4.95032" {
		t.Fatalf("explicit profile was not preserved: %+v", bundles)
	}
}

func TestParseFlagsRequiresMatchingExplicitPair(t *testing.T) {
	for _, args := range [][]string{{"-profile", "custom.json"}, {"-catalog", "custom-catalog.json"}} {
		if _, err := parseFlags(args); err == nil {
			t.Fatalf("parseFlags(%v) succeeded, want error", args)
		}
	}
}

func TestRunRejectsBadInputs(t *testing.T) {
	root := "../.."
	prof := filepath.Join(root, "profiles", "3.4.95041.runtime.json")
	cat := filepath.Join(root, "profiles", "3.4.95041.catalog.json")
	cases := [][]string{
		{"-profile", prof, "-catalog", cat, "-listen", "0.0.0.0:8765"},
		{"-profile", prof, "-catalog", cat, "-listen", ":8765"},
		{"-profile", filepath.Join(t.TempDir(), "missing.json"), "-catalog", cat, "-listen", "127.0.0.1:0"},
		{"-profile", prof, "-catalog", filepath.Join(t.TempDir(), "missing-cat.json"), "-listen", "127.0.0.1:0"},
	}
	for _, args := range cases {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := run(ctx, args)
		cancel()
		if err == nil {
			t.Errorf("run(%v) succeeded, want error", args)
		}
	}
}

func TestRunStartsWithoutD2RAndShutsDownGracefully(t *testing.T) {
	root := "../.."
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		// Use this test process's PID so the reader never attaches to a real D2R instance on the host.
		done <- run(ctx, []string{
			"-profiles", filepath.Join(root, "profiles"), "-listen", addr,
			"-interval", "100ms", "-pid", fmt.Sprint(os.Getpid()),
		})
	}()

	client := &http.Client{Timeout: 500 * time.Millisecond}
	base := "http://" + addr
	healthOK := false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get(base + "/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				healthOK = true
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !healthOK {
		cancel()
		<-done
		t.Fatal("server did not start /health without D2R")
	}

	// No D2R running: snapshot endpoint must return 503 (or 200 stale only after success).
	resp, err := client.Get(base + "/api/v1/snapshot")
	if err != nil {
		t.Fatalf("snapshot request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("snapshot without game status = %d, want 503", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("graceful run returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not exit after context cancel")
	}
	fmt.Println("graceful shutdown ok")
}
