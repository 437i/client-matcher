# Tasks

## 1. Доменный поиск по представлениям title/UF (пункт 2)

- [x] 1.1 Добавить тесты ДО реализации в `backend/internal/domain/client`:
  - карточка с title «Иванов Иван» и UF `LastName=Петров`, `FirstName=Пётр` находит запрос «Петров Пётр» лучшей оценкой по UF и даёт сильное сопоставление;
  - краткая форма SITE «Саша Петров» находит карточку через UF `FirstName=Александр` с алиасной оценкой;
  - запрос «Петров Иван» против конфликтующих title/UF даёт оценку 0 по каждому представлению (полного назначения нет; слова представлений не смешиваются);
  - запрос по title у карточки с конфликтующим UF по-прежнему находит карточку по title;
  - пустой title / пустые UF / карточка только с `UnstructuredName` (базовое представление всегда сохраняется), полностью пустая карточка (оценка 0, сильное false, без паники) и действующие правила `ConfirmedTitleRoles`/`inferredTitleFirstName` сохраняют прежнее поведение;
  - существующие `TestTokenizeCRMNameInfersGivenNameFromTitle`, `TestStage0*`, `TestMatchNameTokens*`, `TestStrongMatchNameTokens*` остаются зелёными (при необходимости добавить новые кейсы, не меняя веса/правила assignment).
  Проверка: целевые новые тесты падают по ожидаемой причине (UF не учитывается локальным поиском).
- [x] 1.2 В `backend/internal/domain/client/name_search.go` добавить построение поисковых представлений CRM: базовое `TokenizeCRMName(card)` всегда и дополнительное независимое UF-представление только при непустом `SourceFullName` и хотя бы одном непустом UF (`LastName`/`FirstName`/`Patronymic`); функции оценки карточки по лучшему представлению (`max` для оценки, `any` для сильного сопоставления). Не менять `MatchNameTokens`, `matchToken`, веса, `maxAssignmentScore`, `StrongMatchNameTokens`, словарь алиасов, `TokenizeCRMName` и CSV-формат Stage 0. Проверка: `go test ./internal/domain/client`.
- [x] 1.3 Перевести локальное ранжирование и проверку сильного сопоставления на новую оценку по представлениям: `backend/internal/adapters/outbound/crm/bitrix24/search.go` (`rank`, `hasStrong` резерва) и `backend/internal/application/services/client_search.go` (`sortSiteCandidates`); CSV-адаптер (`crm/csv/repo.go`) использовать согласованно, не меняя результат для записей без `SourceFullName`. `TestAuthoritativeCRMSearchTokens` оставить без изменений как тест title-only представления `TokenizeCRMName`; новые ожидания поиска по UF добавить отдельными тестами helper представлений/адаптера. Если существующие адаптерные тесты резерва закрепляют title-only `hasStrong` при наличии конфликтной карточки, обновить их ожидание осознанно по M-1 с обоснованием в отчёте. Проверка: `go test ./internal/domain/client ./internal/adapters/outbound/crm/... ./internal/application/services`.
- [x] 1.4 Добавить сквозные/адаптерные тесты пункта 2:
  - Bitrix fake portal: карточка с конфликтующим title и верным UF проходит серверный фильтр и возвращается `Search` (с учётом лимита/ранжирования/сильного резерва), а серверный запрос не меняется; UF-сильный кандидат подавляет слабый резерв, поэтому в этом сценарии резервный широкий OR не вызывается (число вызовов меньше); в сценариях без конфликта счётчики/бюджет/лог прежние;
  - SITE-first сервис/HTTP (с настоящим Bitrix-адаптером или фейком с той же семантикой) возвращает карточку в кандидатах; последующая оценка пары через matcher/HTTP даёт `requires_confirmation` с `crm_title_uf_conflict`/`crm_title_uf_role_uncertain`, не `ready`;
  - ручной поиск по имени (POST и legacy GET) также находит карточку по UF-представлению при конфликтующем title; контракт ответа/статусы не меняются.
  Проверка: целевые тесты `bitrix24`, `http`, `matcher`.

## 2. Дата рождения до обрезки окна (пункт 1)

- [x] 2.1 Добавить тесты ДО реализации:
  - `backend/internal/adapters/outbound/crm/bitrix24` (fake portal, несколько страниц): >200 накопленных карточек с равной релевантностью имени, у карточки за первыми 200 базового порядка (`name asc, ID asc`) совпадающая дата SITE — после полного ключа она входит в окно 200; без даты/с невалидной датой/с `Birthday=nil` порядок и состав прежние; менее релевантное имя с совпадающей датой остаётся ниже более релевантного; ручной вызов с лимитом 50 без даты не меняется;
  - `backend/internal/adapters/outbound/crm/csv`: тот же сценарий с >200 строками и ключом сортировки; отсутствие даты не меняет порядок; `TestStage0FullDataset` вызывает CSV `Search` напрямую с отсутствующей датой (`Birthday == nil`), его snapshot `983405…` не меняется; если обнаружится иной путь Stage 0 — остановиться и вернуться к Plan Review, а не «чинить» snapshot;
  - `backend/internal/application/services`: SITE-first передаёт дату SITE и лимит 200; ручной поиск передаёт отсутствие даты и лимит 50; прежние тесты tie-break/лимита 50/статусов адаптируются к новому контракту порта без изменения ожидаемого результата;
  - проверить, что число HTTP-вызовов Bitrix не увеличивается и бюджет страниц не меняется.
  Проверка: новые тесты падают до реализации (кандидат за 200 теряется; дата не передаётся).
- [x] 2.2 Расширить порт `backend/internal/application/ports/crm_reader.go` опциональными параметрами поиска (лимит и необязательная дата SITE) с документированным контрактом: при валидной дате адаптер применяет ключ `релевантность имени → точное совпадение даты → прежний стабильный порядок` до ограничения лимитом; отсутствующая/невалидная дата не меняет порядок; результаты при `ErrCRMSearchIncomplete` остаются валидными, ранжированными и ограниченными лимитом; при прочих ошибках — `nil` (контракт ошибок не меняется). Обновить все реализации и тестовые фейки `CRMReader`, включая `cmd/integration-diagnostic/bitrix.go` и HTTP/сервисные тесты. Проверка: `go test ./...`.
- [x] 2.3 Реализовать полный ключ до обрезки:
  - Bitrix `rank`/`Search`: сортировка `score desc → birthdayMatch desc → нормализованное имя asc → ID asc` по всем накопленным записям до `min(limit, ...)`; `birthdayMatch=false` при nil/невалидной дате; `MatchNameTokens`/веса не менять;
  - CSV `Search`: та же семантика `score desc → birthdayMatch desc → key asc` до ограничения лимитом;
  - `SearchSiteCandidates` передаёт `siteClient.Birthday` и окно 200; `SearchClients` — отсутствие даты и лимит 50; `sortSiteCandidates` и обрезка до 50 сохраняются;
  - не менять `maxPages`, `maxConditions`, `searchTimeout`, `callTimeout`, expandTypos, безопасный откат, слабый резерв, дедупликацию и статусы.
  Проверка: тесты 2.1 зелёные; `go test ./internal/adapters/outbound/crm/... ./internal/application/services ./internal/adapters/inbound/http`.

## 3. Инварианты, документация и проверки

- [x] 3.1 Подтвердить отсутствие изменений вне scope: HTTP handlers/DTO/OpenAPI, `frontend`, `backend/openapi`, миграции, schema, `matching-assessment`, `RuleVersion`, fingerprint, статусы/причины `completed`/`partial`/`not_performed` и тексты ошибок не меняются. Пункт 3 (таймаут/ошибка декодирования следующей страницы) не реализуется до решения владельца; существующие тесты ошибок/partial остаются без изменений.
- [x] 3.2 Обновить `docs/bitrix24-adapter.md`: полный ключ с датой до окна 200, независимые поисковые представления title/UF при конфликте, отсутствие новых запросов/бюджета, сохранение текущего контракта ошибок/partial. `docs/PROJECT_STATUS.md` обновляет координатор после Verify/Review (исполнитель его не меняет).
- [x] 3.3 Выполнить проверки: из `backend/` — `go test -count=1 ./...`, `go vet ./...`, `go build ./...`, `go test -race ./internal/domain/client ./internal/adapters/outbound/crm/bitrix24 ./internal/adapters/outbound/crm/csv ./internal/application/services ./internal/adapters/inbound/http`, `gofmt -l` по изменённым Go-файлам; из корня — `git diff --check`, `openspec validate fix-site-candidate-loss --strict`, `openspec validate --all --strict`; подтвердить сохранение Stage 0 snapshot `983405…`.
- [x] 3.4 Сверить критерии `rules/product-principles.md` и `rules/domain.md`: дата не является жёстким фильтром и не переопределяет релевантность имени; кандидаты с верным UF не теряются; конфликт title/UF не даёт `ready`; новых полей/предупреждений/подтверждений/запросов нет; ручной поиск и сохранение не изменены. Зафиксировать сценарии в отчёте.

## Workflow follow-up

- Plan Review независимым reviewer (GLM 5.4) до Apply выполнен: сначала READY WITH NOTES; замечания M-1, M-2, L-1–L-5, I-1, I-2 разобраны и внесены; узкое повторное ревью — READY; Low R-1–R-3 внесены в артефакты.
- Решение владельца 2026-12-16: Apply пунктов 1–2 одобрен; пункт 3 — вариант A (подтверждённый контракт ошибок/partial сохраняется, отдельный change после завершения текущего пакета).
- Apply выполнен исполнителем GPT-6.2 Sol в Codex CLI 2026-12-16; координатор не запускал Codex.
- Verify: полный прогон исполнителя — 1421 passed / 8 skipped; независимый координатор — 987 passed по ключевым пакетам; Stage 0 snapshot `983405…` не менялся.
- Code Review GLM 5.4: READY WITH NOTES; M-1 test gap (сортировка score vs дата) закрыт добавлением adapter-тестов Bitrix/CSV, узкое повторное ревью — READY; L-1/L-3/I-1–I-4 оставлены в backlog как необязательные/осознанные границы.
- Sync спецификаций и Archive change — отдельно по решению владельца; commit/push координатор не выполнял.
- Изменения worktree по субагенту scout (`.opencode/agents/scout.md`, `.opencode/agents/coordinator.md`, `docs/agent-workflow.md`, `tests/test_agent_infrastructure.py`) не относятся к этому change и не изменялись исполнителем.
