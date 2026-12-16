# Фактическое состояние Client Matcher

Актуально на 2026-12-16. [Дорожная карта](roadmap.md) · [Полный журнал пакетов](archive/PROJECT_STATUS-history.md)

## Текущий фокус

Реализован сценарий SITE-first: сотрудник вводит ID записи сайта, backend загружает запись и автоматически ищет кандидатов в Bitrix; кандидаты ранжируются с учётом даты рождения как tie-break, выбор и сохранение связи остаются за сотрудником. Последние закрытые продуктовые пакеты: `fix-csv-site-fullname` (CSV SITE сохраняет исходный `title` в `FullName`), `fix-assessment-name-safety` (перестановка ролей, разделение алиасов «Александр/Александра», `RuleVersion=4`), `show-crm-details-in-saved-links` (ФИО и дата рождения Bitrix в списке связей).

Apply change `fix-site-candidate-loss` выполнен Codex 2026-12-16 (пункты 1–2; пункт 3 — вариант A, отдельно). Verify: независимый координатор — 987 passed по ключевым пакетам, полный прогон исполнителя — 1421 passed / 8 skipped; независимый Code Review — READY (после закрытия M-1 adapter-тестами Bitrix/CSV). Stage 0 snapshot `983405…` не менялся. Спецификации синхронизированы, change заархивирован (`2026-12-16-fix-site-candidate-loss`), задачи закрыты; commit/push выполнены. Затем — эксплуатационные замеры на реальном Bitrix24 (задача 5.3 и различение `е/ё`, фильтрация UF даты рождения).

## OpenSpec

Активных changes нет. `fix-site-candidate-loss` заархивирован 2026-12-16 (`openspec/changes/archive/2026-12-16-fix-site-candidate-loss`), delta-спецификация синхронизирована в `openspec/specs/site-first-candidate-search/spec.md`. Остальные завершённые changes заархивированы 2026-12-15 (включая `improve-bitrix-fallback-on-weak-selective`, `expand-given-name-search`, `direct-postgres-production-connectivity` и `bitrix24-crm-adapter`); `openspec validate --all --strict` проходит — **13 passed / 0 failed**.

- `improve-bitrix-fallback-on-weak-selective`: задача 5.3 закрыта по решению владельца 2026-12-15; реальный эксплуатационный замер на Bitrix24 в этой сессии не выполнялся и остаётся задокументированным остаточным риском.
- `expand-given-name-search`: задача 5.2 формально закрыта как перенесённая в fallback change.
- AI-спеки `independent-agent-review` и `shared-agent-guidance` синхронизированы 2026-12-15 (архивный change `2026-12-15-sync-agent-infrastructure-specs`).

## Подтверждённые проверки (последние)

- Backend (пакет 10): `go test -count=1 ./...` — 1391 passed, 8 skipped, 0 failed; `go vet ./...`, `go build ./...`, `gofmt -l` — чисто; `-race` по затронутым пакетам — 551 passed. 8 skipped — инфраструктурные PostgreSQL/PgBouncer/production тесты.
- Frontend (пакеты 8–9): `npm run typecheck`, `npm run lint`, `npm run test` — 335 passed, `npm run build`; `npm run api:types` запускался дважды.
- OpenSpec: `openspec validate --all --strict` — 13 passed / 0 failed после архивации; `git diff --check` — чисто.
- Реальный Bitrix24, production PostgreSQL/PgBouncer и реальный браузер в этих пакетах не проверялись; браузерные ограничения 320 px/200% и screen reader остаются открытыми.

## Риски и ограничения

- Карточки CRM без UF сохраняют прежнее direct-поведение (возможен `ready` при переставленном SITE); слабая локальная оценка может оставлять пару в автоматическом списке для ручной проверки.
- `client-matcher-mockup-live-search.html` объявлен историческим артефактом; источник компоновки — реализация и статус.
- `openspec/specs/frontend-app/spec.md` имеет отложенный долг синхронизации с реализацией (терминология и подписи); нужен отдельный frontend-change.
- AI-инфраструктура: 2026-12-15 обновлены skills/reviewer/контекст/review-pack/Makefile/CI, проектные определения агентов и roadmap (история в `docs/archive/roadmap-history.md`); добавлено доверие проекта в Codex config; AI-спеки синхронизированы. Permissions координатора сохранены по решению владельца (принятый остаточный риск: чтение секретов/данных в рабочем окружении должно ограничиваться физически; глобальные секреты и версии плагинов остаются задачей владельца).

## Следующий шаг

1. Следующий пакет в новой сессии: эксплуатационные замеры Bitrix24 (fallback-резерв — остаточный риск после задачи 5.3, различение `е/ё`, фильтрация UF даты рождения, распределение карточек на дату). До запуска на реальном портале владелец предоставляет защищённое окружение/входной файл диагностики и подтверждает логирование/допуск; отчёт — только агрегаты, без имён/ID/ответов/секретов. Решение о дополнительном поиске по дате рождения — только после замеров.
2. Отдельно по решению владельца: синхронизация `frontend-app` с фактическим UI и отдельный change по пункту 3 (сохранение найденных кандидатов при таймауте/ошибке декодирования следующей страницы) при необходимости.
