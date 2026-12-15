# Proposal: Восстановление автоматического поиска в CSV-режиме SITE

## Why

Аудит H5/B2 и проверка кода на HEAD `a3175a0` подтвердили дефект локального CSV-сценария SITE-first:

1. `backend/internal/adapters/outbound/site/csv/repo.go` (`parseRow`) разбирает `title` через `shared.ParseTitle`, но не заполняет `SiteClient.FullName`.
2. `ClientSearchService.SearchSiteCandidates` использует именно `SiteClient.FullName` как исходное имя для поиска и fingerprint. В CSV-режиме он пустой, поэтому поиск получает пустую строку и возвращает `search_status=not_performed`, `search_reason=no_searchable_name`, не обращаясь к CRM. Автоматический подбор кандидатов в демонстрационном CSV-режиме не работает.
3. PostgreSQL-адаптер SITE уже записывает `public.children.title` дословно в `FullName` до вызова parser. CSV-адаптер должен соответствовать этому же правилу и fingerprint.
4. Общий `csvutil.ReadFile` перед передачей полей адаптеру обрезает пробелы (`TrimLeadingSpace = true` и `strings.TrimSpace`), поэтому одного присваивания `FullName` недостаточно для сохранения исходного title с пробелами.
5. Дефект не был замечен тестами: существующий `TestStage0FullDataset` передаёт в `CRMReader.Search` сырую строку CSV, а не `SiteClient.FullName`, и не проверяет `FullName` у CSV-записи.

Production PostgreSQL этим дефектом не затронут.

## What Changes

- CSV-адаптер SITE SHALL получать исходные поля CSV без trim (через новую аддитивную возможность `csvutil`, не меняющую поведение существующего `ReadFile` для CRM CSV) и записывать исходное поле `title` дословно в `SiteClient.FullName` до вызова существующего `shared.ParseTitle`. Пустое поле даёт пустую строку; ведущие, конечные и повторяющиеся пробелы сохраняются. Строка только из пробелов сохраняется в `FullName`, но для parser и поиска означает отсутствие имени. `ShortName`, `LastName`, `UnstructuredName` и прежние правила parser не меняются; `id` и `birthday` по-прежнему разбираются с прежней терпимостью к пробелам.
- Поведение SITE PostgreSQL, поисковая стратегия, ранжирование, matching, оценка пары, подтверждение, сохранение, HTTP/OpenAPI и frontend не меняются.
- Добавляются:
  - юнит-тесты `FullName` и raw-чтения CSV;
  - сквозной тест с настоящими CSV-адаптерами SITE и CRM и `ClientSearchService.SearchSiteCandidates`: пригодный SITE title из CSV проходит автоматический поиск и даёт кандидатов вместо `not_performed/no_searchable_name`;
  - HTTP-проверка `/site-clients/{id}/candidates` с настоящими CSV-адаптерами и title с пробелами, подтверждающая обрезанное по краям отображение и наличие кандидатов.
- Обновляется требование спецификации `site-first-candidate-search` об исходном имени SITE: дословная запись title в `FullName` распространяется на CSV-адаптер, как и на PostgreSQL.

## Capabilities

### New Capabilities

Нет.

### Modified Capabilities

- `site-first-candidate-search`: исходный `title` SITE сохраняется в `SiteClient.FullName` для поиска и fingerprint в обоих адаптерах SITE (CSV и PostgreSQL); CSV-режим выполняет автоматический поиск кандидатов по исходному имени.

## Impact

- Backend: `backend/internal/adapters/outbound/csvutil/reader.go` (аддитивная функция/режим чтения raw без изменения `ReadFile`), `backend/internal/adapters/outbound/site/csv/repo.go`, тесты `csvutil`, `site/csv` (включая сквозной тест с реальными CSV-адаптерами SITE/CRM), HTTP-тест с реальными CSV-адаптерами, при необходимости существующие тесты, использующие CSV SITE.
- OpenSpec: новый change `fix-csv-site-fullname`, delta `site-first-candidate-search`.
- Документация: `docs/PROJECT_STATUS.md` по итогам Apply/Review.
- Не меняются: PostgreSQL SITE adapter, `shared.ParseTitle`, CRM CSV adapter и его формат, поисковая стратегия/бюджет/резерв, matching/assessment (кроме естественного включения исходного `FullName` в fingerprint CSV-записи), HTTP/OpenAPI-контракт, frontend, миграции.

## Product principles check

- Время до правильной сохранённой связи: в CSV-режиме система снова автоматически находит кандидатов по ID SITE, а не сразу показывает `not_performed`.
- Система берёт на себя надёжно выполнимую работу по поиску, но окончательный выбор и сохранение остаются за сотрудником; автоматическая связь не создаётся.
- Поиск получает исходное имя SITE целиком, поэтому потенциально подходящие кандидаты не теряются из-за пустого `FullName` или обрезанных пробелов.
- Новых полей интерфейса, предупреждений, подтверждений и ручных шагов нет; риск ошибочной связи не меняется.
