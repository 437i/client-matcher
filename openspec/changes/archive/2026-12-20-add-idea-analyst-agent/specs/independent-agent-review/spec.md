# Spec Delta

## ADDED Requirements

### Requirement: Роль и модель idea-analyst
Инфраструктура SHALL включать глобальный primary-агент OpenCode `idea-analyst` для проверки идей и подготовки approved brief до планирования и OpenSpec. Основная модель SHALL быть `wellflow-claude-standart/claude-opus-5-5`; заранее согласованная замена — `wellflow-openai-standart/gpt-6.2-sol`, резерв второго уровня — `wellflow-china/glm-5.4`. GPT-6.3 Astra SHALL NOT быть основной заменой idea-analyst. Переключение модели SHALL NOT менять промпт, протокол и формат brief.

#### Scenario: Закреплённая модель и замены
- **WHEN** настраивается или запускается idea-analyst
- **THEN** используется основная модель Claude Opus 5.5, а допустимые замены заранее зафиксированы; GPT-6.3 Astra остаётся архитектурным консультантом и не подменяет idea-analyst по умолчанию

#### Scenario: Переключение при нестабильности
- **WHEN** владелец переключает idea-analyst на заранее согласованную замену или резерв из-за нестабильности основной модели
- **THEN** агент продолжает работу с тем же промптом, протоколом и форматом brief; динамический маршрутизатор моделей не добавляется
