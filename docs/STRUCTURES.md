# Build 95041 structures, layouts, and pointer chains

All offsets below are relative to their stated base pointer, and global addresses in JSON are **RVAs** from the `D2R.exe` module base (`VA = moduleBase + rva`). The companion machine-readable source is [`profiles/95041.catalog.json`](../profiles/95041.catalog.json) (`structs`, `dereferenceChains`, `tables`).

## Reader safety rules (apply to every structure)

- Use query/read process access and exact-size `ReadProcessMemory`. Never write memory, hook functions, inject modules, or send input.
- Reject pointers below `0x10000` (`tables.itemConstants.minValidPtr`). For module-static addresses also verify against `SizeOfImage` (`0x279B000`); heap pointers are validated by pointer floor, bounded length, and successful exact read.
- Require exact read length. A partial read is an explicit error, not zero-filled valid data.
- Bound every linked list and pointer graph: e.g. `256-512` units per UnitTable bucket, total visited cap, skill nodes `<= 256`, stat count `1..0x800` (`2048`), panel depth `<= 16` and total nodes `<= 4096`, widget chain `<= 64`. Track visited addresses to stop cycles.
- Bound C-strings and read strings by declared length when the format specifies length (for example `LastGame` string objects). Distinguish **inline** C-strings (bytes live at `base + offset`) from **pointer** C-strings (`ptr = u64[base + offset]`, bytes at `ptr`).
- Fail closed on module identity mismatch (`3.4.95041`, `SizeOfImage == 0x279B000`). Snapshots are non-transactional: report `capturedAt` and read errors; a missing unit in a partial/stale read does not prove the unit left the game.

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


Unit header fields (`structs.Unit`; typical scalar read hint `0x90` bytes, item unit read size `144`):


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

Configured character name has priority (case-insensitive `EqualFold`, `UnitID != 0`); native flags are a limited fallback. the 95041 fallback rule is `isMainPlayer = (flag30==3 || flag70==3)` (legacy 93787 used `>0`).

Caveat from live observations: Live main unit can have inv+0x30=7, corpse 3, other player-type records 1. Configured character name match (case-insensitive, UnitID!=0) is authoritative: match by configured name first, then fall back to the native `isMainPlayer` flag check. Also read `flag70` (`u16` at `unitDataPtr + 0x70`) only when expansion is active; `flag30` is `u16` at `unitDataPtr + 0x30`.

## UnitData and type-specific layouts

`unitDataPtr` is `u64[unit + 0x10]`; interpret it according to `unitType`.

### Player (`unitType == 0`)

- **Player name is an INLINE C-string at `unitDataPtr` itself** — do **not** dereference the bytes as another pointer. Bound name length (e.g. `64` bytes, NUL-terminated).
- Inventory/main-player flags: `flag30` (`u16` at `+0x30`) and `flag70` (`u16` at `+0x70`, only when expansion is active) relative to the inventory structure.

### Monster (`unitType == 1`)

- Elite/type byte: `u8[unitDataPtr + 0x1A]`:

| Flag value | Meaning |
| --- | --- |
| 10 | SuperUnique |
| 4 or 12 | Champion |
| 8 | Unique |
| 16 | Minion |
| other | None (note: flag value 4 maps Champion per case 1<<2) |


Corpse filter: units with `unit+0x1AE != 0` are treated as corpses and skipped in live monster listings.


### Object and entrance (`unitType == 2` / `5`)

- Object check: `unitType == 2`; object `txtFileNo` mask: `raw u32 @unit+0x04 & 0xFFFF` (object ID is `& 0xFFFF`, unlike native item row IDs).
- `unitDataPtr + 0x08 from unitDataPtr` (`u8`): Overloaded meaning: InteractType always; DestArea when `object.Desc[txtFileNo].Name == 'Portal'`; ShrineType when non-portal and the shrine gate passes
- Owner string: `0x34 from unitDataPtr (INLINE C-string)` **inline** C-string, max `32` bytes.
- Mode rule: Selectable = (Mode == ObjectModeIdle); OpenPortal must check ObjectModeOpened=2 (skill rule).
- **Unproven legacy quirk:** a legacy reader reads a u64 at UNALIGNED `unit+0x0A` as a shrineTextPtr gate `>0` — suspicious inherited read; d2rradar should treat shrine detection as unproven legacy unless validated.

### Item (`unitType == 4`)

The `ItemData` read size on 95041 is `0xB8` (`184`) bytes, versus legacy `144` (`0x90`) — legacy `144` (`0x90`) bytes is too short for `stackQuantity` at `+0x9C`. Use signed interpretation for signed fields (`i32`/`i16` read from LE integers).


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
| equipSlotTag | 0x54 | u16 | if (v & 0xFF00) == 0xFF00 then low byte slot 0x01..0x0C -> body loc |
| invPage | 0x55 | u8 | 0=inv, 3=cube, 4=RoTW category/advanced tab candidate |
| stackQuantity | 0x9C | u8 | only for Gems/Materials/Runes category tabs (values 0..99); requires read >= 0x9D bytes (0xB8 read satisfies) |
| itemExtraData | 0xA0 | u64 pointer | for LocationSocket: extra = u64[ItemData+0xA0]; if extra!=0 parentUnit = u64[extra+0x08]; if parentUnit!=0 parentUnitID = u32[parentUnit+0x08] |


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


Body slot map (`equipSlotTag` when `(v & 0xFF00) == 0xFF00`):

| Slot code | Slot name |
| --- | --- |
| 0x01 | Head |
| 0x02 | Neck |
| 0x03 | Torso |
| 0x04 | LeftArm |
| 0x05 | RightArm |
| 0x06 | LeftRing |
| 0x07 | RightRing |
| 0x08 | Belt |
| 0x09 | Feet |
| 0x0A | Gloves |
| 0x0B | LeftArmSecondary |
| 0x0C | RightArmSecondary |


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


Item location / ownership decision rules (from `structs.ItemUnitData.locationRulesOrder`):

- 1. RoTW category item: build==95041 && !legacyGraphics && itemLoc==0 && ownerNPC==0xFFFFFFFF && (flags & 0x2000)==0 && invPage==4 && native item code in 91 RoTW category codes -> Gems/Materials/Runes tab (Location page 0).

- 2. Shared stash page lookup: itemLoc==0 and ownerNPC in 2..(maxPages+1) where maxPages=5 for 95041 HD else 3 -> shared stash page = ownerNPC-1. Else lookup Sharedstash pseudo-player UnitIDs ordered by unit+0xD8 key (first maxPages entries) -> index+1.

- 3. Vendor: itemLoc==0 and (flags&0x2000)!=0 and ownerNPC==0xFFFFFFFF.

- 4. Main-player owned (isMainPlayerItemOwner): itemLoc==0 -> invPage 0 Inventory, invPage 3 Cube (reported page 0), else Stash (reported page 0).

- 5. itemLoc 1 -> Equipped (main owner) or Mercenary (flags&0x800000 !=0); itemLoc 2 -> Belt; 3/5 -> Ground; 6 -> Socket; 4 -> Cursor (owner filter is NOT applied to cursor; LocationCursor is set unconditionally).

- itemOwner rule: true if mainPlayer.UnitID!=0 && itemOwnerNPC==mainPlayer.UnitID; else false if configuredName!="" && mainPlayer.UnitID!=0 && mainPlayer.Name matches configuredName (case-insensitive); else fallback itemOwnerNPC==1. Exact UnitID match also accepts main UnitID=1. Note: itemLoc=1 merc check only after main-owner check.

- Native item ID remap: ItemData/unit+4 native row id is mapped through ItemProfile.CanonicalItemID -> retail canonical 0..691. 95041 RoTW pack inserted 15 rows before misc potions shifting 151 IDs (hpo canonical 524); NEVER use legacy 93787 numeric item IDs in logic — use generated item.Name or native code.


### Item IDs: native row ID vs canonical item ID

- `unit + 0x04` (`txtFileNo`) on an item is the **native item row ID** from the game tables, not a stable legacy item ID. Map it through the versioned item profile (`ItemProfile.CanonicalItemID`) or use its generated name/native code.
- Reign of the Warlock inserted 15 rows before misc potions and shifted 151 IDs (for example canonical `hpo` is canonical ID `524`); **never use legacy 93787 numeric item IDs in logic**.
- Profile constants (`tables.itemConstants`): retail canonical item range `0..691`; non-retail custom range `692..738` (a separate server profile, not retail items); max stat count `2048`; max item native skill ID for icons `1024`.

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


Map seed on 95041:
- ActMisc: same chain -> actMisc = u64[levelPtr+0x1C8] (legacy 93787 used unit+0x20 -> act -> act+0x78; do not use on 95041) (do not use the 93787 `unit+0x20 -> act -> +0x78` chain).
- `initHash` = `u32[actMisc+0x840]`; `endHash` = `u32[actMisc+0x860]`.
- Forbidden: Do NOT read u32 at actMisc+0x868 (it is level-list pointer); do NOT pass endHash directly as map seed without reverse hash.
- Reverse hash: endHash == (mapSeed * 0x6AC690C5 + 666) & 0xFFFFFFFF -> mapSeed = ((endHash - 666) & 0xFFFFFFFF) * 0x8A3E6E0D (2319347213) & 0xFFFFFFFF. Canonical utils.GetMapSeed additionally REQUIRES (initHash ^ mapSeed) != 0 else returns `found=false`.
- Evidence: LIVE ACCEPTED with coordinates and pathing.

Machine-readable pointer chains in `dereferenceChains` (`playerPosition`, `objectOrItemPosition`, `playerAreaChain`, `mapSeedChain95041`, `playerFullStats`, `questFlagsFull`, `ping`, `expansion`, `activeSkillBankRva`) express steps as `{op, from, add, out}` records and should be followed with a pointer guard after each `readU64`.

## StatListEx, stats, states, and fixed point

Stat list root is `st = u64[unit + 0x88]` (`structs.StatListEx.fromUnit`; require `st >= 0x10000`). Engine flags word at `st + 0x1C` (`u32`, engine sign bit `0x80000000`).

| Header / layout item | Value |
| --- | --- |
| baseHeader | {"ptrOff":"0x30","countOff":"0x38"} |
| fullHeader | {"ptrOff":"0xE8","countOff":"0xF0"} |
| deadHeaderLegacy (NEVER READ) | {"ptrOff":"0xA8","countOff":"0xB0","evidence":"DEAD on live 95041 (ptr=1, count=0); never read"} |
| selection rule | fullStatsList: try full (+0xE8/+0xF0) via getStatsList; if result len==0 fall back to base (+0x30/+0x38). Player BaseStats always from +0x30. Monster stats try full then base. Item BaseStats come from +0x30 and full stats via the fullStatsList rule. |
| headerGuards | ptr >= 0x10000 and 1 <= count <= 0x800 (2048); read EXACT count*8 bytes and require full length |
| record (8 bytes) | {"size":8,"layer":"u16 @+0 (base layer 0)","statId":"u16 @+2","rawValue":"i32 @+4"} |


Commonly used stat IDs (the versioned runtime profile and `structs.StatListEx.statIds` catalog contain the full **368-ID** build-95041 map):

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


Stat ID caveat: `Life=6` and `MaxLife=7` are verified against native 95041 stat IDs (an inherited comment claiming `7=Life` is off by one). Resistance IDs are 39/41/43/45.

API representation: every record in `stats` has a readable `name` alongside its numeric ID. `statValues` is a convenience map of the first normalized value per ID (`strength`, `dexterity`, `gold`, `fireResist`, etc.); unknown IDs are named `stat_<id>`. Use the original layered `stats` array when layer-specific semantics matter.


### Fixed-point and per-level scaling

Preserve `rawValue` as signed `i32` before scaling (resistances and other stats can be negative). Exact inherited scaling formulas from `structs.StatListEx.scaling`:

- Life/MaxLife/Mana/MaxMana/Stamina/MaxStamina: value = raw >> 8 (fixed-point 256; e.g. 15104 -> 59)

- ColdLength/PoisonLength: raw / 25; DeadlyStrikePerLevel: raw / 0.8; HitCausesMonsterToFlee: raw / 1.28; AttackRatingUndeadPerLevel: raw / 2

- Per-level group (MagicFind/ExtraGold/DamageDemon/DamageUndead/DefensePerLevel/MaxDamage/MaxDamagePercent/Str/Dex/Vit/Thorns PerLevel): max(raw/8, 1); LifePerLevel/ManaPerLevel: max(raw/2048, 1)

- ReplenishDurability/ReplenishQuantity: if raw>0 max(2/raw, 1); RegenStaminaPerLevel: raw*10; LevelRequirePercent: -raw; AttackRatingPerLevel: max(raw,15) [inherited scaling formula]


- Arithmetic-shift nuance: Go's `>> 8` on a signed `i32` rounds negative fixed-point values toward negative infinity. Document and test the chosen signed conversion (or divide-by-256 truncation) rather than treating negative values as unsigned.
- Monster reader quirk to avoid: a legacy monster-stats reader read from `statPtr+2` with length `count*8` and reads id u16@off, value u32@off+2 (layer skipped). This over-reads 6 bytes past the final record and misaligns if buffer truncated; d2rradar should read count*8 from statPtr and parse 8-byte records cleanly.
- Item modifier chain (when `u64[st+0x1C] & 0x80000000` is set): if (u64[st+0x1C] & 0x80000000)!=0, walk from last = u64[st+0x90] via prev = u64[cur+0x48], break when (u64[cur+0x1C] & 0x40 & 0xFFFFDFFF)!=0 (equivalent to bit 0x40 set), merge base-list (+0x30) entries not already in fullStats. Then walk all list nodes with flags!=0 at +0x1C merging +0x30 base stats into fullStats (and baseStats when parent flags&0x80000000 and node flags==0x80000000). Inherited/needs bounded chain cap (e.g. 64 nodes) and live modifier item proof.

### Player states (`structs.StatListEx.playerStates`)

- Location: `0xAF0` — 6 x u32 words (24 bytes) at st+0xAF0; bit b of word i maps to state ID = 32*i + b (0..191). The bit-index helper passes unsigned `32*i - 1` so that adding `1` wraps to `32*i` (including `0` for word 0).
- Shared stash state: `{'id': 186, 'word': 5, 'bit': 26, 'mask': '0x04000000'}`.
- Never use state `187` as shared stash: Hidedead, not shared stash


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

Build 95041 names **429 contiguous native skill IDs 0..428**. The versioned runtime map is `skills.names`; the full catalog copy is `tables.skillNames`. In HTTP responses, `skills` remains keyed by decimal native ID for programmatic lookup, while `skillList` contains the same records sorted by ID with `id`, `name`, `level`, `quantity`, and `charges`. Unknown IDs use `skill_<id>`.

Not every entry is a learned class skill: IDs 217..220 are identify/town-portal scroll/book pseudo-skills, and charged/item entries can share an ID with an ordinary skill. Deduplication keeps the ordinary base-level entry instead of allowing a charged copy to hide it. Use `level` for class skill rank, `charges` for charged uses, and `quantity` only when that native skill type gives it meaning.


- Left skill: `p1 = u64[sl+0x08]; p2 = u64[p1]; leftSkillId = u16[p2] (three reads: `sl+8 -> p1 -> p2 -> u16 id`)`
- Right skill: `p1 = u64[sl+0x10]; p2 = u64[p1]; rightSkillId = u16[p2] `
- Skill bank records (active hotbar skills) are separate from hotkey bindings below: 16 records x `0x1C` bytes (`0x1C0` bytes), `SkillID = u32 LE @ record+0` (`0xFFFFFFFF` = empty; `0x167` = 359 Tome pseudo-ID). Record `+4/+6` are **not** primary hotkeys.

## Roster, character metadata, UI panels, widget states, waypoints

### Party roster (`RosterOffset`)

| Field | Rule / offset / note |
| --- | --- |
| chain | listHead = u64[base+RosterOffset]; node = u64[listHead+0x148] (skip head); iterate node!=0 via node=u64[node+0x148] |
| name | inline C-string at node+0x00 (max 16 bytes read) |
| playerID | {"off":"0x48","type":"u32","evidence":"static engine verified (cmp [rcx+0x48],edi at 0x100E50); not read by roster traversal"} |
| subList | {"off":"0x78","type":"u64","evidence":"static engine verified; not read by roster traversal"} |
| area | {"off":"0x5C","type":"u32","caveat":"+0x5C is statically unconfirmed; only accept 1..200 else 0; then overwritten from matching player unit by name"} |
| x | {"off":"0x60","type":"u32"} |
| y | {"off":"0x64","type":"u32"} |
| next | {"off":"0x148","type":"u64"} |
| positionMerge | Town positions/area not updated in roster -> overwrite x,y,area from player unit matching exact Name (case-sensitive exact match) when found |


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


- Guards: ptr >= 0x10000, depth <= 16, total nodes <= 4096, visited-set cycle protection, bounded C-strings (64..256B). reference readers lack cycle guards.
- Hire icon skill ID: `Panel 'Skill0'/'Skill1'/'Skill2' child under ListItem; accept 1..1024 present in native skill table (skip 0, 0xFFFFFFFF); parseHDMercOption matches Prayer/Defiance/BlessedAim/Thorns/HolyFreeze/Might only` at `0x960`.

### WidgetState hash lookup (`WidgetStatesOffset`)

- Entry: stateFlags = u64[base+WidgetStatesOffset]; if 0 return none; v2 = u64[stateFlags+8]; if v2==0 none
- Hash: h1 = (flag ^ (flag>>33)) * 0xFF51AFD7ED558CCD (mod 2^64); v4 = 0xC4CEB9FE1A85EC53 * (h1 ^ (h1>>33)) (mod 2^64); bucketIndex = (u64[stateFlags] - 1) & (v4 ^ (v4>>33))
- Chain: entrySlot = v2 + 8*bucketIndex; node = u64[entrySlot]; walk linked list: next = u64[node] until 0, match key flag at u64[node+8]; keep last visited i (init entrySlot); ir = u64[i]; if ir!=0: ptr1 = u64[ir+16]; ptr2 = u64[ptr1+16]; value = u8[ptr2]
- Weapon swap flag: `0xF2D7CF8E9CC08212 (ActiveWeaponSlot = value from GetWidgetState)`. Caveat: inherited from reference reader logic and listed as a live-verification checklist item; bound the chain to e.g. 64 nodes.

### Waypoint table (`WaypointTableOffset` = `0x1D6F5E0`)

- Pointer: structAddr = u64[base+0x1D6F5E0]
- Header must equal: u8[structAddr+0]==0x02 && u8[structAddr+1]==0x01
- Bitmask: 5 bytes at structAddr+2..+7 (40 bits, 39 waypoint order entries); bit index maps to the waypoint order sequence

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


- Scan rule: Scan ALL 138 records in order; skip actionID<0 or >=69; keep FIRST seen bindingType 1 into Key1 and FIRST seen bindingType 0 into Key2. A key is valid iff NOT (b0==0 && b1==0) and NOT (b0==0xFF && b1==0xFF); invalid first-seen still consumes slot? NO: code sets primarySeen=true BEFORE validKeyBytes check (before checking key-byte validity) so first record of that type wins even if its key bytes are invalid/empty (leaves Key empty). Match exact behavior or intentionally document deviation.
- Legacy pitfall: Stale `69 records x 0x14` comments describe a legacy layout. The active 95041 layout is `138 x 0x0A`; legacy `69 x 0x14` loops and fixed blob offsets are fallback paths unreachable when `len(blob) >= 0x560` (always true for 95041).
- Named action IDs in the catalog are a **partial** subset (`43` of action range `0..68`); see `tables.keyBindings.actionIds` in JSON rather than assuming every numeric action ID has a symbolic name.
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


Skill bank selection rule: 16 records x 0x1C bytes (0x1C0 bytes) from active bank RVA (0x1E11330 if selector==0; else 0x1E116B0 if expansion else 0x1E114F0). SkillID = u32 LE at record+0 (0xFFFFFFFF = -1 empty; 0x167=359 Tome pseudo-id; doc ctor default record fields: +0 u32 skill=-1, +4 u32 subid=-1, +8 u8 flag=1, +0xC u32=4, +0x10 u32=0xFF, +0x14 u64=0). Record +4/+6 are NOT primary hotkeys; keys come from action blob.

Active bank RVA chain (`activeSkillBankRva`): read `sel = u8[base + 0x1EBD4B7]` and `expByte = u8[u64[base + 0x1E10688] + 0x5C]` (guard pointer `>= 0x10000`):

| Condition | Active bank RVA |
| --- | --- |
| sel == 0 | 0x1E11330 (SkillBankRuntimeT0) |
| sel != 0 && expByte == 1 (expansion) | 0x1E116B0 (SkillBankExpansionT1SecondHalf = persisted base + 0x1C0) |
| else | 0x1E114F0 (SkillBankPersistedBaseT1) |


## Hover, ping, expansion, FPS, legacy graphics

- `Hover` (`0x1E11220`, inline struct — read 12 bytes at `base+RVA`): `u16` flag at `+0` (engine writes byte `+1`, so LE `u16` is nonzero when hovered), `u32` unitType at `+4`, `u32` unitID at `+8`.
- `Ping` and `Expansion` share pointer global `0x1E10688`: `obj = u64[base+RVA]`; ping is `u32[obj+0x24]`, expansion flag is `u8[obj+0x5C] == 1`. Never infer connection state from ping alone.
- `FPS` (`0x1D6F5B4`) is a direct `u32` value at `base+RVA` — **no** pointer dereference.
- `LegacyGraphics` (`0x1EDA11E`) is a direct `u8` flag at `base+RVA` (nonzero = classic/legacy graphics).
- `LastGameStringObject` strings: only read when `u8[base + 0x25D3040] != 0`; object at `base+RVA` has `ptr = u64[obj]`, `len = u64[obj+8]`; require `ptr >= 0x10000` and `1 <= len <= 256` and read exactly `len` bytes (not a C-string scan). Lobby string readback was not yet live-proven at the doc revision.

## Shared DataTables structures

The `sharedEngineStructures` catalog section documents shared D2R.exe table layouts without duplicating addresses from `engineAddressCatalog`. The DataTables manager array is at RVA `0x1E13C40`, with `0x10`-byte slots and a manager pointer at slot `+0`. Within the manager, items use data/count fields `+0x15C0/+0x15C8`; ItemStatCost uses `+0x1290/+0x1298`. Validate whether a count is rows or bytes before multiplying by a stride.

- `ItemTxtEntry` (`0x1C0`): documented string/code/name/version/damage/weight fields are listed in the catalog; unknown tail-byte placement is not guessed.
- `ItemStatCostTxtEntry` (`0x144`): stat, flags, send bits, multiply/add and description function/value fields.
- `TreasureClassExRow` (`0x304`): name, picks, group/level, quality fields, NoDrop, ten item-name slots and ten probabilities. A fixed TC manager offset is **not** published as verified.

These are reference structures only. The generic v1 runtime reader does not traverse DataTables or call the related function anchors.
