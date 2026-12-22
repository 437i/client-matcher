# HANDOFF — краткая передача

Этот файл больше не дублирует историю и локальные пути. Актуальное состояние проекта — [docs/PROJECT_STATUS.md](PROJECT_STATUS.md) и [docs/roadmap.md](roadmap.md). Полная история пакетов и старый handoff от 2026-12-14 — в [docs/archive/](archive/).

Для чистой сессии: прочитай `AGENTS.md`, `docs/PROJECT_STATUS.md`, `docs/roadmap.md`, применимые `rules/`, выполни preflight (`git status`, ветка, HEAD, diff) и не перезаписывай пользовательские изменения. Commit, push, Sync specs и Archive — только по отдельному решению владельца.

## Состояние на 2026-12-22 (после коммитов)

- Ветка `main`, HEAD `000d92d` (4.2b закоммичена `7ebad6f`, затем docs `000d92d`). В рабочем дереве — незакоммиченная **5.1** (`application/services/case_processing.go` + тесты, `ports/matching_repo.go`, `postgres/cases.go` + интеграционный тест, `cmd/server/{main,production_runtime,shutdown}.go`, `tasks.md` п. 5.1 `[x]`, обновлены `PROJECT_STATUS.md`/`HANDOFF.md`) и отдельная правка правил выбора исполнителя (`AGENTS.md`, `docs/agent-workflow.md`). В корне остаются посторонние untracked владельца (`CLIENT_MATCHER_DOCKER.md`, `client-matcher-measurements-handoff.md`, `docs/scout-baseline-*.txt`, `примеры.md`) — не трогать.
- Закрыты и закоммичены: **4.1** (`9db1fbf`), **4.3** (`f246b48`), **4.2a** (`e0ad180`, `c2ede70`), **4.2b** (`7ebad6f`), AI-инфраструктура (`a96d694`, `a0bcd06`). **5.1** закрыта 2026-12-22, не закоммичена.
- Независимое GLM-ревью 4.1, 4.3, 4.2a, 4.2b, **5.1** — READY WITH NOTES, подтверждённых дефектов не осталось (в 5.1 M1/M3 и L-замечания проверены координатором, M2 — остаточный риск до рабочего включения). Координатор по 5.1: `gofmt`/`build`/`vet` ok, `go test -count=1 ./...` — 1710 passed, `-race` — 372 passed, PostgreSQL 18.2 интеграция PASS, `git diff --check` чисто.
- **Executor** — постоянный OpenCode-субагент `executor` (`opencode/deepseek-v4.1-flash-free`, окно 200k) + резерв `executor-fallback` (`wellflow-china/deepseek-v4.1-flash-1214`, окно 1M); обязательное правило: крупные задачи, которые могут выйти за 200k, делегировать fallback. Sandbox-режим (`~/.config/opencode/bin/run-executor.sh`) — необязательный. Commit/push остаются за владельцем.
- **Открыто:** **5.2** (HTTP дел), Gates 1–4 change `site-driven-linking`, Sync/Archive (по запросу владельца), commit/push 5.1 и правки правил.

## Следующий пакет: 5.2 — HTTP дел (plan/contract)

Читать: `openspec/changes/site-driven-linking/tasks.md` п. 5.2 и раздел 5, `design.md` (HTTP-контракт, список/детали/повтор, безопасные ошибки), `AGENTS.md`, `backend/AGENTS.md`, `rules/architecture.md`, `rules/domain.md`, `rules/api-contract.md`, `rules/data-safety.md`, `rules/testing.md`.

Уже готово: `CaseService`/`CaseRepo` (5.1), `DiscoveryService` и воркер 4.2, `ClientSearchService`, `ports.SiteReader`, `PGLinkRepo` (`GetCase`/`ListCases` маппят `ErrCaseNotFound`), wiring case-воркера. Пакет 5.2 — HTTP `GET /api/v1/matching-cases`, `GET /api/v1/matching-cases/{site_id}`, `POST /api/v1/matching-cases/{site_id}/retry-search`, OpenAPI/parity, без автопоиска/сохранения; контракт утвердить до Apply.

## Остаточные ограничения, которые нельзя терять

- Запуск приложения с включённым discovery не проверялся; реальные SITE/Bitrix24 и production PostgreSQL не запускались.
- Дефолт `DISCOVERY_MAX_BASELINE_IDS=500000` не подтверждён фактическим объёмом SITE — проверить до рабочего включения.
- 4.2b: при объёме окна перекрытия > 20×BatchSize перекрытие усекается (есть warn-лог), полнота обеспечивается сверкой по ID; `IDsComplete=false` виден только в логе; первая сверка стартует сразу после инициализации; после сбоя прохода ожидание полное `Interval` без backoff.
- 5.1: `DISCOVERY_TIMEOUT=30s` покрывает внутренний лимит поиска Bitrix24 12s, но общий для discovery и case-воркера — при уменьшении настройки обработка дел может преждевременно уходить в retry; нет троттлинга/cooldown между делами при непрерывной очереди и приоритета интерактивных поисков (M2, устранить до рабочего включения/в 7.x).
- Gates 1–4: положительную автозапись в рабочем контуре не включать без свидетельств владельца на стенде.
