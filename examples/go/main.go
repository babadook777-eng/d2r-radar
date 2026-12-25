// Command client is a read-only d2rradar HTTP client example in Go (stdlib only).
//
// Covers snapshot fetching, mainPlayer selection, stale/503 handling and native
// SSE from /api/v1/events (bounded parser, reconnect and stale handling).
// Synthetic SSE from polling is retained only as an optional testing utility.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const defaultBaseURL = "http://127.0.0.1:8765"

// APIError is a non-200 API error with sanitized status/code fields.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("%s (HTTP %d, code %s)", e.Message, e.Status, e.Code)
	}
	return fmt.Sprintf("%s (HTTP %d)", e.Message, e.Status)
}

// UnavailableError means HTTP 503 error.code == snapshot_unavailable (no capture yet).
type UnavailableError struct {
	Status int
}

func (e *UnavailableError) Error() string {
	return fmt.Sprintf("snapshot unavailable (HTTP %d); retry later", e.Status)
}

// SnapshotResponse models the consumed fields while preserving capturedAt, client
// and any other server fields for lossless snapshot output.
type SnapshotResponse struct {
	SnapshotID uint64           `json:"snapshotId"`
	Build      int              `json:"build"`
	Stale      bool             `json:"stale"`
	MainPlayer map[string]any   `json:"mainPlayer"`
	Units      []map[string]any `json:"units"`
	Warnings   []string         `json:"warnings"`
	extra      map[string]json.RawMessage
}

func (s *SnapshotResponse) UnmarshalJSON(data []byte) error {
	type plain SnapshotResponse
	var p plain
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*s = SnapshotResponse(p)
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return err
	}
	for _, key := range []string{"snapshotId", "build", "stale", "mainPlayer", "units", "warnings"} {
		delete(all, key)
	}
	s.extra = all
	return nil
}

func (s SnapshotResponse) MarshalJSON() ([]byte, error) {
	type plain SnapshotResponse
	knownBytes, err := json.Marshal(plain(s))
	if err != nil {
		return nil, err
	}
	out := make(map[string]json.RawMessage, len(s.extra)+6)
	for k, v := range s.extra {
		out[k] = v
	}
	var known map[string]json.RawMessage
	if err := json.Unmarshal(knownBytes, &known); err != nil {
		return nil, err
	}
	for k, v := range known {
		out[k] = v
	}
	return json.Marshal(out)
}

// Player returns mainPlayer only and never guesses from player-category units
// (inactive engine records may reuse a character name).
func (s *SnapshotResponse) Player() map[string]any {
	if s == nil || s.MainPlayer == nil {
		return nil
	}
	return s.MainPlayer
}

// Client is a loopback-only read-only HTTP client.
type Client struct {
	baseURL    string
	httpClient *http.Client
}

func refuseRedirect(_ *http.Request, _ []*http.Request) error {
	return http.ErrUseLastResponse
}

func NewClient(baseURL string, timeout time.Duration) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("base URL must use http or https")
	}
	if u.User != nil {
		return nil, errors.New("base URL must not contain userinfo")
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
		return nil, errors.New("base URL host must be loopback (127.0.0.1, localhost or ::1)")
	}
	if u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("base URL must not include path, query or fragment")
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &Client{baseURL: baseURL, httpClient: &http.Client{Timeout: timeout, CheckRedirect: refuseRedirect}}, nil
}

type errorEnvelope struct {
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
}

func (c *Client) getJSON(ctx context.Context, path string, query url.Values, out any) error {
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("GET API: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var env errorEnvelope
		_ = json.Unmarshal(body, &env)
		if resp.StatusCode == http.StatusServiceUnavailable && env.Error.Code == "snapshot_unavailable" {
			return &UnavailableError{Status: resp.StatusCode}
		}
		return &APIError{Status: resp.StatusCode, Code: env.Error.Code, Message: "API request failed"}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode JSON response: %w", err)
	}
	return nil
}

func (c *Client) GetHealth(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	err := c.getJSON(ctx, "/health", nil, &out)
	return out, err
}

func (c *Client) GetSnapshot(ctx context.Context, types string, limit int) (*SnapshotResponse, error) {
	q := url.Values{}
	if types != "" {
		q.Set("types", types)
	}
	if limit != 0 {
		if limit < 1 || limit > 1024 {
			return nil, errors.New("limit must be in 1..1024")
		}
		q.Set("limit", fmt.Sprint(limit))
	}
	var s SnapshotResponse
	if err := c.getJSON(ctx, "/api/v1/snapshot", q, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func (c *Client) WaitForFreshSnapshot(ctx context.Context, pollInterval time.Duration) (*SnapshotResponse, error) {
	if pollInterval <= 0 {
		pollInterval = 500 * time.Millisecond
	}
	for {
		s, err := c.GetSnapshot(ctx, "", 0)
		if err == nil && !s.Stale {
			return s, nil
		}
		if err != nil {
			var unavail *UnavailableError
			if !errors.As(err, &unavail) {
				return nil, err
			}
		}
		timer := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("waiting for fresh snapshot: %w", ctx.Err())
		case <-timer.C:
		}
	}
}

// SSEEvent is one decoded Server-Sent Events message. Stale is set from JSON data for native snapshots.
type SSEEvent struct {
	Event string `json:"event"`
	Data  string `json:"data"`
	ID    string `json:"id"`
	Stale bool   `json:"stale"`
}

// ParseSSE collects SSE frames from r. For unbounded streams use iterSSE so frames are delivered incrementally.
func ParseSSE(r io.Reader, maxLineBytes int) ([]SSEEvent, error) {
	var out []SSEEvent
	err := iterSSE(r, maxLineBytes, func(ev SSEEvent) bool {
		out = append(out, ev)
		return true
	})
	return out, err
}

var errSSESizeLimit = errors.New("SSE size limit exceeded")

// iterSSE parses SSE frames and invokes yield after each complete frame; returning false stops reading early.
func iterSSE(r io.Reader, maxLineBytes int, yield func(SSEEvent) bool) error {
	if maxLineBytes <= 0 {
		maxLineBytes = 64 * 1024
	}
	const maxEventBytes = 4 << 20
	br := bufio.NewReaderSize(r, 32*1024)
	eventType, lastID := "", ""
	var dataLines []string
	dataBytes := 0
	for {
		var lineBytes []byte
		for {
			frag, err := br.ReadSlice('\n')
			if errors.Is(err, bufio.ErrBufferFull) {
				if len(lineBytes)+len(frag) > maxLineBytes {
					return fmt.Errorf("%w: line exceeds %d byte limit", errSSESizeLimit, maxLineBytes)
				}
				lineBytes = append(lineBytes, frag...)
				continue
			}
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			content := frag
			hasNewline := len(content) > 0 && content[len(content)-1] == '\n'
			if hasNewline {
				content = content[:len(content)-1]
			}
			if len(lineBytes)+len(content) > maxLineBytes {
				return fmt.Errorf("%w: line exceeds %d byte limit", errSSESizeLimit, maxLineBytes)
			}
			lineBytes = append(lineBytes, content...)
			if errors.Is(err, io.EOF) {
				// Trailing line without newline never dispatches an event per SSE spec.
				return nil
			}
			break
		}
		line := strings.TrimSuffix(string(lineBytes), "\r")
		if line == "" {
			if len(dataLines) > 0 {
				ev := eventType
				if ev == "" {
					ev = "message"
				}
				if !yield(SSEEvent{Event: ev, Data: strings.Join(dataLines, "\n"), ID: lastID}) {
					return nil
				}
			}
			eventType = ""
			dataLines = nil
			dataBytes = 0
		} else if !strings.HasPrefix(line, ":") {
			field, value := line, ""
			if idx := strings.IndexByte(line, ':'); idx >= 0 {
				field, value = line[:idx], line[idx+1:]
				value = strings.TrimPrefix(value, " ")
			}
			switch field {
			case "event":
				eventType = value
			case "data":
				dataBytes += len(value) + 1
				if dataBytes > maxEventBytes {
					return fmt.Errorf("%w: event data exceeds limit", errSSESizeLimit)
				}
				dataLines = append(dataLines, value)
			case "id":
				if !strings.ContainsRune(value, '\x00') {
					lastID = value
				}
			}
		}
	}
}

func writeSSEFrame(w io.Writer, event, data, id string) error {
	safeEvent := strings.NewReplacer("\r", "", "\n", "").Replace(event)
	if safeEvent == "" {
		safeEvent = "message"
	}
	var sb strings.Builder
	sb.WriteString("event: ")
	sb.WriteString(safeEvent)
	sb.WriteByte('\n')
	if id != "" {
		safeID := strings.NewReplacer("\r", "", "\n", "").Replace(id)
		sb.WriteString("id: ")
		sb.WriteString(safeID)
		sb.WriteByte('\n')
	}
	for _, line := range strings.Split(data, "\n") {
		sb.WriteString("data: ")
		sb.WriteString(line)
		sb.WriteByte('\n')
	}
	sb.WriteByte('\n')
	_, err := io.WriteString(w, sb.String())
	return err
}

// WriteSSE writes one SSE event block, JSON-encoding non-string payloads and splitting newlines into data: lines.
func WriteSSE(w io.Writer, event string, payload any) error {
	var data string
	if s, ok := payload.(string); ok {
		data = s
	} else {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		data = string(b)
	}
	return writeSSEFrame(w, event, data, "")
}

// NativeSSEOptions bounds and tunes native SSE streaming and reconnect behavior.
type NativeSSEOptions struct {
	URL               string // optional loopback URL override; default <baseURL>/api/v1/events
	MaxEvents         int    // stop cleanly after N delivered events (0 = unlimited)
	MaxReconnects     int    // maximum reconnect attempts after initial connect (0 disables reconnect)
	ReconnectDelay    time.Duration
	MaxReconnectDelay time.Duration
	MaxLineBytes      int
	FailOnStale       bool // stop with errStaleSnapshot when a snapshot payload has stale=true
}

func validateSSEURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("SSE URL must use http or https")
	}
	if u.User != nil {
		return errors.New("SSE URL must not contain userinfo")
	}
	ip := net.ParseIP(u.Hostname())
	if !strings.EqualFold(u.Hostname(), "localhost") && (ip == nil || !ip.IsLoopback()) {
		return errors.New("SSE URL host must be loopback")
	}
	if u.Fragment != "" {
		return errors.New("SSE URL must not contain a fragment")
	}
	return nil
}

// StreamNativeSSE consumes native /api/v1/events (or opts.URL) with a bounded
// wire parser, capped exponential reconnect backoff, Last-Event-ID resume headers,
// replay dedupe, and stale handling. Long-lived reads are governed by ctx, not the
// short JSON per-request HTTP client timeout.
func (c *Client) StreamNativeSSE(ctx context.Context, opts NativeSSEOptions, yield func(SSEEvent) bool) error {
	if yield == nil {
		return errors.New("StreamNativeSSE requires a yield callback")
	}
	sseURL := opts.URL
	if sseURL == "" {
		sseURL = c.baseURL + "/api/v1/events"
	}
	if err := validateSSEURL(sseURL); err != nil {
		return err
	}
	if opts.MaxReconnects < 0 {
		return errors.New("MaxReconnects must be >= 0")
	}
	if opts.ReconnectDelay <= 0 {
		opts.ReconnectDelay = 250 * time.Millisecond
	}
	if opts.MaxReconnectDelay <= 0 {
		opts.MaxReconnectDelay = 5 * time.Second
	}
	if opts.MaxLineBytes <= 0 {
		opts.MaxLineBytes = 64 * 1024
	}

	// Never apply the short JSON timeout to a long-lived SSE stream; ctx bounds it.
	streamClient := &http.Client{Timeout: 0, CheckRedirect: refuseRedirect}
	lastID := ""
	recentIDs := make([]string, 0, 256)
	recentSet := map[string]bool{}
	delivered, reconnects := 0, 0

	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, sseURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", "text/event-stream")
		if lastID != "" {
			req.Header.Set("Last-Event-ID", lastID)
		}
		resp, err := streamClient.Do(req)
		var lastErr error
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lastErr = err
		} else {
			if resp.StatusCode != http.StatusOK {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
				resp.Body.Close()
				if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
					return &APIError{Status: resp.StatusCode, Message: "SSE endpoint error (expected native /api/v1/events)"}
				}
				lastErr = &APIError{Status: resp.StatusCode, Message: "SSE endpoint retryable status"}
			} else if mt, _, mtErr := mime.ParseMediaType(resp.Header.Get("Content-Type")); mtErr != nil || mt != "text/event-stream" {
				resp.Body.Close()
				return errors.New("SSE endpoint did not return text/event-stream")
			} else {
				stopped := false
				var cbErr error
				parseErr := iterSSE(resp.Body, opts.MaxLineBytes, func(ev SSEEvent) bool {
					if ev.ID != "" && recentSet[ev.ID] {
						lastID = ev.ID
						return true // replayed ID after reconnect
					}
					var payload map[string]any
					if json.Unmarshal([]byte(ev.Data), &payload) == nil {
						if s, ok := payload["stale"].(bool); ok {
							ev.Stale = s
						}
					}
					if ev.ID != "" {
						lastID = ev.ID
						recentIDs = append(recentIDs, ev.ID)
						recentSet[ev.ID] = true
						if len(recentIDs) > 256 {
							old := recentIDs[0]
							recentIDs = recentIDs[1:]
							still := false
							for _, id := range recentIDs {
								if id == old {
									still = true
									break
								}
							}
							if !still {
								delete(recentSet, old)
							}
						}
					}
					if opts.FailOnStale && ev.Stale {
						cbErr = errStaleSnapshot
						stopped = true
						return false
					}
					if !yield(ev) {
						stopped = true
						return false
					}
					delivered++
					if opts.MaxEvents > 0 && delivered >= opts.MaxEvents {
						stopped = true
						return false
					}
					return true
				})
				resp.Body.Close()
				if cbErr != nil {
					return cbErr
				}
				if stopped {
					return nil
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if errors.Is(parseErr, errSSESizeLimit) {
					return parseErr // oversized hostile stream: fail closed, do not reconnect
				}
				if parseErr != nil {
					lastErr = parseErr
				} else {
					lastErr = errors.New("SSE stream closed by peer")
				}
			}
		}

		if reconnects >= opts.MaxReconnects {
			return fmt.Errorf("SSE stream disconnected and max reconnects (%d) exhausted: %w", opts.MaxReconnects, lastErr)
		}
		shift := uint(min(reconnects, 16))
		delay := opts.ReconnectDelay * time.Duration(1<<shift)
		if delay > opts.MaxReconnectDelay || delay <= 0 {
			delay = opts.MaxReconnectDelay
		}
		reconnects++
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

var errStaleSnapshot = errors.New("stale snapshot (--fail-on-stale)")

// synthesizeSnapshotSSE is an optional testing utility that fabricates SSE from
// snapshot polling. Native /api/v1/events is the primary SSE transport.
func synthesizeSnapshotSSE(ctx context.Context, c *Client, types string, limit int, interval time.Duration, count int, w io.Writer) error {
	for emitted := 0; count == 0 || emitted < count; emitted++ {
		var evName string
		var payload any
		snap, err := c.GetSnapshot(ctx, types, limit)
		switch {
		case err == nil && snap.Stale:
			evName, payload = "stale", snap
		case err == nil:
			evName, payload = "snapshot", snap
		default:
			var unavail *UnavailableError
			if !errors.As(err, &unavail) {
				return err
			}
			evName = "unavailable"
			payload = map[string]any{"stale": true, "unavailable": true, "status": 503, "code": "snapshot_unavailable"}
		}
		if err := WriteSSE(w, evName, payload); err != nil {
			return err
		}
		if count == 0 || emitted+1 < count {
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	return nil
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("d2rradar-client", flag.ContinueOnError)
	fs.SetOutput(stderr)
	baseURL := fs.String("base-url", defaultBaseURL, "loopback base URL")
	mode := fs.String("mode", "snapshot", "snapshot | player | sse")
	types := fs.String("types", "", "comma-separated unit types")
	limit := fs.Int("limit", 0, "unit limit 1..1024 (0 = server default)")
	timeout := fs.Duration("timeout", 5*time.Second, "per-request HTTP timeout")
	maxWait := fs.Duration("max-wait", 0, "wait up to duration for fresh snapshot (0 = single fetch)")
	sseURL := fs.String("sse-url", "", "optional loopback SSE URL override (default: <base-url>/api/v1/events)")
	syntheticSSE := fs.Bool("synthetic-sse", false, "testing utility: synthesize SSE from polling instead of native SSE")
	maxReconnects := fs.Int("max-reconnects", 5, "max native SSE reconnect attempts (0 disables reconnect)")
	count := fs.Int("count", 0, "max SSE frames to emit (0 = unlimited)")
	interval := fs.Duration("interval", 500*time.Millisecond, "polling interval for synthesized SSE")
	failOnStale := fs.Bool("fail-on-stale", false, "exit with code 3 when snapshot or native SSE snapshot is stale")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := NewClient(*baseURL, *timeout)
	if err != nil {
		return err
	}

	if *mode == "sse" {
		if *syntheticSSE {
			return synthesizeSnapshotSSE(ctx, c, *types, *limit, *interval, *count, stdout)
		}
		var writeErr error
		streamErr := c.StreamNativeSSE(ctx, NativeSSEOptions{
			URL: *sseURL, MaxEvents: *count, MaxReconnects: *maxReconnects, FailOnStale: *failOnStale,
		}, func(ev SSEEvent) bool {
			if err := writeSSEFrame(stdout, ev.Event, ev.Data, ev.ID); err != nil {
				writeErr = err
				return false
			}
			return true
		})
		if writeErr != nil {
			return writeErr
		}
		return streamErr
	}

	var snap *SnapshotResponse
	if *maxWait > 0 {
		wctx, cancel := context.WithTimeout(ctx, *maxWait)
		defer cancel()
		snap, err = c.WaitForFreshSnapshot(wctx, 500*time.Millisecond)
	} else {
		snap, err = c.GetSnapshot(ctx, *types, *limit)
	}
	if err != nil {
		return err
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if *mode == "player" {
		err = enc.Encode(map[string]any{"stale": snap.Stale, "mainPlayer": snap.Player()})
	} else {
		err = enc.Encode(snap)
	}
	if err != nil {
		return err
	}
	if snap.Stale && *failOnStale {
		fmt.Fprintln(stderr, "warning: snapshot is stale")
		return errStaleSnapshot
	}
	if snap.Stale {
		fmt.Fprintln(stderr, "warning: snapshot is stale (retained from earlier poll)")
	}
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	if err == nil {
		return
	}
	var unavail *UnavailableError
	switch {
	case errors.As(err, &unavail):
		fmt.Fprintln(os.Stderr, "snapshot unavailable (HTTP 503); retry later")
		os.Exit(2)
	case errors.Is(err, context.DeadlineExceeded):
		fmt.Fprintln(os.Stderr, "timed out waiting for fresh snapshot")
		os.Exit(2)
	case errors.Is(err, errStaleSnapshot):
		os.Exit(3)
	default:
		fmt.Fprintln(os.Stderr, "client:", err)
		os.Exit(1)
	}
}
