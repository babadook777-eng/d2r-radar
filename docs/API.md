# d2rradar local HTTP API v1

d2rradar serves a read-only, loopback-only HTTP API over snapshots produced by a single background polling worker. HTTP handlers never read process memory directly and never write game state. The HTTP route family is **v1** (`/api/v1/...`); the machine-readable OpenAPI 3 document currently declares `info.version` **`1.1.0`**.

- Default base URL: `http://127.0.0.1:8765`
- Machine-readable specification: [`GET /api/v1/openapi.json`](#get-apiv1openapijson) (OpenAPI 3.0.3, including `components.schemas` for the DTOs below)
- Related documentation:
  - [docs/STRUCTURES.md](STRUCTURES.md) — native layouts, pointer chains, stat fixed-point rules, state IDs, and skill records
  - [docs/OFFSETS_95041.md](OFFSETS_95041.md) — build 95041 global/offset catalog and UI menu byte indices
  - [`profiles/schema.json`](../profiles/schema.json) — JSON Schema (Draft 2020-12) for runtime profile files
  - [`profiles/95041.runtime.json`](../profiles/95041.runtime.json) — default runtime profile (stat IDs, fixed-point shifts, menu offsets, skill names)
  - [`profiles/95041.catalog.json`](../profiles/95041.catalog.json) — full versioned offset, layout, and evidence catalog served by `/api/v1/catalog`

## Start and configuration

```bat
go build -mod=readonly -o d2rradar.exe ./cmd/d2rradar
d2rradar.exe -profile profiles/95041.runtime.json -catalog profiles/95041.catalog.json -listen 127.0.0.1:8765
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `-profile` | `profiles/95041.runtime.json` | Runtime profile JSON path (validated at startup; `kind` must be `d2rradar.runtimeProfile` and schema version `1`). |
| `-catalog` | `profiles/95041.catalog.json` | Catalog JSON file served by `/api/v1/catalog`. Must be a valid JSON object. |
| `-listen` | `127.0.0.1:8765` | Loopback `host:port` bind address. Only loopback hosts (`localhost` in any case, or a loopback IP such as `127.0.0.1` / `::1`) and numeric ports `0..65535` are accepted. `0.0.0.0`, LAN addresses, and empty hosts are rejected at startup. |
| `-pid` | `0` | Specific D2R process ID to open; `0` attaches by process name from the profile. Must fit in `uint32`. |
| `-character` | `""` | Preferred character name for main-player selection (case-insensitive match on player records with nonzero `unitId`). |
| `-interval` | `500ms` | Polling interval of the background worker. Non-positive values fall back to the built-in default of `500ms`. |

The daemon can start before D2R is running. Attachment is lazy and retried on every polling cycle while unattached.

## Transport, security, and request rules

### Methods (`GET` and `HEAD` only)

- Every route supports `GET` and `HEAD` (also listed as `get` and `head` operations in `/api/v1/openapi.json`).
- `HEAD` executes the exact same host, method, route, and query validation and returns the same status code and headers as `GET`, but with an empty body — including error responses.
- Any other method (`POST`, `PUT`, `DELETE`, `PATCH`, `OPTIONS`, ...) returns `405 Method Not Allowed`, header `Allow: GET, HEAD`, and a JSON error envelope with code `method_not_allowed`.

### Response headers and CORS

Every response — success or error, `GET` or `HEAD` — sets:

- `Cache-Control: no-store` (responses must not be cached by clients or intermediaries)
- `X-Content-Type-Options: nosniff`
- `Content-Type: application/json` on all route responses and JSON errors (catalog, OpenAPI, and DTO endpoints all serve JSON)

**No CORS headers are ever emitted.** There is no `Access-Control-Allow-Origin` header, and `OPTIONS` preflight requests receive `405`. Browser pages loaded from another origin cannot read responses via cross-origin fetch; use a local script, `curl`, or a native client.

The underlying HTTP server uses `ReadHeaderTimeout: 5s`, `ReadTimeout: 15s`, `WriteTimeout: 15s`, `IdleTimeout: 60s`, and `MaxHeaderBytes: 32768` (32 KiB).

### `Host` header allowlist (anti-DNS-rebinding)

The `Host` header is checked on **every** request, before method or route handling:

1. Hostname must be `localhost` (case-insensitive, e.g. `LOCALHOST`) or an IP address for which loopback applies (e.g. `127.0.0.1`, `127.0.0.2`, `::1` written as `[::1]`, `[::1]:8765`, or bare `::1`). Names such as `evil.example` and `0.0.0.0` are rejected.
2. Port handling:
   - Normally the bound listen port must match exactly: when listening on `127.0.0.1:8765`, `Host: 127.0.0.1:8765` and `Host: localhost:8765` pass, while `Host: 127.0.0.1` (missing port) or `Host: 127.0.0.1:9999` fail. After binding an ephemeral port (`-listen 127.0.0.1:0`), the actual bound port becomes the required Host port.
   - Only if the configured expected port is unset or `"0"` (embedded/test use) is an omitted port or any numeric port `1..65535` accepted.

Failure returns `403 Forbidden` with error code `forbidden_host`.

### Request evaluation order

Checks run in a fixed order, which determines which error wins when several things are wrong:

1. `Cache-Control` and `X-Content-Type-Options` are set; `HEAD` body suppression is enabled.
2. **Host allowlist** → `403 forbidden_host`.
3. **Method check** (`GET` or `HEAD`) → `405 method_not_allowed` (so `POST /unknown` returns `405`, not `404`).
4. **Route match** → `404 not_found` for any path not in the six routes below. Paths are matched exactly (`/health/` or `/api/v1` return `404`).
5. **Query parameter validation** for `/api/v1/snapshot` and `/api/v1/units` → `400` before checking whether a snapshot exists (so an invalid `limit` returns `400` even before first game attach).
6. **Snapshot availability** for `/api/v1/snapshot` and `/api/v1/units` → `503 snapshot_unavailable` if no snapshot has ever been published.

Unrecognized query parameters (for example `foo=bar`) are silently ignored on all endpoints. Percent-encoded characters in parameter values are decoded by standard URL query parsing first, then validated.

### Read-only and address safety boundary

- `Unit`, `Client`, `Hover`, `Stat`, `Skill`, `SnapshotResponse`, and `UnitsResponse` contain logical game values only: **no virtual addresses, pointers, module base addresses, process handles, or raw memory dumps**.
- `/api/v1/profile` exposes only sanitized static identity metadata (including module image size `sizeOfImage` as a string, never a live base address or process handle).
- `/api/v1/catalog` serves the static versioned offset catalog (relative virtual addresses / RVAs and structure offsets from the configured JSON file, not live heap addresses). Catalog entries describing functions or call sites are documentation anchors only; the runtime never calls, hooks, or patches them.
- The API has no write, patch, injection, input, game-create/join, or process-control route.

## Lifecycle, attachment, and stale semantics

### Snapshot production

- One worker goroutine owns the reader and polls on a ticker (`-interval`, default `500ms`), polling immediately once at startup. Published snapshots are immutable once stored; HTTP requests only read and filter the latest published snapshot.
- Each worker poll asks the reader for native unit types **`0, 1, 2, 4, 5`** (player, monster, object, item, entrance) with a worker capture cap of **1024 units total**. Native type `3` (missile) is marked unused in the build 95041 catalog and is **not** captured by the default worker poll.
- Capture is a bounded, non-transactional observation: memory can change during reading. `capturedAt` records capture start time, and partial read failures or skipped limits are reported in `warnings` (deduplicated, up to 64 unique non-empty strings). A unit missing from a partial or stale snapshot does not prove it left the game.
- Before storing a successful snapshot, the worker normalizes nil `units` and `warnings` to empty arrays. Reader-produced `stats`, `stateMasks`, `stateIds`, `skillList` arrays and `statValues`, `skills`, `menus` maps are likewise initialized non-nil, so they serialize as `[]` and `{}` rather than `null`.

### Worker state transitions

| Phase | Worker `Status` | `/health` | `/api/v1/snapshot` and `/api/v1/units` |
| --- | --- | --- | --- |
| Before first successful poll | `attached=false`, `stale=true`, `lastSuccess=nil`, `lastError=""` | HTTP `200`, `status:"degraded"`, `attached:false`, `stale:true`, `lastSuccess:null`, `lastError:null` | `503 snapshot_unavailable` (after query validation) |
| Latest poll succeeded | `attached=true`, `stale=false`, `lastSuccess=<now UTC>`, `lastError=""` | HTTP `200`, `status:"ok"`, `attached:true`, `stale:false`, `lastError:null` | HTTP `200`, `stale:false`, latest snapshot |
| Poll failed after an earlier success | `attached=false`, `stale=true`, `lastSuccess` kept at last success time, internal `lastError` set | HTTP `200`, `status:"degraded"`, `attached:false`, `stale:true`, `lastSuccess` retained, `lastError:"game data unavailable"` | HTTP `200`, **last retained snapshot still served** with `stale:true`, original `snapshotId` and `capturedAt` |
| Poll failed before any success | `attached=false`, `stale=true`, `lastSuccess=nil`, internal `lastError` set | HTTP `200`, `status:"degraded"`, `stale:true`, `lastSuccess:null`, `lastError:"game data unavailable"` | `503 snapshot_unavailable` |

Additional lifecycle rules:

- `/health`, `/api/v1/profile`, `/api/v1/catalog`, and `/api/v1/openapi.json` return `200` independently of game attachment or snapshot staleness (`/health` `status` is `"ok"` iff `attached && !stale`, else `"degraded"`). `/health` staying `200` with `"degraded"` means the HTTP daemon is up, not that game data is fresh.
- On a failed poll, the reader's process handle is closed and `lastSuccess` is not advanced, so the next poll reattaches from scratch and verifies module identity (`SizeOfImage` from the runtime profile, fail-closed on mismatch).
- Every poll performs a core UnitTable read preflight. If the attached handle cannot read it, the entire poll fails instead of publishing an empty `stale:false` snapshot; the worker closes the handle and retries attachment on the next cycle.
- Raw worker/attach errors are never returned over HTTP. `/health.lastError` is always either `null` or the fixed string `"game data unavailable"`.
- `stale:true` on `/api/v1/snapshot` and `/api/v1/units` is copied from the current worker status at request time, not stored inside the snapshot itself. Consumers must treat stale snapshots as historical observations and never as live truth.

## Endpoints

| Method & path | Query parameters | Success body | Possible non-200 statuses (after valid `Host` and `GET`/`HEAD`) |
| --- | --- | --- | --- |
| `GET`/`HEAD /health` | None (unknown params ignored) | `Health` | `403`, `405` |
| `GET`/`HEAD /api/v1/profile` | None (unknown params ignored) | `ProfileInfo` | `403`, `405` |
| `GET`/`HEAD /api/v1/catalog` | None (unknown params ignored) | Catalog JSON object | `403`, `405` |
| `GET`/`HEAD /api/v1/snapshot` | `types` (optional), `limit` (optional) | `SnapshotResponse` | `400`, `403`, `405`, `503` |
| `GET`/`HEAD /api/v1/units` | `type` (**required**), `limit` (optional) | `UnitsResponse` | `400`, `403`, `405`, `503` |
| `GET`/`HEAD /api/v1/openapi.json` | None (unknown params ignored) | OpenAPI 3.0.3 document | `403`, `405` |

All non-200 errors use the uniform [ErrorResponse](#errorresponse) envelope.

### `GET /health`

Returns `200 OK` whenever the HTTP daemon can answer and the `Host` is allowed. `status` is `"ok"` only when `attached` is `true` and `stale` is `false`.

Example (values reflect one runtime observation and change over time):

```json
{
  "attached": true,
  "build": 95041,
  "fileVersion": "3.4.95041",
  "lastError": null,
  "lastSuccess": "2026-12-25T09:49:31.2726325Z",
  "stale": false,
  "status": "ok"
}
```

#### `Health` fields

| Field | JSON type | Nullable / presence | Description |
| --- | --- | --- | --- |
| `status` | string | Always present | `"ok"` when `attached && !stale`; otherwise `"degraded"`. Never `"unhealthy"` or HTTP `503`. |
| `build` | integer | Always present | Numeric game build from the active runtime profile (for the default profile, `95041`). |
| `fileVersion` | string | Always present | Expected PE `StringFileInfo` `FileVersion` from the profile (`"3.4.95041"` for build 95041). |
| `attached` | boolean | Always present | `true` when the latest polling cycle successfully read game data. Set to `false` after any failed poll, even if an older snapshot is retained. |
| `lastSuccess` | string (RFC3339 / RFC3339Nano, UTC) | `null` until first success | Timestamp when the worker last completed a successful snapshot publication. Retained (not cleared) after later failures. Independent of `capturedAt` in the snapshot. |
| `stale` | boolean | Always present | `true` when no fresh game data is available: initially `true`, `false` after a successful poll, and back to `true` after a failed poll. |
| `lastError` | string | `null` or string | `null` when the internal last-error string is empty (initial startup state and after a successful poll); otherwise the fixed sanitized text `"game data unavailable"`. Never contains file paths, handles, or raw OS/process errors. |
| `serviceVersion` | string | Optional; omitted by default `d2rradar.exe` | Emitted only when the server is constructed with a non-empty `Config.Build` label (an embedding option). The standard CLI does not set it. OpenAPI documents it as an optional string. |

### `GET /api/v1/profile`

Returns sanitized static identity from the active runtime profile. It does not depend on game attachment, does not read memory, and exposes no offsets, RVAs, module base addresses, or handles. `sizeOfImage` is formatted with lowercase hexadecimal digits (`0x279b000`, not uppercase `0x279B000`). The full profile document format is defined by [`profiles/schema.json`](../profiles/schema.json).

Example for the bundled build-95041 profile:

```json
{
  "schemaVersion": 1,
  "kind": "d2rradar.runtimeProfile",
  "build": 95041,
  "fileVersion": "3.4.95041",
  "processName": "d2r.exe",
  "moduleName": "D2R.exe",
  "sizeOfImage": "0x279b000"
}
```

#### `ProfileInfo` fields

| Field | JSON type | Description |
| --- | --- | --- |
| `schemaVersion` | integer | Runtime profile schema version (`1` for current profiles). |
| `kind` | string | Profile document kind discriminator, `"d2rradar.runtimeProfile"`. |
| `build` | integer | Numeric game build used for identity validation (`95041` for the default profile). |
| `fileVersion` | string | Required PE `StringFileInfo` `FileVersion` (`"3.4.95041"`). |
| `processName` | string | Process executable name used for automatic attachment by name (`"d2r.exe"`). |
| `moduleName` | string | Module name whose image size is validated (`"D2R.exe"`). |
| `sizeOfImage` | string | Required module `SizeOfImage` formatted as a lowercase hex string with `0x` prefix (`"0x279b000"`). |

### `GET /api/v1/catalog`

Returns the configured catalog JSON file (default [`profiles/95041.catalog.json`](../profiles/95041.catalog.json)), parsed, compacted (whitespace removed, still valid JSON), and served verbatim on every call with `200 OK`. It is static profile documentation, not a live memory read, and is independent of game attachment.

Top-level keys in the bundled build-95041 catalog:

| Key | Contents |
| --- | --- |
| `schemaVersion`, `kind` | Catalog format version (`1`) and kind (`"d2rradar.offsetProfile"`). |
| `provenance`, `evidenceGuide` | Evidence provenance and guide metadata. |
| `moduleIdentity` | Expected module identity fields (`FileVersion`, `SizeOfImage`, etc.). |
| `offsetFields` | 22 named global offset/RVA entries with access rules and availability notes. |
| `hardcodedGlobals` | Additional global RVAs/constants used or documented by the profile (16 entries in build 95041). |
| `aobSignatures` | 15 AOB byte signatures and verification metadata. |
| `unitTable`, `structs`, `tables` | UnitTable layout, native structure layouts (14 structures), and game table references (4 tables). |
| `dereferenceChains` | 10 named pointer-chain step descriptions. |
| `codeReferencesReadOnlyRadarMayUse` | Documentation code-reference anchors (12 entries). Never called or patched. |
| `engineAddressCatalog` | Canonical engine address catalog: 123 unique canonical RVAs (`31` globals, `79` function anchors, `13` site anchors) plus `118` JSON Pointer aliases avoiding duplicate address records. |
| `sharedEngineStructures` | DataTables shared structure layouts (5 entries). |

Human-readable explanations of these offsets and layouts are in [docs/OFFSETS_95041.md](OFFSETS_95041.md) and [docs/STRUCTURES.md](STRUCTURES.md). Entries marked unavailable or candidate are research/evidence notes, not supported runtime reads.

### `GET /api/v1/snapshot`

Returns the latest stored snapshot with optional filtering of its `units` array. Filtering creates a new response slice and never mutates the published snapshot or triggers memory reads.

Query parameters:

| Parameter | Required | Default | Valid values and strict validation rules |
| --- | --- | --- | --- |
| `types` | No | No type filter (all unit types in the stored snapshot) | Comma-separated list of integers `0..5`, e.g. `types=0,1,2,4,5`. If present, it must appear **exactly once** and be non-empty. Each comma-separated token must consist solely of ASCII digits `0-9` and parse to `0..5`. Whitespace is not trimmed (`types=0, 1` fails), empty tokens fail (`types=0,,1` or trailing comma), and signs fail (`types=-1`, `types=+1`). Duplicate values (`types=1,1`) are deduplicated into a set. |
| `limit` | No | `256` | Integer `1..1024` written as ASCII digits only (no sign, decimal point, or spaces). Must appear **exactly once** when present (`limit=1&limit=2` fails). |

Snapshot filtering semantics:

- **`types` order and duplicates do not reorder `units`.** Filtering preserves the stored capture order of the worker snapshot, and then the first `limit` surviving entries are taken. `/api/v1/snapshot` does **not** sort `units` (use `/api/v1/units` for deterministic `unitId` sorting).
- If fewer matching units exist than `limit`, all matches are returned. There is **no** `count`, `returned`, or `truncated` field in `SnapshotResponse`; compare `len(units)` against your requested `limit` if you need to detect client-side truncation (capture itself is bounded to 1024 units per poll, reported in `warnings` as `"unit limit reached: unit results truncated"` when hit).
- HTTP `limit` only truncates the already-captured array. It never reduces or expands the worker's memory capture bounds and never causes a memory read.
- Because the default worker captures types `0, 1, 2, 4, 5`, querying `types=3` is syntactically valid and returns `200` with `"units": []`.
- `client` and `mainPlayer` are **not** filtered by `types` or `limit`: `types=1` still returns the full `client` object and `mainPlayer` (or `null`), even though `mainPlayer` is type `0` and omitted from `units`. When type `0` passes `types` and survives `limit`, the main player appears both in `mainPlayer` and as a separate object in `units` with `isMain: true`.
- Before first successful capture (and only then), returns `503 snapshot_unavailable`. If a snapshot exists but is stale, returns `200` with `stale: true`.

Example request:

```text
GET /api/v1/snapshot?types=0,1&limit=100 HTTP/1.1
Host: 127.0.0.1:8765
```

#### `SnapshotResponse` fields

`SnapshotResponse` has the same fields as the stored reader snapshot plus HTTP-layer `stale`.

| Field | JSON type | Nullable / empty rule | Description |
| --- | --- | --- | --- |
| `snapshotId` | integer | Always present | Monotonically increasing local snapshot counter assigned per capture within one daemon run (starts at `1`; resets when the daemon restarts; increments on attempted captures). Not a game-server tick or shared ID. |
| `capturedAt` | string | Always present | RFC3339 timestamp (UTC, fractional seconds as produced by Go `time.Time`, e.g. `"2026-12-25T09:49:31.2726325Z"`) marking when capture started. Observation time only — memory was not read transactionally. |
| `build` | integer | Always present | Game build from the profile used for this capture (`95041` for the bundled profile). |
| `client` | `Client` object | Always an object (never `null`) | Client-wide state captured with this snapshot. See [`Client`](#client). |
| `mainPlayer` | `Unit` object | `null` when no main player was selected | Selected main player unit with `isMain: true`. Independent copy of the matching `units` entry. `isMain` can be `true` while `client.inGame` is `false` if coordinates or area were unresolved. |
| `units` | array of `Unit` | Always an array (`[]` when none match) | Units retained after `types` filtering and `limit` truncation, in stored capture order. Includes inactive native records and player-category pseudo-units; check `unitId`, `isMain`, coordinates, and `stateIds` as appropriate. |
| `warnings` | array of strings | Always an array (`[]` when no warnings) | Sanitized, deduplicated partial-read and capture diagnostics (up to 64). Human-readable strings, not stable machine codes; do not parse them as a structured protocol. Empty `[]` means no recorded field/unit/client warning. |
| `stale` | boolean | Always present | Current worker staleness at request time. `true` means this snapshot is retained from an earlier poll after a failure and must not be treated as fresh. |

Example shape with a live-observed unattached-in-game `client` block (values and warnings vary with client state):

```json
{
  "snapshotId": 2164,
  "capturedAt": "2026-12-25T09:49:31.2726325Z",
  "build": 95041,
  "client": {
    "inGame": false,
    "ping": null,
    "fps": 54,
    "expansion": null,
    "legacyGraphics": false,
    "menus": {
      "Anvil": false,
      "BeltRows": false,
      "Character": false,
      "ChatOpen": false,
      "Cube": false,
      "Inventory": false,
      "LoadingScreen": false,
      "MapShown": false,
      "MercInventory": false,
      "NPCInteract": false,
      "NPCShop": false,
      "NewSkills": false,
      "NewStats": false,
      "PortraitsShown": false,
      "QuestLog": false,
      "QuitMenu": false,
      "SkillSelect": false,
      "SkillTree": false,
      "Stash": false,
      "Waypoint": false
    },
    "hover": { "isHovered": false, "unitType": 0, "unitId": 0 }
  },
  "mainPlayer": null,
  "units": [],
  "warnings": ["client Ping global unavailable", "client Expansion global unavailable"],
  "stale": false
}
```

### `GET /api/v1/units`

Returns a deterministic, single-type view of the latest stored snapshot with explicit count and truncation metadata.

Query parameters:

| Parameter | Required | Default | Valid values and strict validation rules |
| --- | --- | --- | --- |
| `type` | **Yes** | None | One integer `0..5` in ASCII digits. Must appear **exactly once**: missing `type`, `type=` (empty), or repeated `type=0&type=1` all return `400 invalid_type`. Non-digit strings (`abc`, `-1`, `0x1`) and numbers outside `0..5` (such as `6`) also return `400 invalid_type`. |
| `limit` | No | `256` | Integer `1..1024` in ASCII digits, at most one occurrence. Same strict rules as `/api/v1/snapshot` (`400 invalid_limit` otherwise). |

Behavior:

- Matches all stored units whose `unitType` equals `type` exactly.
- Sorts matches with a stable sort by: **`unitId` ascending → `x` ascending → `y` ascending → `name` ascending** (`name` compared by Go string `<`, i.e. byte-wise UTF-8 order). Repeated identical requests against the same stored snapshot return byte-identical JSON bodies.
- Truncates the sorted list to `limit` and computes:
  - `count` = total matching units **before** truncation
  - `returned` = number of units in the response (`min(count, limit)`)
  - `truncated` = `count > returned` (equivalently `count > limit` for `limit >= 1`)
- Query validation errors (`400`) take precedence over `503 snapshot_unavailable`. With no stored snapshot and valid parameters, returns `503`. With a stale stored snapshot, returns `200` with `stale: true`.
- Valid but uncaptured type `3` returns `200` with `count: 0, returned: 0, units: []` on the default daemon.

Example request and response (empty result for type `1` when no monsters are stored):

```text
GET /api/v1/units?type=1&limit=256 HTTP/1.1
Host: 127.0.0.1:8765
```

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

When matching units exceed the limit (for example `count: 12` with `limit: 2`), `returned` is `2`, `truncated` is `true`, and `units` contains the first 2 units of the sorted result.

#### `UnitsResponse` fields

| Field | JSON type | Description |
| --- | --- | --- |
| `type` | integer | Echo of the validated requested unit type (`0..5`). |
| `count` | integer | Total units of that type in the stored snapshot **before** response limit truncation. |
| `returned` | integer | Number of `Unit` objects in this response's `units` array (`len(units)`). Always equals `min(count, limit)`. |
| `limit` | integer | Effective response limit (`1..1024`; default `256`). |
| `truncated` | boolean | `true` when `count` exceeds `returned` because of `limit`. Note that worker capture itself is also capped at 1024 units across types, so `count` reflects stored units, not an unbounded game census. |
| `stale` | boolean | Whether the underlying stored snapshot is stale (worker `stale` flag at request time). |
| `units` | array of `Unit` | Matching units sorted by `unitId`, `x`, `y`, `name`, truncated to `limit`. Always an array (`[]` when `returned` is `0`). |

### `GET /api/v1/openapi.json`

Returns the OpenAPI **3.0.3** specification (`200 OK`, `Content-Type: application/json`) describing the implemented paths, `GET` and `HEAD` operations, query parameters, response status codes, and DTO schemas.

Key facts about the served document:

- `info.title` is `"d2rradar local read-only API"`, `info.version` is `"1.1.0"`, and `servers` contains `{"url": "/"}`.
- Operation IDs: `getHealth`, `getProfile`, `getCatalog`, `getSnapshot`, `getUnits`, `getOpenAPI`, with matching `...Head` IDs (`getHealthHead`, etc.) for `HEAD`.
- `components.schemas` defines: `Error`, `ErrorResponse`, `Health`, `ProfileInfo`, `Hover`, `Client`, `Stat`, `Skill`, `Unit`, `SnapshotResponse`, and `UnitsResponse`.
- Non-200 responses in the document reference `ErrorResponse` (an object `{"error": Error}`). Some OpenAPI response schemas (e.g. catalog and OpenAPI success bodies) use generic `type: object` schemas with prose descriptions rather than enumerating every nested catalog key.
- The OpenAPI `Error.code` description lists the exact codes emitted by this server; see [status codes and exact error codes/messages](#status-codes-and-exact-error-codesmessages). The `Health` schema includes both the seven always-present fields and the optional `serviceVersion` field.

## Unit model and shared concepts

### Native unit types (`unitType` and query `type`)

| Value | Type name | Captured by default worker | Type-specific notes |
| --- | --- | --- | --- |
| `0` | Player | Yes | `name` read from inline player C-string (up to 64 bytes). `area` read via player room/level chain. `class` holds player class. Contains player-category pseudo-units as well as real players (see below). |
| `1` | Monster | Yes | `txtFileNo` is NPC/monster table row ID. Dynamic path coordinates. `name` is `""`. `isCorpse` uses native nonzero flag. |
| `2` | Object | Yes | `txtFileNo` masked with profile `objectTxtMask` (`0xFFFF` on build 95041). Static path coordinates. `name` is `""`. `area` is `0`. |
| `3` | Missile | **No** (category marked `unused` in 95041 profile; default worker types omit `3`) | Query parsers accept `3` (`0..5` range), but standard daemon responses contain no type-3 units. |
| `4` | Item | Yes | `txtFileNo` is the **native** item row ID (not masked; native item IDs on 95041 are RoTW-shifted and require canonical mapping — see [docs/STRUCTURES.md](STRUCTURES.md)). Static path coordinates. `name` is `""` (no item text name table is read into this DTO). |
| `5` | Entrance | Yes | Static path coordinates, `area` `0`, `name` `""`. Accepted by both `/snapshot` and `/units`. |

### Player pseudo-units, `mainPlayer`, and `isMain`

The native type-0 (player) hash-table category holds **more than just distinct human characters**. It can include multiple same-name player-category records, inactive records, and game bookkeeping pseudo-units — for example **shared-stash pseudo-player units** carrying state ID `186` (`Sharedstash`: word `5`, bit `26`, mask `0x04000000`, i.e. `stateMasks[5] & 0x04000000 != 0` or `stateIds` containing `186`; see [docs/STRUCTURES.md](STRUCTURES.md#statlistex-stats-states-and-fixed-point)).

Consequences for consumers:

- `unitType == 0` alone does **not** prove a record is the local player or even a separate real human player. Do not count or deduplicate human players purely by `unitType` or `name`.
- The reader scans up to 1024 type-0 records for main-player selection:
  1. **Configured name first:** if `-character` is non-empty, the first type-0 record with `unitId != 0` and a case-insensitive (`EqualFold`) `name` match is chosen.
  2. **Native flag fallback:** otherwise, among type-0 records with `unitId != 0` and a non-null inventory block, the first record whose native flag words (`flag30`, `flag70`) satisfy profile `mainFlags` (`legacyValue` `3` on either word, or `mask` `0x2` bits set on either word) is chosen.
- Exactly that chosen record becomes `mainPlayer` with `isMain: true`. In the stored `units` list, `isMain` is also set to `true` on entries with `unitType == 0` and the same `unitId` as `mainPlayer` (all other units keep `isMain: false`).
- `mainPlayer` selection requires `unitId != 0` (plus inventory/name rules above), **not** nonzero coordinates or area. Therefore `mainPlayer` can be non-null with `isMain: true` while `client.inGame` is `false` (when `x <= 0`, `y <= 0`, or `area == 0`).

### Corpse classification (`isCorpse`)

| `unitType` | `isCorpse` rule |
| --- | --- |
| `0` (player) | Native corpse byte value is **exactly `1`** AND the unit has a non-null inventory block AND `x > 0` AND `y > 0`. Other nonzero corpse-byte values (e.g. `3`) are **not** classified as player corpses. |
| Any other type | Native corpse flag byte is nonzero (`!= 0`). |

### Fixed-point vitals and summary fields

Each native stat record stores a signed 32-bit `raw` integer. Stats configured in the profile's `stats.fixedPointShift` map have their normalized `value` computed as an **arithmetic right shift** on signed `int32` (`value = raw >> shift`). For build 95041, the six vitals have shift `8` (256 raw units = 1 displayed point):

| Stat profile name | Stat ID | `statValues` key | Summary field on `Unit` | Shift |
| --- | --- | --- | --- | --- |
| `Life` | 6 | `life` | `life` | 8 |
| `MaxLife` | 7 | `maxLife` | `maxLife` | 8 |
| `Mana` | 8 | `mana` | `mana` | 8 |
| `MaxMana` | 9 | `maxMana` | `maxMana` | 8 |
| `Stamina` | 10 | `stamina` | `stamina` | 8 |
| `MaxStamina` | 11 | `maxStamina` | `maxStamina` | 8 |

- Example: raw life `15104` yields `value = 15104 >> 8 = 59`. Because `>>` is an arithmetic shift on signed `int32`, negative fixed-point values round toward negative infinity, not toward zero.
- All other stats (including `Level` and `Experience`) have `value == raw` unless added to `fixedPointShift` in a profile. Only these six vitals are shifted by the built-in profile; `STRUCTURES.md` documents additional engine scaling formulas for other stats that the DTO does **not** apply automatically — check `raw`/`value` expectations per stat.
- Summary fields `level`, `experience`, `life`, `maxLife`, `mana`, `maxMana`, `stamina`, `maxStamina` are filled from the **normalized `value` of the first `stats` record** with the matching profile stat ID (`Life`, `MaxLife`, etc.). If that stat is absent (or `stats` is empty/unread), the summary field is `0`. Note the difference: a genuinely zero stat produces `0` in `statValues`, whereas a missing stat also produces `0` in the top-level summary field but **omits the key** in `statValues`.

### `stats` vs `statValues` (`Stat` schema)

Native stats are decoded from 8-byte records `{layer: u16 @+0, id: u16 @+2, raw: i32 @+4}` inside the unit's `StatListEx` block. The reader prefers the full stat list and falls back to the base stat list when the full list is missing, has count `0`, or exceeds the profile `maxCount` (`2048`); an over-limit full count adds a fallback warning to `warnings`.

- **`stats` (array of `Stat`): authoritative, lossless record view.** Preserves source record order, duplicate stat IDs, and distinct layers. Never sums or merges layers.
- **`statValues` (object mapping string → integer): convenience lookup by readable name.** Walks `stats` in order and records the **first normalized `value` per stat ID**, keyed by display `name`. It is **not** a sum of layers and does not prefer layer `0` over another earlier record. Later records with the same ID are ignored for `statValues` but remain in `stats`.
- **`name` derivation:** profile `stats.ids` keys are converted to display names by lowercasing the first character (`Strength` → `strength`, `MaxLife` → `maxLife`, `FireResist` → `fireResist`, `TwoHandedMinDamage` → `twoHandedMinDamage`). Build 95041's profile names 368 stat IDs.
- **Unknown stat IDs** (present in memory but absent from profile `stats.ids`) are named `stat_<decimalId>` — for example `stat_999` — and appear in `statValues` under that exact key (`"stat_999": ...`) with their first normalized value. The API never invents semantic names for unknown IDs.
- When `stats` is empty, `statValues` is `{}` (not `null`) and the top-level summary fields are `0`.

#### `Stat` fields

| Field | JSON type | Description |
| --- | --- | --- |
| `id` | integer (`uint16`, `0..65535`) | Native stat ID. Profile maps 368 IDs for build 95041 (see [docs/STRUCTURES.md](STRUCTURES.md#statlistex-stats-states-and-fixed-point) and [`profiles/95041.runtime.json`](../profiles/95041.runtime.json)). |
| `name` | string | Lower-camel display name derived from the profile stat name; `stat_<id>` in decimal when the ID is unknown to the profile. |
| `layer` | integer (`uint16`, `0..65535`) | Native stat layer. Meaning depends on the stat; layer `0` is commonly the base layer, but other layers (for example item/passive modifiers) share the same `id`. |
| `raw` | integer (signed `int32`) | Exact raw signed 32-bit value stored by the game, before any fixed-point shift. Can be negative (e.g. negative resistances). |
| `value` | integer (signed `int32`) | Normalized signed value: arithmetic right shift `raw >> shift` for stats in `fixedPointShift` (six vitals with shift `8`), otherwise identical to `raw`. |

### `stateMasks` vs `stateIds`

Both fields decode the same native state bitset on a unit's `StatListEx` block. For build 95041, `states.words` is `6` and `states.offset` is `0xAF0`: six little-endian `u32` words representing state IDs `0..191` (24 bytes).

- **`stateMasks`** (array of unsigned 32-bit integers): the raw words in index order. Index `0` is `stateMasks[0]`, and so on. If no `StatListEx` pointer was available or state words could not be read, `stateMasks` is `[]` (a failed state read after stats succeeds adds `"unit states read failed"` to `warnings` and also leaves `stateMasks: []`).
- **`stateIds`** (array of integers): every set bit position decoded in ascending numeric order. Formula for word index `i` (`0..len(stateMasks)-1`) and bit `b` (`0..31`):

  ```text
  stateId = 32 * i + b    where (stateMasks[i] >> b) & 1 == 1
  ```

  Conversely, `stateId` is set iff `stateMasks[stateId // 32]` has bit `(stateId % 32)` set (for `stateId` within the read words). For example, shared-stash state `186` is `32*5 + 26`, bit `26` (`0x04000000`) of `stateMasks[5]`. Never treat state `187` (`Hidedead`) as shared stash.
- When no bits are set, `stateIds` is `[]` (empty array), while `stateMasks` still contains the six words (e.g. `[0, 0, 0, 0, 0, 0]`). `stateIds` is computed purely from `stateMasks`, so consumers can use whichever representation is convenient.

### `skills` vs `skillList` (`Skill` schema)

Skills are read from the unit's native skill linked list (bounded by profile `skills.maxNodes` and cycle detection). Duplicate skill IDs in the native list are collapsed into one entry per ID using a base-skill preservation rule:

- **First occurrence wins by default.** An incoming entry for an ID already present replaces the stored entry **only if** the previously stored entry has `charges != 0` and the incoming entry has `charges == 0`.
- **Effect:** a non-charged base skill entry replaces an earlier charged item-granted duplicate of the same skill ID, so a charged skill grant does not hide the character's real base skill level. Conversely, once a non-charged entry (`charges == 0`) is stored, later charged duplicates do not overwrite it. Note this rule compares `charges`, not `level`.

Both views expose the exact same deduplicated `Skill` set:

- **`skills`** (object map): keyed by the **decimal string of the native skill ID** with no leading zeros (Go `map[uint16]Skill` JSON encoding), e.g. `"0"`, `"35"`. Useful for O(1) lookup by ID: `unit.skills["35"]`. Every value also carries its own `id` and `name` fields (`value.id` equals the numeric key).
- **`skillList`** (array of `Skill`): the **same** values sorted **numerically by `id` ascending** — never lexicographically by the string key. Intended for stable UI display and ordered iteration.
- **`name`:** looked up in profile `skills.names` (429 named skills in the bundled build-95041 profile; e.g. ID `0` = `"Attack"`, ID `35` = `"Lightning Fury"`, ID `359` = `"TownPortal"`). Unknown IDs are named `skill_<decimalId>` (for example `"skill_999"`), never an invented label.
- When a unit has no skill list pointer or an empty list, `skills` is `{}` and `skillList` is `[]` (never `null`).

#### `Skill` fields

| Field | JSON type | Description |
| --- | --- | --- |
| `id` | integer (`uint16`, `0..65535`) | Native skill ID (also the decimal key in `skills`). |
| `name` | string | Profile skill name from `skills.names`, or `skill_<id>` when unknown. |
| `level` | integer (`0..65535`) | Native skill level (`u16`) for ordinary/class skills. Kept from the deduplicated entry chosen by the charge rule above. |
| `quantity` | integer (`0..65535`) | Native quantity field (`u16`). Some item- or scroll-granted pseudo-skills use this field as a count; for ordinary skills its meaning is native/skill-specific. |
| `charges` | integer (`0..65535`) | Native charged-skill charge count (`u16`); `0` for ordinary non-charged skills (and the marker distinguishing charged duplicates in deduplication). |

### `Unit` fields

All fields are always present in JSON when `Unit` objects are returned (`mainPlayer` itself is `null` when absent). Units are observational snapshots, not authoritative server state.

| Field | JSON type | Description |
| --- | --- | --- |
| `unitType` | integer | Native unit type: `0` player, `1` monster, `2` object, `3` missile, `4` item, `5` entrance. See [unit types](#native-unit-types-unittype-and-query-type). |
| `txtFileNo` | integer | Native table/row number, meaning depends on `unitType`. For type `2` (object) it is masked with `objectTxtMask` (`& 0xFFFF` on 95041). For type `4` (item) it is the unmasked native item row ID (RoTW-shifted on 95041). |
| `unitId` | integer (`uint32`) | Native `UnitID`. `0` can appear in inactive native records. Note exact casing `unitId` (not `unitID`). Not unique across all time (IDs can be reused) and pseudo-units have their own IDs. |
| `mode` | integer (`uint32`) | Native unit mode/state number. Interpret according to `unitType` and versioned tables (e.g. object `mode == 2` is opened for portals). |
| `name` | string | Player C-string name read for `unitType == 0` (up to `playerNameMax` = 64 bytes); `""` for non-player types, when name pointer is null, or when the string read fails (failure adds a warning). |
| `class` | integer (`uint32`) | Native class value for players; `0` or type-specific otherwise. |
| `x` | integer | Native X coordinate from the path block: dynamic path offsets for player/monster (`0`/`1`), static path offsets for object/item/entrance (`2`/`4`/`5`). `0` when unresolved or path read failed. |
| `y` | integer | Native Y coordinate from the same path layout rules as `x`. `0` when unresolved. |
| `area` | integer (`uint32`) | Current area/level ID resolved for players (`unitType == 0`) through the room → roomExt → level → area chain; `0` for non-players, inactive records, or any broken link/read failure in that chain. |
| `isCorpse` | boolean | Corpse classification: type-0 strict rule (`flag == 1`, inventory present, `x > 0`, `y > 0`) vs nonzero native flag for other types. See [`isCorpse`](#corpse-classification-iscorpse). |
| `isMain` | boolean | `true` only on the selected main player's `mainPlayer` copy and matching `unitId` player entry in `units`. Same-name or player-category pseudo-unit records are not `isMain` unless selected. |
| `level` | integer | Normalized `Level` stat (ID `12`) `value` when present, otherwise `0`. Not shifted (`value == raw`). |
| `experience` | integer (int64) | Normalized `Experience` stat (ID `13`) `value` widened to `int64` when present, otherwise `0`. Not shifted. |
| `life` | integer (`int32`) | Normalized current `Life` stat value (`raw >> 8`), or `0` if unavailable. |
| `maxLife` | integer (`int32`) | Normalized `MaxLife` stat value (`raw >> 8`), or `0` if unavailable. |
| `mana` | integer (`int32`) | Normalized current `Mana` stat value (`raw >> 8`), or `0` if unavailable. |
| `maxMana` | integer (`int32`) | Normalized `MaxMana` stat value (`raw >> 8`), or `0` if unavailable. |
| `stamina` | integer (`int32`) | Normalized current `Stamina` stat value (`raw >> 8`), or `0` if unavailable. |
| `maxStamina` | integer (`int32`) | Normalized `MaxStamina` stat value (`raw >> 8`), or `0` if unavailable. |
| `stats` | array of `Stat` | All decoded native stat records in source order, preserving duplicate IDs and layers. Authoritative for layer-aware logic. `[]` when none/unavailable. See [`Stat`](#stat-fields). |
| `statValues` | object of `string: integer` | Map from display stat `name` to the first normalized `value` for that stat ID. Not a sum across layers; keys use lower-camel names (e.g. `"life"`, `"strength"`, `"fireResist"`) or `stat_<id>`. `{}` when empty. |
| `stateMasks` | array of integers | Native `u32` state bitset words (6 words for build 95041 when read succeeds; `[]` on read failure or missing stat block). |
| `stateIds` | array of integers | Decoded set-bit state IDs with `stateId = 32 * wordIndex + bit`, ascending. `[]` when no state bits are set. |
| `skills` | object of `string: Skill` | Deduplicated skill map keyed by decimal native skill ID string (e.g. `"0"`, `"35"`). `{}` when empty. Values are [`Skill`](#skill-fields) objects. |
| `skillList` | array of `Skill` | The same deduplicated skills as `skills`, sorted numerically by `id` ascending. `[]` when empty. |

#### Complete illustrative `Unit` example

All numeric gameplay values below are **illustrative example data**, not constants — stats, levels, vitals, positions, coordinates, and skill levels change continuously with gameplay. Only profile-mapped IDs and naming rules (such as `Life` = ID `6` and the `>> 8` shift) are stable for a given profile.

```json
{
  "unitType": 0,
  "txtFileNo": 0,
  "unitId": 4123,
  "mode": 0,
  "name": "ExampleHero",
  "class": 2,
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
    { "id": 39, "name": "fireResist", "layer": 0, "raw": 35, "value": 35 },
    { "id": 655, "name": "stat_655", "layer": 0, "raw": 3, "value": 3 }
  ],
  "statValues": {
    "strength": 65,
    "life": 512,
    "maxLife": 540,
    "fireResist": 35,
    "stat_655": 3
  },
  "stateMasks": [0, 0, 0, 0, 0, 67108864],
  "stateIds": [186],
  "skills": {
    "0": { "id": 0, "name": "Attack", "level": 1, "quantity": 0, "charges": 0 },
    "35": { "id": 35, "name": "Lightning Fury", "level": 12, "quantity": 0, "charges": 0 }
  },
  "skillList": [
    { "id": 0, "name": "Attack", "level": 1, "quantity": 0, "charges": 0 },
    { "id": 35, "name": "Lightning Fury", "level": 12, "quantity": 0, "charges": 0 }
  ]
}
```

In this example `131072 >> 8 = 512` (`life` and `statValues.life`), `stateMasks[5] = 67108864 = 0x04000000` decodes to `stateIds: [186]` (Sharedstash), and `skills` and `skillList` carry the identical two `Skill` entries in different container shapes.

## Client-wide state

### `Client`

`Client` accompanies every snapshot. It reflects client-process memory at capture time and is **not proof of server authority** (e.g. `inGame` is a local readiness check, not a network session state from the server).

| Field | JSON type | Nullable | Description |
| --- | --- | --- | --- |
| `inGame` | boolean | Never `null` | `true` only when a selected `mainPlayer` exists and is **ready**: `unitType == 0`, `unitId != 0`, `x > 0`, `y > 0`, and `area != 0`. Otherwise `false`. |
| `ping` | integer | `null` on failure/unavailable | Native ping in milliseconds read from `Ping` global + `client.pingOffset` (`0x24`). `null` when the global is unavailable (common when not in game) or read fails; a corresponding warning is added. `0` can be a valid read and does not alone prove connection state. |
| `fps` | integer | `null` on failure/unavailable | Native frames-per-second counter (`u32` read converted to integer) from the `FPS` global; `null` on read failure/global unavailability. |
| `expansion` | integer (`0..255`) | `null` on failure/unavailable | Raw byte value read from `Expansion` global + `client.expansionOffset` (`0x5C`). **This is a native byte value, not a JSON boolean.** `null` when unavailable or unreadable. |
| `legacyGraphics` | boolean | `null` on failure/unavailable | Read from the `LegacyGraphics` global byte: `true` for classic/legacy graphics (`byte != 0`), `false` for HD graphics (`byte == 0`), `null` on read failure/global unavailability. |
| `menus` | object of `string: boolean` | Never `null` | Named native UI flag bytes mapped to booleans. Contains the fixed profile menu keys listed below. `true` means that byte was nonzero at capture time. See `false` semantics below. |
| `hover` | `Hover` | Never `null` | Native hover record from the snapshot. See [`Hover`](#hover). |

#### Menu names and `menus: false` semantics

`client.menus` always contains **all 20** named keys configured in the active runtime profile for build 95041 (serialized in alphabetical key order by Go's JSON encoder, though object key order must not be relied on by consumers):

| Menu key in `client.menus` | Byte offset in UI menu buffer (build 95041) | Meaning when `true` |
| --- | --- | --- |
| `Inventory` | `0x01` | Inventory menu byte is nonzero. |
| `Character` | `0x02` | Character panel byte is nonzero. |
| `SkillSelect` | `0x03` | Skill selection byte is nonzero. |
| `SkillTree` | `0x04` | Skill tree byte is nonzero. |
| `ChatOpen` | `0x05` | Chat open byte is nonzero. |
| `NewStats` | `0x06` | "New stats" indicator byte is nonzero. |
| `NewSkills` | `0x07` | "New skills" indicator byte is nonzero. |
| `NPCInteract` | `0x08` | NPC interaction byte is nonzero. |
| `QuitMenu` | `0x09` | Quit menu byte is nonzero. |
| `MapShown` | `0x0A` | Map shown byte is nonzero (used as reference to derive menu buffer base). |
| `NPCShop` | `0x0B` | NPC shop byte is nonzero. |
| `Anvil` | `0x0D` | Anvil byte is nonzero. |
| `QuestLog` | `0x0E` | Quest log byte is nonzero. |
| `Waypoint` | `0x13` | Waypoint menu byte is nonzero. |
| `Stash` | `0x18` | Stash byte is nonzero. |
| `Cube` | `0x19` | Cube byte is nonzero. |
| `BeltRows` | `0x1A` | Belt rows native byte is nonzero. |
| `PortraitsShown` | `0x1D` | Party/portrait display byte is nonzero. |
| `MercInventory` | `0x1E` | Mercenary inventory byte is nonzero. |
| `LoadingScreen` | `0x168` | Loading screen byte is nonzero. |

Offsets above match [docs/OFFSETS_95041.md → Menu byte indices](OFFSETS_95041.md#menu-byte-indices-ui-array) and come from the profile's `client.menus` map (the reader resolves menu bytes relative to `UIArrayBase` when available, otherwise relative to `UI` minus the `MapShown` offset).

**Critical `false` semantics — `false` does not always mean a menu is closed:**

1. Before reading menu memory, every menu key in `menus` is initialized to `false`.
2. The reader then reads the whole menu byte buffer (`menuBufferSize` = `0x16D`, 365 bytes, from the resolved menu base).
   - If the menu base address cannot be resolved (warning `"client menu base unavailable"`) or the buffer read fails (warning `"client menu flags read failed"`), **every menu key remains `false`** — including `LoadingScreen` or a panel that is actually open.
   - If an individual menu offset exceeds the buffer length (not expected with the 365-byte buffer and current profile), that key also remains `false`.
3. Only when the menu buffer was read successfully does `false` strictly mean "the native byte was `0` at capture time" (closed or inactive flag). Even then, native flags are client-local observations and some flags reflect UI state rather than game logic.

To distinguish "closed and verified" from "unread and defaulted to false", check `warnings` for menu/client warnings and `client.inGame` / `/health.attached`.

### `Hover`

Native hover state captured from the `Hover` global block (`hoverReadSize` = 12 bytes).

| Field | JSON type | Description |
| --- | --- | --- |
| `isHovered` | boolean | `true` only when the hover block was read successfully and the native `u16` hover flag at `hoverFlagOffset` (`0x00`) is nonzero. `false` otherwise. |
| `unitType` | integer (`uint32`) | Hovered unit's native type when `isHovered` is `true`; `0` whenever `isHovered` is `false` (the reader leaves both fields at `0` when the hover flag is zero or the block was unreadable). |
| `unitId` | integer (`uint32`) | Hovered unit's native `UnitID` when `isHovered` is `true`; `0` whenever `isHovered` is `false`. An active hover record with `unitId: 0` is only meaningful together with `isHovered: true` and native hover type. |

When `isHovered` is `false` and hover reading failed, `warnings` contains `"client hover read failed"` or `"client Hover global unavailable"`. To find the full hovered unit object, match `hover.unitType` and `hover.unitId` against entries in `units` (subject to query filtering and stored-snapshot limits).

## Errors

All non-2xx responses share the `ErrorResponse` envelope:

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
| `error` | `Error` object | Always present on error responses. |

### `Error`

Safe public error object. Never includes local file paths, OS handle numbers, raw process error strings, memory addresses, or memory dumps.

| Field | JSON type | Description |
| --- | --- | --- |
| `code` | string | Stable machine-readable error code for programmatic branching (see exact table below). |
| `message` | string | Short human-readable explanation of that specific failure. Safe to display to users; may vary between two causes of the same `code` (e.g. missing `type` vs non-integer `type`). Branch on `code` and HTTP status, not `message`. |

### Status codes and exact error codes/messages

| HTTP status | `error.code` | Exact `error.message` | When returned | Extra headers / notes |
| --- | --- | --- | --- | --- |
| `400` | `invalid_limit` | `"limit must be an integer between 1 and 1024"` | `limit` parameter repeated, empty, non-ASCII-digit, or outside `1..1024` on `/api/v1/snapshot` or `/api/v1/units`. | JSON `ErrorResponse`; body omitted on `HEAD`. |
| `400` | `invalid_types` | `"types must be a comma-separated list of unit types 0..5"` | `types` parameter repeated, empty, containing empty tokens, whitespace/non-digits, or values outside `0..5` on `/api/v1/snapshot`. | JSON `ErrorResponse`. |
| `400` | `invalid_type` | `"exactly one type query parameter in 0..5 is required"` | `type` query parameter missing or present more than once on `/api/v1/units`. | JSON `ErrorResponse`. |
| `400` | `invalid_type` | `"type must be an integer in range 0..5"` | `type` present once but empty, non-digit, or outside `0..5` on `/api/v1/units`. | JSON `ErrorResponse`. |
| `403` | `forbidden_host` | `"request host is not allowed"` | `Host` header is missing, non-loopback, malformed, or has a port other than the bound listen port. Checked on every route and method. | JSON `ErrorResponse`. |
| `404` | `not_found` | `"route not found"` | Path is not one of the six exact routes (`/health`, `/api/v1/profile`, `/api/v1/catalog`, `/api/v1/snapshot`, `/api/v1/units`, `/api/v1/openapi.json`) after Host and method checks pass. | JSON `ErrorResponse`. |
| `405` | `method_not_allowed` | `"method not allowed; use GET or HEAD"` | HTTP method is not `GET` or `HEAD` (including `OPTIONS` and `POST` to unknown paths). | Header `Allow: GET, HEAD` is set. |
| `503` | `snapshot_unavailable` | `"no snapshot available yet"` | `/api/v1/snapshot` or `/api/v1/units` requested with valid parameters before **any** snapshot has ever been published by the worker. | JSON `ErrorResponse`. Once at least one snapshot exists, stale snapshots are served with `200` instead of `503`. |

Notes on status behavior:

- `2xx` responses are always `200 OK`. The API does not use `201`, `204`, or `304` (and `Cache-Control: no-store` discourages caching).
- `/health` returns `200` even when game data is unavailable (`status: "degraded"`); monitor both `status`/`stale` in the body and the HTTP status code.
- `400` query errors are checked before `503` availability errors on snapshot/units endpoints. `403` Host and `405` method errors are checked before `404` and `400`.

## Read-only safety boundary and legal notice

This API only reads game process memory and exposes logical observations. It has no write, patch, injection, input, game-create/join, or process-control route. Read-only memory access can still violate game terms or trigger enforcement; use at your own risk. See the [README safety and license section](../README.md#safety-and-license).
