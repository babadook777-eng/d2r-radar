# API client examples

Read-only, loopback-only client examples for the local `d2rradar` HTTP API in three
runtimes with **zero third-party dependencies**:

| Language | Entry point | Tests | Minimum version |
| --- | --- | --- | --- |
| Python | `examples/python/client.py` | `python examples/python/test_client.py` | Python 3.10 |
| JavaScript (ESM) | `examples/javascript/client.mjs` | `node --test examples/javascript/client.test.mjs` | Node.js 18+ (`fetch`) |
| Go | `examples/go/main.go` | `go test ./examples/go/...` | Go 1.25 |

All clients default to `--base-url http://127.0.0.1:8765` and reject non-loopback
base URLs, non-HTTP(S) schemes, URLs with paths/queries/fragments, and URLs with
userinfo. HTTP redirects are refused (never followed), SSE responses must carry a
parsed `text/event-stream` media type (prefix lookalikes are rejected), and the Go
snapshot output preserves `capturedAt`, `client` and other unmodeled snapshot fields.

## Snapshot and mainPlayer safety

- `GET /api/v1/snapshot` (query options `types`, `limit=1..1024`) returns the latest
  stored snapshot with `stale` metadata. Filtering never triggers a memory read.
- **Always use `mainPlayer` for your own character.** `units` with `unitType: 0` can
  contain inactive engine records with the same name. All three clients deliberately
  return `null`/`None` from `mainPlayerFromSnapshot` / `Player()` when `mainPlayer`
  is `null` — they never fall back to guessing from `units`.

## Stale vs HTTP 503 handling

| Server response | Meaning | Client behavior |
| --- | --- | --- |
| `503` + `error.code == "snapshot_unavailable"` | Daemon is up, but the worker has not published any snapshot yet (e.g. D2R not attached yet) | Typed `SnapshotUnavailable` / `SnapshotUnavailableError` / `*UnavailableError`; CLI prints a retryable JSON error and exits **2** |
| `200` + `"stale": true` | A snapshot exists from an earlier poll, but the latest poll failed; `snapshotId` and `capturedAt` are historical | Returned to caller with `stale` **preserved**; never silently dropped; `--fail-on-stale` exits **3** (otherwise warning on stderr, exit 0) |
| `200` + `"stale": false` | Fresh snapshot from the latest successful poll | Returned normally, exit **0** |

`wait_for_fresh_snapshot` / `waitForFreshSnapshot` / `WaitForFreshSnapshot` poll with
deadline + context cancellation until a non-stale snapshot arrives, retrying through
both `503 snapshot_unavailable` and `stale: true`.

## Native SSE (`/api/v1/events`)

The server provides native Server-Sent Events at **`GET /api/v1/events`**:

- Emits `Content-Type: text/event-stream; charset=utf-8` and sends an immediate
  `event: snapshot` frame with `id: <snapshotId>` and a compact JSON `SnapshotResponse`
  payload (`data: {...}` including `stale`) when a snapshot is already published.
- Emits another `snapshot` frame only when `snapshotId` changes, sends `: heartbeat`
  comment lines when idle, and closes cleanly on client disconnect or server shutdown.
- Before the first snapshot is published, the stream stays open and sends heartbeats.
- Native frames use `event: snapshot` even for retained/stale snapshots: check the
  JSON `stale` field (or the `stale` value exposed by the client helpers). Native SSE
  does **not** emit synthetic `unavailable` or `stale` event names.

`--mode sse` connects to `<base-url>/api/v1/events` by default. `--sse-url` (Go
`-sse-url`) is only an optional loopback URL override (for example, testing against a
different local port). The server emits no CORS headers, so run these clients from
Node.js, Python, or Go rather than a cross-origin browser page.

### Client SSE APIs, bounds, reconnect and stale handling

1. **Primary native streaming** (`stream_native_sse` in Python, `streamNativeSSE` in
   JS, `Client.StreamNativeSSE` in Go) plus low-level parsers (`iter_sse`, `parseSSE`,
   `ParseSSE`/`iterSSE`):
   - Bounded wire parser: line and per-event data size limits (default 64 KiB line;
     1 MiB event in Python/JS, 4 MiB event in Go), CRLF/LF, comments (`: heartbeat`),
     `event`, persistent `id` (NUL rejected), multiline `data:`, and discarding of
     incomplete trailing frames at EOF. Parser limit violations fail immediately
     without reconnecting. Non-`text/event-stream` responses are rejected and SSE
     URLs must be loopback HTTP(S).
   - Bounded reconnect with capped exponential backoff (`max_reconnects` /
     `maxReconnects` / `MaxReconnects`, default 5, `0` disables reconnect) and jitter-free
     injectable sleep for tests. Retries network disconnects, premature stream EOF
     before `max_events`/`maxEvents`/`MaxEvents`, and HTTP 429/5xx; 4xx responses fail fast.
   - Resume and dedupe: reconnect requests send `Last-Event-ID` with the last seen
     event ID and skip already-delivered IDs (tracked in a bounded 256-ID window),
     since the server sends the current snapshot immediately on every new connection.
   - Long-lived Go streams use `ctx` cancellation rather than the short per-request
     JSON `http.Client.Timeout`; Python socket timeouts bound idle reads and trigger
     bounded reconnects.
   - Stale handling: yielded events expose decoded `json`/`json` payload and a
     `stale` flag (`SSEEvent.Stale` in Go). With `--fail-on-stale` (or
     `fail_on_stale`/`failOnStale`/`FailOnStale`) a stale native snapshot raises
     `StaleSnapshotError` / `StaleSnapshotError` / returns the stale error, and the
     CLI exits **3**.
2. **Synthetic SSE — optional testing utility only** (`--synthetic-sse` in
   Python/JS, `-synthetic-sse` in Go, or `stream_snapshots_sse` /
   `synthesizeSnapshotSSE` library helpers): polls `/api/v1/snapshot` and writes
   synthetic SSE frames to stdout to test wire consumers offline:
   - `event: unavailable` — HTTP 503 before first snapshot (data JSON carries `status: 503`, `stale: true`)
   - `event: stale` — HTTP 200 with `stale: true`
   - `event: snapshot` — HTTP 200 with `stale: false`

## CLI usage

Start `d2rradar` first (see repository README). Examples:

```bat
REM Python (native /api/v1/events is the default for --mode sse)
python examples/python/client.py --mode snapshot
python examples/python/client.py --mode player
python examples/python/client.py --mode snapshot --max-wait 30 --fail-on-stale
python examples/python/client.py --mode sse --count 5
python examples/python/client.py --mode sse --count 5 --fail-on-stale --max-reconnects 3
python examples/python/client.py --mode sse --sse-url http://127.0.0.1:9999/custom-events
python examples/python/client.py --mode sse --synthetic-sse --count 3

REM JavaScript (Node.js 18+)
node examples/javascript/client.mjs --mode snapshot
node examples/javascript/client.mjs --mode player
node examples/javascript/client.mjs --mode sse --count 5
node examples/javascript/client.mjs --mode sse --synthetic-sse --count 3

REM Go (single-dash flags)
go run -mod=readonly ./examples/go -mode snapshot
go run -mod=readonly ./examples/go -mode player
go run -mod=readonly ./examples/go -mode sse -count 5
go run -mod=readonly ./examples/go -mode sse -synthetic-sse -count 3
```

CLI exit codes (Go flags use single-dash `-flag`, Python/JS use `--flag`):
- `0`: success
- `1`: other error (bad query/URL, connection failure, non-503 API error, parser size limit)
- `2`: snapshot unavailable (`503`) or timed out waiting for a fresh snapshot — safe to retry
- `3`: `--fail-on-stale` (or `-fail-on-stale`) was set and a JSON snapshot or native SSE snapshot was stale
