# Proposal: Синхронизировать AI-спецификации с действующей инфраструктурой

## Why

Спецификации `independent-agent-review` и `shared-agent-guidance` описывают прежнюю схему: Claude review (Haiku/Sonnet), `gpt-6.1-sol`, загрузку skills reviewer-агентами и отсутствие проектных определений Coordinator/Architect. Фактическая схема уже использует GLM 5.4 reviewer с встроенной read-only процедурой и `skill: deny`, GPT-6.2 Sol исполнителя, GPT-6.3 Astra Architect и проектные определения в `.opencode/agents/`. Расхождение вводит в заблуждение будущих агентов и reviewer.

## What Changes

- Обновить требования `independent-agent-review`: актуальное распределение моделей и делегирования, независимый read-only review через OpenCode subagent `reviewer`/`frontend-reviewer` без загрузки skills и без доступа к репозиторию, сохранить требования Wellflow Collector без изменений.
- Обновить `shared-agent-guidance`: канонические skills в `.agents/skills`, проектные определения агентов в `.opencode/agents/`, шесть команд как тонкие адаптеры, reviewer-процедуры встроены в определения агентов, OpenSpec workflow и защита данных сохраняются.
- Не менять product-спецификации, backend/frontend, контракты и поведение приложения.

## Capabilities

### New Capabilities

Нет.

### Modified Capabilities

- `independent-agent-review`: модели/делегирование и независимый review.
- `shared-agent-guidance`: общие инструкции/skills и сохранение OpenCode-адаптеров.

## Impact

- OpenSpec: `specs/independent-agent-review/spec.md`, `specs/shared-agent-guidance/spec.md`.
- Документация и конфигурация агентов уже обновлены в инфраструктурном пакете; продуктовый код не меняется.
