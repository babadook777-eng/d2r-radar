package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"d2rradar/internal/httpapi"
	"d2rradar/internal/profile"
	"d2rradar/internal/reader"
	"d2rradar/internal/service"
)

type config struct {
	profilePath string
	catalogPath string
	profilesDir string
	listen      string
	pid         uint
	character   string
	interval    time.Duration
}

func parseFlags(args []string) (config, error) {
	fs := flag.NewFlagSet("d2rradar", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfg := config{}
	fs.StringVar(&cfg.profilePath, "profile", "", "force one runtime profile JSON path (requires -catalog)")
	fs.StringVar(&cfg.catalogPath, "catalog", "", "catalog for the forced runtime profile (requires -profile)")
	fs.StringVar(&cfg.profilesDir, "profiles", "profiles", "directory scanned for *.runtime.json when -profile is omitted")
	fs.StringVar(&cfg.listen, "listen", "127.0.0.1:8765", "loopback listen address (host:port)")
	fs.UintVar(&cfg.pid, "pid", 0, "optional target D2R process ID (0 = attach by name)")
	fs.StringVar(&cfg.character, "character", "", "optional character name preferred for main unit selection")
	fs.DurationVar(&cfg.interval, "interval", 500*time.Millisecond, "snapshot polling interval")
	if err := fs.Parse(args); err != nil {
		return config{}, err
	}
	if fs.NArg() != 0 {
		return config{}, errors.New("unexpected positional arguments")
	}
	if (cfg.profilePath == "") != (cfg.catalogPath == "") {
		return config{}, errors.New("-profile and -catalog must be specified together")
	}
	if cfg.pid > math.MaxUint32 {
		return config{}, errors.New("pid exceeds uint32 range")
	}
	if err := httpapi.ValidateListenAddr(cfg.listen); err != nil {
		return config{}, err
	}
	return cfg, nil
}

type profileCatalogBundle struct {
	profile *profile.Profile
	catalog []byte
}

func loadBundle(profilePath, catalogPath string) (profileCatalogBundle, error) {
	p, err := profile.Load(profilePath)
	if err != nil {
		return profileCatalogBundle{}, fmt.Errorf("load profile %s: %w", profilePath, err)
	}
	catalog, err := os.ReadFile(catalogPath)
	if err != nil {
		return profileCatalogBundle{}, fmt.Errorf("read catalog %s: %w", catalogPath, err)
	}
	return profileCatalogBundle{profile: p, catalog: catalog}, nil
}

func loadBundles(cfg config) ([]profileCatalogBundle, error) {
	if cfg.profilePath != "" {
		bundle, err := loadBundle(cfg.profilePath, cfg.catalogPath)
		if err != nil {
			return nil, err
		}
		return []profileCatalogBundle{bundle}, nil
	}
	entries, err := os.ReadDir(cfg.profilesDir)
	if err != nil {
		return nil, fmt.Errorf("read profiles directory: %w", err)
	}
	bundles := []profileCatalogBundle{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".runtime.json") {
			continue
		}
		profilePath := filepath.Join(cfg.profilesDir, entry.Name())
		catalogPath := filepath.Join(cfg.profilesDir, strings.TrimSuffix(entry.Name(), ".runtime.json")+".catalog.json")
		bundle, err := loadBundle(profilePath, catalogPath)
		if err != nil {
			return nil, err
		}
		bundles = append(bundles, bundle)
	}
	if len(bundles) == 0 {
		return nil, fmt.Errorf("no *.runtime.json profiles found in %s", cfg.profilesDir)
	}
	// Keep the newest bundled version as the pre-attach/default API identity.
	sort.Slice(bundles, func(i, j int) bool { return bundles[i].profile.Build > bundles[j].profile.Build })
	return bundles, nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "d2rradar:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	cfg, err := parseFlags(args)
	if err != nil {
		return err
	}
	bundles, err := loadBundles(cfg)
	if err != nil {
		return err
	}
	profiles := make([]*profile.Profile, 0, len(bundles))
	apiProfiles := make([]httpapi.ProfileCatalog, 0, len(bundles))
	for _, bundle := range bundles {
		profiles = append(profiles, bundle.profile)
		apiProfiles = append(apiProfiles, httpapi.ProfileCatalog{Profile: bundle.profile, Catalog: bundle.catalog})
	}
	r, err := reader.NewMulti(profiles, cfg.character, uint32(cfg.pid))
	if err != nil {
		return fmt.Errorf("create reader: %w", err)
	}
	w := service.NewWorker(r, cfg.interval)
	w.Start(ctx)
	defer w.Close()

	srvHandler, err := httpapi.New(httpapi.Config{
		Profiles:   apiProfiles,
		Store:      w,
		ListenAddr: cfg.listen,
	})
	if err != nil {
		return err
	}
	ln, err := httpapi.Listen(cfg.listen)
	if err != nil {
		return err
	}
	srvHandler.SetListenAddr(ln.Addr().String())

	hs := httpapi.NewHTTPServer(ln.Addr().String(), srvHandler)
	serveErr := make(chan error, 1)
	go func() {
		err := hs.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		serveErr <- err
	}()

	select {
	case <-ctx.Done():
		shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := hs.Shutdown(shCtx); err != nil {
			_ = hs.Close()
		}
		<-serveErr
		return nil
	case err := <-serveErr:
		_ = ln.Close()
		return err
	}
}
