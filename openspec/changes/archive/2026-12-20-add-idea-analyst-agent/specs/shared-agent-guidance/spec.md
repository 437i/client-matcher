# Spec Delta

## MODIFIED Requirements

### Requirement: Проектные определения агентов
Проектные определения агентов SHALL версионироваться в `.opencode/agents/`: `coordinator`, `architect`, `reviewer`, `frontend-reviewer`, `scout`; глобальный primary-агент `idea-analyst` SHALL размещаться в `~/.config/opencode/agents/idea-analyst.md` как согласованное исключение. Проектные skills SHALL соответствовать текущему контракту и не дублировать устаревшие сценарии.

#### Scenario: Воспроизводимость ролей
- **WHEN** сессия OpenCode запускается в репозитории
- **THEN** проектные определения ролей загружаются из `.opencode/agents/`, глобальный `idea-analyst` — из `~/.config/opencode/agents/idea-analyst.md`, а глобальными остаются только провайдеры, локальные настройки, защищённые подключения и этот согласованный агент

#### Scenario: Проектные уточнения idea-analyst
- **WHEN** проектные инструкции уточняют путь brief, состав специалистов или локальные ограничения idea-analyst
- **THEN** агент применяет эти уточнения, не меняя глобальный проектно-независимый промпт
