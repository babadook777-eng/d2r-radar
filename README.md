# d2rradar

External, read-only memory reader and local JSON API for **Diablo II: Resurrected 3.4.95041**. Versioned profiles keep RVAs and layouts outside Go code; one polling worker publishes immutable snapshots; loopback HTTP handlers serve those snapshots without reading process memory themselves.

**Current status:** live 95041 API exercised; unit, integration, architecture and OpenAPI contract tests pass. No game input, memory writes, injection, hooks or function calls.

## Contents

1. [Quick start](#quick-start)
2. [Readable game data](#readable-game-data)
3. [HTTP API](#http-api)
4. [Architecture and safety model](#architecture-and-safety-model)
5. [Version profiles and address catalogs](#version-profiles-and-address-catalogs)
6. [Complete documentation](#complete-documentation)
7. [Development and verification](#development-and-verification)
8. [Safety and license](#safety-and-license)

## Quick start

Requirements: Windows x64, Go 1.25+, and a matching D2R 3.4.95041 client for live game data.

```bat
go test -mod=readonly ./...
go build -mod=readonly -o d2rradar.exe ./cmd/d2rradar

d2rradar.exe -profile profiles/95041.runtime.json -catalog profiles/95041.catalog.json -listen 127.0.0.1:8765 -character YourCharacter -interval 500ms
```

Optional `-pid <id>` selects a specific process. The service starts without D2R and retries attachment; `/health` remains available and reports degraded/stale state instead of crashing.

```bat
curl http://127.0.0.1:8765/health
curl "http://127.0.0.1:8765/api/v1/snapshot?types=0,1&limit=100"
curl "http://127.0.0.1:8765/api/v1/units?type=1&limit=100"
curl http://127.0.0.1:8765/api/v1/openapi.json
```

The default listen address is `127.0.0.1:8765`. Non-loopback binding is rejected.

## Readable game data

Use `mainPlayer` for your real character. Player-category `units` can also contain inactive engine records with the same name; they are not separate visible players.

The API has both complete native records and convenience views:

```json
{
  "mainPlayer": {
    "name": "Example",
    "level": 15,
    "life": 217,
    "maxLife": 218,
    "statValues": {
      "strength": 27,
      "energy": 30,
      "dexterity": 26,
      "vitality": 70,
      "fireResist": 10,
      "gold": 843
    },
    "stats": [
      {"id": 0, "name": "strength", "layer": 0, "raw": 27, "value": 27}
    ],
    "skillList": [
      {"id": 0, "name": "Attack", "level": 1, "quantity": 0, "charges": 0}
    ],
    "stateMasks": [0, 0, 0, 0, 0, 0],
    "stateIds": []
  }
}
```

- `statValues` is the quick first-value-per-ID map. `stats` preserves every `id/name/layer/raw/value` record and is authoritative for layer-aware logic.
- `skills` is a programmatic map keyed by decimal ID. `skillList` is the same deduplicated data sorted by ID with readable names.
- `stateMasks` is the native bitset; `stateIds` lists set bits using `stateID = 32*wordIndex + bit`.
- `stats.ids` contains **368 named stat IDs** and `skills.names` contains **429 skill names** for build 95041. Unknown values use `stat_<id>` or `skill_<id>` rather than invented names.

Every field, nullable case, unit type, menu flag, query parameter and error is documented in [docs/API.md](docs/API.md) and in the live OpenAPI document.

## HTTP API

All application endpoints support `GET` and `HEAD`; other methods return `405`. Responses use JSON, `Cache-Control: no-store`, a consistent error envelope and no CORS headers. The Host header must match the loopback listener.

| Endpoint | Purpose |
| --- | --- |
| `/health` | Daemon status, selected build, attach state, last success, stale state and sanitized last error |
| `/api/v1/profile` | Sanitized active build/module identity; no module base or handle |
| `/api/v1/catalog` | Full versioned offsets, structures, AOB/evidence and deduplicated engine-address catalog |
| `/api/v1/snapshot` | Client, main player, units, stats, skills, states, warnings and capture/stale metadata |
| `/api/v1/units?type=1&limit=256` | One required unit type with deterministic sorting and count/returned/truncation metadata |
| `/api/v1/openapi.json` | OpenAPI 3.0.3 document with components/$ref schemas and descriptions for every DTO field |

Snapshot filters: `types=0,1,2,4,5` and `limit=1..1024`. They filter only the stored response; they never initiate a memory read. `/api/v1/units` requires one `type` from 0 through 5.

## Architecture and safety model

```text
95041.runtime.json ──> generic Reader ──> polling Worker ──> immutable Snapshot Store
                                                             │
95041.catalog.json ────────────────────────────────────────> │
                                                             v
                                                  loopback GET/HEAD API
```

- Process access is limited to query/read rights and exact-size `ReadProcessMemory` calls.
- Module identity must match `FileVersion 3.4.95041` and `SizeOfImage 0x279B000`; there is no silent fallback profile.
- Pointer floors, exact lengths, list/chain/depth limits, cycle detection and per-request timeouts bound memory traversal.
- One worker owns attachment and reads. HTTP handlers only filter published immutable snapshots.
- A capture has `snapshotId` and `capturedAt`. Partial failures become warnings; later polling failures preserve old data only with `stale:true`.
- Public unit DTOs contain no virtual addresses, process handles, module base pointers or memory dumps.

## Version profiles and address catalogs

| File | Role |
| --- | --- |
| `profiles/95041.runtime.json` | Compact validated runtime configuration: identity, globals, UnitTable, unit/path layouts, stat normalization, state words, skill offsets/names and UI settings |
| `profiles/95041.catalog.json` | Full human/machine reference: offsets, AOB formulas, structures, pointer chains, quests, keybindings, stat/skill tables, evidence and engine addresses |
| `profiles/schema.json` | JSON Schema for runtime profiles |

For a new build with only numeric RVA/layout changes, create a new runtime JSON and point the same binary to it with `-profile`; no recompilation is needed. Update `build`, `fileVersion`, `sizeOfImage`, globals, layouts, stat IDs and skill names using verified values for that build. Code changes are needed only when native encoding or pointer semantics themselves change.

The full catalog separates core runtime offsets from `engineAddressCatalog`: **123 unique canonical RVAs** (31 globals, 79 function anchors, 13 site anchors) and **118 JSON Pointer aliases**. Alternate names and repeated addresses are aliases, not duplicate records. Function/site anchors are offline documentation only and are never called by the runtime.

## Complete documentation

| Document | What it covers |
| --- | --- |
| [docs/API.md](docs/API.md) | Complete field-by-field HTTP reference: every endpoint, DTO property, query, menu, stat/skill representation, state mask, error and lifecycle rule |
| [docs/STRUCTURES.md](docs/STRUCTURES.md) | Memory structures and offsets: UnitTable, UnitData, paths, area/map seed, StatListEx, fixed-point, states, skills, roster, UI panels, waypoints, quests, keybindings and DataTables |
| [docs/OFFSETS_95041.md](docs/OFFSETS_95041.md) | Build identity, RVA conventions, core offset table, hardcoded globals, AOB formulas, menu indices, code anchors and engineAddressCatalog deduplication |
| [docs/SOURCES.md](docs/SOURCES.md) | Verification dates, artifact hashes, evidence classes, live/offline/world scope and publication boundary |
| [PLAN.md](PLAN.md) | Architecture decisions, package boundaries and delivery milestones |

Start with this README; follow the relevant document when you need exact byte layouts or API semantics. The OpenAPI endpoint provides the same DTO contract to code generators and API tools.

## Development and verification

```bat
go vet -mod=readonly ./...
go test -mod=readonly -count=1 ./...
go build -mod=readonly -o d2rradar.exe ./cmd/d2rradar
```

Tests cover strict profile validation, exact/partial reads, unit/stat/skill decoding, cycle bounds, main-player selection, worker lifecycle/stale state, HTTP errors and filters, architecture import rules, catalog alias/RVA uniqueness, and OpenAPI-to-Go DTO contract coverage. CI runs the Windows vet/test/build gates and parses all profile JSON files.

## Safety and license

Read-only does **not** mean risk-free. External memory reading may violate game terms and may trigger account enforcement. Use at your own risk; no claim is made that this tool is permitted or undetectable. D2R and Diablo II are trademarks of their respective owners; this project is independent and unaffiliated.

- Evidence classes and artifact hashes: [docs/SOURCES.md](docs/SOURCES.md).
- Architectural inspiration: [Sikaka/POE2Radar](https://github.com/Sikaka/POE2Radar) at commit `b945aff40651cc6676e6fd2970458da106d6bbf5`; no source code or game data is copied.
- Project license: [MIT](LICENSE).
