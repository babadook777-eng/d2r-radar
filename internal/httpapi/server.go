package httpapi

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"d2rradar/internal/profile"
	"d2rradar/internal/service"
	"d2rradar/web"
)

const (
	DefaultLimit           = 256
	MaxLimit               = 1024
	DefaultSSEWriteTimeout = 5 * time.Second
	DefaultSSEMaxClients   = 8
)

type profileResponse struct {
	SchemaVersion int    `json:"schemaVersion"`
	Kind          string `json:"kind"`
	Build         string `json:"build"`
	FileVersion   string `json:"fileVersion"`
	ProcessName   string `json:"processName"`
	ModuleName    string `json:"moduleName"`
	SizeOfImage   string `json:"sizeOfImage"`
}

func newProfileResponse(p *profile.Profile) profileResponse {
	return profileResponse{
		SchemaVersion: p.SchemaVersion,
		Kind:          p.Kind,
		Build:         p.Build,
		FileVersion:   p.FileVersion,
		ProcessName:   p.ProcessName,
		ModuleName:    p.ModuleName,
		SizeOfImage:   fmt.Sprintf("0x%x", uint64(p.SizeOfImage)),
	}
}

// ProfileCatalog pairs a runtime profile with its serialized catalog JSON.
type ProfileCatalog struct {
	Profile *profile.Profile
	Catalog []byte
}

// Config configures the read-only loopback HTTP server.
type Config struct {
	Profile *profile.Profile
	Catalog []byte
	// Profiles optionally configures multiple build-specific bundles keyed by Profile.Build.
	// When empty, Profile/Catalog are used. The first entry is the default bundle.
	Profiles   []ProfileCatalog
	Store      service.Store
	ListenAddr string // loopback host:port; port 0 disables strict Host port matching (tests)
	Build      string // optional build/version label exposed in /health
	// SSEPollInterval is how often /api/v1/events checks the published store (default 100ms).
	SSEPollInterval time.Duration
	// SSEHeartbeat is the SSE comment heartbeat interval (default 15s).
	SSEHeartbeat time.Duration
	// SSEWriteTimeout bounds each SSE Write/Flush deadline (default 5s).
	SSEWriteTimeout time.Duration
	// SSEMaxClients caps concurrent SSE GET streams (default 8; HEAD is uncounted).
	SSEMaxClients int
}

// profileBundle holds precomputed serialized responses for one profile build.
type profileBundle struct {
	profile     *profile.Profile
	catalogJSON []byte
	catalogGzip []byte
	catalogETag string
	profileJSON []byte
	profileETag string
}

// Server is a read-only http.Handler enforcing loopback Host allowlist and security headers.
type Server struct {
	bundles       map[string]*profileBundle
	defaultBundle *profileBundle
	catalogJSON   []byte // default bundle catalog, retained for package compatibility
	store         service.Store
	build         string
	dashboard     http.Handler

	mu       sync.RWMutex
	hostPort string // expected Host port; "" or "0" allows any port on a loopback host

	ssePoll         time.Duration
	sseHeartbeat    time.Duration
	sseWriteTimeout time.Duration
	sseMaxClients   int64
	sseDone         chan struct{}
	sseClose        sync.Once
	sseActive       atomic.Int64
}

// New validates inputs and returns a ready-to-use handler. It performs no network IO.
func New(cfg Config) (*Server, error) {
	if cfg.Store == nil {
		return nil, errors.New("store is nil")
	}
	entries := cfg.Profiles
	if len(entries) == 0 {
		entries = []ProfileCatalog{{Profile: cfg.Profile, Catalog: cfg.Catalog}}
	}
	bundles := make(map[string]*profileBundle, len(entries))
	var defaultBundle *profileBundle
	for _, entry := range entries {
		b, err := newProfileBundle(entry.Profile, entry.Catalog)
		if err != nil {
			return nil, err
		}
		if _, exists := bundles[b.profile.Build]; exists {
			return nil, fmt.Errorf("duplicate profile build %q", b.profile.Build)
		}
		bundles[b.profile.Build] = b
		if defaultBundle == nil {
			defaultBundle = b
		}
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = "127.0.0.1:8765"
	}
	if err := ValidateListenAddr(cfg.ListenAddr); err != nil {
		return nil, err
	}
	_, port, _ := net.SplitHostPort(cfg.ListenAddr)
	poll := cfg.SSEPollInterval
	if poll <= 0 {
		poll = 100 * time.Millisecond
	}
	hb := cfg.SSEHeartbeat
	if hb <= 0 {
		hb = 15 * time.Second
	}
	wt := cfg.SSEWriteTimeout
	if wt <= 0 {
		wt = DefaultSSEWriteTimeout
	}
	maxClients := cfg.SSEMaxClients
	if maxClients <= 0 {
		maxClients = DefaultSSEMaxClients
	}
	return &Server{
		bundles:         bundles,
		defaultBundle:   defaultBundle,
		catalogJSON:     defaultBundle.catalogJSON,
		store:           cfg.Store,
		build:           cfg.Build,
		dashboard:       web.Handler(),
		hostPort:        port,
		ssePoll:         poll,
		sseHeartbeat:    hb,
		sseWriteTimeout: wt,
		sseMaxClients:   int64(maxClients),
		sseDone:         make(chan struct{}),
	}, nil
}

func newProfileBundle(p *profile.Profile, catalog []byte) (*profileBundle, error) {
	if p == nil {
		return nil, errors.New("profile is nil")
	}
	if err := p.Validate(); err != nil {
		return nil, errors.New("profile validation failed")
	}
	trimmed := bytes.TrimSpace(catalog)
	if len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(trimmed) {
		return nil, errors.New("catalog must be a valid JSON object")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, trimmed); err != nil {
		return nil, errors.New("catalog JSON invalid")
	}
	profJSON, err := json.Marshal(newProfileResponse(p))
	if err != nil {
		return nil, errors.New("profile encoding failed")
	}
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	if _, err := gz.Write(compact.Bytes()); err != nil {
		return nil, errors.New("catalog gzip failed")
	}
	if err := gz.Close(); err != nil {
		return nil, errors.New("catalog gzip failed")
	}
	return &profileBundle{
		profile:     p,
		catalogJSON: compact.Bytes(),
		catalogGzip: gzBuf.Bytes(),
		catalogETag: weakETag(compact.Bytes()),
		profileJSON: profJSON,
		profileETag: weakETag(profJSON),
	}, nil
}

// activeBundle selects the bundle matching the latest snapshot build, falling back to default.
func (s *Server) activeBundle() *profileBundle {
	if snap := s.store.Snapshot(); snap != nil {
		if b, ok := s.bundles[snap.Build]; ok {
			return b
		}
	}
	return s.defaultBundle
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
	hs := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
	if s, ok := handler.(*Server); ok {
		hs.RegisterOnShutdown(s.Shutdown)
	}
	return hs
}

// Shutdown closes active SSE streams so http.Server.Shutdown can complete cleanly.
// It never closes or mutates the snapshot store.
func (s *Server) Shutdown() {
	if s.sseDone != nil {
		s.sseClose.Do(func() { close(s.sseDone) })
	}
}

type headWriter struct{ http.ResponseWriter }

func (h headWriter) Write(b []byte) (int, error) { return len(b), nil }
func (h headWriter) Unwrap() http.ResponseWriter { return h.ResponseWriter }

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
		s.handleProfile(w, r)
	case "/api/v1/catalog":
		s.handleCatalog(w, r)
	case "/api/v1/snapshot":
		s.handleSnapshot(w, r)
	case "/api/v1/sessions":
		s.handleSessions(w, r)
	case "/api/v1/units":
		s.handleUnits(w, r)
	case "/api/v1/player":
		s.handlePlayer(w, r)
	case "/api/v1/player/stats":
		s.handlePlayerStats(w, r)
	case "/api/v1/player/skills":
		s.handlePlayerSkills(w, r)
	case "/api/v1/events":
		s.handleEvents(w, r)
	case "/api/v1/openapi.json":
		s.handleOpenAPI(w)
	case "/", "/index.html", "/app.js", "/styles.css", "/docs.js", "/docs.css":
		s.serveDashboardAsset(w, r, "")
	case "/docs":
		s.serveDashboardAsset(w, r, "/docs.html")
	default:
		writeError(w, http.StatusNotFound, "not_found", "route not found")
	}
}

func (s *Server) serveDashboardAsset(w http.ResponseWriter, r *http.Request, path string) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self'; base-uri 'none'; form-action 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if path == "" {
		s.dashboard.ServeHTTP(w, r)
		return
	}
	clone := r.Clone(r.Context())
	clone.URL.Path = path
	s.dashboard.ServeHTTP(w, clone)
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

// weakETag returns a weak validator over the exact serialized representation.
func weakETag(b []byte) string {
	sum := sha256.Sum256(b)
	return `W/"` + hex.EncodeToString(sum[:16]) + `"`
}

func normalizeETag(tag string) string {
	tag = strings.TrimSpace(tag)
	if strings.HasPrefix(tag, "W/") || strings.HasPrefix(tag, "w/") {
		tag = strings.TrimSpace(tag[2:])
	}
	return tag
}

// ifNoneMatch reports whether any If-None-Match validator weakly matches etag.
func ifNoneMatch(values []string, etag string) bool {
	want := normalizeETag(etag)
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			if part == "*" || (part != "" && normalizeETag(part) == want) {
				return true
			}
		}
	}
	return false
}

func writeJSONWithETag(w http.ResponseWriter, r *http.Request, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "encode_error", "response encoding failed")
		return
	}
	etag := weakETag(b)
	w.Header().Set("ETag", etag)
	if status == http.StatusOK && ifNoneMatch(r.Header.Values("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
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

func parseBoolQuery(q url.Values, key string, def bool) (bool, error) {
	vals, ok := q[key]
	if !ok {
		return def, nil
	}
	if len(vals) != 1 {
		return false, errors.New("invalid " + key)
	}
	switch vals[0] {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, errors.New("invalid " + key)
	}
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
