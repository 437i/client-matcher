# HANDOFF — краткая передача

Этот файл больше не дублирует историю и локальные пути. Актуальное состояние проекта — [docs/PROJECT_STATUS.md](PROJECT_STATUS.md) и [docs/roadmap.md](roadmap.md). Полная история пакетов и старый handoff от 2026-12-14 — в [docs/archive/](archive/).

Для чистой сессии: прочитай `AGENTS.md`, `docs/PROJECT_STATUS.md`, `docs/roadmap.md`, применимые `rules/`, выполни preflight (`git status`, ветка, HEAD, diff) и не перезаписывай пользовательские изменения. Commit, push, Sync specs и Archive — только по отдельному решению владельца.

## Состояние на 2026-12-22 (после коммитов)

- Ветка `main`, HEAD `c2ede70` (4.2a: `e0ad180` код, `c2ede70` docs). В рабочем дереве — незакоммиченная **4.2b** (3 файла `cmd/server` + 3 новых файла `services`/`postgres`, `tasks.md` п. 4.2 отмечен `[x]`, обновлены `PROJECT_STATUS.md`/`HANDOFF.md`). В корне остаются посторонние untracked владельца (`CLIENT_MATCHER_DOCKER.md`, `client-matcher-measurements-handoff.md`, `docs/scout-baseline-*.txt`, `примеры.md`) — не трогать.
- Закрыты и закоммичены: **4.1** (`9db1fbf`), **4.3** (`f246b48`), **4.2a** (`e0ad180`, `c2ede70`), AI-инфраструктура (`a96d694`, `a0bcd06`). **4.2b** закрыта 2026-12-22, не закоммичена.
- Независимое GLM-ревью 4.1, 4.3, 4.2a, 4.2b — READY WITH NOTES, подтверждённых дефектов не осталось (M1/L1/L2/L3/L4/L6 исправлены и перепроверены координатором). `openspec validate --all --strict` — 16 passed / 0 failed.
- **Executor** — постоянный OpenCode-субагент `executor` (DeepSeek V4.1 Flash) + резерв `executor-fallback`; координатор делегирует через `task`. Sandbox-режим (`~/.config/opencode/bin/run-executor.sh`) — необязательный. Commit/push остаются за владельцем.
- **Открыто:** **5.1** (обработка дел), Gates 1–4 change `site-driven-linking`, Sync/Archive (по запросу владельца), commit/push 4.2b.

## Следующий пакет: 5.1 — обработка дела (plan/contract)

Читать: `openspec/changes/site-driven-linking/tasks.md` п. 5.1 и раздел 5, `design.md` (раздел про состояния дел, повторы, backoff, `manual_only`, отсутствие автозаписи на этом этапе), `AGENTS.md`, `backend/AGENTS.md`, `rules/architecture.md`, `rules/domain.md`, `rules/data-safety.md`, `rules/testing.md`.

Уже готово: `ports.CaseRepo`/`MatchingCase`/`CaseResult`/`CaseFilter` и PostgreSQL-реализация из пакета 2, `DiscoveryService` и воркер 4.2 (создаёт дела `pending`), `ClientSearchService` (поиск кандидатов по title SITE), `ports.SiteReader`, `config.Discovery` (`MaxAttempts`, `BackoffBase`, `BackoffMax`).

Контракт 5.1 должен быть утверждён координатором до Apply (на момент handoff не составлен): захват `pending`/`retry_wait` с lease/generation, чтение актуальной записи SITE по ID, пользовательский поиск по title, классификация (`no_candidates`, `insufficient_data`, `needs_review`, `retry_wait`/`search_failed`), ограниченный снимок кандидатов/счётчики/полнота, ограниченные повторы и backoff, различение ошибки источника и пустого поиска, `manual_only` после передачи, без автозаписи; частичный поиск сохраняет прежних кандидатов; повторная обработка не сбрасывает `linked`/`manual_only`; `no_candidates` только после завершённого поиска.

## Остаточные ограничения, которые нельзя терять

- Запуск приложения с включённым discovery не проверялся; реальные SITE/Bitrix24 и production PostgreSQL не запускались.
- Дефолт `DISCOVERY_MAX_BASELINE_IDS=500000` не подтверждён фактическим объёмом SITE — проверить до рабочего включения.
- 4.2b: при объёме окна перекрытия > 20×BatchSize перекрытие усекается (есть warn-лог), полнота обеспечивается сверкой по ID; `IDsComplete=false` виден только в логе; первая сверка стартует сразу после инициализации; после сбоя прохода ожидание полное `Interval` без backoff.
- Gates 1–4: положительную автозапись в рабочем контуре не включать без свидетельств владельца на стенде.
