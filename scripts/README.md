# Scripts: release packaging, live acceptance, and offline AOB checks

## Release packaging (`package-release.ps1`)

Works with Windows PowerShell 5.1+ (or PowerShell 7+) from any working directory;
paths are resolved relative to the script's repository root. No personal or
machine-specific paths are embedded.

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/package-release.ps1 -Version 0.1.0
# Options: -OutputDir <dir> (default dist/) -Commit <git sha> -Version <semver-ish label>
```

Outputs in `<OutputDir>`:
- `d2rradar_<version>_windows_amd64/` staging folder:
  - `d2rradar.exe` (built from `./cmd/d2rradar`)
  - `runtime/3.4.95041.runtime.json`, `runtime/3.4.95032.runtime.json`
  - `catalog/3.4.95041.catalog.json`, `catalog/3.4.95032.catalog.json`, `schema/schema.json`
  - `profiles/` copies of both runtime/catalog pairs plus the schema so running `d2rradar.exe` from the
    package root automatically detects either supported client without extra arguments
  - `docs/*.md`, `scripts/README.md` (target of the `../scripts/README.md` link from
    packaged `docs/SOURCES.md`), `LICENSE`, `version.json`, `SHA256SUMS`
- `d2rradar_<version>_windows_amd64.zip` — archive with top-level folder `d2rradar_<version>_windows_amd64/`
- `d2rradar_<version>_windows_amd64.zip.sha256` — `<sha256>  <zipname>` line

`version.json` contains `name`, `version`, `commit`, `goos`, `goarch`, `goVersion`,
`profileBuild`, profile entry paths and `checksumsFile`. The executable embeds the original
radar icon and Windows version metadata through `go generate ./cmd/d2rradar`; the generated
`resource.syso` is ignored and cleaned/restored by packaging. `SHA256SUMS` uses lowercase
SHA-256, two spaces, sorted forward-slash relative paths (`<hash>  <rel/path>`), covers
every payload file including `version.json`, and excludes itself.

Repeatability: the binary is built with `CGO_ENABLED=0`, `-mod=readonly`, `-trimpath`,
`-buildvcs=false`, and `-ldflags '-s -w -buildid='`; ZIP entries use ordinal-sorted
names and fixed `1980-01-01T00:00:00Z` timestamps. Two runs with identical `-Version`
and `-Commit` inputs produce byte-identical `d2rradar.exe` and `.zip` files (verified by
`scripts/tests/test_scripts.py`). Builds stage in a temporary directory on the output
volume and publish the staging folder, ZIP and `.sha256` sidecar with backups/rollback:
a failed build or publish leaves any previously published zip/sidecar pair intact and
never leaves a stale sidecar or partial temp artifacts behind.

Verify hashes from Git Bash: `(cd <staging-dir> && sha256sum -c SHA256SUMS)` or compare
`(Get-FileHash -Algorithm SHA256 d2rradar_*.zip).Hash.ToLower()` with the `.sha256` sidecar.

## Live acceptance harness (`live-acceptance.ps1`)

**Opt-in, read-only, and explicit-target only.** Live runs are never run automatically
by CI and are skipped by default (no `-ConfirmLive` and no `D2RRADAR_LIVE_ACCEPTANCE=1`
means immediate refusal). The script never writes target memory and never stops,
restarts, or launches a game client; it only launches temporary `d2rradar` child
processes on a loopback port and issues HTTP `GET` requests. Cleanup stops ONLY the
child `d2rradar` PID spawned by that step and verifies game target PIDs are still alive.

Prerequisites for live runs: the selected supported D2R clients already running
(Steam `3.4.95041`, Battle.net `3.4.95032`, or another explicitly supported build),
characters loaded as required by the scenario, and a built `d2rradar.exe` (default
`<repo>\d2rradar.exe`, or pass `-Binary`). Preview ANY scenario without launching
anything with `-DryRun` (performs read-only `Get-Process` lookups and prints the plan):

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/live-acceptance.ps1 `
  -ConfirmLive -ProcessId <explicit-pid> -Character <exact-character-name> -DryRun
```

Common parameters and defaults:

- `-ConfirmLive` (or env `D2RRADAR_LIVE_ACCEPTANCE=1`), positive explicit PIDs, and
  loopback-only `-Listen 127.0.0.1:<port>` (default `127.0.0.1:18765`, must be free) are
  always enforced. Port/listener/binding or opt-in failures fail closed before any child starts.
- Automatic profile discovery (`-profiles profiles`) is default; the selected
  `/profile` build and `/snapshot` build are checked against the target executable's
  `FileVersion`. Passing `-ProfilePath` forces one runtime profile (and derived or
  explicit `-CatalogPath`).
- Default `-Scenario snapshot` is unchanged: one child pinned with `-pid <ProcessId>`;
  checks fresh attach (`attached && !stale`), matching build, `stale == false`,
  non-null `mainPlayer`, and case-insensitive `mainPlayer.name == -Character`.

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/live-acceptance.ps1 `
  -ConfirmLive -ProcessId <explicit-pid> -Character <exact-character-name> `
  -Binary C:\path\to\d2rradar.exe -TimeoutSec 60 -Listen 127.0.0.1:18765
```

- Comma-separated list parameters (`-ProcessIds`, `-ExpectedCharacters`,
  `-ExpectedPhases`, `-ExpectedSessionPids`) are strings split by the script so exact
  commands work identically from `powershell -File`, `cmd.exe`, and PowerShell 7
  without `-File` array-binding ambiguity. PIDs must be positive integers with no
  duplicates. Do not pass PIDs of processes you cannot verify (check with
  `Get-Process -Id <pid>` first).

### Scenario 1: explicit PID list (`multi-pid`)

Checks explicit Steam and/or Battle.net PIDs one by one (one temporary `d2rradar` child
per PID on `-Listen`, sequential so only one port is needed), matching each PID's
`FileVersion` build and expected character. No by-name discovery is used:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/live-acceptance.ps1 `
  -ConfirmLive -Scenario multi-pid `
  -ProcessIds <steam-pid>,<battlenet-pid> `
  -ExpectedCharacters <steam-character>,<battlenet-character> `
  -Binary C:\path\to\d2rradar.exe -TimeoutSec 60
```

### Scenario 2: Steam -> Battle.net -> Steam (`steam-bnet-steam`)

Requires distinct positive `-SteamPid` and `-BattleNetPid` plus per-client characters
(`-Character` is used as fallback if one specific character is omitted). Runs the
ordered sequence `steam-1 -> bnet -> steam-2`, verifies every snapshot and asserts
`steam-1` and `steam-2` return the identical `build` and `FileVersion`:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/live-acceptance.ps1 `
  -ConfirmLive -Scenario steam-bnet-steam `
  -SteamPid <steam-pid> -BattleNetPid <battlenet-pid> `
  -SteamCharacter <steam-character> -BattleNetCharacter <battlenet-character> `
  -Binary C:\path\to\d2rradar.exe -TimeoutSec 60 -Listen 127.0.0.1:18766
```

By default each step starts its own sequential `-pid`-pinned child, so this exact
command works with current single-target binaries as well as newer builds (it proves
correct switching/profile selection and safe teardown between steps, not simultaneous
concurrent attachment). On a multi-session build that exposes `GET /api/v1/sessions`,
add `-RequireSessions` to also assert session membership at every step, and see
`Scenario 5` below for a simultaneous two-client endpoint check.

### Scenario 3: lobby/game transitions (`lobby-game`)

`-ExpectedPhases` is an ordered comma-separated sequence of `lobby` and `game` (default
`lobby,game`; `-TimeoutSec` bounds the total transition sequence). Each phase must be
observed on its own poll in order; stale snapshots never count.

```powershell
# Enter game from lobby: run while character is in lobby, then enter the named character within TimeoutSec.
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/live-acceptance.ps1 `
  -ConfirmLive -Scenario lobby-game -ProcessId <steam-pid> `
  -Character <exact-character-name> -ExpectedPhases lobby,game -TimeoutSec 90

# Leave to lobby and re-enter the same or another character.
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/live-acceptance.ps1 `
  -ConfirmLive -Scenario lobby-game -ProcessId <battlenet-pid> `
  -Character <exact-character-name> -ExpectedPhases game,lobby,game -TimeoutSec 180
```

Assertions:
- `game` phase: `/health` reachable and `lastErrorCode` (if non-empty) in the safe set,
  fresh `/api/v1/snapshot` with `client.inGame == true`, matching `build`, non-null
  `mainPlayer`, and `mainPlayer.name` equal to `-Character`.
- `lobby` phase: fresh snapshot with `client.inGame == false`, OR snapshot unavailable
  (e.g. HTTP 503) together with `/health.lastErrorCode == "no_main_player"`. Other
  error codes (for example `process_not_found` or `unsupported_version`) never count
  as a lobby transition.

### Scenario 4: safe `lastErrorCode` assertions (`error-code`)

`-ExpectedLastErrorCode` is required for this scenario and must be exactly one of the
five safe codes (case-sensitive, no raw error strings or paths are accepted or echoed):

- `process_not_found`
- `unsupported_version`
- `module_identity_mismatch`
- `core_read_failed`
- `no_main_player`

The script polls `GET /health` until that code is reported, and fails immediately if
an unsafe or unknown `lastErrorCode` value is exposed. It requires the binary to
implement `lastErrorCode` (future service/status work); an older binary without that
field times out and fails rather than falsely passing.

```powershell
# process_not_found: choose an explicit positive PID verified NOT to exist.
Get-Process -Id 2147483646 -ErrorAction SilentlyContinue  # must print nothing
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/live-acceptance.ps1 `
  -ConfirmLive -Scenario error-code -ProcessId 2147483646 `
  -ExpectedLastErrorCode process_not_found -TimeoutSec 30

# no_main_player: client attached but character sitting in lobby (no loaded main player).
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/live-acceptance.ps1 `
  -ConfirmLive -Scenario error-code -ProcessId <lobby-pid> `
  -ExpectedLastErrorCode no_main_player -TimeoutSec 30
```

For `unsupported_version`, `module_identity_mismatch`, and `core_read_failed`, arrange
the controlled condition externally (unsupported client build, mismatched module
identity, or a controlled test fixture causing core read failure) and pass the matching
`-ExpectedLastErrorCode`. The script itself NEVER induces these by killing, patching,
or writing to target processes. Default `snapshot` runs also reject any non-empty
unsafe `lastErrorCode` value if the field is present, but tolerate its absence.

### Scenario 5: future `GET /api/v1/sessions` (`sessions` or `-RequireSessions`)

These checks are **opt-in and skipped by default** because `/api/v1/sessions` belongs
to upcoming multi-session support. Once implemented, they perform `GET /api/v1/sessions`
only and assert:
- HTTP 200 and a non-null `sessions` collection (either `{ "sessions": [...] }` or a bare array).
- Every entry has positive `processId`, non-empty `build`, `primary` flag, and non-null
  `snapshot`; at most one entry has `primary == true`.
- All `-ExpectedSessionPids` (or target PIDs) appear among session `processId` values;
  if `-Character` is supplied, at least one session's `snapshot.mainPlayer.name` matches it.
- If the endpoint is missing (404) or never satisfies assertions within `-TimeoutSec`,
  the scenario fails explicitly; it never silently passes.

Use a multi-session binary started with no fixed single-PID limitation or with one
explicit anchor `-pid`; this harness pins its temporary child with `-pid <ProcessId>`
and verifies the other explicit PIDs appear in `/api/v1/sessions`:

```powershell
# Both clients already running and loaded in game:
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/live-acceptance.ps1 `
  -ConfirmLive -Scenario sessions -ProcessId <steam-pid> `
  -Character <steam-character> `
  -ExpectedSessionPids <steam-pid>,<battlenet-pid> `
  -Binary C:\path\to\multi-session\d2rradar.exe -TimeoutSec 60

# Combine with Steam -> Battle.net -> Steam once multi-session build is available:
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/live-acceptance.ps1 `
  -ConfirmLive -Scenario steam-bnet-steam -RequireSessions `
  -SteamPid <steam-pid> -BattleNetPid <battlenet-pid> `
  -SteamCharacter <steam-character> -BattleNetCharacter <battlenet-character> `
  -ExpectedSessionPids <steam-pid>,<battlenet-pid> `
  -Binary C:\path\to\multi-session\d2rradar.exe -TimeoutSec 60
```

### MANUAL ONLY checklists (not executed by CI, not claimed live-verified)

The checklists below are **manual live procedures only**: CI never runs them,
`live-acceptance.ps1` never performs their in-game actions, and passing
automated synthetic-memory tests is NOT live evidence for them. Until a human executes
and records them, keep reporting them as manual/unexecuted. Perform each checklist on
Steam (`3.4.95041`) and again on Battle.net (`3.4.95032`) separately and record client
build, character, date, and observed JSON excerpts.

Run a temporary server against one explicit PID in a separate console and only issue
`GET` requests from the observer console (`-pid <pid>`; omit `-character` or set it to
the active character name):

```powershell
# Console 1 (leave running for manual checks; stop only this d2rradar child afterwards):
d2rradar.exe -profiles profiles -listen 127.0.0.1:18765 -pid <explicit-game-pid> -character <character>
```

#### M1. Death / corpse

1. Load the character in a safe area, note current `area` and position from
   `GET /api/v1/snapshot`, and record `$s = Invoke-RestMethod http://127.0.0.1:18765/api/v1/snapshot`.
2. Die in game (let a hostile monster kill the character; do not touch any other process).
3. After respawn (stay in same area or observe corpse area), poll read-only:
   `Invoke-RestMethod 'http://127.0.0.1:18765/api/v1/snapshot?limit=1024'`.
   - Exact assertions: `stale == false`; corpse observation appears either on
     `mainPlayer.corpse` (non-null with `unitId`, `x`, `y`, and nonzero `area`) or on a
     player unit with `isCorpse == true` in `units` (or `GET /api/v1/units?type=0&limit=1024`);
     if `mainPlayer.corpse` is non-null its `area` and `x`/`y` match the corpse unit location.
     Any failure reading optional fields appears only as bounded text in `warnings`, never a crash.
4. Filtering check: compare `GET /api/v1/units?type=0&corpses=false&limit=1024` — no
   returned unit has `isCorpse == true`, whereas default `corpses=true` retains it.
5. Body recovery: pick up/recover the corpse in game, re-fetch snapshot and assert
   `mainPlayer.corpse` is omitted and the matching `isCorpse == true` unit is gone on
   subsequent non-stale snapshots.

#### M2. Socket linking

1. Prepare a known socketable base item with a distinctive `code` and place 1-3 known
   runes/gems of known `code` values in inventory (do not socket yet).
2. Confirm pre-state via `Invoke-RestMethod http://127.0.0.1:18765/api/v1/snapshot`:
   the base item in `mainPlayer.inventory` (match `code`) has no non-empty `sockets`
   array, and loose rune/gem items have `location == "inventory"` (or their current tab location).
3. Socket the items in a chosen order in game.
4. Re-fetch snapshot (non-stale):
   - Exact assertions: the parent item in `mainPlayer.inventory` has its socket-capacity
     flag (`flags` bit `0x800`, `HasSockets`) set; `parent.sockets.Count` equals the number
     of inserted items; every child in `parent.sockets` has `location == "socket"` and
     `itemLoc == 6` and `code` equal to the corresponding inserted rune/gem code (ordered
     by child `x` = socket position); the loose copies are no longer present in
     `mainPlayer.inventory` as free items.
5. Check `warnings` for item/socket read failures; record whether any socketed item was
   omitted (an omission is a failure, never silently ignore it).

#### M3. Shared stash pages and ownership

1. Put a unique marker item of known `code`/`unitId` on shared-stash page 1 and a second
   distinct marker on the highest unlocked shared page (page `5` in HD graphics, `3` in
   legacy graphics); leave a personal-stash-only marker in personal stash tab 1.
2. Close and reopen the stash UI in game, then poll `GET /api/v1/snapshot` until fresh.
   - Exact assertions: `mainPlayer.inventory` contains shared items with
     `location == "shared_stash"` and `owner == "shared"`; `page` is 1-based within
     `1..5` when `client.legacyGraphics` is `false` (or `1..3` when `true`); page-1 marker
     has `page == 1` and highest-page marker has `page == 5` (HD) or `3` (legacy);
     personal-stash-only item has `location == "stash"` and `owner == "player"`, NOT
     `shared_stash`. Never treat state `187` (`Hidedead`) as shared stash (shared state is `186`).
3. Switch shared tabs / move one marker between pages in game and verify its reported
   `page` changes accordingly on a later fresh snapshot without duplicating the item.
4. Record `warnings` — any `"shared stash order key read failed"` warning must be
   reported with the build and graphics mode.

#### M4. Multiplayer roster and area updates

1. Start two separate clients (or two real players on a LAN/private server), with client A
   explicitly targeted by the harness/radar (`-pid <clientA-pid> -character <charA>`).
2. Create/join the same game and have character B join character A's party.
3. Poll `Invoke-RestMethod http://127.0.0.1:18765/api/v1/snapshot`:
   - Exact assertions: `stale == false`; `mainPlayer.name` remains character A's name;
     `mainPlayer.roster` contains a member with `name` equal to character B's character
     name, with `area` matching B's area once B's pointer chain is readable and
     `areaName` matching the profile area table (or empty if area unresolved — record it);
     `warnings` contains no `"roster cycle detected"` or `"roster maxNodes bound reached"`
     entries caused by normal party size.
4. Move character B to a different area in game, wait 2-3 poll intervals, re-fetch and
   assert the roster entry for B reflects the new `area`/`areaName` (or is reported with
   unresolved area per contract, never B's old area pinned forever).
5. Have character B leave the game and verify the roster entry for B disappears on
   subsequent non-stale snapshots and `mainPlayer` remains A.

A Go equivalent (`live_acceptance_test.go`) skips by default and runs only when both
`D2RRADAR_LIVE_PID` and `D2RRADAR_LIVE_CHARACTER` env vars are set. It closes only its
own memory-reader handle and never terminates the target process.

### Deterministic offline tests for scripts

`python scripts/tests/test_scripts.py` runs packaging tests plus live-harness safety,
`-DryRun` scenario commands, and `scripts/tests/live-acceptance-offline.ps1`. The
offline suite dot-sources `live-acceptance.ps1` (the entry-point guard prevents live
execution) and mocks `Invoke-RestMethod` with local fixtures to test snapshot, lobby,
transition, safe-code, session-payload, and sequential Steam -> Battle.net -> Steam
logic without any game client. Live scenarios stay skipped unless explicitly opted in.

## Fuzz tests

Fuzz targets (Go 1.25 native fuzzing):

```bat
go test -mod=readonly ./internal/profile -run='^$' -fuzz=FuzzParseProfile -fuzztime=30s
go test -mod=readonly ./internal/profile -run='^$' -fuzz=FuzzParseHex -fuzztime=15s
go test -mod=readonly ./internal/reader -run='^$' -fuzz=FuzzStatRecordsStatesAndBounds -fuzztime=30s
go test -mod=readonly ./internal/reader -run='^$' -fuzz=FuzzSnapshotTraversalOverFuzzedMemory -fuzztime=30s
```

The memory-traversal fuzzer maps a deterministic UnitTable global into a bounded synthetic
memory arena with seeded unit/path/stat/skill pointers and cycles; a non-fuzz test
(`TestFuzzSeedArenaReachesDeepTraversal`) proves the seed reaches mainPlayer name, stat
records and skills so fuzz invariants are not vacuous.

Run script tests locally: `python scripts/tests/test_scripts.py`.
