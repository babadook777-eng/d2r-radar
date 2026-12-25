# d2r-radar

[![CI](https://github.com/babadook777-eng/d2r-radar/actions/workflows/ci.yml/badge.svg)](https://github.com/babadook777-eng/d2r-radar/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/babadook777-eng/d2r-radar)](https://github.com/babadook777-eng/d2r-radar/releases)
[![License](https://img.shields.io/badge/license-MIT-green)](LICENSE)

**d2r-radar** is an external, read-only memory reader for **Diablo II: Resurrected 3.4.95041 (Steam)** and **3.4.95032 (Battle.net)** on Windows x64. It automatically detects the supported client version and publishes game data through a local JSON/SSE API and an embedded browser dashboard.

Versioned JSON profiles keep addresses, structure layouts, stat/skill names, and display tables outside the Go code. The service never writes game memory, injects code, calls game functions, or sends game input.

## Features

- Player identity, position, level, vitals, attributes, resistances, and layered stats
- Named skills, active states, left/right skills, hotbar, and keybindings
- Inventory, equipment, item ownership, quests, waypoints, roster, mercenary, corpse, and map seed
- Monsters, NPCs, objects, and items with versioned display names
- Immutable snapshots with stale-state tracking and automatic process reattachment
- Loopback-only HTTP API, native Server-Sent Events, OpenAPI, and an English dashboard
- Python, JavaScript, and Go client examples

## Requirements

- Windows x64
- One of the supported D2R clients:
  - **Steam 3.4.95041** — `SizeOfImage` `0x279B000`
  - **Battle.net 3.4.95032** — `SizeOfImage` `0x279C000`
- Go **1.25+** only when building from source

## Quick start

### 1. Download

Download and extract the ready-to-run package:

[**d2r-radar v1.2.0 Windows x64 ZIP**](https://github.com/babadook777-eng/d2r-radar/releases/download/v1.2.0/d2r-radar_1.2.0_windows_amd64.zip)

The executable inside the package is named `d2rradar.exe`.

### 2. Run

From the extracted directory:

```bat
d2rradar.exe -character YourCharacter
```

`-character` is optional. If omitted, the reader selects the main player automatically. **The client version is also detected automatically**: both bundled profiles are loaded, and the reader selects the one matching the running process by `SizeOfImage` and exact `FileVersion`. You do not need `-profile` or `-catalog` for either Steam or Battle.net. D2R can be started before or after the service; attachment and version selection are retried automatically.

When several D2R processes are running, all supported clients are read once per polling cycle. The primary snapshot prefers the exact `-character` match, then an active main player, then an in-game session. Open `/api/v1/sessions` or the dashboard **Sessions** panel to see every process simultaneously; `/api/v1/snapshot` and `/health` continue to describe the primary session.

### 3. Open

| URL | Purpose |
| --- | --- |
| http://127.0.0.1:8765/ | Live dashboard |
| http://127.0.0.1:8765/docs | API documentation |
| http://127.0.0.1:8765/health | Service and attachment status |

Keep the console open while using the service. Press `Ctrl+C` to stop it.

## Build from source

```bat
git clone https://github.com/babadook777-eng/d2r-radar.git
cd d2r-radar
go test -mod=readonly ./...
go generate ./cmd/d2rradar
go build -mod=readonly -o d2rradar.exe ./cmd/d2rradar
d2rradar.exe -character YourCharacter
```

## Configuration

| Flag | Default | Description |
| --- | --- | --- |
| `-profile` | empty (automatic) | Force one runtime profile; requires `-catalog` and disables version auto-detection |
| `-catalog` | empty (automatic) | Catalog for the forced profile; requires `-profile` |
| `-profiles` | `profiles` | Directory scanned for `*.runtime.json` and matching catalogs |
| `-listen` | `127.0.0.1:8765` | Loopback listen address |
| `-pid` | `0` | Explicit D2R process ID; `0` enables automatic discovery |
| `-character` | `""` | Preferred character name for main-player selection |
| `-interval` | `500ms` | Snapshot polling interval |

Example with an explicit process:

```bat
d2rradar.exe -pid 12345 -character YourCharacter -interval 500ms
```

To force one version instead of automatic detection:

```bat
d2rradar.exe -profile profiles/3.4.95032.runtime.json -catalog profiles/3.4.95032.catalog.json
```

## HTTP API

Base URL: `http://127.0.0.1:8765`

| Endpoint | Description |
| --- | --- |
| `/health` | Attachment, stale state, process ID, and polling diagnostics |
| `/api/v1/profile` | Sanitized runtime-profile identity |
| `/api/v1/catalog` | Complete offsets, layouts, AOBs, and evidence catalog |
| `/api/v1/snapshot` | Client, main player, units, warnings, and capture metadata |
| `/api/v1/sessions` | Per-process session snapshots (build, PID, fileVersion, primary, nested snapshot); `503 sessions_unavailable` until available |
| `/api/v1/units?type=1` | Units of one type with filtering, sorting, and limits |
| `/api/v1/player` | Main player with all available extended data |
| `/api/v1/player/stats` | Full stat records and normalized `statValues` |
| `/api/v1/player/skills` | Skill map and sorted, named `skillList` |
| `/api/v1/events` | Native SSE stream of new snapshots |
| `/api/v1/openapi.json` | Machine-readable OpenAPI document |

All native routes support `GET` and `HEAD`. The server accepts only loopback bindings and allowed loopback `Host` headers. No CORS headers are emitted.

### Example requests

```bash
curl http://127.0.0.1:8765/api/v1/player/stats
curl "http://127.0.0.1:8765/api/v1/snapshot?types=0,1&activeOnly=true&corpses=false&limit=100"
curl "http://127.0.0.1:8765/api/v1/units?type=1&corpses=false&limit=100"
curl -N http://127.0.0.1:8765/api/v1/events
```

### Snapshot query parameters

| Parameter | Meaning |
| --- | --- |
| `types` | Comma-separated unit types for `/snapshot` |
| `type` | Required single unit type for `/units` |
| `limit` | Maximum returned units, `1..1024`; default `256` |
| `activeOnly` | Removes placeholder player/monster records |
| `corpses` | `false` excludes units with `isCorpse:true` |

Unit types: `0` player, `1` monster/NPC, `2` object, `3` missile, `4` item, `5` entrance.

Responses support weak ETags and conditional `304` requests. The catalog also supports precomputed gzip compression. See [docs/API.md](docs/API.md) for exact filtering, errors, stale behavior, SSE limits, and all response fields.

## Data model

Abbreviated response example:

```json
{
  "snapshotId": 197,
  "build": "3.4.95041",
  "stale": false,
  "mainPlayer": {
    "name": "Hero",
    "level": 18,
    "areaName": "Lut Gholein",
    "life": 252,
    "maxLife": 252,
    "statValues": {
      "strength": 27,
      "dexterity": 26
    },
    "skillList": [
      {"id": 395, "name": "Miasma Bolt", "level": 11}
    ]
  },
  "units": [],
  "warnings": []
}
```

Key distinctions:

- `stats` preserves every native layered stat record; `statValues` is a convenience map of normalized values.
- `skills` is keyed by native skill ID; `skillList` contains the same entries with names, sorted by ID.
- `mainPlayer` is the authoritative local-player projection. Do not guess it by scanning type-0 units.
- `stale:true` means the last successful snapshot is retained after a later polling failure.
- `/health` also omits or exposes `lastErrorCode` (safe codes only: coded reader error codes, `core_read_failed`, or `no_main_player` on a fresh lobby snapshot). Multi-session builds serve `/api/v1/sessions` (`{sessions:[...], stale}` with weak ETag) and show a dashboard Sessions panel; single-snapshot stores return `503 sessions_unavailable` there.
- Missing optional fields and `warnings` describe unavailable reads; they do not prove an in-game value is zero.

Complete DTO tables: [docs/API.md](docs/API.md). Native layouts and pointer chains: [docs/STRUCTURES.md](docs/STRUCTURES.md).

## Versioned profiles

| File | Client | Role |
| --- | --- | --- |
| `profiles/3.4.95041.runtime.json` | Steam 3.4.95041 | Runtime addresses, layouts, limits, stat/skill IDs, and display tables |
| `profiles/3.4.95041.catalog.json` | Steam 3.4.95041 | Self-contained reference and evidence catalog |
| `profiles/3.4.95032.runtime.json` | Battle.net 3.4.95032 | Runtime addresses, layouts, limits, stat/skill IDs, and display tables |
| `profiles/3.4.95032.catalog.json` | Battle.net 3.4.95032 | Self-contained reference and evidence catalog |
| `profiles/schema.json` | All profiles | Strict JSON Schema for runtime profiles |

The reader has no built-in RVA table for either client. At startup it discovers every `*.runtime.json` profile and its matching catalog, then selects a profile through validated process attachment. `/health`, `/api/v1/profile`, `/api/v1/catalog`, snapshots, and the dashboard follow the active version. For another build with compatible structure semantics, add a new runtime/catalog pair without recompiling. Changes to native encoding or pointer semantics may also require reader changes.

Address conventions: [Steam 3.4.95041](docs/OFFSETS_3.4.95041.md) · [Battle.net 3.4.95032](docs/OFFSETS_3.4.95032.md).

## Architecture

```text
Versioned JSON profiles
        |
        v
Process identity + profile selection
        |
        v
Per-process read-only readers --> Single polling worker --> Immutable primary + session views
                                                    |
                                                    +--> JSON API / SSE
                                                    +--> Dashboard / OpenAPI UI
```

- Only the worker accesses process memory.
- HTTP handlers serve published snapshots and never read game memory.
- Module image-size mismatches fail closed.
- Pointer traversal uses exact reads, bounds, cycle detection, and context cancellation.
- Public DTOs do not expose process handles, module bases, or virtual addresses.

## Project structure

```text
cmd/d2rradar/       Service entry point
internal/reader/    Version-independent snapshot and game-data reader
internal/profile/   Strict profile types, validation, and schema support
internal/winmem/    Read-only Windows process access
internal/service/   Polling worker and immutable snapshot store
internal/httpapi/   HTTP API, SSE, and OpenAPI
profiles/           Runtime profiles, catalogs, and JSON Schema
assets/             Original radar icon sources and Windows icon
web/                Embedded dashboard and API documentation UI
examples/           Python, JavaScript, and Go clients
docs/               Detailed API, structures, offsets, and evidence
scripts/            Release packaging and opt-in live acceptance
```

## Documentation

| Document | Contents |
| --- | --- |
| [docs/API.md](docs/API.md) | Complete field-by-field HTTP reference |
| [docs/STRUCTURES.md](docs/STRUCTURES.md) | Native structures, offsets, and pointer chains |
| [docs/OFFSETS_3.4.95041.md](docs/OFFSETS_3.4.95041.md) | Steam 3.4.95041 identity, RVA conventions, AOBs, and address catalog |
| [docs/OFFSETS_3.4.95032.md](docs/OFFSETS_3.4.95032.md) | Battle.net 3.4.95032 identity, verified RVA mapping, and evidence |
| [docs/CLIENTS.md](docs/CLIENTS.md) | Dashboard, browser, SSE, and client integration |
| [docs/SOURCES.md](docs/SOURCES.md) | Evidence levels and live-versus-synthetic boundaries |
| [examples/README.md](examples/README.md) | Client commands, flags, and error handling |
| [scripts/README.md](scripts/README.md) | Packaging, live acceptance, and fuzz commands |
| [CHANGELOG.md](CHANGELOG.md) | Release history |

## Development

```bash
go vet -mod=readonly ./...
go test -mod=readonly -count=1 ./...
go generate ./cmd/d2rradar
go build -mod=readonly ./cmd/d2rradar
node --test web/app.test.js
python examples/python/test_client.py
node --test examples/javascript/client.test.mjs
```

Windows CI runs formatting, vet, tests, build, staticcheck, client/UI tests, packaging checks, and fuzz smoke tests. Race and vulnerability jobs are advisory when their toolchain prerequisites are unavailable.

## Verification and limitations

Version 3.4.95041 has offline layout evidence, synthetic memory-arena tests, HTTP contract tests, and live read-only acceptance. Live acceptance covered normal player, inventory, equipment, mercenary, quest, waypoint, single-player roster, hotbar, keybinding, API, SSE, and dashboard paths.

Death/corpse scenarios, live socket linking, shared-stash page edge cases, and multiplayer roster traversal remain covered by static and synthetic evidence only. The observed map seed passed internal hash checks but was not compared with an independently displayed seed. Exact evidence boundaries are maintained in [docs/SOURCES.md](docs/SOURCES.md).

## Safety

Read-only does **not** mean risk-free. External memory reading may violate game terms of service and may trigger account enforcement. No claim is made that this tool is permitted or undetectable. Use it at your own risk.

D2R and Diablo II are trademarks of their respective owners. This project is independent and unaffiliated.

## License

[MIT](LICENSE)
