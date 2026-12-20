# shared-agent-guidance Specification

## Purpose
Обеспечивает единые инструкции, проектные skills и адаптеры CLI для Codex, Claude и OpenCode, сохраняя OpenSpec workflows и правила безопасной работы с данными.

## Requirements

### Requirement: Общие инструкции и skills
Проект SHALL использовать `AGENTS.md` как общий источник инструкций, минимальный `CLAUDE.md` импорт и `.agents/skills` как канонический каталог проектных skills; совместимые каталоги CLI MAY использовать ссылки на `.agents/skills`. OpenSpec workflows SHALL сохраняться.

#### Scenario: Доступ трёх CLI
- **WHEN** CLI загружает safe-go-change, backend-review, openapi-swagger, frontend-implementation, frontend-review или frontend-ux
- **THEN** он получает общую процедуру и references через штатный каталог или ссылку; доступность проверяется CLI либо файловой проверкой с указанным ограничением

### Requirement: Проектные определения агентов
Проектные определения агентов SHALL версионироваться в `.opencode/agents/`: `coordinator`, `architect`, `reviewer`, `frontend-reviewer`, `scout`; глобальный primary-агент `idea-analyst` SHALL размещаться в `~/.config/opencode/agents/idea-analyst.md` как согласованное исключение. Проектные skills SHALL соответствовать текущему контракту и не дублировать устаревшие сценарии.

#### Scenario: Воспроизводимость ролей
- **WHEN** сессия OpenCode запускается в репозитории
- **THEN** проектные определения ролей загружаются из `.opencode/agents/`, глобальный `idea-analyst` — из `~/.config/opencode/agents/idea-analyst.md`, а глобальными остаются только провайдеры, локальные настройки, защищённые подключения и этот согласованный агент

#### Scenario: Проектные уточнения idea-analyst
- **WHEN** проектные инструкции уточняют путь brief, состав специалистов или локальные ограничения idea-analyst
- **THEN** агент применяет эти уточнения, не меняя глобальный проектно-независимый промпт

### Requirement: Сохранение команд OpenCode
Шесть commands (`audit-diff`, `audit-frontend`, `frontend-propose`, `swagger-docs`, `verify-backend`, `verify-frontend`) SHALL сохранять имена и назначение. Verify-команды SHALL использовать `make backend-check`/`make frontend-verify`, review-команды SHALL использовать переданный материал или `make review-pack`. Proposal SHALL сохранять авторизацию Apply; frontend SHALL считаться существующим.

#### Scenario: Адаптеры
- **WHEN** вызывается planning, verify или review
- **THEN** команда соблюдает scope и использует актуальный контракт проекта

### Requirement: Reviewer-адаптеры
`reviewer` и `frontend-reviewer` SHALL работать по встроенной read-only процедуре без загрузки skills. Им запрещено читать репозиторий и запускать команды; команды review не требуют от reviewer самостоятельного чтения репозитория или загрузки skills.

#### Scenario: Review без skills
- **WHEN** вызывается `audit-diff` или `audit-frontend`
- **THEN** процедура уже встроена в prompt агента, а материал передаётся в задании

### Requirement: Практическая защита данных
Инструкции и permissions SHALL допускать синтетические CSV проекта, запрещать публикацию секретов, реальные клиентские данные и destructive Git. Credentials SHALL NOT читаться без необходимости; глобальные настройки SHALL сохраняться.

#### Scenario: Synthetic fixture
- **WHEN** тест использует подтверждённые синтетические данные
- **THEN** расширение CSV не запрещает тест; секреты и реальные данные не включаются в отчёт или Git
