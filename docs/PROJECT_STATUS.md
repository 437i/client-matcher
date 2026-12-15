# Фактическое состояние Client Matcher

Актуально на 2026-12-15. [Дорожная карта](roadmap.md) · [Полный журнал пакетов](archive/PROJECT_STATUS-history.md)

## Текущий фокус

Реализован сценарий SITE-first: сотрудник вводит ID записи сайта, backend загружает запись и автоматически ищет кандидатов в Bitrix; кандидаты ранжируются с учётом даты рождения как tie-break, выбор и сохранение связи остаются за сотрудником. Последние закрытые продуктовые пакеты: `fix-csv-site-fullname` (CSV SITE сохраняет исходный `title` в `FullName`), `fix-assessment-name-safety` (перестановка ролей, разделение алиасов «Александр/Александра», `RuleVersion=4`), `show-crm-details-in-saved-links` (ФИО и дата рождения Bitrix в списке связей).

Следующий продуктовый пакет (после инфраструктурных изменений): потери кандидатов без дополнительных запросов Bitrix — ранжирование/дата до обрезки окна 200, карточка с верным UF при конфликтующем title, потеря уже найденных кандидатов при таймауте/ошибке декодирования (аудит H2/H3/A8/B4). Затем — эксплуатационные замеры на реальном Bitrix24 (задача 5.3 и различение `е/ё`, фильтрация UF даты рождения).

## OpenSpec

Активных changes нет. Все завершённые changes заархивированы 2026-12-15 (включая `improve-bitrix-fallback-on-weak-selective`, `expand-given-name-search`, `direct-postgres-production-connectivity` и `bitrix24-crm-adapter`); `openspec validate --all --strict` проходит — **13 passed / 0 failed**.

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

1. Начать следующий незакрытый продуктовый пункт — потери кандидатов без дополнительных запросов Bitrix — через Explore → Propose → Plan Review → User Approval → Apply (Codex) → Verify → Code Review → Close.
2. Отдельно по решению владельца: commit/push изменений, реальные эксплуатационные замеры Bitrix24 (включая `е/ё` и фильтрацию UF даты рождения) и синхронизация `frontend-app` с фактическим UI.
