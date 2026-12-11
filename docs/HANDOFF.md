# Передача координации в новую сессию

Точечный handoff-артефакт. Каноническое состояние — `docs/PROJECT_STATUS.md` и `docs/roadmap.md`. Change `deliver-site-first-matching` **заархивирован** (`openspec/changes/archive/2026-12-11-deliver-site-first-matching`); порядок задач — в его `tasks.md` внутри архива. Этот файл можно удалить после успешного старта новой сессии.

## Снимок на 2026-12-11

- Ветка: `feat/crm-name-search`. **Push выполнен** 2026-12-11: `organization/feat/crm-name-search` и зеркало `origin/feat/crm-name-search` указывают на один коммит `3787ca5` (плюс текущий docs-коммит). Актуальный HEAD перепроверять `git log --oneline -1`.
- Рабочее дерево чистое (`git status --short --untracked-files=all` пуст). Ветка отслеживает `organization/feat/crm-name-search`.
- Change `deliver-site-first-matching` **заархивирован**; 45/48 задач закрыто. Открыты только **1.1–1.3** — исторические «Claude Plan Review» (решение владельца 2026-12-09, **не выполнять**), в архивном `tasks.md` оставлены `[ ]` как маркеры.
- `openspec validate --all --strict` — 14 passed / 0 failed.
- Добавлены пакеты D4 (BOM + защита от CSV-формул) и D3 (пакетный экспорт); оба приняты после независимого ревью GLM 5.4 (READY WITH NOTES). Детали — в `PROJECT_STATUS.md`.
- Локальные заметки владельца в корне (`m.md`, `аномалии сайта`, `замечания по макету`, `улучшение поиска.md`) в `.gitignore` — не читать и не трогать.

## Следующие шаги выпуска

1. ~~**Коммит** текущих изменений~~ — **выполнено** 2026-12-11 (D4 `a677a8f`, D3 `482ed3f`, docs/archive `3787ca5`, handoff `761cd10`).
2. ~~**Push** в `organization/feat/crm-name-search` и зеркало `origin`~~ — **выполнено**.
3. **Merge** `organization/feat/crm-name-search` → `organization/main` и тег `v1.0.0` — по решению владельца (в этой сессии не выполнялся).
4. **Production-гейты P-1…P-6** из `docs/production.md` — выполняет владелец (он же ответственная команда деплоя).
5. **Read-only smoke** на production-хосте, затем контролируемая запись `POST /links` с отдельным согласованием.
6. **Бэклог** (не блокирует): D5 (парсер ссылки без хвостового `/`), CSV SITE-адаптер без `FullName` (демо-автопоиск), бюджет таймаута экспорта при >350 уникальных CRM ID.


## Закрытые пакеты (этап 5 и последние frontend)

| Коммит | Пакет | Суть |
|---|---|---|
| `3787ca5` | docs | Sync specs + archive change, README/статус под факт |
| `482ed3f` | D3 | Пакетное чтение карточек в экспорте (2N → ⌈U/50⌉+1), D2 закрыт |
| `a677a8f` | D4 | BOM + защита от CSV-формул в выгрузке |
| `8afe8a2` | 5.4 статус | D1 закрыт после правки правил |
| `1c681ea` | rules | `rules/api-contract.md` и `rules/frontend.md` приведены к фактическому контракту |
| `2f909c2` | 5.4 | Итоговое Code Review: 4 read-only прохода, READY WITH NOTES |
| `de364e4` | 5.2 | Release verification + read-only smoke в `docs/production.md` |
| `0f842c1` | 5.3 | Визуальная приёмка: контраст, клавиатура, 320 px, 200% |
| `47fafa2` | 5.1 | Сквозной прогон в браузере (SITE PostgreSQL + CRM CSV) |
| `8c40d1e` | 4.5 | Немедленная строка из 201, дедупликация, CSV 6 колонок |
| `f51571f` | 4.6 | Ручной поиск по ID/ссылке Bitrix |
| `0c95148` | 4.3 | Ручной поиск по ФИО с debounce 300 мс |
| `04ff0f2` | 4.7 | Явное сохранение: токен, TTL, переоценка, аудит |
| `cfbaf61` | 4.4 | Оценка пары, снимок карточек, конфликты title/UF |
| `09e7158` | 4.2 | Кандидаты, выбор, ссылки Bitrix |
| `994ac70` | 4.1 | SITE-first каркас |
| `c72a372` | 4.8 | Генерация `frontend/src/api/schema.d.ts` |

## Подтверждённые проверки (на коммите `3787ca5`, после D4/D3)

- Backend из `backend/`: `go test -count=1 ./...` — 1086 passed / 0 failed; `go vet ./...` — 0; `go build ./...` — 0; `go test -race` по затронутым пакетам — 333 passed.
- Frontend из `frontend/`: `npm test` — 8/8 файлов, 227/227; `npm run lint` — 0; `npm run typecheck` — 0; `npm run build` — 0.
- OpenAPI parity PASS; `schema.d.ts` воспроизводится из `swagger.yaml` (SHA-256 `f92d12bd…`).
- `openspec validate --all --strict` — 14 passed / 0 failed; `git diff --check` — чисто; секретов в diff нет.
- SITE PostgreSQL batch-путь дополнительно проверен интеграционным тестом на одноразовой БД (`TestSiteReaderPostgresIntegration/batch_read` PASS).
- Не проверялись: реальный Bitrix24, реальный production SITE PostgreSQL, фактическое время экспорта сотен связей.

## Бэклог (не блокирует, не создаёт цикл ревью)

- **Закрыто в D4/D3 (2026-12-11):** D4 (BOM + защита от CSV-формул), D3 (пакетное чтение в экспорте), D2 (fallback CRM через `readCRM`). Детали — в `PROJECT_STATUS.md`.
- **D5** — `parseManualQuery` отклоняет ссылку без завершающего `/`, с `?`/`#` или с верхним регистром схемы. Low UX.
- **CSV SITE-адаптер не заполняет `SiteClient.FullName`** (`site/csv/repo.go parseRow`), поэтому Compose-стек на CSV даёт `search_status=not_performed`. Задача 3.9 требовала `FullName` только для PostgreSQL-адаптера. При необходимости демо-автопоиска — отдельный пакет на CSV-адаптер.
- **Бюджет таймаута экспорта** — расчётный потолок ≈350 уникальных CRM ID при `WriteTimeout` 30 с и `callTimeout` 4 с на чанк; при росте связей рассмотреть общий бюджет `context.WithTimeout` в `ExportLinks`.
- Матчер N1: однословный CRM title → `role_uncertain` (намеренно консервативно). N2: UF имени = последнее слово title.
- Не покрыто тестом: блокировка конкурентных вставок; Down-отказ для reason из одних пробелов; приоритет Verify над RuleVersion отдельным тестом.
- `writeLinksCSV` лог `write csv record` потерял ID связи.
- Пустые ячейки CSV не отличают «карточка удалена» от «имя отсутствует» (следствие формата).
- Расхождения визуальной приёмки 5.3: фокус после выбора остаётся на имени CRM-карточки (design говорит «к проверке»); область проверки не повторяет оба ID внутри себя; h1 24 px против `clamp(32–48px)` в макете.

## Возможные следующие шаги (по решению владельца)

1. **Sync specs / Archive change** — **выполнены** 2026-12-11: delta слиты в `openspec/specs`, change в `openspec/changes/archive/2026-12-11-deliver-site-first-matching`.
2. **Production-гейты P-1…P-6** из `docs/production.md` — выполняет владелец как ответственная команда деплоя.
3. **Production read-only smoke** — инструкция в `docs/production.md` («Read-only smoke после запуска»). Выполняет владелец/оператор; запись (`POST /links`) требует отдельного согласования.
4. **Merge** `organization/feat/crm-name-search` → `organization/main` и тег — по решению владельца.
5. **Бэклог-пакеты** D5 или CSV `FullName` — по приоритету владельца, каждый отдельным ограниченным пакетом.

## Окружение (локально)

- Compose-стек поднят: `db` (healthy), `backend` (:8080, healthy), `frontend` (:3000). `docker compose ps` подтверждает.
- В `client_matcher` есть 6 синтетических связей от прогонов 5.1/5.3 (например `4434/579`, `6056/276`, `7229/1317`, `4164/1158`, `1223/1323`, `10002/50002`).
- В контейнере `db` создана синтетическая БД **`site_synthetic`** с 55 строками `public.children` из `testdata/site.csv` (для честного автопоиска).
- Compose backend работает на CSV SITE → автопоиск `not_performed`. Для автопоиска:
  ```sh
  docker compose stop backend
  cd backend
  SITE_SOURCE=postgres CRM_SOURCE=csv CRM_PATH=../testdata/crm.csv \
  DB_HOST=127.0.0.1 DB_PORT=5432 DB_USER=client_matcher DB_PASSWORD=client_matcher \
  DB_NAME=client_matcher DB_SSLMODE=disable \
  SITE_DB_HOST=127.0.0.1 SITE_DB_PORT=5432 SITE_DB_USER=client_matcher \
  SITE_DB_PASSWORD=client_matcher SITE_DB_NAME=site_synthetic SITE_DB_SSLMODE=disable \
  PORT=8080 GIN_MODE=release go run ./cmd/server
  ```
  Frontend — `cd frontend && npm run dev` (:5173, прокси `/api` → :8080). После проверки вернуть `docker compose up -d backend`.

## Как проводить независимое ревью (важный опыт)

- Reviewer — subagent `reviewer` (GLM 5.4), read-only, материал только из задания. Скиллы: `backend-review`, `frontend-review`; указывать их в prompt явно.
- **Объёмные prompt'ы возвращали пустой ответ.** Рабочая схема: компактные сфокусированные задания на один слой/файл (≈600–1500 строк diff). Если ответ пуст — не считать gate пройденным; проверить subagent коротким health-check и перезапустить компактно.
- Findings проверять фактами: код, тесты, живой API. В 5.4 три «NOT READY» оказались ложными (F1, M1/M2 HTTP, Medium-1 frontend).
- Не принимать NOT READY/READY без собственного анализа evidence.

## Договорённости

- Коммит и push разрешены владельцем 2026-12-11 для текущей ветки; изменение истории Git (reset/amend/force) — **нет**.
- Стиль: `feat(scope): summary (x.y)`, `docs(scope): summary (x.y)`.
- Перед коммитом: `openspec validate --all --strict` и `git diff --check` (change `deliver-site-first-matching` уже в архиве, отдельная валидация по имени больше не применяется).
- OpenAPI руками не править — только `go generate ./openapi`.
- Codex запускает владелец вручную; автоматического моста OpenCode → Codex CLI нет.

## Обязательный фрагмент для независимого ревью (копировать дословно)

> Применяй обязательные продуктовые принципы client-matcher из rules/product-principles.md. Оцени влияние решения на время от ввода ID SITE до правильной сохранённой связи и на риск ошибочного связывания. Проверь, что система берёт на себя надёжно автоматизируемую работу, сохраняет потенциально подходящих кандидатов в выдаче и обосновывает каждое новое предупреждение, ограничение, поле и ручное действие. Оцени отдельно полноту поиска, уверенность в паре и допустимость сохранения. Окончательный выбор и сохранение выполняет сотрудник. Для каждого конфликта укажи место, конкретный сценарий, влияние и минимальную альтернативу с сопоставимой надёжностью.

## Релевантный фрагмент rules/domain.md (для ревью имени/поиска/оценки/API)

> - **Имя в SITE:** источник `public.children.title`; стандарт — ровно 2 слова `ShortFirstName LastName`; иное число слов — нестандартное имя, сохранять как есть. SQL NULL/пусто/пробелы = «имя отсутствует».
> - **Имя в CRM:** смарт-процесс Bitrix24 «Дети» (`entityTypeId=135`); `title` = `LastName FirstName Patronymic` (отчество необязательно); отдельные поля `last_name/first_name/patronymic`; отсутствие отчества в SITE допустимо; краткая форма SITE может отличаться; существенное противоречие title↔UF должно выявляться и НЕ давать незаметно положительную оценку.
> - **Поиск:** для стандартного имени автоматический поиск; нестандартный формат сам по себе не основание отказа; формировать несколько вариантов, объединять без потери кандидатов, разные CRM ID — отдельные результаты; доп. словам нельзя автоматически назначать роль отчества; ручной поиск — резерв.
> - **Дата рождения:** SITE UTC → календарная дата Europe/Moscow; CRM — календарное значение; несовпадение/отсутствие даты само по себе не скрывает карточку; жёсткий фильтр по дате требует отдельного согласования.
> - **Сценарий SITE-first:** ID SITE → SITE-запись → автоматический поиск CRM → кандидаты → выбор → проверка пары → сохранение. Решение о выборе/сохранении принимает сотрудник; связь не создаётся автоматически. Внутренние коды matcher — технические.
