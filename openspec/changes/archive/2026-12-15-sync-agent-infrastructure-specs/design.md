# Design: Синхронизация AI-спецификаций

## Решение

Привести две устаревшие инфраструктурные спецификации к фактически действующей схеме, не затрагивая продуктовые capability-спецификации.

## Источник истины

- `AGENTS.md`, `docs/agent-workflow.md`, `docs/PROJECT_STATUS.md`.
- `.opencode/agents/{coordinator,architect,reviewer,frontend-reviewer}.md`.
- `.agents/skills/` и `.opencode/commands/`.
- `Makefile`, `.github/workflows/ci.yml`, `.codex/config.toml`, `.codex/rules/default.rules`.

## Границы

- Wellflow Collector и его требования к точности, приватности и тестам сохраняются без изменений.
- Требования к защите синтетических данных и destructive-операциям сохраняются.
- Sync/Archive выполняются только для этого инфраструктурного change; продуктовые активные changes не архивируются.
