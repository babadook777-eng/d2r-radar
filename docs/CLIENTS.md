# Dashboard, OpenAPI UI, and client integration guide

This guide covers consuming `d2rradar` from a browser (built-in dashboard or custom JavaScript), `curl`, and the bundled Python, JavaScript, and Go example clients. For the complete route and DTO contract see [API.md](API.md); for native layouts and evidence boundaries see [STRUCTURES.md](STRUCTURES.md) and [SOURCES.md](SOURCES.md).

Default base URL used below: `http://127.0.0.1:8765` (override `-listen` on `d2rradar.exe` if desired — non-loopback binds are rejected).

## 1. Built-in dashboard (`/`)

Open `http://127.0.0.1:8765/` in a browser on the same Windows machine. The dashboard is embedded in the binary (`go:embed` in package `web`), uses relative asset URLs (`./styles.css`, `./app.js`), loads no third-party scripts/fonts/CDNs, and makes requests **only to the same origin**. The UI text is in Russian.

### Routes involved

| Browser request | Role |
| --- | --- |
| `GET /` | Dashboard HTML page. |
| `GET /styles.css`, `GET /app.js` | Embedded static assets referenced relatively by `index.html`. |
| `GET /docs` | OpenAPI documentation page (served by the host integration; reads `/api/v1/openapi.json`). |
| `GET /health` | Header badges (API up, attach, stale), `lastSuccess`, `build`, `fileVersion`. |
| `GET /api/v1/events` | Primary transport: native SSE `event: snapshot` frames. |
| `GET /api/v1/snapshot?types=0,1&limit=1024` | Polling fallback and periodic reconciliation snapshot (players and monsters, up to HTTP max limit 1024). |
| `GET /api/v1/player`, `/api/v1/player/stats`, `/api/v1/player/skills` | Supplemental main-player/stats/skills views, fetched sequentially with per-resource next-try backoff. |

### Transport and freshness behavior

- **SSE first:** when `window.EventSource` is available, the dashboard opens `new EventSource('/api/v1/events')` and listens for `event: snapshot` (plus generic `onmessage` JSON with `snapshotId`/`units`/`stale` or health-like `{status, attached}` objects). `: heartbeat` comment frames are handled by the browser and do not fire JavaScript message callbacks — the dashboard's "last SSE at" timer advances on **snapshot data frames**, not comment heartbeats.
- **Freshness threshold and fallback:** SSE is considered fresh when connected and the last snapshot frame arrived less than **4.5 s** ago. When SSE is fresh, full HTTP snapshot polls are reconciled only about every **12 s** and cycle checks run on a 5 s cadence. When SSE is absent, closed, or stale, it polls `/health` and `/api/v1/snapshot?types=0,1&limit=1024` roughly every **1.5 s**.
- **Out-of-order protection:** a polled snapshot with `snapshotId` strictly smaller than the currently held SSE snapshot is discarded rather than regressing the UI.
- **Reconnect and manual refresh:** when `EventSource` reports a closed state (`readyState === 2`, e.g. server shutdown) or remains inactive, the dashboard schedules its own reconnect with exponential backoff starting at 3 s and capped at 30 s. The **Обновить** (Refresh) button forces an immediate cycle including supplemental player endpoints.
- **Supplemental player endpoints:** `/api/v1/player`, `/api/v1/player/stats`, and `/api/v1/player/skills` are retried after 15 s on success, 20 s on general errors (such as `503`), and 60 s on `404`/`405` (main player not in game / unsupported). Panels fall back to snapshot fields when supplemental data is absent.
- **Stale and degraded indicators:** `stale:true` from `/health` or snapshot (or `attached:false`) switches the freshness badge to warning tones and inserts an explicit Russian-language warning banner ("данные устарели… последний сохранённый снимок"). `503 snapshot_unavailable` is treated as "no snapshot created yet", not a fatal crash.
- **Timeouts and in-flight deduplication:** snapshot/supplemental fetches time out after 6 s and `/health` after 4.5 s via `AbortController`. Concurrent cycles are serialized (`cycleRunning` flag) so slow responses never pile up.

### Panels and local filters

| Panel (Russian label) | Data source and local filtering |
| --- | --- |
| Header telemetry (`Сборка`, badges, `В игре`, `Ping`, `FPS`, `Графика`) | `health` + snapshot `client` and `build`. Expandable `UI-флаги и hover` lists `inGame`, `expansion`, hover type/id and the sorted list of `client.menus` keys equal to `true` (open/active flags; remember `false` can also mean unread). |
| Main character (`Главный персонаж`) | `mainPlayer` (shows `mainPlayer = null` explanation when in lobby/no character selected), `name`, `className` (or fallback Russian class-name map for class `0..6` and raw `class` code), `unitId`, vitals and summary. |
| Warnings (`Предупреждения`) | `snapshot.warnings` (display capped at 64) plus derived client/stale/unavailable notices. |
| Attributes/resists (`Атрибуты, сопротивления и параметры`) | Reads `statValues` keys: `strength`, `dexterity`, `vitality`, `energy`; `fireResist`, `coldResist`, `lightningResist`, `poisonResist`, `magicResist`; plus defense, attack rating, block/cast/attack/run/hit-recovery rates, `magicFind`, `goldFind`, life/mana steal, unspent points, and `gold`. Collapsible table lists up to 250 `statValues` keys. |
| Active effects (`Активные эффекты`) | `mainPlayer.stateList` (`{id, name}` entries, up to 96 rendered); displays an explicit notice when `stateList` is absent rather than treating `stateIds` as named states. |
| Skills (`Навыки`) | `skillList` (or `skills` values fallback), search by skill name or ID string, sort by `level` (descending) or numeric `id`, optional `level > 0` checkbox, display cap 80 rows. |
| Monsters nearby (`Монстры рядом`) | Filters snapshot `units` to `unitType === 1` (never uses `activeOnly=true` on the server). Client-side checkbox **Скрывать трупы** (hide `isCorpse`, checked by default), Euclidean radius from `mainPlayer` (all / ≤15 / ≤30 / ≤60), sort by distance / `level` / `unitId`, text query matching `name`, `txtFileNo`, or `unitId`. Distance is computed from `unit.x/y` minus `mainPlayer.x/y`. Display cap 150 rows. |

### Browser security and CORS

- Dashboard HTML sends `Content-Security-Policy: default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self'; base-uri 'none'; form-action 'none'`.
- The native API never emits `Access-Control-Allow-Origin`. A custom HTML page opened from `file://` or another `http://localhost:<port>` origin **cannot** `fetch` or stream `EventSource` cross-origin. Either serve your custom UI from the same loopback origin (or embed via `web.Handler` / host mounts) or use a non-browser HTTP client (`curl`, Python, Node, Go).

## 2. OpenAPI page (`/docs`) and machine specification

- Interactive OpenAPI documentation is mounted at `http://127.0.0.1:8765/docs` and describes the native HTTP API from `GET http://127.0.0.1:8765/api/v1/openapi.json` (OpenAPI **3.0.3**, `info.version` `"1.2.0"`).
- The spec includes `get` and `head` operations for every native route, query parameter schemas (`type`, `types`, `limit`, `activeOnly`, `corpses`), `If-None-Match` and `Accept-Encoding` header parameters, `ETag`/`Vary`/`Content-Encoding` response headers, `304` responses, the `text/event-stream` response schema/example, and `components.schemas` for all DTOs (including embedded and nested item/quest/mercenary/roster/keybinding/hotbar types).
- Note that OpenAPI pointer fields with `omitempty` (for example `leftSkill`, `corpse`, `mapSeed`) are marked both **not required** (absent from `required`) and `nullable: true`, even though Go's `omitempty` omits them rather than emitting literal `null`. Required pointer fields without `omitempty` (`client.ping`, `client.fps`, `client.expansion`, `client.legacyGraphics`, `mainPlayer` on `SnapshotResponse`, `lastSuccess`/`lastError` on `Health`) do appear as JSON `null` when unset.

## 3. Custom browser client pattern (same-origin only)

```html
<script>
const base = location.origin; // same-origin page served by d2rradar host

async function getJson(path, etag) {
  const headers = etag ? { 'If-None-Match': etag } : {};
  const res = await fetch(base + path, { headers, cache: 'no-store' });
  if (res.status === 304) return { notModified: true, etag: res.headers.get('ETag') };
  if (res.status === 503) {
    const body = await res.json();
    if (body.error && body.error.code === 'snapshot_unavailable') {
      return { unavailable: true };
    }
  }
  if (!res.ok) throw new Error('HTTP ' + res.status);
  return { data: await res.json(), etag: res.headers.get('ETag') };
}

// Consume native SSE and reconcile health periodically
const es = new EventSource(base + '/api/v1/events');
es.addEventListener('snapshot', (ev) => {
  const snap = JSON.parse(ev.data);
  // Always read your character from snap.mainPlayer, never by guessing from units.
  console.log(snap.snapshotId, snap.stale, snap.mainPlayer && snap.mainPlayer.name);
});
// Heartbeats (": heartbeat") are SSE comments and never reach this handler;
// check /health periodically to observe stale transitions and detect dead streams.
setInterval(async () => {
  const h = await (await fetch(base + '/health', { cache: 'no-store' })).json();
  if (h.stale) console.warn('Snapshot data is stale', h);
}, 10000);
</script>
```

To avoid SSE status surprises: `/api/v1/events` returns `200` stream headers immediately even when no snapshot exists yet (emitting only heartbeats until the first snapshot is published, and nothing on staleness-only flips whose `snapshotId` did not change). The errors to handle at connect/reconnect time are `429 sse_client_limit` (more than **8** concurrent SSE streams open by default — back off before retrying) and host/method errors (`403`/`405`). Note also that browser `EventSource` cannot send custom headers or read non-`text/event-stream` JSON error bodies; inspect `/health` or use `fetch` diagnostics if a stream repeatedly fails to stay open.

## 4. `curl` recipes

All native endpoints accept `GET` and `HEAD` (`curl -I` for `HEAD`). Use `127.0.0.1:8765` (port matching the server listener) in the URL so `Host` passes validation; do not proxy through a non-loopback hostname.

```bash
BASE=http://127.0.0.1:8765

# 1. Health with attach diagnostics (always HTTP 200 when daemon responds)
curl -s "$BASE/health"

# 2. Filtered snapshot (filters applied on stored snapshot copy, never on memory)
curl -s "$BASE/api/v1/snapshot?types=0,1,2&limit=200&corpses=false"
# activeOnly retains monsters with valid coordinates even when their area is unresolved (0).
curl -s "$BASE/api/v1/snapshot?types=0,1&activeOnly=true&corpses=false&limit=200"

# 3. Units of one type with deterministic sorting and truncation metadata
curl -s "$BASE/api/v1/units?type=1&corpses=false&limit=100"

# 4. Player endpoints (503 snapshot_unavailable before first capture; 404 player_not_found in lobby/no main player)
curl -s "$BASE/api/v1/player"
curl -s "$BASE/api/v1/player/stats"
curl -s "$BASE/api/v1/player/skills"

# 5. Weak ETag conditional GET (save ETag, then revalidate -> 304 with empty body)
ETAG=$(curl -s -D - -o /dev/null "$BASE/api/v1/profile" | tr -d '\r' | awk 'tolower($1)=="etag:" {print $2}')
echo "ETag: $ETAG"
curl -s -i -H "If-None-Match: $ETAG" "$BASE/api/v1/profile"   # HTTP/1.1 304 Not Modified

# 6. Catalog with gzip (curl --compressed decompresses automatically)
curl -s --compressed -H "Accept-Encoding: gzip" "$BASE/api/v1/catalog" -o catalog.json
# Raw gzip inspection: curl -s -H "Accept-Encoding: gzip" ... --output catalog.json.gz

# 7. Native SSE stream (stay attached; Ctrl+C to stop)
curl -N -H "Accept: text/event-stream" "$BASE/api/v1/events"

# 8. HEAD on SSE returns headers immediately with no body
curl -I "$BASE/api/v1/events"
```

Windows `cmd.exe` (`curl.exe` ships with modern Windows 10/11) equivalents for ETag headers avoid bash-only `$()` if needed by simply inspecting `curl -v` output for the `< ETag:` response line and passing `-H "If-None-Match: W/\"...\""` on the next call.

## 5. Bundled API client examples (`examples/`)

All three examples have **zero third-party dependencies** and enforce **loopback-only** base URLs (`http://` or `https://` on loopback IP/`localhost`, with no embedded path/query/credentials).

| Language | Source | Minimum runtime | Test command |
| --- | --- | --- | --- |
| Python | `examples/python/client.py` | Python 3.10 | `python examples/python/test_client.py` |
| JavaScript (ESM) | `examples/javascript/client.mjs` | Node.js 18+ (`fetch` global) | `node --test examples/javascript/client.test.mjs` |
| Go | `examples/go/main.go` | Go 1.25 | `go test -mod=readonly ./examples/go/...` |

### Example SSE transport defaults (native by default, synthetic opt-in)

**All three examples consume native SSE from `<base-url>/api/v1/events` by default** when run with `--mode sse` (Go `-mode sse`):

- No `--sse-url` flag is needed for the daemon's own stream: the default resolves to `http://127.0.0.1:8765/api/v1/events`. Their wire parsers handle `event: snapshot`, `id:`, multiline `data:`, and ignore `: heartbeat` comment lines. Remember native SSE emits only `event: snapshot` frames (check the JSON `stale` field) plus comments — it never emits `stale` or `unavailable` event names.
- `--sse-url` (Go `-sse-url`) is only an **optional loopback URL override** (for example, a custom local port or proxy path); passing `--sse-url http://127.0.0.1:8765/api/v1/events` explicitly is equivalent to the default.
- **Synthetic SSE is opt-in testing mode only:** pass `--synthetic-sse` (Go `-synthetic-sse`) to make the examples poll `/api/v1/snapshot` and synthesize SSE frames to stdout — `event: snapshot` (fresh `200`), `event: stale` (`stale:true`), and `event: unavailable` (`503` before first snapshot). Library equivalents are `stream_snapshots_sse` (Python) and `synthesizeSnapshotSSE` (JS export); Go's `synthesizeSnapshotSSE` helper is internal to `package main` and invoked through the `-synthetic-sse` CLI flag.
- **429 handling:** the daemon allows **8 concurrent SSE clients by default**; extra connections get HTTP `429` with `error.code == "sse_client_limit"`. The examples' native SSE consumers use bounded reconnect with backoff (default `maxReconnects = 5`) that retries HTTP `429` and `5xx` (and sends `Last-Event-ID` / deduplicates snapshot IDs), whereas non-retryable 4xx responses fail fast.

### CLI commands

Python and JavaScript flags use double dashes (`--flag`); Go flags use single dashes (`-flag`).

```bat
REM ---------- Python (3.10+) ----------
python examples/python/client.py --mode snapshot --types 0,1 --limit 200
python examples/python/client.py --mode player --max-wait 30 --fail-on-stale
python examples/python/client.py --mode sse --count 5
python examples/python/client.py --mode sse --sse-url http://127.0.0.1:8765/api/v1/events --count 5
python examples/python/client.py --mode sse --synthetic-sse --count 3

REM ---------- JavaScript / Node.js (18+) ----------
node examples/javascript/client.mjs --mode snapshot --types 0,1 --limit 200
node examples/javascript/client.mjs --mode player --max-wait-ms 30000 --fail-on-stale
node examples/javascript/client.mjs --mode sse --count 5
node examples/javascript/client.mjs --mode sse --sse-url http://127.0.0.1:8765/api/v1/events --count 5
node examples/javascript/client.mjs --mode sse --synthetic-sse --count 3

REM ---------- Go ----------
go run -mod=readonly ./examples/go -mode snapshot -types 0,1 -limit 200
go run -mod=readonly ./examples/go -mode player -max-wait 30s -fail-on-stale
go run -mod=readonly ./examples/go -mode sse -count 5
go run -mod=readonly ./examples/go -mode sse -sse-url http://127.0.0.1:8765/api/v1/events -count 5
go run -mod=readonly ./examples/go -mode sse -synthetic-sse -count 3
```

Full CLI flags by language:

| Flag (Python / JS) | Go flag | Default | Meaning |
| --- | --- | --- | --- |
| `--base-url` | `-base-url` | `http://127.0.0.1:8765` | Loopback HTTP(S) origin only; non-loopback or URL with path/query rejected (exit `1`). |
| `--mode` | `-mode` | `snapshot` | `snapshot` (prints stored snapshot JSON), `player` (fetches `/api/v1/snapshot` and prints `{stale, mainPlayer}` from `mainPlayer`, never guessing from `units`), or `sse`. |
| `--types` | `-types` | unset / all | Comma-separated `0..5` passed to `/api/v1/snapshot` `types`. |
| `--limit` | `-limit` | server default (`256`) | Snapshot `limit` (`1..1024`; Python/JS pass it to the server; Go `0` means server default). |
| `--timeout` (Python, seconds) / `--timeout-ms` (JS) | `-timeout` (Go duration) | `5` s / `5000` ms / `5s` | Per-request timeout. |
| `--max-wait` (seconds) / `--max-wait-ms` | `-max-wait` (duration) | `0` (single fetch) | Deadline to retry through `503` and `stale:true` until a fresh non-stale snapshot arrives. |
| `--fail-on-stale` | `-fail-on-stale` | `false` | Exit with code `3` when a delivered snapshot has `stale:true` (otherwise stderr warning and exit `0`). |
| `--sse-url` | `-sse-url` | empty (defaults to `<base-url>/api/v1/events`) | Optional loopback override URL for native SSE consumption. |
| `--count` | `-count` | `0` (unlimited) | Maximum SSE events/frames to print before exiting cleanly. |
| `--synthetic-sse` | `-synthetic-sse` | `false` | Opt-in testing mode: poll `/api/v1/snapshot` and synthesize SSE frames to stdout instead of connecting to native SSE. |
| `--interval` (library only in Python/JS) | `-interval` (Go duration) | `500` ms (`0.5` s Python) | Poll interval for opt-in `--synthetic-sse` mode (Go CLI `-interval`; Python library `interval` seconds / JS library `intervalMs` ms; Python/JS CLIs use a fixed `0.5` s synthetic interval). |

Exit codes (CLI):

- `0` — success (or requested `--count` SSE frames emitted).
- `1` — invalid flags/URL, connection failure/timeout other than fresh-wait timeout, or non-503 API error.
- `2` — `503 snapshot_unavailable` on single-shot mode, or timeout waiting for a fresh snapshot (`FreshSnapshotTimeout` / `max-wait` expiry). Safe to retry.
- `3` — snapshot was stale and `--fail-on-stale` was set.

### Library functions for embedding

- **Python (`examples/python/client.py`):**
  - `get_health(base_url, timeout)`, `get_snapshot(base_url, types=None, limit=None, timeout=...)`
  - `main_player_from_snapshot(snapshot)` → returns `snapshot.get("mainPlayer")` (or `None`) — never searches `units`.
  - `wait_for_fresh_snapshot(base_url, timeout=..., poll_interval=..., types=None, limit=None)` — retries `SnapshotUnavailable` and stale snapshots until deadline; raises `FreshSnapshotTimeout` on deadline expiry.
  - Errors: `ApiError`, `SnapshotUnavailable` (HTTP 503 `snapshot_unavailable`), `FreshSnapshotTimeout`.
  - SSE helpers: `stream_native_sse(base_url, ...)` (primary native consumer with bounded reconnect/dedupe and stale handling; `sse_url` override supported), `iter_sse(stream, max_line_bytes=64*1024, max_event_bytes=1024*1024)` (reads from a binary file-like object via `.readline()`, handling CRLF/LF, comments, multiline `data:`, `event`/`id` persistence, line/event byte caps, dropping incomplete trailing frames), `consume_sse(sse_url, timeout=30.0, max_events=None)` (requires `text/event-stream` content type), `format_sse(event, data)`, and opt-in synthetic `stream_snapshots_sse(base_url, emit=None, count=None, interval=0.5)` (returns number of frames emitted).
- **JavaScript (`examples/javascript/client.mjs`):**
  - `validateBaseURL`, `getHealth`, `getSnapshot`, `fetchMainPlayer` (returns `mainPlayer` or `null`), `mainPlayerFromSnapshot` (alias `getMainPlayer`), `waitForFreshSnapshot`.
  - Errors: `ApiError`, `SnapshotUnavailableError`.
  - SSE helpers: `streamNativeSSE({baseURL, sseURL, ...})` (primary native SSE consumer with bounded reconnect/dedupe), `parseSSE(stream, {maxLineBytes, maxEventBytes})` (async generator handling chunk splits mid-line and mid-UTF-8 sequence), `encodeSSE(event, payload)`, and opt-in synthetic `synthesizeSnapshotSSE({baseURL, intervalMs, count, write})` (async function that writes encoded SSE strings via the `write` callback — default `process.stdout.write` — and resolves to the emitted frame count).
- **Go (`examples/go/main.go`, `package main` in directory `examples/go`):**
  - `NewClient(baseURL string, timeout time.Duration) (*Client, error)`
  - `(*Client).GetHealth(ctx)` and `(*Client).GetSnapshot(ctx, types string, limit int) (*SnapshotResponse, error)`
  - `(*Client).WaitForFreshSnapshot(ctx, pollInterval)` — returns only non-stale snapshot or context/deadline error
  - `(*SnapshotResponse).Player()` — returns `MainPlayer` map or `nil`
  - `UnavailableError` struct for HTTP 503 snapshot-unavailable (`errors.As` friendly)
  - `(*Client).StreamNativeSSE(ctx, opts, yield)` (primary native SSE consumer with bounded reconnect/dedupe; `NativeSSEOptions.URL` optionally overrides `<base-url>/api/v1/events`), `ParseSSE(r io.Reader, maxLineBytes int) ([]SSEEvent, error)`, `WriteSSE(w io.Writer, event string, payload any) error`

Because these files live in `package main` / standalone scripts, treat them as reference implementations to copy or run directly via CLI rather than importable library packages.

## 6. Recommended consumer rules

1. **Identity:** use `mainPlayer` (or `/api/v1/player`) for your character. Never pick the first `unitType == 0` or match `name` in `units` without filtering `isMain` — inactive records and shared-stash pseudo-players (state `186`) also appear in type `0`.
2. **Freshness:** check HTTP status and `stale` on every snapshot response, and check `/health` alongside SSE streams. A retained `stale:true` snapshot has the old `snapshotId` and `capturedAt`; do not treat it as live position/HP.
3. **Expanded surfaces and proof boundary:** on `mainPlayer`, `inventory`, `equippedItems`, `quests`, `roster` are omitted when empty; `corpse`, `mercenary`, `waypoints`, `mapSeed`, `leftSkill`, `rightSkill`, and `Item.stackQuantity` are omitted when unavailable. Always handle missing keys (and be tolerant of `null`). Normal paths for inventory/equipment, mercenary, quests, waypoints, single-player roster, left/right skills, hotbar, and keybindings — plus internally forward-hash-verified `mapSeed` — were observed in integrated live in-game acceptance. Corpse/death scenarios, live socket linking, shared-stash page edge cases, and multiplayer roster entries remain static + synthetic proven, and `mapSeed` was not compared with an external seed display (see [SOURCES.md](SOURCES.md)). Inspect `warnings` for chain/read failure strings.
4. **Layers and fixed point:** use `stats` when item/passive layers matter; `statValues` keeps only the first record's normalized value per stat ID. Only the six life/mana/stamina vitals are shifted (`raw >> 8`); other stats use `value == raw` unless added to profile `fixedPoint`.
5. **Bounded and non-transactional data:** a snapshot is a non-atomic observation over time (`capturedAt`), and worker capture is capped at 1024 units across types `0,1,2,4,5` (watch for warning `"unit limit reached: unit results truncated"`). HTTP `limit` never re-reads memory; to see units beyond a small HTTP limit use `limit=1024` and/or specific `type`/`types` queries — note worker storage itself was already bounded at capture time.
