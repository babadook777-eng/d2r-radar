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

## AOB and cold-page evidence

The live `.text` scan read 2,879 of 5,595 pages. The remaining 2,716 pages were committed `MEM_IMAGE` pages with `PAGE_NOACCESS`; RPM returned `ERROR_PARTIAL_COPY`. These are **cold/unreadable pages, not missing code**. Patterns and RIP displacement bytes were evaluated only when fully readable.

- 13 runtime AOB anchors were selected, including the documented multi-hit UI semantic anchor.
- `GameData` and `WidgetStatesOffset` have live runtime evidence but no direct AOB claim in this profile. `WidgetStatesOffset` is also consistent with the verified `GameCtx + 8` invariant.
- The engine address catalog retains only unique live AOB mappings: 11 globals, 54 function anchors, and 2 site anchors, with 70 JSON Pointer aliases. Unresolved, ambiguous, and cold-page-only candidates are omitted.
- Function and site RVAs are documentation anchors only. The reader never calls, hooks, patches, or writes them.

Offline section comparison also showed why a blanket `.data + 0x1000` rule is unsafe for unrelated globals: pointer cross-references include `+0x1010` and other deltas. The runtime table above was therefore validated individually.

## Published artifact identity

Only hashes and sizes are published; game executables and memory dumps are not included in the repository or release archives.

| Artifact | SHA-256 | Size |
| --- | --- | ---: |
| Battle.net client executable | `a04cfaeee9890ed0215c8ab68b6b9c0f8d5cfdef3bc81119b8ccdc3bb4d2f30d` | 32,180,944 bytes |
| Live text buffer, including marked cold-page placeholders | `dd9cfac0d4f4430562bd64c5386b0208d1acb5db6dde00af032916d994c0ac6e` | 22,916,544 bytes |

Machine-readable values and evidence are in [`profiles/3.4.95032.catalog.json`](../profiles/3.4.95032.catalog.json); the reader consumes [`profiles/3.4.95032.runtime.json`](../profiles/3.4.95032.runtime.json).
