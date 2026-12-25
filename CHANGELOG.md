# Changelog

All notable changes to this project are documented in this file.

## [Unreleased]

## [1.2.0] — 2026-12-25

### Added — robust process identity and simultaneous multi-process readers

- Auto-discovery now reads exact `SizeOfImage` and `StringFileInfo FileVersion` through read-only Win32 APIs, with bounded UTF-16 decoding and live regression coverage for both supported clients.
- One identity pass discovers all D2R processes. `MultiReader` polls every matching PID once per cycle, creates/closes readers on process and identity changes, and publishes all sessions simultaneously.
- Primary selection prefers the exact `-character` name, then a present main player, then in-game state, with lobby snapshots retained only as fallback. `/health.processId` reports the actual primary PID.
- Added safe health error codes: `process_not_found`, `unsupported_version`, `module_identity_mismatch`, `core_read_failed`, and `no_main_player`.
- Confirmed quest/waypoint globals are nullable, dynamically reallocated engine structures; transient warnings are preserved as diagnostics rather than treated as offset failures.
- Expanded opt-in live acceptance with multi-PID, version-switch, lobby/game, error-code, and sessions scenarios plus manual edge-case checklists.

- Made Windows race-detector CI blocking with an explicit MinGW gcc toolchain instead of silently skipping when gcc is unavailable.

### Added — multi-session HTTP and dashboard surface

- `reader.SessionSnapshot` (`{processId, build, fileVersion, primary, snapshot}`) and optional `service.Worker.Sessions()` forwarding to snapshotters implementing `Sessions() []reader.SessionSnapshot` (`nil` otherwise).
- `service.Status.lastErrorCode` (`omitempty`), surfaced on `/health` when non-empty: uses an error's safe `ErrorCode() string` on poll failure (fallback `core_read_failed`), clears on healthy success, and sets `no_main_player` on a fresh (`attached:true`, `stale:false`) snapshot with `mainPlayer:null`. `LastError` remains generic.
- `GET`/`HEAD /api/v1/sessions` returning `{sessions, stale}` with weak ETag / `304` support, or `503 sessions_unavailable` before any sessions exist or when the store lacks `Sessions()` support; documented in OpenAPI (`SessionsResponse`, `SessionSnapshot`, `Snapshot` schemas) and `docs/API.md`.
- Embedded dashboard Sessions panel polling `/api/v1/sessions` and rendering build, PID, primary badge, character (or lobby), area, life/maxLife, and per-session warning count via `textContent` only; `503` clears displayed session rows while primary dashboard views are unchanged.

## [1.1.1] — 2026-12-25

### Changed — complete Battle.net address catalog

- Unpacked Battle.net 3.4.95032 with the independently validated 16 KiB Eidolon pad at loader file offset `0x2206E40`. All 5,595 text pages were recovered; all 2,879 live-readable pages match byte-for-byte.
- Completed the 3.4.95032 catalog to **123 canonical engine RVAs, 118 aliases, and 15 runtime AOB signatures**. Added instruction-aware masked RIP/rel32 and targeted string/xref proofs instead of omitting cold-page records or assuming a uniform section delta.
- Renamed the Steam reference document to `docs/OFFSETS_3.4.95041.md` for consistent full-version naming.

## [1.1.0] — 2026-12-25

### Added — automatic Steam and Battle.net version selection

- Added independent runtime/catalog profiles for **Steam 3.4.95041** (`SizeOfImage` `0x279B000`) and **Battle.net 3.4.95032** (`SizeOfImage` `0x279C000`).
- Normal startup now discovers `profiles/*.runtime.json` and matching catalogs. `MultiReader` selects the profile through validated process attachment and retries other versions after process/version changes; `-profile` + `-catalog` remain an explicit single-profile override.
- `/health`, `/api/v1/profile`, `/api/v1/catalog`, and the dashboard follow the active snapshot build. Profile/catalog JSON, gzip, and ETags are precomputed independently per version.
- Battle.net runtime globals were verified through live read-only snapshots and targeted AOB resolution. Its catalog omits unresolved/cold-page-only addresses instead of applying a blanket data-section delta.
- Release packages include both profile pairs and start in automatic-detection mode without version flags.
- Windows executables embed an original multi-size radar icon and product/version metadata through reproducible `go generate` resources.

## [1.0.0] — 2026-12-25

### Added — expanded reader game data and display metadata

- **Embedded DTO extensions (`UnitData`, `ClientData`):**
  - `Unit` now embeds optional and always-present display fields without breaking existing JSON tags: `areaName`, `className`, `modeName`, `stateNames` (map keyed by decimal state ID string for named states) and `stateList` (`{id, name}` array sorted by ID; unnamed IDs `188..191` carry `name:""` and are omitted from `stateNames`).
  - Type-specific metadata: `itemCode`/`itemName` on type-4 item units (`Unit.name` stays `""` for items), `name` on type-1 monsters and type-2 objects resolved from profile display tables (751 monster rows, 587 object rows), and `leftSkill`/`rightSkill` (`SkillRef {id, name}`) resolved through the skill list's bound-skill pointers for any unit with a skill list.
  - Player-scoped enrichment attached to the `mainPlayer` object (and exposed through `/api/v1/player`): `inventory`, `equippedItems` (`Item` DTOs with quality, flags, raw `ownerNpc`, `itemLoc`, `location`, `owner`, `page`, snake_case `bodyLocation`, category-tab `stackQuantity`, and position-ordered `sockets`), `corpse` (`CorpseInfo` with hover state and states), `mercenary` (`MercenaryInfo` with `hasMerc` byte, mercenary equipment and uniquely matched `unit`), `quests` (27 configured slots with `flags` and completion bit-mask `0xF003`), `waypoints` (`mask`, aligned `areaIds`/`names` over the 39-entry waypoint order), `roster` (`RosterMember` list with main prepended and exact-name coordinate merging), and `mapSeed` (`uint32` reverse-hash seed checked against `initHash` and `endHash`).
  - Client-level enrichment on every capture: `hotbar` (16 active-bank slots selected via `SkillBindingsSelector` and `Expansion`, empty native `0xFFFFFFFF` reported as `skillId:-1`) and `keyBindings` (59 keys: 43 named action IDs plus `skillSlot0..15`, decoded from the active `138 × 0x0A` action record layout with first-binding-per-type semantics).
- **Reader configuration and bounds:** versioned profile sections (`display`, `items`, `quests`, `waypoints`, `roster`, `mapSeed`, `keyBindings`, `hotbar`, `mercenary`) with strict validation; bounded list scans, pointer-floor guards, and deduplicated per-snapshot warnings capped at 64 strings.

### Added — HTTP API v1.2 features, native SSE, player endpoints, and health diagnostics

- **Player endpoints:** `/api/v1/player`, `/api/v1/player/stats`, `/api/v1/player/skills` returning `{snapshotId, capturedAt, stale, ...}` with `503 snapshot_unavailable` before any snapshot and `404 player_not_found` when `mainPlayer` is absent.
- **Response filtering:** `activeOnly` (`true`/`false`, default `false`) and `corpses` (`true`/`false`, default `true`) on `/api/v1/snapshot` and `/api/v1/units` alongside `types`/`type` and `limit` (`1..1024`, default `256`). Filtering runs on fresh slices in type → `activeOnly` → `corpses` order before sorting/limit; stored snapshots are never mutated. `activeOnly` checks `x == 0 || y == 0` for types `0` and `1`; players additionally require `area != 0`, while monsters with valid coordinates remain active when area is unresolved. New `400` codes: `invalid_active_only`, `invalid_corpses`.
- **Weak ETags and conditional `304`:** `ETag: W/"<32 hex>"` on `/api/v1/profile`, `/api/v1/catalog`, `/api/v1/snapshot`, `/api/v1/units`, and all `/api/v1/player*` endpoints; weak `If-None-Match` comparison (including `*` and comma-separated lists) returns `304 Not Modified` with an empty body and current `ETag`. `/health` and `/api/v1/openapi.json` remain unconditional JSON responses.
- **Precompressed catalog gzip:** `/api/v1/catalog` serves precompressed gzip when `Accept-Encoding` permits `gzip` (explicit `gzip;q=0` wins over `*`), always sets `Vary: Accept-Encoding`, uses the same `ETag` for identity and gzip representations, and omits `Content-Encoding` on `304`.
- **Native Server-Sent Events:** `GET /api/v1/events` streams `text/event-stream` directly from published worker snapshots with `X-Accel-Buffering: no`, an immediate `event: snapshot` frame (with `id: <snapshotId>` and `data: <compact SnapshotResponse JSON>`) if a snapshot exists, subsequent frames whenever `snapshotId` changes (store checked every 100 ms by default), `: heartbeat` comments every 15 s, and clean termination on client disconnect or server shutdown (`Server.Shutdown` registered with the HTTP server). Earlier milestone notes claiming polling-only/no-SSE behavior are superseded by this native endpoint. Concurrent SSE streams are limited to **8** by default — excess `GET` requests receive `429` with error code `sse_client_limit` — and each write/flush uses a bounded per-write deadline so streams outlive the server-wide `WriteTimeout` while stalled clients are disconnected cleanly.
- **Health attach diagnostics:** `/health` exposes worker counters alongside `status`/`attached`/`stale` — `pollsTotal`, `pollFailuresTotal`, `reattachesTotal`, `lastPollDurationMs` (always present) and `processId` (omitted when `0`/unattached). Process enumeration (`FindPIDs`) and safe close-and-reattach semantics are covered by dedicated tests asserting no handles, module bases, or raw error strings leak into status JSON.
- **OpenAPI updates:** `info.version` updated to `1.2.0`; OpenAPI documents the new paths, `GET`/`HEAD` pairs, filter parameters, `If-None-Match`/`Accept-Encoding` headers, `304` responses, SSE stream, expanded `Health` diagnostics, embedded `Unit`/`Client` fields, and component schemas for `Item`, `StateInfo`, `SkillRef`, `CorpseInfo`, `MercenaryInfo`, `MercUnitInfo`, `QuestState`, `WaypointData`, `RosterMember`, `KeyBinding`, and `HotbarSlot`.

### Added — embedded dashboard and documentation UI

- **Embedded static dashboard (`web/`):** self-contained `index.html`, `styles.css`, and `app.js` embedded with `go:embed` (`web.Assets` and `web.Handler()` for mounting at `/`). Dashboard surfaces build/attach/stale/transport badges, ping/FPS/graphics/menu/hover telemetry, `mainPlayer` card and source, `statValues` summary and full-stat table, `stateList` effects, filterable/sortable skills, nearby monsters (client-side corpse/radius/sort/text filters over `types=0,1` snapshots), and bounded warnings.
- **Transport resilience:** browser `EventSource` on `/api/v1/events` with automatic reconnect backoff (up to 30 s), polling fallback every 1.5 s when SSE is absent or stale (>4.5 s since last SSE frame), periodic snapshot reconciliation (~12 s) while SSE is fresh, out-of-order `snapshotId` guard, and graceful handling of `503` and `stale:true`. Supplemental `/api/v1/player*` fetches back off on errors and on `404`/`405` (`60 s`).
- **Strict browser security:** same-origin-only `fetch`/`EventSource`, relative asset URLs, and a restrictive Content Security Policy (`default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'`). OpenAPI documentation UI is mounted at `/docs` (spec at `/api/v1/openapi.json`).

### Added — release and quality infrastructure

- **Windows CI** (`.github/workflows/ci.yml`):
  - Blocking gates: `gofmt` cleanliness, `go vet -mod=readonly ./...`, `go test -mod=readonly -count=1 ./...` (including Go client example tests and live opt-in skip check), and `go build -mod=readonly`.
  - Staticcheck `2025.1.1` job (`-checks=inherit,-ST1005`); `ST1005` is excluded for two pre-existing capitalized production error strings.
  - Advisory (`continue-on-error: true`) `govulncheck@v1.1.4` job (local Go toolchain patch-level standard-library advisories would otherwise keep CI permanently red).
  - Advisory Windows `go test -race` job with `CGO_ENABLED=1` when a MinGW-compatible `gcc` is present (logs a warning and skips cleanly otherwise).
  - Profile parser fuzz smoke step, Python/JS example test runs, and end-to-end packaging/live-harness safety tests.
- **Windows release packaging** (`scripts/package-release.ps1`): deterministic `d2rradar.exe` plus `runtime/`, `catalog/`, `schema/`, `profiles/` (default-flag ready), `docs/`, `scripts/README.md`, `LICENSE`, `version.json`, and sorted lowercase SHA-256 `SHA256SUMS`, archived as a byte-reproducible `.zip` (fixed `1980-01-01` timestamps, ordinal-sorted names, `CGO_ENABLED=0`, `-trimpath`, `-buildvcs=false`, empty build ID) with `.zip.sha256` sidecar.
- **API client examples** (`examples/python`, `examples/javascript`, `examples/go`): stdlib-only, loopback-only clients covering snapshot queries, `mainPlayer` selection (never guessing from player-category `units`), `stale:true` preservation, typed `503 snapshot_unavailable` handling, retry-until-fresh helpers, and SSE wire-format parsers. `--mode sse` consumes **native SSE at `<base-url>/api/v1/events` by default** (with `--sse-url` / `-sse-url` as an optional loopback override, bounded reconnect on network EOF and HTTP `429`/`5xx`, and `--fail-on-stale` support); polling-synthesized SSE framing (`snapshot`/`stale`/`unavailable` events) is available only via the explicit opt-in `--synthetic-sse` / `-synthetic-sse` testing flag or synthetic helper functions. Clients emit no CORS-dependent calls and run from Python, Node.js, or Go.
- **Opt-in live acceptance** (`scripts/live-acceptance.ps1` and `live_acceptance_test.go`): require explicit PID and character plus `-ConfirmLive` (or `D2RRADAR_LIVE_ACCEPTANCE=1`) / env opt-in, support `-DryRun`, use read-only HTTP GETs / memory reads, and terminate only their own spawned `d2rradar` child PID — never the game process.
- **Fuzz tests:**
  - Runtime profile JSON strict parse/validation and `ParseHex` fuzz targets.
  - Stat/state decoding and list-bound fuzz targets, plus synthetic-arena `Snapshot` traversal fuzzing covering pointer chains, cycles, stats, states, and skills (with a non-fuzz seed-traversal assertion proving the seed arena reaches deep traversal).

### Evidence status of this release

- **Offline/static and synthetic:** all profile offsets, 15 AOB patterns and RIP targets (re-verified 2026-12-25 against hashed unpacked artifacts), expanded decoders, HTTP filters/ETags/gzip/SSE, dashboard logic, and packaging behavior are covered by automated tests.
- **Live-observed on 3.4.95041:** earlier core unit/stat/skill/menu/health checks, and integrated live in-game acceptance of the current reader covering `/player*` endpoints, `stats`/`skills`, ETag/`304`, gzip, native SSE, area/class/mode names, inventory/equipment, mercenary normal path, 27 quests, waypoint mask, single-player roster, internally hash-verified `mapSeed`, left/right skills, hotbar, keybindings, dashboard, and `/docs`. Corpse/death scenarios, live socket linking, shared-stash page edge cases, multiplayer roster entries, and an independent external seed display comparison remain static + synthetic boundaries (see [docs/SOURCES.md](docs/SOURCES.md)).
