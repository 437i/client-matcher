# Фактическое состояние Client Matcher

Актуально на 2026-12-16. [Дорожная карта](roadmap.md) · [Полный журнал пакетов](archive/PROJECT_STATUS-history.md)

## Текущий фокус

Реализован сценарий SITE-first: сотрудник вводит ID записи сайта, backend загружает запись и автоматически ищет кандидатов в Bitrix; кандидаты ранжируются с учётом даты рождения как tie-break, выбор и сохранение связи остаются за сотрудником. Последние закрытые продуктовые пакеты: `fix-csv-site-fullname` (CSV SITE сохраняет исходный `title` в `FullName`), `fix-assessment-name-safety` (перестановка ролей, разделение алиасов «Александр/Александра», `RuleVersion=4`), `show-crm-details-in-saved-links` (ФИО и дата рождения Bitrix в списке связей).

Apply change `fix-site-candidate-loss` выполнен Codex 2026-12-16 (пункты 1–2; пункт 3 — вариант A, отдельно). Verify: независимый координатор — 987 passed по ключевым пакетам, полный прогон исполнителя — 1421 passed / 8 skipped; независимый Code Review — READY (после закрытия M-1 adapter-тестами Bitrix/CSV). Stage 0 snapshot `983405…` не менялся. Спецификации синхронизированы, change заархивирован (`2026-12-16-fix-site-candidate-loss`), задачи закрыты; commit/push выполнены. Затем — эксплуатационные замеры на реальном Bitrix24 (задача 5.3 и различение `е/ё`, фильтрация UF даты рождения).

Активный change `bitrix24-operational-measurements` реализован Codex 2026-12-16: безопасная телеметрия поиска, проба фильтра UF даты, протокол замеров и документация. Verify координатора: целевые пакеты — 714 passed, race — 714 passed, tagged-диагностика — 188 passed; `openspec validate` и `git diff --check` успешны; независимый Code Review — READY WITH NOTES. Задачи 1.1–3.4 и 4.1–4.2 закрыты; 4.3 (закрытие/реальные замеры владельцем) и 4.4 (отчёт пилота в `docs/` при завершении пакета) открыты. Реальные запросы к Bitrix24/БД не выполнялись.

## OpenSpec

Активных завершённых изменений нет. Активный change `bitrix24-operational-measurements` (реализация и Code Review завершены; ожидают реальных замеров владельцем и закрытия задач 4.3–4.4). `fix-site-candidate-loss` заархивирован 2026-12-16 (`openspec/changes/archive/2026-12-16-fix-site-candidate-loss`), delta-спецификация синхронизирована в `openspec/specs/site-first-candidate-search/spec.md`. Остальные завершённые changes заархивированы 2026-12-15 (включая `improve-bitrix-fallback-on-weak-selective`, `expand-given-name-search`, `direct-postgres-production-connectivity` и `bitrix24-crm-adapter`); `openspec validate --all --strict` проходит — **14 passed / 0 failed**.

- `improve-bitrix-fallback-on-weak-selective`: задача 5.3 закрыта по решению владельца 2026-12-15; реальный эксплуатационный замер на Bitrix24 в этой сессии не выполнялся и остаётся задокументированным остаточным риском.
- `expand-given-name-search`: задача 5.2 формально закрыта как перенесённая в fallback change.
- AI-спеки `independent-agent-review` и `shared-agent-guidance` синхронизированы 2026-12-15 (архивный change `2026-12-15-sync-agent-infrastructure-specs`).

## Подтверждённые проверки (последние)

- Backend (пакет 10): `go test -count=1 ./...` — 1391 passed, 8 skipped, 0 failed; `go vet ./...`, `go build ./...`, `gofmt -l` — чисто; `-race` по затронутым пакетам — 551 passed. 8 skipped — инфраструктурные PostgreSQL/PgBouncer/production тесты.
- Frontend (пакеты 8–9): `npm run typecheck`, `npm run lint`, `npm run test` — 335 passed, `npm run build`; `npm run api:types` запускался дважды.
- OpenSpec: `openspec validate --all --strict` — 14 passed / 0 failed (включая активный `bitrix24-operational-measurements`); `git diff --check` — чисто. Change `bitrix24-operational-measurements`: тесты 714 passed, race 714 passed, tagged-диагностика 188 passed; независимый Code Review READY WITH NOTES.
- Реальный Bitrix24, production PostgreSQL/PgBouncer и реальный браузер в этих пакетах не проверялись; браузерные ограничения 320 px/200% и screen reader остаются открытыми.

## Риски и ограничения

- Карточки CRM без UF сохраняют прежнее direct-поведение (возможен `ready` при переставленном SITE); слабая локальная оценка может оставлять пару в автоматическом списке для ручной проверки.
- Реальные эксплуатационные замеры Bitrix24 для `bitrix24-operational-measurements` ещё не выполнялись: протокол и инструменты готовы, но сбор телеметрии/диагностика требуют действий владельца в защищённом окружении (без `sudo`, Docker через `--context rootless`); отчёт пилота scout в `docs/scout-baseline-bitrix24-operational-measurements.txt` создаётся только при завершении пакета.
- `client-matcher-mockup-live-search.html` объявлен историческим артефактом; источник компоновки — реализация и статус.
- `openspec/specs/frontend-app/spec.md` имеет отложенный долг синхронизации с реализацией (терминология и подписи); нужен отдельный frontend-change.
- AI-инфраструктура: 2026-12-15 обновлены skills/reviewer/контекст/review-pack/Makefile/CI, проектные определения агентов и roadmap (история в `docs/archive/roadmap-history.md`); добавлено доверие проекта в Codex config; AI-спеки синхронизированы. Permissions координатора сохранены по решению владельца (принятый остаточный риск: чтение секретов/данных в рабочем окружении должно ограничиваться физически; глобальные секреты и версии плагинов остаются задачей владельца).

## Следующий шаг

1. Завершить пакет `bitrix24-operational-measurements`: владелец выполняет согласованные реальные замеры Bitrix24 по `docs/bitrix24-measurements.md` (телеметрия INFO в production-окне, `bitrix-anomalies`, проба даты), оформляет агрегированный отчёт без персональных данных и принимает отдельные решения по fallback/резерву, `expandTypos`, `е/ё` и поиску по дате. После закрытия задач/пакета — синхронизация спецификации, архивация change и отчёт пилота scout в `docs/` (отдельно, по решению владельца).
2. Отдельно по решению владельца: синхронизация `frontend-app` с фактическим UI и отдельный change по пункту 3 (сохранение найденных кандидатов при таймауте/ошибке декодирования следующей страницы) при необходимости.
