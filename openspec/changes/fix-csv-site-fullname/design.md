# Design

## Context

См. `proposal.md` — Why. Текущее состояние проверено по коду на HEAD `a3175a0`:

- `backend/internal/adapters/outbound/site/csv/repo.go`: `parseRow` читает поля `id`, `title`, `birthday`; вызывает `shared.ParseTitle(f[1])` и возвращает `client.SiteClient{ID, Birthday, UnstructuredName, ShortName, LastName}` без `FullName`.
- `backend/internal/adapters/outbound/csvutil/reader.go`: `ReadFile` настраивает `csv.Reader` с `TrimLeadingSpace = true` и для каждой записи выполняет `strings.TrimSpace` над каждым полем. Это общий ридер для CRM CSV и SITE CSV; CRM CSV ожидает текущее поведение. Без изменения ридера `FullName: f[1]` получил бы уже обрезанный title и не сохранил бы пробелы.
- `backend/internal/domain/client/site_client.go`: `SiteClient.FullName` документирован как исходный SITE title с пробелами.
- `backend/internal/adapters/outbound/site/postgres/repo.go`: `buildSite` записывает `title.String` дословно в `result.FullName` (SQL NULL оставляет `""`) и только затем вызывает `shared.ParseTitle(result.FullName)`.
- `backend/internal/application/services/client_search.go`: `SearchSiteCandidates` читает SITE через `SiteReader`, берёт `query := siteClient.FullName`; при пустом результате `TokenizeSearchQuery` возвращает `not_performed` с причиной `no_searchable_name` или `query_too_short`.
- Потребители `SiteClient.FullName` в коде:
  - `ClientSearchService.SearchSiteCandidates` (`services/client_search.go`) — исходная строка поиска CRM; без неё CSV-поиск не выполняется.
  - `token_hmac.go` — поле `site.full_name` в fingerprint assessment token; изменение влияет на свежесть оценки/сохранения.
  - `handlers/dto.go` `siteClientFullName` (TrimSpace с fallback на parsed-компоненты) — `GET /api/v1/site-clients/{id}`, `site_client` в `GET /api/v1/site-clients/{id}/candidates` и `POST /api/v1/link-assessments` (`assessment_handler.go`), а также колонка `site_full_name` в `GET /api/v1/links/export.csv` (`link_csv.go`).
  - `matcher.Assess` напрямую использует parsed-компоненты SITE (`ShortName`, `LastName`, `UnstructuredName`, `Birthday`), а не raw `FullName`; оценка меняется только через fingerprint токена.
  - Существующие HTTP-тесты с настоящими CSV-адаптерами (`newTestServer`: `TestGetSiteClient`, `TestCreateListAndExport`, где assessment получает токен через `POST /link-assessments`, затем сохраняет связь и экспортирует CSV) уже покрывают этих потребителей на обычных title; их нужно прогнать и при необходимости дополнить.
- Спецификация `site-first-candidate-search` требует дословную запись title в `FullName` только для адаптера PostgreSQL.
- `TestStage0FullDataset` в `crm/csv` читает CSV SITE, но проверяет `ShortName+" "+LastName` и вызывает `CRMReader.Search` напрямую строкой `row[1]`, поэтому дефект `FullName` не воспроизводит.

## Goals / Non-Goals

**Goals:**
- В CSV-режиме SITE заполнять `SiteClient.FullName` исходным `title` дословно до вызова `shared.ParseTitle`.
- Сохранить существующий разбор `ShortName`/`LastName`/`UnstructuredName`, поведение PostgreSQL и CRM CSV без изменений.
- Подтвердить сквозным тестом с настоящими CSV-адаптерами SITE и CRM, что `SearchSiteCandidates` получает исходное имя и возвращает кандидатов.
- Устранить расхождение CSV и PostgreSQL в составе fingerprint оценки.
- Сохранить прежнюю терпимость CSV SITE к пробелам в `id`/`birthday`, заголовке, числу колонок и повреждённым строкам.

**Non-Goals:**
- Изменение `shared.ParseTitle`, правил нестандартных имён, поискового словаря, ранжирования, лимита 50/окна 200, резерва и бюджета.
- Изменение PostgreSQL SITE adapter и CSV CRM adapter/его формата.
- Изменение HTTP-контракта, OpenAPI, frontend, matching/assessment, сохранения связи и миграций.
- Другие находки аудита вне H5/B2.

## Domain Concepts

- **Исходное имя SITE.** Дословное значение `title` из источника SITE (поле CSV или `public.children.title`), включая пробелы; используется для поиска и fingerprint. Parser выделяет из него компоненты для оценки, не заменяя исходное значение.
- **CSV-режим SITE.** Локальный демонстрационный источник SITE, читающий `id,title,birthday`. Должен поддерживать тот же SITE-first сценарий и тот же смысл `FullName`, что и PostgreSQL-режим.
- **Сквозной тест адаптеров.** Тест, который создаёт синтетические CSV-файлы, читает их настоящими `CSVSiteRepo` и `CSVCRMRepo`, передаёт их в `ClientSearchService` и проверяет результат `SearchSiteCandidates` без подмены адаптеров моками.

## Decisions

### 1. Raw-чтение CSV для SITE без изменения поведения `ReadFile`

В `csvutil` добавить аддитивную возможность чтения полей без trim, например `ReadFileRaw(path, header)` (выделить общую внутреннюю функцию с флагом trim; `ReadFile` сохраняет текущее поведение `TrimLeadingSpace = true` + `strings.TrimSpace` для CRM CSV). Raw-режим:

- не включает `TrimLeadingSpace` и не выполняет `strings.TrimSpace` над полями данных;
- сохраняет прежнюю проверку заголовка (trim/BOM), проверку числа колонок, пропуск malformed-строк и фатальную обработку `csv.ErrQuote`.

`site/csv` вызывает raw-чтение. В `parseRow`:

- `id` и `birthday` перед разбором trim'ятся явно (`strings.TrimSpace`), чтобы сохранить прежнюю терпимость CSV SITE к пробелам вокруг этих полей;
- исходный `f[1]` записывается в `FullName: f[1]` и передаётся в `shared.ParseTitle(f[1])`;
- остальные компоненты, ошибки и пропуск строк не меняются.

Это зеркалит `postgres.buildSite`: ведущие/конечные/повторяющиеся пробелы сохраняются в `FullName`; пустое поле даёт `FullName == ""`; строка только из пробелов сохраняется в `FullName`, но `ParseTitle` возвращает пустые компоненты (то же semantics «имя отсутствует», что в PostgreSQL и rules/domain.md).

### 2. Поведение parser и остальных компонентов не меняется

`UnstructuredName`, `ShortName`, `LastName`, `Birthday` и правило пропуска строк с некорректным `id`/`birthday` остаются прежними. `FullName` не используется для изменения parser-компонентов. Для нестандартных имён (`Одиночка`) поиск и отображение сохраняют действующие правила: пустой title и строка из пробелов дают `no_searchable_name`; односимвольное имя — `query_too_short`.

### 3. Влияние на поиск, fingerprint и отображение

- `SearchSiteCandidates` получает исходный `FullName` и передаёт его в `CRMReader.Search`, как и в PostgreSQL-режиме. Автоматический поиск в CSV-режиме начинает работать без изменения сервиса.
- `FullName` входит в fingerprint оценки; теперь fingerprint CSV-записи учитывает исходный title так же, как fingerprint PostgreSQL. Оценки и токены, выданные в локальном CSV-режиме до изменения, при сохранении после обновления считаются устаревшими (`assessment_stale`) и требуют повторной проверки — это безопасно и согласно с механикой токенов. Персистентного хранилища токенов нет.
- HTTP `full_name` и `site_full_name` в CSV export используют `siteClientFullName` с `TrimSpace` по краям; теперь CSV-отображение соответствует PostgreSQL: исходный порядок и внутренние пробелы title, без ведущих/конечных пробелов. Fallback на parsed-компоненты остаётся для записей с пустым `FullName`. Для обычных тестовых title (`Иван Иванов` и др.) результат не меняется.
- `POST /link-assessments` возвращает `site_client` с тем же trimmed `full_name`; сам matching использует parsed-компоненты, поэтому меняется только fingerprint через исходный `FullName`.

### 4. Тестовый план (test-first)

1. `csvutil`: добавить минимальные юнит-тесты raw-чтения и сохранения прежнего trim-поведения `ReadFile` (поля с ведущими/конечными/повторяющимися пробелами, пустое поле, заголовок/BOM, число колонок/повреждённая строка в объёме, достаточном для сохранения существующего контракта).
2. `site/csv/repo_test.go`: проверки `FullName` — дословное сохранение title с пробелами, пустой title → `""`, строка только из пробелов сохраняется в `FullName` при пустых parser-компонентах, нестандартное имя; `id`/`birthday` с окружающими пробелами по-прежнему разбираются; `ShortName`/`LastName`/`UnstructuredName` не меняются. До реализации новые ожидания `FullName` падают по ожидаемой причине.
3. Сквозной тест с настоящими CSV SITE и CRM адаптерами и `services.NewClientSearchService` (например, `backend/internal/adapters/outbound/site/csv/repo_e2e_test.go`):
   - синтетические временные `site.csv` и `crm.csv`; SITE title с пробелами по краям и CRM-карточка, пригодная для поиска;
   - вызов `SearchSiteCandidates` по ID SITE;
   - ожидание `search_status=completed`, непустых `candidates` с ожидаемым CRM ID и `result.SiteClient.FullName`, равного исходному raw title (с пробелами);
   - отдельный кейс пустого/пробельного SITE title → `not_performed/no_searchable_name` без вызова CRM;
   - моки адаптеров не используются. До реализации тест должен падать из-за `not_performed`/`no_searchable_name`.
4. HTTP-тесты с настоящими CSV-адаптерами:
   - `GET /api/v1/site-clients/{id}/candidates` для SITE title с ведущими/конечными пробелами возвращает 200 `completed`, `site_client.full_name` обрезан по краям, кандидаты присутствуют; это проверяет DTO и реальный CSV-путь, а не моки `TestSearchSiteCandidatesHTTP`;
   - HTTP-кейс для SITE title только из пробелов подтверждает `site_client.full_name == ""` после TrimSpace и fallback;
   - CSV export `site_full_name` с реальными CSV-адаптерами и заранее сохранённой связью подтверждает обрезку краевых пробелов (если существующий `TestCreateListAndExport` не покрывает title с краевыми пробелами — добавить утверждение/кейс).
5. Прогнать существующие тесты с реальными CSV SITE: `router_test.go` (`TestGetSiteClient`, `TestSearch`, `TestCreateListAndExport` с assessment token, links, export), `repo_dataset_test.go`, HTTP/assessment/OpenAPI parity-тесты; при необходимости скорректировать только ожидания, противоречащие исправленному поведению, отдельно обосновав это в отчёте.
6. Порядок test-first: сначала добавить новые/изменённые ожидания тестов (site/csv, сквозной сервисный, HTTP/export), убедиться, что они падают именно из-за пустого `FullName`/`not_performed`, и только затем реализовать raw-чтение и заполнение `FullName`. Тестовая причина падения не должна быть связана с токенизацией CRM CSV (N5).

Расположение сквозного теста: рядом с CSV SITE adapter (например, `backend/internal/adapters/outbound/site/csv/repo_e2e_test.go`) с импортом настоящих адаптеров `crm/csv` и `services`; цикл импортов не возникает, так как non-test `crm/csv` не импортирует `site/csv`.

Условие остановки:

- если raw-режим CSV неожиданно меняет разбор заголовка, повреждённых строк или допустимых пробелов в `id`/`birthday`, не расширять изменения самостоятельно сверх согласованного scope — остановиться и вернуться к Plan Review/владельцу;
- если сквозной тест падает не из-за пустого `SiteClient.FullName`, а из-за особенностей токенизации запроса с краевыми пробелами в CSV CRM `Search`, остановиться и вернуться к Plan Review/владельцу; CSV CRM search не менять.

## Risks / Trade-offs

- **Изменение fingerprint локальных CSV-оценок.** Токены, выданные до обновления, станут устаревшими; это ожидаемое следствие приведения к PostgreSQL и не требует миграции.
- **Raw-режим csvutil.** Новый режим добавляется аддитивно; существующий `ReadFile` для CRM CSV не меняется (сохраняется pin-тест на `TrimLeadingSpace = true` и `strings.TrimSpace` всех полей). Общие правила проверки заголовка, числа колонок и malformed-строк переиспользуются.
- **Пробел перед открывающей кавычкой в SITE CSV (N1).** В текущем `ReadFile` `TrimLeadingSpace = true` позволяет строке вида `1, "Иван Иванов",2010-01-01` распознать закавыченное поле. В raw-режиме `TrimLeadingSpace = false`, поэтому поле начинается с пробела и не распознаётся как закавыченное (вероятный `bare quote` или литеральные кавычки). Это осознанное ограничение raw-режима: локальный SITE CSV не должен содержать пробел перед открывающей кавычкой; `LazyQuotes` и специальная обработка без отдельного решения не добавляются. Фактический исход обоих режимов фиксируется юнит-тестом `csvutil`; при неожиданном изменении — stop condition и возврат к Plan Review/владельцу.
- **Изменение отображаемого `full_name` в CSV-режиме.** Для title с необычными пробелами/порядком теперь отдаётся исходный title с trim по краям вместо склейки parsed-компонентов; соответствует правилам и PostgreSQL. Проверяется существующими HTTP-тестами и новым HTTP-тестом с реальными CSV.
- **Регрессия парсера.** `FullName` не подаётся в parser иначе, чем раньше; `shared.ParseTitle` не меняется. Существующие тесты `TestSiteRepo`/`TestStage0FullDataset` должны остаться зелёными.
- **Ограничение теста.** Сквозной тест использует только синтетические CSV и локальные адаптеры; реальные PostgreSQL/Bitrix24 не проверяются и не входят в scope.

## Verification

- Backend из `backend/`: `go test -count=1 ./...`, `go vet ./...`, `go build ./...`, `go test -race ./internal/adapters/outbound/csvutil ./internal/adapters/outbound/site/csv ./internal/adapters/outbound/crm/csv ./internal/application/services ./internal/adapters/inbound/http`, `gofmt -l` по изменённым Go-файлам.
- Из корня: `git diff --check`, `openspec validate fix-csv-site-fullname --strict`, `openspec validate --all --strict`.
- Функциональные проверки: CSV SITE `FullName` сохраняет исходный title (включая пробелы), пустую строку и строку из пробелов; сквозной тест с реальными CSV SITE/CRM даёт `completed` с кандидатами; HTTP `/site-clients/{id}/candidates` с реальными CSV обрезает `full_name` по краям и возвращает кандидатов; существующие тесты SITE-first/HTTP/assessment/links/export/OpenAPI проходят без изменения контракта.
- Сверка с `rules/product-principles.md`: в CSV-режиме автоматический поиск работает, кандидаты не теряются, выбор и сохранение остаются явными, новых подтверждений/полей нет.

## Open Questions

Нет: scope и ожидаемое поведение подтверждены владельцем; способ сохранения raw title в CSV выбран с учётом подтверждённого поведения `csvutil.ReadFile`.
