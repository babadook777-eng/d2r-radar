# d2rradar architecture and delivery plan

## Goal and scope

`d2rradar` is a standalone Windows x64 / Go project: an **external, read-only** memory reader for Diablo II: Resurrected build **3.4.95041** (`FileVersion` `3.4.95041`, `SizeOfImage` `0x279B000`) and a local loopback HTTP/JSON/SSE service with an embedded browser dashboard and offline profile-recovery CLI.

Version-specific addresses, access rules, structure offsets, display tables, and provenance metadata live in versioned JSON files under `profiles/`, not as build-specific constants in reader Go code. Code changes are required only when native encoding or pointer semantics themselves change, not for pure numeric RVA/layout shifts on a matching reader grammar.

## Safety and publication boundaries

- Process access is limited to query/read rights and exact-size `ReadProcessMemory`. No memory writes, patching, injection, hooks, function calls, synthetic input, game creation/join automation, or process termination of the game.
- HTTP binds only to loopback (`127.0.0.1`, `::1`, or `localhost`); non-loopback `-listen` addresses fail at startup. Every request must pass a loopback `Host` allowlist matching the bound port (anti-DNS-rebinding).
- API is read-only: `GET` and `HEAD` only. There are no write, patch, command, or process-control routes. `OPTIONS` and other methods receive `405`.
- All pointer and string traversals enforce a `0x10000` pointer floor, exact read lengths, list/bucket/node/count bounds, cycle detection (visited sets), and context cancellation.
- Public DTOs and errors never expose virtual addresses, module bases, raw pointers, memory dumps, OS handles, local filesystem paths, or raw OS error strings. `/health` exposes only sanitized fixed `lastError` text and an optional numeric `processId`.
- Module identity is verified fail-closed: live attach checks module `SizeOfImage` (`0x279B000`) from Toolhelp (plus process name/PID selection); the offline recovery tool checks both the PE `FileVersion` string token and `SizeOfImage` on disk before applying results. No silent fallback to another build and no environment-variable RVA overrides.
- Repository hygiene: no binaries, unpacked images, memory/process dumps, game/CASC assets, personal save/config files, credentials, or local machine directory paths in tracked docs or profiles. Offline verification artifacts are identified only by hash labels and SHA-256 values.

## Architecture and package boundaries

Allowed dependency boundaries (enforced by `architecture_test.go` against real `go list` imports):

- All non-stdlib dependencies must be `golang.org/x/sys` only (`net/http`, `embed`, etc. are standard library).
- `internal/httpapi` never directly imports `internal/reader` or `internal/winmem`: it reads immutable snapshots through `service.Store` (`Status()` and `Snapshot()`).
- `internal/winmem` and `internal/profile` have no transitive dependency on `net/http`, `httpapi`, `service`, `reader`, or `game` packages.
- `web` (package `web`) embeds only static files (`index.html`, `styles.css`, `app.js`) via `go:embed` and exposes `web.Assets` / `web.Handler()` so the HTTP host can mount the dashboard at `/` and `/docs` (or serve OpenAPI docs) without touching game-server integration code.

### Single-owner worker model

One `service.Worker` goroutine owns the reader instance and polls immediately at startup and then on a ticker (`-interval`, default `500ms`, non-positive falls back to `500ms`). Each successful poll produces a `reader.Snapshot` published atomically (`atomic.Pointer[reader.Snapshot]`). Published snapshots are immutable.

- The reader always walks type-0 players first to select `mainPlayer` (configured `-character` case-insensitive name match with `unitId != 0` first; otherwise native inventory flags `legacyValue == 3` or `mask 0x2` on `flag30`/`flag70` with `unitId != 0` and non-null `inventoryPtr`). Default worker capture types are `0, 1, 2, 4, 5` (missile type `3` is unused in the 95041 profile) with a total stored unit cap of `1024`.
- `client.inGame` is true iff `mainPlayer` is ready (`unitType == 0`, `unitId != 0`, `x > 0`, `y > 0`, `area != 0`). Player-scoped enrichment (inventory/equipment, corpse, mercenary, quests, waypoints, roster, map seed) runs whenever `mainPlayer != nil` and is attached to the `mainPlayer` copy; per-unit display/state/bound-skill metadata is attached to every unit.
- Keybindings and hotbar are read on every capture into `client.keyBindings` and `client.hotbar`. Warnings are deduplicated and capped at 64 unique non-empty strings per snapshot.
- Before publishing, the reader validates a core UnitTable read preflight. On any poll failure, the worker closes the underlying snapshotter handle (forcing clean re-attachment next cycle), marks `attached=false, stale=true`, preserves the last published snapshot and `lastSuccess`, and stores a generic internal last-error string.
- `Status` tracks `processId` (zero/unset when unattached), `pollsTotal`, `pollFailuresTotal`, `reattachesTotal` (successful reattach after detach or PID change, excluding initial attach), and `lastPollDurationMs`.

## Package and file map

- `cmd/d2rradar/main.go` — flags (`-profile`, `-catalog`, `-listen`, `-pid`, `-character`, `-interval`), profile/catalog load, worker lifecycle, graceful shutdown (5 s HTTP shutdown timeout after closing SSE streams).
- `cmd/d2rradar-recover/main.go` — offline profile recovery CLI flags, path-collision checks, exit codes `0`/`1`/`2`.
- `internal/profile/` — runtime `Profile` types, strict JSON decoding (`DisallowUnknownFields`), hex address parsing, section configs (`sections.go`) and validators (`validate_sections.go`), catalog schema validation; `profiles/schema.json` is the external JSON Schema.
- `internal/winmem/` — Windows process enumeration (`FindPIDs`), explicit/name attach with read/query rights, Toolhelp module base and `SizeOfImage` discovery, exact and bounded string/pointer reads (`FileVersion` comparison lives in the reader `SizeOfImage` gate and offline `internal/recovery` PE version-resource parser).
- `internal/reader/` — `types.go` core DTOs, `game_data.go` embedded `UnitData`/`ClientData` structs and display metadata helpers, `world_data.go` item classification/sockets, quests, waypoints, roster, map seed, keybindings, hotbar, mercenary decoders, `units.go` UnitTable traversal and unit parsing, `stats.go` StatListEx/stats/states/skills/vitals decoding, `reader.go` lifecycle and snapshot assembly.
- `internal/service/` — polling worker, immutable store, attach/re-attach diagnostics and sanitized status.
- `internal/httpapi/` — loopback server (`server.go`), REST handlers and player views (`handlers.go`), native SSE stream (`events.go`), OpenAPI 3.0.3 document (`openapi.go`) and component schemas (`schemas.go`).
- `internal/recovery/` — offline PE32+ parser, bounded section scanner, AOB pattern parser with nibble wildcards, RIP-relative/direct-u32 formula parser, `engineAddressCatalog` locator resolver and RFC 6901 alias mirror, candidate profile builder and report writer.
- `web/` — embedded static dashboard (`index.html`, `styles.css`, `app.js`, `web.go`), plain-JavaScript logic unit-tested under Node (`app.test.js`).
- `profiles/` — `95041.runtime.json` (runtime reader config), `95041.catalog.json` (full reference/evidence catalog), `schema.json` (JSON Schema).
- `scripts/` — `package-release.ps1` (deterministic Windows zip + SHA-256 manifests), `live-acceptance.ps1` (opt-in read-only live harness), `aobcheck/` (offline AOB parser/validator and fuzz target), `tests/test_scripts.py` (end-to-end packaging and harness safety tests).
- `examples/` — stdlib-only Python, JavaScript (ESM), and Go clients with CLI entry points and tests.
- `docs/` — `API.md`, `STRUCTURES.md`, `OFFSETS_95041.md`, `SOURCES.md`, `RECOVERY.md`, `CLIENTS.md`.

## HTTP API v1 surface

All native routes support `GET` and `HEAD`, enforce loopback Host/port and `Cache-Control: no-store` + `X-Content-Type-Options: nosniff`, and never emit CORS headers.

- `GET /health` — status (`ok` iff `attached && !stale`, else `degraded`, always HTTP `200` when reachable), build/fileVersion, attach/stale flags, `lastSuccess`, fixed `lastError` (`null` or `"game data unavailable"`), optional `serviceVersion`, and diagnostics (`processId` omitted when zero, `pollsTotal`, `pollFailuresTotal`, `reattachesTotal`, `lastPollDurationMs`).
- `GET /api/v1/profile` — sanitized build identity; precomputed weak ETag and `If-None-Match` `304`.
- `GET /api/v1/catalog` — compacted catalog JSON; precomputed weak ETag shared between identity and gzip variants, `Vary: Accept-Encoding`, precompressed gzip honoring `Accept-Encoding` quality values.
- `GET /api/v1/snapshot` — `snapshotId`, `capturedAt`, `build`, `client`, `mainPlayer`, filtered `units`, `warnings`, `stale`; queries `types`, `limit` (`1..1024`, default `256`), `activeOnly` (default `false`), `corpses` (default `true`); per-response weak ETag.
- `GET /api/v1/units` — required `type` (`0..5`), `limit`, `activeOnly`, `corpses`; deterministic `(unitId, x, y, name)` sort, `count`/`returned`/`limit`/`truncated`/`stale`; weak ETag.
- `GET /api/v1/player`, `/api/v1/player/stats`, `/api/v1/player/skills` — focused main-player views with `snapshotId`/`capturedAt`/`stale`; `503 snapshot_unavailable` before any snapshot, `404 player_not_found` when `mainPlayer` is `null`; weak ETags.
- `GET /api/v1/events` — native SSE stream (`event: snapshot`, `id: <snapshotId>`, `data: <SnapshotResponse JSON>`), store poll tick default `100ms`, comment heartbeat `: heartbeat` default `15s`, full unfiltered `units`, default cap of **8 concurrent SSE streams** (excess streaming requests → `429 sse_client_limit` in the standard error envelope), bounded per-write deadline so streams outlive the server `WriteTimeout` without letting stalled clients hang handlers, and clean disconnect/shutdown handling (`Server.Shutdown` closes active streams before `http.Server.Shutdown` completes).
- `GET /api/v1/openapi.json` — OpenAPI 3.0.3 (`info.version` `1.2.0`) with `components.schemas` and `$ref`s covering all DTOs and nested types, `If-None-Match`, `Accept-Encoding`, and ETag response headers.
- Non-API web mounts (host integration): dashboard at `/` with its relative static assets, and OpenAPI documentation page at `/docs`.

## Version profile layout

`95041.runtime.json` (`kind: "d2rradar.runtimeProfile"`, `schemaVersion: 1`) contains: module identity (`build`, `fileVersion`, `processName`, `moduleName`, `sizeOfImage`), `globals` (`rva`, `access` = `direct|pointer|doublePointer`, `valueType`, `available`, `evidence`, `description`), `unitTable`, `unit` (fields, `mainFlags`, `readSize`, `objectTxtMask`, `playerNameMax`), `paths`, `stats` (`ids`, `fixedPointShift`), `states` (`offset`, `words`), `skills` (offsets and `names`), `client` (`menus`, `pingOffset`, `expansionOffset`, buffer sizes), `display` (`states`, `areas`, `classes`, `playerModes`, `npcModes`, `objectModes`, `monsters`, `objects`, `items`, `waypointOrder`), and `items`, `quests`, `waypoints`, `roster`, `mapSeed`, `keyBindings`, `hotbar`, `mercenary` configuration blocks.

Unknown profile JSON fields are rejected. Zero/unavailable globals carry explicit availability metadata and are never silently substituted with RVAs from another build.

## Milestones and verification state

1. **Research, profile, and low-level reader — Complete.**
   - Strict profile schema/validation, module identity enforcement, exact reads, generic UnitTable walk, stat/state/skill decoding. Gate: negative partial-read, cycle, wrong-type, and build-mismatch tests.
2. **Core HTTP API — Complete.**
   - Loopback server, Host allowlist, security headers, `health`/`profile`/`catalog`/`snapshot`/`units`/`openapi.json`, error envelope, worker stale semantics. Gate: selftest and `httptest` coverage with and without game attach, plus live 95041 read-only checks of core identity/unit/monster responses and Host/method rejection.
3. **Expanded reader surfaces — Complete; normal paths verified in live in-game acceptance.**
   - Embedded `UnitData`/`ClientData`, display names and `stateList`/`stateNames`, bound left/right skills, item inventory/equipment classification and ownership, sockets, corpse, mercenary, quests (27 slots), waypoints, roster, map seed, keybindings (138 × `0x0A`), and hotbar bank selection.
   - Integrated live in-game acceptance on 95041 observed `/player*`, main stats/skills, area/class/mode names, inventory/equipment, mercenary normal path (`hasMerc`/equipment/unique `unit`), 27 quests, waypoint mask, single-player roster (prepended main entry), mapSeed (internally verified against `initHash`/`endHash`), left/right skills, hotbar and keybindings. Remaining static + synthetic-only boundaries: real death/`corpse` DTO and hover-on-corpse, live socket parent/child linking, shared-stash pseudo-page edge cases, ambiguous mercenary omission/foreign-owner exclusions, multiplayer roster linked-list/name merging, and external comparison of `mapSeed` against an independently displayed seed (see [docs/SOURCES.md](docs/SOURCES.md)).
4. **Modern HTTP features and SSE — Complete (automated tests and live in-game acceptance).**
   - `/api/v1/player*` endpoints, `activeOnly`/`corpses` filters, weak ETags/`304`, precompressed catalog gzip with `Vary`, and native SSE `/api/v1/events` with heartbeats and clean shutdown — observed live in integrated acceptance. Default 8-client concurrency cap (`429 sse_client_limit`) and bounded per-write deadlines harden SSE connection/write lifecycle and are covered by HTTP unit tests. OpenAPI expanded to cover embedded and nested DTO schemas and contract-tested by reflection.
5. **Worker attach diagnostics and process enumeration — Complete.**
   - `FindPIDs` enumeration, safe close/reattach behavior, PID-change and reattach counters, JSON safety checks ensuring no handles or module bases leak in status JSON.
6. **Embedded dashboard and OpenAPI UI — Complete.**
   - Self-contained embedded dashboard mounted at `/`, SSE-first transport with polling fallback and reconciliation, monster/skill/state/stat panels, strict CSP; OpenAPI documentation page at `/docs`.
7. **Offline profile recovery tool — Complete.**
   - `d2rradar-recover` with fail-closed identity checks, bounded section scans, supported `rip_relative` and `direct_u32` formulas, engine locator/alias resolution, input overwrite protection, `semanticVerified: false` report contract, and robustness/fuzz coverage.
8. **Release hygiene, CI, packaging, examples, and fuzzing — Complete.**
   - Windows CI gates, staticcheck and advisory vulnerability/race jobs, deterministic zip packaging with SHA-256 manifests, stdlib-only client examples, opt-in live acceptance scripts/tests, and Go fuzz targets. Remote publication of the repository requires separate explicit maintainer confirmation (license check, repository visibility, no private data or credentials).

## Test model

- **Profile:** hex parsing, unknown/missing fields, unavailable/zero addresses, section validators, shipped profile cross-checks (runtime vs catalog consistency).
- **Winmem:** current-process fixture reads, exact size and partial-read errors, bounded strings, process PID enumeration.
- **Reader:** synthetic memory arenas for UnitTable (decreasing pointers, cycles, wrong types, limits), signed/fixed-point/layer stats, state bitsets, skill charge-dedup, main selection, item location/ownership/socket rules, quest/waypoint/roster/mercenary/mapSeed/keybinding/hotbar decoders and warning paths. These prove decoder logic against constructed layouts, not live in-game pointer validity.
- **HTTP:** `httptest` status/body/header checks for every route, query validation precedence (`403` → `405` → `404` → `400` → `503`), filter immutability, ETag weak matching and `304` empty bodies, gzip negotiation edge cases, SSE frame format/dedup/heartbeat/disconnect/shutdown, SSE concurrent client limit (`429 sse_client_limit`) and bounded write-deadline behavior, player endpoint `503`/`404` cases. OpenAPI schema reflection tests verify runtime DTO JSON matches `components.schemas` (required vs `omitempty`, `nullable` pointers, nested `$ref`s).
- **Architecture:** import allowlist positive and negative cases; `httpapi` forbidden from importing reader/winmem.
- **Web/examples/scripts:** Node test of dashboard pure logic, Python `unittest`, Node `node --test`, Go tests for example clients, Python script tests for package reproducibility/hash manifests and live-harness dry-run/argument safety.
- **Fuzzing:** `go test -fuzz` targets for AOB pattern parsing, runtime profile JSON and `ParseHex`, stat/state bounds decoding, and full synthetic-arena `Snapshot` traversal with a non-fuzz seed assertion proving deep traversal is reached.
- All local gates use `-mod=readonly`; `go.mod` and `go.sum` must remain unchanged.

## Runbook

Build and test from source:

```bat
go test -mod=readonly ./...
go vet -mod=readonly ./...
go build -mod=readonly -o d2rradar.exe ./cmd/d2rradar
d2rradar.exe -profile profiles/95041.runtime.json -catalog profiles/95041.catalog.json -listen 127.0.0.1:8765
```

Checks:

```bat
curl http://127.0.0.1:8765/health
curl http://127.0.0.1:8765/api/v1/snapshot
curl -I "http://127.0.0.1:8765/api/v1/profile"
```

Open `http://127.0.0.1:8765/` for the dashboard and `http://127.0.0.1:8765/docs` for the OpenAPI documentation page. Stop with `Ctrl+C` (or `SIGTERM`); active SSE streams close during graceful shutdown.
