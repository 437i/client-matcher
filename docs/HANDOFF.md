# Передача координации в новую сессию

Точечный handoff-артефакт. Каноническое состояние — `docs/PROJECT_STATUS.md` и `docs/roadmap.md`; порядок задач — `openspec/changes/deliver-site-first-matching/tasks.md`. Этот файл можно удалить после успешного старта новой сессии.

## Снимок на 2026-12-10 (третья сессия координатора)

- Ветка: `feat/crm-name-search`, upstream `organization/feat/crm-name-search`. Tip upstream = **`9dda1a4`** — это база change `deliver-site-first-matching`. Локально впереди на 23 коммита; **push НЕ выполнялся и не разрешён**.
- HEAD — `89f5710` (`docs(verify): record backend verify results (3.8)`). Предыдущий — `55d2f0a` (3.29 остаток).
- Рабочее дерево чистое (`git status --short --untracked-files=all` пуст).
- Активный change: `deliver-site-first-matching` — **32 из 48** закрыто. Открыты: 3.13 (следующий), 4.8, 4.1, 4.2, 4.4, 4.7, 4.3, 4.6, 4.5, 5.1, 5.3, 5.2, 5.4, и исторические 1.1–1.3 (не выполнять).
- Локальные заметки владельца в корне (`m.md`, `аномалии сайта`, `замечания по макету`, `улучшение поиска.md`) в `.gitignore` — не читать и не трогать.
- **Следующий пакет: 3.13 «Backend Code Review» — согласован разбивкой на 3 независимых read-only прохода** (см. ниже). Затем 4.8.

### Закрытые/зафиксированные пакеты этой сессии (коммиты)

| Коммит | Пакет | Суть |
|---|---|---|
| `55d2f0a` | 3.29 остаток | Только тесты `openapi_parity_test.go`: M1 — новый `TestSuccessfulResponsesMatchOpenAPISchemas` (`VisitJSON` для `200 GET /crm-clients` непустой/`[]`, `200 GET /site-clients/{id}`, `201 POST /links` с токеном); L2 — поле `wantCode` в `parityScenario` + проверка `code` у 4 source-failure сценариев (`crm_search_failed`/`crm_source_unavailable`/`site_source_unavailable`/`crm_source_unavailable`); L4 — 2 CSV-кейса с отсутствующей датой рождения. Ревью GLM 5.4 READY WITH NOTES, подтверждённых дефектов нет. |
| `89f5710` | 3.8 Backend Verify | `go test ./...` PASS, `go test -race ./...` PASS (data race нет), `go vet ./...` 0, `go build ./...` 0, `gofmt -l .` пусто, `git diff --check` чисто. |

## Kickoff для новой сессии координатора

1. Preflight: `git status --short --untracked-files=all`, `git branch --show-current`, `git log --oneline -5`, `git rev-list --count organization/feat/crm-name-search..HEAD` (ожидается 23).
2. Прочитать: `AGENTS.md`, `backend/AGENTS.md`, `docs/agent-workflow.md`, `docs/roadmap.md` §10, `docs/PROJECT_STATUS.md` (пакеты 22/21), `rules/*.md` (особенно `testing.md`, `api-contract.md`, `domain.md`), `tasks.md` и `design.md` активного change.
3. Выполнить 3.13 как **3 независимых read-only прохода** по готовым заданиям ниже. После каждого — разобрать findings фактами; при подтверждённых Critical/High/Medium в scope — минимальный prompt на исправление в Codex (владелец запускает вручную) и повторное узкое ревью. По завершении — консолидированный вердикт и закрытие 3.13.

## 3.13 Backend Code Review — 3 прохода (согласовано владельцем)

Проверяется **накопительный diff change** `deliver-site-first-matching` от базы `9dda1a4` (= tip upstream) до HEAD. Общий объём: **46 файлов, +5432/−318**. Одним prompt'ом это не проглотить — поэтому 3 прохода. База diff для всех проходов: `9dda1a4`.

Принципы для каждого прохода:
- Reviewer read-only: **не читает репозиторий, не запускает git/тесты**. Весь материал — в задании: **сырой `git diff`** (не сжатая сводка!), фрагменты контекста, результаты проверок, критерии вердикта.
- Обязательный фрагмент продуктовых принципов + релевантный фрагмент `rules/domain.md` — в каждом задании (тексты в конце файла, копировать дословно).
- Findings разбирает координатор: подтверждённый дефект / неподтверждённая гипотеза / необязательное улучшение / вне scope.
- Только существенное в scope исправляется; Low/Info не создают цикл.

### Проход 1 — domain/matcher + application/services (наибольший риск логики)

Scope (12 файлов, +1103/−43):
- `backend/internal/domain/client/site_client.go`
- `backend/internal/domain/matcher/assessment.go`, `assessment_test.go`, `title.go`
- `backend/internal/application/ports/crm_reader.go`, `site_reader.go`, `source_errors.go`
- `backend/internal/application/services/assessment.go`, `assessment_test.go`, `client_link.go`, `client_search.go`, `client_search_test.go`

Команда для получения сырого diff (вставить в задание целиком):
```
git diff 9dda1a4..HEAD -- backend/internal/domain backend/internal/application
```
Что проверять по существу: разбор `title`/UF и конфликты (`crm_title_uf_conflict`, `role_uncertain`), доменные инварианты оценки; порядок `CreateLink` (trim crmID → токен → Verify → RuleVersion → чтение CRM/SITE → fingerprint → занятость ID → Assess → подтверждение → Create); правила `requires_confirmation`/`ready`/`blocked`; `reason` 0..1000 Unicode, NUL/whitespace; полнота кандидатов и отсутствие потери потенциально подходящих карточек; категории ошибок источников (`source_errors.go`).

### Проход 2 — inbound/http + OpenAPI + генератор

Производственный scope (12 файлов, +657/−95) — основной предмет ревью:
- `backend/internal/adapters/inbound/http/handlers/assessment_handler.go`, `bitrix_url.go`, `client_handler.go`, `dto.go`, `link_csv.go`, `link_handler.go`, `manual_search_decode.go`, `response.go`
- `backend/internal/adapters/inbound/http/router.go`
- `backend/openapi/publish_openapi.go`, `backend/openapi/swagger.yaml`
- `backend/AGENTS.md`

Команда (production-код + swagger.yaml, БЕЗ test-файлов и БЕЗ сгенерированного swagger.json):
```
git diff 9dda1a4..HEAD -- backend/internal/adapters/inbound/http backend/openapi backend/AGENTS.md ':!*_test.go' ':!backend/openapi/swagger.json'
```
Почему без `backend/openapi/swagger.json`: это сгенерированный двойник `swagger.yaml`+аннотаций; два `go generate ./openapi` дают побайтово идентичные артефакты, parity покрыта тестами. Если нужен — можно добавить, но это +484 строки шума.

Тестовые свидетельства (7 файлов, +1994/−56) — приложить как evidence (можно выборочно, если объём велик): `assessment_test.go`, `bitrix24_test.go`, `router_test.go`, `openapi_parity_test.go`, `handlers/{bitrix_url_test,manual_search_decode_test,response_test}.go`. Команда:
```
git diff 9dda1a4..HEAD -- 'backend/internal/adapters/inbound/http/*_test.go' 'backend/internal/adapters/inbound/http/handlers/*_test.go'
```
Что проверять: HTTP-контракт (method/path/статусы/ключи DTO), `mapError` и коды; CSV (6 колонок, порядок, экранирование, пустые значения, ошибки до заголовков); exact-set статусов против spec; `oneOf`/runtime-валидация ручного поиска; `assessment_token` runtime-поведение (`bindLinkJSON` = `json.Unmarshal`, не `ShouldBindJSON`); `bitrix_url` валидация ID.

### Проход 3 — outbound-адаптеры + cmd + platform + миграция

Scope (14 файлов, +1230/−88):
- `backend/internal/adapters/outbound/crm/bitrix24/{repo.go,search.go,repo_test.go,profile_test.go}`
- `backend/internal/adapters/outbound/link/postgres/integration_test.go`
- `backend/internal/adapters/outbound/site/postgres/{repo.go,repo_test.go,read_errors_test.go,integration_test.go}`
- `backend/internal/adapters/outbound/token_hmac.go`, `token_hmac_test.go`
- `backend/internal/platform/db/production_integration_test.go`
- `backend/cmd/server/production_test.go`
- `backend/migrations/20261207120000_expand_confirmation_codes.sql`

Команда (production-код и миграция; тесты — как evidence отдельно):
```
git diff 9dda1a4..HEAD -- backend/internal/adapters/outbound backend/cmd backend/internal/platform backend/migrations ':!*_test.go'
git diff 9dda1a4..HEAD -- 'backend/internal/adapters/outbound/**/*_test.go' 'backend/cmd/**/*_test.go' 'backend/internal/platform/**/*_test.go'
```
Что проверять: маппинг Bitrix REST → домен, категории ошибок источников, отсутствие утечки сырых полей/секретов в ошибки; SITE postgres (FullName=title, `Birthday.IsValid()`→`ErrInvalidSourceData`); HMAC-токен (версии, fingerprint, срок); миграция аудит-кодов; отсутствие destructive-изменений; интеграционные тесты не выдают mock за integration.

### Шаблон задания reviewer для каждого прохода

```
# Независимое Code Review (read-only): 3.13, проход N/3 — <слой>

Ты — независимый reviewer. Работаешь ТОЛЬКО по материалам этого задания. Не читай репозиторий,
не запускай git/тесты/команды, ничего не редактируй. Всё, чего нет в задании, отметь как
ограничение анализа.

## 0. Что ревьюится
Пакет 3.13 «Backend Code Review» change deliver-site-first-matching, проход N из 3 — <слой>.
Diff change: `git diff 9dda1a4..HEAD -- <paths>`. Проверь корректность production-кода,
контрактов, инвариантов, обработки ошибок и граничных случаев; findings по severity + вердикт.

## 1. Обязательный фрагмент (продуктовые принципы)
<вставить дословно блок «Обязательный фрагмент» ниже>

## 2. Релевантный фрагмент rules/domain.md
<вставить релевантный блок ниже>

## 3. Точный scope
<файлы/пути прохода; откуда взят diff>

## 4. Сырой git diff (полный, не сжатый)
```diff
<вставить вывод git diff ... целиком>
```

## 5. Фрагменты контекста (что нужно)
<релевантные участки design.md, OpenAPI, requirements; helper'ы/фикстуры — без секретов>

## 6. Свидетельства проверок
go test ./... PASS; go test -race ./... PASS; go vet 0; go build 0; gofmt чисто; git diff --check чисто.
<перечислить конкретные тесты, если приложены>

## 7. Критерии вердикта
Проверь: корректность и полноту бизнес-логики, порядок операций и инварианты, обработку ошибок
и коды/статусы, отсутствие утечек данных/секретов, соответствие spec ↔ runtime, граничные и
синтетические сценарии (пустые/неполные/противоречивые данные), риск ошибочной связи.

## 8. Формат отчёта
Findings по severity (файл/строка, сценарий, влияние, минимальное исправление); что проверено;
ограничения анализа; вердикт READY / READY WITH NOTES / NOT READY.
```

### Закрытие 3.13 (после консолидации 3 проходов)
При положительном сводном вердикте и отсутствии подтверждённых блокирующих дефектов:
`tasks.md` 3.13 → `[x]`; новая секция «backend-пакет 23» в `PROJECT_STATUS.md`; `roadmap.md` §10
счётчик → 33/48; `openspec validate deliver-site-first-matching --strict`; коммит `docs(review): ... (3.13)`.
Если подтверждены Critical/High/Medium в scope — сначала минимальный prompt на исправление в Codex
(владелец запускает вручную), повторная узкая проверка изменённой области, затем закрытие.

## Договорённости и уроки этой сессии

- **Разбиение 3.13 на 3 прохода согласовано владельцем.** Не объединять обратно.
- **kin-openapi v0.153.0 `Schema.VisitJSON` валидирует `format: date` по умолчанию** (повторно подтверждено прямым прогоном: `01.01.1990`, `1990-1-1`, `not-a-date` отклоняются; `1990-01-01` проходит). Утверждение «format не валидируется» (Low-1 прошлых ревью) — ЛОЖНО, не перепроверять заново без причины.
- **Вкладывать СЫРОЙ `git diff`, а не сжатую сводку** — сжатый DIFF3 по swagger ранее дал ложный finding.
- **Коммит разрешён владельцем; push и изменение истории Git — НЕТ.** Commit закрытия пакета — отдельным коммитом; перед коммитом `openspec validate --strict`.
- Стиль коммитов: `feat(scope): summary (3.x)`, `docs(scope): summary (3.x)`.

## Ограничения текущей схемы

- Автоматического моста OpenCode → Codex CLI нет. Codex запускает владелец вручную; координатор готовит самодостаточный prompt и ждёт отчёт + `git diff`.
- OpenAPI руками не править — только `go generate ./openapi` (swag v2.0.0-rc6 + `publish_openapi.go`); два прогона подряд побайтово идентичны.
- Production/PostgreSQL/PgBouncer интеграционные тесты с реальными источниками не запускаются (нужны env-флаги), фиксировать как непроверенное.
- Задачи 1.1–1.3 — legacy «Claude Plan Review», закрыты решением владельца, в `tasks.md` остаются `[ ]`; не выполнять.

## Тестовая PostgreSQL (Docker разрешён владельцем)

- Образ `postgres:16-alpine`, DSN `postgres://postgres:synthetic@127.0.0.1:<port>/cmtest?sslmode=disable`; `goose` в `/Users/alexfisher/go/bin/goose`.
- Интеграционный тест требует ПУСТУЮ БД: `DROP SCHEMA public CASCADE; CREATE SCHEMA public;` перед прогоном. Контейнеры после проверки удалять (`docker rm -f`).

## Известные ограничения данных/адаптеров (вне scope 3.13, учитывать при ревью)

- CSV SITE-адаптер (`site/csv/repo.go parseRow`) НЕ заполняет `SiteClient.FullName` (только `UnstructuredName`, `ShortName`, `LastName`) → CSV-экспорт использует fallback `siteClientFullName` (FullName → UnstructuredName → ShortName+LastName). PostgreSQL-адаптер `buildSite` присваивает `FullName = title.String`.
- CSV проекта и fixtures — синтетические, подтверждены владельцем.

## Известный frontend drift (закрывается в 4.7/4.8, НЕ в backend)

- `frontend/src/api/schema.d.ts` ещё содержит `crm_value`/`site_value` и `clinic`/`patronymic` (старый контракт) — закрывается в **4.8** (`api:types` из обновлённого swagger).
- `frontend/src/lib/workflow.ts` `saveRequest`: для `assessment.status === 'ready'` шлёт `{crm_id, site_id}` БЕЗ `assessment_token` → backend вернёт 400 `assessment_token_required`. Осознанный drift, закрывается в **4.7**.
- Не «чинить» frontend в backend-пакетах; не менять backend/OpenAPI ради удобства UI.

## Порядок дальнейших пакетов (по зависимостям tasks.md)

**3.13 (3 прохода, согласовано)** → 4.8 (frontend-типы) → 4.1 → 4.2 → 4.4 → 4.7 → 4.3 → 4.6 → 4.5 → 5.1 → 5.3 → 5.2 → 5.4. Брать по одному пакету/батчу, соблюдая зависимости и условия остановки.

## Бэклог Low/Info (не блокируют, не создают цикл ревью)

- **CSV-инъекция формул** (F3): имя SITE из внешнего источника, начинающееся с `= + - @`, Excel может выполнить как формулу. Решение — префикс `'` + тест; меняет содержимое ячейки, нужно согласование владельца.
- **CSV без BOM** (F4): Excel на Windows может показать кириллицу некорректно. Уточнить у владельца средство просмотра; BOM меняет ожидания тестов.
- **N+1 чтение при экспорте** (F2): по одной паре запросов CRM+SITE на каждую связь; прямо предписано design, масштаб вне scope 3.7. При росте объёма — батч/list-чтение.
- Матчер N1: однословный CRM title → `role_uncertain` (намеренно консервативно). Матчер N2: UF имени = последнее слово title.
- 3.13 follow-up-кандидаты (Info прошлого ревью): расширить schema-level `VisitJSON` на `GET /links` и assessment; проверять `code` для прочих error-статусов (400/404/409), если у `Error.code` есть enum.
- Не покрыты тестом: блокировка конкурентных вставок; Down-отказ для reason из одних пробелов; приоритет Verify над RuleVersion отдельным тестом.
- `writeLinksCSV` лог `write csv record` потерял ID связи (можно вернуть через `row.SiteID`/`row.CRMID`).
- Пустые ячейки CSV двусмысленны: «карточка удалена» и «имя отсутствует» неотличимы (следствие формата).

---

## Обязательный фрагмент для независимого ревью (копировать дословно)

> Применяй обязательные продуктовые принципы client-matcher из rules/product-principles.md. Оцени влияние решения на время от ввода ID SITE до правильной сохранённой связи и на риск ошибочного связывания. Проверь, что система берёт на себя надёжно автоматизируемую работу, сохраняет потенциально подходящих кандидатов в выдаче и обосновывает каждое новое предупреждение, ограничение, поле и ручное действие. Оцени отдельно полноту поиска, уверенность в паре и допустимость сохранения. Окончательный выбор и сохранение выполняет сотрудник. Для каждого конфликта укажи место, конкретный сценарий, влияние и минимальную альтернативу с сопоставимой надёжностью.

## Релевантный фрагмент rules/domain.md (копировать в задания проходов 1 и 2)

> - **Имя в SITE:** источник `public.children.title`; стандарт — ровно 2 слова `ShortFirstName LastName`; иное число слов — нестандартное имя, сохранять как есть. SQL NULL/пусто/пробелы = «имя отсутствует».
> - **Имя в CRM:** смарт-процесс Bitrix24 «Дети» (`entityTypeId=135`); `title` = `LastName FirstName Patronymic` (отчество необязательно); отдельные поля `last_name/first_name/patronymic`; отсутствие отчества в SITE допустимо; краткая форма SITE может отличаться; существенное противоречие title↔UF должно выявляться и НЕ давать незаметно положительную оценку.
> - **Поиск:** для стандартного имени автоматический поиск; нестандартный формат сам по себе не основание отказа; формировать несколько вариантов, объединять без потери кандидатов, разные CRM ID — отдельные результаты; доп. словам нельзя автоматически назначать роль отчества; ручной поиск — резерв.
> - **Дата рождения:** SITE UTC → календарная дата Europe/Moscow; CRM — календарное значение; несовпадение/отсутствие даты само по себе не скрывает карточку; жёсткий фильтр по дате требует отдельного согласования.
> - **Сценарий SITE-first:** ID SITE → SITE-запись → автоматический поиск CRM → кандидаты → выбор → проверка пары → сохранение. Решение о выборе/сохранении принимает сотрудник; связь не создаётся автоматически. Внутренние коды matcher — технические.
