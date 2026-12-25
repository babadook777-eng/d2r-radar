# Battle.net D2R 3.4.95032 offsets and verification

## Scope

This document covers the Battle.net Windows x64 client with PE `StringFileInfo FileVersion` **3.4.95032**. The Steam **3.4.95041** profile is documented separately in [OFFSETS_3.4.95041.md](OFFSETS_3.4.95041.md).

Both runtime profiles are discovered automatically from `profiles/*.runtime.json`. The reader tries validated candidates and selects the profile whose module identity matches the attached process. No version flag is required for normal use.

## Module identity

| Field | Value |
| --- | --- |
| `build` / `fileVersion` | `3.4.95032` |
| `processName` | `d2r.exe` |
| `moduleName` | `D2R.exe` |
| Preferred static `ImageBase` | `0x140000000` |
| Runtime `SizeOfImage` | `0x279C000` |
| `.text` | RVA `0x1000`, virtual size `0x15DADC0` |
| `.rdata` | RVA `0x15DC000`, virtual size `0x3AE5C2` |
| `.data` | RVA `0x198B000`, virtual size `0xC98141` |

Runtime addresses always use `VA = actualModuleBase + RVA`; the preferred static image base is never hardcoded into live reads. An identity mismatch fails closed.

## Runtime RVA mapping

Every nonzero runtime RVA used by the 3.4.95032 reader is **0x1000 above** the corresponding 3.4.95041 value. This is a verified property of these specific globals, not a license to shift every address in `.data` indiscriminately.

| Global / data | 3.4.95041 | 3.4.95032 |
| --- | ---: | ---: |
| `UnitTable` | `0x1EBD5F0` | `0x1EBE5F0` |
| `UI` | `0x1ECD2E2` | `0x1ECE2E2` |
| `UIArrayBase` | `0x1ECD2D8` | `0x1ECE2D8` |
| `Hover` | `0x1E11220` | `0x1E12220` |
| `Expansion` / `Ping` | `0x1E10688` | `0x1E11688` |
| `FPS` | `0x1D6F5B4` | `0x1D705B4` |
| `LegacyGraphics` | `0x1EDA11E` | `0x1EDB11E` |
| `RosterOffset` | `0x1ED3900` | `0x1ED4900` |
| `PanelManagerContainerOffset` | `0x1E27FE0` | `0x1E28FE0` |
| `WidgetStatesOffset` | `0x1EF5918` | `0x1EF6918` |
| `WaypointTableOffset` | `0x1D6F5E0` | `0x1D705E0` |
| `KeyBindingsSkillsOffset` | `0x1E114F0` | `0x1E124F0` |
| `QuestInfo` | `0x1ED9F78` | `0x1EDAF78` |
| `QuestCompletionInfo` | `0x1ED9F80` | `0x1EDAF80` |
| `CharData` | `0x1E147D8` | `0x1E157D8` |
| `GameData` | `0x25D3040` | `0x25D4040` |
| `SkillBindingsSelector` | `0x1EBD4B7` | `0x1EBE4B7` |
| `keyBindings.blobRva` | `0x19E85E4` | `0x19E95E4` |

`KeyBindingsOffset` and `TZ` remain zero-value sentinels and are not read as RVAs.

The `Quests` instruction displacement is `0x1EDB029`. It is a displacement artifact, **not** an RVA to dereference.

## Structure compatibility

The following are unchanged from 3.4.95041 and are stored explicitly in the 3.4.95032 runtime/catalog pair:

- UnitTable category stride, bucket counts, traversal links, and unit field offsets;
- path, stat-list, skill-list, state-mask, inventory, and item layouts;
- stat IDs/names, skill IDs/names, area/monster/object/item display tables;
- quest slots, waypoint order, roster links, map-seed chain, hotbar records, keybinding records, and mercenary decoding.

Live read-only acceptance observed the main player, units, vitals, named stats and skills, inventory, mercenary, quests, roster, map seed, hotbar, and 59 keybindings. Later automatic-profile acceptance also confirmed build/profile/catalog switching on a running Battle.net client. Optional pointers can be legitimately unavailable during lifecycle transitions; check snapshot `warnings` and `stale` rather than treating an absent optional value as zero.

## Unpacking and AOB evidence

The packed client and loader were analysed read-only. The actual 16 KiB Eidolon pad was located in `D2R_loader.dll` at file offset **`0x2206E40`**, rather than assumed from 3.4.95041. Its correctness was pinned by independent `.pdata` prologue scoring and by `C XOR P` matches against live plaintext pages.

- All **5,595/5,595** `.text` pages were decrypted over 4,096 cyclic windows per page. The minimum window margin was `0.4529`; no page emitted an entropy/margin warning.
- The resulting text is byte-identical to live plaintext on **2,879/2,879** previously readable pages (11,792,384 bytes). Cold-page placeholders were never used as ground truth.
- Strict chain-aware `.pdata` function decode coverage is **97.02%**; whole-text entropy is `6.519851`. Residual non-decoding stubs occupy 25,621 bytes (`0.112%` of `.text`) and are listed as analysis limits, not presented as valid anchors.
- All **15 runtime AOB signatures** resolve in the full text, including `GameData`, `WidgetStatesOffset`, and the documented multi-hit UI semantic anchor.
- The engine address catalog is complete: **31 globals, 79 function anchors, 13 site anchors, and 118 JSON Pointer aliases**. 110 canonical records have unique full-text AOB proofs, 5 have instruction-aware masked RIP/rel32 proofs, and 8 shared-engine globals have targeted string/xref proofs. Seventy-eight also have exact live AOB agreement.
- Of 132 usable AOBs in the broader 153-entry reference profile, **129 are unique**. The previously unexplained 51 cold-page misses are all resolved statically. Remaining records were recovered through targeted masked/xref analysis rather than omitted or guessed.
- Function and site RVAs are documentation anchors only. The reader never calls, hooks, patches, or writes them.

The first live scan treated 2,716 `PAGE_NOACCESS` pages as cold/unknown, not missing code. Full static unpacking subsequently explained those pages. Avoid the residual non-decoding ranges recorded in the analysis report when creating new anchors or hooks.

Offline section comparison also showed why a blanket `.data + 0x1000` rule is unsafe for unrelated globals: pointer cross-references include `+0x1010` and other deltas. Every address in the catalog was therefore derived individually, even where the final delta happens to be `+0x1000`.

## Published artifact identity

Only hashes and sizes are published; game executables, loaders, and memory dumps are not included in the repository or release archives.

| Artifact | SHA-256 | Size |
| --- | --- | ---: |
| Battle.net client executable | `a04cfaeee9890ed0215c8ab68b6b9c0f8d5cfdef3bc81119b8ccdc3bb4d2f30d` | 32,180,944 bytes |
| `D2R_loader.dll` | `fc173134640a5f69fd660a1bbb4f95fc0e0969e590bfbf037d67a2ccc60e4093` | 40,552,656 bytes |
| Fully decrypted analysis text | `1cca3ecb84ace1ebe0c2fde149a2d7938bbdd0a6a15eadc80e3640f1a6246b12` | 22,916,544 bytes |
| Analysis-only unpacked PE | `befa2da00594b25c24c1b89c5a5d113444d76c9ebda483ac87edd503e4696b88` | 32,180,944 bytes |

Machine-readable values and evidence are in [`profiles/3.4.95032.catalog.json`](../profiles/3.4.95032.catalog.json); the reader consumes [`profiles/3.4.95032.runtime.json`](../profiles/3.4.95032.runtime.json).
