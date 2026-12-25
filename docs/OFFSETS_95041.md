# Build 95041 offset catalog

> **Companion machine file:** [`profiles/95041.catalog.json`](../profiles/95041.catalog.json) is the complete, authoritative catalog (all 22 `offsetFields`, 16 `hardcodedGlobals`, 15 AOB signatures, 14 struct groups, 4 table groups, 10 dereference chains, and read-only code anchors). This document is a human-readable index and interpretation guide; if prose and JSON ever differ, verify against the static and live evidence recorded here and update both.

## Module identity and RVA convention

- Target client: **D2R 3.4.95041** (Windows PE `FileVersion` string). Some inherited historical comments say `3.3.95041`; that label is stale for the same build number `95041`.
- `SizeOfImage`: **0x279B000**. Preferred static `ImageBase`: **0x140000000**, but at runtime always compute `VA = actualModuleBase + rva`. Never hardcode `0x140000000` into live reads.
- Fail closed on identity mismatch. Live runtime attach checks Toolhelp `SizeOfImage` (`0x279B000`) fail-closed after selecting the process by PID or name; the offline recovery tool additionally requires the PE `StringFileInfo` `FileVersion` token (`"3.4.95041"`) to match exactly. Do **not** fall back silently to another build number, and do not rely solely on PE `VS_FIXEDFILEINFO` (it truncates the build to 16 bits, e.g. `95041 -> 28251`; `StringFileInfo` `FileVersion` is used for offline identity checks instead). Environment-variable build or raw RVA overrides (an old research mechanism) are **not** supported: the runtime reader only uses the validated profile JSON.
- Addresses marked `usableAsRva: false` (or `rva: "0x0"` for unavailable fields) are **not valid module RVAs**. In particular, `Quests` (`0x1EDA029`) is an instruction displacement artifact (`disp32 + 1`), not a memory address.

### Sections


| Section | RVA | Virtual size | End RVA |
| --- | --- | --- | --- |
| .text | 0x1000 | 0x15D9800 | — |
| .rdata | 0x15DB000 | 0x3AE222 | — |
| .data | 0x198A000 | 0xC98148 | 0x2622148 |


### Unpacked artifacts used for offline verification (not distributed)

Only hashes and sizes are published; binaries and extracted image dumps stay outside the repository.


| Artifact label | SHA-256 | Size (bytes) | Size (hex) |
| --- | --- | --- | --- |
| unpackedExe | 518d60f0d165ba2815c8546d5e4a4877fbf2b4ae382a9e3e601a504849497a42 | 32173776 | 0x1eaeed0 |
| textDump | 69ba37a4ee74c8f485e755d375141d865f73e2188e7c39485b0dcb10f37cf17e | 22910976 | 0x15d9800 |


Verification date: **2026-12-25**. All 15 AOB patterns/hits/RIP targets and hardcoded site byte sequences re-verified in Python against the `.text` dump on 2026-12-25; results embedded here.


## Evidence classes

The catalog separates **static binary proof** from **live use evidence**. Most catalog `liveEvidence` strings describe inherited acceptance from earlier read-only workflows on build 95041, **not** an independent live acceptance test of the current integrated `d2rradar` reader and HTTP API. For the current reader's live-versus-synthetic boundary, see the [Current runtime consumption and proof boundary](#current-runtime-consumption-and-proof-boundary) section below and [SOURCES.md](SOURCES.md).


| Evidence label / family | Meaning | How d2rradar should treat it |
| --- | --- | --- |
| `static_aob_verified` | Unique/expected AOB hits and RIP-relative displacement target re-verified against the unpacked 95041 `.text` bytes. | Strong static identity evidence; still verify module build/size at runtime. |
| `static_semantic_verified` | Instruction semantics (getter, screen ID arithmetic, field widths, cmove pair) confirm meaning and address; AOB alone may have decoy hits. | Use documented formula/anchor, not raw first pattern hit (e.g. UI anchor vs `0x9ACE0`). |
| `static_site_verified` | Packet/handler copy site and byte length confirmed statically. | Address is real, but semantic completeness still matters (e.g. `QuestCompletionInfo` omits intermediate stages). |
| `live_accepted` | Used by a reader path that passed prior live read-only flows on 95041. | Supported by prior live use (scope varies per entry); d2rradar still bounds reads and handles partial failures. |
| `inherited_live_used (checklist item N)` | Referenced by features exercised in prior live workflows; some sub-fields were not independently proven. | Treat checklist caveats as open verification items. |
| `static_and_offline_proven` (+ live transition pending) | Opcode handler/copy proven statically/offline; recorded revision noted live transition acceptance still pending at that time. | Primary quest flags layout source with strong static evidence; current reader's 27-entry `quests` output is now also live-observed in integrated in-game acceptance (state transitions still bounded by snapshot `stale`/`warnings`). |
| `struct_displacement_not_rva` | Number recovered from an instruction operand is a displacement, not an RVA. | Never dereference (`Quests`). |
| `unavailable` / `not_derived_for_95041` / `not_applicable` | Feature root is absent, zeroed, or outside the image for this build. | Mark unavailable and skip reads; never substitute a guessed default. |
| `inferred / NOT WIRED` | Candidate addresses from another profile/disp scan without verified semantics. | Disabled experimental entries only; excluded from normal snapshots. |


## `offsetFields` — address, access rule, and availability

In the table below, the last column reflects historical catalog usage flags ("used in prior live reader flows"), **not** whether the current `internal/reader` consumes the field (see [Current runtime consumption and proof boundary](#current-runtime-consumption-and-proof-boundary) for exact runtime consumption and current live proof).


| Field | RVA | Kind | Dereference / access rule | Usable as RVA | Used in prior live reader flows |
| --- | --- | --- | --- | --- | --- |
| `GameData` | 0x25D3040 | data_address | initialization block note; not used as generic game-data root | True | False |
| `UnitTable` | 0x1EBD5F0 | bucket_table | base+RVA is bucket-0 head array (no deref); category c bucket base = base+RVA+c*0x400 | True | True |
| `UI` | 0x1ECD2E2 | ui_byte_array_anchor | OpenMenus buffer = [base+RVA-0xA, size 0x16D]; MapShown = byte[base+RVA] = buffer[0x0A] | True | True |
| `Hover` | 0x1E11220 | struct_global_inline | read 12 bytes at base+RVA: flag u16@0, unitType u32@4, unitID u32@8 | True | True |
| `Expansion` | 0x1E10688 | pointer_global | ptr = u64[base+RVA]; expansion = u8[ptr+0x5C] == 1 | True | True |
| `RosterOffset` | 0x1ED3900 | pointer_global | head = u64[base+RVA]; first member node = u64[head+0x148]; next = u64[node+0x148] | True | True |
| `PanelManagerContainerOffset` | 0x1E27FE0 | pointer_global | rootPanel = u64[base+RVA]; childrenPtr = u64[root+0x58]; numChildren = u8[root+0x60] | True | True |
| `WidgetStatesOffset` | 0x1EF5918 | pointer_global | stateFlags = u64[base+RVA] (== gameCtx+8); hash map traversal (see structs.WidgetState) | True | True |
| `WaypointTableOffset` | 0x1D6F5E0 | pointer_global | structAddr = u64[base+RVA]; buffer = 0x100 bytes at structAddr; header u8[0]==0x02,u8[1]==0x01; 40-bit mask = 5 bytes u8[2..7] | True | True |
| `FPS` | 0x1D6F5B4 | scalar_global_direct | u32 value directly at [base+RVA] (NO pointer deref) | True | True |
| `KeyBindingsOffset` | 0x0 | unavailable | never dereference | False | False |
| `KeyBindingsSkillsOffset` | 0x1E114F0 | skill_bank_persisted_base | RVA is stored pure and converted to VA (`moduleBase+RVA`) only after selecting the active 16-record bank via 0x1EBD4B7 + Expansion | True | True |
| `QuestInfo` | 0x1ED9F78 | pointer_global_double_deref | wrapper = u64[base+RVA]; flagsPtr = u64[wrapper+0]; read exact 96 bytes at flagsPtr | True | True |
| `QuestCompletionInfo` | 0x1ED9F80 | pointer_global_alternate_disabled | same [[g]] chain as QuestInfo (96B) but NOT read for the primary game-data snapshot | True | False |
| `TZ` | 0x0 | unavailable | fallback {ptr,count@+8} struct absent in 95041; never read when 0 | False | False |
| `TZConfig` | 0x0 | unavailable | not wired for 95041 (0) | False | False |
| `TZNextStartTime` | 0x0 | unavailable | not wired for 95041 (0) | False | False |
| `TZEnabled` | 0x0 | unavailable | not wired for 95041 (0) | False | False |
| `Quests` | 0x1EDA029 | not_an_rva | NEVER dereference: value is disp32(0x1EDA028)+1 from loop mov byte [rax+r13+0x1EDA028],0 | False | False |
| `Ping` | 0x1E10688 | pointer_global | structPtr = u64[base+RVA]; pingMs = u32[structPtr+0x24] | True | True |
| `LegacyGraphics` | 0x1EDA11E | byte_global_direct | u8 flag directly at [base+RVA] (nonzero = classic/legacy graphics) | True | True |
| `CharData` | 0x1E147D8 | pointer_pair_header | header at base+RVA: {charArrayPtr u64 @+0, count u64 @+8}; array is u64 pointers to char meta structs | True | True |


### Field notes, static/live evidence, and sources


| Field | Static evidence | Live evidence | Note |
| --- | --- | --- | --- |
| `GameData` | static_aob_verified (refs=2; legacy formula gives wrong 0x25D2F18 with 0 refs) | not_applicable | Init of 0x20-byte block; coincides with profile95041.LastGameValidRVA byte |
| `UnitTable` | static_aob_verified (refs=15; next ptr instruction at 0x72053 = 48 8B 99 58 01 00 00) | live_accepted (prior player/monster/object/item unit readers) | 128 u64 head pointers per unit category |
| `UI` | static_semantic_verified (13 hits all satisfy target-screenID == 0x1ECD2D8; anchor hit 0x15651B has mov ecx,0xA) | live_accepted (live menus/QuitMenu 0x09/Stash used in accepted flows) | Always use 0x1ECD2E2, not first pattern hit 0x9ACE0 (which targets 0x1ECD2EC) |
| `Hover` | static_aob_verified (set at 0x9FF14 imm=1, clear at 0xA025B imm=0, both disp 0x1E11221 -> base 0x1E11220) | inherited_live_used (checklist item 2) | Engine writes byte at +1; little-endian u16@0 reads nonzero -> IsHovered |
| `Expansion` | static_semantic_verified (getter at 0x82C90; refs ~430/422; AOB has 2 hits, second 0x84C90 -> 0x1E12688 is unrelated) | live_accepted | Reading Uint16 at +0x5C also works because only the low byte is meaningful; use u8. |
| `RosterOffset` | static_aob_verified (refs=66, body byte-identical to earlier build layout) | inherited_live_used (checklist item 5) | Main player prepended from player unit, head node skipped |
| `PanelManagerContainerOffset` | static_aob_verified (refs=5; write side after game ctx 0x1EF5910) | live_accepted (panel readers used in live hire/lobby checks) | Write site 0x653F17 preceded by load of GameCtx 0x1EF5910 |
| `WidgetStatesOffset` | static_aob_verified (refs=257, equals GameCtx 0x1EF5910 + 8) | inherited_live_used (checklist item 6: GetActiveWeaponSlot) | WeaponSwap key 0xF2D7CF8E9CC08212; d2rradar must bound hash-chain walks |
| `WaypointTableOffset` | static_aob_verified (refs=5; Waypoints-FPS=0x2C) | inherited_live_used (checklist item 10) | dataAddr ptr at structBuf+0x10 is read by WaypointTableData but decodeWaypointMasks uses structBuf[2..7] directly |
| `FPS` | static_aob_verified (refs=3; lea string 'DebugDisplayFPS') | live_accepted | Adjacent to Waypoints (difference 0x2C) |
| `KeyBindingsOffset` | unavailable (5-byte legacy pattern '48 8D 05 AF EE' absent; field never read) | not_applicable | Must remain 0 |
| `KeyBindingsSkillsOffset` | static_aob_verified (refs=9, init loop 0x2FC2A stride 0x1C count 0x20) | live_accepted (active-bank fix for F2/-1) | For d2rradar store pure RVA and compute bank RVA (0x1E11330 / 0x1E114F0 / 0x1E116B0) WITHOUT pre-adding moduleBase |
| `QuestInfo` | static_aob_verified (unique AOB at 0x178F1F; opcode 0x28/subcmd 6 handler 0xFC480 jmp 0x178F00; copies 96B from packet+7) | static_and_offline_proven; live transition acceptance was still pending at the verification revision; runtime primary source | 48 u16 LE words; use slot indices in tables.questSlots |
| `QuestCompletionInfo` | static_site_verified (opcode 0x29 handler 0xFC580 copies packet+1 96B) | explicitly_not_primary (completion-only, omits intermediate stages) | Preserved for reference only; do not use for quest routing |
| `TZ` | unavailable (hardcode 0x29B2DF0 >= SizeOfImage 0x279B000) | not_applicable | 95041 TZ timers exist as candidates only (see hardcodedGlobals.tzCandidates95041) |
| `TZConfig` | not_derived_for_95041 | not_applicable | In clampStaticOffsets list but absent from Offsets95041Table -> zero default |
| `TZNextStartTime` | not_derived_for_95041 | not_applicable | Zero default |
| `TZEnabled` | not_derived_for_95041 | not_applicable | Zero default |
| `Quests` | struct_displacement_not_rva (AOB at 0xCB65CA; two 41-byte UI byte tables at 0x1EDA028 and +0x38=0x1EDA060) | not_applicable | Passes clampImageOffset (<SizeOfImage) so remains nonzero 0x1EDA029 in Offset struct; must be quarantined in d2rradar |
| `Ping` | static_aob_verified (0x152E71 loads [0x1E10688], then 8B 58 24 mov ebx,[rax+0x24]; 'DebugDisplayPing') | inherited_live_used (checklist item 4; never infer Connected from ping) | Same singleton as Expansion (game profile client singleton) |
| `LegacyGraphics` | static_aob_verified (refs=21, cmp byte [rip+disp],0) | live_accepted (gates RoTW HD stash rules) | Gates shared stash maxPages 5 vs 3, category tab 4, stashGoldPageCount 6 vs 4 |
| `CharData` | static_semantic_verified (cmove pair at 0x4C898D: main 0x1E147D8 refs=12, alt 0x1E14818 refs=22; flags word@+0x122 read at 0x4DE9F6) | inherited_live_used (checklist item 9: GetCharacterFlags) | count must be 1..47 (maxCharCount 47); char name inline C-string at charStruct+0x10; flags u16 @+0x122 |


## Hardcoded globals and auxiliary anchors


| Name | RVA | Kind | Rule / note | Evidence |
| --- | --- | --- | --- | --- |
| `GameCtx` | 0x1EF5910 | pointer_global | WidgetStatesOffset = GameCtx + 8 | verified: loaded at 0x653F10 before PanelManager write (48 8B 05 F9 19 8A 01); ~2092 disp refs |
| `UIArrayBase` | 0x1ECD2D8 | array_base |  | verified: value-id == 0x1ECD2D8 for all 13 UI AOB hits; size read 0x16D (365) bytes |
| `CharDataAlt` | 0x1E14818 | pointer_pair_header |  | verified at 0x4C898D mov rcx,[0x1E14818], refs=22 |
| `SkillBindingsSelector` | 0x1EBD4B7 | byte_global_direct |  | verified RIP refs at 0x150146, 0x14FFBF, 0x1CB209 and 176 disp refs overall |
| `SkillBankRuntimeT0` | 0x1E11330 | skill_bank_16x0x1C | used when u8[0x1EBD4B7] == 0 (persistedBase - 0x1C0) | verified init loop lea rdi at 0x2FBE0 (disp pos 0x2FBED) and lea at 0x150158 -> 0x1E11330 (5 disp refs) |
| `SkillBankPersistedBaseT1` | 0x1E114F0 | skill_bank_32x0x1C_base | active 16-slot bank = T1[0..15] (this RVA) when selector!=0 and NOT expansion; full persisted table 32 records (0x380 bytes) | verified 9 refs; ctor loop 0x2FC2A count 0x20 stride 0x1C |
| `SkillBankExpansionT1SecondHalf` | 0x1E116B0 | skill_bank_16x0x1C | active bank when selector!=0 and Expansion==1 (persistedBase + 0x1C0; reached by engine as T1 + 16*0x1C via index from 0x14E150, so 0 direct RIP disp refs expected) | derived by pointer arithmetic in engine selector; cross-checked by experimental research layout + live F2 fix |
| `HotkeyTableBase` | 0x19E85E0 | action_record_array | 138 records x 0x0A bytes = 0x564 bytes; native record {u32 actionID @+0 (implicit 0 for record 0), key u16 @+4, bindingType u16 @+6 (+ flags @+8)} | verified: preset copy at 0x15A1BD loads lea rcx,[0x19E85E0] and mov r8d,0x564; 31 disp refs; engine scan loop at 0x1CB286 advances by 0x0A |
| `KeyBindingsBlobRVA` | 0x19E85E4 | compatible_blob_key_base | equals HotkeyTableBase + 4; read 0x560 (1376) bytes from base+RVA to cover bytes [4..0x564) of raw table. Record r key is at blob[r*0x0A], actionID u32 at blob[r*0x0A-4] for r>0 (implicit 0 for r=0), bindingType u16 at blob[r*0x0A+2] | verified by static reverse engineering, profile decoding, and 2 direct refs to +4; 138x0x0A scan live belt/respec accepted; live_accepted (belt 1..4 and respec regression) |
| `SelectedCharacterRVA` | 0x0 | unavailable | always 0; fallback to UI panel CharacterSelectPanel/Background/CharacterList/View/Container -> ListItem0 -> Name -> ExtraText3 (ListItem0 fallback is first-row heuristic, NOT live arrow-selection proof) |  |
| `LastGameValidRVA` | 0x25D3040 | byte_global_direct | if u8[base+RVA]==0 return ''; gates LastGameName/Pass objects | same address as GameData AOB target (mov byte write at 0xC0756C); recovered by static reverse engineering; lobby string readback was not yet live-proven at the verification revision |
| `LastGameNameRVA` | 0x25D2F20 | string_object | obj = base+RVA; ptr = u64[obj], length = u64[obj+8]; require 0x10000<=ptr and 1<=length<=256; read EXACT length bytes (not inline C-string). Only read if LastGameValid!=0 | RE static recovery; NOTE: 0 direct RIP-relative disp refs to 0x25D2F20 found in .text scan (likely computed via enclosing struct base/index); not yet live-proven at the verification revision |
| `LastGamePassRVA` | 0x25D2F78 | string_object | same string_object layout as LastGameNameRVA (0x25D2F20 + 0x58) | same caveat: 0 direct RIP disp refs (computed addressing); not yet proven at doc revision |
| `JoinCharacterNameObjectRVA` | 0x25D2FD0 | string_object_reference_only | same string_object layout; copied into join-request field at code 0x4CD674..0x4CD718. NOT live selected character. Not read by the runtime reader (profile has no field for it). |  |
| `KeyStateBitset` | 0x1F2D698 | bitset_32bytes_256keys | 256-bit array: byte[key>>3], bit (1<<(key&7)); populated from WM_KEYDOWN/WM_KEYUP via WndProc (NOT GetAsyncKeyState). Useful read-only for d2rradar. | verified: lea r9,[0x1F2D698] at 0xBB60BB (disp ref at 0xBB60BE); 5 total disp refs; statically verified from instruction references |
| `tzCandidates95041` | multiple (see JSON) | candidate group | inferred / NOT WIRED: canonical 95041 TZConfig/TZNextStartTime/TZEnabled are 0 and the terror-zone reader returns no entries for 95041. Candidates come from an alternate profile and a displacement scan found RIP refs to 0x1E10678 (4), 0x1E10680 (1), and 0x1E10430 (4), but Desecrate config/vector semantics for 95041 are unverified. | inferred / NOT WIRED: canonical 95041 TZConfig/TZNextStartTime/TZEnabled are 0 and the terror-zone reader returns no entries for 95041. Candidates come from an alternate profile and a displacement scan found RIP refs to 0x1E10678 (4), 0x1E10680 (1), and 0x1E10430 (4), but Desecrate config/vector semantics for 95041 are unverified. |


## AOB signatures (15)

Patterns are reference signatures for build `95041`, not permission to write memory. Re-verify hit count and expected site on the exact unpacked image; a matching pattern with wrong screen/field target (such as the `UI` decoy) must be rejected.


| Name | Pattern (hex) | Hits | First hit RVA | Expected site RVA | First==expected | Formula | Target RVA | Evidence |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `UnitTable` | `48 03 C7 49 8B 8C C6` | 1 | 0x72043 | 0x72043 | True | u32@rva+7 | 0x1ebd5f0 | aob_rip_target_verified |
| `GameData` | `44 88 25 ?? ?? ?? ?? 66 44 89 25 ?? ?? ?? ??` | 1 | 0xc0756c | 0xc0756c | True | rva+7+disp32(@rva+3) | 0x25d3040 | aob_rip_target_verified |
| `UI` | `40 84 ED 0F 94 05` | 13 | 0x9ace0 | 0x15651b | False | rva+10+disp32(@rva+6) = arrayBase + screenID; anchor screenID=0x0A | 0x1ecd2e2 | aob_semantic_verified |
| `Hover` | `C6 84 C2 ?? ?? ?? ?? ?? 48 8B 74` | 1 | 0x9ff14 | 0x9ff14 | True | u32@rva+3 - 1 | 0x1e11220 | aob_rip_target_verified |
| `Expansion` | `48 8B 05 ?? ?? ?? ?? 48 85 C0 74 08 80 78 5C 01 0F 94 C0 C3` | 2 | 0x82c90 | 0x82c90 | True | rva+7+disp32(@rva+3) (FIRST hit only: second hit 0x84C90 targets unrelated 0x1E12688) | 0x1e10688 | aob_rip_target_verified |
| `RosterOffset` | `48 8B 0D ?? ?? ?? ?? 83 FF FF 74 35 48 85 C9 74 30` | 1 | 0x100e38 | 0x100e38 | True | rva+7+disp32(@rva+3) | 0x1ed3900 | aob_rip_target_verified |
| `PanelManagerContainerOffset` | `48 89 05 ?? ?? ?? ?? 48 85 DB 74 1E` | 1 | 0x653f17 | 0x653f17 | True | rva+7+disp32(@rva+3) | 0x1e27fe0 | aob_rip_target_verified |
| `WidgetStatesOffset` | `48 8B 0D ?? ?? ?? ?? 4C 8D 44 24 ?? 48 03 C2` | 1 | 0x10b8b1 | 0x10b8b1 | True | rva+7+disp32(@rva+3) | 0x1ef5918 | aob_rip_target_verified |
| `WaypointTableOffset` | `48 89 05 ?? ?? ?? ?? 0F 11 00` | 1 | 0x19b768 | 0x19b768 | True | rva+7+disp32(@rva+3) | 0x1d6f5e0 | aob_rip_target_verified |
| `FPS` | `8B 1D ?? ?? ?? ?? 48 8D 05 ?? ?? ?? ?? 48 8D 4C 24 40` | 1 | 0x152dc9 | 0x152dc9 | True | rva+6+disp32(@rva+2) | 0x1d6f5b4 | aob_rip_target_verified |
| `KeyBindingsSkillsOffset` | `48 6B C8 1C 48 8D 05 ?? ?? ?? ?? 48 03 C8 8B 19` | 1 | 0x150171 | 0x150171 | True | rva+11+disp32(@rva+7) (persisted T1 base, NOT always active bank) | 0x1e114f0 | aob_rip_target_verified |
| `QuestInfo` | `48 8B 05 ?? ?? ?? ?? 41 0F 10 00 48 8B 08 0F 11 01 41 0F 10 48 10` | 1 | 0x178f1f | 0x178f1f | True | rva+7+disp32(@rva+3) | 0x1ed9f78 | aob_rip_target_verified |
| `QuestCompletionInfo` | `48 8B 05 ?? ?? ?? ?? 0F 10 41 01 48 8B 10 0F 11 02` | 1 | 0xfc580 | 0xfc580 | True | rva+7+disp32(@rva+3) at handler RVA 0xFC580 (handler-site signature rather than a standalone named constant) | 0x1ed9f80 | site_rip_target_verified |
| `LegacyGraphics` | `80 3D ?? ?? ?? ?? 00 48 8D 54 24 30` | 1 | 0x4c38fc | 0x4c38fc | True | rva+7+disp32(@rva+2) | 0x1eda11e | aob_rip_target_verified |
| `Quests_disp_not_rva` | `42 C6 84 28 ?? ?? ?? ?? 00 49 FF C5 49 83 FD 29` | 1 | 0xcb65ca | 0xcb65ca | True | u32@rva+4 + 1 (struct disp32 0x1EDA028 + 1; NOT an RVA to dereference) | 0x1eda029 | struct_displacement_not_rva |


## Menu byte indices (UI array)


- UI array base RVA: `0x1ECD2D8` (`UIArrayBase`); `offsetFields.UI` anchor RVA is `0x1ECD2E2` (`UIArrayBase + 0xA`).
- Read buffer: `0x16D (365) from moduleBase+UI-0xA`.
- Map rule: `buffer[0x0A] == byte[moduleBase+UI]`.
- Merc quirk: HasMerc() reads byte at base+UI+0x8 (= UIArray index 0x12 = 18), NOT in the OpenMenus map and its semantics are unverified.

| Menu / flag name | Byte index in UI buffer |
| --- | --- |
| Inventory | 0x01 |
| Character | 0x02 |
| SkillSelect | 0x03 |
| SkillTree | 0x04 |
| ChatOpen | 0x05 |
| NewStats | 0x06 |
| NewSkills | 0x07 |
| NPCInteract | 0x08 |
| QuitMenu | 0x09 |
| MapShown | 0x0A |
| NPCShop | 0x0B |
| Anvil | 0x0D |
| QuestLog | 0x0E |
| Waypoint | 0x13 |
| Stash | 0x18 |
| Cube | 0x19 |
| BeltRows | 0x1A |
| PortraitsShown | 0x1D |
| MercInventory | 0x1E |
| LoadingScreen | 0x168 |


## Read-only code anchors (verification references only)

`codeReferencesReadOnlyRadarMayUse` contains `.text` RVAs used to cross-check static evidence. They are documentation anchors only: d2rradar must never write, patch, hook, or call them.


| Anchor | RVA / verified bytes |
| --- | --- |
| wndProc | 0xBB6950 (prologue 40 55 53 56 57 41 54 41 55 41 56 41 57 verified) |
| keyboardHandler | 0xBB6020 (call site at 0xBB7032: E8 E9 EF FF FF verified) |
| mouseButtonHandler | 0xBB5E30 (prologue verified) |
| framePump | 0x89730 (prologue verified) |
| hoverSetSite | 0x9FF14 |
| hoverClearSite | 0xA025B |
| charDataSelectSite | 0x4C898D |
| charFlagsReadSite | 0x4DE9F6 (0F B7 8C 24 22 01 00 00 movzx ecx,word [r12+0x122] verified) |
| questFullHandler | 0xFC480 (jmp 0xFC48B -> 0x178F00 verified; subcmd==6 check at 0x178F19 bytes 40 80 FF 06 75 48) |
| questCompletionHandler | 0xFC580 |
| hotkeyActionScanLoop | 0x1CB286 (stride 0x0A loop verified) |


## Verified engine address catalog

`engineAddressCatalog` contains 123 unique canonical RVAs: 31 globals, 79 function anchors, and 13 instruction-site anchors. The `aliases` object maps 118 profile/source names through JSON Pointers instead of duplicating records. A repeated address is always an alias, never a second canonical entry.

Each record has a description, RVA, evidence and verification state. Function and site RVAs are offline documentation anchors only: d2rradar never calls, hooks, patches, or writes them. Static address proof is distinguished from live-memory AOB resolution and world-process observation. No unavailable or NOT-verified source entries are imported.

`sharedEngineStructures` contains only DataTables manager fields and row layouts (`ItemTxtEntry` `0x1C0`, `ItemStatCostTxtEntry` `0x144`, `TreasureClassExRow` `0x304`), without repeating addresses. A fixed treasure-class manager offset remains unverified and is not published. See [STRUCTURES.md](STRUCTURES.md) and [SOURCES.md](SOURCES.md).

## Current runtime consumption and proof boundary

Which globals are actually resolved by `internal/reader` at runtime versus present only as catalog documentation, and what is live-proven for the current reader:

| Global / config entry | Read by current `internal/reader`? | Runtime access and consumers |
| --- | --- | --- |
| `UnitTable` (`0x1EBD5F0`) | Yes | Direct inline bucket table (`base + RVA`), categories `0,1,2,4,5` walked by worker (type 3 unused), plus type-0 main scan and item type-4 walk. Core UnitTable preflight gates every snapshot. |
| `UIArrayBase` (`0x1ECD2D8` in `hardcodedGlobals`) / `UI` (`0x1ECD2E2`) | Yes | Menu buffer base (`UIArrayBase` when available, else `UI - MapShown(0x0A)` = `0x1ECD2D8`); reads `0x16D` bytes for `client.menus` and uses `menuBase + 0x12` for `mercenary.hasMerc`. |
| `Hover` (`0x1E11220`) | Yes | Inline 12-byte struct at `base+RVA` → `client.hover` and `corpse.isHovered`. |
| `Expansion` (`0x1E10688`) and `Ping` (`0x1E10688`) | Yes | Same client profile singleton (`u64[base+RVA]`): `+0x24` `u32` → `client.ping`, `+0x5C` `u8` → `client.expansion` and hotbar bank expansion check (`== 1`). |
| `FPS` (`0x1D6F5B4`) | Yes | Direct `u32` at `base+RVA` (no pointer deref) → `client.fps`. |
| `LegacyGraphics` (`0x1EDA11E`) | Yes | Direct `u8` at `base+RVA` → `client.legacyGraphics` and item HD/legacy classification switch. |
| `KeyBindingsSkillsOffset` (`0x1E114F0`) | Yes | Profile `access: direct` → persisted base address `base+0x1E114F0`; `readHotbar` offsets it by `±0x1C0` using `SkillBindingsSelector` (`0x1EBD4B7`) and `Expansion` to pick active 16-slot hotbar bank. |
| `SkillBindingsSelector` (`0x1EBD4B7`, in `hardcodedGlobals`) | Yes | Direct `u8` selector byte for active hotbar bank choice (`0` → `persistedBase - 0x1C0`). |
| `QuestInfo` (`0x1ED9F78`) | Yes (when `mainPlayer != nil`) | Profile `access: doublePointer`: `u64[u64[base+RVA]]` then exact `96`-byte quest flags read → `mainPlayer.quests`. |
| `WaypointTableOffset` (`0x1D6F5E0`) | Yes (when `mainPlayer != nil`) | Profile `access: pointer`: `u64[base+RVA]` then `0x100`-byte read with `02 01` header check and 5-byte mask at `+2` → `mainPlayer.waypoints`. |
| `RosterOffset` (`0x1ED3900`) | Yes (when `mainPlayer != nil`) | Profile `access: pointer`: `u64[base+RVA]` list head, first/next node `+0x148`, node read `0x150` → `mainPlayer.roster`. |
| `QuestCompletionInfo` (`0x1ED9F80`) | **No** | Alternate completion-only packet buffer; kept as static reference, omitted from runtime quest reads. |
| `PanelManagerContainerOffset`, `WidgetStatesOffset`, `CharData` (and `CharDataAlt`) | **No** | Static catalog layout documentation only; runtime reader never walks panels, widget hash chains, or character metadata arrays. |
| `GameData` (`0x25D3040`), `LastGameValidRVA`/`LastGameNameRVA`/`LastGamePassRVA`, `JoinCharacterNameObjectRVA`, `KeyStateBitset` (`hardcodedGlobals`) | **No** | Static reference entries only (lobby string readback never live-proven at verification date). None are read by `internal/reader`. |
| `KeyBindingsOffset` (`0x0`), `TZ*` (`0x0`), `Quests` (`0x1EDA029`) | **Never** | Unavailable, zero, or `struct_displacement_not_rva` entries — quarantined and never dereferenced. |
| `offsetFields` vs `keyBindings.blobRva` (`0x19E85E4`) and `mapSeed` config | Yes (`blobRva` and `paths`/`mapSeed` offsets) | `readKeyBindings` reads `blobReadBytes = 0x560` at `moduleBase + blobRva` directly (RVA from `keyBindings` config, not via a named `globals` entry). `readMapSeed` derives `actMisc` from `mainPlayer` `path` chain (`paths.roomOffset` `0x20` → `roomExtOffset` `0x18` → `levelOffset` `0x90`) plus `mapSeed.actMiscOffset` `0x1C8` rather than a single map-seed global RVA. |

Proof summary for current reader outputs (details in [SOURCES.md](SOURCES.md)):

- **Offline/static verified (2026-12-25):** all 15 AOB patterns and targets, instruction-site byte sequences, structure offsets, 368 stat IDs, 429 skill names, item/area/waypoint/keybinding display tables.
- **Live-observed on 95041:** earlier core v1 HTTP checks (health, profile, catalog, OpenAPI, main-player stats/identity, monsters, Host/method rejection); plus integrated live in-game acceptance of the current reader confirming `/api/v1/player`, `/player/stats`, `/player/skills`, ETag/`304`, gzip, native SSE, main stats/skills, area/class/mode names, `inventory`/`equippedItems` (item base names, classification, locations), `mercenary` normal path (`hasMerc`, `equipped`, uniquely matched `unit`), all 27 `quests` entries, `waypoints` unlock mask, single-player `roster` (prepended main entry), `mapSeed` (internally verified against `initHash`/`endHash`), `leftSkill`/`rightSkill`, `hotbar`/`keyBindings` (also observed in lobby/client context), dashboard and `/docs`.
- **Static + synthetic-test proven only (unobserved in the live acceptance session):** `corpse` DTO in a real death scenario / hover-on-corpse, live socket parent/child linking (`Item.sockets` nesting) on real socketed items, shared-stash pseudo-player page mapping edge cases and foreign-owner item exclusions, ambiguous mercenary-unit omission, multiplayer roster linked-list entries and exact-name coordinate merging, and `mapSeed` comparison against an independently displayed external seed (live value passed internal forward-hash checks only). Inherited `live_accepted` strings on individual catalog entries are distinct from, and do not substitute for, this reader's integrated HTTP acceptance.

## Known build-95041 traps and limitations (summary)

- **GameData (`0x25D3040`):** 0x20-byte initialization block that coincides with `LastGameValidRVA` byte 0; it is not used as a generic game-data root by `d2rradar`, and the legacy formula (`0x25D2F18`, 0 refs) is wrong. Gate `LastGameName`/`LastGamePass` string objects on `u8[base+0x25D3040] != 0`; those lobby strings were not yet live-proven at the doc revision and have 0 direct RIP-relative references (computed addressing).
- **Quests vs `QuestInfo`:** `offsetFields.Quests` (`0x1EDA029`, `usableAsRva:false`) must never be dereferenced; the 41-byte arrays at `0x1EDA028` and `0x1EDA060` are UI/cache bytes, not the wire record. Read full quest flags via `QuestInfo` double-dereference (`wrapper = u64[base+0x1ED9F78]`, `flagsPtr = u64[wrapper+0]`, exact 96 bytes). `QuestCompletionInfo` (`0x1ED9F80`, opcode `0x29`) is completion-only and omits intermediate stages. Details: [STRUCTURES.md](STRUCTURES.md#quests-and-questinfo).
- **Terror Zones (`TZ*`):** `TZ`, `TZConfig`, `TZNextStartTime`, and `TZEnabled` are all `0x0` / unavailable in canonical 95041. The legacy hardcode `0x29B2DF0` exceeds `SizeOfImage` (`0x279B000`). `tzCandidates95041` entries are inferred, unwired, and have unverified Desecrate/config semantics. Canonical 95041 terror-zone fields are zero/unavailable; `d2rradar` reports no Terror Zone data rather than guessing.
- **KeyBindings / skill banks:** `KeyBindingsOffset` is `0x0` (pattern absent). `KeyBindingsSkillsOffset` (`0x1E114F0`) is only the persisted base T1, not always the active bank; select T0 / T1 / expansion T1+half via `0x1EBD4B7` and `Expansion`. Key hotkeys come from the 138 x `0x0A` action table, not skill-bank records `+4/+6`. Stale `69 x 0x14` comments are wrong for 95041.
- **Item IDs and native row IDs:** `unit+0x04` (`txtFileNo`) is a native item row ID on items and must be mapped to canonical item IDs/names. RoTW inserted 15 rows before misc potions, shifting 151 item IDs (e.g. canonical `hpo` = 524); never use legacy numeric item row IDs in logic. Retail canonical IDs span `0..691`; IDs `692..738` in table constants lie outside the standard retail canonical item range and are not standard retail items.
- **Stats fixed point and IDs:** HP/MP/Stamina values are 256-scaled fixed point (`raw >> 8`, with signed values handled carefully); `Life=6`, `MaxLife=7` (an inherited comment saying `7=Life` is off by one). Base list `+0x30/+0x38` vs full list `+0xE8/+0xF0`, exact `count*8` reads, and cap `count <= 0x800` are required.
