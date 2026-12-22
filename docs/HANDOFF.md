# HANDOFF — краткая передача

Этот файл больше не дублирует историю и локальные пути. Актуальное состояние проекта — [docs/PROJECT_STATUS.md](PROJECT_STATUS.md) и [docs/roadmap.md](roadmap.md). Полная история пакетов и старый handoff от 2026-12-14 — в [docs/archive/](archive/).

Для чистой сессии: прочитай `AGENTS.md`, `docs/PROJECT_STATUS.md`, `docs/roadmap.md`, применимые `rules/`, выполни preflight (`git status`, ветка, HEAD, diff) и не перезаписывай пользовательские изменения. Commit, push, Sync specs и Archive — только по отдельному решению владельца.

## Состояние на 2026-12-22 (после коммитов)

- Ветка `main`, HEAD `a0bcd06`. Незакоммиченных изменений проекта нет; в корне остаются посторонние untracked владельца (`CLIENT_MATCHER_DOCKER.md`, `client-matcher-measurements-handoff.md`, `docs/scout-baseline-*.txt`, `примеры.md`) — не трогать.
- Закрыты и закоммичены: **4.1** (`9db1fbf`, порт `SiteDiscoveryReader` + read-only PostgreSQL-адаптер), **4.3** (`f246b48`, `DiscoveryConfig` и валидация), AI-инфраструктура (`a96d694`, `a0bcd06`: бриф пилота, роль executor).
- Независимое GLM-ревью 4.1 и 4.3 — READY WITH NOTES, подтверждённых дефектов нет. `openspec validate --all --strict` — 16 passed / 0 failed.
- **Executor** — постоянный OpenCode-субагент `executor` (DeepSeek V4.1 Flash) + резерв `executor-fallback`; координатор делегирует через `task`. Sandbox-режим (`~/.config/opencode/bin/run-executor.sh`) — необязательный. Commit/push остаются за владельцем.
- **Открыто:** 4.2 (воркер), Gates 1–4 change `site-driven-linking`, Sync/Archive (по запросу владельца), push. 4.2 Apply не начинался, допуск на Apply владельцем не выдан.

## Следующий пакет: 4.2 — воркер обнаружения (plan-first)

Читать: `openspec/changes/site-driven-linking/tasks.md` п. 4.2, `design.md` (§ про lease/generation, baseline/курсор/сверку, конфигурацию), `AGENTS.md`, `backend/AGENTS.md`, `rules/architecture.md`, `rules/data-safety.md`, `rules/testing.md`.

Предлагаемое разбиение (обсудить с владельцем до Apply):
- **4.2a — хранилище и порты:** baseline/курсор/перекрытие/сверка, lease с владельцем и `generation`/`revision`, атомарное принятие страницы в `pending` с продвижением прогресса, монотонный курсор + отдельный ключ страницы, полная сверка всех видимых ID с baseline-множеством (включая диапазон ниже `initial_max_id`), верхний предел прохода.
- **4.2b — воркер и wiring:** сервис в `application/services`, запуск и `graceful shutdown` в `cmd/server`, wiring после успешных миграций, переиспользование существующих пулов и клиентов, логи без ПДн.

Инварианты из design: короткие транзакции с `FOR UPDATE SKIP LOCKED`/CAS, внешние HTTP-вызовы вне транзакции, старый владелец с истёкшей lease не пишет даже при запоздалом ответе, достаточно одного глобального lease при `WORKER_CONCURRENCY=1`, перекрытие не откатывает монотонный курсор, при выключенном `DISCOVERY_ENABLED` ручной поток не меняется, если baseline-множество получить нельзя — обнаружение останавливается до решения владельца.

Уже готово для 4.2: `config.Discovery` (все параметры и дефолты), `ports.SiteDiscoveryReader` + `SiteDiscoveryRepo` (keyset, baseline-снимок), таблицы `site_discovery`/baseline/`matching_cases`/`matching_events` из пакета 2.

Проверки 4.2 (минимум): тесты двух экземпляров/lease, рестарта, простоя, одинаковых timestamps, позднего коммита в окне и за его пределами, ID ниже `baseline_max_id`, сбоя до/после commit, массовой вставки, остановки; при выключенном флаге — регрессия ручного потока; `gofmt`/`build`/`vet`/`go test -count=1 ./...`/`git diff --check`/`openspec validate --all --strict`; независимое GLM-ревью по diff и фрагментам контекста.

## Остаточные ограничения, которые нельзя терять

- Запуск приложения с включённым/выключенным discovery не проверялся (`Config.Discovery` пока никем не читается); реальные SITE/Bitrix24 и production PostgreSQL не запускались.
- Инварианты между параметрами (`Overlap`/`Lease`/`ReconciliationInterval`) не закреплены — учесть в 4.2, когда появится потребитель.
- Gates 1–4: положительную автозапись в рабочем контуре не включать без свидетельств владельца на стенде.
