# Offline profile recovery (`d2rradar-recover`)

`d2rradar-recover` is an **offline, read-only** command-line tool that inspects an unpacked PE32+ `D2R.exe` file on disk, checks its module identity against an existing runtime profile, scans bounded image sections for catalog AOB patterns, resolves supported direct/absolute and RIP-relative targets, and writes:

1. a **new candidate runtime profile JSON** (`-out`), and
2. a **machine-readable report JSON** (`-report`) listing resolved, zero-hit, ambiguous, unsupported and out-of-bounds patterns plus engine alias linkage.

> **Safety boundary — read before use**
> - The tool never opens a live process, never calls `ReadProcessMemory`/`WriteProcessMemory`, never injects or patches anything, and never auto-applies a candidate profile.
> - It **never overwrites its inputs** (`-exe`, `-profile`, `-catalog`), even with `-force`.
> - AOB byte/RIP matching proves **byte-location only**. It does **not** prove instruction semantics, dereference/access semantics (`direct` vs `pointer` vs `doublePointer`), screen-index arithmetic, or live behavior. The report always sets `"semanticVerified": false`.
> - Candidate `access`, `valueType` and layout offsets are inherited from the base runtime profile, not derived from byte patterns.

## Build

Requires Windows x64 and Go 1.25+ (stdlib only):

```bat
go test -mod=readonly ./...
go build -mod=readonly -o d2rradar-recover.exe ./cmd/d2rradar-recover
```

## Exact CLI usage

```bat
d2rradar-recover.exe ^
  -exe "C:\path\to\unpacked\D2R.exe" ^
  -profile "profiles\95041.runtime.json" ^
  -catalog "profiles\95041.catalog.json" ^
  -out "candidate.95041.runtime.json" ^
  -report "candidate.95041.recovery-report.json"
```

PowerShell (single line or backtick-continued):

```powershell
.\d2rradar-recover.exe -exe 'C:\path\to\unpacked\D2R.exe' -profile 'profiles\95041.runtime.json' -catalog 'profiles\95041.catalog.json' -out 'candidate.95041.runtime.json' -report 'candidate.95041.recovery-report.json'
```

Git-bash / POSIX shell (pass native Windows or forward-slash paths so the native `.exe` resolves them):

```bash
./d2rradar-recover.exe -exe "C:/path/to/unpacked/D2R.exe" -profile "profiles/95041.runtime.json" -catalog "profiles/95041.catalog.json" -out "candidate.95041.runtime.json" -report "candidate.95041.recovery-report.json"
```

Scan only named sections (repeatable flag or comma-separated list; default is all sections with `IMAGE_SCN_MEM_EXECUTE`):

```bat
d2rradar-recover.exe -exe "C:\path\to\D2R.exe" -profile "profiles\95041.runtime.json" -catalog "profiles\95041.catalog.json" -out "candidate.json" -report "report.json" -section .text -section .rdata
```

Replace **existing output files** (still never touches inputs):

```bat
d2rradar-recover.exe -exe "C:\path\to\D2R.exe" -profile "profiles\95041.runtime.json" -catalog "profiles\95041.catalog.json" -out "candidate.json" -report "report.json" -force
```

### Flags

| Flag | Required | Default | Meaning |
| --- | --- | --- | --- |
| `-exe` | Yes | — | Path to offline PE32+ AMD64 `D2R.exe` file (opened read-only; file size must be ≤ 1 GiB). |
| `-profile` | Yes | — | Base runtime profile JSON. Parsed and validated by the strict runtime `internal/profile` parser (unknown fields rejected). |
| `-catalog` | Yes | — | Offset catalog JSON (`profiles/95041.catalog.json` format) supplying AOB signatures and engine locators/aliases. |
| `-out` | Yes | — | New candidate runtime JSON path. Must differ from `-report` and from every input path. |
| `-report` | Yes | — | Machine-readable report JSON path. Same path protections as `-out`. |
| `-section` | No | executable sections | Section name to scan. Repeatable (`-section .text -section .data`) or comma-separated (`-section .text,.rdata`). Unknown names are an error (exit 1). |
| `-force` | No | `false` | Overwrite existing `-out`/`-report` files. **Never** permits writing over any input file (checked by clean path, symlink resolution and `os.SameFile` for hardlinks/short-path aliases, both before scanning and immediately before opening each output). |
| `-max-hits` | No | `32` | Maximum hit RVAs stored per pattern in `hitRvas` (1..4096). `hitCount` always reports the exact total match count. |

### Exit codes and which files are written

| Exit code | Condition | `-out` candidate | `-report` report |
| --- | --- | --- | --- |
| `0` | Identity matched; scan completed; candidate passes strict `profile` schema validation and **every** previously-available runtime global was uniquely resolved (`candidate.complete == true`). | Written (or overwritten with `-force`) | Written |
| `1` | Usage/flag error, missing input, malformed JSON/PE, nonexistent `-section`, output path collision with an input, existing output without `-force`, output write error, **or module identity mismatch**. | **Never written on identity mismatch or other `Recover` error** | Written when `Recover` produced a report (always for identity mismatch, where `identity.matched=false` and `identity.errors` lists reasons); otherwise not written |
| `2` | Identity matched and scan completed, but one or more previously-available runtime globals were not uniquely resolved (zero-hit, ambiguous, unsupported, no locator, out-of-bounds operand/target) and/or candidate failed strict schema validation (`candidate.complete == false`). | Written (for manual review/diffing only) | Written |

On exit `2` the candidate remains strict-schema/validation valid even when global-backed sections lose dependencies. Unresolved globals themselves are marked `unavailable` with `rva: "0x0"`, and any affected dependent surface (`unitTable`, `quests`, `waypoints`, `roster`, `hotbar`) has its unavailable global reference(s) rebound to the candidate-only fail-closed sink global `RecoveryDisabledGlobal` (listed in `candidate.disabledGlobal` and `candidate.disabledSurfaces`). `candidate.complete` remains `false`, exit is `2`, and no candidate is ever auto-applied. If a candidate cannot be made valid (for example `schemaValid == false`), it is for manual review only.

## Identity validation (fail closed)

The parser requires a Windows x64 PE (`Machine == 0x8664`, `OptionalHeader.Magic == 0x20b`, `PE\0\0` signature, `MZ` magic, bounded section table and raw data ranges, non-zero `SizeOfImage`).

Two checks run **before** any pattern scan result is applied:

1. **FileVersion token**: extracted from the PE version resource (`RT_VERSION` → `StringFileInfo` → `StringTable` → `FileVersion` string). It must be present, non-empty, and **exactly equal** to `profile.fileVersion` (e.g. `"3.4.95041"`). Multiple conflicting `FileVersion` strings in the resource are a fatal parse error. The fixed-file-info `VS_FIXEDFILEINFO` version is recorded informatively as `identity.fixedFileVersion` and is not the token.
2. **SizeOfImage**: `OptionalHeader.SizeOfImage` must exactly equal `profile.sizeOfImage`.

On mismatch or missing `FileVersion` token: exit `1`, no candidate file is written, and the report (when written) contains `identity.matched: false` plus explicit `identity.errors`. The tool **cannot** be used directly against a binary whose FileVersion or SizeOfImage differs from the base runtime profile — for a new build identity you must first provide a runtime base profile carrying that identity and candidate profile-appropriate fields; never bypass the check by editing a binary's version resource.

## Bounded section scanning and AOB syntax

- **Scanned byte span per section**: `min(VirtualSize, SizeOfRawData)` bytes from `PointerToRawData` (when `VirtualSize == 0`, `SizeOfRawData` bytes), also required to fit within `SizeOfImage`.
- Raw file padding past `VirtualSize` is **never** scanned. Matches may **not** straddle section boundaries, even if sections are adjacent.
- Default sections: all sections with `IMAGE_SCN_MEM_EXECUTE`. Use `-section` to restrict.
- Pattern syntax: whitespace-separated tokens, each `AA` (hex byte, case-insensitive), `??` or `?` (full-byte wildcard), `A?` (high nibble fixed) or `?B` (low nibble fixed).
- Limits: 1..4096 tokens, and at least one fixed nibble (`?? ??` alone is rejected). Overlapping matches are counted individually; hit RVAs in reports are sorted ascending.

## Resolution rules and pattern kinds

The tool never substitutes catalog reference RVAs (`offsetFields.rva`, `aobSignatures.value`, `expectedSiteRva`, or engine entry `rva`) for a failed or ambiguous scan. They appear in results only as `catalogRva` (with `catalogRvaEqual` comparing byte/RVA equality for `resolved` entries — again, not semantic proof).

### 1. `aobSignatures` entries

Matched against a runtime global of the **same `name`** (and reported for all entries, including non-profile ones). Only two formula grammars are accepted:

| Formula grammar | Rule kind | Computation for a unique hit at `H` |
| --- | --- | --- |
| `rva+I+disp32(@rva+D)` | `rip_relative` | `H + I + signedI32(u32 at (H + D))` (`I` 1..256, `D` 0..4096). One optional trailing `(note)` is allowed and ignored. |
| `u32@rva+D` or `u32@rva+D - K` | `direct_u32` | `u32 at (H + D)` minus optional `K`. Reads absolute/immediate 32-bit operands inside or immediately after the pattern (e.g. `u32@rva+7` for the 7-byte `UnitTable` pattern). |

- Trailing notes such as `(FIRST hit only: ...)` **never** authorize picking the first of multiple hits. A pattern with 2 hits is `ambiguous`.
- Evidence kind `struct_displacement_not_rva` is rejected (`unsupported_formula`) even if the text resembles `u32@...`, because that value is a structure displacement and must not be dereferenced as a global RVA.
- Prose or semantic formulas are rejected (`unsupported_formula`), including UI's `rva+10+disp32(@rva+6) = arrayBase + screenID; ...` and handler-prose formulas such as QuestCompletionInfo's `Computed as rva+7+disp32 at handler RVA ...`.

### 2. `engineAddressCatalog` records

- `globals`, `functionAnchors`, `siteAnchors` records **with** `locator` are scanned:
  - `locator.mode == "rip_ref"` → `RuleRIPRelative` from `dispOffset` and `dispInsnSize` (`hitRva + dispInsnSize + signedI32(...)`).
  - `locator.mode == "direct"` → `RuleAnchorDirect` (`hitRva - aobOffset`, e.g. function anchor start).
  - Unknown modes or out-of-range offsets → `unsupported_locator_mode`.
  - Engine globals with a matching name can supply a runtime global that has no `aobSignatures` entry. `functionAnchors` and `siteAnchors` results are reported for inspection only (`appliedToCandidate: false`).
- Records **without** `locator` (for example site-proof-only or hardcoded entries) get status `no_locator`; their catalog RVA is never copied.
- **`aliases`** map (`engineAddressCatalog.aliases`) is resolved with RFC 6901 JSON Pointers (`~1` → `/`, `~0` → `~`) and listed in `report.aliases`:
  - Pointer to a canonical record (`/engineAddressCatalog/<section>/<name>` for `globals`, `functionAnchors` or `siteAnchors`): `status` and `resolvedRva` mirror the canonical locator result (`reason` notes it mirrors the canonical record; aliases never create a second independent RVA override).
  - Pointer to a sub-field or non-record node (such as `.../setFlagRva`): status `unsupported_target`.
  - Unresolvable pointer: status `broken_pointer`.

### Result status values

| Status | Meaning |
| --- | --- |
| `resolved` | Exactly 1 pattern hit, supported rule, operand wholly inside one section's mapped span, target RVA in `1..SizeOfImage-1`. Only status applied to candidate globals. |
| `zero_hit` | Supported rule, 0 pattern matches. |
| `ambiguous` | Supported rule (or duplicate locator names), >1 matches. Never auto-picks first hit. |
| `unsupported_formula` | Formula prose/semantic-only or `struct_displacement_not_rva` evidence. `hitCount` is still reported. |
| `unsupported_locator_mode` | Engine locator mode not `rip_ref`/`direct` or invalid mode parameters. |
| `no_locator` | Entry/runtime global has no AOB locator in supported catalog sections. |
| `invalid_pattern` | Pattern failed syntax/anchor validation. |
| `scan_error` | Section byte retrieval failed during scan. |
| `operand_out_of_bounds` | Unique hit found, but the 4-byte disp32/u32 operand extends past the section's mapped raw span (even into a contiguous next section) or address overflows. |
| `target_out_of_bounds` | Computed target underflowed, was `<= 0` or was `>= SizeOfImage`. |

## Candidate runtime JSON rules

The candidate keeps the exact `d2rradar.runtimeProfile` JSON schema (`additionalProperties: false`, validated by round-tripping through `internal/profile.Parse` and reported in `candidate.schemaValid`):

- `build`, `fileVersion`, `sizeOfImage` and all non-global layouts stay at base profile values (identity matched them).
- **Resolved global**: `rva` updated; `access`, `valueType`, `description` preserved from base; `evidence` replaced with `"offline_aob_candidate(<source>); not_semantic_or_live_verified"` so a stale `static+live` label is never carried onto an unverified offset.
- **Previously-available global not resolved** (zero-hit, ambiguous, unsupported, no locator, operand/target out of bounds): `access` set to `"unavailable"`, `rva` set to `"0x0"`, `valueType` set to `"unavailable"`, `evidence` set to `"unresolved_offline_aob:<status>; not_live_verified"`. The old RVA is **never** silently kept.
- **Already `unavailable` globals** in the base profile: left unchanged and listed in `candidate.keptUnavailableGlobals`.
- **Disabled dependent surfaces (fail-closed without stale RVAs)**: after global mapping, recovery checks `unitTable.global`, `quests.global`, `waypoints.global`, `roster.global`, and `hotbar.persistedBaseGlobal`/`hotbar.selectorGlobal` against the candidate globals. When a referenced global is unresolved/missing/unavailable, the underlying global entry keeps `access: "unavailable"`, `rva: "0x0"` and the section reference is rebound (only for that unavailable field) to `RecoveryDisabledGlobal`. `hotbar` is disabled if **either** bank dependency fails; resolved sibling references are left intact.
- **`RecoveryDisabledGlobal` sink representation**: added to candidate `globals` only when at least one surface is disabled. It has `access: "direct"`, `rva: "0xffffffffffffffff"` (max uint64), `valueType: "unavailable"`. It satisfies existing profile/JSON-schema validation (non-zero hex RVA, known access) without borrowing an unrelated live global's address or retaining a stale RVA. In production `globalAddr`, `moduleBase + 0xffffffffffffffff` wraps to `moduleBase - 1`, which triggers the existing `addr < moduleBase` overflow guard and returns an error **before any memory read** (for every nonzero module base). Readers therefore report the surface unavailable/empty instead of reading another structure. Section `slots`/bounds are otherwise retained unchanged to satisfy schema validation; they are unreachable through the sink reference.
- **Original profile immutability**: candidate transformation runs exclusively on `prof.Clone()`. Input profile bytes, the parsed base profile, and `profiles/95041.runtime.json` on disk are never modified.

### Practical result on the shipped 95041 catalog

Because semantic/prose formulas, multi-hit patterns and un-located globals are deliberately **not** auto-recovered, running against the real 95041 catalog normally yields exit code `2` (partial candidate + report):

- Multi-hit → `ambiguous`: `Expansion` (2 hits in catalog).
- Multi-hit / semantic formula: `UI` (formula requires `screenID` semantics → `unsupported_formula`).
- No AOB locator in `aobSignatures` (or engine globals): `UIArrayBase`, `Ping`, `CharData` → `no_locator` (candidate marks them `unavailable` rather than trusting old RVAs).
- Prose site formula → `unsupported_formula`: `QuestCompletionInfo`.
- Already unavailable and preserved: `KeyBindingsOffset`, `TZ`.
- Not a profile global / non-RVA displacement: `Quests_disp_not_rva` is reported in `results` only and never written to `candidate.globals`.

Recoverable globals on clean unique hits include `UnitTable`, `GameData`, `Hover`, `RosterOffset`, `PanelManagerContainerOffset`, `WidgetStatesOffset`, `WaypointTableOffset`, `FPS`, `KeyBindingsSkillsOffset`, `QuestInfo` and `LegacyGraphics`.

## Report JSON shape (`kind: "d2rradar.recoveryReport"`, `schemaVersion: 1`)

Top-level fields:

- `semanticVerified` (`false` always) and `verificationNotice` (string reminder).
- `inputs`: `{exeSha256, exeSize, profileSha256, catalogSha256}` — SHA-256 digests binding the report to exact input bytes.
- `identity`: `{expectedFileVersion, actualFileVersion, fixedFileVersion?, expectedSizeOfImage, actualSizeOfImage, matched, errors?}`.
- `scannedSections`: array of `{name, rva, size}` (hex `rva`, byte `size` = mapped scan span).
- `summary`: `{totalResults, byStatus: {"resolved": n, ...}}`.
- `results`: array sorted by `(source, name)` of entries with `name`, `source` (`aobSignatures`, `engineAddressCatalog.globals`, `engineAddressCatalog.functionAnchors`, `engineAddressCatalog.siteAnchors` or `runtime.global`), optional `profileGlobal`/`role`/`kind`, `status`, exact `hitCount`, sampled `hitRvas`, `resolvedRva` (only when `resolved`), reference `catalogRva`/`catalogRvaEqual?`, `appliedToCandidate`, and `reason?`. Formula parameters `dispOffset`, `insnSize`, `aobOffset` are also emitted when applicable.
- `aliases`: array of `{alias, pointer, canonicalName?, targetSource?, status, resolvedRva?, reason?}`.
- `candidate`: `{appliedGlobals, unresolvedGlobals, keptUnavailableGlobals?, disabledSurfaces?, disabledGlobal?, schemaValid, validationError?, complete}` — `disabledSurfaces` is a deterministic surface-sorted array of `{surface, dependencies}` where `surface` is one of `unitTable`, `quests`, `waypoints`, `roster`, `hotbar` and `dependencies` lists the unavailable global name(s) that caused that surface to be disabled (`dependencies` for hotbar is sorted and deduplicated). `disabledGlobal` is `"RecoveryDisabledGlobal"` whenever `disabledSurfaces` is non-empty. `complete` is `true` only when `schemaValid` is `true` and `unresolvedGlobals` is empty.

Quick inspection with PowerShell:

```powershell
$r = Get-Content -Raw candidate.95041.recovery-report.json | ConvertFrom-Json
$r.identity
$r.summary.byStatus
$r.results | Where-Object status -ne 'resolved' | Select-Object name, source, status, hitCount, reason
```

## Limitations

1. **No semantic or live verification**: a unique byte pattern can still land on an unrelated look-alike instruction, and resolved offsets are not proven to represent the same game object/field. Independent reverse engineering and controlled live verification are required before promoting a candidate into `profiles/`.
2. **Strict identity match**: a binary with a different FileVersion or SizeOfImage is rejected by design. Operators must first establish a base runtime profile for the new identity; this tool does not invent layout offsets, pointer dereference chains, stats/skill IDs, or menu indices.
3. **Formula subset only**: formulas requiring constant offsets outside the accepted grammar (e.g. UI `screenID` arithmetic or array-base minus `0x0A`), first-hit-only prose, and `siteProofs` byte-sequence verification are intentionally not auto-applied.
4. **Disk vs runtime image**: on-disk section bytes are compared and mapped via `VirtualSize`/`SizeOfRawData`; packed/protected binaries whose disk `.text` differs from the unpacked memory image must be unpacked to an offline file before recovery.
