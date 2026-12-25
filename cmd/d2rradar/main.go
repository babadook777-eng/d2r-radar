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
	listen      string
	pid         uint
	character   string
	interval    time.Duration
}

func parseFlags(args []string) (config, error) {
	fs := flag.NewFlagSet("d2rradar", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfg := config{}
	fs.StringVar(&cfg.profilePath, "profile", "profiles/3.4.95041.runtime.json", "runtime profile JSON path")
	fs.StringVar(&cfg.catalogPath, "catalog", "profiles/3.4.95041.catalog.json", "reference catalog JSON path")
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
	if cfg.pid > math.MaxUint32 {
		return config{}, errors.New("pid exceeds uint32 range")
	}
	if err := httpapi.ValidateListenAddr(cfg.listen); err != nil {
		return config{}, err
	}
	return cfg, nil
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
	p, err := profile.Load(cfg.profilePath)
	if err != nil {
		return fmt.Errorf("load profile: %w", err)
	}
	catalog, err := os.ReadFile(cfg.catalogPath)
	if err != nil {
		return fmt.Errorf("read catalog: %w", err)
	}
	r, err := reader.New(p, cfg.character, uint32(cfg.pid))
	if err != nil {
		return fmt.Errorf("create reader: %w", err)
	}
	w := service.NewWorker(r, cfg.interval)
	w.Start(ctx)
	defer w.Close()

	srvHandler, err := httpapi.New(httpapi.Config{
		Profile:    p,
		Catalog:    catalog,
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
