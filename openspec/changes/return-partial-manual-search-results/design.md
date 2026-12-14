# Design

## Context

См. `proposal.md` — Why. Текущее состояние (проверено по коду на `8c19ece`):

- `ClientSearchService.SearchClients(ctx, query)` (`backend/internal/application/services/client_search.go`) обрезает query, вызывает `crmRepo.Search(ctx, query, 50)` и возвращает `clients, err`; при `ports.ErrCRMSearchIncomplete` ошибка уходит наверх. `SearchClients` используется и `GET /api/v1/crm-clients`, и `POST /api/v1/crm-clients/search` (`mode=name`).
- Bitrix-адаптер (`bitrix24/search.go`) при исчерпании бюджета страниц возвращает накопленные ранжированные записи вместе с ошибкой `errors.Join(ports.ErrCRMSearchFailed, ports.ErrCRMSearchIncomplete, errPages)`. SITE-first (`SearchSiteCandidates`) уже распознаёт `ErrCRMSearchIncomplete` (включая `errors.Join`) и отдаёт `partial` + `page_budget_exceeded` с накопленными кандидатами, включая пустой список.
- `ClientHandler.SearchManual` (`handlers/client_handler.go`) для `mode=name` вызывает `SearchClients`; любая ошибка сразу идёт в `respondError`, где `mapError` превращает `ErrCRMSearchIncomplete` в `502 crm_search_failed`; кандидаты теряются. `mode=id` вызывает `GetCRMClient` → `GetByID`.
- DTO `SiteCandidateSearchResponse` уже содержит `candidates`, `search_status`, `search_reason`; `SiteCandidateSearchResponse` привязан к SITE-карточке. Для ручного ответа DTO не было: `SearchManual` отдавал массив `[]CRMClientResponse`.
- OpenAPI: `POST /api/v1/crm-clients/search` описан с ответом `200` — массив `CRMClientResponse`. Parity-тест `openapi_parity_test.go` проверяет статусы и прямое декодирование массива; `bitrix24_test.go` `TestBitrixWeakReserveSearchResponses` ожидает для ручного POST и GET при исчерпании бюджета `502 crm_search_failed`.
- Frontend: `useManualCrmSearch` (`api/client.ts`) требует `Array.isArray(data)`; `workflow.ts` хранит `manual: {query, status, candidates, requestId, errorMessage, validationError}`; `manual-search-succeeded` принимает `candidates`; `CrmCandidates` показывает `partial` только для автовыдачи (`result.search_status === 'partial'`). Тестовые mock-ответы POST (`test/utils.tsx`, `App.test.tsx`, `App.safety.test.tsx`) возвращают массивы.

## Goals / Non-Goals

**Goals:**
- `POST /api/v1/crm-clients/search` при `ErrCRMSearchIncomplete` в `mode=name` возвращает `200` с объектом `{candidates, search_status: "partial", search_reason: "page_budget_exceeded"}` и накопленными кандидатами (включая пустой список).
- Обычный успешный POST возвращает объект `{candidates, search_status: "completed"}` для `name` и `id`; `mode=id` — ровно одна карточка.
- Frontend корректно валидирует и отображает новую форму, различает полную, частичную непустую, пустую частичную и ошибочную выдачу.
- Legacy GET и классификация остальных ошибок не меняются.

**Non-Goals:**
- Возврат `partial` для `GET /api/v1/crm-clients`.
- Возврат накопленных кандидатов при ошибках, не являющихся исчерпанием бюджета (транспорт, таймаут, некорректный ответ/данные, отмена, входящий дедлайн).
- Изменение бюджета страниц, резерва, ранжирования, matching, оценки пары, подтверждения и сохранения.
- Изменение `mode=id` (кроме формы успешного ответа-объекта).
- Синхронизация и архивация других change.

## Domain Concepts

- **Полный ручной результат (`completed`).** Предусмотренный алгоритм поиска завершён; `candidates` содержит 0–50 карточек (для `name`) или ровно одну (для `id`); `search_reason` отсутствует.
- **Частичный ручной результат (`partial`).** Поиск по имени остановлен только из-за исчерпания общего бюджета страниц CRM; `candidates` содержит накопленные ранжированные карточки (0–50); `search_reason` равен `page_budget_exceeded`. Неполнота — характеристика просмотренного множества, а не идентичности выбранной карточки.
- **Ошибка ручного поиска.** Любая иная ошибка (источник, транспорт, таймаут, некорректный ответ/данные, отмена, входящий дедлайн, валидация); ответ — прежний `ErrorResponse` без массива кандидатов.

## Decisions

### 1. Контракт POST: объект только для POST (вариант A архитектора)

`POST /api/v1/crm-clients/search` при `200` возвращает JSON-объект:
```json
{ "candidates": [ ... ], "search_status": "completed" | "partial", "search_reason": "page_budget_exceeded" }
```
- `candidates` — всегда массив (не `null`), элементы — существующий `CRMClientResponse`.
- `search_status` — `completed` или `partial`; `not_performed` не применяется.
- `search_reason` присутствует только при `partial` и равен `page_budget_exceeded`.
- Запрос `oneOf` (`ManualSearchByNameRequest`/`ManualSearchByIDRequest`) не меняется.

Отвергнуто: объект и для GET (ломает legacy без пользы), массив с заголовком `X-Search-Status` (старый клиент примет частичную выдачу за полную), оставить 502 (не решает задачу).

### 2. Пустой partial — `200 partial []`

Пустая частичная выдача означает «в просмотренной части совпадений нет, поиск не завершён» и отличается от `completed []` и от технической ошибки. Возвращать 502 при пустом списке нельзя: семантика определяется причиной завершения, а не числом найденных карточек. Это симметрично SITE-first.

### 3. `mode=id` — `completed` с одной карточкой

`mode=id` использует `GetCRMClient` (`GetByID`) и не участвует в бюджете страниц; успех — `{candidates: [card], search_status: "completed"}` без `search_reason`. 404 `crm_client_not_found` и прочие ошибки прежние. Единая форма ответа позволяет frontend не разветвлять декодирование по режиму.

### 4. Где формируется результат: application service

В `application/services` добавляется результат ручного поиска по имени (`ManualSearchResult{Candidates, SearchStatus, SearchReason}`) и метод (например, `SearchManualClients(ctx, query)`), который переиспользует `crmRepo.Search(ctx, query, searchLimit)`:
- `ErrCRMSearchIncomplete` (в т.ч. в `errors.Join`) → `partial` + `page_budget_exceeded` с накопленными кандидатами;
- иная ошибка → ошибка как есть;
- приоритет входящего контекста (`ctx.Err()`) сохраняется: после вызова и перед возвратом, как в `SearchClients`;
- `SearchClients` остаётся без изменений для legacy GET; `GetCRMClient` — для `mode=id`;
- `mapError` в `response.go` не меняется.

HTTP handler только выбирает режим и формирует DTO (`ManualSearchResponse`), не размещая бизнес-правила.

### 5. Остальные ошибки не меняются

Меняется только обработка `ErrCRMSearchIncomplete` для POST `mode=name`. Остальное — прежние статусы: 502 `crm_search_failed`/`crm_source_invalid_response`/`invalid_source_client_data`, 503 `crm_source_unavailable`, 504 `timeout`, 499 `request_canceled`, 400 `invalid_body`/`query_too_short`, 404 `crm_client_not_found`, 413 `request_too_large`. Ошибка после прочитанных страниц, не являющаяся исчерпанием бюджета, по-прежнему не даёт `partial` и кандидатов.

### 6. Legacy GET остаётся без изменений

`GET /api/v1/crm-clients?q=...` при успехе возвращает массив, при исчерпании бюджета — `502 crm_search_failed` без кандидатов, без новых заголовков и параметров. Различие POST и GET явно фиксируется в спеке.

### 7. Frontend

- `api/schema.d.ts` перегенерируется из обновлённого OpenAPI (`npm run api:types`); `ManualSearchRequest` остаётся из схемы, добавляется тип ответа.
- `useManualCrmSearch` проверяет объект: `Array.isArray(candidates)`, `search_status` ∈ {`completed`,`partial`}, `search_reason` только при `partial` и равен `page_budget_exceeded`, для `mode=id` — только `completed` и без причины. Непригодный ответ — ошибка (`toApiError`), а не «пустой успех»; старые результаты недоступны для выбора.
- `workflow.ts`: `ManualSearchState` хранит `searchStatus` и `searchReason`; `manual-search-started` сбрасывает их; `manual-search-succeeded` принимает `{candidates, searchStatus, searchReason}`. Техническое состояние выполнения (`status`) и полнота (`searchStatus`) не смешиваются.
- `CrmCandidates`: `partial` для активной выдачи (ручной или автоматической). Тексты для ручного partial:
  - непустой: «Проверены не все карточки. Если нужной карточки нет в списке, уточните фамилию или имя либо найдите её по номеру или ссылке.»;
  - пустой: «Проверены не все карточки. В просмотренной части совпадений нет. Уточните фамилию или имя либо найдите карточку по номеру или ссылке.»
  Предупреждение приоритетнее подсказки «первые 50», сохраняется после выбора карточки, не блокирует оценку и сохранение, не меняет сортировку ручной выдачи. При активном ручном поиске показывается предупреждение ручной выдачи, при очистке — исходная автоматическая выдача и её предупреждение. Ровно один `role="status"` с текстом предупреждения; фокус при появлении предупреждения не перемещается.
- Пустой ручной partial не показывает «Подходящие карточки не найдены» и не считается технической ошибкой.
- Приоритет входящего контекста: если `ctx.Err()` не nil (отмена/дедлайн), возвращается ошибка контекста, а не `partial`, даже если CRM вернул `ErrCRMSearchIncomplete`. `ErrCRMSearchFailed` без `ErrCRMSearchIncomplete` — ошибка 502 `crm_search_failed`, не `partial`.
- Ответ DTO: `candidates` всегда массив (`[]` для пустой выдачи), а не `null`; `search_status` только `completed`/`partial`; `search_reason` только `page_budget_exceeded` и только при `partial`; для `mode=id` — только `completed` без `search_reason`.

## Risks / Trade-offs

- Breaking change POST: старый frontend с `Array.isArray` отклонит новый ответ; внешних потребителей POST, кроме frontend, в репозитории не найдено. → Backend и frontend выпускать вместе; frontend обновляет проверку ответа и типы в том же change.
- Пустой partial может быть принят за «карточки нет». → Отдельные тексты и тесты, отличие от `completed []` и от 502.
- Устаревшее предупреждение при переключении выдачи. → Привязка к активной выдаче, тесты переключения и очистки.
- Смешение лимита 50 и исчерпания бюджета. → Partial имеет приоритет над подсказкой о 50; отдельные тесты.
- Ошибка после прочитанных страниц (не бюджет) остаётся ошибкой без кандидатов. → Явно зафиксировано в спеке и тестах; пересмотр — отдельное продуктовое решение.
- Расхождение OpenAPI YAML/JSON. → Генерация штатным `go generate ./openapi`; parity-тест.

## Verification

- Backend: `go test -count=1 ./...`, `go vet ./...`, `go build ./...`, `go test -race ./internal/adapters/outbound/crm/bitrix24 ./internal/application/services ./internal/adapters/inbound/http`, `gofmt -l` по изменённым файлам, `go generate ./openapi` (из `backend/`) и повторная проверка parity.
- Frontend: `npm run api:types` (воспроизводимость `schema.d.ts`), `npm run typecheck`, `npm run lint`, `npm run test`, `npm run build`.
- Корень: `git diff --check`, `openspec validate return-partial-manual-search-results --strict`, `openspec validate --all --strict`.
- Тесты: сервис (completed, partial непустой/пустой, `errors.Join`, обычная ошибка, контекст, лимит 50); HTTP router (объект для name/id, partial 200, 502 при прочих ошибках, валидация, контекст); OpenAPI parity и декодирование объекта; `bitrix24_test` матрица SITE-first/manual GET/manual POST × complete/budget/source error; frontend workflow/App/safety/доступность/клавиатура (partial непустой/пустой/50, переключение, очистка, непригодный ответ, выбор и сохранение).
- Эвристический проход новичка по ручному partial на синтетических ответах (оценка по правилам, не исследование с сотрудниками).

## Open Questions

Нет.
