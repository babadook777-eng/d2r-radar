# Sources, provenance, and publication boundary

`d2rradar` documents Diablo II: Resurrected client build **3.4.95041** (`SizeOfImage` `0x279B000`) offsets and memory layouts derived from static verification of an unpacked game binary and prior live read-only observation of that client build. Verification metadata and binary SHA-256/size pairs are recorded in [`profiles/95041.catalog.json`](../profiles/95041.catalog.json) under `provenance`.

No binary files, unpacked images, CASC/game assets, memory dumps, process dumps, personal configs, save files, or credentials are included in this repository. Every layout, RVA, access rule, and evidence caveat needed to interpret an entry is stated directly in the catalog and in these documents; no external source paths, file labels, or path aliases are needed to use them.

## 1. POE2Radar (architecture reference only)

- **Upstream repository:** <https://github.com/Sikaka/POE2Radar>
- **Reference commit:** [`b945aff40651cc6676e6fd2970458da106d6bbf5`](https://github.com/Sikaka/POE2Radar/commit/b945aff40651cc6676e6fd2970458da106d6bbf5)
- **MIT license at that commit:** <https://github.com/Sikaka/POE2Radar/blob/b945aff40651cc6676e6fd2970458da106d6bbf5/LICENSE> (Copyright (c) 2026 POE2Radar contributors; the license file also credits mooltik for campaign landmark data from poe2-helper)

Only high-level architecture ideas were borrowed: separating external process memory reading from domain/game-state interpretation and from HTTP serving, organizing per-build layout data separately from reader code, and confirming offsets before wiring them into a reader. No POE2Radar source code, Path of Exile 2 offsets/layouts, overlay rendering code, pricing/market logic, or campaign/atlas datasets were copied; POE2Radar targets a different game and engine.

## 2. Evidence and verification boundary

Known inherited inconsistencies are documented directly as warnings where relevant:

- Build `95041` reports PE `FileVersion` `3.4.95041` despite stale `3.3.95041` comments.
- The active key-binding table is `138 x 0x0A`, not the legacy `69 x 0x14` layout.
- Silent fallback to another build (such as `93787`) and environment-controlled raw RVA overrides are rejected; module identity (`3.4.95041`, `SizeOfImage == 0x279B000`) must match.

### Static verification provenance

Verification date: **2026-12-25**.

| Artifact label | SHA-256 | Size |
| --- | --- | --- |
| `unpackedExe` | `518d60f0d165ba2815c8546d5e4a4877fbf2b4ae382a9e3e601a504849497a42` | `32173776` bytes (`0x1eaeed0`) |
| `textDump` | `69ba37a4ee74c8f485e755d375141d865f73e2188e7c39485b0dcb10f37cf17e` | `22910976` bytes (`0x15D9800`) |

All 15 AOB patterns/hits/RIP targets and hardcoded instruction-site byte sequences were re-verified offline against the `.text` dump on that date. Entries marked `live_accepted` or `inherited_live_used` reflect prior live use on build 95041; they are explicitly distinguished from static-only proof, candidates, and fresh end-to-end `d2rradar` HTTP acceptance. The v1 service was exercised read-only on a live 95041 client for health, profile, catalog, OpenAPI, main-player, and monster responses, along with Host-header rejection and GET/HEAD method enforcement; lifecycle, stale-snapshot, and error cases are covered by automated tests. No game input was sent.

## 3. Client-versus-world scope and excluded material

The engine catalog and shared structures use **read-only D2R.exe observation with explicit address-versus-semantic evidence**:

- **Included:** client-side memory layouts, unit/stat/path/skill structures, UI arrays, quest records available in client memory, key-binding state, and verified engine globals/function/site anchors. `engineAddressCatalog` stores each canonical RVA once and uses JSON Pointer aliases for alternate names. `sharedEngineStructures` documents DataTables/mod-loader layouts without repeating those addresses.
- **Verification labels:** offline binary verification, live-memory AOB resolution, and world-process observation are separate states. None is silently promoted to retail-client semantic acceptance. Source entries with unavailable, ambiguous, or explicitly NOT-verified addresses are not imported.
- **Runtime boundary:** the v1 runtime reader still consumes only the compact runtime profile. Catalog function/site anchors are never called or written. Authoritative server-only state and private server implementation details are not required by the reader; their presence as static engine documentation does not enable server control.
- **No private infrastructure or personal data:** private hostnames/endpoints, deployment topology, account tokens, passwords, certificates, private service credentials, deployment manifests, personal configuration files, local user directory paths, and private capture/test fixtures are deliberately excluded from the repository and from error responses.

## 4. License summary

- `d2rradar` original code and documentation: MIT License, Copyright (c) 2026 `d2rradar` contributors ([`LICENSE`](../LICENSE)).
- POE2Radar architectural inspiration only: MIT License at commit `b945aff40651cc6676e6fd2970458da106d6bbf5`, Copyright (c) 2026 POE2Radar contributors; no POE2Radar source code or datasets are redistributed here.
