# Передача координации в новую сессию

Точечный handoff-артефакт. Каноническое состояние — `docs/PROJECT_STATUS.md` и `docs/roadmap.md`; порядок задач — `openspec/changes/deliver-site-first-matching/tasks.md`. Этот файл можно удалить после успешного старта новой сессии.

## Снимок на 2026-12-10

- Ветка: `feat/crm-name-search`, upstream `organization/feat/crm-name-search` (локально впереди upstream; push НЕ выполнялся).
- HEAD — коммит с этим handoff («docs: handoff for clean coordinator session»). Предыдущий рабочий коммит — `d1170d4` (3.11, 3.18–3.22).
- Рабочее дерево чистое (`git status --short --untracked-files=all` пуст).
- Активный change: `deliver-site-first-matching` — **29 из 48** закрыто, 19 открыто (из них 1.1–1.3 — исторические маркеры, см. ниже).
- Локальные заметки владельца в корне (`m.md`, `аномалии сайта`, `замечания по макету`, `улучшение поиска.md`) в `.gitignore` — не читать и не трогать.
- Следующий пакет: **3.7 «CSV и генерация OpenAPI»** (все зависимости 3.27, 3.4, 3.15, 3.21, 3.22 закрыты).

### Закрытые в этой сессии пакеты (коммиты)

| Коммит | Пакет | Суть |
|---|---|---|
| `07d7091` | 3.5 | Детектор конфликта CRM title и UF в `domain/matcher` (`crm_title_uf_conflict`, `crm_title_uf_role_uncertain`, `Assessment.CRMNameConflicts`, namespace `name:` в `ConfirmationCodes()`). Ревью: NOT READY → fix (роли только из разбиений `LastName FirstName [Patronymic]`) → READY WITH NOTES. |
| `1759377` | 3.15 | Миграция `backend/migrations/20261207120000_expand_confirmation_codes.sql`: Up `LOCK TABLE` + 8 кодов + нижняя граница `char_length(btrim(...))` 1→0; Down `RAISE` при конфликтных строках. Обновлены hardcoded-счётчики миграций в `internal/platform/db/production_integration_test.go` (3→4) и `cmd/server/production_test.go` (список версий +`20261207120000`). Проверено на одноразовой PostgreSQL 16. |
| `759ad1f` | 3.6 | `POST /link-assessments` → ровно 9 ключей (+`site_client`, `crm_client`, `crm_name_conflicts`); из `checks` убраны `crm_value`/`site_value`; карточки из того же чтения, что fingerprint; ошибка карточки → 502 `invalid_source_client_data`. READY WITH NOTES. |
| `a992fe6` | 3.10 + 3.17 | `sourceBytes` + `field("site.full_name", site.FullName)` в fingerprint; `matcher.RuleVersion` 2→3; `CreateLink` сравнивает RuleVersion после `Verify` и ДО чтений, fingerprint — после чтений. READY WITH NOTES. |
| `d1170d4` | 3.11 + 3.18–3.22 | Обязательный `assessment_token` для `ready` и `requires_confirmation`; `ErrAssessmentTokenRequired` → 400 `assessment_token_required`; пустой комментарий 0..1000 допустим; матрицы тестов fingerprint/CreateLink/HTTP; адаптация `bitrix24_test`, `router_test`, `openapi_parity_test`, `read_errors_test`. READY WITH NOTES. |

## Kickoff для новой сессии координатора

1. Preflight: `git status --short --untracked-files=all`, ветка, HEAD, `git log --oneline -5`.
2. Прочитать: `AGENTS.md`, `backend/AGENTS.md`, `docs/agent-workflow.md`, `docs/roadmap.md`, `docs/PROJECT_STATUS.md`, `rules/*.md`, `tasks.md` и `design.md` активного change.
3. Взять пакет 3.7 по готовому prompt ниже (Codex запускает владелец вручную; автоматического моста нет).
4. После отчёта Codex: проверить diff и проверки, отправить на независимое ревью GLM 5.4 (`reviewer`, read-only), при положительном вердикте минимально закрыть 3.7 (tasks.md `[x]`, PROJECT_STATUS новая секция «backend-пакет 20», roadmap §10) и закоммитить.

## Договорённости и решения этой сессии

Часть уже отражена в `PROJECT_STATUS.md`/`roadmap.md`; здесь собраны все, включая процессные, чтобы новая сессия не восстанавливала их по истории диалога.

**Процесс и ускорение**
- Батчинг связанных пакетов разрешён владельцем (пример: Run 2 = 3.11+3.18+3.19+3.20+3.21+3.22 одним вертикальным срезом). Каждый батч закрывается отдельным коммитом.
- Для промежуточных пакетов зелёный сигнал — `go test -skip '^TestSpecPathsMatchRouter$' ./... -count=1`. Полный `go test ./...` (с ожидаемым падением только `TestSpecPathsMatchRouter`) — в пакете 3.8 (Verify).
- **Правило scope №7:** тест/фикстура, ставшая противоречивой из-за одобренного изменения семантики, входит в scope исходного пакета (применялось к `bitrix24_test.go` в 3.5 и 3.22, `read_errors_test.go`, `router_test.go`, `openapi_parity_test.go`). Не выносить такие правки в отдельный пакет.
- Стиль коммита: `feat(scope): summary (3.x)`; перед коммитом — `openspec validate deliver-site-first-matching --strict`.
- PROJECT_STATUS использует сквозной счётчик «backend-пакет N»: 18 = 3.10+3.17, **19 = Run 2 (3.11+3.18–3.22)**, следующий = **20** (3.7).

**Технические принятые следствия**
- `matcher.RuleVersion = 3`, `ports.TokenVersion = 2` (структура claims и формат подписи не менялись). Токены с RuleVersion=2 отклоняются как `assessment_stale` — принятое следствие, не дефект.
- Пустой комментарий при `requires_confirmation` допустим (0..1000 Unicode после trim); миграция 3.15 снизила нижнюю границу `char_length(btrim(confirmation_reason))` до 0. `NUL` и >1000 → `invalid_confirmation`. Для `ready` наличие `confirmed=true` или непустого reason → `invalid_confirmation`.
- Порядок `CreateLink`: trim crmID → наличие токена → `Verify` → сверка RuleVersion (stale до чтений) → чтение CRM/SITE → сверка fingerprint (stale) → занятость ID → `matcher.Assess` → подтверждение → `linkRepo.Create`. Проверка контекста перед `Create`.

**Данные и адаптеры (известные ограничения, вне scope текущих пакетов)**
- CSV SITE-адаптер (`site/csv/repo.go parseRow`) НЕ заполняет `SiteClient.FullName` (только `UnstructuredName`, `ShortName`, `LastName`). PostgreSQL-адаптер `buildSite` присваивает `FullName = title.String` дословно. Это осознанно; 3.9/3.10 не меняли.
- CSV проекта и fixtures — синтетические, подтверждены владельцем.

**Тестовая PostgreSQL (Docker разрешён владельцем)**
- Образ `postgres:16-alpine`, DSN `postgres://postgres:synthetic@127.0.0.1:<port>/cmtest?sslmode=disable` (порты 55433/55435 использовались), `goose` в `/Users/alexfisher/go/bin/goose`.
- Интеграционный тест требует ПУСТУЮ БД: `DROP SCHEMA public CASCADE; CREATE SCHEMA public;` перед прогоном. Контейнеры после проверки удалять (`docker rm -f`). Уже удалены `cm-35-od-test`, `cm-315-od`, `cm-run2-od`.

**Ревью**
- Reviewer (GLM 5.4) read-only: не читает репозиторий, не запускает git/тесты. В задание вкладывать полный `git diff` + фрагменты контекста (helper'ы вроде `NameSpan.Present`, `ConfirmedTitleRoles`, `ConfirmationCodes` и т.п.) + обязательный фрагмент из `docs/agent-workflow.md` + релевантный фрагмент `rules/domain.md`.
- Low/Info не создают цикл повторного ревью.
- Run 2 findings проверены координатором: F1 (пустой reason / 1000 кириллицы в реальной PostgreSQL) — не дефект (проверено на PG 16: `length 0` и 1000 рун/2000 байт вставляются); F2 (frontend/OpenAPI drift) — подтверждённый известный drift, закрывается в 3.7/4.8; F3 (blocked в CreateLink) — недостижим, `matcher.Assess` возвращает только ready/requires_confirmation, занятость проверена выше; F5–F8 — Low/Info.

## Ограничения текущей схемы

- Автоматического моста OpenCode → Codex CLI нет. Codex запускает владелец вручную; координатор готовит самодостаточный prompt и ждёт отчёт + `git diff`.
- `TestSpecPathsMatchRouter` ожидаемо красный до 3.7/3.29; сейчас перечисляет `POST /api/v1/crm-clients/search` и `GET /api/v1/site-clients/{id}/candidates` (роуты зарегистрированы, но без swag-аннотаций в OpenAPI). OpenAPI руками не править — только через `go generate ./openapi`.
- Production integration-тесты не запускались (нужны `CLIENT_MATCHER_DIRECT_INTEGRATION=1`, loopback SITE 10.23 / OD 16.15); фиксировать как непроверенное.
- Задачи 1.1–1.3 — legacy «Claude Plan Review», закрыты решением владельца, в `tasks.md` остаются `[ ]`; не выполнять.
- Commit разрешён владельцем; push и изменение истории — нет.
- **Известный OpenAPI drift до 3.7:** `backend/openapi/swagger.{yaml,json}` и `frontend/src/api/schema.d.ts` ещё содержат `crm_value`/`site_value`, `clinic`/`first_name`/`last_name`/`patronymic` в CRM-карточке, не содержат `site_client`/`crm_client`/`crm_name_conflicts`, и описывают сохранение как «для ready достаточно двух ID» / «1–1000 символов». Frontend `schema.d.ts` закрывается в 4.8, не в 3.7.
- Frontend `saveRequest` (`frontend/src/lib/workflow.ts`) для `ready` шлёт `{crm_id,site_id}` без токена → после 3.11 даст 400. Это осознанный drift, закрывается в 4.7.

## Порядок дальнейших пакетов (по зависимостям tasks.md)

3.7 (CSV + генерация OpenAPI) → 3.29 (OpenAPI parity) → 3.8 (Backend Verify, полный `go test ./...`, `-race`) → 3.13 (Backend Code Review) → 4.8 (frontend-типы) → 4.1 → 4.2 → 4.4 → 4.7 → 4.3 → 4.6 → 4.5 → 5.1 → 5.3 → 5.2 → 5.4. Брать по одному пакету/батчу, соблюдая зависимости и условия остановки.

## Бэклог Low/Info (не блокируют, не создают цикл ревью)

- Матчер N1: однословный CRM title → `role_uncertain` (намеренно консервативно).
- Матчер N2: UF имени = последнее слово title.
- F2: `FullNameMismatch` атрибутируется `last_name` (вопрос локализации 4.x).
- 502 после выпуска токена безвреден (HMAC stateless).
- Не покрыты тестом: блокировка конкурентных вставок и Down-отказ для reason из одних пробелов.
- Приоритет Verify над RuleVersion в коде корректен, но отдельным тестом не закреплён.

---

## Готовый prompt для Codex: пакет 3.7

```
# Задание Codex: пакет 3.7 — серверный шестиколоночный CSV и генерация OpenAPI

## 1. Цель пакета
1) Реализовать серверный CSV сохранённых связей из шести колонок в порядке: SITE ID, SITE ФИО, SITE дата рождения, Bitrix ID, Bitrix ФИО, Bitrix дата рождения (design «CSV сохранённых связей»). Данные CRM/SITE читаются существующими портами по сохранённым ID.
2) Привести OpenAPI в соответствие с фактическим кодом через `go generate ./openapi`: описать оба новых SITE-first маршрута, оба режима POST /crm-clients/search, точные свойства карточек с обязательным nullable birthday, точные ключи assessment и элементов массивов, enum конфликтов, обязательный token, необязательный nullable reason, confirmed=true для requires_confirmation, а также точные заголовки/порядок/формат дат/безопасные JSON-ошибки CSV.
После пакета `TestSpecPathsMatchRouter` ДОЛЖЕН стать зелёным.

## 2. Обязательное чтение
- AGENTS.md, backend/AGENTS.md, rules/testing.md, rules/api-contract.md, rules/architecture.md, rules/product-principles.md.
- openspec/changes/deliver-site-first-matching/design.md — разделы «HTTP contract» (таблица), «CSV сохранённых связей», «Ошибки источников и контекст запроса».
- openspec/changes/deliver-site-first-matching/specs/link-confirmation/spec.md — требование «Шестиколоночный CSV сохранённых связей».
- openspec/changes/deliver-site-first-matching/tasks.md — задача 3.7 (полный текст).
- backend/internal/adapters/inbound/http/handlers/{link_csv.go,link_handler.go,client_handler.go,dto.go,assessment_handler.go,manual_search_decode.go,response.go,openapi.go}.
- backend/internal/application/services/client_link.go, client_search.go; backend/internal/application/ports/{crm_reader.go,site_reader.go,link_repo.go}.
- backend/internal/domain/{link/client_link.go,client/{crm_client.go,site_client.go,birthday.go}}.
- backend/openapi/{generate.go,publish_openapi.go,embed.go}; backend/internal/adapters/inbound/http/{docs.go,docs_test.go,openapi_parity_test.go,router_test.go}.
- frontend/package.json (только для сведения: api:types использует ../backend/openapi/swagger.yaml).

## 3. Точный scope
Разрешено менять:
- backend/internal/adapters/inbound/http/handlers/{link_csv.go,link_handler.go,client_handler.go,dto.go,assessment_handler.go} — реализация CSV, аннотации swag, DTO для swag.
- backend/internal/application/services/client_link.go — метод обогащения связей для экспорта.
- backend/openapi/swagger.{json,yaml} — ТОЛЬКО через `go generate ./openapi` (не руками).
- Тесты, ставшие противоречивыми из-за изменения контракта (правило scope №7): backend/internal/adapters/inbound/http/{router_test.go,openapi_parity_test.go,docs_test.go}.
НЕ менять: бизнес-логику matching/assessment/token, миграции, frontend/src (кроме осознанного drift — не трогать), другие адаптеры.

## 4. Требования к CSV
- Endpoint остаётся GET /api/v1/links/export.csv, Content-Type `text/csv; charset=utf-8`, Content-Disposition attachment (как сейчас), Cache-Control no-store.
- Шесть колонок в порядке: site_id, site_full_name, site_birthday, crm_id, crm_full_name, crm_birthday. Заголовок — строка с этими именами (snake_case, согласован с существующим crm_id/site_id). Значения: ID — канонические строки; даты — YYYY-MM-DD (client.Date.String()), отсутствующая дата/имя — пустая ячейка.
- Имя SITE для колонки: примени ту же логику отображения, что `siteClientFullName` в dto.go (`FullName` → `UnstructuredName` → `ShortName + " " + LastName`). Это обязательно: CSV SITE-адаптер (`site/csv/repo.go parseRow`) НЕ заполняет `FullName`, поэтому без fallback в локальном CSV-режиме колонка SITE ФИО будет пустой. Имя CRM — `CRMClient.FullName()` (он уже делает fallback на UnstructuredName/сборку из частей).
- Обогащение выполняет Application (сервис), а не handler: новый метод ClientLinkService (напр. ExportLinks(ctx) ([]ExportRow, error)), который берёт связи из linkRepo.List и для каждой читает CRM (crmRepo.GetByID) и SITE (siteRepo.GetByID(int64)) по сохранённым ID. Определи ExportRow с полями под 6 колонок.
- Обработка ошибок чтения: достоверное отсутствие (errors.Is client.ErrCRMNotFound / client.ErrSiteNotFound) → строка сохраняется, соответствующие ФИО/дата пустые. Любая другая ошибка чтения → возвращается ошибка, handler отдаёт безопасную JSON-ошибку через respondError ДО отправки заголовков CSV (сначала полное обогащение, потом запись файла; не стримить частичный файл).
- Пустой список → только строка заголовков.
- CSV экранирование — стандартный encoding/csv; ошибки источника и SQL/данные клиента не попадают в тело/логи.
- Запись CSV: заменить текущий writeLinksCSV на работу с обогащёнными строками (6 колонок).

## 5. Требования к OpenAPI (через go generate)
- Добавить swag-аннотации к обработчикам, у которых их сейчас НЕТ:
  * ClientHandler.SearchSiteCandidates → GET /api/v1/site-clients/{id}/candidates (200 SiteCandidateSearchResponse; ошибки как у GetSiteClient + 502).
  * ClientHandler.SearchManual → POST /api/v1/crm-clients/search (200 массив CRMClientResponse; 400 invalid_body; 413; 499; 500; 504).
- Для POST /crm-clients/search описать два режима через `oneOf` двух DTO: {mode:"name"(enum),query(string, required)} и {mode:"id"(enum),id(string, required)}; оба объекта допускают неизвестные свойства (`additionalProperties: true`). Создай DTO-типы для swag, отражающие runtime-семантику decodeManualSearchJSON (не меняй сам decode).
  * ВАЖНО (подтверждено по коду swag v2): строгий запрет «присутствует известное поле другого режима» на уровне OpenAPI-схемы через аннотации НЕВЫРАЗИМ — генератор не эмитит `not`/`dependentSchemas`, а `oneOf` с `additionalProperties:true` пропускает лишнее поле другого режима. Поэтому: (а) фактический запрет обеспечивает runtime `decodeManualSearchJSON` (400 invalid_body), (б) в OpenAPI опиши режимы максимально точно через oneOf+enum, (в) в описании операции явно укажи, что одновременная передача query и id отклоняется. Не пытайся добиться schema-level `not` правкой swagger вручную.
- AssessmentResponse: ровно status, checks, confirmation_required, blocked_reasons, token, expires_at, site_client, crm_client, crm_name_conflicts; AssessmentCheckResponse — только field+code (без crm_value/site_value); AssessmentConflictResponse — field+code с enum crm_title_uf_conflict/crm_title_uf_role_uncertain; CRMClientResponse — id, full_name, birthday(nullable), bitrix_url (без clinic/first_name/last_name/patronymic); SiteClientResponse — id, full_name, birthday(nullable). birthday обязателен и nullable.
- CreateRequest: assessment_token обязателен (required), reason необязателен и nullable, confirmed описан; текст POST /links: для ready и requires_confirmation нужен токен, комментарий 0..1000 после trim, для requires_confirmation confirmed=true.
- export.csv: 200 text/csv с описанием шести заголовков и формата дат YYYY-MM-DD; ошибки (499, 500, 502, 503, 504) — application/json со схемой handlers.ErrorResponse.
- Ограничение publish_openapi.go: у export.csv только 200 = text/csv, все прочие статусы = application/json с handlers.ErrorResponse. Остальные операции — application/json.
- Прогнать `go generate ./openapi` ДВА раза подряд; артефакты должны быть побайтово идентичны (воспроизводимость). Не редактировать swagger.{json,yaml} вручную.

## 6. Обязательные правки противоречивых тестов (правило scope №7)
- backend/internal/adapters/inbound/http/router_test.go: ожидания тела CSV (`crm_id,site_id\n...`) перевести на 6 колонок с обогащением; убедиться, что пустой экспорт даёт строку заголовков.
- backend/internal/adapters/inbound/http/openapi_parity_test.go:
  * TestNullableResponseSchemas: убрать запись `handlers.AssessmentCheckResponse: {"crm_value","site_value"}` (полей больше нет); проверить nullable birthday/token/expires_at.
  * TestSpecDocumentsHandlerStatuses использует `sameStatuses` — ТОЧНОЕ равенство множеств статусов (len + каждый ключ) для каждой операции. Поэтому набор задокументированных статусов export.csv и набор статусов, реально полученных в parity-сценариях, должны совпадать ровно. Если добавляешь в OpenAPI 502/503 у export.csv — добавь и parity-сценарии, дающие 502 (client.ErrInvalidSourceData от чтения CRM/SITE при обогащении) и 503 (ports.ErrSiteSourceUnavailable / ErrCRMSourceUnavailable). Если решаешь не документировать эти статусы — не добавляй и сценарии. Не оставляй рассинхрон.
  * Для сценариев обогащения CSV засей `stubLink` непустым списком связей и настрой `stubCRM`/`stubSite` так, чтобы `GetByID` вернул записи (сейчас `stubLink.List` всегда возвращает nil, а `GetByID` у stub отдаёт фиксированные `validCRM`/`validSite` — этого достаточно для успеха; для 502/503 переопредели `crm.getErr`/`site.getErr` после получения списка). Убедись, что `stubLink` умеет отдавать заданный список (при необходимости добавь поле `links []link.ClientLink`).
  * Убедиться, что новые маршруты (POST /crm-clients/search, GET /site-clients/{id}/candidates) описаны и роуты совпадают.
- backend/internal/adapters/inbound/http/docs_test.go: TestSpecPathsMatchRouter должен проходить; не ослаблять проверку.

## 7. Инварианты и граничные случаи
- Не менять RuleVersion/TokenVersion, порядок CreateLink, правила подтверждения, миграции.
- Не читать реальные данные; только синтетические.
- Отсутствующая карточка (ErrCRMNotFound/ErrSiteNotFound) не роняет экспорт; техническая ошибка — роняет до выдачи файла.
- Даты — календарные YYYY-MM-DD, без времени/зоны.
- gofmt -w по изменённым Go-файлам. Без commit/push.
- При неоднозначности design (напр. точные имена заголовков CSV) — остановиться и явно описать вопрос, не выдумывать молча.

## 8. Критерии приёмки
- GET /api/v1/links/export.csv отдаёт 6 колонок в заданном порядке; пустой список — только заголовок; отсутствующая карточка — пустые ячейки; техническая ошибка источника — безопасный JSON до тела файла.
- `go generate ./openapi` дважды даёт одинаковые артефакты; publish-проверки (типы содержимого, равенство JSON/YAML) проходят.
- TestSpecPathsMatchRouter зелёный; parity-тесты статусов и типов содержимого согласованы.
- `go test -skip '^TestSpecPathsMatchRouter$' ./...` зелёный; полный `go test ./...` зелёный (3.7 должен устранить единственное ожидаемое падение).

## 9. Команды проверки (из backend/)
gofmt -w <изменённые .go>
go generate ./openapi && git status --short backend/openapi   # затем повторить и убедиться в отсутствии diff
go test ./internal/adapters/inbound/http/... -count=1
go test ./internal/application/services/... -count=1
go test ./... -count=1
go vet ./...
go build ./...
git diff --check
Ожидаемо: TestSpecPathsMatchRouter теперь PASS. Если он всё ещё падает — это дефект пакета, не «известный drift».

## 10. Условия остановки
- Остановиться после реализации CSV, аннотаций, перегенерации OpenAPI и адаптации тестов.
- Не менять бизнес-логику matching/assessment/token, frontend, миграции.
- Не переходить к 3.29/3.8.
- При неоднозначности (имена заголовков CSV, форма oneOf для manual search) — остановиться с конкретным вопросом.

## 11. Формат отчёта
1. Изменённые файлы и структура ExportRow/метода обогащения.
2. Таблица: сценарий CSV → результат (6 колонок, пустые ячейки, ошибка до файла).
3. Подтверждение: какие swag-аннотации добавлены, какие схемы/ключи появились, что убрано.
4. Воспроизводимость `go generate` (два прогона без diff).
5. Точные результаты команд; отдельно — статус TestSpecPathsMatchRouter.
6. Открытые вопросы/риски.
7. git diff --stat.
```

---

## Открытый вопрос для владельца (уточнить перед отправкой prompt 3.7)

Design задаёт только ПОРЯДОК и смысл шести колонок CSV, но не литеральные имена заголовков. В prompt заложен вариант `site_id,site_full_name,site_birthday,crm_id,crm_full_name,crm_birthday` (snake_case, согласован с текущим `crm_id,site_id`). Этот выбор влияет на frontend 4.5. Если владелец хочет другие имена — заменить их в prompt до передачи Codex.
