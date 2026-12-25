# D2R 3.4.95041 / 3.4.95032 structures, layouts, and pointer chains

All offsets below are relative to their stated base pointer, and global addresses in JSON are **RVAs** from the `D2R.exe` module base (`VA = moduleBase + rva`). The companion machine-readable sources are the Steam [`3.4.95041.runtime.json`](../profiles/3.4.95041.runtime.json) / [`3.4.95041.catalog.json`](../profiles/3.4.95041.catalog.json) and Battle.net [`3.4.95032.runtime.json`](../profiles/3.4.95032.runtime.json) / [`3.4.95032.catalog.json`](../profiles/3.4.95032.catalog.json) pairs. Both share the structure layouts below while keeping version-specific RVAs in their own profiles.

## Runtime scope versus catalog reference layouts (read this first)

This document describes two overlapping sets of layouts; keep them distinct:

- **Consumed by the current runtime reader (`internal/reader`):** UnitTable walk and unit header (`0x1C0`-byte header read), player name/inventory flags, dynamic/static path coordinates, player `area` chain, `StatListEx` stat records (full list then base fallback) and 6-word state bitset, `SkillList` records and bound left/right skills, item `ItemData` (`0xB8` bytes) classification/ownership/socket linking, `QuestInfo` 96-byte flags, waypoint mask structure, party roster linked list, map-seed reverse hash chain, the `138 x 0x0A` key-binding action table, active 16-slot hotbar bank, mercenary `hasMerc` byte and monster candidate scan, `Hover`, `Ping`, `Expansion`, `FPS`, `LegacyGraphics`, and UI menu byte flags. For each of these, the JSON field projection, `omitempty`/nullability rules, and exact warning strings are given below and field-by-field in [API.md](API.md).
- **Catalog native reference only (NOT read by `internal/reader` and NOT emitted in HTTP DTOs):** monster elite/type byte details, object `unitDataPtr+8` InteractType/DestArea/ShrineType byte, object owner C-string at `+0x34`, shrine unaligned-pointer research notes, `CharData`/`CharDataAlt` character metadata array, UI Panel tree (`PanelManagerContainerOffset`), `WidgetState` hash-map lookup, `LastGameName`/`LastGamePass`/`JoinCharacterNameObject` string objects, key state bitset, item modifier linked-list merge chain at `StatListEx+0x90`, and DataTables manager/row layouts (`sharedEngineStructures`). These sections remain documented as static layout references; they are never dereferenced or called by the reader.

**Evidence and live-proof boundary (summary; full matrix in [SOURCES.md](SOURCES.md)):** static binary offsets and all decoders below are covered by deterministic synthetic memory-arena tests. Integrated live HTTP acceptance observed core reads plus inventory/equipment, mercenary, quests, waypoints, single-player roster, internally hash-verified mapSeed, left/right skills, hotbar and keybindings. Death/corpse, live socket linking, shared-stash page edge cases and multiplayer roster nodes remain static + synthetic only; mapSeed was not compared with an external seed display.

## Reader safety rules (apply to every structure)

- Use query/read process access and exact-size `ReadProcessMemory`. Never write memory, hook functions, inject modules, or send input.
- Reject pointers below `0x10000` (`tables.itemConstants.minValidPtr`). For module-static addresses also verify against `SizeOfImage` (`0x279B000`); heap pointers are validated by pointer floor, bounded length, and successful exact read.
- Require exact read length. A partial read is an explicit error, not zero-filled valid data.
- Bound every linked list and pointer graph in the runtime reader: UnitTable buckets `<= maxNodesPerBucket` (`512` nodes per bucket with `unitType` check), main-player scan `<= 1024` type-0 records, worker snapshot total unit cap `1024`, item walk `<= items.maxItems` (`2048`), mercenary monster scan `<= mercenary.maxMonsterScan` (`2048`), skill nodes `<= skills.maxNodes` (`256`, plus cycle guard in the walk), stat record count `1..maxCount` (`0x800` = `2048`), roster nodes `<= roster.maxNodes` (`64`, with visited-set cycle detection). Catalog-only reference structures (such as panel trees) carry additional documented bounds (`depth <= 16`, nodes `<= 4096`, widget chain `<= 64`) that are not traversed at runtime.
- Bound C-strings and read strings by declared length when the format specifies length (for example `LastGame` string objects). Distinguish **inline** C-strings (bytes live at `base + offset`) from **pointer** C-strings (`ptr = u64[base + offset]`, bytes at `ptr`).
- Fail closed on live module size mismatch: runtime attach requires Toolhelp `SizeOfImage == profile.sizeOfImage` (`0x279B000`) and selects process by explicit PID or profile `processName` (`d2r.exe`). Target `FileVersion` label is `"3.4.95041"` in the versioned profile identity. Snapshots are non-transactional: report `capturedAt` and read errors; a missing unit in a partial/stale read does not prove the unit left the game.

## UnitTable and common unit header

- Base global `UnitTable` RVA: `0x1EBD5F0`. Category `c` bucket array is at `moduleBase + baseRva + c*0x400` (`128` `u64` bucket heads per category, category stride `1024` bytes, pointer size `8`).
- Chain per bucket: `head = u64[moduleBase + baseRva + category*0x400 + slot*8]`; while `head != 0`: process unit and advance `next = u64[unit + 0x158]`.
- Unit types (`unitType` `u32 @ +0x00`): `0` player, `1` monster, `2` object, `4` item, `5` entrance. Category `3` (missile) is marked `unused` in this profile.


| Category label | Bucket base RVA |
| --- | --- |
| player0 | 0x1EBD5F0 |
| monster1 | 0x1EBD9F0 (UnitTable+1024) |
| object2 | 0x1EBDDF0 (UnitTable+2048) |
| missile3 | unused |
| item4 | 0x1EBE5F0 (UnitTable+4096) |
| entrance5 | 0x1EBE9F0 (UnitTable+5120) |


Unit header fields (`structs.Unit`; the runtime reader reads an exact `unit.readSize` = **`0x1C0` (448) bytes** per unit from `unit` address before extracting fields, so fields up to `+0x1AE` are in-bounds; catalog `itemUnitReadSize` `144` is a separate reference constant):


| Field | Offset | Type | Notes |
| --- | --- | --- | --- |
| unitType | 0x00 | u32 | 0 player,1 monster,2 object,4 item,5 entrance |
| txtFileNo | 0x04 | u32 | Monsters: NPC txt id. Objects: mask & 0xFFFF. Items: NATIVE item row id -> map via canonical table (RoTW shifted IDs!). |
| unitID | 0x08 | u32 | — |
| mode | 0x0C | u32 | — |
| unitDataPtr | 0x10 | u64 pointer | Interpretation depends on unitType (see UnitData variants) |
| pathPtr | 0x38 | u64 pointer | — |
| statsListExPtr | 0x88 | u64 pointer | — |
| inventoryPtr | 0x90 | u64 pointer | — |
| skillListPtr | 0x100 | u64 pointer | — |
| nextUnit | 0x158 | u64 pointer | — |
| class | 0x17C | u32 | — |
| isCorpse | 0x1AE | u8 | — |
| stashOrderKey | 0xD8 | u64 | Read on pseudo-player units having Sharedstash state 186; used to order shared stash gold/page lookup |


### Main player selection

Configured character name has priority (case-insensitive `EqualFold` on `Unit.Name`, `UnitID != 0`); native inventory flags are the fallback. With profile `mainFlags` (`legacyValue: 3`, `mask: "0x2"`, `flag30Offset: "0x30"`, `flag70Offset: "0x70"`):

- Both flag words are read relative to **`inventoryPtr` (`u64[unit + 0x90]`)**, NOT `unitDataPtr`: `flag30 = u16[inventoryPtr + 0x30]` and `flag70 = u16[inventoryPtr + 0x70]`. Both are read whenever `inventoryPtr != 0` (the reader does not gate `flag70` on expansion).
- Fallback eligibility requires `UnitID != 0` and `inventoryPtr != 0`. `isNativeMain(f30, f70)` is true iff `int(f30) == legacyValue || int(f70) == legacyValue` (`== 3`, not `> 0`) **OR** `(f30 & mask) != 0 || (f70 & mask) != 0` (bit `0x2`).

Caveat from prior live observations on 3.4.95041: a live main unit can have inventory flag `0x30` equal to `7` (which has bit `0x2` set and satisfies the mask rule) and corpse byte `3` (which fails strict player `isCorpse` byte `== 1`), while other type-0 records have corpse byte `1`. Passing `-character` (exact character name) is the most deterministic selector. `mainPlayer` selection requires `UnitID != 0` (plus name/inventory rules), not nonzero `x`/`y`/`area`; readiness for `client.inGame` is checked separately (`x > 0 && y > 0 && area != 0`).

## UnitData and type-specific layouts

`unitDataPtr` is `u64[unit + 0x10]`; interpret it according to `unitType`.

### Player (`unitType == 0`)

- **Player name is an INLINE C-string at `unitDataPtr` itself** — do **not** dereference the bytes as another pointer. Bound name length (e.g. `64` bytes, NUL-terminated).
- Inventory/main-player flags: `flag30` (`u16` at `inventoryPtr + 0x30`) and `flag70` (`u16` at `inventoryPtr + 0x70`) relative to the inventory block pointed to by `u64[unit + 0x90]` (both read whenever `inventoryPtr != 0`). Player corpse byte is at `unit + 0x1AE` and requires exact value `1` plus non-null `inventoryPtr` and `x > 0, y > 0` for `isCorpse: true`.

### Monster (`unitType == 1`)

Corpse flag for monsters (`u8[unit+0x1AE] != 0` -> `isCorpse: true`) is surfaced in `Unit.isCorpse`. The reader also maps `name` from profile `display.monsters[txtFileNo]` (751 mapped monster rows; `""` when unmapped) and `modeName` from `display.npcModes[mode]`. Monster `area` is left `0` in the DTO (`area` chain is only read for type-0 players).

Catalog native reference only — elite/type byte `u8[unitDataPtr + 0x1A]` (not projected into `Unit` DTO):

| Flag value | Meaning |
| --- | --- |
| 10 | SuperUnique |
| 4 or 12 | Champion |
| 8 | Unique |
| 16 | Minion |
| other | None (note: flag value 4 maps Champion per case 1<<2) |


Corpse handling in the current reader and API: type-1 units with `isCorpse: true` are **kept** in stored `units` and returned by default (`corpses=true`). Consumers exclude them with `?corpses=false` on `/api/v1/snapshot` or `/api/v1/units`, or via the dashboard's default-checked "hide corpses" filter. `activeOnly=true` retains monsters with valid nonzero coordinates even when their stored `area` is unresolved (`0`).


### Object and entrance (`unitType == 2` / `5`)

- Object check: `unitType == 2`; object `txtFileNo` mask: `raw u32 @unit+0x04 & 0xFFFF` (object ID is `& 0xFFFF`, unlike native item row IDs).
Runtime projection for types `2` and `5`: `txtFileNo` is masked `& objectTxtMask` (`0xFFFF`) for type `2`; `x`/`y` use static path offsets (`+0x10`/`+0x14`); `area` is `0`; `name` is `display.objects[txtFileNo]` for type `2` (587 mapped rows, `""` if unmapped) and `""` for type `5`; `modeName` maps `display.objectModes[mode]` for type `2` and is omitted for type `5`.

Catalog native reference only (not read by `internal/reader`, not in DTOs):
- `u8[unitDataPtr + 0x08]`: overloaded InteractType / DestArea (for portal-named objects) / ShrineType byte.
- Owner inline C-string at `unitDataPtr + 0x34` (max 32 bytes).
- Mode interpretation: `mode == 0` idle, `mode == 2` opened (e.g. portal opened); see `display.objectModes` (`0: Idle`, `1: Operating`, `2: Opened`, ...).
- An unaligned `u64` read at `unit + 0x0A` as a shrine gate is an unproven legacy research note and is never read by `d2rradar`.

### Item (`unitType == 4`)

The `ItemData` read size on 3.4.95041 is `0xB8` (`184`) bytes, versus legacy `144` (`0x90`) — legacy `144` (`0x90`) bytes is too short for `stackQuantity` at `+0x9C`. Use signed interpretation for signed fields (`i32`/`i16` read from LE integers).


| Field | Offset | Type | Rule / note |
| --- | --- | --- | --- |
| quality | 0x00 | u32 | — |
| ownerNPC | 0x0C | u32 | 0xFFFFFFFF = vendor/no-owner sentinel; 2..N+1 shared page encoding |
| flags | 0x18 | u32 | — |
| uniqueSetID | 0x34 | i32 (read Uint32 cast to int32) | — |
| rarePrefix | 0x42 | i16 (read Uint16) | — |
| rareSuffix | 0x44 | i16 | — |
| magicPrefixes | 0x48 | 3 x i16 (u16 LE each) | — |
| magicSuffixes | 0x4E | 3 x i16 (u16 LE each) | — |
| equipSlotTag / equipSlot | 0x54 | u16 | runtime `equipSlotOffset` `0x54`, profile `equipSlotTag` `0xFF00`: `bodyLocation` emitted iff `tag != 0 && (v & tag) == tag` (i.e. `(v & 0xFF00) == 0xFF00`), then low byte `0x01..0x0C` maps to snake_case `bodyLocation` string (omitted otherwise) |
| invPage | 0x55 | u8 | `0` = inventory, `3` = cube, `4` = RoTW category/advanced tab candidate (HD rules); other values on main-owned `itemLoc==0` classify as `stash` (`page` reported as raw `invPage` for belt/equipped/cursor/vendor, `0` for main `inventory`/`cube`/`stash`) |
| stackQuantity | 0x9C | u8 | read by runtime reader **only** for RoTW category-tab items (`gems_tab`/`materials_tab`/`runes_tab`) and emitted as `stackQuantity` (otherwise `*uint8` stays nil and is omitted by `omitempty`); 184-byte (`0xB8`) read covers `0x9D` minimum |
| itemExtraData | 0xA0 | u64 pointer | runtime `extraDataOffset` `0xA0`, `extraParentUnitOffset` `0x08`: for `itemLoc == 6` (socket): `extra = u64[ItemData+0xA0]`; if `extra >= 0x10000` `parentUnit = u64[extra+0x08]`; if `parentUnit >= 0x10000` `parentUnitID = u32[parentUnit + 0x08]` (unitID header field) |


Item location `itemLoc`:

| Value | Meaning |
| --- | --- |
| 0 | inventory/stash/shared/cube/vendor/category by rules below |
| 1 | equipped (or merc if flags&0x800000) |
| 2 | belt |
| 3 | ground |
| 4 | cursor |
| 5 | ground (dropping) |
| 6 | socket |


Body slot map (`bodySlotName(equipSlot, equipSlotTag)` when `(equipSlot & 0xFF00) == 0xFF00`; these exact **snake_case strings** are emitted in JSON `Item.bodyLocation` — not the PascalCase labels used in some older notes):

| Slot low byte | JSON `bodyLocation` value |
| --- | --- |
| 0x01 | `head` |
| 0x02 | `neck` |
| 0x03 | `torso` |
| 0x04 | `left_arm` |
| 0x05 | `right_arm` |
| 0x06 | `left_ring` |
| 0x07 | `right_ring` |
| 0x08 | `belt` |
| 0x09 | `feet` |
| 0x0A | `gloves` |
| 0x0B | `left_arm_secondary` |
| 0x0C | `right_arm_secondary` |

When `(equipSlot & 0xFF00) != 0xFF00` or low byte is outside `0x01..0x0C`, `bodySlotName` returns `""` and the `bodyLocation` key is **omitted** (`omitempty`). Note also that `bodyLocation` is computed by the same rule on all `Item` structs (including socket children or belt items when tag bits match), not only `itemLoc == 1` equipped items.


Item flag bits:

| Flag | Bit value |
| --- | --- |
| HasBeenEquipped | 0x1 |
| IsInSocket | 0x8 |
| Identified | 0x10 |
| IsBroken | 0x100 |
| HasSockets | 0x800 |
| VendorOrTrade | 0x2000 |
| IsEar | 0x10000 |
| IsStartItem | 0x20000 |
| Ethereal | 0x400000 |
| MercEquipped | 0x800000 |
| IsNamed | 0x1000000 |
| IsRuneword | 0x4000000 |


#### Runtime `classifyItemLocation` rules (exact code order)

`itemLoc` in the `Item` DTO is the item unit's `mode` (`Unit.mode`). `ownerNPC` is the raw `u32` at `ItemData + 0x0C` (exposed in JSON as `ownerNpc`, `4294967295` for `0xFFFFFFFF`). `legacyGraphics` passed to classification is `client.legacyGraphics` (or `false` HD default if `client.legacyGraphics` was `null`). `maxPages = items.maxSharedPagesHD` (`5`) when `!legacyGraphics`, else `items.maxSharedPagesLegacy` (`3`).

Main-owner predicate `isMainItemOwner(ownerNPC, mainID, mainName, configuredName)` in **strict order**:
1. `mainID != 0 && ownerNPC == mainID` → `true`.
2. `configuredName != ""` (`-character` set) `&& mainID != 0 && strings.EqualFold(mainName, configuredName)` → `false` (returns early; does not fall through to `ownerNPC == 1`).
3. Otherwise → `ownerNPC == 1` (fallback sentinel owner). Exact `UnitID` match also accepts `mainID == 1`. For `itemLoc == 1` (equipped/merc), `isMain` is checked **before** the mercenary flag check.

Shared-stash pseudo-player page map (`sharedPages`): type-0 player records having state `186` (`items.sharedStashStateId`) in `stateIds` have their `u64[unit + items.stashOrderOffset]` (`+0xD8`) read (failure adds `"shared stash order key read failed"` and skips that pseudo record). They are sorted by that order key ascending (tie-break `unitId` ascending) and the first `maxPages` entries map `unitID -> index + 1` (`1..maxPages`).

Ordered rules inside `classifyItemLocation` (returning `Location`, `Owner`, `Page`, and for category tabs `CategoryTab`):

1. **`itemLoc == 0` — category tab first:** if `!legacyGraphics && code != "" && ownerNPC == items.vendorOwnerNpc` (`0xFFFFFFFF`) `&& (flags & items.vendorFlag) == 0` (`vendorFlag = 0x2000`) `&& invPage == items.invPageCategory` (`4`) and `code` is a key in the 91-entry `items.rotwCategoryCodes` map → `Location` is that map value (`gems_tab`, `materials_tab`, or `runes_tab`), `Owner` `""`, `Page` `0`, `CategoryTab = true` (triggers `stackQuantity` read at `+0x9C`). Goes into `mainPlayer.inventory`.
2. **`itemLoc == 0` — shared stash direct numeric owner:** else if `ownerNPC >= 2 && uint64(ownerNPC) <= uint64(maxPages+1)` → `Location: "shared_stash"`, `Owner: "shared"`, `Page: int(ownerNPC) - 1` (`1..maxPages`). Goes into `inventory`.
3. **`itemLoc == 0` — shared stash pseudo-player map:** else if `ownerNPC` is a key in `sharedPages` → `Location: "shared_stash"`, `Owner: "shared"`, `Page` = mapped value (`1..maxPages`). Goes into `inventory`.
4. **`itemLoc == 0` — vendor:** else if `(flags & 0x2000) != 0 && ownerNPC == 0xFFFFFFFF` → `Location: "vendor"`, `Owner: "vendor"`, `Page` = raw `invPage`. Built into temporary `entries` (can hold linked sockets), but `"vendor"` is **not** in `personalLoc` and is **filtered out of all three output slices** (`inventory`, `equippedItems`, `mercenary.equipped`).
5. **`itemLoc == 0` — main-owner storage:** else if `isMain()` → `invPage == invPageInventory` (`0`) gives `Location: "inventory"`, `invPage == invPageCube` (`3`) gives `Location: "cube"`, and any other `invPage` gives `Location: "stash"` — all with `Owner: "player"`, `Page: 0`. All three go into `inventory`. If not `isMain()` (and matched none of rules 1-4), classification returns `false` and the item is **skipped**.
6. **`itemLoc == 1` (equipped/merc):** `isMain()` → `Location: "equipped"`, `Owner: "player"`, `Page` = raw `invPage` → goes to **`equippedItems`**. Else if `(flags & items.mercFlag) != 0` (`0x800000`) → `Location: "mercenary"`, `Owner: "mercenary"`, `Page` = raw `invPage` → collected as `mercEquipped` for **`mercenary.equipped`**. Else skipped.
7. **`itemLoc == 2` (belt):** `isMain()` → `Location: "belt"`, `Owner: "player"`, `Page` = raw `invPage` → goes into **`inventory`** because `"belt"` **is** in `personalLoc` (belt items are not in `equippedItems`). Non-main belt skipped.
8. **`itemLoc` `3` or `5` (ground):** unconditional → `Location: "ground"`, `Owner` `""`, `Page` = raw `invPage`. Added to `entries` (so it can serve as a socket parent in `parentIdx` if `unitId` matches), but `"ground"` is **not** in `personalLoc`, so ground items (and sockets attached only to a ground parent) are **not emitted** in any output array.
9. **`itemLoc == 4` (cursor):** unconditional (no owner filter on cursor) → `Location: "cursor"`, `Owner` `""`, `Page` = raw `invPage`. `"cursor"` **is** in `personalLoc` → included in **`inventory`**.
10. **`itemLoc == 6` (socket):** never appended directly to `entries`. Resolves parent via `ItemData+0xA0` (`extraDataOffset`) → `+0x08` (`extraParentUnitOffset`) → parent `unitId` at header `unitID` offset (`0x08`) (each pointer must be `>= 0x10000` and each read must succeed; failures silently skip linking that socket child without a dedicated per-socket warning). Buffers `(item, posX = item unit static X)` in `socketChildren[parentUID]` and continues.
11. Any other `itemLoc` → classification returns `false` (skipped).

**Output assembly and socket linking:**
- `parentIdx[it.UnitID]` records the first index of each non-socket item in `entries` (`if _, exists := parentIdx[it.UnitID]; !exists`). After the walk, each `socketChildren[parentUID]` group whose `parentUID` is in `parentIdx` is stably sorted by `posX` (socket static X) ascending and assigned to `entries[idx].Sockets` (child `Location` stays `"socket"`, `StackQuantity` stays nil). Sockets attached to a skipped/filtered-out parent (or a `ground`/`vendor` entry excluded from final slices) are not emitted. Sockets' own `sockets` field is never populated recursively.
- Final slices (each sorted by `Item.UnitID` ascending):
  - `equippedItems` ← all `Location == "equipped"` entries.
  - `mercEquipped` ← all `Location == "mercenary"` entries (fed to `MercenaryInfo.equipped`, omitted there when empty).
  - `inventory` ← entries whose `Location` is in `personalLoc` = `{"inventory", "cube", "belt", "stash", "shared_stash", "gems_tab", "materials_tab", "runes_tab", "cursor"}`. So `mainPlayer.inventory` intentionally includes **belt and cursor items** in addition to backpack, cube, personal stash, shared stash, and the three category tabs — it is not restricted to the 10x4 backpack grid.
- `Item` DTO fields `code` and `name` come from `display.items[txtFileNo]` (both `""` when `txtFileNo` unmapped — `code` and `name` have `omitempty` and are omitted when `""`). Always-present `Item` keys: `unitId`, `txtFileNo`, `quality` (`u32 @ ItemData+0x00`), `flags` (`u32 @ +0x18`), `ownerNpc`, `itemLoc`, `location`, `page`. `omitempty` keys: `code`, `name`, `owner`, `bodyLocation`, `stackQuantity` (`*uint8` nil on non-category items — omitted, never JSON `null`), `sockets` (omitted when empty/nil).
- Read failures: if an item's `dataPtr < 0x10000` or the `0xB8` byte `ItemData` read fails, `skippedRead` increments; when `skippedRead > 0` one warning `"inventory: <N> item records skipped due to item data read failure"` (with decimal `N`) is appended. Item category walk warnings from `walkUnitType` are also forwarded.

### Item IDs: native row ID vs canonical item ID

- `unit + 0x04` (`txtFileNo`) on an item is the **native item row ID** from version 3.4.95041's tables, not a stable legacy numeric item ID. Use `display.items[txtFileNo]` (`itemCode`/`itemName` on `Unit`, `code`/`name` on `Item` DTO) or a versioned canonical mapping.
- The version 3.4.95041 expansion pack inserted 15 rows before misc potions and shifted 151 IDs (for example canonical `hpo` is canonical ID `524`); **never hardcode legacy numeric item row IDs in consumer logic**. `display.items` maps 692 native row IDs to `{code, name}`.
- Catalog table constants (`tables.itemConstants`): canonical item range `[0, 691]`; indices `692..738` outside the standard canonical retail range (not emitted as separate retail items); max stat count `2048`; max item native skill ID for icon references `1024`.

| Item constant | Value |
| --- | --- |
| itemDataReadSize | 184 |
| itemUnitReadSize | 144 |
| maxStatCount | 2048 |
| minValidPtr | 0x10000 |
| retailCanonicalItemRange | [0,691] |
| nonRetailCustomRange | [692,738] |
| maxItemNativeSkillIdForIcons | 1024 |


## Paths, positions, area, and map seed

`path = u64[unit + 0x38]`. Player/monster dynamic coordinates and object/entrance/item static coordinates sit at different offsets in the path structure:


| Coordinate kind | x | y |
| --- | --- | --- |
| Player / monster dynamic | u16[path+0x02] | u16[path+0x06] |
| Object / entrance / item static | u16[path+0x10] | u16[path+0x14] |


Area chain (`playerAreaChain`): `room = u64[path+0x20]; roomExt = u64[room+0x18]; levelPtr = u64[roomExt+0x90]; levelNo (area ID) = u32[levelPtr+0x1F8]`


Map seed on 3.4.95041 (`mapSeed` runtime config, read by `readMapSeed(mainPathPtr)` only on `mainPlayer`):
- Chain (each hop `u64` read must succeed and result must be `>= 0x10000`):
  `room = u64[pathPtr + paths.roomOffset]` (`path+0x20`) → `roomExt = u64[room + paths.roomExtOffset]` (`room+0x18`) → `levelPtr = u64[roomExt + paths.levelOffset]` (`roomExt+0x90`) → `actMisc = u64[levelPtr + mapSeed.actMiscOffset]` (`levelPtr+0x1C8`). Do not substitute legacy `unit+0x20 -> act -> +0x78` chains.
- `initHash = u32[actMisc + mapSeed.initHashOffset]` (`actMisc+0x840`); `endHash = u32[actMisc + mapSeed.endHashOffset]` (`actMisc+0x860`). Both read as `u32` (`readU32`).
- Forbidden: never read `u32` at `actMisc+0x868` (level-list pointer) and never return `endHash` directly as `mapSeed`.
- Reverse hash (all arithmetic modulo 2^32): `seed = ((endHash - 666) mod 2^32) * 0x8A3E6E0D mod 2^32` (`addend = 666`, `multiplier = 0x6AC690C5`, `multiplierInverse = 0x8A3E6E0D` = `2319347213`).
- Reader verification (both required, else nil + warning): `(seed * 0x6AC690C5 + 666) mod 2^32 == endHash` AND `(initHash ^ seed) != 0` (a zero XOR rejects seed equal to `initHash`).
- JSON projection and warnings: emitted as unsigned integer `mapSeed` on `mainPlayer` only (`*uint32` with `omitempty` → omitted, never JSON `null`, on failure). Exact failure warnings: `"map seed chain read failed at room"`, `"map seed chain read failed at roomExt"`, `"map seed chain read failed at level"`, `"map seed chain read failed at actMisc"`, `"map seed hash read failed"`, or `"map seed verification failed"`.
- Evidence status: live HTTP output was observed and passed both internal forward-hash checks, alongside static/synthetic proof. It was not compared with an independently displayed external seed.

Machine-readable pointer chains in `dereferenceChains` (`playerPosition`, `objectOrItemPosition`, `playerAreaChain`, `mapSeedChain95041`, `playerFullStats`, `questFlagsFull`, `ping`, `expansion`, `activeSkillBankRva`) express steps as `{op, from, add, out}` records and should be followed with a pointer guard after each `readU64`.

## StatListEx, stats, states, and fixed point

Stat list root is `st = u64[unit + 0x88]` (`structs.StatListEx.fromUnit`; require `st >= 0x10000`). Engine flags word at `st + 0x1C` (`u32`, engine sign bit `0x80000000`).

| Header / layout item | Value |
| --- | --- |
| baseHeader | {"ptrOff":"0x30","countOff":"0x38"} |
| fullHeader | {"ptrOff":"0xE8","countOff":"0xF0"} |
| deadHeaderLegacy (NEVER READ) | {"ptrOff":"0xA8","countOff":"0xB0","evidence":"DEAD on live 3.4.95041 (ptr=1, count=0); never read"} |
| selection rule (runtime `readStats`) | Reads `fPtr = u64[stEx + stats.fullPtr]` (`+0xE8`) and `fCnt = u64[stEx + stats.fullCount]` (`+0xF0`). If `validStatList(fPtr, fCnt, maxCount=2048, recordSize=8)` (`ptr != 0`, `count != 0`, `count <= maxCount`, and `count*recordSize <= 64<<20` overflow guard) uses the full list; otherwise falls back to base `bPtr = u64[stEx + stats.basePtr]` (`+0x30`), `bCnt = u64[stEx + stats.baseCount]` (`+0x38`) if base passes `validStatList`. If neither list is valid, returns `[]Stat{}` (plus any warning below). The DTO has one `stats` array (full-preferred, base-fallback) — it does not emit a separate base-stats array. |
| headerGuards / warnings | Exact read of `count*recordSize` (`count*8`) bytes from chosen `ptr`; failed read returns `[]` + warning `"stat list records read failed"`. When full list is not used and `fPtr != 0 && fCnt > 2048`, appends `"full stat list count exceeds maxCount; fell back to base list"`. Pointer `ptr` readability is enforced by exact `ReadProcessMemory` (not a pre-check inside `validStatList`). |
| record (8 bytes) | {"size":8,"layer":"u16 @+0 (base layer 0)","statId":"u16 @+2","rawValue":"i32 @+4"} |


Commonly used stat IDs (the versioned runtime profile and `structs.StatListEx.statIds` catalog contain the full **368-ID** version 3.4.95041 map):

| Stat | ID |
| --- | --- |
| Strength | 0 |
| Energy | 1 |
| Dexterity | 2 |
| Vitality | 3 |
| StatPoints | 4 |
| SkillPoints | 5 |
| Life | 6 |
| MaxLife | 7 |
| Mana | 8 |
| MaxMana | 9 |
| Stamina | 10 |
| MaxStamina | 11 |
| Level | 12 |
| Experience | 13 |
| Gold | 14 |
| StashGold | 15 |
| Defense | 31 |
| FireResist | 39 |
| ColdResist | 41 |
| LightningResist | 43 |
| PoisonResist | 45 |
| LevelRequire | 92 |
| SingleSkill | 107 |
| NumSockets | 194 |


Stat ID caveat: `Life=6` and `MaxLife=7` are verified against native 3.4.95041 stat IDs (an inherited comment claiming `7=Life` is off by one). Resistance IDs are 39/41/43/45.

API representation: every record in `stats` has a readable `name` alongside its numeric ID. `statValues` is a convenience map of the first normalized value per ID (`strength`, `dexterity`, `gold`, `fireResist`, etc.); unknown IDs are named `stat_<id>`. Use the original layered `stats` array when layer-specific semantics matter.


### Fixed-point and per-level scaling

Preserve `rawValue` as signed `i32` before scaling (resistances and other stats can be negative). Exact inherited scaling formulas from `structs.StatListEx.scaling`:

- Life/MaxLife/Mana/MaxMana/Stamina/MaxStamina: value = raw >> 8 (fixed-point 256; e.g. 15104 -> 59)

- ColdLength/PoisonLength: raw / 25; DeadlyStrikePerLevel: raw / 0.8; HitCausesMonsterToFlee: raw / 1.28; AttackRatingUndeadPerLevel: raw / 2

- Per-level group (MagicFind/ExtraGold/DamageDemon/DamageUndead/DefensePerLevel/MaxDamage/MaxDamagePercent/Str/Dex/Vit/Thorns PerLevel): max(raw/8, 1); LifePerLevel/ManaPerLevel: max(raw/2048, 1)

- ReplenishDurability/ReplenishQuantity: if raw>0 max(2/raw, 1); RegenStaminaPerLevel: raw*10; LevelRequirePercent: -raw; AttackRatingPerLevel: max(raw,15) [inherited scaling formula]


- Arithmetic-shift nuance: Go's `>> 8` on a signed `i32` rounds negative fixed-point values toward negative infinity. Document and test the chosen signed conversion (or divide-by-256 truncation) rather than treating negative values as unsigned.
- Record alignment rule (implemented by `d2rradar`): read `count*8` bytes starting at the stat-list `ptr` itself and parse 8-byte `{layer u16 @+0, id u16 @+2, raw i32 @+4}` records. A legacy misaligned reader that started at `statPtr+2` over-read 6 bytes past the last record — do not use that layout.
- Catalog native reference only — item modifier linked chain at `StatListEx+0x90` (NOT traversed by runtime `readStats`): when `(u64[st+0x1C] & 0x80000000) != 0`, a catalog note describes walking from `u64[st+0x90]` via `prev = u64[cur+0x48]` until `(u64[cur+0x1C] & 0x40) != 0` and merging base-list entries. The current runtime reader does **not** walk this chain and does **not** merge `+0x30` base entries into full-list output — `stats` is simply the full list records when valid, else the base list records.

### Player states (`structs.StatListEx.playerStates`)

- Location: `0xAF0` — 6 x u32 words (24 bytes) at st+0xAF0; bit b of word i maps to state ID = 32*i + b (0..191). The bit-index helper passes unsigned `32*i - 1` so that adding `1` wraps to `32*i` (including `0` for word 0).
- Shared stash state: `{'id': 186, 'word': 5, 'bit': 26, 'mask': '0x04000000'}`.
- Never use state `187` as shared stash: Hidedead, not shared stash
- DTO projection: `stateIds` (ascending integers, `[]` when none) is converted by `buildStateDisplay` into:
  - `stateNames`: always-present `map` (JSON object with decimal string keys, never `null`, `{}` when empty) containing only IDs present in `stateIds` that have a non-empty `display.states` entry. `display.states` names IDs `0..187` (188 entries); state ID `0` maps to `"None"` if bit 0 is set.
  - `stateList`: always-present array of `{id, name}` sorted by `id` ascending (`[]` when `stateIds` empty). Every ID in `stateIds` appears once, with `name` = `display.states[id]` or `""` when unnamed (profile IDs `188..191` have no display entry → `name: ""` in `stateList` and omitted from `stateNames`).
  - On state-block read failure after stats succeeds: `stateMasks` and `stateIds` are `[]`, `stateNames` `{}`, `stateList` `[]`, plus warning `"unit states read failed"`.


## Skills (`unit + 0x100` -> SkillList)

- List pointer: `sl = u64[unit+0x100]`; first node: `first node = u64[sl+0]`.
- Node fields:

| Field | Rule / offset |
| --- | --- |
| skillTextPtr | u64 @ node+0x00 -> u16 skillID at [skillTextPtr] |
| level | u16 @ node+0x38 |
| quantity | u16 @ node+0x40 |
| charges | u16 @ node+0x48 |
| next | u64 @ +0x08 |

Version 3.4.95041 names **429 contiguous native skill IDs 0..428**. The versioned runtime map is `skills.names`; the full catalog copy is `tables.skillNames`. In HTTP responses, `skills` remains keyed by decimal native ID for programmatic lookup, while `skillList` contains the same records sorted by ID with `id`, `name`, `level`, `quantity`, and `charges`. Unknown IDs use `skill_<id>`.

Not every entry is a learned class skill: IDs 217..220 are identify/town-portal scroll/book pseudo-skills, and charged/item entries can share an ID with an ordinary skill. Deduplication keeps the ordinary base-level entry instead of allowing a charged copy to hide it. Use `level` for class skill rank, `charges` for charged uses, and `quantity` only when that native skill type gives it meaning.


- Left skill (`skills.leftOffset` = `0x08`): `p1 = u64[sl+0x08]`; if `p1 >= 0x10000` then `p2 = u64[p1]`; if `p2 >= 0x10000` then `leftSkillId = u16[p2]` (three dereference hops: `sl+8 -> p1 -> p2 -> u16 id`).
- Right skill (`skills.rightOffset` = `0x10`): same chain at `sl+0x10` → `rightSkillId`.
- JSON `leftSkill` / `rightSkill` (`SkillRef`, `json:",omitempty"` on `*SkillRef`): read for any unit with non-null `skillListPtr` (`sl != 0`), emitted as `{ "id": id, "name": <skills.names[id] or "skill_<id>"> }` when all three steps succeed. **Omitted** (never JSON `null`) when `sl == 0`, `p1 < 0x10000`, or `p2 < 0x10000` (unbound/empty button returns nil with no warning when pointer is simply below the floor). Read failures add sanitized warnings `"bound skill pointer read failed"` (hop 1), `"bound skill text pointer read failed"` (hop 2), or `"bound skill ID read failed"` (`u16` read) and omit that side's key.
- Skill bank records (active hotbar skills) are separate from the hotkey action table below: 16 records × `0x1C` bytes (`0x1C0` bytes), `SkillID = u32 LE @ record+0` (`0xFFFFFFFF` = empty; `0x167` = decimal 359, mapped in `skills.names` to `"TownPortal"`). Record `+4/+6` are **not** primary hotkeys — hotbar `key1`/`key2` come from the action binding table via `skillSlotN` keys (see `readHotbar` details under [Key bindings and skill banks](#key-bindings-and-skill-banks)).

## Roster, character metadata, UI panels, widget states, waypoints

### Party roster (`RosterOffset`)

Runtime roster reader (`readRoster`, config `roster`) and DTO `RosterMember` projection:

| Field | Rule / offset / note (current reader) |
| --- | --- |
| global / listHead | `roster.global` = `"RosterOffset"` (`0x1ED3900`, profile global access `pointer`): `listHead = namedGlobalAddr("RosterOffset")` must be `>= 0x10000` (and resolution must succeed), else early return `nil` + warning `"roster list global unavailable or invalid"` |
| first node / next | `node = u64[listHead + 0x148]` (`firstNodeOffset`, read failure → early return `nil` + `"roster first node read failed"`); iterate `while node != 0` with `node = u64[nb + 0x148]` (`nextOffset`, relative to node read buffer base; note `next` is read from the node buffer at `nextOffset` = `+0x148` — equivalent to `u64[node+0x148]` because the whole `0x150`-byte node is read) |
| bounds / cycle | Stops at `roster.maxNodes` = `64` steps (`"roster maxNodes bound reached"`), on an already-visited node address (`"roster cycle detected; traversal stopped"`), or on failed `0x150`-byte node read (`"roster node read failed"` — stops and keeps already-collected members). These three mid-loop conditions return partial results plus warnings (not nil, so main is still prepended if applicable). |
| name | Inline C-string bytes in `nb[0x00 : 0x00+0x10]` (`nameOffset` `0x00`, `nameMax` `16` bytes, cut at first NUL). Empty names (`name == ""`) are skipped (not appended). |
| playerId (JSON) | `u32` at `roster.playerIdOffset` (`+0x48`) — **current `readRoster` DOES read this** into `RosterMember.PlayerID` (the older catalog struct note claiming "not read by roster traversal" predates the runtime implementation). JSON tag `playerId,omitempty` → omitted when `0`. |
| area / areaName | Raw `u32` at `roster.areaOffset` (`+0x5C`): accepted as `area` only if `roster.minArea` (`1`) `<= v <= roster.maxArea` (`200`), else `area = 0` (`+0x5C` is statically weak — never trust unvalidated area). `areaName` = `display.areas[area]` (omitted when `""`). |
| x / y | `u32` at `roster.xOffset` (`+0x60`) and `roster.yOffset` (`+0x64`) converted to `int`. |
| positionMerge | Roster positions/area are not reliably updated in town → for each roster member, find first walked type-0 player `pw` with `pw.u.Name == member.Name` (**exact case-sensitive `==`**) and overwrite `x, y, area` (and `areaName` via merged area) from that player unit. |
| main prepend | When `main != nil && main.UnitID != 0`, prepends one extra `RosterMember` at index `0` with `Name: main.Name`, `Area: main.Area`, `AreaName` (`main.AreaName` fallback `display.areas`), `X: main.X`, `Y: main.Y`, `IsMain: true` and `PlayerID: 0` (so `playerId` omitted on main). It is prepended even if the linked list already contained a node with the same name (no deduplication); `isMain` is `false` on all linked-list members. If final slice is empty (`len == 0`), returns `nil` → JSON `roster` omitted. |
| DTO presence | `mainPlayer.roster` has `omitempty` → omitted when `nil`/empty, never `null`. Fields `name`, `area`, `x`, `y`, `isMain` are always present on each element; `playerId` and `areaName` use `omitempty` (omitted when `0` / `""`). On early list-head/first-node failure the function returns before main prepend, so `roster` is omitted with the early warning. |


### Character metadata array (`CharData` / `CharDataAlt`)

- Header (`CharData` RVA `0x1E147D8`, alternate `0x1E14818`): {ptr u64 @0x00 (array of u64 char-struct pointers), count u64 @0x08}; require ptr!=0 && 1<=count<=47
- Per-character struct: name is `inline C-string at charStruct+0x10 (NOT a pointer deref)`; flags is `u16 @ charStruct+0x122`.
- Flag bits: `{'Hardcore': '0x04', 'HasEverDied': '0x08', 'Expansion': '0x20', 'Ladder': '0x40'}`.


### UI Panel tree (`PanelManagerContainerOffset`)

- Root traversal: `root = u64[base + PanelManagerContainerOffset]`; child pointer array `u64[root+0x58]`, count `u8[root+0x60]`, child `i` panel = `u64[childPtrArray + 8*i]`.
- Fields:

| Field | Rule |
| --- | --- |
| name | u64 ptr at panel+0x08 -> C-string at [that ptr] (DEREF pointer for name, unlike Unit name!) |
| enabled | u8 @ panel+0x50 |
| visible | u8 @ panel+0x51 |
| childrenPtr | u64 @ panel+0x58 (array of u64 panel pointers) |
| numChildren | u8 @ panel+0x60 (NewPanel recurses only if 1..49; root in ReadAllPanels passes raw u8 up to 255 without <50 filter!) |
| extraText1 | inline C-string @ panel+0xA0 |
| extraText3 | u64 ptr @ panel+0x88 -> C-string (name source for CharacterSelect ListItem Name and HireName) |
| extraText2 | u64 ptr @ panel+0x290 -> C-string |


- Reference guards to use if ever traversing: ptr >= 0x10000, depth <= 16, total nodes <= 4096, visited-set cycle protection, bounded C-strings (64..256B). (Current `internal/reader` does not traverse the panel tree.)
- Hire panel icon note (catalog reference only): skill icon child panels `Skill0`/`Skill1`/`Skill2` under a ListItem panel (name string referenced at panel offset `0x960`); not part of runtime mercenary decoding (mercenary uses `hasMerc` byte, equipment flags, and monster candidate rows).

### WidgetState hash lookup (`WidgetStatesOffset`)

- Entry: stateFlags = u64[base+WidgetStatesOffset]; if 0 return none; v2 = u64[stateFlags+8]; if v2==0 none
- Hash: h1 = (flag ^ (flag>>33)) * 0xFF51AFD7ED558CCD (mod 2^64); v4 = 0xC4CEB9FE1A85EC53 * (h1 ^ (h1>>33)) (mod 2^64); bucketIndex = (u64[stateFlags] - 1) & (v4 ^ (v4>>33))
- Chain: entrySlot = v2 + 8*bucketIndex; node = u64[entrySlot]; walk linked list: next = u64[node] until 0, match key flag at u64[node+8]; keep last visited i (init entrySlot); ir = u64[i]; if ir!=0: ptr1 = u64[ir+16]; ptr2 = u64[ptr1+16]; value = u8[ptr2]
- Weapon swap flag: `0xF2D7CF8E9CC08212 (ActiveWeaponSlot = value from GetWidgetState)`. Caveat: static/catalog reference logic with live-verification still open; if ever implemented, bound the chain (e.g. 64 nodes). Not read by `internal/reader`.

### Waypoint table (`WaypointTableOffset` = `0x1D6F5E0`)

Runtime reader `readWaypoints` uses profile `waypoints` (`global: "WaypointTableOffset"` with global `access: "pointer"`, `readSize: "0x100"`, `headerByte0: 2`, `headerByte1: 1`, `maskOffset: "0x02"`, `maskBytes: 5`):

- Resolution: `namedGlobalAddr("WaypointTableOffset")` → `structAddr` via `globalAddr` (`u64[moduleBase + 0x1D6F5E0]` because access is `pointer`; must be non-null and `>= 0x10000`).
- Read: exact `0x100` (`256`) bytes at `structAddr`. Header check requires `u8[structAddr+0] == 0x02 && u8[structAddr+1] == 0x01` (bytes `buf[0]`, `buf[1]`).
- Bitmask: `mask` assembled little-endian from 5 bytes `buf[0x02..0x07]` (`maskOffset` `0x02`, `maskBytes` `5`), 40 bits (`uint64`).
- Bit mapping: iterates bit index `idx` from `0` to `min(len(display.waypointOrder), maskBytes*8) - 1` = `0..38` (`display.waypointOrder` has 39 area IDs). When `mask & (1 << idx) != 0`, appends `waypointOrder[idx]` to `areaIds` and `display.areas[areaId]` to `names`.
- JSON projection on `mainPlayer.waypoints` (`*WaypointData` with `omitempty` → **omitted, never `null`**, on failure): `{ "mask": <uint64 int>, "areaIds": [...], "names": [...] }`. `areaIds` and `names` are parallel arrays (same order and equal length, initialized non-nil so `[]` rather than `null` when mask has no bits in `0..38`). Bit `39` (the 40th bit) is included in `mask` integer value but beyond `waypointOrder` length so it produces no `areaIds` entry.
- Failure warnings (each → `waypoints` omitted): `"waypoint table pointer unavailable"` (global resolve/null/invalid address), `"waypoint table read failed"`, or `"waypoint table header mismatch"`.
- Evidence: static AOB/structure proof + synthetic tests + live-observed unlock mask (`mask:1`, Rogue Encampment) through the current HTTP reader.

## Quests and QuestInfo

- `QuestInfo` (`0x1ED9F78`): read `wrapper = u64[moduleBase + 0x1ED9F78]` (guard `>= 0x10000`), `flagsPtr = u64[wrapper]` (guard `>= 0x10000`), then read **exact 96 bytes** (`48` `u16` words).
- `QuestCompletionInfo` (`0x1ED9F80`): alternate double-deref to a 96-byte packet (`opcode 0x29`) for completion notifications; **not** the primary source because it omits intermediate stages.
- Never read `offsetFields.Quests` (`0x1EDA029`); it is `disp32 + 1`, not an RVA.


Quest record constants: `recordBytes=96`, `wordStride=2` bytes, `wordCount=48`, completion mask `0xF003`.

| Completion bit name | Mask |
| --- | --- |
| RewardGranted | 0x0001 |
| RewardPending | 0x0002 |
| UpdateQuestLog | 0x1000 |
| PrimaryGoalDone | 0x2000 |
| CompletedNow | 0x4000 |
| CompletedBefore | 0x8000 |


Selected quest slots (subset recorded in catalog; word index * 2 = byte offset):

| Quest key | Word index | Byte offset |
| --- | --- | --- |
| Act1DenOfEvil | 1 | 2 |
| Act1SistersBurialGrounds | 2 | 4 |
| Act1ToolsOfTheTrade | 3 | 6 |
| Act1TheSearchForCain | 4 | 8 |
| Act1TheForgottenTower | 5 | 10 |
| Act1SistersToTheSlaughter | 6 | 12 |
| Act2RadamentsLair | 9 | 18 |
| Act2TheHoradricStaff | 10 | 20 |
| Act2TaintedSun | 11 | 22 |
| Act2Sanctuary | 12 | 24 |
| Act2TheSummoner | 13 | 26 |
| Act2TheSevenTombs | 14 | 28 |
| Act3LamEsensTome | 17 | 34 |
| Act3KhalimsWill | 18 | 36 |
| Act3BladeOfTheOldReligion | 19 | 38 |
| Act3TheGoldenBird | 20 | 40 |
| Act3TheBlackenedTemple | 21 | 42 |
| Act3TheGuardian | 22 | 44 |
| Act4TheFallenAngel | 25 | 50 |
| Act4TerrorsEnd | 26 | 52 |
| Act4HellForge | 27 | 54 |
| Act5SiegeOnHarrogath | 35 | 70 |
| Act5RescueOnMountArreat | 36 | 72 |
| Act5PrisonOfIce | 37 | 74 |
| Act5BetrayalOfHarrogath | 38 | 76 |
| Act5RiteOfPassage | 39 | 78 |
| Act5EveOfDestruction | 40 | 80 |


Quest caveats:

- Completion = (status & 0xF003) != 0, NEVER bit 0x8000 alone or nonzero alone.

- Act4HellForge = word 27, Act4TerrorsEnd = word 26 (note: HellForge is word 27 even in listings that place its label before TerrorsEnd).

- Staff slot 10 native persistence can clear 0x8000 CompletedBefore after completion/rejoin (0x2079->0x1079); Staff.Completed() is unreliable — corroborate with the Tal Rasha orifice object state.

- 41-byte byte-arrays at 0x1EDA028/0x1EDA060 are per-quest UI/cache bytes, NOT the wire record.

#### Runtime quest reader projection and warnings

`readQuests` (config `quests`: `global: "QuestInfo"`, `recordBytes: 96`, `completionMask: "0xf003"`, `slots`: 27 named entries) calls `namedGlobalAddr("QuestInfo")` which uses `globalAddr` with the profile's `doublePointer` access rule — `v1 = u64[moduleBase + 0x1ED9F78]` (non-null), `v2 = u64[v1]` (non-null), returning `v2` (the flags pointer, equivalent to `flagsPtr` above) — and then reads **exact `96` bytes** at that returned address. (No third dereference; two pointer hops total from `moduleBase + RVA` to the 96-byte buffer.)

- Map keys and values: iterates `quests.slots` (the 27 slots listed above — same names/byte offsets as the table; `wordIndex * 2 == byteOffset`), reads `flags = u16` little-endian at `buf[slot.byteOffset]` and emits `QuestState{ WordIndex: slot.wordIndex, Flags: flags, Completed: (flags & 0xF003) != 0 }` → JSON `{"wordIndex": W, "flags": F, "completed": B}`. All three fields are always present on each map value; map values are structs (never `null`).
- Omission on failure (`mainPlayer.quests` has `json:"quests,omitempty"` on a `map`):
  - Global name missing/unavailable, or wrapper/inner pointer null/read failure, or resolved address `< 0x10000` → returns `nil` map and warning `"quest flags global unavailable or unresolved"`; `quests` key **omitted** from `mainPlayer` JSON (not `null`, not `{}`).
  - The 96-byte block read at `flagsPtr` fails → returns `nil` map and warning `"quest flags record read failed"`; `quests` omitted entirely (never partially populated from a short read).
  - Success always returns all 27 keys (even if every quest is uncompleted/`flags == 0`, the map has 27 entries so `omitempty` keeps it).
- Proof status: `QuestInfo` double-pointer and 96-byte packet layout statically proven; current reader live HTTP output exposed all 27 configured quest entries in addition to synthetic tests.


## Key bindings and skill banks

### Key action table (key hotkeys)

| Property | Value |
| --- | --- |
| rawTableBaseRva | 0x19E85E0 |
| blobRva | 0x19E85E4 |
| rawRecordCount | 138 |
| rawRecordStride | 0x0A |
| rawTableBytes | 0x564 |
| blobReadBytes | 0x560 |
| actionIdCount / range | 69 / [0, 68] |
| recordLayoutRelativeToBlob | {"actionID":"u32 @ (record*0x0A - 4) for record>0; implicit 0 for record 0","key":"2 bytes at (record*0x0A + 0) = native record +4","bindingType":"u16 at (record*0x0A + 2) = native record +6; 1=primary(Key1), 0=secondary(Key2)"} |


- Exact implemented scan rule (`decodeActionKeyBindings` in `world_data.go`): iterates `record = 0 .. 137` in order over the `0x560`-byte blob. For each record `keyOff = record * 0x0A`: stops early (`break`) only if `keyOff + 4 > len(blob)` (never hit for full `0x560` read); `actionID = u32 LE @ blob[keyOff-4]` when `record > 0` and implicit `0` when `record == 0`; skips records with `actionID >= actionIdCount` (`69`). Reads `bindingType = u16 LE @ blob[keyOff+2]` and `key = [2]byte{blob[keyOff], blob[keyOff+1]}`. For `bindingType == primaryBindingType` (`1`): if `primSeen[actionID]` already true, skip; else set `primSeen[actionID] = true` **first**, then write `Key1 = key` **only if** `key` is valid. Same for `bindingType == secondaryBindingType` (`0`) into `Key2` with `secSeen`.
  - Key validity test: `key != [2]byte{0, 0}` and `key != [2]byte{0xFF, 0xFF}` (`255, 255`). Because `primSeen`/`secSeen` is marked **before** the validity check, the **first** record of that type for an action always consumes that slot — if its key bytes are `[0,0]` or `[255,255]`, the slot stays `[0,0]` (unbound) and later valid records of the same type/action are ignored. This matches the reference implementation's observed ordering quirk exactly; do not move the `Seen` flag after validation.
- Legacy pitfall: Stale `69 records x 0x14` comments describe a legacy layout. The active 3.4.95041 layout is `138 x 0x0A`; legacy `69 x 0x14` loops and fixed blob offsets are fallback paths unreachable when `len(blob) >= 0x560` (always true for 3.4.95041).
- Named action IDs in the profile are a **partial** subset (`43` of action range `0..68` in `keyBindings.actionIds`, mirrored in catalog `tables.keyBindings.actionIds`); action IDs without a symbolic name are decoded internally but have no top-level key in the output map.
- **JSON `client.keyBindings` map keys:** `decodeActionKeyBindings` builds output only for names in `keyBindings.actionIds` (43 names) plus `keyBindings.skillSlotActionIds` (16 names `skillSlot0`..`skillSlot15`) whose IDs are `< actionIdCount` — **59 keys total** on the bundled profile (the two name sets do not overlap). Actions with IDs `>= 69` are rejected by profile validation. Every value is `KeyBinding` `{ "key1": [b0, b1], "key2": [b0, b1] }` where `[2]byte` serializes as a 2-element JSON array of integers `0..255` (not a string or number).
- `client.keyBindings` has `json:"keyBindings,omitempty"` → omitted on failure (never `{}` on read failure because `readKeyBindings` returns `nil` map on error). Failure warnings: `"keybinding blob RVA is zero"` (when `blobRva == 0`) or `"keybinding action blob read failed"` (when the `0x560`-byte exact read at `r.base + blobRva` fails). On success all 59 keys are present (individual bindings may still have `[0,0]` for `key1`/`key2`).
- Evidence: `KeyBindingsBlobRVA` AOB and 138×0x0A scan loop are static-verified; `client.keyBindings` decoding was **observed live** in both lobby/client context and integrated in-game acceptance.
- Skill slot action IDs:

| Slot | Action ID |
| --- | --- |
| skillSlot0 | 14 |
| skillSlot1 | 15 |
| skillSlot2 | 16 |
| skillSlot3 | 17 |
| skillSlot4 | 18 |
| skillSlot5 | 19 |
| skillSlot6 | 20 |
| skillSlot7 | 21 |
| skillSlot8 | 46 |
| skillSlot9 | 47 |
| skillSlot10 | 48 |
| skillSlot11 | 49 |
| skillSlot12 | 50 |
| skillSlot13 | 51 |
| skillSlot14 | 52 |
| skillSlot15 | 53 |


Runtime hotbar reader `readHotbar` (`hotbar` config: `persistedBaseGlobal: "KeyBindingsSkillsOffset"`, `selectorGlobal: "SkillBindingsSelector"`, `bankRecordCount: 16`, `bankRecordStride: "0x1c"`, `skillIdOffset: "0x00"`, `emptySkillId: 4294967295`):

1. Resolve `persistedBase` via `namedGlobalAddr("KeyBindingsSkillsOffset")`. That global's profile `access` is `"direct"`, so `globalAddr` returns **`moduleBase + 0x1E114F0`** (the address of the persisted inline table, not a dereferenced pointer) and it must be `>= 0x10000`.
2. Resolve `selector` address via `namedGlobalAddr("SkillBindingsSelector")` (`moduleBase + 0x1EBD4B7`, direct `u8` global) and read `selector = u8` at it.
3. Read expansion byte for bank choice: `expAddr` from `namedGlobalAddr("Expansion")` (access `pointer` → `expObj = u64[base + 0x1E10688]`), read `u8` at `expObj + client.expansionOffset` (`+0x5C`); `expansion` bool is true iff that byte read succeeds and value **`== 1`** (note `== 1`, not `!= 0`). Failure here is non-fatal (treated as `expansion = false`).
4. Bank byte size `bankBytes = 16 * 0x1C = 0x1C0` and bank address selection:

| Condition | Bank address computed by `readHotbar` | Absolute module RVA equivalent | Catalog bank name |
| --- | --- | --- | --- |
| `selector == 0` | `persistedBase - bankBytes` (rejects with `"hotbar bank address underflow"` only if `persistedBase < 0x1C0` as integer) | `0x1E11330` (`0x1E114F0 - 0x1C0`) | `SkillBankRuntimeT0` |
| `selector != 0` and `expansion == true` | `persistedBase + bankBytes` | `0x1E116B0` (`0x1E114F0 + 0x1C0`) | `SkillBankExpansionT1SecondHalf` |
| `selector != 0` and `expansion == false` | `persistedBase` | `0x1E114F0` | `SkillBankPersistedBaseT1` |

5. Read exact `0x1C0` bytes from `bankAddr`. For each slot `i` in `0..15` (`recOff = i * 0x1C`): `rawID = u32 LE` at `recOff + skillIdOffset` (`recOff + 0`), `HotbarSlot{Slot: i, SkillID: int32(rawID)}`.
   - Because `SkillID` is Go `int32`, empty `rawID == 0xFFFFFFFF` (`emptySkillId`) serializes as **`"skillId": -1`** (signed), not `4294967295`.
   - `skillName` (`string` with `omitempty`) is set from `skills.names[uint16(rawID)]` only when `rawID != 0xFFFFFFFF && rawID <= 0xFFFF` and that map entry is non-empty. Otherwise `skillName` is omitted (e.g. empty `-1` slots omit `skillName`). Raw `0x167` = `359` passes `<= 0xFFFF` and maps to `"TownPortal"` in `skills.names`, so slot with native `0x167` emits `"skillId": 359, "skillName": "TownPortal"`.
   - `key1` and `key2` (`[2]byte` arrays, never omitted) are copied from decoded keybinding `kb["skillSlot<i>"]` when `skillSlotActionIds` maps `"skillSlot<i>"` and `kb` has that entry — i.e. `slot.Key1, slot.Key2 = binding.Key1, binding.Key2` (or stay `[0,0]` when `kb` is nil/missing that name). Record bytes `+4/+6` are **never** used for hotkeys.

Hotbar JSON presence and exact warnings on `client.hotbar` (`json:"hotbar,omitempty"` on `[]HotbarSlot`):
- On success `hotbar` is an array of **16** objects (`0..15` in order — empty slots included as `skillId: -1`, never omitted from the array). `hotbar` was **observed live** in both lobby/client context and integrated in-game acceptance.
- On any failure `readHotbar` returns `nil` slots → `hotbar` key **omitted** from `client` JSON (never `null`, never partial array). Exact failure warnings:
  - `"hotbar persisted base unavailable"` (persisted base global resolve error or `< 0x10000`)
  - `"hotbar bank selector global unavailable"` (selector global resolve error or `< 0x10000`)
  - `"hotbar bank selector read failed"` (`u8` selector read error)
  - `"hotbar bank address underflow"` (`persistedBase < bankBytes` when `selector == 0`)
  - `"hotbar skill bank read failed"` (`0x1C0`-byte bank read error)

Cross-check: catalog chain name `activeSkillBankRva` describes the same RVAs (`0x1E11330` / `0x1E114F0` / `0x1E116B0`) via `sel = u8[base + 0x1EBD4B7]` and `expByte = u8[u64[base + 0x1E10688] + 0x5C]`; `readHotbar` implements it as pointer arithmetic from the direct `KeyBindingsSkillsOffset` address rather than indexing a hardcoded RVA table, yielding identical addresses.

## Hover, ping, expansion, FPS, legacy graphics

- `Hover` (`0x1E11220`, inline struct — read 12 bytes at `base+RVA`): `u16` flag at `+0` (engine writes byte `+1`, so LE `u16` is nonzero when hovered), `u32` unitType at `+4`, `u32` unitID at `+8`.
- `Ping` and `Expansion` share pointer global `0x1E10688`: `obj = u64[base+RVA]`; ping is `u32[obj+0x24]`, expansion flag is `u8[obj+0x5C] == 1`. Never infer connection state from ping alone.
- `FPS` (`0x1D6F5B4`) is a direct `u32` value at `base+RVA` — **no** pointer dereference.
- `LegacyGraphics` (`0x1EDA11E`) is a direct `u8` flag at `base+RVA` (nonzero = classic/legacy graphics).
- `LastGameStringObject` strings (catalog reference only — **not read by `internal/reader` and not in any DTO**): gated on `u8[base + 0x25D3040] != 0`; object at `base+RVA` has `ptr = u64[obj]`, `len = u64[obj+8]`; require `ptr >= 0x10000` and `1 <= len <= 256` and read exactly `len` bytes (not a C-string scan). Static research entries only; lobby string readback was not live-proven at the recorded verification revision. (Hotbar and keybinding surfaces above, by contrast, are implemented in the runtime reader and were observed live.)

## Shared DataTables structures

The `sharedEngineStructures` catalog section documents shared D2R.exe table layouts without duplicating addresses from `engineAddressCatalog`. The DataTables manager array is at RVA `0x1E13C40`, with `0x10`-byte slots and a manager pointer at slot `+0`. Within the manager, items use data/count fields `+0x15C0/+0x15C8`; ItemStatCost uses `+0x1290/+0x1298`. Validate whether a count is rows or bytes before multiplying by a stride.

- `ItemTxtEntry` (`0x1C0`): documented string/code/name/version/damage/weight fields are listed in the catalog; unknown tail-byte placement is not guessed.
- `ItemStatCostTxtEntry` (`0x144`): stat, flags, send bits, multiply/add and description function/value fields.
- `TreasureClassExRow` (`0x304`): name, picks, group/level, quality fields, NoDrop, ten item-name slots and ten probabilities. A fixed TC manager offset is **not** published as verified.

These are reference structures only. The generic v1 runtime reader does not traverse DataTables or call the related function anchors.


## Consolidated runtime projection and verification matrix

Quick cross-reference for all expanded surfaces (full field-by-field JSON tables in [API.md](API.md)):

| Surface | JSON placement and presence | `null` vs omitted / empty rules | Exact key warning strings (see detailed sections above for full sets) | Proof tier for current reader |
| --- | --- | --- | --- | --- |
| Display names (`areaName`, `className`, `modeName`, `itemCode`, `itemName`) | Every `Unit` (from `display` maps in `parseUnit`) | All five have `omitempty` → omitted when `""`; never `null`. `areaName` only for `area != 0` mapped area; `className` only type `0`; `modeName` only types `0,1,2` with mapped mode; `itemCode`/`itemName` only mapped type-4 `txtFileNo`. | None of their own (missing map entries simply omit; underlying unit name/path warnings apply). | Static display tables + synthetic tests; area/class/mode/item names observed in integrated live in-game acceptance (plus prior core live monster/area checks). |
| `stateNames` / `stateList` | Every `Unit` (`UnitData` non-omitempty fields) | Always present, never `null`: `stateNames` `{}` when empty (named states only, decimal string keys); `stateList` `[]` when empty, sorted by `id`, `name` `""` for unnamed IDs `188..191`. | `"unit states read failed"` (leaves empty maps/slices). | State bitset logic live-tested earlier; `stateList`/`stateNames` synthetic-tested. |
| `leftSkill` / `rightSkill` | Every `Unit` with `skillListPtr != 0` (`*SkillRef` `omitempty`) | Omitted (not `null`) when unbound (`p < 0x10000`) or read fails; `{id, name}` object when present. | `"bound skill pointer read failed"`, `"bound skill text pointer read failed"`, `"bound skill ID read failed"`. | Static chain + synthetic tests + live-observed Attack/Book of Townportal bindings. |
| `inventory` / `equippedItems` / `Item` / `sockets` | `mainPlayer` only (omitted on `units[]` even `isMain:true`); `Item.sockets` recursive on items | `omitempty` slices: omitted when empty, never `null`. `Item` `code`/`name`/`owner`/`bodyLocation`/`stackQuantity`/`sockets` omitted when empty/nil; `stackQuantity` only on category tabs. | `"inventory: <N> item records skipped due to item data read failure"`, `"shared stash order key read failed"` (plus item walk warnings). | Live-observed inventory/equipment, item names, category tabs and body locations; socket linking/shared-stash page edge cases remain static + synthetic. |
| `corpse` | `mainPlayer` only (`*CorpseInfo` `omitempty`) | Omitted when no `isCorpse` type-0 unit found, never `null`. `stateIds` always array (`[]` min), `areaName` omitted when `""`. | None specific of its own (corpse player states from `stateIds`). | **Static + synthetic only** for `CorpseInfo` DTO. |
| `mercenary` (`hasMerc`, `equipped`, `unit`) | `mainPlayer` only (`*MercenaryInfo` `omitempty`; inner fields also `omitempty`) | Outer omitted when all three empty. `hasMerc` omitted when byte read fails; `equipped` omitted when empty; `unit` omitted unless exactly 1 candidate match (or when `hasMerc == false` or `main.Area == 0`). Never JSON `null` on any inner field. | `"merc menu base unavailable"`, `"merc hasMerc byte read failed"`, `"mercenary unit match ambiguous; unit omitted"`. | Live-observed hired mercenary, equipment and unique unit match; ambiguity/failure cases synthetic. |
| `quests` | `mainPlayer` only (`map[string]QuestState` `omitempty`) | Omitted when read fails (`nil` map), never `null`; on success all 27 keys present (`flags` int, `completed` bool via `0xF003`). | `"quest flags global unavailable or unresolved"`, `"quest flags record read failed"`. | Strong static packet/handler proof + synthetic tests + live-observed 27-entry map. |
| `waypoints` | `mainPlayer` only (`*WaypointData` `omitempty`) | Omitted on failure, never `null`. Inside present object `areaIds` and `names` are always arrays (`[]` when mask bits all 0). | `"waypoint table pointer unavailable"`, `"waypoint table read failed"`, `"waypoint table header mismatch"`. | Static proof + synthetic tests + live-observed unlock mask. |
| `roster` | `mainPlayer` only (`[]RosterMember` `omitempty`) | Omitted when empty or on early list-head/first-node failure; never `null`. Per member `playerId` omitted when `0`, `areaName` omitted when `""`; main prepended at index 0 with `isMain:true`. | `"roster list global unavailable or invalid"`, `"roster first node read failed"`, `"roster node read failed"`, `"roster maxNodes bound reached"`, `"roster cycle detected; traversal stopped"`. | Live-observed single-player main entry; multiplayer linked-list/name merging remains static + synthetic. |
| `mapSeed` | `mainPlayer` only (`*uint32` `omitempty`) | Omitted on any chain/hash/verification failure, never `null`. Emitted as unsigned integer on success. | `"map seed chain read failed at room"`, `"map seed chain read failed at roomExt"`, `"map seed chain read failed at level"`, `"map seed chain read failed at actMisc"` | Live-observed value passed internal forward-hash checks; no independent external seed comparison. |
| `hotbar` | `client.hotbar` on every snapshot (`[]HotbarSlot` `omitempty`) | Omitted on read/bank failure, never `null`; on success 16 slots `0..15` including empty `skillId:-1` (`skillName` omitted when empty/unnamed). `key1`/`key2` `[b0,b1]` arrays. | `"hotbar persisted base unavailable"`, `"hotbar bank selector global unavailable"`, `"hotbar bank selector read failed"`, `"hotbar bank address underflow"`, `"hotbar skill bank read failed"`. | **Live-observed** in lobby/client context and in-game acceptance (plus synthetic tests). |
| `keyBindings` | `client.keyBindings` on every snapshot (`map[string]KeyBinding` `omitempty`) | Omitted on blob read failure, never `null`; on success 59 keys (43 actions + 16 skill slots), each `{key1:[b0,b1], key2:[b0,b1]}` (`[0,0]` for unbound/first-invalid). | `"keybinding blob RVA is zero"`, `"keybinding action blob read failed"`. | **Live-observed** in lobby/client context and in-game acceptance (plus synthetic tests). |

`warnings` across a snapshot are deduplicated (`dedupWarnings`) and capped at `maxSnapshotWarns` = **64** non-empty strings in first-seen order. Because 64 warnings can crowd out later entries on a badly failing capture, absence of a specific warning string is a necessary-but-not-sufficient signal alongside checking the field's presence.
