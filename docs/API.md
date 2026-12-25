# d2rradar local HTTP API v1

d2rradar serves a read-only, loopback-only HTTP API over immutable snapshots produced by a single background polling worker. HTTP handlers never read process memory directly and never write game state. The native HTTP route family lives under `/api/v1/...` plus `/health`; the machine-readable OpenAPI 3 document declares `info.version` **`1.2.0`**.

- Default base URL: `http://127.0.0.1:8765`
- Dashboard: `http://127.0.0.1:8765/` (embedded HTML/JS/CSS; details in [CLIENTS.md](CLIENTS.md))
- Interactive OpenAPI page: `http://127.0.0.1:8765/docs`
- Machine-readable specification: [`GET /api/v1/openapi.json`](#get-apiv1openapijson) (OpenAPI 3.0.3, with `components.schemas` `$ref` schemas for DTOs)
- Related documentation:
  - [STRUCTURES.md](STRUCTURES.md) — native layouts, pointer chains, item/ownership rules, stat fixed-point rules, state IDs, skill records, quests, waypoints, roster, map seed, keybindings and hotbar banks
  - [OFFSETS_3.4.95041.md](OFFSETS_3.4.95041.md) — version 3.4.95041 global/offset catalog and UI menu byte indices
  - [SOURCES.md](SOURCES.md) — provenance hashes and explicit separation of static, synthetic-test, and live-observed evidence
  - [CLIENTS.md](CLIENTS.md) — dashboard behavior, SSE/browser integration and bundled client examples
  - [`profiles/schema.json`](../profiles/schema.json) — JSON Schema (Draft 2020-12) for runtime profile files
  - [`profiles/3.4.95041.runtime.json`](../profiles/3.4.95041.runtime.json) — default runtime profile
  - [`profiles/3.4.95041.catalog.json`](../profiles/3.4.95041.catalog.json) — full versioned reference catalog served by `/api/v1/catalog`

## Start and configuration

```bat
go build -mod=readonly -o d2rradar.exe ./cmd/d2rradar
d2rradar.exe -listen 127.0.0.1:8765
```

With no `-profile`, the daemon discovers every `profiles/*.runtime.json` and its matching `*.catalog.json`, then automatically selects the validated profile for the running client. The bundled set supports Steam `3.4.95041` and Battle.net `3.4.95032`.

| Flag | Default | Meaning |
| --- | --- | --- |
| `-profile` | empty (automatic) | Force one runtime profile JSON path and disable discovery; requires `-catalog`. Unknown fields are rejected, `kind` must be `d2rradar.runtimeProfile`, schema version `1`. |
| `-catalog` | empty (automatic) | Catalog for the forced runtime profile; requires `-profile`. Must be a valid JSON object. |
| `-profiles` | `profiles` | Directory scanned for `*.runtime.json` and same-basename `*.catalog.json` when `-profile` is omitted. All candidates are loaded strictly at startup. |
| `-listen` | `127.0.0.1:8765` | Loopback `host:port` bind address. Only loopback hosts (`localhost` case-insensitive, or loopback IPs such as `127.0.0.1` / `::1`) and numeric ports `0..65535` are accepted. `0.0.0.0`, LAN addresses, and empty hosts are rejected at startup. |
| `-pid` | `0` | Specific D2R process ID to open; `0` attaches by process name from the profile. Must fit in `uint32`. |
| `-character` | `""` | Preferred character name for main-player selection (case-insensitive `EqualFold` match on player records with nonzero `unitId`). |
| `-interval` | `500ms` | Polling interval of the background worker (Go duration syntax such as `500ms` or `1s`). Non-positive durations fall back to the built-in `500ms` default. |

The daemon starts before D2R if needed. Attachment is lazy and retried on every polling cycle while unattached. Each discovery pass reads every D2R process identity once and accepts a profile only when both module `SizeOfImage` and exact PE `StringFileInfo FileVersion` match (`0x279b000`/`3.4.95041` for Steam, `0x279c000`/`3.4.95032` for Battle.net). Every matching process is polled once per cycle; the primary snapshot prefers an exact `-character` match, then a present main player, then an in-game session. `/api/v1/sessions` exposes all sessions while `/snapshot` and `/health` describe the primary. No offsets are changed to force a match. Positional arguments, unknown flags, and an unpaired `-profile`/`-catalog` fail startup.

### Web mounts outside the native route table

In the integrated application the HTTP mux also mounts:

- `/` — the embedded dashboard page (`index.html`), with `/styles.css` and `/app.js` served from the same origin. Static asset responses use their own `Content-Type` and are outside the native JSON error/ETag rules below (same-origin Host allowlisting and security headers still apply to native API responses).
- `/docs` — the OpenAPI documentation page (reads `/api/v1/openapi.json`).

Native API routes are matched by **exact path** inside the native API handler (`/health` or `/api/v1/snapshot` with a trailing slash such as `/api/v1/snapshot/` do not match native API routes).

## Transport, security, and request rules

### Methods (`GET` and `HEAD` only)

- Every native route supports `GET` and `HEAD` (also listed as `get` and `head` operations in `/api/v1/openapi.json`).
- For ordinary native routes, `HEAD` executes the same host, method, route, and query validation and returns the same status code and headers as `GET` (including `ETag`, `Vary`, and `Content-Encoding` on catalog), with an empty body — including error responses. `HEAD /api/v1/events` returns `200` SSE headers and returns immediately without streaming.
- Any other method (`POST`, `PUT`, `DELETE`, `PATCH`, `OPTIONS`, ...) returns `405 Method Not Allowed`, header `Allow: GET, HEAD`, and a JSON error envelope with code `method_not_allowed`.

### Response headers, content types, and CORS

Every native API response — success or error, `GET` or `HEAD` — sets:

- `Cache-Control: no-store`
- `X-Content-Type-Options: nosniff`

Additional content headers by response kind:

| Response kind | Content headers |
| --- | --- |
| JSON `200` / error responses | `Content-Type: application/json`. Bodies from `writeJSON` (health, OpenAPI, errors) end with `\n` (`json.Encoder`); ETag-backed bodies (`json.Marshal`) have no trailing newline. |
| ETag-backed `304 Not Modified` | `ETag` present (plus `Vary: Accept-Encoding` on `/api/v1/catalog`); **no response body**, no `Content-Type: application/json`, and no `Content-Encoding: gzip`. |
| `/api/v1/catalog` gzip `200` | `Content-Type: application/json`, `Content-Encoding: gzip`, `Vary: Accept-Encoding`, `ETag`. |
| `/api/v1/events` `200` (SSE) | `Content-Type: text/event-stream; charset=utf-8`, `X-Accel-Buffering: no`, plus the two headers above. |

**No CORS headers are ever emitted.** There is no `Access-Control-Allow-Origin` header, and `OPTIONS` preflight requests receive `405`. Browser pages loaded from another origin cannot read responses via cross-origin fetch; use the same-origin dashboard, a local script, `curl`, or a native client.

The underlying HTTP server uses `ReadHeaderTimeout: 5s`, `ReadTimeout: 15s`, `WriteTimeout: 15s`, `IdleTimeout: 60s`, and `MaxHeaderBytes: 32768` (32 KiB). Long-lived SSE connections override the server-wide `WriteTimeout` on a **per-write basis**: each stream write/flush sets a bounded write deadline via `http.NewResponseController(w)` instead of leaving an unbounded connection, so idle streams are not cut off by the 15 s server `WriteTimeout` while a stalled client eventually fails `Write`/`Flush` and is disconnected.

### `Host` header allowlist (anti-DNS-rebinding)

The `Host` header is checked on **every** native request, before method or route handling:

1. Hostname must be `localhost` (case-insensitive) or an IP address for which `IsLoopback()` is true (e.g. `127.0.0.1`, `127.0.0.2`, `::1` written as `[::1]`, `[::1]:8765`, or bare `::1`). Hostnames such as `example.invalid` and `0.0.0.0` are rejected.
2. Port handling:
   - Normally the bound listen port must match exactly: when listening on `127.0.0.1:8765`, `Host: 127.0.0.1:8765` and `Host: localhost:8765` pass, while `Host: 127.0.0.1` (missing port) or `Host: 127.0.0.1:9999` fail. After binding an ephemeral port (`-listen 127.0.0.1:0`), the actual bound port becomes the required Host port.
   - Only if the configured expected port is unset or `"0"` (embedded/test use) is an omitted port or any numeric port `1..65535` accepted.

Failure returns `403 Forbidden` with error code `forbidden_host`.

### Request evaluation order

Checks run in a fixed order on native routes, which determines which error wins when several things are wrong:

1. `Cache-Control` and `X-Content-Type-Options` are set; `HEAD` body suppression is enabled.
2. **Host allowlist** → `403 forbidden_host`.
3. **Method check** (`GET` or `HEAD`) → `405 method_not_allowed` (so `POST` to an unknown API path returns `405`, not `404`).
4. **Route match** inside the native router → `404 not_found` for any path not in the eleven native routes below (`/health/` or `/api/v1` return `404`).
5. **Query parameter validation** on `/api/v1/snapshot` and `/api/v1/units` → `400` before checking whether a snapshot exists (an invalid `limit`, `types`, `type`, `activeOnly`, or `corpses` returns `400` even before game attach). Player endpoints, `/health`, `/api/v1/profile`, `/api/v1/catalog`, `/api/v1/events`, and `/api/v1/openapi.json` ignore unknown query parameters and do not validate filter parameters.
6. **Snapshot availability** on `/api/v1/snapshot`, `/api/v1/units`, and `/api/v1/player*` → `503 snapshot_unavailable` if no snapshot has ever been published; on `/api/v1/sessions` → `503 sessions_unavailable` when no sessions exist or the store has no multi-session support.
7. **Main-player presence** on `/api/v1/player*` (after snapshot availability) → `404 player_not_found` if the stored snapshot's `mainPlayer` is `null`.

On `/api/v1/events`, SSE stream admission additionally enforces the concurrent stream cap (default **8** concurrent streaming clients) and returns `429 sse_client_limit` when exceeded.

Unrecognized query parameters (for example `foo=bar`) are silently ignored. Percent-encoded characters in parameter values are decoded by standard URL query parsing before validation.

### Weak ETags and conditional requests (`If-None-Match` → `304`)

Endpoints **with** weak ETag support:

- `/api/v1/profile` (ETag precomputed once per configured profile at server construction)
- `/api/v1/catalog` (ETag precomputed once per configured catalog over the compacted identity JSON bytes)
- `/api/v1/snapshot`, `/api/v1/sessions`, `/api/v1/units`, `/api/v1/player`, `/api/v1/player/stats`, `/api/v1/player/skills` (ETag computed over the exact serialized response bytes for the current request, including active filters and `stale` status at request time)

Endpoints **without** ETag support: `/health`, `/api/v1/events`, and `/api/v1/openapi.json` (sending `If-None-Match` to them is ignored and they return `200` normally).

ETag format and matching rules:

- An ETag has the exact shape `W/"<32 lowercase hex characters>"`: `W/"` + hex of the first 16 bytes of SHA-256 of the serialized body + `"`.
- `If-None-Match` supports multiple header lines and comma-separated values. Each candidate is trimmed; an optional `W/` or `w/` prefix is stripped on both sides before comparison (**weak comparison**). The wildcard `*` also matches whenever the request would otherwise return `200`.
- On match for a request that would return `200`, the server returns `304 Not Modified` with the current `ETag` header and an **empty body** (and no `Content-Type` or `Content-Encoding`). Non-200 responses (`400`, `404`, `503`, etc.) never produce `304`.
- The same ETag is used for identity and gzip variants of `/api/v1/catalog` (both represent the same compacted JSON resource).
- Snapshot and player ETags hash `snapshotId`, `capturedAt`, `stale`, and the full DTO payload: they therefore change on every new capture and also when `stale` flips at the same `snapshotId`. Filter parameters affect the hashed payload, so **cache ETags per complete URL including query string**. Because `Cache-Control: no-store` is still sent on `200` responses, clients wishing to use conditional requests should retain the last `ETag` and explicitly send `If-None-Match` (browsers or intermediaries are not required to cache automatically).

### Catalog gzip negotiation (`Accept-Encoding`)

Only `/api/v1/catalog` is compressed; all other JSON endpoints serve identity JSON (no response compression).

- Gzip bytes and ETag are precomputed once per configured profile at startup from its compacted catalog JSON.
- `/api/v1/catalog` always sets `Vary: Accept-Encoding` (on both `200` and `304`).
- `Accept-Encoding` parsing (case-insensitive for coding name and `q=` parameter name):
  - If any explicit `gzip` coding token appears across the header values, it governs: gzip is used iff its `q` value (default `1.0` when omitted, `0` when unparseable) is `> 0`. Explicit `gzip;q=0` therefore disables gzip **even if** `*;q=1` is present.
  - If no explicit `gzip` token appears, `*` (wildcard) enables gzip when its `q` value is `> 0`.
  - Examples returning `Content-Encoding: gzip`: `gzip`, `GZIP`, `br, *;q=0.5`, `gzip;q=1`. Examples returning identity: `gzip;q=0`, `gzip;q=0, *;q=1`, `identity`, `br`.
- When returning a gzip `200`, `Content-Encoding: gzip` is set. A matching `If-None-Match` returns `304` **without** `Content-Encoding`. `HEAD` mirrors the `GET` headers (including `Content-Encoding: gzip` when negotiated) with no body.

### Read-only and address safety boundary

- `Unit`, `Client`, `Hover`, `Stat`, `Skill`, and all nested item/quest/roster DTOs contain logical game values only: **no virtual addresses, pointers, module base addresses, process handles, or raw memory dumps**.
- `/health` exposes a numeric target `processId` (when attached and nonzero) for attach diagnostics; a PID is an OS process identifier, not a memory address or handle. It never exposes process handles or module base addresses.
- `/api/v1/profile` exposes only sanitized identity metadata for the active version (including module image size `sizeOfImage` as a hex string).
- `/api/v1/catalog` serves the active version's static offset catalog (RVAs and structure offsets from JSON, not live heap addresses). Catalog function/site anchors are documentation only; the runtime never calls, hooks, or patches them.
- The API has no write, patch, injection, input, game-create/join, or process-control route.

## Lifecycle, attachment, and stale semantics

### Snapshot production

- One worker goroutine owns the reader and polls on a ticker (`-interval`, default `500ms`), polling immediately once at startup. Published snapshots are immutable once stored; HTTP requests only read and filter the latest published snapshot.
- Each worker poll asks the reader for native unit types **`0, 1, 2, 4, 5`** with a worker capture cap of **1024 units total**. Native type `3` (missile) is marked unused in the version 3.4.95041 profile and is not captured by default. Independently, main-player selection always scans up to **1024** type-0 player records first.
- Capture is a bounded, non-transactional observation: memory can change during reading. `capturedAt` records capture start time (UTC), and partial read failures or limits are reported in `warnings` (deduplicated, up to 64 unique non-empty strings). A unit missing from a partial or stale snapshot does not prove it left the game.
- Before storing a successful snapshot, the worker normalizes nil `units` and `warnings` to empty arrays. Reader-produced `stats`, `stateMasks`, `stateIds`, `stateList`, `skillList` arrays and `statValues`, `skills`, `stateNames`, `menus` maps are initialized non-nil so they serialize as `[]` and `{}` rather than `null`.
- `activeOnly` and `corpses` filtering and HTTP `limit` run only on newly allocated response slices; they never mutate the stored snapshot or trigger memory reads.

### Worker state transitions

| Phase | Worker `Status` | `/health` | `/api/v1/snapshot` and `/api/v1/units` | `/api/v1/player`, `/stats`, `/skills` | `/api/v1/events` (SSE) |
| --- | --- | --- | --- | --- | --- |
| Before first successful poll (no D2R or initial attach failing) | `attached=false`, `stale=true`, `lastSuccess=nil` | HTTP `200`, `status:"degraded"`, `attached:false`, `stale:true`, `lastSuccess:null`, `lastError:null` initially or `"game data unavailable"` after a failed poll; `processId` omitted | `503 snapshot_unavailable` (after query validation) | `503 snapshot_unavailable` | Open stream (`200`); no frames emitted yet (heartbeats continue) |
| Latest poll succeeded | `attached=true`, `stale=false`, `lastSuccess=<now UTC>`, `lastError=""` | HTTP `200`, `status:"ok"`, `attached:true`, `stale:false`, `lastError:null` | HTTP `200`, `stale:false`, latest snapshot | HTTP `200` when `mainPlayer != null`, else `404 player_not_found`; `stale:false` | Emits on connect and whenever `snapshotId` increments |
| Poll failed after an earlier success | `attached=false`, `stale=true`, `lastSuccess` retained, internal `lastError` set | HTTP `200`, `status:"degraded"`, `attached:false`, `stale:true`, `lastSuccess` retained, `lastError:"game data unavailable"`, `processId` omitted | HTTP `200`, last retained snapshot served with `stale:true`, original `snapshotId` and `capturedAt` | Retained `mainPlayer` returned with `stale:true` (`200`), or `404 player_not_found` if retained `mainPlayer` was `null` | Emits only if `snapshotId` changed — a pure `stale` flip without new `snapshotId` emits **no** SSE frame (poll `/health` to observe it promptly) |

Additional lifecycle rules:

- `/health`, `/api/v1/profile`, `/api/v1/catalog`, `/api/v1/openapi.json`, and `/api/v1/events` return `200` independently of game attachment (`/health` `status` is `"ok"` iff `attached && !stale`, else `"degraded"`). `/health` staying HTTP `200` with `"degraded"` means the HTTP daemon is up, not that game data is fresh.
- On a failed poll, the reader's process handle is closed and `lastSuccess` is not advanced, so the next poll reattaches from scratch and verifies module identity fail-closed via Toolhelp `SizeOfImage` (`module SizeOfImage mismatch` on mismatch, after process-name or `-pid` selection). Every poll performs a core UnitTable read preflight so an unreadable stale handle cannot publish an empty `stale:false` snapshot.
- Raw worker/attach errors are never returned over HTTP. `/health.lastError` is always either `null` or the fixed string `"game data unavailable"`. `/health.lastErrorCode` (omitted when empty) carries only a stable machine code: a non-empty `ErrorCode() string` from a coded worker error, `core_read_failed` on uncoded failures, or `no_main_player` when a poll succeeded (`attached:true`, `stale:false`, `lastError:""`) with `mainPlayer:null`; it clears on a healthy in-game poll.
- `stale:true` on HTTP responses is copied from the current worker status **at request time** (it is not stored inside the immutable snapshot itself). Consumers must treat stale snapshots as historical observations and never as live truth.

## Endpoints overview

| Method & path | Query parameters | Success body | Possible non-200 statuses (after valid `Host` and `GET`/`HEAD`) | ETag |
| --- | --- | --- | --- | --- |
| `GET`/`HEAD /health` | None (unknown ignored) | `Health` | `403`, `405` | No |
| `GET`/`HEAD /api/v1/profile` | None (unknown ignored) | `ProfileInfo` | `304`, `403`, `405` | Weak |
| `GET`/`HEAD /api/v1/catalog` | None (headers `Accept-Encoding`, `If-None-Match`) | Catalog JSON object (identity or gzip) | `304`, `403`, `405` | Weak |
| `GET`/`HEAD /api/v1/snapshot` | `types`, `limit`, `activeOnly`, `corpses` | `SnapshotResponse` | `304`, `400`, `403`, `405`, `503` | Weak |
| `GET`/`HEAD /api/v1/sessions` | None (unknown ignored) | `SessionsResponse` | `304`, `403`, `405`, `503` (`sessions_unavailable`) | Weak |
| `GET`/`HEAD /api/v1/units` | `type` (**required**), `limit`, `activeOnly`, `corpses` | `UnitsResponse` | `304`, `400`, `403`, `405`, `503` | Weak |
| `GET`/`HEAD /api/v1/player` | None (unknown ignored) | `PlayerResponse` | `304`, `403`, `404`, `405`, `503` | Weak |
| `GET`/`HEAD /api/v1/player/stats` | None (unknown ignored) | `PlayerStatsResponse` | `304`, `403`, `404`, `405`, `503` | Weak |
| `GET`/`HEAD /api/v1/player/skills` | None (unknown ignored) | `PlayerSkillsResponse` | `304`, `403`, `404`, `405`, `503` | Weak |
| `GET`/`HEAD /api/v1/events` | None (unknown ignored) | SSE stream (`text/event-stream`); `HEAD` → `200` empty | `403`, `405`, `429` (`sse_client_limit` on `GET` above stream cap), (`500` defensive) | No |
| `GET`/`HEAD /api/v1/openapi.json` | None (unknown ignored) | OpenAPI 3.0.3 document | `403`, `405` | No |

All non-`304` error responses use the uniform [ErrorResponse](#errorresponse) envelope.

### `GET /health`

Returns `200 OK` whenever the HTTP daemon can answer and the `Host` is allowed. `status` is `"ok"` only when `attached` is `true` and `stale` is `false`. Does **not** use an ETag and never returns `503` for degraded game state.

Example (healthy attached worker; diagnostic values change over time):

```json
{
  "attached": true,
  "build": "3.4.95041",
  "fileVersion": "3.4.95041",
  "lastError": null,
  "lastPollDurationMs": 18,
  "lastSuccess": "2026-12-25T12:00:00.2726325Z",
  "pollFailuresTotal": 0,
  "pollsTotal": 142,
  "processId": 12345,
  "reattachesTotal": 0,
  "stale": false,
  "status": "ok"
}
```

#### `Health` fields

| Field | JSON type | Nullable / presence | Description |
| --- | --- | --- | --- |
| `status` | string | Always present | `"ok"` when `attached && !stale`; otherwise `"degraded"`. Never HTTP `503` for degraded game state. |
| `build` | string | Always present | Full game version from the active snapshot profile (`"3.4.95041"` or `"3.4.95032"`); the default profile is used before the first snapshot. |
| `fileVersion` | string | Always present | Expected PE `StringFileInfo` `FileVersion` for the selected profile (`"3.4.95041"` or `"3.4.95032"`). |
| `attached` | boolean | Always present | `true` when the latest polling cycle succeeded. Set to `false` after any failed poll, even when an older snapshot is retained. |
| `lastSuccess` | string (RFC3339Nano, UTC) | `null` until first success | Timestamp when the worker last completed a successful snapshot publication. Retained (not cleared) after later failures. |
| `stale` | boolean | Always present | `true` when no fresh game data is available: initially `true`, `false` after a successful poll, and back to `true` after a failed poll. |
| `lastError` | string | `null` or string | `null` at initial startup and after a successful poll; `"game data unavailable"` after a failed poll. Never contains file paths, handles, or raw OS errors. |
| `lastErrorCode` | string | **Omitted** when empty (`omitempty`) | Safe coded status: non-empty `ErrorCode()` of a failed poll, `core_read_failed` otherwise on poll failure, or `no_main_player` on a successful poll with `mainPlayer:null`. |
| `pollsTotal` | integer (`uint64`) | Always present (non-null) | Total completed poll attempts recorded by this worker (increments on both success and failure, starting from 0 at daemon start; attempts canceled by shutdown or finishing after close are not counted). |
| `pollFailuresTotal` | integer (`uint64`) | Always present (non-null) | Number of poll attempts in `pollsTotal` that returned an error. Equals `pollsTotal` minus successful polls. |
| `reattachesTotal` | integer (`uint64`) | Always present (non-null) | Successful reattachments **after** an earlier attach: increments when a poll succeeds while previously `everAttached` and either previous `attached` was `false` (reattach after failure) or the reported target PID changed to a different nonzero PID while continuously attached. Initial successful attach does not increment this counter. |
| `lastPollDurationMs` | integer (int64) | Always present (non-null) | Wall-clock duration of the most recent completed poll attempt in milliseconds (`0` before the first poll completes). Measures read duration, not ticker period. |
| `processId` | integer (`uint32`) | **Omitted** when `0` (`omitempty`) | Target process ID reported by the attached reader (explicit `-pid` or resolved attached PID). Omitted when unattached/zero after failures. |
| `serviceVersion` | string | Optional; omitted by default `d2rradar.exe` | Emitted only when the server is constructed with a non-empty `Config.Build` label (an embedding option). |

When `processId` is omitted, it is absent from JSON rather than `null`. Process handles and module base addresses are never exposed in `Health`.

### `GET /api/v1/profile`

Returns sanitized identity from the profile matching the latest snapshot's `build`, with a precomputed weak `ETag` and `If-None-Match`/`304` support. Before the first snapshot, the first discovered profile (newest bundled version) is returned. A stale snapshot retains its version. Exposes no offsets, module base addresses, or handles. `sizeOfImage` is formatted with lowercase hexadecimal digits (`0x279b000` or `0x279c000`).

Example:

```json
{
  "schemaVersion": 1,
  "kind": "d2rradar.runtimeProfile",
  "build": "3.4.95041",
  "fileVersion": "3.4.95041",
  "processName": "d2r.exe",
  "moduleName": "D2R.exe",
  "sizeOfImage": "0x279b000"
}
```

#### `ProfileInfo` fields

| Field | JSON type | Description |
| --- | --- | --- |
| `schemaVersion` | integer | Runtime profile schema version (`1`). |
| `kind` | string | Profile document kind discriminator, `"d2rradar.runtimeProfile"`. |
| `build` | string | Full game version used for identity validation (`"3.4.95041"`). |
| `fileVersion` | string | Required PE `StringFileInfo` `FileVersion` (`"3.4.95041"`). |
| `processName` | string | Process executable name used for automatic attachment by name (`"d2r.exe"`). |
| `moduleName` | string | Module name whose image size is validated (`"D2R.exe"`). |
| `sizeOfImage` | string | Required module `SizeOfImage` formatted as lowercase hex string with `0x` prefix (`"0x279b000"`). |

### `GET /api/v1/catalog`

Returns the catalog matching the latest snapshot's `build` (or the default profile before the first snapshot). Every configured catalog is compacted once at startup (`json.Compact` — insignificant whitespace removed, string contents preserved) and served from precomputed bytes with `200 OK` (identity or negotiated gzip). It is static profile documentation, not a live memory read, and supports version-specific weak `ETag` + `If-None-Match` (`304`) and `Vary: Accept-Encoding` gzip as documented above.

Top-level keys and sizes in the bundled version 3.4.95041 catalog:

| Key | Contents |
| --- | --- |
| `schemaVersion`, `kind` | Catalog format version (`1`) and kind (`"d2rradar.offsetProfile"`). |
| `provenance`, `evidenceGuide` | Verification date, SHA-256/size pairs of offline artifacts, verification summary, and evidence guide. |
| `moduleIdentity` | Expected module identity fields (`FileVersion`, `SizeOfImage`, etc.). |
| `offsetFields` | Object of 22 named global offset/RVA entries with access rules and availability notes. |
| `hardcodedGlobals` | Object of 16 additional global RVA/constants entries. |
| `aobSignatures` | Array of 15 AOB byte signatures and verification metadata. |
| `unitTable`, `structs`, `tables` | UnitTable layout, native structure layout groups (14 keys), and reference table groups (12 keys). |
| `dereferenceChains` | 10 named pointer-chain step descriptions. |
| `codeReferencesReadOnlyRadarMayUse` | Documentation code-reference anchors (12 entries). Never called or patched. |
| `engineAddressCatalog` | Canonical engine address catalog: 123 unique canonical RVAs (`31` globals, `79` function anchors, `13` site anchors) plus `118` RFC 6901 JSON Pointer `aliases`. |
| `sharedEngineStructures` | Data-table structure layout groups (5 entries). |

Human-readable explanations of offsets and layouts are in [OFFSETS_3.4.95041.md](OFFSETS_3.4.95041.md) and [STRUCTURES.md](STRUCTURES.md). Entries marked unavailable or candidate are research/evidence notes, not supported runtime reads.

### Common query filter validation (`snapshot` and `units`)

Both `/api/v1/snapshot` and `/api/v1/units` validate the following strictly (ASCII digits only for numbers; booleans exact lowercase `true`/`false`; repeated values rejected where noted):

| Parameter | Applies to | Required | Default | Valid values and strict validation rules | Error code on failure (`400`) |
| --- | --- | --- | --- | --- | --- |
| `type` | `/units` | **Yes** | None | One integer `0..5` in ASCII digits. Must appear **exactly once**: missing `type`, `type=`, or `type=0&type=1` fail with message `"exactly one type query parameter in 0..5 is required"`. Present once but empty, non-digit (`abc`, `-1`, `0x1`), or outside `0..5` (e.g. `6`) fails with message `"type must be an integer in range 0..5"`. | `invalid_type` |
| `types` | `/snapshot` | No | No type filter | Comma-separated integers `0..5`, e.g. `types=0,1,2,4,5`. Must appear **exactly once** and be non-empty when present. Each token must be pure ASCII digits parsing to `0..5`; whitespace is not trimmed (`types=0, 1` fails), empty tokens fail (`types=0,,1` or trailing comma), signs fail (`-1`, `+1`). Duplicate values (`types=1,1`) deduplicate into a set. | `invalid_types` |
| `limit` | Both | No | `256` | Integer `1..1024` in ASCII digits only (no sign, decimal point, or spaces). Must appear **at most once** (`limit=1&limit=2` fails). | `invalid_limit` |
| `activeOnly` | Both | No | `false` | Exact lowercase literal `true` or `false`, appearing at most once. Values such as `yes`, `1`, `TRUE`, empty, or repeated fail. | `invalid_active_only` |
| `corpses` | Both | No | `true` | Exact lowercase literal `true` or `false`, appearing at most once. Values such as `0`, `FALSE`, empty, or repeated fail. | `invalid_corpses` |

Exact `error.message` strings for filter `400`s (see [Errors](#errors)):

- `invalid_limit`: `"limit must be an integer between 1 and 1024"`
- `invalid_types`: `"types must be a comma-separated list of unit types 0..5"`
- `invalid_active_only`: `"activeOnly must be true or false"`
- `invalid_corpses`: `"corpses must be true or false"`

Filter semantics and evaluation order:

1. Type match (`u.unitType == type` on `/units`; membership in `types` set on `/snapshot` when `types` is given).
2. **`activeOnly` (when `true`):** drops type-0/1 units with `x == 0 || y == 0`; type-0 players additionally require `area != 0`. Types `2, 4, 5` (and `3` if ever present) are unaffected. The coordinate test is `== 0` (not `< 0` / `<= 0`).
   - The runtime reader currently populates `area` only for players. Monsters with valid nonzero coordinates are therefore retained even when their stored `area` is `0` (unresolved), rather than being misclassified as placeholders.
3. **`corpses` (when `false`):** drops units with `isCorpse == true` for **all** unit types. Default `true` preserves corpses.
4. Result selection: `/snapshot` preserves stored capture order and takes the first `limit` surviving entries (no sorting). `/units` sorts all surviving matches first and then truncates to `limit` (`count` is computed after all filters and **before** `limit` truncation).

Filtering creates a new slice and never mutates the published snapshot or triggers memory reads. Because worker capture itself is capped at 1024 units per poll, `/snapshot` has no `count`/`truncated` metadata — compare `len(units)` with `limit`, and watch `warnings` for `"unit limit reached: unit results truncated"` (capture-level cap). `/units` explicitly reports `count`, `returned`, and `truncated` relative to stored matching units.

### `GET /api/v1/snapshot`

Returns the latest stored snapshot with optional filtering of its `units` array (using the four parameters in the table above).

- `types` order and duplicates do not reorder `units`; stored capture order is preserved before `limit`.
- Querying `types=3` is syntactically valid and returns `200` with `"units": []` on the default daemon (type `3` is never captured by default worker polls).
- `client` and `mainPlayer` are **not** filtered by `types`, `activeOnly`, `corpses`, or `limit`: `types=1` still returns the full `client` object and `mainPlayer` (or `null`), even though `mainPlayer` is type `0` and may be filtered out of `units`. When type `0` passes filters and survives `limit`, the main player also appears in `units` with `isMain: true` — but the `units` copy does **not** carry the `mainPlayer`-only enrichment fields (`inventory`, `quests`, etc.; see [Player-scoped enrichment placement](#player-scoped-enrichment-placement)).
- Before first successful capture returns `503 snapshot_unavailable` (after filter validation). If a snapshot exists but is stale, returns `200` with `stale: true` and weak `ETag`.

Example request:

```text
GET /api/v1/snapshot?types=0,1&limit=100&corpses=false HTTP/1.1
Host: 127.0.0.1:8765
```

#### `SnapshotResponse` fields

| Field | JSON type | Nullable / empty rule | Description |
| --- | --- | --- | --- |
| `snapshotId` | integer (`uint64`) | Always present | Monotonically increasing local snapshot counter per daemon run (starts at `1`, increments per capture in the reader, resets on daemon restart). Not a game-server tick or cross-process ID. |
| `capturedAt` | string | Always present | RFC3339/RFC3339Nano UTC timestamp of capture start. Observation time only — memory is not read transactionally. |
| `build` | string | Always present | Full game version from the profile used for this capture (`"3.4.95041"`). |
| `client` | `Client` object | Always an object (never `null`) | Client-wide state captured with this snapshot, including `hotbar`/`keyBindings` when available. See [`Client`](#client). |
| `mainPlayer` | `Unit` object | **`null`** when no main player selected | Selected main player with `isMain: true` and player-scoped enrichment fields when non-empty. `isMain: true` can coexist with `client.inGame: false` if `x <= 0`, `y <= 0`, or `area == 0`. |
| `units` | array of `Unit` | Always an array (`[]` when none match) | Units retained after type/`activeOnly`/`corpses` filters and `limit` truncation, in stored capture order. Includes inactive native records and player-category pseudo-units. |
| `warnings` | array of strings | Always an array (`[]` when none) | Sanitized, deduplicated partial-read and capture diagnostics (max 64 unique strings). Human-readable strings, not guaranteed-stable machine codes; do not branch on exact text. |
| `stale` | boolean | Always present | Current worker `stale` flag at HTTP request time. Included in the ETag hash. |

Illustrative `client` fragment (shortened for readability — real responses include all 20 `menus` keys, all 16 hotbar slots when the bank read succeeds, and all 59 `keyBindings` entries when keybinding decode succeeds):

```json
{
  "inGame": false,
  "ping": null,
  "fps": 54,
  "expansion": null,
  "legacyGraphics": false,
  "menus": { "Inventory": false, "Character": false, "MapShown": false, "Stash": false },
  "hover": { "isHovered": false, "unitType": 0, "unitId": 0 },
  "hotbar": [
    { "slot": 0, "skillId": -1, "key1": [48, 0], "key2": [0, 0] }
  ],
  "keyBindings": {
    "Inventory": { "key1": [105, 0], "key2": [0, 0] },
    "skillSlot0": { "key1": [48, 0], "key2": [0, 0] }
  }
}
```

### `GET /api/v1/units`

Returns a deterministic, single-type view of the latest stored snapshot with explicit count and truncation metadata. Requires `type` and accepts `limit`, `activeOnly`, `corpses`.

Behavior:

- Filters stored units by `unitType == type`, then `activeOnly` and `corpses` (see [Common query filter validation](#common-query-filter-validation-snapshot-and-units)); monsters with valid coordinates remain active when their stored `area` is unresolved.
- Sorts surviving matches with a stable sort by: **`unitId` ascending → `x` ascending → `y` ascending → `name` ascending** (`name` compared by Go string `<`, i.e. byte-wise UTF-8 order).
- `total := len(matched)` is taken **after** filtering and **before** limit truncation. Truncates the sorted list to `limit` and sets `count = total`, `returned = len(units)` (`min(count, limit)`), `truncated = count > returned`.
- ETag is computed over the response struct (which includes `type`, `count`, `returned`, `limit`, `truncated`, `stale`, and the sorted `units` array). Identical requests with the same `If-None-Match` return `304` when nothing relevant changed.
- Query validation `400` takes precedence over `503 snapshot_unavailable`. With no stored snapshot and valid parameters, returns `503`. With a stale stored snapshot, returns `200` with `stale: true`.
- Valid but uncaptured type `3` returns `200` with `count: 0, returned: 0, truncated: false, units: []`.

Example response (type `1` with no matching non-corpse monsters):

```json
{
  "type": 1,
  "count": 0,
  "returned": 0,
  "limit": 256,
  "truncated": false,
  "stale": false,
  "units": []
}
```

#### `UnitsResponse` fields

| Field | JSON type | Description |
| --- | --- | --- |
| `type` | integer | Echo of the validated requested unit type (`0..5`). |
| `count` | integer | Total units of that type surviving `activeOnly`/`corpses` filters **before** `limit` truncation. |
| `returned` | integer | Number of `Unit` objects in `units` (`min(count, limit)`). |
| `limit` | integer | Effective response limit (`1..1024`; default `256`). |
| `truncated` | boolean | `true` when `count` exceeds `returned` because of `limit`. Worker capture itself is capped at 1024 stored units across all types, so `count` reflects stored units, not an unbounded game census. |
| `stale` | boolean | Worker `stale` flag at request time. |
| `units` | array of `Unit` | Matching units sorted by `unitId`, `x`, `y`, `name`, truncated to `limit`. Always an array (`[]` when `returned` is `0`). |

### `GET /api/v1/sessions` — `SessionsResponse`

Returns the immutable per-process `SessionSnapshot` list published by a multi-session store (`MultiReader` / `Worker.Sessions()`), alongside the worker's current `stale` flag. It supports weak `ETag` + `If-None-Match`/`304` and `GET`/`HEAD` (`HEAD` returns the same headers/status with an empty body) and never triggers game memory reads itself.

- Returns `503` with code `sessions_unavailable` when the store does **not** implement `Sessions()`, or when `Sessions()` is currently empty (no session snapshots yet). Unlike `/api/v1/snapshot`, no earlier retained snapshot is substituted.
- `SessionsProvider` is an optional interface; plain single-snapshot stores and stores without session support are handled safely and return `503` rather than erroring or returning `null`.

`SessionsResponse` fields: `sessions` (non-null array of `SessionSnapshot`) and `stale` (boolean, current worker stale state at request time). Each `SessionSnapshot` contains:

| Field | JSON type | Description |
| --- | --- | --- |
| `processId` | integer (`uint32`) | OS process ID of this session's D2R client. |
| `build` | string | Full game build string selected for this session. |
| `fileVersion` | string | PE `StringFileInfo` `FileVersion` for this session's profile. |
| `primary` | boolean | `true` for the primary session that backs `/api/v1/snapshot`; unchanged by this endpoint. |
| `snapshot` | `Snapshot` object | Full nested snapshot for this process (`snapshotId`, `capturedAt`, `build`, `client`, `mainPlayer` (`null` in lobby), `units`, `warnings`); `snapshot.warnings.length` is the per-session warning count. |

The dashboard polls `/api/v1/sessions` alongside `/health` and renders a responsive Sessions panel (PID, build, primary badge, character name or Lobby, area, life/maxLife, per-session warning count). Game strings are inserted with `textContent` only (never HTML-parsed), and a `503` response clears previously displayed session rows.

### Player endpoints: `GET /api/v1/player`, `/api/v1/player/stats`, `/api/v1/player/skills`

All three return focused views of the current `mainPlayer` from the latest stored snapshot. They never trigger a memory read, never accept filter parameters (unknown query parameters are ignored), and support weak ETag + `If-None-Match`/`304` on `200` responses.

Shared status rules:

| Condition | Result |
| --- | --- |
| No snapshot has ever been published (`store.Snapshot() == nil`) | `503` `snapshot_unavailable` (`"no snapshot available yet"`), checked **before** `mainPlayer` presence |
| Snapshot exists but `snap.MainPlayer == nil` (for example in lobby / character not yet loaded) | `404` `player_not_found` with message `"main player is not present in the stored snapshot"` |
| Snapshot and `mainPlayer` present (fresh or retained-stale) | `200 OK` with `stale` from current worker status and `ETag` header; `304` on matching `If-None-Match` |

#### `GET /api/v1/player` — `PlayerResponse` fields

| Field | JSON type | Nullable | Description |
| --- | --- | --- | --- |
| `snapshotId` | integer | Never `null` | Identifier of the stored snapshot from which `mainPlayer` was read. |
| `capturedAt` | string (RFC3339) | Never `null` | Capture timestamp of that stored snapshot. |
| `stale` | boolean | Never `null` | Current worker `stale` flag at request time. |
| `mainPlayer` | `Unit` object | Never `null` on `200` | Full `mainPlayer` `Unit` including player-scoped enrichment fields (`inventory`, `equippedItems`, `corpse`, `mercenary`, `quests`, `waypoints`, `roster`, `mapSeed`) when non-empty/available. Identical to the `mainPlayer` object embedded in `/api/v1/snapshot`. |

#### `GET /api/v1/player/stats` — `PlayerStatsResponse` fields

| Field | JSON type | Nullable | Description |
| --- | --- | --- | --- |
| `snapshotId` | integer | Never `null` | Stored snapshot identifier. |
| `capturedAt` | string (RFC3339) | Never `null` | Stored snapshot capture timestamp. |
| `stale` | boolean | Never `null` | Current worker `stale` flag at request time. |
| `stats` | array of `Stat` | Never `null` (`[]` normalized if empty/nil) | `mainPlayer.stats` — all decoded native stat records in source order, preserving duplicate IDs and layers. |
| `statValues` | object of `string: integer` | Never `null` (`{}` normalized if empty/nil) | `mainPlayer.statValues` — first normalized value per stat ID keyed by lower-camel display name (or `stat_<id>`). |

#### `GET /api/v1/player/skills` — `PlayerSkillsResponse` fields

| Field | JSON type | Nullable | Description |
| --- | --- | --- | --- |
| `snapshotId` | integer | Never `null` | Stored snapshot identifier. |
| `capturedAt` | string (RFC3339) | Never `null` | Stored snapshot capture timestamp. |
| `stale` | boolean | Never `null` | Current worker `stale` flag at request time. |
| `skills` | object of `string: Skill` | Never `null` (`{}` normalized) | `mainPlayer.skills` keyed by decimal native skill ID string (`"0"`, `"35"`, ...). |
| `skillList` | array of `Skill` | Never `null` (`[]` normalized) | `mainPlayer.skillList` — same deduplicated skills sorted numerically by `id` ascending. |

### `GET /api/v1/events` — native Server-Sent Events

Streams stored snapshots from the service store over SSE. Handlers never touch game memory.

**Headers on `200`:** `Content-Type: text/event-stream; charset=utf-8`, `Cache-Control: no-store`, `X-Accel-Buffering: no`, `X-Content-Type-Options: nosniff`.

- **`HEAD`:** writes `200 OK` with the SSE headers and returns immediately with no body and no stream.
- **No ETag / gzip / filters / replay:** `If-None-Match`, `Last-Event-ID`, `Accept-Encoding`, `types`, `limit`, `activeOnly`, and `corpses` are all ignored. Every emitted event contains the **full unfiltered stored `units` slice** (`[]` normalized if nil, up to worker cap 1024) in `SnapshotResponse` shape. `Last-Event-ID` resume is **not** implemented: each connection tracks only its own last-emitted `snapshotId` starting unset, so reconnecting delivers the current stored snapshot immediately even if its ID was seen before reconnect.
- **Initial frame:** if a snapshot already exists in the store when the client connects, the stream immediately emits it. If no snapshot exists yet, no data frame is sent until one is published.
- **Change detection:** the loop ticks every `ssePoll` (default **100 ms**, configurable by an embedding server via `Config.SSEPollInterval`, independent of the worker's `-interval`). It emits a frame **only when** a snapshot exists and `snap.SnapshotID != lastEmittedSnapshotID` for that connection.
- **Heartbeat:** emits `: heartbeat\n\n` every `sseHeartbeat` (default **15 s**, configurable via `Config.SSEHeartbeat`). Heartbeats are SSE comment lines: `EventSource` and compliant SSE parsers ignore them (they do not fire `snapshot` or `message` events).
- **Important `stale` caveat:** `stale` in each emitted JSON payload is read from `store.Status()` at emission time, so new snapshot frames include the current `stale` value. However, after a failed poll that keeps the same `snapshotId`, the dedup check suppresses emission — so a freshness→stale transition is **not** pushed immediately unless a new `snapshotId` arrives. Clients must poll `/health` periodically (or run a fallback HTTP poller like the dashboard) to detect stale retention promptly.
- **JSON and framing:** `data:` is a single-line compact `json.Marshal` `SnapshotResponse` object. Frame format uses LF line endings:

```text
event: snapshot
id: 42
data: {"snapshotId":42,"capturedAt":"2026-12-25T12:34:56.1234567Z","build":"3.4.95041","client":{...},"mainPlayer":{...},"units":[],"warnings":[],"stale":false}

```

Each frame ends with a blank line (`\n\n`), so the exact wire bytes end `...}\n\n`; idle heartbeats are the bytes `: heartbeat\n\n`.

- **Concurrent client limit (`429 sse_client_limit`):** by default the server allows at most **8** concurrently streaming SSE clients. When all slots are occupied, an additional streaming `GET /api/v1/events` is rejected **before** SSE headers are sent with HTTP `429 Too Many Requests` and the uniform JSON `ErrorResponse` envelope with `error.code == "sse_client_limit"` (branch on status + `code`, not message prose). Slots are released when the stream closes (client disconnect, write/flush failure, or server shutdown). Clients should back off and retry rather than reconnecting in a tight loop; the bundled examples' bounded native-SSE reconnect already retries HTTP `429` alongside `5xx`. Browser `EventSource` also reconnects automatically after a closed/failed connection, so keep open `EventSource` instances bounded.
- **Lifecycle / timeouts / errors:** SSE frame payloads never trigger memory reads. A single loop selects on request context cancellation (client disconnect), server shutdown signal (`Server.Shutdown` closes `sseDone`, invoked automatically via `RegisterOnShutdown` in `NewHTTPServer`), poll ticks, and heartbeat ticks. Instead of clearing the connection write deadline permanently, each SSE write/flush is protected by a **bounded per-write deadline** so long-lived idle streams are not cut off by the server's 15 s `WriteTimeout` while a non-reading/stalled client cannot block a handler indefinitely; failed `Write` or `Flush` (including write-deadline expiry) closes the handler loop and frees the client slot. If an embedding HTTP writer does not implement `http.Flusher`, returns `500` `stream_unsupported` (`"streaming is not supported"`) before streaming begins (standard Go HTTP server writers implement `Flusher`).

### `GET /api/v1/openapi.json`

Returns the OpenAPI **3.0.3** specification (`200 OK`, `Content-Type: application/json`) describing all implemented native paths, `GET` and `HEAD` operations, query/header parameters, response status codes, and DTO schemas. No ETag is emitted on this endpoint.

Key facts about the served document:

- `info.title` is `"d2rradar local read-only API"`, `info.version` is `"1.2.0"`, and `servers` contains `[{"url": "/"}]`.
- Native paths in `paths`: `/health`, `/api/v1/profile`, `/api/v1/catalog`, `/api/v1/snapshot`, `/api/v1/sessions`, `/api/v1/units`, `/api/v1/player`, `/api/v1/player/stats`, `/api/v1/player/skills`, `/api/v1/events`, `/api/v1/openapi.json`. The web dashboard (`/`) and `/docs` page are host-level mounts, not native API operations in this document.
- Operation IDs: `getHealth`, `getProfile`, `getCatalog`, `getSnapshot`, `getSessions`, `getUnits`, `getPlayer`, `getPlayerStats`, `getPlayerSkills`, `getEvents`, `getOpenAPI`, each with a matching `...Head` operation ID (`getHealthHead`, etc.) on `head`. The SSE `head` operation returns empty `200` headers without streaming.
- `components.schemas` covers base and expanded types: `Error`, `ErrorResponse`, `Health`, `ProfileInfo`, `Hover`, `Client`, `Stat`, `Skill`, `Unit`, `Snapshot`, `SnapshotResponse`, `SessionsResponse`, `SessionSnapshot`, `UnitsResponse`, `PlayerResponse`, `PlayerStatsResponse`, `PlayerSkillsResponse`, `Status`, and the nested DTO components `Item`, `StateInfo`, `SkillRef`, `CorpseInfo`, `MercenaryInfo`, `MercUnitInfo`, `QuestState`, `WaypointData`, `RosterMember`, `KeyBinding`, and `HotbarSlot`.
- **OpenAPI `nullable` vs wire `omitempty`:** OpenAPI marks pointer fields (such as `leftSkill`, `corpse`, `mercenary`, `waypoints`, `mapSeed`, `Item.stackQuantity`) as `nullable: true` and leaves `omitempty` fields out of `required`. On the wire, Go's `omitempty` **omits** the key rather than emitting `null` for those optional fields; required pointer fields without `omitempty` (`Client.ping/fps/expansion/legacyGraphics`, `SnapshotResponse.mainPlayer`, `Health.lastSuccess/lastError`) serialize as `null` when nil. Write clients that accept either omitted or `null` for optional fields.
- Non-`200`/`304` responses in the spec reference `ErrorResponse`. `If-None-Match`, `Accept-Encoding`, and response `ETag`/`Vary`/`Content-Encoding` headers are documented on their respective operations.

## Unit model and shared concepts

### Native unit types (`unitType` and query `type`)

| Value | Type name | Captured by default worker | Type-specific notes |
| --- | --- | --- | --- |
| `0` | Player | Yes | `name` read from inline player C-string at `unitDataPtr` (up to `playerNameMax` = 64 bytes; `""` on null/failure). `area` read via room/level pointer chain. `class` holds player class. Contains player-category pseudo-units and inactive records as well as real players. |
| `1` | Monster | Yes | `txtFileNo` is NPC/monster table row ID. Dynamic path coordinates (`path+0x02`/`+0x06`). `name` is the profile display name `display.monsters[txtFileNo]` (751 mapped rows; `""` when unmapped). `isCorpse` uses native nonzero flag. `area` is always `0` in the DTO (reader resolves `area` only for players). |
| `2` | Object | Yes | `txtFileNo` masked with `objectTxtMask` (`& 0xFFFF`). Static path coordinates (`path+0x10`/`+0x14`). `name` is profile display name `display.objects[txtFileNo]` (587 mapped rows; `""` when unmapped). `area` is `0`. `modeName` mapped via `display.objectModes`. |
| `3` | Missile | **No** (category marked unused; default worker types omit `3`) | Query parsers accept `3` (`0..5` range), but standard daemon responses contain no type-3 units. |
| `4` | Item | Yes | `txtFileNo` is the **native** item row ID (unmasked, RoTW-shifted — map via versioned display tables, never legacy numeric IDs). Static path coordinates. `Unit.name` is `""` on unit objects; instead `itemCode` and `itemName` carry the profile display code/name when `txtFileNo` is in `display.items` (692 mapped entries). Enriched `Item` DTOs inside `mainPlayer.inventory` etc. use `code` and `name` keys instead. |
| `5` | Entrance | Yes | Static path coordinates, `area` `0`, `name` `""` (no entrance display-name lookup), `modeName` omitted (only types 0, 1, 2 have mode-name maps). |

### Player pseudo-units, `mainPlayer`, and `isMain`

The native type-0 (player) hash-table category holds **more than distinct human characters**: inactive records, multiple same-name records, and bookkeeping pseudo-units such as **shared-stash pseudo-player units** carrying state ID `186` (`Sharedstash`: word `5`, bit `26`, mask `0x04000000`, i.e. `stateIds` containing `186`).

Selection rules (scans up to 1024 walked type-0 records):

1. **Configured name first:** if `-character` is non-empty, the first type-0 record with `unitId != 0` and a case-insensitive (`EqualFold`) `name` match is chosen.
2. **Native flag fallback:** otherwise, among type-0 records with `unitId != 0` and non-null `inventoryPtr` (`u64[unit + 0x90]`), the first record satisfying `mainFlags` on `flag30 = u16[inventoryPtr + 0x30]` or `flag70 = u16[inventoryPtr + 0x70]` is chosen. With the bundled profile (`legacyValue: 3`, `mask: "0x2"`), `isNativeMain` is true when **`flag30` or `flag70` equals `3`, OR has bit `0x2` set**. Both words are read unconditionally when `inventoryPtr != 0` (the reader does not gate `flag70` on expansion).

Consequences:

- Exactly the chosen record becomes `mainPlayer` (a value copy) with `isMain: true`. In `units`, entries with `unitType == 0` and `unitId` equal to `mainPlayer.unitId` also get `isMain: true`; all other units have `isMain: false`.
- `mainPlayer` selection requires `unitId != 0` (plus inventory/name rules above), **not** nonzero coordinates or area. Thus `mainPlayer` can be non-null with `isMain: true` while `client.inGame` is `false` (`x <= 0`, `y <= 0`, or `area == 0`).
- Never deduplicate human players by `name` or count type-0 records as party members blindly.

### Corpse classification (`isCorpse`)

| `unitType` | `isCorpse` rule |
| --- | --- |
| `0` (player) | Native corpse byte at `unit + 0x1AE` is **exactly `1`** AND `inventoryPtr` (`u64[unit+0x90]`) is non-null AND `x > 0` AND `y > 0`. Other nonzero byte values (e.g. `3`) are `false`. |
| Any other type | Native corpse flag byte is nonzero (`!= 0`). |

Monsters are **not** removed by the reader when `isCorpse` is `true`; they remain in `units` unless the HTTP `corpses=false` filter (or dashboard hide-corpses checkbox) excludes them.

### Fixed-point vitals and summary fields

Each native stat record stores a signed 32-bit `raw` integer. Stats in profile `stats.fixedPointShift` normalize `value` via arithmetic right shift on signed `int32` (`value = raw >> shift`). For version 3.4.95041 only the six vitals have shift `8` (256 raw units = 1 point):

| Stat profile name | Stat ID | `statValues` key | Summary field on `Unit` | Shift |
| --- | --- | --- | --- | --- |
| `Life` | 6 | `life` | `life` | 8 |
| `MaxLife` | 7 | `maxLife` | `maxLife` | 8 |
| `Mana` | 8 | `mana` | `mana` | 8 |
| `MaxMana` | 9 | `maxMana` | `maxMana` | 8 |
| `Stamina` | 10 | `stamina` | `stamina` | 8 |
| `MaxStamina` | 11 | `maxStamina` | `maxStamina` | 8 |

- Example: raw life `15104` → `15104 >> 8 = 59`. Because `>>` is an arithmetic shift on signed `int32`, negative values round toward negative infinity. (`Life = 6`, `MaxLife = 7`; do not use off-by-one legacy comments.)
- All other stats (including `Level` and `Experience`) have `value == raw`. [STRUCTURES.md](STRUCTURES.md#fixed-point-and-per-level-scaling) documents additional native scaling formulas for other stats that the DTO **does not** apply automatically.
- Summary fields `level`, `experience`, `life`, `maxLife`, `mana`, `maxMana`, `stamina`, `maxStamina` are filled from the normalized `value` of the **first** `stats` record with the matching stat ID (`Level` ID `12` and `Experience` ID `13` unshifted). If absent or stats were not read, the summary field is `0` while `statValues` simply omits that key.

### `stats` vs `statValues` (`Stat` schema)

Stats decode from 8-byte records `{layer: u16 @+0, id: u16 @+2, raw: i32 @+4}` in the unit's `StatListEx` block (`st = u64[unit+0x88]`). The reader prefers the full list (`ptr` `+0xE8`, `count` `+0xF0`) and falls back to the base list (`ptr` `+0x30`, `count` `+0x38`) when full is missing, count `0`, or count over profile `maxCount` (`2048`); over-limit full count adds a fallback warning. Reads are exact `count*8` bytes from a non-null list pointer (`validStatList` checks `ptr != 0`, `1 <= count <= 2048`, and size overflow bound; memory readability is enforced by exact read). (The legacy dead-list header at `+0xA8/+0xB0` is never read.)

- **`stats`** preserves source order, duplicate IDs, and layers — authoritative for layer-aware logic. Never sums layers.
- **`statValues`** records the **first** normalized `value` per stat ID, keyed by display `name` — not a sum and does not prefer layer `0` over an earlier other-layer record.
- **`name`:** profile `stats.ids` key (`Strength`, `MaxLife`, ...) with its first letter lowercased (`strength`, `maxLife`). Profile names 368 stat IDs. Unknown IDs use `stat_<decimalId>` (e.g. `stat_999`) and also appear under that key in `statValues`.
- When stats are unavailable/empty, `stats` is `[]` and `statValues` is `{}` (never `null`).

#### `Stat` fields

| Field | JSON type | Description |
| --- | --- | --- |
| `id` | integer (`uint16`) | Native stat ID. |
| `name` | string | Lower-camel display name from profile, or `stat_<id>` when unknown. |
| `layer` | integer (`uint16`) | Native stat layer (`0` commonly base layer, but item/passive layers share IDs). |
| `raw` | integer (int32) | Exact signed raw value (can be negative, e.g. resistances). |
| `value` | integer (int32) | Normalized value: `raw >> 8` for the six vitals, else `raw`. |

### `stateMasks`, `stateIds`, `stateNames`, and `stateList`

All four fields reflect the unit's `StatListEx` state bitset at `st + 0xAF0` (`states.offset`): six little-endian `u32` words (`states.words = 6`, 24 bytes) covering state IDs `0..191`.

- **`stateMasks`:** array of raw `u32` words (6 elements on success, `[]` on missing/failed state block). Failed state read after stats adds `"unit states read failed"` to `warnings`.
- **`stateIds`:** ascending numeric list of set bits: `stateId = 32 * wordIndex + bit` for each bit set in `stateMasks[wordIndex]`. `[]` when no bits set. Shared-stash state is `186` (`32*5 + 26`, mask `0x04000000`); state `187` is `Hidedead`, never shared stash.
- **`stateNames`:** **always present** JSON object mapping **decimal state-ID string keys** (Go `map[uint16]string` encoding, e.g. `"186"`) to profile `display.states` names — but **only** for `stateIds` that have a non-empty name in the profile map. `{}` when none. Note object key order in serialized JSON is Go's string-key sort (lexicographic, so `"10"` precedes `"2"`); use `stateList` for numeric order. Profile `display.states` names IDs `0..187` (188 entries, including `"0": "None"` if bit 0 is set).
- **`stateList`:** **always present** array of `StateInfo` objects for **every** entry in `stateIds` (sorted numerically by `id` ascending). Each object is `{ "id": <stateId>, "name": <display name or ""> }`. State IDs `188..191` have no entry in `display.states` and therefore appear in `stateList` with `name: ""` (and are absent from `stateNames`). `[]` when `stateIds` is empty — never `null`.

#### `StateInfo` fields

| Field | JSON type | Description |
| --- | --- | --- |
| `id` | integer (`uint16`) | State ID from `stateIds`. |
| `name` | string | Name from `display.states[id]`, or `""` when unnamed (e.g. IDs `188..191`). Never `null`. |

### `skills` vs `skillList` (`Skill` and `SkillRef` schemas)

Skills are read from the unit's skill linked list (`sl = u64[unit+0x100]`, `first node = u64[sl]`, bounded by `skills.maxNodes` = 256 with cycle protection). Node fields: `skillTextPtr u64 @+0x00` → skill ID `u16 [skillTextPtr]`, `next u64 @+0x08`, `level u16 @+0x38`, `quantity u16 @+0x40`, `charges u16 @+0x48`.

Duplicate skill IDs collapse by the **base-skill preservation rule**: an incoming duplicate replaces an existing entry **only if** the stored entry has `charges != 0` and the incoming entry has `charges == 0` (compares `charges`, not `level`).

- **`skills`:** JSON object keyed by decimal ID string with no leading zeros (`"0"`, `"35"`). Values are `Skill` objects (`value.id` equals numeric key). `{}` when no skill list/empty (never `null`).
- **`skillList`:** same deduplicated `Skill` values sorted **numerically** by `id` ascending (unlike map string-key order). `[]` when empty.
- **`name`:** profile `skills.names` (429 names for IDs `0..428`; e.g. `0` → `"Attack"`, `35` → `"Lightning Fury"`, `359` → `"TownPortal"`), unknown IDs use `skill_<decimalId>`.

#### `Skill` fields

| Field | JSON type | Description |
| --- | --- | --- |
| `id` | integer (`uint16`) | Native skill ID. |
| `name` | string | Profile skill name or `skill_<id>`. |
| `level` | integer (`0..65535`) | Native skill level (`u16`); base-class level preserved by charge rule. |
| `quantity` | integer (`0..65535`) | Native quantity (`u16`); some scroll/pseudo-skills use it as count. |
| `charges` | integer (`0..65535`) | Native charge count (`u16`); `0` for ordinary non-charged skills. |

#### Bound left/right skills (`leftSkill` / `rightSkill`, `SkillRef`)

Read for **any unit** with a non-null `skillListPtr` (not just `mainPlayer`) from the skill list block:

- Left: `p1 = u64[sl + skills.leftOffset]` (`0x08`), `p2 = u64[p1]`, `id = u16[p2]`.
- Right: `p1 = u64[sl + skills.rightOffset]` (`0x10`), `p2 = u64[p1]`, `id = u16[p2]`.

Each is a `SkillRef` (`id` `uint16`, `name` from `skills.names` or `skill_<id>`). Both JSON fields carry **`omitempty`**: they are **omitted** (not `null`) when `sl == 0`, when the intermediate pointer is `< 0x10000` (unbound/empty slot), or when a read fails. Read failures add specific sanitized warnings: `"bound skill pointer read failed"`, `"bound skill text pointer read failed"`, or `"bound skill ID read failed"`.

| `SkillRef` field | JSON type | Description |
| --- | --- | --- |
| `id` | integer | Bound native skill ID (`uint16`). |
| `name` | string | Display skill name or `skill_<id>`; never `null` or `""` (falls back to `skill_<id>`). |

### `Unit` fields (complete reference)

`Unit` has **25 core fields** (always present, never `null` — collections normalize to `[]`/`{}` where applicable) plus **17 embedded `UnitData` fields** flattened into the same JSON object. Two of the 17 (`stateNames`, `stateList`) are always present; the other **15 carry `omitempty`** and are **omitted from JSON when empty or nil** (never emitted as literal `null` by Go, though OpenAPI marks the pointer ones `nullable: true`).

**Player-scoped fields** (`inventory`, `equippedItems`, `corpse`, `mercenary`, `quests`, `waypoints`, `roster`, `mapSeed`) are populated **only on the `mainPlayer` object** — never on `units[]` elements (see [Player-scoped enrichment placement](#player-scoped-enrichment-placement)). All other `UnitData` fields are per-unit and can appear on `units[]` elements too.

| Field | JSON type | Presence in JSON (`Unit` / `mainPlayer`) | Description |
| --- | --- | --- | --- |
| `unitType` | integer | Always | Native type `0..5` (`0` player, `1` monster, `2` object, `3` missile, `4` item, `5` entrance). |
| `txtFileNo` | integer | Always | Native row ID (`type 2` masked `& 0xFFFF`; `type 4` native item row ID, unmasked). |
| `unitId` | integer (`uint32`) | Always | Native `UnitID` (`0` possible on inactive records). Exact casing `unitId`. |
| `mode` | integer (`uint32`) | Always | Native mode (`itemLoc` source for item units). Interpret with `unitType`/`modeName`. |
| `name` | string | Always | Player name for type `0`; profile `display.monsters` for type `1`, `display.objects` for type `2`; `""` for items, entrances, or unmapped/failed names. |
| `class` | integer (`uint32`) | Always | Native class field for players (profile classes `0..7`, including `7` Warlock); type-specific otherwise. |
| `x` | integer | Always | Path X (`u16 @ path+0x02` dynamic for types 0/1; `u16 @ path+0x10` static for types 2/4/5). `0` when path unavailable/failed. |
| `y` | integer | Always | Path Y (`u16 @ path+0x06` dynamic; `u16 @ path+0x14` static). `0` when unresolved. |
| `area` | integer (`uint32`) | Always | Level/area ID for `unitType == 0` via room/level chain (`path+0x20` → `room+0x18` → `roomExt+0x90` → `level+0x1F8` u32); `0` for all other types and failed chains. |
| `isCorpse` | boolean | Always | Corpse rule by type (see [`isCorpse`](#corpse-classification-iscorpse)). |
| `isMain` | boolean | Always | `true` on selected `mainPlayer` and matching `unitId` type-0 `units` entries. |
| `level` | integer | Always | Normalized `Level` stat value (`12`) or `0`. |
| `experience` | integer (int64) | Always | Normalized `Experience` stat value (`13`) widened to int64, or `0`. |
| `life` / `maxLife` | integer (int32) | Always (both keys) | Normalized current/max life (`raw >> 8`) or `0`. |
| `mana` / `maxMana` | integer (int32) | Always (both keys) | Normalized current/max mana (`raw >> 8`) or `0`. |
| `stamina` / `maxStamina` | integer (int32) | Always (both keys) | Normalized current/max stamina (`raw >> 8`) or `0`. |
| `stats` | array of `Stat` | Always (`[]` when empty) | Ordered native stat records preserving layers and duplicates. |
| `statValues` | object `string: integer` | Always (`{}` when empty) | First normalized value per stat ID by lower-camel name. |
| `stateMasks` | array of integer | Always (`[]` on failure/missing) | Native `u32` state words (6 on 3.4.95041 when read). |
| `stateIds` | array of integer | Always (`[]` when none) | Set state IDs ascending. |
| `skills` | object `string: Skill` | Always (`{}` when empty) | Deduplicated skill map by decimal ID string. |
| `skillList` | array of `Skill` | Always (`[]` when empty) | Same skills sorted by numeric ID. |
| `areaName` | string | **Omitted when `""`** (`omitempty`) | Profile `display.areas[area]` when `area != 0` and mapped; omitted otherwise. |
| `className` | string | **Omitted when `""`** (`omitempty`) | Profile `display.classes[class]` for `unitType == 0` only (`Amazon`, `Sorceress`, `Necromancer`, `Paladin`, `Barbarian`, `Druid`, `Assassin`, `Warlock` for `0..7`); omitted on non-players or unknown class. |
| `modeName` | string | **Omitted when `""`** (`omitempty`) | Mapped mode name: `display.playerModes` (type 0), `display.npcModes` (type 1), `display.objectModes` (type 2). Omitted for types 3/4/5 or unmapped mode. |
| `stateNames` | object `string: string` | Always (`{}` when empty) | Decimal state-ID string → name for named states only. |
| `stateList` | array of `StateInfo` | Always (`[]` when empty) | All `stateIds` as `{id, name}` sorted by `id` (`name` may be `""` for IDs `188..191`). |
| `itemCode` | string | **Omitted when `""`** (`omitempty`) | On `unitType == 4` units found in `display.items[txtFileNo]`: native item code (e.g. `"hax"`). Omitted otherwise. |
| `itemName` | string | **Omitted when `""`** (`omitempty`) | On `unitType == 4` units found in `display.items`: display name (e.g. `"Hand Axe"`). Distinct from `Unit.name` (which stays `""` on items). |
| `leftSkill` | `SkillRef` object | **Omitted when nil** (`omitempty`) | Left mouse/button bound skill `{id, name}`. Never `null` on wire when present. |
| `rightSkill` | `SkillRef` object | **Omitted when nil** (`omitempty`) | Right mouse/button bound skill `{id, name}`. Never `null` on wire when present. |
| `inventory` | array of `Item` | **`mainPlayer` only; omitted when empty** | Player-owned storage carried items (`inventory`, `cube`, `belt`, `stash`, `shared_stash`, `gems_tab`, `materials_tab`, `runes_tab`, `cursor` locations), sorted by `unitId`. See [Item](#item-dto-fields-and-locationownership-rules). |
| `equippedItems` | array of `Item` | **`mainPlayer` only; omitted when empty** | Main player equipped items (`location: "equipped"`), sorted by `unitId` (use `bodyLocation` for slot identity). |
| `corpse` | `CorpseInfo` object | **`mainPlayer` only; omitted when nil** | First corpse-classified player unit found, or omitted when none. See [`CorpseInfo`](#corpseinfo-fields). |
| `mercenary` | `MercenaryInfo` object | **`mainPlayer` only; omitted when nil/empty** | Mercenary flag, equipment and matched unit (omitted entirely when all three empty). See [`MercenaryInfo`](#mercenaryinfo-and-mercunitinfo-fields). |
| `quests` | object `string: QuestState` | **`mainPlayer` only; omitted when nil/empty** | 27 named quest slots with `wordIndex`, `flags`, `completed`. Omitted on quest read failure (with warning). See [`QuestState`](#queststate-fields-and-quests-map). |
| `waypoints` | `WaypointData` object | **`mainPlayer` only; omitted when nil** | Decoded waypoint mask and aligned area/name lists; omitted on failure. See [`WaypointData`](#waypointdata-fields). |
| `roster` | array of `RosterMember` | **`mainPlayer` only; omitted when empty** | Party roster members with main prepended. Omitted when no members or early global read failure. See [`RosterMember`](#rostermember-fields). |
| `mapSeed` | integer (`uint32`) | **`mainPlayer` only; omitted when nil** | Reverse-hash verified map seed (`0` would be a valid non-nil value if ever produced, though `(initHash^seed) != 0` is checked). Omitted on chain/hash failure. See [mapSeed](#mapseed-scalar). |

Summary of "empty / absent" behavior across `Unit` and nested DTOs:

- **Explicit JSON `null` on `Unit` fields:** never emitted by Go on `Unit` itself (`mainPlayer` wrapper field can be `null`, but a present `Unit` has no `null` fields — all `Unit` pointer fields have `omitempty`).
- **Omitted keys:** optional strings/arrays/maps (`omitempty`) disappear when `""`, `len == 0`, or `nil`. So `inventory: []` is not emitted on an empty inventory — the `inventory` key is simply absent. Treat missing and `null` equivalently in defensive consumers.

#### Illustrative `mainPlayer` `Unit` example (without player-scoped collections shown)

Values are illustrative examples, not live captures. This example uses `stateIds: [2]` (Poison) plus a named state entry and left/right skills:

```json
{
  "unitType": 0,
  "txtFileNo": 0,
  "unitId": 4123,
  "mode": 5,
  "name": "ExampleHero",
  "class": 4,
  "x": 12450,
  "y": 6812,
  "area": 1,
  "isCorpse": false,
  "isMain": true,
  "level": 34,
  "experience": 10543210,
  "life": 512,
  "maxLife": 540,
  "mana": 180,
  "maxMana": 210,
  "stamina": 240,
  "maxStamina": 240,
  "stats": [
    { "id": 0, "name": "strength", "layer": 0, "raw": 65, "value": 65 },
    { "id": 6, "name": "life", "layer": 0, "raw": 131072, "value": 512 },
    { "id": 7, "name": "maxLife", "layer": 0, "raw": 138240, "value": 540 },
    { "id": 39, "name": "fireResist", "layer": 0, "raw": 35, "value": 35 }
  ],
  "statValues": { "strength": 65, "life": 512, "fireResist": 35 },
  "stateMasks": [4, 0, 0, 0, 0, 0],
  "stateIds": [2],
  "skills": {
    "0": { "id": 0, "name": "Attack", "level": 1, "quantity": 0, "charges": 0 },
    "35": { "id": 35, "name": "Lightning Fury", "level": 12, "quantity": 0, "charges": 0 }
  },
  "skillList": [
    { "id": 0, "name": "Attack", "level": 1, "quantity": 0, "charges": 0 },
    { "id": 35, "name": "Lightning Fury", "level": 12, "quantity": 0, "charges": 0 }
  ],
  "areaName": "Rogue Encampment",
  "className": "Paladin",
  "modeName": "StandingInTown",
  "stateNames": { "2": "Poison" },
  "stateList": [ { "id": 2, "name": "Poison" } ],
  "leftSkill": { "id": 35, "name": "Lightning Fury" },
  "rightSkill": { "id": 0, "name": "Attack" }
}
```

## Expanded player and item DTOs

**Evidence reminder:** the nested schemas and pointer chains below are exact for the implemented Go types and pass synthetic-arena unit tests. Integrated live in-game acceptance on version 3.4.95041 observed inventory/equipment, mercenary (normal path), 27 quest entries, waypoint mask, single-player roster, left/right skills, and a `mapSeed` that passed the reader's internal forward-hash checks (plus hotbar and keybindings). Corpse/death scenarios, live socket linking, shared-stash page edge cases, multiplayer roster entries, and an independent external seed-display comparison were **not** observed live and remain static + synthetic evidence. Check `warnings` and `stale` when consuming these fields, and read [SOURCES.md](SOURCES.md) for the exact boundary.

### Player-scoped enrichment placement

In `Reader.Snapshot` (`internal/reader/reader.go`), `mainPlayer` is first assigned a copy of the selected walked player (`mu := players[mainIdx].u`, `mu.IsMain = true`, `snap.MainPlayer = &mu`). Per-unit `units` entries were appended from their own walked `u` values earlier. Afterwards, `if mp := snap.MainPlayer; mp != nil { ... }` runs enrichment:

- Condition: **`snap.MainPlayer != nil`** — NOT gated on `client.inGame`. Thus `mainPlayer` in a transitional/loading state can carry (or omit with warnings) `quests`, `inventory`, etc. while `client.inGame` is still `false`.
- `legacyGraphics` passed to item classification is `*client.LegacyGraphics` when non-null, else defaults to `false` (HD rules) when `client.legacyGraphics` failed to read (`null`).
- Fields set on `*mp` (`snap.MainPlayer`):
  - `inventory` and `equippedItems` (omitted when empty slices — they are never non-empty on non-main `units[]`).
  - `corpse` from `buildCorpseInfo(players, client.Hover, ...)` over the walked type-0 players used for main selection.
  - `mercenary` (scans merc-equipped items and type-1 monster candidates).
  - `quests`, `waypoints`, `roster`, and `mapSeed` (seed chain starts from the selected main's `pathPtr`, which may be `0` and fail cleanly).
- **Crucially, `units[]` copies — including the `units` entry with `isMain: true` — do NOT receive these 8 player-scoped fields.** Their `inventory`/`quests`/`mapSeed` keys are always omitted. Read player-scoped data from `mainPlayer` (or `/api/v1/player`), and unit-scoped data (`areaName`, `className`, `modeName`, `stateNames`, `stateList`, `itemCode`, `itemName`, `leftSkill`, `rightSkill`) from any `Unit`.
- Note also `mainPlayer` enrichment happens after the per-type `snap.Units` loop: when worker types/limit leave `mainPlayer` out of `units` (or filters exclude it from HTTP `units`), `mainPlayer` itself still carries full enrichment. Conversely, SSE payloads also include this enriched `mainPlayer` plus the un-enriched `units` array.

### `Item` DTO fields and location/ownership rules

`Item` appears in `mainPlayer.inventory`, `mainPlayer.equippedItems`, `mainPlayer.mercenary.equipped`, and recursively in `Item.sockets`. It is a separate DTO from `Unit` (so field names are `code`/`name`, not `itemCode`/`itemName`).

Item data comes from an exact `itemDataReadSize` = `0xB8` (`184`) byte read at the item's `unitDataPtr`. Offsets used: `quality` `u32 @ +0x00`, `ownerNpc` `u32 @ +0x0C`, `flags` `u32 @ +0x18`, `equipSlot` `u16 @ +0x54`, `invPage` `u8 @ +0x55`, `stackQuantity` `u8 @ +0x9C` (read only for category tabs), `itemExtraData` pointer `u64 @ +0xA0` (for socket parent link). Item units are walked from UnitTable category `4` bounded by `items.maxItems` = `2048`.

| Field | JSON type | Presence (`Item` struct tag) | Meaning and rules |
| --- | --- | --- | --- |
| `unitId` | integer (`uint32`) | Always present | Item unit's native `UnitID`. Top-level `inventory`/`equippedItems`/`mercenary.equipped` arrays are sorted by `unitId` ascending. |
| `txtFileNo` | integer (`uint32`) | Always present | Native item row ID (`unit+4`, unmasked RoTW row ID). Use `code`/`name` rather than legacy numeric IDs. |
| `code` | string | **Omitted when `""`** (`omitempty`) | Item code from profile `display.items[txtFileNo].code` (e.g. `"ring"`, `"hax"`), `""`/omitted when row unmapped. |
| `name` | string | **Omitted when `""`** (`omitempty`) | Display item name from `display.items[txtFileNo].name` (profile table, not live localized string-table read); omitted when unmapped. |
| `quality` | integer (`uint32`) | Always present | Raw `u32` quality at `ItemData + 0x00` (no enum string mapping applied). |
| `flags` | integer (`uint32`) | Always present | Raw `u32` flags at `ItemData + 0x18`. Common bits: `0x1` HasBeenEquipped, `0x8` IsInSocket, `0x10` Identified, `0x100` IsBroken, `0x800` HasSockets, `0x2000` VendorOrTrade, `0x10000` IsEar, `0x20000` IsStartItem, `0x400000` Ethereal, `0x800000` MercEquipped, `0x1000000` IsNamed, `0x4000000` IsRuneword. |
| `ownerNpc` | integer (`uint32`) | Always present | **Raw numeric** `ownerNPC` field at `ItemData + 0x0C` (`0xFFFFFFFF` = `4294967295` vendor/no-owner sentinel; main `unitId` or `1` fallback; shared-page `2..maxPages+1`; etc.). For a readable category use `owner` and `location`. |
| `itemLoc` | integer (`uint32`) | Always present | Raw `itemLoc` source — this is the item **unit's `mode`** (`Unit.mode`): `0` storage-like, `1` equipped, `2` belt, `3` ground, `4` cursor, `5` dropping/ground, `6` socket. |
| `location` | string | Always present (never `""`) | Classified location string from the table below. |
| `owner` | string | **Omitted when `""`** (`omitempty`) | Classification owner label — one of `"player"`, `"shared"`, `"vendor"`, `"mercenary"`. Omitted for `ground`, `cursor`, and `socket` items (their ownership is not assigned a label). **Never a character name.** |
| `page` | integer | Always present | Page meaning depends on `location`: `0` for `inventory`, `cube`, `stash`, and category tabs; **1-based** shared stash page number (`1..maxPages`, where `maxPages` is `5` HD or `3` legacy) for `shared_stash`; for `equipped`, `mercenary`, `belt`, `vendor`, `cursor` it is the **raw `invPage` byte** (not a body-slot number — use `bodyLocation` for body slots). |
| `bodyLocation` | string | **Omitted when `""`** (`omitempty`) | Snake_case body slot name from `bodySlotName` when `(equipSlot & 0xFF00) == 0xFF00` (`equipSlotTag` profile mask `0xFF00`); omitted otherwise. Exact values in table below. |
| `stackQuantity` | integer (`0..255`) | **Omitted when nil** (`omitempty`) | `u8` from `ItemData + 0x9C`, populated **only** for RoTW category-tab items (`gems_tab`, `materials_tab`, `runes_tab`). Never emitted as `null` and never present on ordinary items. OpenAPI marks it optional `nullable` integer. |
| `sockets` | array of `Item` | **Omitted when empty/nil** (`omitempty`) | Socketed child `Item` objects linked to this parent, sorted by socket position (`posX` = child's static `unit.x` ascending). Child `location` is `"socket"`. Omitted when no linked sockets. |

`location` values and classification rules (`classifyItemLocation`, evaluated in strict order):

`maxPages` = `5` when `legacyGraphics` is `false`, else `3` (and `legacyGraphics` defaults to `false` if `client.legacyGraphics` was `null`).

Helper `isMainItemOwner` (called `isMain` below) is **exact** and order-sensitive:

1. If `mainID != 0 && ownerNPC == mainID` → `true`.
2. Else if `configuredName` (`-character` flag) is non-empty AND `mainID != 0` AND `mainName` equals `configuredName` case-insensitively → `false`.
3. Else return `ownerNPC == 1` (fallback sentinel owner).

So when `-character` is set and matched (`mainID != 0`) but an item's `ownerNPC` differs from `mainID`, step 2 returns `false` without falling through to `ownerNPC == 1`.

| `location` | `itemLoc` | `owner` field | `page` | Exact condition and containing array |
| --- | --- | --- | --- | --- |
| `gems_tab`, `materials_tab`, `runes_tab` (one of 91 profile `rotwCategoryCodes` codes maps to each tab value) | `0` | omitted | `0` | `!legacyGraphics && code != "" && ownerNPC == 0xFFFFFFFF && (flags & 0x2000) == 0 && invPage == 4` and `code` found in `rotwCategoryCodes` → `location` set to mapped tab string; `stackQuantity` set. Goes to **`inventory`**. Checked **before** shared stash and vendor. |
| `shared_stash` (direct page) | `0` | `"shared"` | `int(ownerNPC) - 1` | Not category tab; `ownerNPC` in `2 .. (maxPages+1)` (`2..6` HD, `2..4` legacy). Goes to **`inventory`**. |
| `shared_stash` (pseudo-player page) | `0` | `"shared"` | mapped `1..maxPages` | `ownerNPC` is the `UnitID` of a type-0 pseudo-player carrying state `186` (`Sharedstash`). Pseudo-players are sorted by `u64[unit + items.stashOrderOffset]` (`+0xD8`) ascending, tie-break `unitId` ascending; first `maxPages` map to `index + 1` (`1..maxPages`). Checked after direct `ownerNPC` range. Goes to **`inventory`**. |
| `vendor` | `0` | `"vendor"` | raw `invPage` | `(flags & 0x2000) != 0` and `ownerNPC == 0xFFFFFFFF`. Built into classified `entries` list but `vendor` is **not** in `personalLoc`, so **not emitted** in `inventory`/`equippedItems` (unless reached as a socket parent? No — socket parents attach into `entries`, and `vendor` is filtered out of all three final slices). Listed here for completeness of the classifier. |
| `inventory` | `0` | `"player"` | `0` | `isMain` and `invPage == invPageInventory` (`0`). Goes to **`inventory`**. |
| `cube` | `0` | `"player"` | `0` | `isMain` and `invPage == invPageCube` (`3`). Goes to **`inventory`**. |
| `stash` | `0` | `"player"` | `0` | `isMain` and `invPage` is any other value (not `0` or `3`, and not captured by earlier rules). Goes to **`inventory`**. |
| (skipped — no `location`) | `0` | — | — | `itemLoc == 0` matching none of the above rules is dropped entirely (never emitted in any array). |
| `equipped` | `1` | `"player"` | raw `invPage` | `isMain` checked **first** for `itemLoc == 1`. Goes to **`equippedItems`**. |
| `mercenary` | `1` | `"mercenary"` | raw `invPage` | Not `isMain` and `(flags & 0x800000) != 0` (`mercFlag`). Goes to **`mercenary.equipped`** (collected for `MercenaryInfo`). |
| `belt` | `2` | `"player"` | raw `invPage` | `isMain`. `belt` **is** in `personalLoc` so it goes into **`inventory`** (not `equippedItems`). Non-main belt items are skipped. |
| `ground` | `3` or `5` | omitted | raw `invPage` | Unconditional (no owner check). Held in temporary `entries` (can be a socket parent for matching `unitId`) but `ground` is **not** in `personalLoc`, so ground items (and any sockets attached only to them) are **not emitted** in `inventory`/`equippedItems`/`mercenary.equipped`. |
| `cursor` | `4` | omitted | raw `invPage` | Unconditional (no owner check on cursor). `cursor` **is** in `personalLoc` → included in **`inventory`**. |
| `socket` | `6` | omitted | raw `invPage` | Socket children are not appended directly to `entries`; they are linked into matching collected parents' `sockets` arrays (see below). Never top-level array entries. |

**Socket linking details:**

- For an item with `itemLoc == 6` (`mode == 6`), reader reads `extraPtr = u64[ItemData + 0xA0]`; if `extraPtr >= 0x10000`, `parentUnit = u64[extraPtr + 0x08]`; if `parentUnit >= 0x10000`, `parentUnitId = u32[parentUnit + unitIDOffset]` (`0x08`).
- Children are grouped by `parentUnitId`. After scanning all walked item units, for each parent `unitId` already present as a non-socket entry in `entries` (`parentIdx`, first occurrence index), children are stably sorted by child `posX` (`w.u.X`, the static path X coordinate) ascending and assigned to `entries[idx].Sockets`.
- Socket children dropped (not emitted) if their parent item was skipped by classification, failed data read, or was a `ground`/`vendor` entry later excluded from the final three output slices. A socket item's own `sockets` field is not populated recursively.
- If item `unitDataPtr` is `< 0x10000` or the 184-byte `ItemData` read fails, the item is skipped and counted in `skippedRead`; if `skippedRead > 0` a warning `"inventory: <N> item records skipped due to item data read failure"` (with decimal `N`) is added to `warnings`. Non-ctx errors during unit walk also add walk warnings.

`bodySlotName` exact mapping (`equipSlot & 0xFF00 == 0xFF00` required, then low byte):

| Low byte (`equipSlot & 0xFF`) | JSON `bodyLocation` string |
| --- | --- |
| `0x01` | `head` |
| `0x02` | `neck` |
| `0x03` | `torso` |
| `0x04` | `left_arm` |
| `0x05` | `right_arm` |
| `0x06` | `left_ring` |
| `0x07` | `right_ring` |
| `0x08` | `belt` |
| `0x09` | `feet` |
| `0x0A` | `gloves` |
| `0x0B` | `left_arm_secondary` |
| `0x0C` | `right_arm_secondary` |
| anything else / tag mismatch | `""` → `bodyLocation` key omitted |

Illustrative `Item` JSON (ring with one socketed child):

```json
{
  "unitId": 9001,
  "txtFileNo": 77,
  "code": "rin",
  "name": "Ring",
  "quality": 4,
  "flags": 17,
  "ownerNpc": 4123,
  "itemLoc": 0,
  "location": "inventory",
  "owner": "player",
  "page": 0,
  "sockets": [
    {
      "unitId": 9002,
      "txtFileNo": 640,
      "quality": 2,
      "flags": 8,
      "ownerNpc": 4123,
      "itemLoc": 6,
      "location": "socket",
      "page": 0
    }
  ]
}
```

### `CorpseInfo` fields

`mainPlayer.corpse` is `*CorpseInfo` with `json:"corpse,omitempty"` — **omitted** when nil (never `null`).

Selection rule: `buildCorpseInfo` scans the walked type-0 player records (same bounded player walk used for main selection, up to 1024) in walk order and returns info for the **first** record with `u.IsCorpse == true`. It does not separately verify `UnitID == mainPlayer.UnitID` — it relies on the player-corpse classification rule. When no player satisfies `isCorpse`, `corpse` is omitted.

| Field | JSON type | Presence | Description |
| --- | --- | --- | --- |
| `unitId` | integer (`uint32`) | Always | Corpse player's `unitId`. |
| `x`, `y` | integer | Always (both) | Corpse coordinates. |
| `area` | integer (`uint32`) | Always | Corpse area ID. |
| `areaName` | string | Omitted when `""` | `display.areas[area]` when non-empty. |
| `isHovered` | boolean | Always | `client.hover.isHovered && client.hover.unitType == 0 && client.hover.unitId == corpse.unitId`. |
| `stateIds` | array of integers | Always non-null (`[]` when none) | Copy of the corpse unit's decoded `stateIds`. |

### `MercenaryInfo` and `MercUnitInfo` fields

`mainPlayer.mercenary` is `*MercenaryInfo` with `json:"mercenary,omitempty"`. It is **omitted** (`nil`) only when all three of `hasMerc == nil`, `unit == nil`, and `len(equipped) == 0`; otherwise it is an object.

`MercenaryInfo` fields:

| Field | JSON type | Presence | Description |
| --- | --- | --- | --- |
| `hasMerc` | boolean | **Omitted when nil** (`omitempty` on `*bool`) | Reads `u8[menuBase + mercenary.hasMercMenuOffset]` (`menuBase` resolved from `UIArrayBase` global, or `UI - MapShownOffset`) — offset **`0x12`**, which is `UIArrayBase + 0x12 = UI + 0x8`. Value is `byte != 0`. Distinct from `client.menus.MercInventory` at index `0x1E`! On read failure `hasMerc` is omitted and warning `"merc hasMerc byte read failed"` or `"merc menu base unavailable"` is added. This is a client UI-byte observation (native game-logic semantics of this flag are not independently proven). |
| `equipped` | array of `Item` | **Omitted when empty** (`omitempty`) | Items classified with `location: "mercenary"` (`itemLoc == 1`, non-main owner, `flags & 0x800000`), sorted by `unitId`. |
| `unit` | `MercUnitInfo` object | **Omitted when nil** (`omitempty`) | Matched mercenary monster unit, set only when a unique match is found (rules below). |

`mercenary.unit` matching rules:

- Runs only when `(hasMerc == nil || *hasMerc == true)` and `main != nil` and `main.Area != 0`.
- Searches type-1 monster units (reuses walked type-1 list when worker's type-1 walk was complete and not truncated; otherwise walks up to `mercenary.maxMonsterScan` = `2048` monsters).
- Candidate filter: `txtFileNo` in `mercenary.monsterIds` = `[271, 338, 359, 560, 561]` and candidate area equals `main.Area` (`candArea` taken from unit `area`, or `readPlayerArea(pathPtr)` when unit `area == 0`).
- Exactly **1** candidate in the same area → `unit` populated. **0** candidates → `unit` omitted silently (not an error/warning by itself). **More than 1** candidates → `unit` omitted and warning `"mercenary unit match ambiguous; unit omitted"` added.

`MercUnitInfo` fields:

| Field | JSON type | Presence | Description |
| --- | --- | --- | --- |
| `unitId` | integer (`uint32`) | Always | Mercenary monster `unitId`. |
| `txtFileNo` | integer (`uint32`) | Always | Native monster row ID (`271`, `338`, `359`, `560`, or `561`). |
| `x`, `y` | integer | Always (both) | Unit coordinates. |
| `area` | integer (`uint32`) | Always | Candidate area (equals `main.Area`). |
| `areaName` | string | Omitted when `""` | `display.areas[area]` when non-empty. |
| `isCorpse` | boolean | Always | Corpse flag of matched merc unit. |

### `QuestState` fields and `quests` map

`mainPlayer.quests` is `map[string]QuestState` with `json:"quests,omitempty"` — **omitted** when `nil` or empty (on quest read failure `readQuests` returns a `nil` map plus one warning: `"quest flags global unavailable or unresolved"` or `"quest flags record read failed"`). When read succeeds it contains **all 27** profile-configured quest keys (`len(quests.slots) = 27`), each with all three fields present (map values are structs, never `null`).

How flags are read: `QuestInfo` global (`0x1ED9F78`, profile access `doublePointer`) resolved via `globalAddr` — wrapper `u64[base+RVA]`, then flags pointer `u64[wrapper]` (both must be non-null) — then an exact `quests.recordBytes` = `96`-byte read at `flagsPtr`. Each slot's `flags` is `u16` little-endian at `flagsPtr + byteOffset` (`byteOffset = wordIndex * 2`).

Completion rule: `completed = (flags & completionMask) != 0` with `completionMask` = `0xF003` — **not** `flags != 0` and **not** bit `0x8000` alone.

| Mask bit | Name |
| --- | --- |
| `0x0001` | RewardGranted |
| `0x0002` | RewardPending |
| `0x1000` | UpdateQuestLog |
| `0x2000` | PrimaryGoalDone |
| `0x4000` | CompletedNow |
| `0x8000` | CompletedBefore |

`QuestState` fields:

| Field | JSON type | Description |
| --- | --- | --- |
| `wordIndex` | integer | Word index into the 48-word (`96`-byte) quest record (`byteOffset = 2 * wordIndex`). |
| `flags` | integer (`uint16`, `0..65535`) | Raw 16-bit quest flags word for that slot. |
| `completed` | boolean | `(flags & 0xF003) != 0`. |

The 27 keys (exact spelling from `quests.slots`; full byte-offset table in [STRUCTURES.md](STRUCTURES.md#quests-and-questinfo)):

```text
Act1DenOfEvil (w1), Act1SistersBurialGrounds (w2), Act1ToolsOfTheTrade (w3),
Act1TheSearchForCain (w4), Act1TheForgottenTower (w5), Act1SistersToTheSlaughter (w6),
Act2RadamentsLair (w9), Act2TheHoradricStaff (w10), Act2TaintedSun (w11),
Act2Sanctuary (w12), Act2TheSummoner (w13), Act2TheSevenTombs (w14),
Act3LamEsensTome (w17), Act3KhalimsWill (w18), Act3BladeOfTheOldReligion (w19),
Act3TheGoldenBird (w20), Act3TheBlackenedTemple (w21), Act3TheGuardian (w22),
Act4TheFallenAngel (w25), Act4TerrorsEnd (w26), Act4HellForge (w27),
Act5SiegeOnHarrogath (w35), Act5RescueOnMountArreat (w36), Act5PrisonOfIce (w37),
Act5BetrayalOfHarrogath (w38), Act5RiteOfPassage (w39), Act5EveOfDestruction (w40)
```

Note the documented native persistence caveat for Act2 Horadric Staff slot 10: staff flags can clear `0x8000` after completion/rejoin (`0x2079` → `0x1079`), though `completed` still stays `true` via other `0xF003` bits (`0x1000` or others as present). Never rely on `0x8000` alone.

### `WaypointData` fields

`mainPlayer.waypoints` is `*WaypointData` with `json:"waypoints,omitempty"` — **omitted** on failure (warnings `"waypoint table pointer unavailable"`, `"waypoint table read failed"`, or `"waypoint table header mismatch"`). `WaypointTableOffset` global access in profile is `pointer` (one pointer dereference to get `structAddr`), then an exact `0x100`-byte read at `structAddr`.

| Field | JSON type | Presence | Description |
| --- | --- | --- | --- |
| `mask` | integer (`uint64`) | Always (when `waypoints` present) | Little-endian bitmask assembled from `maskBytes = 5` bytes starting at `structAddr + maskOffset` (`+0x02`). Requires header bytes `buf[0] == 2` and `buf[1] == 1` (`0x02 0x01`). `mask` fits in 40 bits (`0 .. 2^40-1`). |
| `areaIds` | array of integers | Always an array (`[]` when mask has no bits in mapped range) | Area IDs from `display.waypointOrder` for each set bit index `0..limit-1` where `limit = min(len(waypointOrder), maskBytes*8) = min(39, 40) = 39`. Iterated in ascending bit index order (waypoint order order, not sorted by area ID). |
| `names` | array of strings | Always an array, same length and index alignment as `areaIds` | Display names `display.areas[areaIds[i]]` (empty string `""` only if an area ID were missing from `display.areas`; never `null`). |

`areaIds[i]` and `names[i]` are parallel entries for bit `waypointBitIndex` of `mask` (unlocked waypoint iff its bit is set). Bit `39` (the 40th bit) is inside `mask` but outside the 39-entry `waypointOrder` enumeration so it never produces an `areaIds`/`names` entry. When `mask` is `0` (or only bits `>= 39` set), `areaIds` and `names` are `[]` while `mask` is still an integer.

### `RosterMember` fields

`mainPlayer.roster` is `[]RosterMember` with `json:"roster,omitempty"` — omitted when empty (`nil` or `len == 0`). Global `RosterOffset` (`0x1ED3900`, access `pointer`) resolves `listHead = u64[base+RVA]`; traversal starts at `node = u64[listHead + 0x148]` and advances `next = u64[node + 0x148]` (node read size `0x150` bytes, max `roster.maxNodes` = `64` nodes, visited-set cycle detection).

| Field | JSON type | Presence | Description |
| --- | --- | --- | --- |
| `name` | string | Always | Inline NUL-terminated C-string from node bytes `nameOffset` (`+0x00`) up to `nameMax` (`16`) bytes; empty-name nodes are skipped (not appended). |
| `playerId` | integer (`uint32`) | **Omitted when `0`** (`omitempty`) | Native `u32` at node `+0x48`. Also omitted on the prepended main entry (which is constructed without setting `PlayerID`) and on any native node whose `playerId` read `0`. |
| `area` | integer (`uint32`) | Always | Raw node `u32` at `+0x5C` accepted only when `minArea` (`1`) `<= area <= maxArea` (`200`), else set to `0` — then overwritten by `player.Area` if a walked player unit matches `Name` by **exact case-sensitive** `==`. On the prepended main entry, `main.Area`. |
| `areaName` | string | Omitted when `""` | `display.areas[area]` (on main entry uses `main.AreaName` or looks up `display.areas`). |
| `x`, `y` | integer | Always (both) | Node `u32` at `+0x60` / `+0x64` converted to `int` — then overwritten by exact-name-matched player unit's `X`/`Y` (town positions in roster nodes are not trusted). Prepended main entry uses `main.X`, `main.Y`. |
| `isMain` | boolean | Always (`true` or `false`, never omitted) | `true` on the single prepended main member (constructed from `mainPlayer` whenever `main != nil && main.UnitID != 0`, placed at index `0`), `false` on all linked-list members. If a linked-list member also had the same name as main, it is **not** deduplicated — main is prepended in addition to list entries. |

Roster error/edge rules:

- Early failures before traversal returns `nil, warns` — so `roster` is omitted **without** even the prepended main entry and adds warning `"roster list global unavailable or invalid"` or `"roster first node read failed"`.
- Mid-loop bounds/cycles/read failures stop iteration and keep the members already collected (warnings `"roster maxNodes bound reached"`, `"roster cycle detected; traversal stopped"`, or `"roster node read failed"`). After loop, if `main != nil && main.UnitID != 0` the main member is still prepended (so `roster` has at least the main entry unless early return happened or `main.UnitID == 0` with zero list members).
- Name matching for coordinate merge is case-sensitive exact `pw.u.Name == name` (first match in `players` order wins).

### `mapSeed` scalar

`mainPlayer.mapSeed` is `*uint32` with `json:"mapSeed,omitempty"` — emitted as an unsigned integer (`0..4294967295`) when non-nil, **omitted** on failure. Chain from main player's `pathPtr` (`mainPathPtr`), each step requiring pointer `>= 0x10000` and successful exact `u64` read:

`room = u64[pathPtr + paths.roomOffset]` (`+0x20`) → `roomExt = u64[room + paths.roomExtOffset]` (`+0x18`) → `level = u64[roomExt + paths.levelOffset]` (`+0x90`) → `actMisc = u64[level + mapSeed.actMiscOffset]` (`+0x1C8`).

Reads `initHash = u32[actMisc + mapSeed.initHashOffset]` (`+0x840`) and `endHash = u32[actMisc + mapSeed.endHashOffset]` (`+0x860`), then computes modulo 2^32:

```text
seed = ((endHash - addend) mod 2^32) * multiplierInverse mod 2^32
     where addend = 666, multiplierInverse = 0x8A3E6E0D, multiplier = 0x6AC690C5
```

Verification: `(seed * multiplier + addend) mod 2^32 == endHash` **and** `(initHash XOR seed) != 0`. If either fails, `mapSeed` is omitted. Exact failure warning strings: `"map seed chain read failed at room"`, `"map seed chain read failed at roomExt"`, `"map seed chain read failed at level"`, `"map seed chain read failed at actMisc"`, `"map seed hash read failed"`, or `"map seed verification failed"`. Do **not** use `actMisc + 0x868` (that is a level-list pointer, not the seed hash).

### Expanded-reader warning strings (reference)

`warnings` entries are human-readable, deduplicated, and capped at 64 strings per snapshot. They are diagnostic context, not a stable enum API — branch on fields/omission and HTTP status. The expanded reader paths emit these exact strings (plus base unit/stat/skill walk warnings):

| Warning string (exact; `<N>` is decimal count) | Meaning / effect on fields |
| --- | --- |
| `unit limit reached: unit results truncated` | Capture hit per-type/1024 total unit limit during UnitTable walk; `units` was truncated at capture time (affects `units` and any `merc` reuse decisions). |
| `unit path block read failed` | Path block read failed; unit `x`/`y` (and `area` for players) remain `0`. |
| `player name string read failed` | Player name C-string read failed; `name` stays `""`. |
| `unit states read failed` | State words read failed after stats; `stateMasks` `[]`, `stateIds` `[]`, `stateNames` `{}`, `stateList` `[]`. |
| `bound skill pointer read failed` / `bound skill text pointer read failed` / `bound skill ID read failed` | Left/right bound-skill pointer chain failed; that `leftSkill` or `rightSkill` key omitted. |
| `shared stash order key read failed` | `u64[unit+0xD8]` read failed on a `Sharedstash` pseudo-player; that pseudo page is not added to `sharedPages` (direct `ownerNPC` mapping can still classify). |
| `inventory: <N> item records skipped due to item data read failure` | `N` item units skipped due to null data pointer or failed 184-byte `ItemData` read. |
| `merc hasMerc byte read failed` / `merc menu base unavailable` | `mercenary.hasMerc` omitted (rest of `mercenary` still evaluated). |
| `mercenary unit match ambiguous; unit omitted` | More than one merc monster candidate in `main.Area`; `mercenary.unit` omitted. |
| `quest flags global unavailable or unresolved` / `quest flags record read failed` | Quest `96`-byte block could not be read; `mainPlayer.quests` omitted entirely. |
| `waypoint table pointer unavailable` / `waypoint table read failed` / `waypoint table header mismatch` | Waypoint struct address/read/header check failed; `mainPlayer.waypoints` omitted. |
| `roster list global unavailable or invalid` / `roster first node read failed` | Roster traversal could not start; `mainPlayer.roster` omitted (main not prepended on these early returns). |
| `roster node read failed` / `roster maxNodes bound reached` / `roster cycle detected; traversal stopped` | Partial roster walk stopped; collected members retained (plus prepended main when `main.UnitID != 0`). |
| `"map seed chain read failed at room"`, `"map seed chain read failed at roomExt"`, `"map seed chain read failed at level"`, `"map seed chain read failed at actMisc"` | Pointer step in `mapSeed` chain failed; `mainPlayer.mapSeed` omitted. |
| `map seed hash read failed` / `map seed verification failed` | `initHash`/`endHash` read failed or reverse-hash/`initHash^seed != 0` check failed; `mapSeed` omitted. |
| `hotbar persisted base unavailable` / `hotbar bank selector global unavailable` / `hotbar bank selector read failed` / `hotbar bank address underflow` / `hotbar skill bank read failed` | Hotbar bank could not be resolved/read; `client.hotbar` omitted. |
| `keybinding blob RVA is zero` / `keybinding action blob read failed` | Keybinding blob could not be read; `client.keyBindings` omitted and `hotbar` key fields fall back to `[0, 0]`. |

## Client-wide state

### `Client`

`Client` accompanies every snapshot (`snapshot.client`, and inside SSE payloads). It reflects client-process memory at capture time and is **not proof of server authority** (`inGame` is a local readiness check, not server session state).

| Field | JSON type | Presence / nullable | Description |
| --- | --- | --- | --- |
| `inGame` | boolean | Always present | `true` iff a selected `mainPlayer` exists and is ready: `unitType == 0`, `unitId != 0`, `x > 0`, `y > 0`, `area != 0`. Otherwise `false`. |
| `ping` | integer | **`null`** on failure/unavailable | Native ping ms read from `Ping` global (`globalAddr` pointer deref) + `client.pingOffset` (`0x24`). `null` when global unavailable (`"client Ping global unavailable"`) or read fails (`"client ping read failed"`). `0` can be a valid read and does not alone prove connection state. |
| `fps` | integer | **`null`** on failure/unavailable | Native FPS (`u32` direct value at `FPS` global RVA — no pointer deref); `null` on failure with `"client FPS global unavailable"` / `"client FPS read failed"`. |
| `expansion` | integer (`0..255`) | **`null`** on failure/unavailable | Raw byte at `Expansion` singleton pointer + `client.expansionOffset` (`0x5C`). **Native byte value, not JSON boolean.** `null` with `"client Expansion global unavailable"` or `"client expansion read failed"`. |
| `legacyGraphics` | boolean | **`null`** on failure/unavailable | Direct byte at `LegacyGraphics` global (`true` for nonzero classic graphics, `false` for `0` HD). `null` with `"client LegacyGraphics global unavailable"` / `"client legacy graphics read failed"`. |
| `menus` | object of `string: boolean` | Always present (never `null`) | All 20 named profile menu byte flags mapped to booleans; defaults all `false` before buffer read (see `false` semantics below). |
| `hover` | `Hover` object | Always present (never `null`) | Native hover record from `Hover` global. See [`Hover`](#hover). |
| `hotbar` | array of `HotbarSlot` | **Omitted when nil/empty** (`omitempty`) | 16 active skill-bank slots on success (observed live in both lobby/client and integrated in-game acceptance; on failure omitted with hotbar warnings). See [`HotbarSlot`](#hotbarslot-fields-and-bank-selection). |
| `keyBindings` | object of `string: KeyBinding` | **Omitted when nil/empty** (`omitempty`) | 59 named key bindings on success (43 action names + 16 `skillSlotN` names); omitted on blob read failure. See [`KeyBinding`](#keybinding-fields-and-action-table-decoding). |

#### Menu names and `menus: false` semantics

`client.menus` contains **all 20** keys configured in `client.menus` for version 3.4.95041 (Go's JSON encoder serializes string-keyed map keys in alphabetical order; do not rely on object key order):

| Menu key | Offset in menu buffer (`0x16D` = 365 bytes) | Meaning when `true` |
| --- | --- | --- |
| `Inventory` | `0x01` | Inventory menu byte nonzero. |
| `Character` | `0x02` | Character panel byte nonzero. |
| `SkillSelect` | `0x03` | Skill selection byte nonzero. |
| `SkillTree` | `0x04` | Skill tree byte nonzero. |
| `ChatOpen` | `0x05` | Chat open byte nonzero. |
| `NewStats` | `0x06` | "New stats" indicator byte nonzero. |
| `NewSkills` | `0x07` | "New skills" indicator byte nonzero. |
| `NPCInteract` | `0x08` | NPC interaction byte nonzero. |
| `QuitMenu` | `0x09` | Quit menu byte nonzero. |
| `MapShown` | `0x0A` | Map shown byte nonzero (anchor used to derive menu base when falling back to `UI`). |
| `NPCShop` | `0x0B` | NPC shop byte nonzero. |
| `Anvil` | `0x0D` | Anvil byte nonzero. |
| `QuestLog` | `0x0E` | Quest log byte nonzero. |
| `Waypoint` | `0x13` | Waypoint menu byte nonzero. |
| `Stash` | `0x18` | Stash byte nonzero. |
| `Cube` | `0x19` | Cube byte nonzero. |
| `BeltRows` | `0x1A` | Belt rows native byte nonzero. |
| `PortraitsShown` | `0x1D` | Party/portrait display byte nonzero. |
| `MercInventory` | `0x1E` | Mercenary inventory panel byte nonzero (distinct from `mercenary.hasMerc` at menu base `+0x12`). |
| `LoadingScreen` | `0x168` | Loading screen byte nonzero. |

Menu base resolution: `globalAddr(UIArrayBase)` if available, otherwise `globalAddr(UI)` minus `MapShown` offset (`0x1ECD2E2 - 0x0A = 0x1ECD2D8`). The reader reads `menuBufferSize` = `0x16D` (365) bytes from that base.

**`false` does not always mean a menu is closed:**

1. All menu keys initialize to `false`.
2. If menu base cannot be resolved (`"client menu base unavailable"`) or the 365-byte read fails (`"client menu flags read failed"`), **every key stays `false`** even if a panel is open (and `mercenary.hasMerc`, which uses `menuBase` too, also fails).
3. Only on a successful buffer read does `false` strictly mean the native byte was `0` at capture time.

### `Hover`

Native hover state from `Hover` global (`0x1E11220` inline 12-byte struct at `base+RVA` — no pointer dereference; `hoverReadSize` = 12 bytes).

| Field | JSON type | Description |
| --- | --- | --- |
| `isHovered` | boolean | `true` only when block read succeeded and `u16` at `hoverFlagOffset` (`0x00`) is nonzero (engine writes byte `+1`; LE `u16` nonzero). `false` otherwise. |
| `unitType` | integer (`uint32`) | Hovered unit type (`u32` at `hoverTypeOffset` `+4`) when `isHovered` is `true`; forced to `0` whenever `isHovered` is `false`. |
| `unitId` | integer (`uint32`) | Hovered `UnitID` (`u32` at `hoverIDOffset` `+8`) when `isHovered` is `true`; forced to `0` whenever `isHovered` is `false`. |

On failure warnings include `"client Hover global unavailable"` or `"client hover read failed"`. Match `hover.unitType` + `hover.unitId` against `units` (or `mercenary.unit`/`corpse`) to resolve the hovered object.

### `HotbarSlot` fields and bank selection

`client.hotbar` (`[]HotbarSlot`, `omitempty`) is read on **every** snapshot (even when not in game — hotbar/keybinding surfaces were observed live in both lobby/client context and in-game acceptance). On success it always contains **16** `HotbarSlot` objects in slot order `0..15` (fixed array length `hotbar.bankRecordCount = 16`, stride `bankRecordStride = 0x1C`).

Active bank selection (`readHotbar`):

- `persistedBase` = resolved address of `KeyBindingsSkillsOffset` global (`access: "direct"` → `moduleBase + 0x1E114F0`).
- `selector` = `u8` at `SkillBindingsSelector` global (`access: "direct"` → `u8[moduleBase + 0x1EBD4B7]`).
- Expansion check for bank choice: `u8[globalAddr(Expansion) + client.expansionOffset]` equals `1` (note `== 1`, unlike `client.legacyGraphics` `!= 0`).
- Bank address and size `bankBytes = 16 * 0x1C = 0x1C0`:

| Condition | `bankAddr` | Resulting RVA |
| --- | --- | --- |
| `selector == 0` | `persistedBase - bankBytes` (checked for underflow of `persistedBase` vs `bankBytes` value) | `0x1E11330` (`SkillBankRuntimeT0`) |
| `selector != 0` and expansion byte `== 1` | `persistedBase + bankBytes` | `0x1E116B0` (expansion T1 second half) |
| `selector != 0` otherwise | `persistedBase` | `0x1E114F0` (persisted base T1) |

`SkillID` per record is `u32` little-endian at `rec + hotbar.skillIdOffset` (`+0`). Note hotbar record bytes `+4/+6` are **not** hotkeys; keys come from the decoded key-binding map via `skillSlot<i>`.

| `HotbarSlot` field | JSON type | Presence | Description |
| --- | --- | --- | --- |
| `slot` | integer | Always | Slot index `0..15`. |
| `skillId` | integer (signed int32) | Always | `int32(rawU32SkillId)` — for empty native `0xFFFFFFFF` (`emptySkillId`), this is **`-1`**, not `4294967295` and not `null`. Other raw IDs below `0xFFFFFFFF` appear as their numeric ID. |
| `skillName` | string | **Omitted when `""`** (`omitempty`) | Looked up in `skills.names` only when `rawID != 0xFFFFFFFF && rawID <= 0xFFFF` and name exists. Empty slots (`skillId: -1`) omit `skillName`. Note raw `0x167` (decimal `359`) maps to profile name `"TownPortal"` so it emits `"skillName": "TownPortal"`. |
| `key1` | array of 2 integers (`[b0, b1]`, `0..255`) | Always | Primary key bytes for `skillSlot<i>` copied from decoded `keyBindings` (or `[0, 0]` if binding absent/unbound). |
| `key2` | array of 2 integers | Always | Secondary key bytes for `skillSlot<i>` from decoded `keyBindings` (or `[0, 0]`). |

### `KeyBinding` fields and action table decoding

`client.keyBindings` is `map[string]KeyBinding` (`json:"keyBindings,omitempty"`). On successful blob read it contains **59** entries: all 43 named keys in `keyBindings.actionIds` plus all 16 keys (`skillSlot0`..`skillSlot15`) in `keyBindings.skillSlotActionIds` (the two key sets are disjoint). Example named action keys include `CharacterScreen`, `Inventory`, `PartyScreen`, `MessageLog`, `QuestLog`, `Chat`, `HelpScreen`, `Automap`, `SkillTree`, `SkillSpeedBar`, `ShowBelt`, `UseBelt0`..`UseBelt3`, `Run`, `ToggleRunWalk`, `StandStill`, `ShowItems`, `SelectPreviousSkill`, `SelectNextSkill`, `SwapWeapons`, `MercenaryScreen`, `ForceMove`, `HoradricCube`, etc. (full map in `profiles/3.4.95041.runtime.json` and catalog `tables.keyBindings`).

Native action-table layout (`keyBindings` config):

- Reads `blobReadBytes` = `0x560` (`1376`) bytes at `moduleBase + keyBindings.blobRva` (`0x19E85E4`, i.e. `HotkeyTableBase 0x19E85E0 + 4`) via direct RVA address (`r.base + blobRva`).
- `rawRecordCount` = `138` records, `rawRecordStride` = `0x0A` (`10` bytes). `actionIdCount` = `69` (valid IDs `0..68`).
- For `record` `0..137`, `keyOff = record * 0x0A`:
  - `actionID` = `u32` little-endian at `keyOff - 4` **for `record > 0`**; for `record == 0` implicit `actionID = 0` (its bytes at `keyOff-4` are before the blob).
  - Skip if `actionID >= 69`.
  - Key bytes `key = [2]byte{blob[keyOff], blob[keyOff+1]}` (two raw bytes, typically `[keyCode, modifierOr0]` in observed data; expose as raw bytes, not decoded key names).
  - `bindingType = u16` at `keyOff + 2`: `1` (`primaryBindingType`) targets `Key1`, `0` (`secondaryBindingType`) targets `Key2`; other types ignored.
- **First-of-type wins even when key bytes are invalid/empty:** `primSeen[actionID]` / `secSeen[actionID]` is set to `true` **before** checking key validity. The first record of that type for an action consumes the slot; if its key is `[0, 0]` or `[255, 255]` (`0xFFFF`), `Key1`/`Key2` is left as `[0, 0]` and later valid bindings of the same type for that action are ignored.
- Legacy `69 × 0x14` assumptions are wrong for version 3.4.95041 — active layout is `138 × 0x0A`.

`KeyBinding` fields:

| Field | JSON type | Presence | Description |
| --- | --- | --- | --- |
| `key1` | array `[b0, b1]` of two integers (`0..255`) | Always (never `null`, always length 2) | Primary key bytes (`[0, 0]` when unbound or first record had invalid key bytes). |
| `key2` | array `[b0, b1]` of two integers (`0..255`) | Always (never `null`, always length 2) | Secondary key bytes (`[0, 0]` when unbound). |

When `readKeyBindings` fails (zero RVA or blob read error), `client.keyBindings` is omitted from JSON (`nil` map with `omitempty`) and warning `"keybinding blob RVA is zero"` or `"keybinding action blob read failed"` is appended. `readHotbar` still runs with the nil keybinding map — hotbar `key1`/`key2` then default to `[0, 0]`.

## Errors

All non-`2xx` (and non-`304`) native responses share the `ErrorResponse` envelope:

```json
{
  "error": {
    "code": "snapshot_unavailable",
    "message": "no snapshot available yet"
  }
}
```

### `ErrorResponse`

| Field | JSON type | Description |
| --- | --- | --- |
| `error` | `Error` object | Always present on error responses (omitted body entirely on `HEAD`). |

### `Error`

Safe public error object. Never includes local file paths, OS handle numbers, raw process error strings, memory addresses, or memory dumps.

| Field | JSON type | Description |
| --- | --- | --- |
| `code` | string | Machine-readable error code for programmatic branching (exact table below). |
| `message` | string | Short human-readable explanation; two causes of the same `code` (e.g. missing `type` vs invalid `type`) can have different `message` strings. Branch on HTTP status + `code`, not `message` prose. |

### Status codes and exact error codes/messages

| HTTP status | `error.code` | Exact `error.message` | When returned | Extra headers / notes |
| --- | --- | --- | --- | --- |
| `400` | `invalid_limit` | `"limit must be an integer between 1 and 1024"` | `limit` repeated, empty, non-ASCII-digit, or outside `1..1024` on `/api/v1/snapshot` or `/api/v1/units`. | JSON body omitted on `HEAD`. Checked before `503`. |
| `400` | `invalid_types` | `"types must be a comma-separated list of unit types 0..5"` | `types` repeated, empty, with empty tokens, whitespace/non-digits, or values outside `0..5` on `/api/v1/snapshot`. | Checked before `503`. |
| `400` | `invalid_type` | `"exactly one type query parameter in 0..5 is required"` | `type` missing or present more than once on `/api/v1/units`. | Checked before `503`. |
| `400` | `invalid_type` | `"type must be an integer in range 0..5"` | `type` present once but empty, non-digit, or outside `0..5` on `/api/v1/units`. | Checked before `503`. |
| `400` | `invalid_active_only` | `"activeOnly must be true or false"` | `activeOnly` not exact `true`/`false` (or repeated/empty) on `/snapshot` or `/units`. | Checked before `503`. |
| `400` | `invalid_corpses` | `"corpses must be true or false"` | `corpses` not exact `true`/`false` (or repeated/empty) on `/snapshot` or `/units`. | Checked before `503`. |
| `403` | `forbidden_host` | `"request host is not allowed"` | `Host` header missing, non-loopback, malformed, or wrong port. Checked first on every native route/method. | JSON `ErrorResponse`. |
| `404` | `not_found` | `"route not found"` | Path is not one of the eleven native routes (`/health`, `/api/v1/profile`, `/api/v1/catalog`, `/api/v1/snapshot`, `/api/v1/sessions`, `/api/v1/units`, `/api/v1/player`, `/api/v1/player/stats`, `/api/v1/player/skills`, `/api/v1/events`, `/api/v1/openapi.json`) inside the native API handler. | JSON `ErrorResponse`. Host-level `/` static mounts and `/docs` are outside this route switch. |
| `404` | `player_not_found` | `"main player is not present in the stored snapshot"` | `/api/v1/player`, `/api/v1/player/stats`, or `/api/v1/player/skills` when a snapshot exists (`snap != nil`) but `snap.MainPlayer == nil` (after query/host/method checks; `If-None-Match` never turns this into `304`). | JSON `ErrorResponse`. |
| `405` | `method_not_allowed` | `"method not allowed; use GET or HEAD"` | Method is not `GET` or `HEAD` (including `OPTIONS` and `POST` to unknown native paths). | Header `Allow: GET, HEAD` set. |
| `500` | `encode_error` | `"response encoding failed"` | Defensive path in `writeJSONWithETag` if `json.Marshal` fails on response DTO (standard DTO types do not fail encoding in normal operation). | Not listed among normal OpenAPI codes; handled like other errors. |
| `429` | `sse_client_limit` | See note below | `GET /api/v1/events` when the default maximum of **8** concurrent SSE streams is already active. | Returned as JSON `ErrorResponse` **before** SSE stream headers start; slot frees on disconnect/failure/shutdown. |
| `500` | `stream_unsupported` | `"streaming is not supported"` | `/api/v1/events` on a non-standard embedding `ResponseWriter` lacking `http.Flusher` (standard Go HTTP server implements it). | Before stream starts. |
| `503` | `snapshot_unavailable` | `"no snapshot available yet"` | `/api/v1/snapshot`, `/api/v1/units`, or any `/api/v1/player*` endpoint requested with valid parameters before **any** snapshot has ever been published. | Once at least one snapshot exists, stale data is served with `200` (or `404 player_not_found` on `/player*` if retained `mainPlayer` is `null`). |
| `503` | `sessions_unavailable` | Store-dependent safe message | `/api/v1/sessions` when the store lacks `Sessions()` support or no per-session snapshots have been published yet. | Never serves stale session entries as fresh; retry after attach. |

Notes on status behavior:

- For `429 sse_client_limit`, clients must match on HTTP status and `error.code` rather than exact `message` wording, and back off briefly before reconnecting.
- Successful non-conditional responses are `200 OK` (plus `304 Not Modified` on matching `If-None-Match` for ETag-enabled endpoints). The API never uses `201` or `204`.
- `/health` returns `200` even when game data is unavailable (`status: "degraded"`); monitor both HTTP status and body `status`/`stale`.
- Precedence on native routes: `Host` (`403`) → method (`405`) → route (`404`) → query validation (`400`) → snapshot availability (`503`) → main-player presence (`404 player_not_found`).

## Evidence boundary summary for API consumers

- All field names, `omitempty` behaviors, nullability, filter formulas, ETag/gzip/SSE mechanics, and warning triggers documented above were verified directly against the Go handlers, `service.Worker`, `reader` decoders, and their automated unit/integration tests.
- Live observation on version 3.4.95041 confirmed core unit/stat/menu/health API behavior earlier. Integrated live in-game acceptance of the current reader confirmed `/api/v1/player`, `/player/stats`, `/player/skills`, filters, ETag/`304`, gzip, native SSE, main stats/skills, area/class/mode names, `inventory`/`equippedItems` (base items and classification), `mercenary` normal path (`hasMerc`, equipment, unique `unit`), 27 `quests`, `waypoints` mask, single-player `roster` (prepended main entry), `mapSeed` (internally forward-hash verified, not compared to an external seed display), `leftSkill`/`rightSkill`, `hotbar`, `keyBindings`, dashboard, and `/docs`.
- Unobserved cases that remain **static + synthetic-test proven only**: `corpse` in a real death scenario / corpse hover, live socket parent/child linking on socketed items, shared-stash pseudo-page edge cases and foreign-owner exclusions, multiplayer roster nodes and exact-name coordinate merging, and external `mapSeed` oracle comparison. Full evidence matrix and hashes: [SOURCES.md](SOURCES.md).

## Read-only safety boundary and legal notice

This API only reads game process memory and exposes logical observations. It has no write, patch, injection, input, game-create/join, or process-control route. Read-only memory access can still violate game terms of service or trigger account enforcement; use at your own risk. Evidence classes and provenance: [SOURCES.md](SOURCES.md). Project license: [`LICENSE`](../LICENSE).
