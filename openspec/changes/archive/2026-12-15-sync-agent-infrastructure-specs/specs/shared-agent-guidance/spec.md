# Spec Delta

## MODIFIED Requirements

### Requirement: Общие инструкции и skills
Проект SHALL использовать `AGENTS.md` как общий источник инструкций, минимальный `CLAUDE.md` импорт и `.agents/skills` как канонический каталог проектных skills; совместимые каталоги CLI MAY использовать ссылки на `.agents/skills`. Проектные определения агентов SHALL версионироваться в `.opencode/agents/` (`coordinator`, `architect`, `reviewer`, `frontend-reviewer`). OpenSpec workflows SHALL сохраняться. Проектные skills SHALL соответствовать текущему контракту и не дублировать устаревшие сценарии.

#### Scenario: Доступ трёх CLI
- **WHEN** CLI загружает safe-go-change, backend-review, openapi-swagger, frontend-implementation, frontend-review или frontend-ux
- **THEN** он получает общую процедуру и references через штатный каталог или ссылку; доступность проверяется CLI либо файловой проверкой с указанным ограничением

### Requirement: Сохранение OpenCode
Шесть commands (`audit-diff`, `audit-frontend`, `frontend-propose`, `swagger-docs`, `verify-backend`, `verify-frontend`) и четыре проектных определения агентов SHALL сохранять имена и назначение. `reviewer` и `frontend-reviewer` SHALL работать по встроенной read-only процедуре без загрузки skills; verify-команды SHALL использовать `make backend-check`/`make frontend-verify`, review-команды SHALL использовать переданный материал или `make review-pack`. Proposal SHALL сохранять авторизацию Apply; frontend SHALL считаться существующим.

#### Scenario: Адаптеры
- **WHEN** вызывается planning, verify или review
- **THEN** команда соблюдает scope и использует актуальный контракт проекта; review не требует от reviewer самостоятельного чтения репозитория или загрузки skills
