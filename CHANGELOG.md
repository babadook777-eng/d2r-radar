# Changelog

All notable changes to this project are documented in this file.

## [Unreleased]

### Added — release and quality infrastructure

- **Windows CI** (`.github/workflows/ci.yml`):
  - Blocking gates: `gofmt` cleanliness, `go vet -mod=readonly ./...`,
    `go test -mod=readonly -count=1 ./...` (including Go client example tests and live
    opt-in test skip check), and `go build -mod=readonly`.
  - Staticcheck `2025.1.1` job (`-checks=inherit,-ST1005`); `ST1005` is excluded because
    two pre-existing production error strings are capitalized and production code was
    intentionally left untouched.
  - Advisory (`continue-on-error: true`) `govulncheck@v1.1.4` job: local runs against
    `go1.25.3` reported multiple Go standard-library advisories fixed only in later
    patch/minor releases, which would otherwise make CI permanently red.
  - Advisory Windows `go test -race` job that enables `CGO_ENABLED=1` and runs when a
    MinGW-compatible `gcc` is present (logs a warning and skips cleanly when absent).
  - Offline AOB parser fuzz smoke step, Python/JS example test runs, and end-to-end
    packaging/live-harness safety tests.
- **Windows release packaging** (`scripts/package-release.ps1`): deterministic
  `d2rradar.exe` + `runtime/`, `catalog/`, `schema/`, `profiles/`, `docs/`, `LICENSE`,
  `version.json`, and SHA-256 `SHA256SUMS`, archived as a byte-reproducible `.zip` with
  `.zip.sha256` sidecar. No hardcoded local or personal paths.
- **API client examples** (`examples/python`, `examples/javascript`, `examples/go`):
  stdlib-only, loopback-only clients covering snapshot queries, `mainPlayer` selection
  (never guessing from player-category `units`), `stale:true` preservation, typed
  `503 snapshot_unavailable` handling, retry-until-fresh helpers, and SSE parsing plus
  SSE framing synthesized from snapshot polling. Includes README documenting the fact
  that the built-in server has JSON polling routes only (no native SSE route) and no CORS.
- **Opt-in live acceptance** (`scripts/live-acceptance.ps1` and root
  `live_acceptance_test.go`): require explicit PID and character plus opt-in flag/env,
  use read-only HTTP GETs / memory reads, support `-DryRun`, and never kill the target
  process (cleanup terminates only the spawned `d2rradar` child PID).
- **Fuzz tests and offline AOB tool**:
  - `scripts/aobcheck`: offline catalog `patternHex` validator/scanner with unit and
    fuzz tests.
  - Runtime profile JSON strict parse/validation and `ParseHex` fuzz targets.
  - Stat/state decoding and list-bound fuzz targets, plus synthetic-arena
    `Snapshot` traversal fuzzing covering pointer chains, cycles, stats, states, and
    skills (with a non-fuzz seed-traversal assertion).
