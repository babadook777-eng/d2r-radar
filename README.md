# d2rradar

External, read-only memory reader and local loopback JSON/SSE API for **Diablo II: Resurrected 3.4.95041**. Versioned JSON profiles keep RVAs, layouts, and display tables outside Go code. One polling worker publishes immutable snapshots; HTTP handlers serve only those snapshots and never read game memory directly. No game input, memory writes, injection, hooks, or function calls.

## Current verification status (proof boundaries)

Build 95041 offsets and layouts have **offline binary proof** (module identity, AOB signatures/RIP targets, structure offsets, stat/skill/display tables) and extensive **synthetic memory-arena and HTTP unit/integration test coverage**. Integrated live HTTP acceptance confirmed `/player*`, ETag/304, gzip, native SSE, main stats/skills, area/class/mode names, inventory/equipment, mercenary, quests, waypoints, single-player roster, mapSeed, left/right skills, hotbar and keybindings.

Live acceptance did not include death/corpse, socket-parent linking, shared-stash pseudo-page edge cases or a multiplayer roster; those remain **static + synthetic** evidence. The observed mapSeed passed the reader's forward-hash checks but was not compared with an independently displayed external seed. See [docs/SOURCES.md](docs/SOURCES.md) for the exact boundary.

## Contents

1. [Quick start](#quick-start)
2. [Dashboard and documentation UI](#dashboard-and-documentation-ui)
3. [HTTP API](#http-api)
4. [Expanded game data and client fields](#expanded-game-data-and-client-fields)
5. [Architecture and safety model](#architecture-and-safety-model)
6. [Version profiles and address catalogs](#version-profiles-and-address-catalogs)
7. [Offline profile recovery](#offline-profile-recovery)
8. [Release packages, scripts, and live harness](#release-packages-scripts-and-live-harness)
9. [API client examples](#api-client-examples)
10. [Documentation map](#documentation-map)
11. [Development and verification](#development-and-verification)
12. [Safety and license](#safety-and-license)

## Quick start

Requirements: Windows x64, Go 1.25+ to build from source (released packages include a prebuilt `d2rradar.exe`), and a matching D2R `3.4.95041` client (`FileVersion` `3.4.95041`, `SizeOfImage` `0x279B000`) for live game data.

```bat
go test -mod=readonly ./...
go build -mod=readonly -o d2rradar.exe ./cmd/d2rradar

d2rradar.exe -profile profiles/95041.runtime.json -catalog profiles/95041.catalog.json -listen 127.0.0.1:8765 -character YourCharacter -interval 500ms
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `-profile` | `profiles/95041.runtime.json` | Validated runtime profile JSON. |
| `-catalog` | `profiles/95041.catalog.json` | Reference catalog JSON served by `/api/v1/catalog` (compacted). |
| `-listen` | `127.0.0.1:8765` | Loopback `host:port` only (`127.0.0.1`, `::1`, or `localhost`). Non-loopback binds fail at startup. |
| `-pid` | `0` | Optional explicit D2R process ID (`uint32`); `0` attaches by process name. |
| `-character` | `""` | Optional preferred character name (case-insensitive) for `mainPlayer` selection. |
| `-interval` | `500ms` | Worker snapshot polling interval. |

The daemon starts even when D2R is not running and retries attachment on every poll. `/health` stays HTTP `200` with `status:"degraded"`, `stale:true` and `lastError:"game data unavailable"` when polling fails, and snapshot endpoints return `503 snapshot_unavailable` only until the first snapshot has ever been published (afterwards old data is served with `stale:true`).

```bat
curl http://127.0.0.1:8765/health
curl "http://127.0.0.1:8765/api/v1/snapshot?types=0,1&limit=100&corpses=false"
curl "http://127.0.0.1:8765/api/v1/units?type=1&limit=100"
curl "http://127.0.0.1:8765/api/v1/player/stats"
curl -N http://127.0.0.1:8765/api/v1/events
```

All native API routes support `GET` and `HEAD` only; `Host` must be a loopback host matching the bound listen port. Responses carry `Cache-Control: no-store` and `X-Content-Type-Options: nosniff`, and no CORS headers are emitted (browser cross-origin fetches from other origins are blocked; the same-origin dashboard and local scripts work directly).

## Dashboard and documentation UI

The service serves its embedded, self-contained web dashboard and interactive API documentation page without external assets or network calls:

| URL | Purpose |
| --- | --- |
| `http://127.0.0.1:8765/` | Live read-only dashboard (Russian UI) with embedded `styles.css` / `app.js` static assets. |
| `http://127.0.0.1:8765/docs` | OpenAPI documentation page backed by `/api/v1/openapi.json`. |
| `http://127.0.0.1:8765/api/v1/openapi.json` | Machine-readable OpenAPI 3.0.3 specification (`info.version` `1.2.0`) for code generators and API tools. |

Dashboard features and data flow:

- **Header and telemetry:** build and `fileVersion`, API connectivity, attach state, stale/freshness badge, transport mode (`SSE` vs polling fallback), `inGame`, ping, FPS, graphics mode (`legacyGraphics`), `snapshotId`, capture/last-update timestamps, `lastSuccess`, and a collapsible UI-menu/hover inspector (`client.menus`, `client.hover`).
- **Main character panel:** identity from `mainPlayer` (never guessed from same-name player `units`), vitals (`life`/`maxLife`, mana, stamina), source indicator, and experience/level summary. Supplemental `/api/v1/player`, `/api/v1/player/stats`, and `/api/v1/player/skills` views are polled with caching/backoff (on `404`/`405` the dashboard backs off longer and falls back to the snapshot fields).
- **Attributes, resistances, and parameters:** core attributes, five elemental/magic resistances, useful stats (`defense`, `attackRating`, `chanceToBlock`, speeds, `magicFind`, `gold`, unspent points, etc.), and an expandable full `statValues` table.
- **Active effects:** rendered from `mainPlayer.stateList` (`{id, name}`), falling back to an explicit notice when `stateList` is unavailable. Unnamed state IDs can appear with an empty name.
- **Skills panel:** search by skill name or ID, sort by level or numeric ID, and filter to `level > 0`; capped to a display-safe list size.
- **Monsters nearby:** filters out corpses by default (`isCorpse`), radius filters (15/30/60 units or all) computed by Euclidean distance from `mainPlayer.x/y`, sorting by distance/level/`unitId`, and text search across name, `txtFileNo`, or `unitId`. Monster `name` comes from profile display tables (up to 751 mapped rows); `isMain`/`area` caveats apply to other types.
- **Warnings panel:** shows snapshot `warnings` (deduplicated, bounded to 64 by the reader; the UI displays up to 64) plus a prominent banner when `stale:true` or attach is degraded.
- **Transport and freshness:** prefers `EventSource` on `/api/v1/events` (`event: snapshot`). When SSE is unsupported, disconnected, or no SSE snapshot frame arrived in the last ~4.5 s, it polls `/health` and `/api/v1/snapshot?types=0,1&limit=1024` every ~1.5 s; while SSE is fresh it reconciles via HTTP roughly every 12 s. Older poll responses with a lower `snapshotId` than the current SSE snapshot are ignored. Reconnect backoff grows up to 30 s. Manual **Refresh** button forces an immediate cycle.
- **Security:** strict Content Security Policy (`default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'`), relative asset URLs, and same-origin-only requests — no CORS is needed.

Full UI, SSE, and client details: [docs/CLIENTS.md](docs/CLIENTS.md).

## HTTP API

Native API routes (all also accept `HEAD`):

| Endpoint | ETag / 304 | Gzip | Purpose |
| --- | --- | --- | --- |
| `/health` | No | No | Daemon status, build/file version, attach/stale state, last success, sanitized last error, and worker attach diagnostics (`processId` when attached, `pollsTotal`, `pollFailuresTotal`, `reattachesTotal`, `lastPollDurationMs`). Always HTTP `200` when reachable. |
| `/api/v1/profile` | Weak ETag | No | Sanitized build identity: `schemaVersion`, `kind`, `build`, `fileVersion`, `processName`, `moduleName`, lowercase hex `sizeOfImage`. No base addresses or handles. |
| `/api/v1/catalog` | Weak ETag (same for identity and gzip) | Yes (`Accept-Encoding`) | Full compacted versioned offset/layout/AOB/catalog JSON; sends `Vary: Accept-Encoding`. |
| `/api/v1/snapshot` | Weak ETag | No | Latest stored `client`, `mainPlayer` (or `null`), filtered `units`, `warnings`, capture metadata, and current `stale`. Optional `types`, `limit`, `activeOnly`, `corpses`. |
| `/api/v1/units` | Weak ETag | No | One required `type` (`0..5`), filtered by `activeOnly`/`corpses`, sorted deterministically by `(unitId, x, y, name)` with `count`, `returned`, `limit`, `truncated`, `stale`. |
| `/api/v1/player` | Weak ETag | No | `{snapshotId, capturedAt, stale, mainPlayer}`. `503 snapshot_unavailable` before first snapshot; `404 player_not_found` when `mainPlayer` is `null`. |
| `/api/v1/player/stats` | Weak ETag | No | `{snapshotId, capturedAt, stale, stats, statValues}` for `mainPlayer`; same `503`/`404` rules. |
| `/api/v1/player/skills` | Weak ETag | No | `{snapshotId, capturedAt, stale, skills, skillList}` for `mainPlayer`; same `503`/`404` rules. |
| `/api/v1/events` | No | No | Native Server-Sent Events stream (`text/event-stream`). Immediately emits current snapshot if present (`event: snapshot`, `id: <snapshotId>`, `data: <SnapshotResponse JSON>`), then emits only when `snapshotId` changes, plus `: heartbeat` comments every 15 s. Streams full unfiltered units. Default cap **8 concurrent SSE streams** (excess `GET` returns `429 sse_client_limit`). |
| `/api/v1/openapi.json` | No | No | OpenAPI 3.0.3 document describing routes, queries, headers, status codes, and DTO component schemas. |

Key HTTP semantics (full field-by-field reference in [docs/API.md](docs/API.md)):

- **Filters never read memory:** they run on a freshly allocated slice of the stored snapshot. Order is type match → `activeOnly` → `corpses` → sort (on `/units`) → `limit` (default `256`, range `1..1024`, ASCII digits, single occurrence). `types` accepts a comma-separated list of `0..5`.
- **`activeOnly`:** when `true` (`true`/`false` literals only), it drops type-0/1 records with `x == 0 || y == 0`; type-0 players additionally require `area != 0`. Monsters with valid nonzero coordinates remain active even though their `area` is unresolved (`0`). Types `2,4,5` are unaffected.
- **`corpses`** defaults to `true`; `corpses=false` drops `isCorpse:true` units of every type.
- **ETag and `304`:** weak ETags are `W/"<32 hex>"` (first 16 bytes of SHA-256 of the exact serialized JSON body). Send `If-None-Match` (supports weak comparison, comma-separated lists, and `*`) to receive `304 Not Modified` with an empty body and current `ETag`. Snapshot/player ETags hash the filtered payload including `snapshotId`, `capturedAt`, and `stale`, so key cached ETags by full URL including query string.
- **Catalog gzip:** `/api/v1/catalog` is precompressed at startup. `gzip` or `*` with nonzero `q` returns `Content-Encoding: gzip`; explicit `gzip;q=0` overrides a wildcard. Both variants share one `ETag` and send `Vary: Accept-Encoding`. Other JSON endpoints are identity-only.
- **SSE specifics:** stream polling checks the published store every ~100 ms (independent of worker interval), emits compact `json.Marshal` JSON in `SnapshotResponse` shape (`stale` included), and sends heartbeats even when idle. A staleness change that retains the same `snapshotId` does not emit a new SSE frame; pair SSE with periodic `/health` checks (as the dashboard and examples do). Streams outlive the server-wide 15 s `WriteTimeout` via a bounded per-write deadline (refreshed per write/flush), so a stalled client is disconnected rather than blocking its handler forever. Concurrent SSE streams are capped at **8** by default: exceeding the limit returns HTTP `429` with error code `sse_client_limit` (back off before reconnecting). Server shutdown or client disconnect closes streams cleanly.
- **Errors:** uniform `{"error":{"code","message"}}` envelope (`400` query errors, `403 forbidden_host`, `404 not_found` / `player_not_found`, `405 method_not_allowed` with `Allow: GET, HEAD`, `429 sse_client_limit` on `/api/v1/events` above the concurrent stream limit, `503 snapshot_unavailable`, and `500` `encode_error`/`stream_unsupported` in exceptional server/encoder cases). Error strings never contain local paths, handles, or memory addresses.

## Expanded game data and client fields

Use `mainPlayer` for your own character. Player-category `units` (`unitType:0`) can contain inactive records, same-name duplicates, and shared-stash pseudo-players (state `186`, `Sharedstash`); never pick yourself by scanning `units` for type `0` or by name alone.

Per-unit fields (`Unit`) always include the core identity/coordinates/vitals plus `stats`, `statValues`, `stateMasks`, `stateIds`, `skills`, `skillList`, `stateNames` (`{stateIdString: name}` map for named states), and `stateList` (`[{id, name}]` sorted by ID; `name` is `""` for unnamed IDs `188..191`). Additional optional fields (`omitempty`) include `areaName`, `className`, `modeName`, `itemCode`/`itemName` (type-4 item units; `Unit.name` is `""` for items), and `leftSkill`/`rightSkill` (`{id, name}`, omitted when unbound/unreadable, read for any unit with a skill list pointer).

Player-scoped enrichment fields are attached **only to the `mainPlayer` object** (including `/api/v1/player`'s `mainPlayer`), not to the matching `units[]` entry (even with `isMain:true`) and not to non-main units:

- **Always emitted on an enriched `mainPlayer` (when non-empty/available):**
  - `inventory` and `equippedItems` (arrays of `Item`, omitted when empty): `inventory` includes backpack, cube, belt, personal stash, shared stash, category tabs (`gems_tab`, `materials_tab`, `runes_tab`), and cursor items; `equippedItems` holds main-player equipped gear with `bodyLocation` (snake_case strings such as `head`, `torso`, `left_arm`, `left_ring`, and `left_arm_secondary` — exact 12-value table in [docs/API.md](docs/API.md)). `Item.sockets` nests socketed children in socket-position order. `Item.ownerNpc` is the raw numeric owner field; `Item.owner` is the classification label (`"player"`, `"shared"`, `"vendor"`, `"mercenary"`, or omitted).
  - `quests` (map of 27 named quest slots to `{wordIndex, flags, completed}`, where `completed = (flags & 0xF003) != 0`).
- **Other optional `mainPlayer` fields (all carry `omitempty`, omitted when nil or empty — never emitted as JSON `null` by the Go serializer):**
  - `corpse` (`CorpseInfo` of the first corpse-classified player unit, plus `isHovered`), `mercenary` (`MercenaryInfo` with `hasMerc`, `equipped`, and uniquely matched `unit`), `waypoints` (`mask`, aligned `areaIds` and `names` over 39 waypoint order entries), and `mapSeed` (`uint32` reverse-hash seed verified against `initHash`/`endHash`).
  - `roster` (array of `RosterMember`, main prepended with `isMain:true` and omitted `playerId` when zero; coordinates/area merged from exact case-sensitive player-unit name matches) — omitted when empty.
- **Client-level fields (`client`):**
  - `hotbar` (16 `HotbarSlot` records `{slot, skillId, skillName?, key1, key2}` from the active bank selected by `SkillBindingsSelector` and `Expansion`; empty slots have `skillId:-1` and omit `skillName`), and
  - `keyBindings` (59 named entries: 43 action names plus `skillSlot0..skillSlot15`, each `{key1:[b0,b1], key2:[b0,b1]}` where `[0,0]` means no binding).
  - Both carry `omitempty` and are omitted on read failure, with explanatory strings in `warnings`.
- **Nullable vs omitted:** `client.ping`, `client.fps`, `client.expansion`, `client.legacyGraphics`, snapshot `mainPlayer`, `health.lastSuccess`, and `health.lastError` serialize as explicit JSON `null` when absent. Pointer/slice/map fields with `omitempty` (`leftSkill`, `corpse`, `inventory`, `mapSeed`, `hotbar`, `stackQuantity`, etc.) are **omitted** rather than serialized as `null` (OpenAPI marks pointer schemas both optional and `nullable: true`). Clients should treat missing and `null` defensively for optional fields.
- **Warnings:** partial failures (pointer chains, item data skips, quest/waypoint/roster/mapseed chain failures, ambiguous mercenary matches, roster cycles/bounds) append sanitized strings to `warnings` (deduplicated, up to 64 unique strings). Missing expanded data is reported via omitted fields + `warnings`, never silent zero-fabrication — except native zero-valued summary stats and `[0,0]` keys, which are real zero values.
- **Stat and skill tables:** `stats.ids` names **368** stat IDs and `skills.names` names **429** skill IDs (`0..428`) for build 95041. `statValues` maps the first normalized value per stat ID (six vitals shifted by `raw >> 8` arithmetic shift); `stats` preserves all layers and is authoritative for layer-aware logic. `skills` is keyed by decimal string ID; `skillList` is the same base-skill-preserved entries sorted numerically by `id`.

Complete field tables and native memory layouts: [docs/API.md](docs/API.md) and [docs/STRUCTURES.md](docs/STRUCTURES.md).

## Architecture and safety model

```text
95041.runtime.json ──> generic Reader ──> polling Worker ──> immutable Snapshot Store
                                                             │             │
95041.catalog.json ──> GET /api/v1/catalog (static, compacted)│             │─> atomic.Pointer
                                                             v             v
                                     loopback GET/HEAD JSON API, SSE /events, dashboard /, docs /docs
```

- Process access uses query/read rights (`PROCESS_VM_READ`/query) and exact-size `ReadProcessMemory` calls. Pointer floor `0x10000`, exact lengths, per-list/bucket/node bounds, visited-set cycle detection, and read budgets bound all traversals.
- Runtime attach is fail-closed on module image size: `internal/reader` compares the Toolhelp-reported `SizeOfImage` (`0x279B000`) against profile `sizeOfImage` and rejects mismatches before reading game data (process selection uses `-pid` or profile `processName` `d2r.exe`). `fileVersion` (`"3.4.95041"`) is the required PE `StringFileInfo` token verified offline by `d2rradar-recover` (and reported in `/health` and `/api/v1/profile`); the runtime attach path itself checks `SizeOfImage` via Toolhelp rather than parsing version resources. There is no silent fallback profile or environment RVA override.
- One worker goroutine owns attachment and reads and publishes immutable snapshots through `atomic.Pointer`. A preflight UnitTable read prevents an unreadable stale handle from publishing an empty `stale:false` snapshot. On poll failure the process handle is closed so the next cycle reattaches cleanly.
- `httpapi` imports `service`/`profile` interfaces only — never `internal/reader` or `winmem` — enforced by `architecture_test.go`.
- Public DTOs contain no virtual addresses, pointers, module base addresses, memory dumps, or process handles. `/health` exposes only the numeric target `processId` (omitted when unattached/zero) for attach diagnostics.

## Version profiles and address catalogs

| File | Role |
| --- | --- |
| `profiles/95041.runtime.json` | Compact validated runtime configuration: module identity, globals (with `access` rules), UnitTable, unit/path layouts, `mainFlags`, stat IDs and fixed-point shifts, state words, skill offsets/names, client UI offsets/menus, and `display`, `items`, `quests`, `waypoints`, `roster`, `mapSeed`, `keyBindings`, `hotbar`, `mercenary` sections. |
| `profiles/95041.catalog.json` | Full reference catalog: offsets, AOB formulas, structures, dereference chains, quest slots, keybindings, stat/skill/display metadata summaries, evidence labels, provenance hashes, and deduplicated engine addresses. |
| `profiles/schema.json` | JSON Schema for runtime profiles (`additionalProperties: false` strict validation). |

For a new build with numeric RVA/layout changes only, produce a new runtime profile and pass it with `-profile` (and matching `-catalog`) without recompiling. `build`, `fileVersion`, `sizeOfImage`, globals, layouts, stat IDs, and skill names must all be verified for that build. `engineAddressCatalog` holds **123 unique canonical RVAs** (31 globals, 79 function anchors, 13 site anchors) plus **118 JSON Pointer aliases**; function/site anchors are offline documentation only and are never called by the runtime.

## Offline profile recovery

`d2rradar-recover` is a separate **offline, read-only** CLI that scans an unpacked PE32+ `D2R.exe` **file on disk** (never a live process) for catalog AOB signatures and engine locators, verifies `FileVersion` and `SizeOfImage` against a base runtime profile first (fail closed, exit `1` with report and no candidate on mismatch), and writes a candidate runtime profile and a detailed machine-readable report. It never overwrites its inputs, never copies catalog RVAs for failed/ambiguous scans, never picks the first of multiple hits, and marks every candidate global with `"not_semantic_or_live_verified"` provenance (`semanticVerified: false`).

```bat
go build -mod=readonly -o d2rradar-recover.exe ./cmd/d2rradar-recover
d2rradar-recover.exe -exe "unpacked/D2R.exe" -profile "profiles/95041.runtime.json" -catalog "profiles/95041.catalog.json" -out "candidate.runtime.json" -report "candidate.report.json"
```

Exit codes: `0` all previously available runtime globals uniquely resolved and candidate passes strict validation; `1` usage/PE/JSON error, existing output without `-force`, input/output path collision, or identity mismatch; `2` scan completed but one or more globals unresolved/incomplete (candidate written for manual diffing only).

Full flag table, AOB formula grammars, locator rules, candidate output rules, and report schema: **[docs/RECOVERY.md](docs/RECOVERY.md)**.

## Release packages, scripts, and live harness

**Deterministic Windows release packaging** (`scripts/package-release.ps1`, Windows PowerShell 5.1+ or PowerShell 7+):

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/package-release.ps1 -Version 0.1.0
```

Produces `dist/d2rradar_<version>_windows_amd64/` and a byte-reproducible `.zip` (fixed `1980-01-01` entry timestamps, ordinal-sorted entries, `CGO_ENABLED=0`, `-trimpath`, `-buildvcs=false`, stripped build ID) plus `.zip.sha256`. Package root contains `d2rradar.exe`, `profiles/` (works with default flags immediately), mirrored `runtime/`, `catalog/`, `schema/` directories, `docs/*.md`, `scripts/README.md`, `LICENSE`, `version.json` (`name`, `version`, `commit`, `goos`, `goarch`, `goVersion`, `profileBuild`, profile paths, `checksumsFile`), and sorted lowercase `SHA256SUMS`. Note: `d2rradar-recover.exe` is not inside the release zip; build it from source as shown above. Inside an unpacked zip, links from `docs/*.md` to sibling docs and to `../profiles/...`, `../scripts/README.md`, or `../LICENSE` resolve locally.

**Live acceptance harness** (`scripts/live-acceptance.ps1` and `live_acceptance_test.go`) is strictly opt-in, read-only, and never terminates the target D2R process (it terminates only its own spawned `d2rradar` child PID):

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/live-acceptance.ps1 -ConfirmLive -ProcessId <explicit-pid> -Character <exact-character-name> -DryRun
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/live-acceptance.ps1 -ConfirmLive -ProcessId <explicit-pid> -Character <exact-character-name> -Binary <path-to-d2rradar.exe>
```

Requires `-ConfirmLive` (or `D2RRADAR_LIVE_ACCEPTANCE=1`), explicit nonzero `-ProcessId`, and `-Character` (default temporary listener `127.0.0.1:18765`). The Go test equivalent skips unless both `D2RRADAR_LIVE_PID` and `D2RRADAR_LIVE_CHARACTER` are set.

**Offline AOB validator** (`scripts/aobcheck`) validates catalog `patternHex` strings and optionally scans a disk file read-only (`go run -mod=readonly ./scripts/aobcheck`). Script details and fuzz commands: [scripts/README.md](scripts/README.md).

## API client examples

Three zero-third-party-dependency, loopback-only clients live in `examples/`:

| Language | Path / minimum version | Tests |
| --- | --- | --- |
| Python | `examples/python/client.py` (Python 3.10+) | `python examples/python/test_client.py` |
| JavaScript (ESM) | `examples/javascript/client.mjs` (Node.js 18+) | `node --test examples/javascript/client.test.mjs` |
| Go | `examples/go/main.go` (Go 1.25) | `go test -mod=readonly ./examples/go/...` |

```bat
REM Snapshot, mainPlayer view, and native SSE consumption (/api/v1/events is the default)
python examples/python/client.py --mode snapshot --types 0,1 --limit 200
python examples/python/client.py --mode player --max-wait 30 --fail-on-stale
python examples/python/client.py --mode sse --count 5

REM JavaScript (use single flags --base-url, --mode, --sse-url, --synthetic-sse, --count, etc.)
node examples/javascript/client.mjs --mode snapshot
node examples/javascript/client.mjs --mode sse --count 5

REM Go (single-dash flags)
go run -mod=readonly ./examples/go -mode snapshot -types 0,1 -limit 200
go run -mod=readonly ./examples/go -mode sse -count 5
```

- All three extract `mainPlayer` from snapshot responses without ever guessing from `units` (`main_player_from_snapshot`, `mainPlayerFromSnapshot`, `SnapshotResponse.Player()`). `--mode player` prints `{stale, mainPlayer}` sourced from `/api/v1/snapshot`; for the enriched `/api/v1/player` JSON endpoint call it directly.
- `503 snapshot_unavailable` raises typed errors (`SnapshotUnavailable`, `SnapshotUnavailableError`, `*UnavailableError`) and exits `2`; `--fail-on-stale` on a `stale:true` snapshot exits `3` (otherwise stale data is returned intact with a stderr warning and exit `0`). `--max-wait` (`-max-wait` in Go) polls until a fresh non-stale snapshot arrives. Other errors exit `1`.
- The examples consume **native SSE from `<base-url>/api/v1/events` by default** in `--mode sse`; `--sse-url` / `-sse-url` is only an optional loopback URL override. Polling-synthesized SSE (`event: snapshot`, `event: stale`, `event: unavailable`) is an opt-in testing utility enabled only with `--synthetic-sse` (Go `-synthetic-sse`). Native SSE can return `429 sse_client_limit` when more than 8 concurrent streams are open — back off and retry (the examples' bounded reconnect retries HTTP `429`). For browser or custom clients (including `EventSource`, conditional ETag requests, and curl), see [docs/CLIENTS.md](docs/CLIENTS.md).

## Documentation map

| Document | What it covers |
| --- | --- |
| [docs/API.md](docs/API.md) | Complete field-by-field HTTP reference: all native routes and UI/spec mounts, filters, weak ETags/`304`, catalog gzip, SSE framing and timing, health diagnostics, expanded `Unit`/`Client` fields and every nested DTO, nullable vs omitted rules, warnings, and error codes. |
| [docs/CLIENTS.md](docs/CLIENTS.md) | Dashboard usage and behavior, `/docs` OpenAPI page, browser `EventSource` and `fetch` patterns, curl recipes, Python/JavaScript/Go example APIs and CLI flags, and SSE/polling reconciliation guidance. |
| [docs/STRUCTURES.md](docs/STRUCTURES.md) | Native memory structures and pointer chains vs runtime-reader consumption: UnitTable, UnitData, item data/ownership/location/socket/body-slot rules, paths and map seed reverse hash, StatListEx, fixed point, states, skills and left/right bindings, quests, waypoints, roster, mercenary/corpse rules, keybindings and hotbar bank selection. |
| [docs/OFFSETS_95041.md](docs/OFFSETS_95041.md) | Build identity, RVA conventions, section layout, evidence classes, core `offsetFields` and `hardcodedGlobals`, 15 AOB signatures, menu indices, code anchors, `engineAddressCatalog` deduplication, and known build-95041 traps. |
| [docs/SOURCES.md](docs/SOURCES.md) | Provenance hashes, verification dates, evidence taxonomy, explicit separation of offline/static proof, synthetic test proof, and live-observed data, plus publication boundary. |
| [docs/RECOVERY.md](docs/RECOVERY.md) | `d2rradar-recover` offline CLI full manual: flags, exit codes, PE identity validation, AOB grammars, locator formulas, output safety and report format. |
| [PLAN.md](PLAN.md) | Architecture, package boundaries, dependency rules, delivery milestones and their verification state, and test model. |
| [CHANGELOG.md](CHANGELOG.md) | Release and feature history, including the integrated API, reader surfaces, dashboard, packaging, recovery tool, and evidence notes. |
| [`profiles/schema.json`](profiles/schema.json) | JSON Schema for external runtime profiles. |
| [`scripts/README.md`](scripts/README.md) | Release packaging, live acceptance harness, offline `aobcheck`, and fuzz target commands. |
| [`examples/README.md`](examples/README.md) | Per-example client flags, native-default and opt-in synthetic SSE modes, and exit codes. |

Start with this README for orientation; use [docs/API.md](docs/API.md) and `/docs` when integrating HTTP clients and [docs/STRUCTURES.md](docs/STRUCTURES.md) when interpreting memory layouts.

## Development and verification

```bat
go vet -mod=readonly ./...
go test -mod=readonly -count=1 ./...
go build -mod=readonly -o d2rradar.exe ./cmd/d2rradar
```

Tests cover strict profile validation (unknown fields rejected), hex parsing, exact/partial reads, unit/stat/skill decoding and bounds, expanded item/quest/waypoint/roster/mercenary/mapSeed/keybinding/hotbar decoders in synthetic arenas, cycle and limit guards, main-player selection, worker lifecycle/stale/diagnostic counters, every HTTP route and status/error/filter, ETag/`304`/gzip negotiation, SSE delivery/heartbeat/shutdown behavior, architecture import rules, catalog alias/RVA uniqueness, OpenAPI-to-Go DTO contract reflection coverage, embedded dashboard logic (`node --test web/app.test.js` when Node is available), example client tests, and script packaging determinism/safety tests.

CI (`.github/workflows/ci.yml`, Windows) runs blocking `gofmt`, `go vet -mod=readonly ./...`, `go test -mod=readonly -count=1 ./...`, and `go build -mod=readonly` gates; a blocking `staticcheck` (`2025.1.1`, `-checks=inherit,-ST1005`) job; advisory (`continue-on-error: true`) `govulncheck@v1.1.4` and `go test -race` jobs (the race job uses `CGO_ENABLED=1` and skips with a warning when a MinGW-compatible `gcc` is absent); plus offline AOB fuzz smoke tests, Python/JS example tests, and packaging/live-harness safety tests. Native Go fuzz targets are available for AOB parsing, profile JSON parsing, `ParseHex`, stat/state decoding, and synthetic-arena `Snapshot` traversal (commands in [scripts/README.md](scripts/README.md)).

## Safety and license

Read-only does **not** mean risk-free. External memory reading may violate game terms of service and may trigger account enforcement. Use at your own risk; no claim is made that this tool is permitted or undetectable. D2R and Diablo II are trademarks of their respective owners; this project is independent and unaffiliated.

- Evidence classes, artifact hashes, and verification boundaries: [docs/SOURCES.md](docs/SOURCES.md).
- Project license: [MIT](LICENSE).
