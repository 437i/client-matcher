# Design

## Context

См. `proposal.md` — Why. Проверено по коду и тестам на HEAD `30c6509`:

- `backend/internal/adapters/outbound/crm/bitrix24/search.go`:
  - `Search` (60-110) создаёт `searchCtx` с `r.policy.searchTimeout` (12 с), пишет событие замера в `defer`; после `search` входящий `ctx.Err()` имеет приоритет (строки 94-102), затем `searchCtx.Err()` превращает результат в `ErrCRMSearchFailed` (строки 103-108).
  - `search` (153-277) копит `records`; после `collect` при не-`errPages` ошибке сразу возвращает `nil, collectErr` (189-191, 226-228, 255-257). `errPages` даёт `out, errors.Join(ErrCRMSearchIncomplete, errPages)` (273-275). Безопасный откат срабатывает только если `remaining == maxPages` (175-181); резерв и `expandTypos` запускаются только при `collectErr == nil` (199, 249).
  - `collect` (307-378) уменьшает `remaining` и добавляет строки в `records` построчно до проверки `next`/декодирования следующей строки; `m.pages++` выполняется только после полного цикла строк страницы (363-365). Ошибка `errCursor` возникает после декодирования строк страницы (369-375). Ошибка `decodeItem` возвращается как `fmt.Errorf("bitrix24 %s: %w", itemList, err)` (355-358).
  - `rank` (387-421) применяет ключ `score desc → birthdayMatch desc → name asc → ID asc`; `out` ограничивается `min(options.Limit, len(ranked), maxPages*50)` (265-269).
- `backend/internal/application/ports/crm_reader.go:15-27`: контракт `Search` допускает ненулевые кандидаты только при `ErrCRMSearchIncomplete`; при любой другой ошибке — `nil`.
- `backend/internal/application/services/client_search.go`:
  - `SearchClients` (54-65) — legacy GET, любую ошибку возвращает без кандидатов.
  - `SearchManualClients` (73-95) — `Incomplete → partial/page_budget_exceeded`, иначе ошибка.
  - `SearchSiteCandidates` (116-159) — `Incomplete → partial/page_budget_exceeded`, затем `sortSiteCandidates` и лимит 50.
- `backend/internal/adapters/inbound/http/handlers/response.go:33-80`: `ErrCRMSourceUnavailable → 503`, `ErrCRMSourceInvalidResponse → 502 crm_source_invalid_response`, `ErrCRMSearchFailed → 502 crm_search_failed`, `ErrCRMSearchIncomplete → 502 crm_search_failed` (запасной путь), затем `client.ErrInvalidSourceData → 502 invalid_source_client_data`; входящие `Canceled → 499`, `DeadlineExceeded → 504`; `respondError` (83-95) подменяет ошибку входящим `ctx.Err()`. Для новой partial-ошибки с `client.ErrInvalidSourceData` точечно переносится ветка `client.ErrInvalidSourceData` выше `ErrCRMSearchIncomplete` (см. раздел 5).
- `handlers/dto.go:86-97`, `client_handler.go:88-176`, `backend/openapi/swagger.yaml:187-228`: enum `search_reason` сейчас только `page_budget_exceeded` для ручного и `no_searchable_name|page_budget_exceeded|query_too_short` для SITE-first.
- `frontend/src/api/client.ts:69-73`, `frontend/src/lib/workflow.ts:270-275`: принимают только `partial + page_budget_exceeded`; `CrmCandidates.tsx:38-54` уже показывает предупреждения для непустой/пустой частичной выдачи и `rest` выдачи.
- `backend/internal/adapters/outbound/crm/bitrix24/repo_test.go:382,453`, `weak_reserve_test.go:168`, `measurement_test.go:237`, `http/bitrix24_test.go:170,390`, `router_test.go:415`, `services/client_search_test.go:398,480` закрепляют прежнее `nil`/`error`/`outcome=error`.
- `openspec/specs/bitrix24-operational-measurements/spec.md:33-35`: `partial` только по бюджету, `error_category=none`.
- `frontend-app` spec: `frontend-app/spec.md:475-508,619-652`; `site-first-candidate-search/spec.md:1-514`.

## Goals / Non-Goals

**Goals:**

- Сохранять уже найденных ранжированных кандидатов при сбое следующей страницы (транспорт, HTTP/REST, таймаут вызова/поиска, декодирование/некорректный ответ, повреждённый курсор, некорректная карточка) после не менее одной полностью прочитанной и декодированной страницы.
- Использовать существующий конверт `partial` с одним новым `search_reason=read_failed`; не менять формат ошибок, статусы, маршруты, ключи JSON.
- Сохранить прежнее поведение при ошибке до первой полностью декодированной страницы, при исчерпании бюджета страниц, при входящей отмене/дедлайне; сохранить legacy GET без `partial`.
- Не добавлять запросов Bitrix, не менять бюджеты, откат, резерв, `expandTypos`, дедупликацию, ранжирование/веса, дату как tie-break, лимит 50, окно 200, matching/оценку/сохранение.

**Non-Goals:**

- Детализировать причину сбоя в API (`read_failed` один для всех небюджетных сбоев чтения); техническая категория остаётся во внутренней ошибке, телеметрии и для legacy GET.
- Возвращать кандидатов в `ErrorResponse` (вариант C) или менять legacy GET на объект/`partial`.
- Добавлять новые UI-поля, подтверждения, обязательные действия или новые тексты предупреждений.
- Хранить частично декодированную страницу, менять порядок/состав чтения, повторять запросы, расширять бюджеты/таймауты, менять логику отката/резерва/`expandTypos`.
- Менять миграции, схему БД, `matching-assessment`, `RuleVersion`, fingerprint, оценку пары/сохранение.

## Domain Concepts

- **Полностью декодированная страница.** Страница Bitrix, для которой успешно прочитан ответ и все её строки декодированы в `CRMClient` (включая страницу с нулём строк). Соответствует увеличению счётчика `pages_read` (`m.pages`) после цикла декодирования. Страница, на которой произошла ошибка декодирования/некорректной карточки, полностью декодированной не считается.
- **Накопленные кандидаты.** Записи из `records` (дедупликация по CRM ID, первая прочитанная версия сохраняется) всех полностью декодированных страниц всех проходов данного поиска. При сбое следующей страницы возвращаются кандидаты, прошедшие действующее локальное ранжирование; при отсутствии подходящих среди накопленных — пустой список.
- **Неполнота чтения (`read_failed`).** Поиск остановлен ошибкой чтения/продолжения/декодирования не по бюджету страниц после хотя бы одной полностью декодированной страницы при активном входящем контексте. Поиск не завершён, но накопленные кандидаты валидны для показа сотруднику; это не подтверждение личности и не основание для автоматического сохранения.
- **Бюджет страниц (`page_budget_exceeded`).** Прежнее состояние: следующая страница нужна, но `remaining == 0` (`errPages`); накопленные кандидаты (возможно пустые) возвращаются как `partial` с прежней причиной.
- **Входящий контекст против внутреннего таймаута.** Входящий `ctx` (отмена клиента/дедлайн HTTP-запроса) определяет доставку ответа и всегда даёт `499`/`504` без `partial`. Внутренний `searchCtx` с `searchTimeout` ограничивает только чтение Bitrix; его истечение после хотя бы одной декодированной страницы является сбоем чтения `read_failed`, а до первой страницы — прежней ошибкой `502 crm_search_failed`.
- **Атомарное декодирование страницы.** Строки страницы сначала декодируются во временный срез и только после успешного декодирования всех строк добавляются в `records`; при ошибке декодирования строки страницы не попадают в накопленный результат. Метаданные продолжения (`next`) проверяются после декодирования страницы: если страница декодирована, её строки остаются накопленными, даже если затем обнаружен повреждённый курсор/`next`.

## Decisions

### 1. Контракт ошибок/partial: расширить `partial`, один новый reason `read_failed`

`CRMReader.Search` сохраняет сигнатуру `([]client.CRMClient, error)`. В `ports` добавляется экспортируемый sentinel `ErrCRMSearchReadFailed` (имя может быть уточнено, поведение обязательно):

- Исходной контракт `ErrCRMSearchIncomplete` остаётся признаком валидных ранжированных кандидатов при исчерпании бюджета страниц (`page_budget_exceeded`).
- При сбое чтения после ≥1 полностью декодированной страницы адаптер возвращает `out` (ранжированные, ограниченные `Limit` накопленные кандидаты; возможно пустой) и ошибку, которая одновременно:
  - удовлетворяет `errors.Is(err, ports.ErrCRMSearchIncomplete)` и `errors.Is(err, ports.ErrCRMSearchReadFailed)` (иерархия: `ErrCRMSearchReadFailed` всегда возвращается вместе с `ErrCRMSearchIncomplete`, при этом сервис проверяет `ErrCRMSearchReadFailed` раньше `ErrCRMSearchIncomplete`, а при независимой реализации допустима проверка `Incomplete || ReadFailed`);
  - сохраняет исходную категорию/причину ошибки (`ErrCRMSourceUnavailable`, `ErrCRMSourceInvalidResponse`, `ErrCRMSearchFailed`, `client.ErrInvalidSourceData`, `context.DeadlineExceeded` для внутреннего таймаута и т.п.) через обёртку без раскрытия сырых текстов/тел ответов; для внутреннего таймаута сохраняется категория `ErrCRMSearchFailed` и причина `DeadlineExceeded`, как в текущем поведении;
  - при `page_budget_exceeded` — прежний `errors.Join(ErrCRMSearchIncomplete, errPages)` без `ErrCRMSearchReadFailed`.
- «Полностью декодированная страница» отслеживается отдельно от `remaining` (счётчик полностью декодированных страниц `m.pages`, увеличиваемый только после успешного декодирования всех строк страницы). Если к моменту ошибки `m.pages == 0`, возвращается прежняя ошибка и `nil` без `partial`, даже если HTTP-ответ первой страницы был получен, но декодирование/валидация не завершились.
- Условия частичной выдачи:
  - `collectErr != nil` и не `errPages` и не локальная ошибка построения фильтра (`errConditions`, `errTokenAlignment` — всегда ошибка без `partial`);
  - `m.pages > 0`;
  - входящий `ctx.Err() == nil`;
  - ошибка не является входящей отменой/дедлайном (внутренний `DeadlineExceeded` от `searchCtx` допустим как причина `read_failed`).
- При partial адаптер не запускает новые проходы/запросы (откат, резерв, `expandTypos` уже обусловлены отсутствием ошибки/страниц) и применяет тот же `rank` + `Limit`, что и раньше. При `m.pages == 0` и не-`errPages` возвращается прежняя ошибка.
- При исчерпании бюджета (`errPages`) поведение не меняется: `out` + `ErrCRMSearchIncomplete`, включая пустой список и `page_budget_exceeded`.

Почему один `read_failed` вместо `source_error`/`timeout`/`invalid_response`: API уже не детализирует технические причины в `search_reason`; сотруднику важен факт неполноты и безопасный следующий шаг, а техническая категория сохраняется в логах/телеметрии и legacy GET. Это минимальное расширение enum, не требующее новых полей, текстов и подтверждений и не раскрывающее внутренние категории в клиенте.

Почему не вариант C (кандидаты в `ErrorResponse`): ломает общий формат `{code,message}`, требует изменений всех клиентов/parity-тестов и показывает кандидатов в ошибочных ответах.

Почему не вариант A (сохранить ошибку без кандидатов): владелец отдельно выбрал пункт 3; продуктовая потеря уже найденных кандидатов сохраняется; входящий пилотный замер показал timeout в SITE-first.

### 2. Граница «до первой страницы» и атомарность страницы

- Ошибка до полного декодирования первой страницы — прежняя безопасная ошибка по категории без `partial` и без кандидатов: ошибка транспорта/доступа/HTTP на первой странице, некорректный JSON/структура/метаданные пагинации на первой странице, ошибка декодирования/некорректная карточка на первой странице, лимит условий, локальная ошибка токенизации, ошибка `Pages()` до I/O.
- Безопасный откат (selective → wide OR) не меняется: он срабатывает по прежнему условию (`remaining == maxPages`, `ctx.Err() == nil`, не `errPages`/`errConditions`). Если откат сам упал до полной декодированной страницы, возвращается ошибка по категории без `partial`; если после страницы — `partial/read_failed` с накопленными страницами.
- Декодирование страницы атомарно: строки страницы декодируются во временный срез; только после успешного декодирования всех строк они добавляются в `records` с сохранением дедупликации «первая версия». При ошибке декодирования в середине страницы строки этой страницы не попадают в частичный результат; сохраняются только полностью декодированные страницы.
- Если все строки страницы декодированы, но следующая проверка продолжения (`next`/`errCursor`/метаданные) завершилась ошибкой, страница считается полностью декодированной: её карточки входят в `partial/read_failed`, так как сами данные страницы прочитаны и валидны. Это осознанно меняет прежний сценарий «Повреждённый курсор страницы → 502 без кандидатов/partial» на `partial/read_failed` с накопленными страницами (если страница декодирована). Если повреждённые метаданные отлавливаются до декодирования страницы (например, транспортная проверка конверта на первой странице), `pages` остаётся 0 и возвращается прежняя ошибка `502 crm_source_invalid_response`.
- Пустая частичная выдача: если полностью декодированная страница не дала прошедших `rank` кандидатов (или была пустой с продолжением), а следующая страница/продолжение завершились ошибкой, возвращается `partial/read_failed` с `candidates=[]`. Это согласовано с `page_budget_exceeded` и не подменяется ошибкой/completed; frontend уже имеет текст для пустой частичной выдачи.

### 3. Входящая отмена/дедлайн и внутренний `searchTimeout`

- Входящий `ctx` (отмена клиента, дедлайн HTTP-запроса) сохраняет приоритет: `Search` возвращает `nil` и ошибку контекста (`context.Canceled`/`context.DeadlineExceeded`), даже если страницы уже накоплены. Сервис/HTTP сохраняют `499 request_canceled`/`504 timeout` без `partial`; `respondError` по-прежнему отдаёт входящий контекст приоритетно. Это соответствует `site-first-candidate-search` и `frontend-app`.
- Внутренний `searchTimeout` (12 с) ограничивает чтение Bitrix. Если он истёк после ≥1 полностью декодированной страницы и входящий контекст активен, поиск возвращает `partial/read_failed` с накопленными кандидатами; финальное ранжирование и ограничение `Limit` выполняются под входящим контекстом (локальная работа над уже накопленными записями, без новых запросов). Если внутренний таймаут истёк до первой полностью декодированной страницы — прежняя ошибка `502 crm_search_failed` (категория `ErrCRMSearchFailed`, причина `DeadlineExceeded`).
- Если чтение уже остановлено исчерпанием бюджета страниц (`errPages`), а внутренний дедлайн истекает во время финального ранжирования/ограничения, сохраняется `partial/page_budget_exceeded` с накопленными кандидатами (не подменяется ошибкой/`read_failed`), пока входящий контекст активен. `search()`/`Search` должны различать входящий контекст и внутренний `searchCtx`, чтобы не терять уже определённый partial.
- Итоговое правило приоритета в `Search` после `r.search`: (1) входящий `ctx.Err() != nil` всегда возвращает `nil` и ошибку контекста; (2) если `search` уже вернул partial (`errors.Is(err, ports.ErrCRMSearchIncomplete)`, включая `ErrCRMSearchReadFailed`), результат и ошибка возвращаются без замены даже при `searchCtx.Err() != nil`, сохраняя исходную категорию/причину (`transport`/`invalid_response`/`search_failed`/`timeout` и т.п. по тому, что реально вернул `search`); (3) ветка `searchCtx.Err() != nil` превращает в `ErrCRMSearchFailed`+`DeadlineExceeded` только не-partial результат. Категория `search_failed`+`DeadlineExceeded` назначается внутреннему таймауту, когда таймаут прервал чтение до формирования partial (до первой полностью декодированной страницы) либо когда таймаут не дал partial, а не когда таймаут совпал с уже сформированным другой ошибкой после страницы partial. Это гарантирует, что внутренний таймаут после страниц не затирает уже сформированный `partial/read_failed` и его категорию.
- Таймаут отдельного HTTP-вызова/SDK (`callTimeout`/HTTP client timeout) — обычная ошибка чтения: сохраняет категорию `ErrCRMSourceUnavailable` + причину таймаута и после страницы даёт `partial/read_failed`.

### 4. Слабый резерв, fallback, typo-проход и прежнее решение варианта A

- Правила запуска проходов не меняются. Ошибка первичного selective-прохода после ≥1 декодированной страницы не запускает fallback (как и раньше) и даёт `partial/read_failed` с накопленными selective-страницами.
- Ошибка широкого резерва после слабого/пустого результата (на первой странице резерва или после прочитанных страниц резерва) при активном входящем контексте также даёт `partial/read_failed` с накопленными кандидатами selective-прохода и успешно прочитанных страниц резерва (минимум одна selective-страница уже декодирована). Это распространяется на `failPage=1` и `failPage=2`, лимиты 50/200.
- Ошибка `expandTypos` после ≥1 декодированной страницы также даёт `partial/read_failed` с накопленными кандидатами (ветка отключена в production, но контракт един).
- Это **осознанно меняет** прежнее подтверждение владельцем варианта A в `openspec/changes/archive/2026-12-15-improve-bitrix-fallback-on-weak-selective/design.md:75-79,90` и архивном пункте 3 `fix-site-candidate-loss` (для сбоя слабого резерва ранее было: ошибка без `partial`, ранее найденные слабые кандидаты теряются). Изменение требует явного одобрения владельца в этом change; иначе пакет не переходит к Apply.

### 5. Сервис и HTTP-контракт

- `ClientSearchService.SearchSiteCandidates` и `SearchManualClients`: при `errors.Is(err, ErrCRMSearchReadFailed)` выставляют `partial` + `read_failed`; при `errors.Is(err, ErrCRMSearchIncomplete)` (без `ReadFailed`) — `partial` + `page_budget_exceeded`; приоритет `ReadFailed` перед общим `Incomplete`; `nil` кандидаты нормализуются в `[]`; `ctx.Err()` проверяется до маппинга (входящая отмена/дедлайн возвращаются ошибкой). SITE-first затем применяет существующий `sortSiteCandidates` (релевантность имени → точная дата → стабильный порядок) и `[:min(50, len)]`; ручной POST — до 50 в порядке адаптера.
- `SearchSiteCandidates` сохраняет окно `candidateWindow=200` и `Birthday: siteClient.Birthday`; ручной поиск — `Limit=50`, без даты; `origin` не меняется. Новых обращений к Bitrix нет.
- `SearchClients` (legacy GET) не меняется: возвращает ошибку без массива; handler отображает её через `mapError`. Действующий порядок проверок до change (`response.go:33-80`): `ErrCRMSourceUnavailable → 503`, `ErrCRMSourceInvalidResponse → 502 crm_source_invalid_response`, `ErrCRMSearchFailed → 502 crm_search_failed`, `ErrCRMSearchIncomplete → 502 crm_search_failed`, затем `client.ErrInvalidSourceData → 502 invalid_source_client_data`; входящие `context.Canceled/DeadlineExceeded` подменяются в `respondError` до `mapError`. Проблема: partial-ошибка с `client.ErrInvalidSourceData` (некорректная карточка/дата на следующей странице после полностью декодированной) теперь несёт `ErrCRMSearchIncomplete`; при текущем порядке `ErrCRMSearchIncomplete` перекроет `client.ErrInvalidSourceData`, и legacy GET вернёт `502 crm_search_failed` вместо прежнего `502 invalid_source_client_data`. Решение: сохранить прежний legacy-код и точечно перенести ветку `client.ErrInvalidSourceData` выше `ErrCRMSearchIncomplete` (после `ErrCRMSearchFailed`); остальные ветки и их порядок не меняются, это единственная правка mapping в `response.go`. Тогда mapping: `ErrCRMSourceUnavailable → 503`, `ErrCRMSourceInvalidResponse → 502 crm_source_invalid_response`, `ErrCRMSearchFailed`/внутренний таймаут → `502 crm_search_failed`, `client.ErrInvalidSourceData` → `502 invalid_source_client_data` (раньше `ErrCRMSearchIncomplete`), `ErrCRMSearchIncomplete`/`ErrCRMSearchReadFailed` без иной категории → `502 crm_search_failed` (запасной), входящие отмена/дедлайн → 499/504. Обёртка не должна добавлять `ErrCRMSearchFailed` к ошибкам с иной категорией. Порядок и коды закрепляются тестами `response_test.go`, legacy service/HTTP-тестами.
- `handlers/dto.go`: в `enums` `ManualSearchResponse.SearchReason` добавить `read_failed`; в `SiteCandidateSearchResponse.SearchReason` — `read_failed` (рядом с существующими значениями). Аннотации `@Description` в `client_handler.go` обновляются: `partial` бывает по бюджету (`page_budget_exceeded`) или по сбою чтения после страниц (`read_failed`); статусы/`@Failure` не меняются. `response.go`: только точечный перенос ветки `client.ErrInvalidSourceData` выше `ErrCRMSearchIncomplete` (после `ErrCRMSearchFailed`), остальной mapping и запасной `Incomplete → 502` остаются.
- OpenAPI: перегенерировать `backend/openapi/swagger.yaml` и `swagger.json` штатной командой `go generate ./openapi` (из `backend/`), обновить parity-тест enum для ручного и SITE-first ответов и добавить сквозные проверки ответа `partial/read_failed` (SITE-first/ручной POST) и ошибки legacy GET. `api-documentation` delta не требуется: требования о соответствии схемы фактическим DTO/статусам сохраняются.

### 6. Frontend

- Сгенерировать `frontend/src/api/schema.d.ts` из обновлённого OpenAPI (`npm run api:types`); типы `SiteCandidateSearch`/`ManualSearchResponse` получат `read_failed`.
- `frontend/src/api/client.ts`: для ручного `mode=name` принимать `partial` при `search_reason` в `{page_budget_exceeded, read_failed}`; для `completed` по-прежнему требовать отсутствие `search_reason`; `mode=id` partial запрещён.
- `frontend/src/lib/workflow.ts`: в проверке ответа SITE-first принимать `partial` с `page_budget_exceeded` или `read_failed` (`not_performed` — только с прежними причинами); `completed` без `search_reason`.
- UI: `CrmCandidates.tsx` уже определяет `partial` по `searchStatus`/`search_status` и показывает существующие предупреждения для непустой/пустой выдачи; специальный текст для `read_failed` не вводится (сотруднику не важен технический тип сбоя, важен неполный просмотр и безопасный следующий шаг). Фактические формулировки проверены и не привязаны к бюджету: auto — «Проверены не все карточки Bitrix. Если нужной карточки нет в списке, найдите её вручную по номеру карточки или ссылке на неё.» / «Проверка остановлена: в просмотренной части совпадений нет. Найдите карточку вручную по номеру или ссылке.»; manual — «Проверены не все карточки. Если нужной карточки нет в списке, уточните фамилию или имя либо найдите её по номеру или ссылке.» / «Проверены не все карточки. В просмотренной части совпадений нет. Уточните фамилию или имя либо найдите карточку по номеру или ссылке.». Они одинаково корректны для budget и read_failed; обобщать текст не требуется. Предупреждение остаётся видимым после выбора, кнопки/подтверждения/доступность не меняются.
- Тесты frontend: принять `read_failed` для ручного и SITE-first partial (непустой/пустой), отобразить те же предупреждения; отклонить непригодные комбинации (`read_failed` с `completed`/`not_performed`, отсутствие причины, неизвестный reason, `partial` при `mode=id`). Обновить `rules/frontend.md` (описание `search_reason` для обоих endpoint).

### 7. Телеметрия `bitrix24: search measurement`

- Набор полей и событие не меняются. `outcome=partial` выставляется для ошибки с `ErrCRMSearchIncomplete`/`ErrCRMSearchReadFailed`.
- `error_category`: при `page_budget_exceeded` (только `ErrCRMSearchIncomplete`) сохраняется `none`; при `read_failed` возвращается фактическая категория классификатора, отличная от `none` (одна из фиксированных: `timeout`, `server`, `transport`, `invalid_response`, `search_failed`, `auth`, `quota`, `other` и т.п.; `client.ErrInvalidSourceData` существующий классификатор относит к `invalid_response`); сообщение `error_category` остаётся безопасным (без сырых текстов/кодов провайдера). В `measurementErrorCategory` проверка `none` должна исключать `ErrCRMSearchReadFailed`. `candidates_returned` — число возвращённых адаптером кандидатов (0–Limit). `pages_read` — число полностью декодированных страниц (как и раньше).
- Обновить `openspec/specs/bitrix24-operational-measurements` delta и `docs/bitrix24-adapter.md` (таблица полей); существующие WARN-события отката/резерва и `safeCategory` не меняются.

### 8. Диагностика и безопасность

- В логи/ответы не попадают новые данные: имена, ID, URL webhook, тела ответов, сырые ошибки SDK. Для `read_failed` публичный ответ содержит только `search_status`, `search_reason` и кандидатов в прежнем формате `CRMClientResponse`; логи используют существующие безопасные категории/коды. `respondError` сохраняет приоритет входящего контекста и пишет в лог только публичный код.
- Ошибки классифицируются через `errors.Is`/`errors.As` по существующим sentinel/причинам; обёртка не теряет исходную причину и не раскрывает её в `Error()`.

## Risks / Trade-offs

- **Меняется подтверждённое владельцем поведение для сбоя после страниц, включая слабый резерв.** Ранее `improve-bitrix-fallback-on-weak-selective` и архивный пункт 3 закрепили вариант A (ошибка, потеря слабых кандидатов). Теперь при послестраничном сбое возвращается `partial/read_failed` с накопленными кандидатами; требуется явное одобрение владельца. Откат изменения — вернуть прежнюю ветку ошибки без `partial` (reason не возвращать).
- **Частичная выдача может быть неполной.** Пользователь видит предупреждение о неполноте (существующие тексты) и может выбрать карточку или перейти к ручному поиску; оценка/сохранение/подтверждение не меняются, автоматического выбора/связи нет. Риск ошибочной связи не растёт.
- **Страница с ошибкой декодирования не отдаёт свои частично декодированные строки.** Если ошибка в середине страницы, строки до неё не попадают в `partial` (только предыдущие полностью декодированные страницы). Это консервативная граница: данные страницы признаны некорректными; альтернатива — включать частично декодированные строки — отвергнута из-за непредсказуемого состава/поведения при повреждённом ответе. Потенциально валидная карточка в повреждённой странице может не попасть в выдачу до ручного поиска — остаточная граница, отражается в spec.
- **Повреждённый курсор/`next` после декодирования страницы теперь даёт `partial/read_failed`, а не `502` без кандидатов** (при `pages > 0`). Это соответствует цели сохранения прочитанных данных; до декодирования первой страницы прежний `502` сохраняется.
- **Внутренний таймаут после страницы становится успешным `200 partial/read_failed`, а не `502`.** Для legacy GET остаётся `502 crm_search_failed`. Это меняет телеметрию (`outcome=partial`, `error_category=timeout`) и ожидания существующих тестов; отражено в delta-спеках и задачах. Входящие отмена/дедлайн остаются `499`/`504`.
- **Совместимость старого frontend.** Старый frontend, не знающий `read_failed`, отклонит ответ как непригодный и покажет сбой автопоиска/ручного поиска без кандидатов (безопасное поведение, но без пользы нового контракта). Backend и frontend следует выкатывать согласованно (в одном релизе/образе); это операционное замечание, не блокирует реализацию.
- **Телеметрия и отчёты.** После изменения `outcome=partial` не означает только бюджет; для интерпретации пострелизных замеров нужно учитывать `error_category` (`none` = бюджет, иное = read_failed). Обновляется `bitrix24-operational-measurements` delta/документация; отдельный пострелизный замер — по-прежнему отдельный шаг.
- **Объём механических изменений.** Новый sentinel и обновление ожиданий существующих тестов адаптера/сервиса/HTTP/measurement; ошибка компилятора/тестов выявляет все места. Поведение matching/оценки/сохранения не затрагивается.

## Verification

- Backend из `backend/`:
  - `go test -count=1 ./...`, `go vet ./...`, `go build ./...`;
  - `go test -race ./internal/adapters/outbound/crm/bitrix24 ./internal/application/services ./internal/adapters/inbound/http`;
  - `gofmt -l` по изменённым Go-файлам (пусто).
- OpenAPI: `go generate ./openapi` (из `backend/`), затем повторная генерация не меняет файлы; parity-тесты `go test ./internal/adapters/inbound/http`.
- Frontend из `frontend/`: `npm run api:types`, `npm run typecheck`, `npm run lint`, `npm run test`, `npm run build`; `git diff --exit-code -- src/api/schema.d.ts` после повторной генерации.
- Корень: `git diff --check`, `openspec validate preserve-candidates-on-page-error --strict`, `openspec validate --all --strict`, `make spec-check` (если применимо).
- Обязательные тесты/сценарии:
  - Bitrix adapter (fake portal, synthetic):
    - первая страница декодирована, вторая падает: транспорт/HTTP 5xx/HTTP 403/429/400 REST, SDK/call timeout, внутренний searchTimeout, некорректный JSON/структура/метаданные, `decodeItem`/некорректная дата (`client.ErrInvalidSourceData`), повреждённый курсор/`next` — возвращаются накопленные кандидаты (ранжированные, `Limit` 50/200) и ошибка с `Incomplete`+`ReadFailed` (+ исходная категория/причина; для `client.ErrInvalidSourceData` — без `ErrCRMSearchFailed`); входящий `ctx.Err()==nil`; `pages_read`/число HTTP-вызовов не растут из-за partial;
    - ошибка до первой полностью декодированной страницы (транспорт/декодирование/некорректная карточка/структура на первой странице, лимит условий) — `nil`, прежняя ошибка по категории, без `Incomplete`/`ReadFailed`;
    - входящая отмена/входящий дедлайн после страниц — `nil` и `context.Canceled`/`context.DeadlineExceeded`, без `Incomplete`/`ReadFailed`;
    - полностью декодированная пустая страница с продолжением + ошибка следующей → `partial/read_failed` с `[]`;
    - страница с валидной строкой и невалидной следующей строкой (ошибка декодирования) — валидная строка этой страницы не попадает в partial, сохраняются только предыдущие полностью декодированные страницы;
    - страница декодирована, затем `errCursor`/противоречие `next` → её карточки входят в partial;
    - дедупликация и «первая версия» сохраняются; ранжирование/дата/`Limit` применяются до partial;
    - `TestSearchLatePaginationFailureReturnsNil` (переименовать в `TestSearchLatePaginationFailureReturnsPartial`), `TestSearchSecondPageFailures`, `TestSearchWeakRankReserveErrors` обновлены под новый контракт (с явным сохранением проверок числа вызовов, категорий/причин, отсутствия частичных для cancel/incoming deadline); `weak_reserve` failPage 1/2, limit 50/200 — partial с selective/reserve кандидатами; `measurement_test` — `outcome=partial` и `error_category=server`/`timeout` для read_failed, `none` для page budget; отдельный тест приоритета: partial с исходной категорией не затирается истёкшим `searchCtx.Err()`;
    - `TestStage0FullDataset` snapshot `983405…` не меняется (CSV не затронут).
  - Service: `SearchSiteCandidates` и `SearchManualClients` маппят `Incomplete+ReadFailed` в `partial/read_failed`, `Incomplete` в `partial/page_budget_exceeded`; `nil`→`[]`; дата/сортировка/лимит 50 сохраняются (включая partial с >50 и совпадающей датой); `SearchClients` возвращает ошибку без partial; входящая отмена/дедлайн возвращаются ошибкой; окно 200/лимит 50/origin прежние.
  - HTTP: SITE-first `200 partial/read_failed` с кандидатами (непустой/пустой) и прежними ключами/Content-Type; ручной POST mode=name `200 partial/read_failed`; mode=id без изменений; legacy GET при ошибке после страниц — прежний код по категории (`503 crm_source_unavailable`, `502 crm_source_invalid_response`, `502 invalid_source_client_data` для поздней некорректной карточки/даты, `502 crm_search_failed` для search failed/внутреннего таймаута) без кандидатов; `response_test.go` подтверждает, что `mapError(errors.Join(client.ErrInvalidSourceData, ErrCRMSearchIncomplete, ErrCRMSearchReadFailed))` даёт `502 invalid_source_client_data`; входящие 499/504; ошибки до первой страницы прежние; утечки приватных маркеров в тело/логи отсутствуют; OpenAPI parity enum/DTO/статусы.
  - Frontend: `api/client.test.ts`, `workflow.test.ts`, `App.test.tsx`, `App.safety.test.tsx` — приём `read_failed` (непустой/пустой, auto/manual), те же предупреждения, отклонение `read_failed` с `completed`/`not_performed`/без причины/неизвестной причины/partial при mode=id; кнопки/фокус/доступность не меняются.
- Product principles: сценарии из proposal проверяются тестами и эвристическим проходом по синтетическим данным; исследование с реальными сотрудниками не заявляется. Реальный Bitrix24/PostgreSQL и реальный браузер в этом пакете не проверяются; реальные запросы агенты не выполняют.

## Open Questions

Открытых вопросов нет. Владелец 2026-12-17 одобрил контракт `partial/read_failed` и осознанное изменение прежнего решения варианта A для сбоя слабого резерва/послестраничных ошибок. Уточнение Apply: для legacy GET при позднем `client.ErrInvalidSourceData` сохраняется прежний код `502 invalid_source_client_data`, для чего допущен точечный перенос ветки `client.ErrInvalidSourceData` выше `ErrCRMSearchIncomplete` в `mapError` (`response.go`).
