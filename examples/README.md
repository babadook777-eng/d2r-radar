# API client examples

Read-only, loopback-only client examples for the local `d2rradar` HTTP API in three
runtimes with **zero third-party dependencies**:

| Language | Entry point | Tests | Minimum version |
| --- | --- | --- | --- |
| Python | `examples/python/client.py` | `python examples/python/test_client.py` | Python 3.10 |
| JavaScript (ESM) | `examples/javascript/client.mjs` | `node --test examples/javascript/client.test.mjs` | Node.js 18+ (`fetch`) |
| Go | `examples/go/main.go` | `go test ./examples/go/...` | Go 1.25 |

All clients default to `--base-url http://127.0.0.1:8765` and reject non-loopback
base URLs, non-HTTP(S) schemes, and URLs with paths/queries.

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

## SSE (Server-Sent Events) — what the server does and does not provide

The built-in `d2rradar` HTTP server exposes **JSON polling routes only**
(`/health`, `/api/v1/snapshot`, `/api/v1/units`, etc.) and **does not expose a native
SSE route**. Also, it emits **no CORS headers**, so browser pages from other origins
cannot read it via cross-origin `fetch`; run these examples from Node.js, Python, or Go.

The examples cover SSE in two explicit, tested ways:

1. **Consume real SSE (`--sse-url`)**: a bounded SSE wire-format parser
   (`iter_sse`, `parseSSE`, `ParseSSE` / `consume_sse`) handles chunk splits mid-line
   and mid-UTF-8-character (JS), CRLF/LF, comments (`: keepalive`), `event`, `id`
   (persistent per SSE spec), multiline `data:`, size limits on lines/events, and
   discards incomplete trailing frames. Non-`text/event-stream` responses are rejected.
2. **Synthesize SSE from snapshot polling (`--mode sse` without `--sse-url`)**: polls
   `/api/v1/snapshot` and writes standard SSE frames to stdout:
   - `event: unavailable` — HTTP 503 before first snapshot (data JSON carries `status: 503`, `stale: true`)
   - `event: stale` — HTTP 200 with `stale: true`
   - `event: snapshot` — HTTP 200 with `stale: false`

## CLI usage

Start `d2rradar` first (see repository README). Examples:

```bat
REM Python
python examples/python/client.py --mode snapshot
python examples/python/client.py --mode player
python examples/python/client.py --mode snapshot --max-wait 30 --fail-on-stale
python examples/python/client.py --mode sse --count 5
python examples/python/client.py --mode sse --sse-url http://127.0.0.1:9999/events

REM JavaScript (Node.js 18+)
node examples/javascript/client.mjs --mode snapshot
node examples/javascript/client.mjs --mode player
node examples/javascript/client.mjs --mode sse --count 5

REM Go
go run -mod=readonly ./examples/go -mode snapshot
go run -mod=readonly ./examples/go -mode player
go run -mod=readonly ./examples/go -mode sse -count 5
```

CLI exit codes (Go flags use single-dash `-flag`, Python/JS use `--flag`):
- `0`: success
- `1`: other error (bad query/URL, connection failure, non-503 API error)
- `2`: snapshot unavailable (`503`) or timed out waiting for a fresh snapshot — safe to retry
- `3`: `--fail-on-stale` (or `-fail-on-stale`) was set and snapshot was stale
