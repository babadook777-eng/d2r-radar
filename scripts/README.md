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

**Opt-in, read-only, and explicit-target only.** Never run automatically by CI.

Prerequisites: a supported D2R client (Steam 3.4.95041 or Battle.net 3.4.95032) already running and a character loaded in game,
plus a built `d2rradar.exe` (default `<repo>\d2rradar.exe`, or pass `-Binary` pointing to a
packaged binary). Preview the plan without launching anything:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/live-acceptance.ps1 `
  -ConfirmLive -ProcessId <explicit-pid> -Character <exact-character-name> -DryRun
```

Run acceptance (start a temporary `d2rradar` child on loopback port 18765, or pass `-Listen 127.0.0.1:<free-port>`):

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/live-acceptance.ps1 `
  -ConfirmLive -ProcessId <explicit-pid> -Character <exact-character-name> `
  -Binary C:\path\to\d2rradar.exe -TimeoutSec 60
```

Safety properties:
- Requires `-ConfirmLive` (or env `D2RRADAR_LIVE_ACCEPTANCE=1`), a positive nonzero
  `-ProcessId` (never by-name attachment), and a non-empty `-Character`.
- `-DryRun` performs a read-only `Get-Process` lookup and prints the planned actions only.
- Starts with automatic profile discovery by default and verifies the selected `/profile` build against the target executable's `FileVersion`. Passing `-ProfilePath` forces one profile; its matching catalog is derived automatically unless `-CatalogPath` is also supplied.
- Checks listener host is loopback and port is free before starting its child.
- Polls only HTTP `GET` on `/health`, `/api/v1/profile`, `/api/v1/snapshot` and verifies:
  fresh attachment (`attached && !stale`), matching build, non-null `mainPlayer`, and
  `mainPlayer.name` matching `-Character` case-insensitively.
- **Never kills or stops the target process.** Cleanup in `finally` terminates ONLY the
  exact `d2rradar` child PID started by that run. Target process liveness is re-verified
  before reporting `PASS`.

A Go equivalent (`live_acceptance_test.go`) skips by default and runs only when both
`D2RRADAR_LIVE_PID` and `D2RRADAR_LIVE_CHARACTER` env vars are set. It closes only its
own memory-reader handle and never terminates the target process.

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
