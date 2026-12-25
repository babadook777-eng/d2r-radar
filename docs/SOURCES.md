# Sources, provenance, evidence classes, and publication boundary

`d2rradar` supports two Windows x64 clients: **Steam 3.4.95041** (`SizeOfImage` `0x279B000`) and **Battle.net 3.4.95032** (`SizeOfImage` `0x279C000`). Each has a separate runtime/catalog pair: [`3.4.95041.runtime.json`](../profiles/3.4.95041.runtime.json) + [`3.4.95041.catalog.json`](../profiles/3.4.95041.catalog.json), and [`3.4.95032.runtime.json`](../profiles/3.4.95032.runtime.json) + [`3.4.95032.catalog.json`](../profiles/3.4.95032.catalog.json). The daemon discovers both pairs and selects the validated profile for the running process automatically.

No binary files, unpacked images, CASC/game assets, memory or process dumps, personal configs, save files, or credentials are included in this repository. Every layout, RVA, access rule, and evidence caveat needed to interpret an entry is stated directly in the catalogs and in [OFFSETS_3.4.95041.md](OFFSETS_3.4.95041.md), [OFFSETS_3.4.95032.md](OFFSETS_3.4.95032.md), [STRUCTURES.md](STRUCTURES.md), and [API.md](API.md).

## 1. Offline verification provenance

Verification date: **2026-12-25**.

| Catalog artifact label | SHA-256 | Size |
| --- | --- | --- |
| `unpackedExe` | `518d60f0d165ba2815c8546d5e4a4877fbf2b4ae382a9e3e601a504849497a42` | `32173776` bytes (`0x1eaeed0`) |
| `textDump` | `69ba37a4ee74c8f485e755d375141d865f73e2188e7c39485b0dcb10f37cf17e` | `22910976` bytes (`0x15D9800`) |

- Only hashes and byte sizes are published; unpacked executables and `.text` dumps stay outside the repository and release archives.
- On that date, all **15 AOB patterns**, their hit counts/RVAs, RIP-relative targets, and hardcoded instruction-site byte sequences were re-verified offline against those hashed artifacts. Results are embedded in the catalog (`aobSignatures`) and summarized in [OFFSETS_3.4.95041.md](OFFSETS_3.4.95041.md).
- Offline byte-pattern and RIP-displacement matching proves **byte location only**. It does not by itself prove runtime semantics, dereference depth, current execution context, or in-game field validity — which is why runtime module identity checks and bounded exact reads remain mandatory.

### Battle.net 3.4.95032 artifacts and unpacking boundary

| Catalog artifact label | SHA-256 | Size |
| --- | --- | --- |
| `clientExe` | `a04cfaeee9890ed0215c8ab68b6b9c0f8d5cfdef3bc81119b8ccdc3bb4d2f30d` | `32180944` bytes |
| `loaderDll` | `fc173134640a5f69fd660a1bbb4f95fc0e0969e590bfbf037d67a2ccc60e4093` | `40552656` bytes |
| `unpackedText` | `1cca3ecb84ace1ebe0c2fde149a2d7938bbdd0a6a15eadc80e3640f1a6246b12` | `22916544` bytes |
| `unpackedExe` | `befa2da00594b25c24c1b89c5a5d113444d76c9ebda483ac87edd503e4696b88` | `32180944` bytes |

The 16 KiB Eidolon pad was found at loader file offset `0x2206E40`. All 5,595 text pages were decrypted; all 2,879 live-readable pages match the resulting text byte-for-byte. Strict chain-aware `.pdata` decode coverage is 97.02%. All 15 runtime AOBs and all 123 canonical engine addresses are present in the catalog: 110 unique full-text AOB resolutions, 5 masked RIP/rel32 resolutions, and 8 targeted string/xref resolutions. Seventy-eight also have exact live AOB agreement. See [OFFSETS_3.4.95032.md](OFFSETS_3.4.95032.md) for the mapping, proof classes, and residual analysis-only limits.

## 2. Three distinct evidence tiers (do not conflate)

Documentation and profile fields distinguish three different kinds of proof:

| Tier | What proves it | What it does **not** prove |
| --- | --- | --- |
| **Offline / static proof** | PE headers/version resources, instruction disassembly and operand widths, AOB uniqueness or documented decoy rejection, RIP/displacement math against the hashed `3.4.95041` image. Catalog evidence labels such as `static_aob_verified`, `static_semantic_verified`, `static_site_verified`, `aob_rip_target_verified`, and `aob_semantic_verified`. | Live behavior in a running game session, transient null pointers in lobby/loading states, or semantic correctness of display interpretations (e.g. what a specific flag byte means to game logic). |
| **Synthetic / automated test proof** | Deterministic synthetic memory arenas mapped into test readers (pointer chains, cycles, bounds, duplicate layers, charged skills, item flags/pages/parent links, quest words, waypoint masks, roster nodes, hash pairs), `httptest` HTTP checks, reflection-based OpenAPI/DTO contract tests, Node/Python script and example tests, and fuzz targets. | That the real client placed the same pointers at those offsets during an in-game frame. Synthetic arenas prove decoder correctness and safety invariants only. |
| **Live-observed data on 3.4.95041** | Actual read-only process attachment to a running version 3.4.95041 client with verified Toolhelp `SizeOfImage` (`0x279B000`, fail-closed) on a client whose PE `FileVersion` is `3.4.95041`. | Other client builds, other patch states, or game-server authoritative truth (memory reads are non-transactional client observations). |
| **Live-observed data on 3.4.95032** | Read-only attachment to Battle.net 3.4.95032 with verified `SizeOfImage` `0x279C000`, expanded snapshot reads, and automatic profile selection after starting with no version flags. | Static-only proof for cold pages and other client builds, or game-server authoritative truth. Full unpacked analysis is listed separately from live observation. |

### Labels inside `3.4.95041.catalog.json` and runtime JSON

- `live_accepted`, `inherited_live_used`, and `live_accepted` notes on individual catalog fields record **prior live use on version 3.4.95041** (in some cases inherited from earlier read-only workflows), and are explicitly distinct from fresh end-to-end acceptance of the current integrated reader. Treat catalog live-evidence strings on `mapSeed`, `QuestInfo`, `RosterOffset`, etc. with that scope in mind.
- `static_and_offline_proven` (noted on `QuestInfo` in the catalog) marks strong static packet-handler/copy proof with live transition acceptance pending at the recorded revision.
- `struct_displacement_not_rva` (e.g. `offsetFields.Quests` = `0x1EDA029`) is a displacement artifact and **must never be dereferenced** as an RVA.
- `unavailable` / `not_derived_for_95041` / zero-RVA fields (`KeyBindingsOffset`, `TZ*`) are intentionally not read.
- `inferred / NOT WIRED` candidates (`tzCandidates95041`) are excluded from normal snapshots.

## 3. Exact live-versus-synthetic boundary of the current reader

To keep public claims precise, the verification status of the current integrated codebase is:

### Live-observed (read-only) on version 3.4.95041

- **Core v1 surfaces (earlier `d2rradar` live checks):** daemon startup, `/health` attach/stale behavior, `/api/v1/profile`, `/api/v1/catalog`, `/api/v1/openapi.json`, main-player identity (`name`, `UnitID`, area/coordinates, HP/MP/vitals), and monster unit records were exercised against a live 3.4.95041 client via HTTP GET, along with non-loopback `Host` rejection (`403 forbidden_host`) and non-`GET`/`HEAD` method rejection (`405 method_not_allowed`). No game input was sent. Lifecycle failure, stale retention, and retry cases are additionally covered by automated worker tests.
- **Current expanded reader and HTTP surfaces:** integrated live in-game acceptance exercised `/api/v1/player`, `/player/stats`, `/player/skills`, filtered snapshots, ETag/`304`, catalog gzip and native SSE. It observed named main-player stats/skills, area/class/mode names, inventory/equipment and item base names, mercenary flag/equipment/unit, 27 quest records, waypoint unlock mask, single-player roster, left/right skills, hotbar, keybindings and a mapSeed value that passed the reader's forward-hash checks. Dashboard and `/docs` static routes also returned successfully. No game input or writes were used.

### Live-observed (read-only) on Battle.net version 3.4.95032

- A separate 3.4.95032 runtime candidate produced a fresh expanded snapshot with no warnings: main player and units, 47 stat records, 16 skills, 34 inventory records, 27 quests, roster, mercenary, map seed, 16 hotbar slots, and 59 keybindings were observed. This proves those fields in that session, not every lifecycle edge case.
- The integrated automatic-profile daemon was then exercised without `-profile`, `-catalog`, or `-pid`. After Battle.net was started, it selected `3.4.95032`, exposed `SizeOfImage` `0x279c000`, returned the matching catalog, and published a fresh main-player snapshot on the primary dashboard port. Optional quest/waypoint pointers were unavailable in one later session and were reported through `warnings`; they were not fabricated as empty successful values. Subsequent static analysis found engine teardown paths that explicitly null both globals, and repeated live probes showed these structures being freed and reallocated during normal sessions. Their configured `doublePointer`/`pointer` access modes are correct; a transient warning does not imply an offset mismatch.

### Live-observed multi-process acceptance

- Four concurrent Steam 3.4.95041 processes were discovered in one identity pass and returned exact `FileVersion` values. `/api/v1/sessions` contained four independent sessions with one primary. Supplying `-character boba` selected that character's PID as primary while the other three readers continued publishing. A nonexistent explicit PID returned `lastErrorCode=process_not_found` with `attached:false` and `stale:true`.
- The embedded dashboard Sessions panel rendered all four rows with character/lobby state, area, vitals, and warning counts, with no horizontal overflow. Simultaneous mixed-version ranking and lifecycle cases are also covered by deterministic multi-reader tests; a mixed Steam/Battle.net simultaneous live session is not claimed here.

### Static + synthetic proof only for unobserved live edge cases

The following cases were not present in the live acceptance session and therefore retain static/synthetic evidence only:

- `mainPlayer.corpse` in a real death scenario; monster/player corpse transitions and hover-on-corpse.
- Socket parent/child linking on socketed live items, shared-stash pseudo-player page mapping, ambiguous mercenary-unit omission and foreign-owner item exclusions.
- Multiplayer roster linked-list entries and exact-name coordinate merging; live acceptance observed only the prepended main roster member.
- Independent comparison of the emitted mapSeed with an externally displayed seed. The live value was internally forward-hash verified, but no external seed oracle was used.

All other normal-path expanded surfaces listed above were live-observed; semantic correctness still remains bounded by the client-observation model rather than server authority.

When consuming these fields: check `warnings` for the specific chain/read warning strings, treat omitted fields as "not available in this capture" (never as proof of "no items / no quests / no seed"), and check `stale:false` before treating a value as current.

## 4. Known version 3.4.95041 inherited inconsistencies (documented as warnings/caveats)

- The build reports PE `StringFileInfo` `FileVersion` `3.4.95041`; stale `3.3.95041` text comments associated with the same build number are wrong. Live `internal/reader` attach enforces Toolhelp `SizeOfImage` equality (and `processName`/`pid` selection) rather than reading the PE version resource at runtime. `VS_FIXEDFILEINFO` truncates the build number (for example to `28251`) and is not used for runtime identity matching.
- Active key-action records are **`138 × 0x0A` bytes** (`blobRva` `0x19E85E4`, `0x560` bytes read). Stale `69 × 0x14` layout assumptions are wrong for version 3.4.95041.
- Item `txtFileNo` is a **native item row ID**, not a legacy numeric item ID: the Reign of the Warlock item-table insertion shifted 151 IDs by 15 rows (for example canonical `hpo` is canonical ID `524`). Use versioned profile display codes/names (`itemCode`/`itemName`, `Item.code`/`Item.name`) or map through versioned tables rather than hardcoding legacy numeric row IDs. Retail canonical IDs span `0..691`; entries outside that range in table constants are not standard retail items.
- Stat IDs: `Life = 6`, `MaxLife = 7` (an inherited comment claiming `7 = Life` is off by one). Shared-stash state is `186` (`Sharedstash`, word `5`, bit `26`, mask `0x04000000`), **not** `187` (`Hidedead`).
- `Client.menus` `false` values are ambiguous on read failure: all menu keys initialize to `false` before reading the buffer, so a failed menu-buffer read leaves every key `false` and adds a warning. Likewise `[0,0]` key bytes in `keyBindings`/`hotbar` represent unbound or invalid-first-consumed bindings (and zero-initialized state when absent).
- Error labels in historical notes such as `3.3.95041` or comments tying values to other builds are not runtime fallbacks: environment-controlled raw RVA overrides and cross-build fallback profiles are deliberately rejected.

## 5. Client-versus-world scope and publication boundary

- **Included:** client-side memory layouts, unit/stat/path/skill/item structures, UI byte flags, client-observed quest flags, waypoints, roster nodes, key bindings, hotbar skill banks, and versioned engine global/function/site anchors. For 3.4.95041, `engineAddressCatalog` stores each canonical RVA once (123 unique RVAs: 31 globals, 79 function anchors, 13 site anchors) and maps 118 alternate names through RFC 6901 JSON Pointer `aliases` (`~1` for `/`, `~0` for `~`). The 3.4.95032 catalog now covers the same 123/118 canonical/alias sets, with each address independently re-derived for that build. `sharedEngineStructures` documents data-table row layouts without repeating addresses.
- **Runtime boundary:** the live reader discovers validated compact runtime profiles from `profiles/*.runtime.json` and selects one through validated process attachment; `-profile` + `-catalog` can force a single candidate. `/health`, `/api/v1/profile`, `/api/v1/catalog`, and the dashboard follow the active snapshot build. Catalog function and instruction-site anchors are documentation only and are never called, hooked, patched, or written. Client observations are not authoritative server state.
- **No private infrastructure or personal data:** private hostnames/endpoints, deployment topology, account tokens, passwords, certificates, service credentials, deployment manifests, personal configuration files, local user-profile and home-directory paths, and private capture fixtures are excluded from tracked files and from HTTP error responses.
- **Related commands and scripts:** packaging and live-acceptance harness behavior is documented in [scripts/README.md](../scripts/README.md). Inside a release zip, `scripts/README.md`, `docs/*.md`, `profiles/`, and `LICENSE` sit alongside `d2rradar.exe`, so the relative link `../scripts/README.md` resolves both in this repository and inside the unpacked package.

## 6. License summary

`d2rradar` original source code, profiles metadata authored for this project, and documentation are licensed under the **MIT License**, Copyright (c) 2026 `d2rradar` contributors — see [`LICENSE`](../LICENSE). Game names and trademarks belong to their respective owners; this project is independent and unaffiliated.
