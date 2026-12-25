package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"d2rradar/internal/profile"
	"d2rradar/internal/service"
)

const (
	DefaultLimit = 256
	MaxLimit     = 1024
)

// Config configures the read-only loopback HTTP server.
type Config struct {
	Profile    *profile.Profile
	Catalog    []byte
	Store      service.Store
	ListenAddr string // loopback host:port; port 0 disables strict Host port matching (tests)
	Build      string // optional build/version label exposed in /health
}

// Server is a read-only http.Handler enforcing loopback Host allowlist and security headers.
type Server struct {
	profile     *profile.Profile
	catalogJSON []byte
	store       service.Store
	build       string

	mu       sync.RWMutex
	hostPort string // expected Host port; "" or "0" allows any port on a loopback host
}

// New validates inputs and returns a ready-to-use handler. It performs no network IO.
func New(cfg Config) (*Server, error) {
	if cfg.Profile == nil {
		return nil, errors.New("profile is nil")
	}
	if err := cfg.Profile.Validate(); err != nil {
		return nil, errors.New("profile validation failed")
	}
	if cfg.Store == nil {
		return nil, errors.New("store is nil")
	}
	trimmed := bytes.TrimSpace(cfg.Catalog)
	if len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(trimmed) {
		return nil, errors.New("catalog must be a valid JSON object")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, trimmed); err != nil {
		return nil, errors.New("catalog JSON invalid")
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = "127.0.0.1:8765"
	}
	if err := ValidateListenAddr(cfg.ListenAddr); err != nil {
		return nil, err
	}
	_, port, _ := net.SplitHostPort(cfg.ListenAddr)
	return &Server{
		profile:     cfg.Profile,
		catalogJSON: compact.Bytes(),
		store:       cfg.Store,
		build:       cfg.Build,
		hostPort:    port,
	}, nil
}

// SetListenAddr updates the expected Host port (useful after binding an ephemeral port 0).
func (s *Server) SetListenAddr(addr string) {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.hostPort = port
	s.mu.Unlock()
}

// ValidateListenAddr allows only loopback host:port bindings (127.0.0.1, ::1, localhost).
func ValidateListenAddr(addr string) error {
	if addr == "" {
		return errors.New("listen address is empty")
	}
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil || host == "" || portStr == "" {
		return errors.New("listen address must be loopback host:port")
	}
	if !isLoopbackHost(host) {
		return errors.New("listen host must be loopback (127.0.0.1, ::1 or localhost)")
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p < 0 || p > 65535 {
		return errors.New("listen port must be numeric in range 0..65535")
	}
	return nil
}

// Listen binds a validated loopback TCP address.
func Listen(addr string) (net.Listener, error) {
	if err := ValidateListenAddr(addr); err != nil {
		return nil, err
	}
	return net.Listen("tcp", addr)
}

// NewHTTPServer builds an *http.Server with explicit header/idle timeouts and header size cap.
func NewHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
}

type headWriter struct{ http.ResponseWriter }

func (h headWriter) Write(b []byte) (int, error) { return len(b), nil }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Never emit CORS headers. Suppress body for HEAD at the writer level.
	if r.Method == http.MethodHead {
		w = headWriter{w}
	}

	if !s.hostAllowed(r.Host) {
		writeError(w, http.StatusForbidden, "forbidden_host", "request host is not allowed")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed; use GET or HEAD")
		return
	}

	switch r.URL.Path {
	case "/health":
		s.handleHealth(w, r)
	case "/api/v1/profile":
		s.handleProfile(w)
	case "/api/v1/catalog":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(s.catalogJSON)
	case "/api/v1/snapshot":
		s.handleSnapshot(w, r)
	case "/api/v1/units":
		s.handleUnits(w, r)
	case "/api/v1/openapi.json":
		s.handleOpenAPI(w)
	default:
		writeError(w, http.StatusNotFound, "not_found", "route not found")
	}
}

func (s *Server) hostAllowed(reqHost string) bool {
	host, port, ok := splitRequestHost(reqHost)
	if !ok || !isLoopbackHost(host) {
		return false
	}
	s.mu.RLock()
	expected := s.hostPort
	s.mu.RUnlock()
	if expected != "" && expected != "0" {
		return port == expected
	}
	if port != "" {
		p, err := strconv.Atoi(port)
		return err == nil && p >= 1 && p <= 65535
	}
	return true
}

func splitRequestHost(h string) (host, port string, ok bool) {
	if h == "" {
		return "", "", false
	}
	if strings.HasPrefix(h, "[") {
		if hh, pp, err := net.SplitHostPort(h); err == nil {
			return hh, pp, true
		}
		if strings.HasSuffix(h, "]") {
			return h[1 : len(h)-1], "", true
		}
		return "", "", false
	}
	if hh, pp, err := net.SplitHostPort(h); err == nil {
		return hh, pp, true
	}
	if strings.Contains(h, ":") {
		// Bare IPv6 literal such as ::1 is allowed without a port.
		if ip := net.ParseIP(h); ip != nil {
			return h, "", true
		}
		return "", "", false
	}
	return h, "", true
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type errorEnvelope struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, errorEnvelope{Error: errorBody{Code: code, Message: msg}})
}

func parseLimit(q url.Values) (int, error) {
	vals, ok := q["limit"]
	if !ok {
		return DefaultLimit, nil
	}
	if len(vals) != 1 || !isDigits(vals[0]) {
		return 0, errors.New("invalid limit")
	}
	n, err := strconv.Atoi(vals[0])
	if err != nil || n < 1 || n > MaxLimit {
		return 0, fmt.Errorf("limit must be 1..%d", MaxLimit)
	}
	return n, nil
}

func parseUnitType(raw string) (uint32, error) {
	if !isDigits(raw) {
		return 0, errors.New("invalid type")
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > 5 {
		return 0, errors.New("type out of range")
	}
	return uint32(n), nil
}

func parseTypes(q url.Values) (map[uint32]bool, error) {
	vals, ok := q["types"]
	if !ok {
		return nil, nil
	}
	if len(vals) != 1 || vals[0] == "" {
		return nil, errors.New("invalid types")
	}
	out := make(map[uint32]bool)
	for _, part := range strings.Split(vals[0], ",") {
		t, err := parseUnitType(part)
		if err != nil {
			return nil, errors.New("invalid types")
		}
		out[t] = true
	}
	return out, nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
