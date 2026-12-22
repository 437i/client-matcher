# Инструкции для AI-агентов проекта

## Главный принцип

Сначала изучай фактический код и текущее состояние Git, затем предлагай изменения. Не делай выводы только по README, старым сообщениям или предположениям. Не начинай массовое редактирование до понимания зависимостей и сценария.

Отвечай пользователю на русском языке. Комментарии в коде добавляй только там, где они объясняют нетривиальное решение; не переписывай существующий стиль без необходимости.

## Продуктовые принципы

В начале работы прочитай [обязательные продуктовые принципы](rules/product-principles.md). Применяй их при разработке, проектировании, UX-аудите, ревью и тестировании. При существенных изменениях отрази оценку по этим принципам в существующих артефактах задачи. Для независимого ревью включай [обязательный фрагмент задания](docs/agent-workflow.md#обязательный-фрагмент-задания-на-независимое-ревью).

Для задач по разбору имени, поиску, оценке пары, API и пользовательскому сценарию прочитай [правила предметной области](rules/domain.md).

## Дорожная карта и статус

Перед продолжением разработки читай docs/roadmap.md и docs/PROJECT_STATUS.md. Долгосрочную последовательность и критерии готовности бери из roadmap, актуальные факты и gates — из PROJECT_STATUS. Не меняй порядок этапов без явного решения пользователя. Обновляй PROJECT_STATUS на границах этапов и после проверок/review. Наличие кода не означает завершённость этапа.

## О проекте

- Репозиторий: `github.com/437i/client-matcher`.
- Go-модуль backend: `github.com/437i/client-matcher/backend`.
- Go module находится в `backend/go.mod`; минимальная заявленная версия проекта — Go 1.26.1.
- Backend — Gin REST API.
- CRM читается из синтетического CSV локально или Bitrix24 в production. Оба адаптера относятся к outbound и отделены от OD. Сайт читается из CSV или отдельной PostgreSQL. Доступны direct + csv, direct + postgres и production-direct + postgres. [Адаптер Bitrix24](docs/bitrix24-adapter.md) · [Руководство production](docs/production.md)
- Собственная PostgreSQL приложения хранит связи `crm_id` ↔ `site_id` и аудит ручного подтверждения в той же строке.
- Frontend находится в frontend/ (React + TypeScript + Vite); backend-задачи не должны менять frontend без прямого требования.
- Не смешивай адаптеры внешних источников с хранилищем связей приложения.

## Обязательный порядок работы

1. Выполни `git status --short` и изучи существующий diff. Не перезаписывай незакоммиченные изменения пользователя.
2. Для новой задачи изучи релевантные маршруты, handlers, DTO, services, ports, domain и adapters. Для многофайловой или архитектурной задачи сначала составь короткий план.
3. Для изменений, затрагивающих несколько слоёв или новый функциональный сценарий, используй OpenSpec и review gates по docs/agent-workflow.md: Explore → Propose → Plan Review → User Approval → Apply → Verify → Code Review → Fix/Re-verify → Close. Sync/Archive — отдельно по запросу. Не создавай OpenSpec change для тривиальной правки одного файла.
4. Сохраняй текущие соглашения и минимальный объём изменений. Не проводи несвязанный рефакторинг.
5. После изменений запусти подходящие проверки. Чётко разделяй выполненные и не выполненные проверки; не утверждай, что непроверенный Docker или тест успешно работает.
6. В конце перечисли изменённые файлы, причины, проверки и оставшиеся риски.

## Защита данных и операций

- CSV проекта и fixtures подтверждены пользователем как синтетические и допустимы. Не добавляй реальные клиентские данные; происхождение неизвестных экспортов уточняй до чтения.
- Не читай `.env`, `.env.*` (кроме явно безопасного `.env.example`), credentials, токены и секреты.
- Не отправляй исходные данные, персональные данные, секреты или содержимое пользовательских файлов во внешние сервисы.
- Не выполняй `git push`, `git reset --hard`, `git clean`, `docker compose down -v`, удаление Docker volumes или очистку Docker без отдельного прямого разрешения пользователя.
- Не выполняй commit самостоятельно, если пользователь явно не попросил.
- Не меняй исходные данные, внешние CSV-файлы и миграции без прямого требования.

## Правила и дополнительные инструкции

Перед работой с Go-кодом соблюдай `backend/AGENTS.md` и `rules/go.md`.
Для архитектуры используй `rules/architecture.md`; для HTTP-контракта — `rules/api-contract.md`; для тестов — `rules/testing.md`; для данных — `rules/data-safety.md`.
Для специальных задач загружай подходящий skill из `.agents/skills/`.

## Frontend

- Frontend исходники размещаются в `frontend/`; приложение уже собрано, его соглашения описаны в `frontend/AGENTS.md`.
- Для frontend соблюдай `rules/frontend.md` и `frontend/AGENTS.md`.
- Backend OpenAPI (`backend/openapi/swagger.yaml`) — единственный источник истины для клиентских endpoint/DTO/status types.
- Frontend не должен дублировать backend matching logic или менять существующий API contract ради удобства UI.
- Для многофайловых frontend-задач используй существующий OpenSpec change workflow.
- CSV проекта и fixtures подтверждены пользователем как синтетические и допустимы. Не добавляй реальные клиентские данные; происхождение неизвестных экспортов уточняй до чтения.
- Контроль доступа в приложении не реализован. Ограничение доступа к production-развёртыванию с реальными данными обеспечивает ответственная команда деплоя. Публичное развёртывание с реальными данными без соответствующей инфраструктурной защиты небезопасно.

## Frontend UX for fund staff

- The frontend is used by staff with mixed and often low computer confidence. Treat `rules/non-technical-ux.md` as mandatory product requirements.
- Optimise for clarity, confidence and error prevention, not for developer convenience or visual novelty.
- Use plain Russian, visible input labels, familiar action text, one clear next step, a review of both records before saving and a persistent save confirmation.
- Preserve user work on failure. Explain errors and safe next steps without technical jargon.
- Require a novice-style heuristic walkthrough and WCAG 2.2 AA-oriented accessibility checks. Never claim actual user research without representative staff sessions.

## Модели и делегирование

Роли закреплены владельцем проекта:

- **Idea-analyst** — Claude Opus 5.5 (`wellflow-claude-standart/claude-opus-5-5`), глобальный primary-агент OpenCode `idea-analyst` (`~/.config/opencode/agents/idea-analyst.md`). Проверяет идею и готовит approved brief до координатора и OpenSpec. Владелец вручную выбирает замену `wellflow-openai-standart/gpt-6.2-sol` или резерв второго уровня `wellflow-china/glm-5.4`. GPT-6.3 Astra исключён из основных замен. Промпт, протокол и формат brief сохраняются при переключении. Агент не пишет код, не создаёт OpenSpec-артефакты, не составляет детальный план задач, не выполняет commit/push и production-операции.
- **Координатор** — DeepSeek V4.1 Flash 1017 в OpenCode: планирование, декомпозиция, постановка задач, проверка результатов, организация независимого ревью, выбор следующего шага, минимальное закрытие задач OpenSpec после положительного review.
- **Исполнитель** — GPT-6.2 Sol в Codex CLI: gpt-6.2-sol, reasoning medium. Субагенты Codex: gpt-6-luna, reasoning high; максимум 2 одновременно, вложенные субагенты запрещены. Задание передаётся в Codex вручную владельцем; автоматического моста между OpenCode и Codex CLI нет.
- **Executor (постоянный)** — DeepSeek V4.1 Flash (`opencode/deepseek-v4.1-flash-free`), глобальный primary-агент OpenCode `executor` (`~/.config/opencode/agents/executor.md`). Запускается только через `~/.config/opencode/bin/run-executor.sh <package-dir>` в sandbox (`~/.config/opencode/executor.sb`): рабочая копия — отдельный git clone в `~/Desktop/github/client-matcher-worktrees/`, запись только внутри него, чтение секретов и путей `/Users/alexfisher` вне разрешённых запрещено, сеть — только провайдер `:443` и localhost, shell разрешён для сборки/тестов, `git commit/push/remote/reset/clean` и `docker` запрещены. Fallback `wellflow-china/deepseek-v4.1-flash-1214` разрешён владельцем (sandbox-home ссылается на глобальный конфиг; риск принят), каждый fallback фиксируется в отчёте. Пакеты executor — один слой, ограниченный список файлов, замороженный контракт. Координатор независимо повторяет проверки и организует GLM-ревью; commit/push остаются за владельцем.
- **Независимый reviewer** — GLM 5.4 (OpenCode subagent `reviewer`), reasoning effort medium по умолчанию, read-only, без редактирования и вложенных агентов. Работает только по переданному в задании готовому `git diff` и фрагментам контекстных файлов; читать репозиторий, запускать git/тесты/команды ему запрещено. Для frontend используется subagent `frontend-reviewer` на GLM 5.4 с теми же ограничениями; он доступен координатору через `task`, а также может запускаться владельцем через `/audit-frontend` или отдельную сессию.
- **Architect** — GPT-6.3 Astra (OpenCode subagent `architect`): независимая архитектурная консультация при планировании значимых изменений, спорных решений и сомнений. Для рутинных, простых и узких задач не привлекается, если только не возникла неоднозначная ситуация без очевидного решения. Не реализует код и не заменяет независимого reviewer.

Владелец может начать с проверки идеи. Путь к brief по умолчанию — `docs/ideas/<YYYY-MM-DD>-<slug>.md`. Координатор принимает только `approved` после явного утверждения владельцем. Черновик `draft` координатору не передаётся. Судьбу оставшихся черновиков решает владелец.

Весь код, включая frontend, реализует исполнитель в Codex или постоянный executor в sandbox, если владелец не решил иначе; выбор исполнителя фиксируется в задании.

Контракт задачи исполнителя: цель, типы данных, инварианты, ограничения, граничные значения, область изменения, критерии результата. Предположения нельзя выдавать за требования. Пересекающиеся изменения выполняются последовательно. Субагенты исполнителя не являются независимым ревью.

Независимое review обязательно для архитектуры, business logic, API, DB, безопасности, matching и инфраструктуры; для тривиальных локальных/documentation изменений достаточно проверок координатора и исполнителя. Процедура: docs/agent-workflow.md. Динамический маршрутизатор моделей не добавляется.
