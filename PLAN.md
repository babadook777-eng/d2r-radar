# d2rradar implementation plan

## Цель

Публичный, standalone Windows/Go проект `d2rradar`: external read-only reader D2R и локальный HTTP API. Версионные данные клиента вынесены в JSON-профили с человекочитаемыми описаниями, машинно-читаемыми RVA, структурами, правилами разыменования и provenance. Текущая проверяемая версия — D2R `3.4.95041` (FileVersion установленного `D2R.exe`, SizeOfImage `0x279B000`).

Проект не является форком reference client или POE2Radar. Их подтверждённые идеи и адреса документируются с источниками; чужой код копируется только при совместимой лицензии и с атрибуцией.

## Границы безопасности и публикации

- Только `PROCESS_VM_READ`/query и exact-size `ReadProcessMemory`; никаких записей в память, injection, input automation, создания игр или server-side действий.
- HTTP bind только loopback (`127.0.0.1`/`::1`); non-loopback address отклоняется.
- API read-only: GET только. Нет endpoint'ов для записи, патчей, команд или управления игрой.
- Ограниченные pointer/C-string/list traversal, cycle detection, per-request timeout и unit limits.
- Не публиковать личные YAML/JSON, сейвы, логи, PID/history dumps, credentials, certificates, игровые/CASC assets и закрытые инфраструктурные данные shared-engine.
- Профиль обязан совпасть с FileVersion/SizeOfImage процесса; при сомнении fail closed, не подставлять другой билд.
- Снимок памяти не транзакционен: `capturedAt` и ошибки чтения возвращаются явно; отсутствие unit не доказывает игровое отсутствие без свежести снимка.

## Архитектура

Зависимости направлены в одну сторону:

`cmd -> service -> reader -> winmem`

`cmd -> httpapi -> service/store`; `cmd -> profile`, `reader -> profile`; `winmem` и `profile` не знают об HTTP/reader. `httpapi` не импортирует live reader/winmem.

Один worker владеет reader и периодически собирает новый immutable snapshot; `atomic.Pointer` публикует его целиком. HTTP handlers читают только последний опубликованный снимок и никогда не вызывают RPM. Имя персонажа имеет приоритет при выборе main unit; native flags — ограниченный fallback. Сервис стартует без D2R, attach выполняется повторно worker'ом, `/health` остаётся доступен, а snapshot получает явные `stale`/error semantics.

## Целевое дерево

- `cmd/d2rradar/main.go` — flags, profile load, reader/service lifecycle, graceful shutdown.
- `internal/profile/profile.go` — JSON types, hex addresses, validation, version/layout/field/provenance descriptions.
- `internal/profile/schema.go` — machine schema/validation helpers; никаких адресов конкретного билда в Go.
- `internal/winmem/process.go` — explicit/name attach, module identity, query-only access, Close.
- `internal/winmem/read.go` — exact reads, bounded strings/pointers, partial-read errors.
- `internal/reader/types.go` — DTO Snapshot/Client/Unit/Stat/Position/Menu/Hover, public JSON schema.
- `internal/reader/reader.go` — profile-driven game reader, lazy attach, main-player selection, bounded snapshots.
- `internal/reader/units.go` — UnitTable and linked lists, player/monster/object/entrance layouts.
- `internal/reader/stats.go` — signed stats, fixed-point rules, full/base lists, layers.
- `internal/service/worker.go` — single-owner polling worker, immutable snapshot, atomic publication, stale/attach status.
- `internal/httpapi/server.go` — loopback server, routing, timeouts, Host allowlist, error envelope.
- `internal/httpapi/handlers.go` — health/profile/catalog/snapshot/units endpoints.
- `internal/httpapi/openapi.go` — OpenAPI description from the actual routes/DTO.
- `profiles/95041.runtime.json` — compact validated runtime reader profile.
- `profiles/95041.catalog.json` — complete public reference catalog with AOB/evidence/structures; cross-checked against runtime values.
- `profiles/schema.json` — JSON Schema for external version profiles.
- `docs/OFFSETS_95041.md` — human catalog with value, kind, dereference, evidence and known limitations.
- `docs/STRUCTURES.md` — byte layouts, pointer chains, units/stats/skills/objects/items/quests/keybindings.
- `docs/API.md` — exact requests/responses/errors and examples.
- `docs/SOURCES.md` — source URLs/paths, provenance classes, attribution/license notes.
- `architecture_test.go` — real `go list` import allowlist and forbidden edges.
- `.github/workflows/ci.yml` — Windows vet/test/build/profile validation.
- `.gitignore`, `README.md`, `LICENSE` — sanitized public project hygiene.

## HTTP API v1

- `GET /health` — service status, profile build, attach state and non-sensitive last attach error.
- `GET /api/v1/profile` — active build identity and public version metadata.
- `GET /api/v1/catalog` — profile offsets/layouts/field descriptions and evidence; no runtime pointers by default.
- `GET /api/v1/snapshot` — client, main player, hover/menus and bounded unit sets; query controls types/limit.
- `GET /api/v1/units?type=0&limit=256` — one unit type, deterministic order and explicit truncation.
- `GET /api/v1/openapi.json` — OpenAPI 3 document.
- JSON error envelope `{error:{code,message}}`; no absolute local paths, process memory dumps or raw handles in errors.

## Профиль версии

Профиль содержит: `schemaVersion`, `build`, `fileVersion`, `processName`, `moduleName`, `sizeOfImage`, `source/evidence`, `globals`, `layouts`, `stats`, `fixedPoint`, `unitTypes`, `menus`, `skills`, `quests`, `keybindings`.

Каждый адрес: `{value:"0x...", kind:"rva|structOffset", access:"direct|pointer|doublePointer", valueType:"u8|u32|u64|ptr|inlineTable|...", description, evidence:"static|live|inferred", source}`.

Layout field: `{offset, size, type, description, evidence}`; pointer chains описываются массивом шагов, а не зашиты в consumer. Нулевые/неизвестные адреса не маскируются под валидные: `available:false`, причина обязательна.

## Milestones и приёмка

1. **Research/design freeze** — инвентаризация canonical reference client 95041, shared-engine-research/server и POE2Radar; sources/provenance и exact target schema. Gate: главный инженер сверил catalog и публичную границу.
2. **Profile + low-level reader** — schema/validation, exact read, process identity, generic units/stats. Gate: synthetic tests с captured fixtures, negative partial/cycle/build mismatch tests; полный каталог не обязан иметь runtime consumer.
3. **HTTP API** — loopback server и все v1 endpoints. Gate: selftest запускает server без игры, проверяет health/profile/catalog/OpenAPI/errors и запрещает remote bind.
4. **Live 95041 acceptance** — read-only attach к текущему D2R; сравнить имя/UnitID/Area/coordinates/HP/MP/STA/monsters с прежним проверенным d2rbot. Не отправлять игровой ввод. Gate: сохранить JSON response и SHA-256 binary вне Git.
5. **Public release hygiene** — docs/examples/OpenAPI/CI, secret scan, no generated binaries/logs, clean staged export gates, git commit. Remote GitHub publication — только после отдельного подтверждения пользователя и проверки auth/repo name/license.

## Тестовая модель

- Profile: hex JSON, unknown/missing fields, zero/unavailable addresses, all shipped profiles valid.
- Winmem: current-process fixtures для exact reads/strings; размер/частичное чтение/overflow.
- Reader: synthetic UnitTable с убывающими pointers/cycles/wrong types, signed/fixed-point/layer stats, main selection, object coordinates.
- HTTP: `httptest` для каждого route/status/body, bounds и errors; real listener selftest для loopback lifecycle.
- Architecture: import allowlist positive/negative; stdlib + `golang.org/x/sys/windows` only.
- Все команды с `-mod=readonly`; `go.mod/go.sum` не должны меняться от gates.

## Runbook (целевой)

```bat
go test -mod=readonly ./...
go vet -mod=readonly ./...
go build -mod=readonly -o d2rradar.exe ./cmd/d2rradar
d2rradar.exe -profile profiles/95041.runtime.json -catalog profiles/95041.catalog.json -listen 127.0.0.1:8765
curl http://127.0.0.1:8765/health
curl http://127.0.0.1:8765/api/v1/snapshot
```

Старый учебный `d2rbot` остаётся отдельно и не меняется этим проектом.
