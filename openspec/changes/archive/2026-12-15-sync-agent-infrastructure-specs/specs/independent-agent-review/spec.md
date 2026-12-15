# Spec Delta

## MODIFIED Requirements

### Requirement: Модели и делегирование
Инфраструктура SHALL использовать закреплённые владельцем роли: координатор DeepSeek V4.1 Flash 1017 (OpenCode), исполнитель GPT-6.2 Sol (Codex CLI, reasoning medium, ручной запуск владельцем), независимый reviewer GLM 5.4 (OpenCode subagent `reviewer` и `frontend-reviewer`, reasoning medium, read-only), архитектор GPT-6.3 Astra (OpenCode subagent `architect`). Субагенты исполнителя SHALL использовать `gpt-6-luna` с reasoning high, максимум два одновременно и без вложенного делегирования. Родитель SHALL отвечать за архитектуру, задачи, интеграцию, проверки и результат; предположения SHALL отличаться от требований. Автоматический мост между OpenCode и Codex CLI и динамический маршрутизатор моделей NOT вводятся.

#### Scenario: Полный контракт
- **WHEN** разрешено делегирование
- **THEN** субагент получает цель, типы, инварианты, ограничения, граничные значения, scope и критерии результата; родитель проверяет результат

## RENAMED Requirements

- FROM: `### Requirement: Независимый Claude review`
- TO: `### Requirement: Независимый review`

## MODIFIED Requirements

### Requirement: Независимый review
Plan Review и Code Review SHALL выполняться независимым read-only reviewers: `reviewer` для backend/API/domain и `frontend-reviewer` для frontend. Оба SHALL работать только по переданному координатором самодостаточному материалу (diff, фрагменты контекста, требования, результаты проверок), без чтения репозитория, запуска git/команд, загрузки skills (`skill: deny`), редактирования и вложенного делегирования; им ограничивается число шагов. Review SHALL быть обязательным для архитектуры, business logic, API, DB, безопасности, matching и AI-инфраструктуры; тривиальные локальные/documentation изменения допускают проверки координатора и исполнителя. Материал готовится детерминированно, в том числе через `make review-pack`; Sync, Archive, commit и push остаются отдельными действиями по решению владельца.

#### Scenario: Отчёт или недоступность
- **WHEN** запускается review
- **THEN** отчёт содержит findings, severity, файл/строку, сценарий, влияние, минимальное исправление, выполненные/пропущенные проверки и ограничения; недоступность reviewer сообщается без имитации review и с открытым gate
