# HANDOFF — краткая передача

Этот файл больше не дублирует историю и локальные пути. Актуальное состояние проекта — [docs/PROJECT_STATUS.md](PROJECT_STATUS.md) и [docs/roadmap.md](roadmap.md). Полная история пакетов и старый handoff от 2026-12-14 — в [docs/archive/](archive/).

Для чистой сессии: прочитай `AGENTS.md`, `docs/PROJECT_STATUS.md`, `docs/roadmap.md`, применимые `rules/`, выполни preflight (`git status`, ветка, HEAD, diff) и не перезаписывай пользовательские изменения. Commit, push, Sync specs и Archive — только по отдельному решению владельца.

## Состояние на 2026-12-22 (после коммитов)

- Ветка `main`, HEAD `c1fd526`. В рабочем дереве — незакоммиченная **4.2a** (5 файлов, +113/−5). В корне остаются посторонние untracked владельца (`CLIENT_MATCHER_DOCKER.md`, `client-matcher-measurements-handoff.md`, `docs/scout-baseline-*.txt`, `примеры.md`) — не трогать.
- Закрыты и закоммичены: **4.1** (`9db1fbf`), **4.3** (`f246b48`), AI-инфраструктура (`a96d694`, `a0bcd06`). **4.2a** закрыта 2026-12-22, но не закоммичена.
- Независимое GLM-ревью 4.1, 4.3 и 4.2a — READY WITH NOTES, подтверждённых дефектов нет. `openspec validate --all --strict` — 16 passed / 0 failed (прогон до 4.2a).
- **Executor** — постоянный OpenCode-субагент `executor` (DeepSeek V4.1 Flash) + резерв `executor-fallback`; координатор делегирует через `task`. Sandbox-режим (`~/.config/opencode/bin/run-executor.sh`) — необязательный. Commit/push остаются за владельцем.
- **Открыто:** **4.2b** (воркер обнаружения и wiring), Gates 1–4 change `site-driven-linking`, Sync/Archive (по запросу владельца), commit/push 4.2a.

## Следующий пакет: 4.2b — воркер обнаружения и wiring (Apply)

Читать: `openspec/changes/site-driven-linking/tasks.md` п. 4.2, `design.md` (§ про lease/generation, baseline/курсор/сверку, shutdown), `AGENTS.md`, `backend/AGENTS.md`, `rules/architecture.md`, `rules/data-safety.md`, `rules/testing.md`, `docs/site-discovery-diagnostics.md`.

Уже готово (использовать, не переписывать): `config.Discovery` (13 полей, включая `MaxBaselineIDs` и инварианты), `ports.SiteDiscoveryReader` + read-only PostgreSQL-адаптер, `ports.DiscoveryRepo` + `PGLinkRepo` (`Acquire/Read/Initialize/AcceptPage/Release/RecordDiscoveryError`, `ErrDiscoveryStateMissing`, `ErrLeaseLost`), таблицы из пакета 2.

Инварианты из design: короткие транзакции с lease/generation, внешние чтения вне транзакции OD, старый владелец с истёкшей lease не пишет даже при запоздалом ответе, достаточно одного глобального lease при `WORKER_CONCURRENCY=1`.

Контракт 4.2b, зафиксированный координатором после ревью 4.2a:
- сервис в `application/services`: baseline при первом включении (`ReadBaselineSnapshot` с `MaxBaselineIDs`); если `IDsComplete=false` или `RowCount` выше лимита — инициализация не выполняется, воркер останавливается с фиксированным логом до решения владельца; начальный курсор `(initial_max_created_at, initial_max_id)` допустим только под полным baseline-набором;
- один проход = до 20 страниц по `BatchSize`, затем пауза `Interval`; перекрытие — отдельный ключ страницы в памяти, монотонный курсор не откатывает; сверка по `ReadIDPage` включая диапазон ниже `initial_max_id`, верхняя граница — текущий `max(id)`, старт не чаще `ReconciliationInterval`, завершение фиксирует `last_reconciled_at` и очищает reconcile-курсоры;
- lease на проход (`DISCOVERY_LEASE`), проход ограничен `DISCOVERY_TIMEOUT`, продление не требуется; `ErrLeaseLost` → проход прекращается; `AcceptPage` всегда получает актуальный reconcile-прогресс из состояния в памяти (иначе SQL обнулит его);
- ошибки источника → `RecordDiscoveryError` с существующей категорией; логи только с фиксированными полями, без ID/имён/дат;
- wiring в `cmd/server` для direct и production, запуск после успешных миграций, переиспользование существующих пулов; graceful shutdown: остановка воркера и ожидание горутины до закрытия пулов, в production — отдельный shutdown-stage; при `DISCOVERY_ENABLED=false` воркер не создаётся.

Проверки 4.2b (минимум): тесты двух экземпляров/lease, рестарта, простоя, одинаковых timestamps, позднего коммита в окне и вне окна, ID ниже `baseline_max_id`, сбоя до/после commit, массовой вставки, остановки; интеграционные на синтетической PostgreSQL (`ReadDiscovery` sentinel, сохранение reconcile-прогресса при принятии основной страницы); регрессия ручного потока при выключенном флаге; `gofmt`/`build`/`vet`/`go test -count=1 ./...`/`-race` по затронутым пакетам/`git diff --check`/`openspec validate --all --strict`; независимое GLM-ревью по diff и фрагментам контекста.

## Остаточные ограничения, которые нельзя терять

- Запуск приложения с включённым discovery не проверялся; реальные SITE/Bitrix24 и production PostgreSQL не запускались.
- Дефолт `DISCOVERY_MAX_BASELINE_IDS=500000` не подтверждён фактическим объёмом SITE — проверить до рабочего включения.
- Gates 1–4: положительную автозапись в рабочем контуре не включать без свидетельств владельца на стенде.
