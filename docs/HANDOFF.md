# Передача координации в новую сессию

Точечный handoff-артефакт. Каноническое состояние — `docs/PROJECT_STATUS.md` и `docs/roadmap.md`; порядок задач — `openspec/changes/deliver-site-first-matching/tasks.md`. Этот файл можно удалить после успешного старта новой сессии.

## Снимок на 2026-12-10 (вторая сессия координатора)

- Ветка: `feat/crm-name-search`, upstream `organization/feat/crm-name-search` (локально впереди на 20 коммитов; push НЕ выполнялся и не разрешён).
- HEAD — коммит с этим handoff («docs: handoff for clean coordinator session (3.7 closed, 3.29 in progress)»). Предыдущий рабочий коммит — `2cd3331` (3.29, часть 1).
- Рабочее дерево чистое (`git status --short --untracked-files=all` пуст).
- Активный change: `deliver-site-first-matching` — **30 из 48** закрыто. Открыты: 3.29 (в работе), 3.8, 3.13, 4.8, 4.1, 4.2, 4.4, 4.7, 4.3, 4.6, 4.5, 5.1, 5.3, 5.2, 5.4, и исторические 1.1–1.3 (не выполнять).
- Локальные заметки владельца в корне (`m.md`, `аномалии сайта`, `замечания по макету`, `улучшение поиска.md`) в `.gitignore` — не читать и не трогать.
- Следующий пакет: **3.29 «OpenAPI parity» — ОСТАТОК** (часть 1 уже закоммичена). Затем 3.8.

### Закрытые/зафиксированные в этой сессии пакеты (коммиты)

| Коммит | Пакет | Суть |
|---|---|---|
| `640292b` | 3.7 | Шестиколоночный CSV сохранённых связей (`site_id,site_full_name,site_birthday,crm_id,crm_full_name,crm_birthday`) с обогащением в Application; генерация OpenAPI (`go generate`) для обоих SITE-first маршрутов, обоих режимов ручного POST, точных DTO/ключей assessment, обязательного token, nullable reason; `TestSpecPathsMatchRouter` стал зелёным. Ревью GLM 5.4 READY WITH NOTES, подтверждённых дефектов нет. Секция «backend-пакет 20» в PROJECT_STATUS. |
| `2cd3331` | 3.29 часть 1 | (a) 3.29-fix — устранён drift статусов ошибок источников: добавлены 502/503 в spec для `GET /crm-clients`, `GET /site-clients/{id}`, `POST /link-assessments`, `POST /links` (runtime не менялся). (b) schema-level parity тесты: `VisitJSON`-валидация реальных JSON (assessment 4 сценария, candidates 3, manual search 2, links), enum-сверка, отсутствие исключённых полей, CSV-паритет (заголовок/экранирование/пустые/ошибка), `oneOf`. **Пакет НЕ закрыт** — см. остаток ниже. |

## Kickoff для новой сессии координатора

1. Preflight: `git status --short --untracked-files=all`, `git branch --show-current`, `git log --oneline -5`, `git rev-list --count organization/feat/crm-name-search..HEAD`.
2. Прочитать: `AGENTS.md`, `backend/AGENTS.md`, `docs/agent-workflow.md`, `docs/roadmap.md` §10, `docs/PROJECT_STATUS.md` (пакеты 21 и 20), `rules/*.md`, `tasks.md` и `design.md` активного change.
3. Взять остаток 3.29 по готовому prompt в конце этого файла (Codex запускает владелец вручную; автоматического моста нет).
4. После отчёта Codex: сверить diff, повторить ключевые проверки, отправить на независимое ревью GLM 5.4 (`reviewer`, read-only). **Вкладывать СЫРОЙ `git diff`, а не сжатую сводку** (см. урок ниже). При положительном вердикте закрыть 3.29: `tasks.md [x]`, новая секция «backend-пакет 21» → дополнение, `roadmap.md` §10 счётчик 31/48, `openspec validate deliver-site-first-matching --strict`, коммит `feat(openapi): ... (3.29)`.

## Договорённости и решения этой сессии

Часть отражена в `PROJECT_STATUS.md`/`roadmap.md`; здесь собраны все, включая процессные, чтобы новая сессия не восстанавливала их по истории диалога.

**Решения владельца**
- **Имена колонок CSV (вариант A) зафиксированы:** `site_id,site_full_name,site_birthday,crm_id,crm_full_name,crm_birthday`. Влияет на frontend 4.5. Менять только по новому решению владельца.
- **Полный охват 3.29-fix подтверждён и выполнен:** drift статусов исправлен для ВСЕХ четырёх операций (не только assessment). Причина: parity-тест ловит drift только там, где есть сценарий; оставлять неверный контракт у трёх маршрутов нельзя.

**Процесс и ускорение**
- Батчинг связанных пакетов разрешён владельцем; каждый батч закрывается отдельным коммитом. 3.7 — отдельный пакет. 3.29 разбит на «часть 1 (закоммичена)» и «остаток» из-за объёма.
- **Правило scope №7:** тест/фикстура, ставшая противоречивой из-за одобренного изменения семантики, входит в scope исходного пакета. Не выносить в отдельный пакет.
- Стиль коммита: `feat(scope): summary (3.x)`; перед закрытием пакета — `openspec validate deliver-site-first-matching --strict`.
- PROJECT_STATUS использует сквозной счётчик «backend-пакет N»: 20 = 3.7, 21 = 3.29 (секция уже создана как «ЧАСТЬ 1; пакет НЕ закрыт»; при закрытии обновить формулировку).
- Зелёный сигнал промежуточных пакетов: `go test ./... -count=1` (сейчас полный прогон зелёный — `TestSpecPathsMatchRouter` починен в 3.7).

**Ревью — важный урок**
- Reviewer (GLM 5.4) read-only: не читает репозиторий, не запускает git/тесты. В задание вкладывать **сырой `git diff`** (полный, включая сгенерированные файлы или их точные фрагменты), фрагменты контекста, обязательный фрагмент из `docs/agent-workflow.md` и релевантный фрагмент `rules/domain.md`.
- **Не вкладывать сжатую/сокращённую сводку diff** — в этой сессии сжатый DIFF3 по swagger ввёл ревьюера в заблуждение (ложный finding L1 о «расхождении описаний 503»; в реальности swagger побайтно совпадает с аннотациями handlers).
- Low/Info не создают цикл повторного ревью. Каждый finding координатор проверяет фактами (код/тест/прямой прогон), а не принимает на веру.

**Технические принятые следствия (подтверждены в этой сессии)**
- `bindLinkJSON` использует `json.Unmarshal`, а НЕ Gin `ShouldBindJSON`. Поэтому `binding:"required"` на DTO (например `CreateRequest.assessment_token`) влияет ТОЛЬКО на swag-генерацию и НЕ меняет runtime-валидацию. Runtime-код ошибок `assessment_token_required`/`invalid_body` сохраняется (проверено `TestCreateLinkRejectsMissingTokenBeforeService`).
- `publish_openapi.go` изменён в 3.7 вынужденно: swag v2 для `$ref`-свойств эмитит `{"$ref":..., "x-nullable":true}` без `type`; старая `normalizeNullable` падала. Новая ветка превращает в `anyOf: [{$ref}, {type: null}]`. Для типизированных полей поведение прежнее.
- `readSite` уже валидирует `Birthday.IsValid() → client.ErrInvalidSourceData` (симметрия с CRM) — отдельная проверка в экспорте для SITE не нужна.
- `kin-openapi v0.153.0` `Schema.VisitJSON` **валидирует** `format: date` (проверено прямым прогоном: invalid date rejected). Форматы дат в JSON покрыты schema-level тестами.
- `matcher.RuleVersion = 3`, `ports.TokenVersion = 2`. Порядок `CreateLink`: trim crmID → наличие токена → `Verify` → сверка RuleVersion (stale до чтений) → чтение CRM/SITE → сверка fingerprint (stale) → занятость ID → `matcher.Assess` → подтверждение → `linkRepo.Create`.
- Пустой комментарий при `requires_confirmation` допустим (0..1000 Unicode после trim); `NUL` и >1000 → `invalid_confirmation`. Для `ready` наличие `confirmed=true` или непустого reason → `invalid_confirmation`. HTTP-матрица reason (omitted/null/empty/whitespace → 201) уже покрыта в `assessment_test.go` (НЕ переделывать).

**Данные и адаптеры (известные ограничения, вне scope текущих пакетов)**
- CSV SITE-адаптер (`site/csv/repo.go parseRow`) НЕ заполняет `SiteClient.FullName` (только `UnstructuredName`, `ShortName`, `LastName`) → в CSV-экспорте обязателен fallback `siteClientFullName` (FullName → UnstructuredName → ShortName+LastName). PostgreSQL-адаптер `buildSite` присваивает `FullName = title.String`.
- CSV проекта и fixtures — синтетические, подтверждены владельцем.

**Тестовая PostgreSQL (Docker разрешён владельцем)**
- Образ `postgres:16-alpine`, DSN `postgres://postgres:synthetic@127.0.0.1:<port>/cmtest?sslmode=disable` (порты 55433/55435 использовались), `goose` в `/Users/alexfisher/go/bin/goose`.
- Интеграционный тест требует ПУСТУЮ БД: `DROP SCHEMA public CASCADE; CREATE SCHEMA public;` перед прогоном. Контейнеры после проверки удалять (`docker rm -f`). В этой сессии Docker не запускался.

## Ограничения текущей схемы

- Автоматического моста OpenCode → Codex CLI нет. Codex запускает владелец вручную; координатор готовит самодостаточный prompt и ждёт отчёт + `git diff`.
- OpenAPI руками не править — только через `go generate ./openapi` (swag v2.0.0-rc6 + `publish_openapi.go`). Два прогона подряд дают побайтово идентичные `swagger.{json,yaml}`.
- Production/PostgreSQL/PgBouncer интеграционные тесты не запускались (нужны env-флаги и loopback SITE/OD); фиксировать как непроверенное.
- Задачи 1.1–1.3 — legacy «Claude Plan Review», закрыты решением владельца, в `tasks.md` остаются `[ ]`; не выполнять.
- Commit разрешён владельцем; push и изменение истории Git — НЕТ.

## Известный frontend drift (закрывается в 4.7/4.8, НЕ в backend-пакетах)

- `frontend/src/api/schema.d.ts` ещё содержит `crm_value`/`site_value` и `clinic`/`patronymic` (старый контракт) — закрывается в **4.8** (`api:types` из обновлённого swagger).
- `frontend/src/lib/workflow.ts` `saveRequest`: для `assessment.status === 'ready'` шлёт `{crm_id, site_id}` БЕЗ `assessment_token` → после 3.11 backend вернёт 400 `assessment_token_required`. Осознанный drift, закрывается в **4.7**.
- Не «чинить» frontend в backend-пакетах; не менять backend/OpenAPI ради удобства UI.

## Порядок дальнейших пакетов (по зависимостям tasks.md)

**3.29 (остаток)** → 3.8 (Backend Verify: `go test ./...`, `-race`, vet, build, diff --check) → 3.13 (Backend Code Review) → 4.8 (frontend-типы) → 4.1 → 4.2 → 4.4 → 4.7 → 4.3 → 4.6 → 4.5 → 5.1 → 5.3 → 5.2 → 5.4. Брать по одному пакету/батчу, соблюдая зависимости и условия остановки.

## Бэклог Low/Info (не блокируют, не создают цикл ревью)

- **CSV-инъекция формул** (F3): имя SITE из внешнего источника, начинающееся с `= + - @`, Excel может выполнить как формулу. Решение — префикс `'` + тест; меняет содержимое ячейки, нужно согласование владельца.
- **CSV без BOM** (F4): Excel на Windows может показать кириллицу некорректно. Уточнить у владельца средство просмотра; BOM меняет ожидания тестов.
- **N+1 чтение при экспорте** (F2): по одной паре запросов CRM+SITE на каждую связь; прямо предписано design, масштаб вне scope 3.7. При росте объёма — батч/list-чтение.
- Матчер N1: однословный CRM title → `role_uncertain` (намеренно консервативно).
- Матчер N2: UF имени = последнее слово title.
- F2 (3.6): `FullNameMismatch` атрибутируется `last_name` (вопрос локализации 4.x).
- 502 после выпуска токена безвреден (HMAC stateless).
- Не покрыты тестом: блокировка конкурентных вставок и Down-отказ для reason из одних пробелов.
- Приоритет Verify над RuleVersion в коде корректен, но отдельным тестом не закреплён.
- `writeLinksCSV` лог `write csv record` потерял ID связи (можно вернуть через `row.SiteID`/`row.CRMID`, не секрет).
- Пустые ячейки CSV двусмысленны: «карточка удалена» и «имя отсутствует» неотличимы (следствие формата; отразить в инструкции пользователя).

---

## Остаток пакета 3.29 — что именно осталось (проверено координатором)

Часть 1 закоммичена (`2cd3331`): статусы (exact-set), schema-level VisitJSON для assessment/candidates/manual-search/links, enum, исключённые поля, CSV-паритет, `oneOf`. Независимое ревью: **READY WITH NOTES**, findings проверены.

Остаток (входит в scope `openapi_parity_test.go` и `docs_test.go`):
1. **M1 (Medium, подтверждён):** нет `VisitJSON` для успешных ответов трёх операций — `200 GET /api/v1/crm-clients`, `200 GET /api/v1/site-clients/{id}`, `201 POST /api/v1/links`. Добавить через готовые `responseSchema` + `assertJSONMatchesSchema`.
2. **L2 (Low, частично открыт):** в новых сценариях 502/503 проверяется только статус; добавить проверку `code` (`crm_search_failed`, `crm_source_unavailable`, `site_source_unavailable`) по образцу `TestSpecDocumentsAssessmentSourceUnavailable`. (Коды для этих операций уже закреплены в `router_test.go`/`bitrix24_test.go`, но не в parity-тесте.)
3. **L4 (Low):** CSV-кейс «карточка есть, дата рождения отсутствует» (nil birthday → пустая ячейка) не покрыт; добавить.

Опровергнутые/не требующие действий: L1 (ложный — из-за сжатого diff), L5 (kin-openapi валидирует `date`), L3/L6/L7 (Low/Info, опционально: nil-guard в helpers, симметрия инвариантов assessment для ready/requires_confirmation, `role_uncertain` и нестандартный title).

---

## Готовый prompt для Codex: остаток пакета 3.29

```text
# Задание Codex: пакет 3.29 (остаток) — закрыть schema-level parity

## 0. Роль и рамки
Исполнитель в Codex CLI. Это ТЕСТОВЫЙ пакет: менять ТОЛЬКО тесты (scope ниже).
Production-код, swagger.{json,yaml}, publish_openapi.go, генератор, response.go — НЕ менять.
Если тест выявит реальный рассинхрон spec ↔ runtime — остановиться и сообщить конкретный
дефект (операция/статус/поле), НЕ править код и НЕ ослаблять тест.
Не делай commit/push. Только синтетика. Не читай .env/секреты.

## 1. Контекст
Часть 1 пакета 3.29 уже закоммичена (коммит 2cd3331): добавлены недостающие 502/503 в spec
для GET /crm-clients, GET /site-clients/{id}, POST /link-assessments, POST /links; parity-тест
статусов (exact-set), schema-level VisitJSON для assessment/candidates/manual-search/links,
enum, отсутствие исключённых полей, CSV-паритет, oneOf. Тебе нужно закрыть ОСТАТОК (M1/L2/L4).
НЕ дублируй уже сделанное; сначала прочитай текущий openapi_parity_test.go.

## 2. Обязательное чтение
AGENTS.md, backend/AGENTS.md, rules/testing.md, rules/api-contract.md, rules/product-principles.md,
openspec/changes/deliver-site-first-matching/tasks.md (3.29), design.md («HTTP contract», «CSV сохранённых связей»),
backend/internal/adapters/inbound/http/openapi_parity_test.go (текущее состояние),
backend/internal/adapters/inbound/http/router_test.go и assessment_test.go (только для helper'ов/фикстур; НЕ менять),
backend/openapi/swagger.yaml.

## 3. Точный scope
Разрешено менять ТОЛЬКО:
- backend/internal/adapters/inbound/http/openapi_parity_test.go
- backend/internal/adapters/inbound/http/docs_test.go (если нужен helper)
НЕ менять: router_test.go, assessment_test.go, bitrix24_test.go, production-код, swagger,
publish_openapi.go, migrations, frontend.

Доступные helper'ы (package http_test, уже есть): do, errCode, assertKeys, assertJSONKeys,
loadOpenAPIDoc, documentedStatuses, newParityServer, newParityServerWithClock, stubCRM/stubSite/stubLink,
validCRM/validSite, assessmentParityScenarios, searchParityScenarios, assessmentPath/linksPath/manualSearchPath/pairJSON,
assertJSONMatchesSchema, responseSchema, assertEnum, assertNoExcludedFields, exportCSVHeader.

## 4. Задачи остатка (ровно три)

### 4.1 M1 — VisitJSON для успешных ответов трёх операций
Добавить (новый тест или расширение TestRuntimeJSONMatchesOpenAPISchemas) валидацию через
responseSchema + assertJSONMatchesSchema для:
- GET /api/v1/crm-clients, 200: непустой массив CRM-карточек (stubCRM.searchResults или
  существующий механизм выдачи результатов поиска; верни ≥1 карточку). Также валидируй пустой массив ([]).
- GET /api/v1/site-clients/{id}, 200: одна SiteClientResponse (stubSite.found=validSite).
- POST /api/v1/links, 201: одна LinkResponse. Пару создай через POST /links с валидным токеном
  (withToken/requireAssessmentToken как в parityScenarios) ИЛИ напрямую через newParityServer +
  stubLink; главное — провалидировать реальный 201-ответ против схемы и проверить ключи
  {id, crm_id, site_id, created_at}. Не меняй runtime.

### 4.2 L2 — проверка code в новых 502/503 сценариях
В TestSpecDocumentsAssessmentSourceUnavailable уже проверяется code для assessment. Добавь
аналогичную проверку code для новых сценариев из parityScenarios:
- GET /crm-clients 502 → crm_search_failed (или crm_source_invalid_response — сверь с mapError/тем,
  что даёт сценарий; используй фактический код).
- GET /crm-clients 503 → crm_source_unavailable.
- GET /site-clients/{id} 503 → site_source_unavailable.
- POST /links 503 → crm_source_unavailable.
Не меняй существующие сценарии сверх добавления assert по code; не ослабляй проверки.

### 4.3 L4 — CSV: карточка есть, дата рождения отсутствует
В TestCSVExportMatchesDocumentedSemantics добавь кейс: связь существует, CRM/SITE найдены, но
Birthday == nil у одной из карточек (или у обеих) → соответствующая ячейка пустая, остальные
колонки заполнены. Ожидаемую строку бери из фактического encoding/csv поведения, но зафиксируй
её литералом (не вычисляй из того же кода, что проверяешь).

## 5. Инварианты
- Не ослаблять/удалять существующие тесты; не дублировать уже покрытое.
- Только тесты; production/swagger/генератор не менять.
- Только синтетика. gofmt -w по изменённым файлам. Без commit/push.
- При реальном рассинхроне — стоп с конкретным отчётом (операция/статус/поле/факт vs spec).

## 6. Команды проверки (из backend/)
gofmt -w internal/adapters/inbound/http/openapi_parity_test.go internal/adapters/inbound/http/docs_test.go
go test ./internal/adapters/inbound/http/... -count=1
go test ./... -count=1
go vet ./...
go build ./...
git diff --check
Ожидаемо: всё зелёное.

## 7. Условия остановки
- Остановиться после M1/L2/L4. Не менять код/spec/генератор. Не переходить к 3.8/3.13.
- При неоднозначности (какой именно code даёт сценарий) — свериться с mapError и фактическим
  ответом, зафиксировать в отчёте; не выдумывать.

## 8. Формат отчёта
1. Изменённые файлы; какие тесты/кейсы добавлены.
2. Таблица: операция/статус → что проверено (VisitJSON, code, CSV-ячейка).
3. Точные результаты команд.
4. Найденные рассинхроны (если были) или явное «не найдено».
5. git diff --stat.
```
