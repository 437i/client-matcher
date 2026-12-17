# Фактическое состояние Client Matcher

Актуально на 2026-12-17. [Дорожная карта](roadmap.md) · [Полный журнал пакетов](archive/PROJECT_STATUS-history.md)

## Текущий фокус

Реализован сценарий SITE-first: сотрудник вводит ID записи сайта, backend загружает запись и автоматически ищет кандидатов в Bitrix; кандидаты ранжируются с учётом даты рождения как tie-break, выбор и сохранение связи остаются за сотрудником. Последние закрытые продуктовые пакеты: `fix-csv-site-fullname` (CSV SITE сохраняет исходный `title` в `FullName`), `fix-assessment-name-safety` (перестановка ролей, разделение алиасов «Александр/Александра», `RuleVersion=4`), `show-crm-details-in-saved-links` (ФИО и дата рождения Bitrix в списке связей).

Apply change `fix-site-candidate-loss` выполнен Codex 2026-12-16 (пункты 1–2; пункт 3 — вариант A, отдельно). Verify: независимый координатор — 987 passed по ключевым пакетам, полный прогон исполнителя — 1421 passed / 8 skipped; независимый Code Review — READY (после закрытия M-1 adapter-тестами Bitrix/CSV). Stage 0 snapshot `983405…` не менялся. Спецификации синхронизированы, change заархивирован (`2026-12-16-fix-site-candidate-loss`), задачи закрыты; commit/push выполнены. Затем — эксплуатационные замеры на реальном Bitrix24 (задача 5.3 и различение `е/ё`, фильтрация UF даты рождения).

Change `bitrix24-operational-measurements` реализован Codex 2026-12-16: безопасная телеметрия поиска, проба фильтра UF даты, протокол замеров и документация. Verify координатора: целевые пакеты — 714 passed, race — 714 passed, tagged-диагностика — 188 passed; `openspec validate` и `git diff --check` успешны; независимый Code Review — READY WITH NOTES. Задачи 1.1–4.4 закрыты. Владелец выполнил пилотные замеры на реальном Bitrix24; итоговый агрегированный отчёт — `docs/bitrix24-measurements-report.md`: этап 1 (14 поисков SITE-first: 13 completed, 1 timeout; p50 493,5 мс; N мал), этап 2 (два парных прогона `е/ё`, один целевой), этап 3 (контроль фильтра UF-даты: тип `date`, RFC3339, дневной диапазон PASS), этап 4 (4 single-candidate контроля 4/4 match; 4 COMPLETE многокандидатные фрагментные строки: 57 полученных карточек, 3 match, 54 different, 0 missing/invalid; широкий прогон INCOMPLETE исключён). Поведение поиска по итогам пилота не меняется. Приложение ещё не выпущено; пострелизное окно телеметрии — отдельный следующий шаг. Спецификация синхронизирована в `openspec/specs/bitrix24-operational-measurements/spec.md`, change заархивирован (`openspec/changes/archive/2026-12-17-bitrix24-operational-measurements`), задачи закрыты; commit/push выполнены.

## OpenSpec

Активных changes нет. `bitrix24-operational-measurements` синхронизирован в `openspec/specs/bitrix24-operational-measurements/spec.md` и заархивирован 2026-12-17 (`openspec/changes/archive/2026-12-17-bitrix24-operational-measurements`), задачи 1.1–4.4 закрыты. `fix-site-candidate-loss` заархивирован 2026-12-16 (`openspec/changes/archive/2026-12-16-fix-site-candidate-loss`), delta-спецификация синхронизирована в `openspec/specs/site-first-candidate-search/spec.md`. Остальные завершённые changes заархивированы 2026-12-15 (включая `improve-bitrix-fallback-on-weak-selective`, `expand-given-name-search`, `direct-postgres-production-connectivity` и `bitrix24-crm-adapter`); `openspec validate --all --strict` проходит — **14 passed / 0 failed**.

- `improve-bitrix-fallback-on-weak-selective`: задача 5.3 закрыта по решению владельца 2026-12-15; реальный эксплуатационный замер на Bitrix24 в этой сессии не выполнялся и остаётся задокументированным остаточным риском.
- `expand-given-name-search`: задача 5.2 формально закрыта как перенесённая в fallback change.
- AI-спеки `independent-agent-review` и `shared-agent-guidance` синхронизированы 2026-12-15 (архивный change `2026-12-15-sync-agent-infrastructure-specs`).

## Подтверждённые проверки (последние)

- Backend (пакет 10): `go test -count=1 ./...` — 1391 passed, 8 skipped, 0 failed; `go vet ./...`, `go build ./...`, `gofmt -l` — чисто; `-race` по затронутым пакетам — 551 passed. 8 skipped — инфраструктурные PostgreSQL/PgBouncer/production тесты.
- Frontend (пакеты 8–9): `npm run typecheck`, `npm run lint`, `npm run test` — 335 passed, `npm run build`; `npm run api:types` запускался дважды.
- OpenSpec: `openspec validate --all --strict` — 14 passed / 0 failed после архивации `bitrix24-operational-measurements`; `git diff --check` — чисто. Change `bitrix24-operational-measurements`: тесты 714 passed, race 714 passed, tagged-диагностика 188 passed; независимый Code Review READY WITH NOTES.
- Реальный Bitrix24, production PostgreSQL/PgBouncer и реальный браузер в этих пакетах не проверялись; браузерные ограничения 320 px/200% и screen reader остаются открытыми.

## Риски и ограничения

- Карточки CRM без UF сохраняют прежнее direct-поведение (возможен `ready` при переставленном SITE); слабая локальная оценка может оставлять пару в автоматическом списке для ручной проверки.
- Пилотные эксплуатационные замеры Bitrix24 для `bitrix24-operational-measurements` выполнены владельцем; отчёт — `docs/bitrix24-measurements-report.md`. Приложение ещё не выпущено (ожидается примерно через неделю): N этапа 1 мал, часть полей событий не сохранилась, поэтому нельзя менять fallback/резерв/`expandTypos`/поиск по дате по этим данным. После релиза нужен отдельный пострелизный замер production-телеметрии за согласованное окно; отчёт пилота scout сохранён в `docs/scout-baseline-bitrix24-operational-measurements.txt`.
- `client-matcher-mockup-live-search.html` объявлен историческим артефактом; источник компоновки — реализация и статус.
- `openspec/specs/frontend-app/spec.md` имеет отложенный долг синхронизации с реализацией (терминология и подписи); нужен отдельный frontend-change.
- AI-инфраструктура: 2026-12-15 обновлены skills/reviewer/контекст/review-pack/Makefile/CI, проектные определения агентов и roadmap (история в `docs/archive/roadmap-history.md`); добавлено доверие проекта в Codex config; AI-спеки синхронизированы. Permissions координатора сохранены по решению владельца (принятый остаточный риск: чтение секретов/данных в рабочем окружении должно ограничиваться физически; глобальные секреты и версии плагинов остаются задачей владельца).

## Следующий шаг

1. После релиза приложения (ожидается примерно через неделю) провести отдельный пострелизный замер production-телеметрии SITE-first по существующему событию `bitrix24: search measurement` за согласованное окно; затем принимать решения по fallback/резерву и `expandTypos`. До этого поведение поиска не менять. Направления 2–4 текущего пилота повторять только при новых вопросах.
2. Отдельно по решению владельца: синхронизация `frontend-app` с фактическим UI и отдельный change по пункту 3 (сохранение найденных кандидатов при таймауте/ошибке декодирования следующей страницы) при необходимости.
