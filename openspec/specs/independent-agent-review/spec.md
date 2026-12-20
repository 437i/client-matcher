# independent-agent-review Specification

## Purpose
Определяет роли и модели AI-команды, правила независимого review и требования к точному сбору и проверке истории использования Wellflow с сохранением конфиденциальности ключей.

## Requirements

### Requirement: Модели и роли AI-команды
Инфраструктура SHALL использовать роли: координатор DeepSeek V4.1 Flash 1017 (OpenCode), исполнитель GPT-6.2 Sol (Codex CLI, reasoning medium, ручной запуск), reviewer GLM 5.4 (`reviewer`/`frontend-reviewer`, reasoning medium, read-only), архитектор GPT-6.3 Astra (`architect`). Динамический маршрутизатор моделей и автоматический мост OpenCode↔Codex NOT вводятся.

#### Scenario: Роли закреплены
- **WHEN** выполняется планирование, реализация или независимая проверка
- **THEN** используется закреплённая роль и модель; владелец передаёт задание Codex вручную

### Requirement: Делегирование исполнителя
Субагенты исполнителя SHALL использовать `gpt-6-luna` с reasoning high: максимум два одновременно, без вложенного делегирования. Родитель SHALL отвечать за архитектуру, задачи, интеграцию, проверки и результат; предположения SHALL отличаться от требований.

#### Scenario: Полный контракт
- **WHEN** разрешено делегирование
- **THEN** субагент получает цель, типы, инварианты, ограничения, граничные значения, scope и критерии результата; родитель проверяет результат

### Requirement: Независимый review
Plan Review и Code Review SHALL выполнять независимые read-only reviewers: `reviewer` для backend/API/domain и `frontend-reviewer` для frontend. Они SHALL работать только по переданному самодостаточному материалу, без чтения репозитория, запуска git/команд, загрузки skills, редактирования и вложенного делегирования; число шагов ограничивается.

#### Scenario: Изоляция reviewer
- **WHEN** запускается независимый review
- **THEN** reviewer не читает репозиторий, не запускает команды и не загружает skills; отсутствие материала отмечается как ограничение анализа

### Requirement: Обязательность и границы review
Review SHALL быть обязательным для архитектуры, business logic, API, DB, безопасности, matching и AI-инфраструктуры; тривиальные локальные/documentation изменения допускают проверки координатора и исполнителя. Материал готовится детерминированно, в том числе через `make review-pack`; Sync, Archive, commit и push остаются отдельными действиями по решению владельца.

#### Scenario: Отчёт или недоступность
- **WHEN** запускается review
- **THEN** отчёт содержит findings, severity, файл/строку, сценарий, влияние, минимальное исправление, выполненные/пропущенные проверки и ограничения; недоступность reviewer сообщается без имитации review и с открытым gate

### Requirement: Полная точная история Wellflow
Collector SHALL использовать Python standard library, GET https://api.wellflow.dev/v1/usage?limit=20 с cursor до null, Decimal для cost_cents, валидацию структуры, timeout, ограниченные retries 429/5xx/timeout и ошибки 401/403/JSON/schema/cursor. Ключ SHALL получаться из WELLFLOW_API_KEY, иначе OPENAI_API_KEY в CODEX_HOME/auth.json или ~/.codex/auth.json и SHALL NOT попадать в вывод, логи или snapshots.

#### Scenario: Snapshot
- **WHEN** все страницы получены
- **THEN** все записи включая дубликаты атомарно сохраняются вне Git отдельным snapshot в ~/Library/Application Support/client-matcher/wellflow-usage/; macOS каталог/файлы доступны только владельцу; неполный обход не публикуется как завершённый

### Requirement: Отчёт и тесты Collector
Collector SHALL агрегировать по модели, фильтровать [from, until), сохранять дробные cost_cents без долларов и выдуманных request_id. Тесты SHALL использовать unittest/mocks/temporary synthetic fixtures без сети/auth.

#### Scenario: Ошибки и точность
- **WHEN** проверяются пагинация, пустая история, дроби, дубликаты, повтор cursor, JSON/schema, timeout, 401/403, 429/5xx, отсутствие и утечка ключа
- **THEN** точность и дубликаты сохраняются, ошибки не публикуют snapshot и ключ не раскрывается

### Requirement: Роль и модель idea-analyst
Инфраструктура SHALL включать глобальный primary-агент OpenCode `idea-analyst` для проверки идей и подготовки approved brief до планирования и OpenSpec. Основная модель SHALL быть `wellflow-claude-standart/claude-opus-5-5`; заранее согласованная замена — `wellflow-openai-standart/gpt-6.2-sol`, резерв второго уровня — `wellflow-china/glm-5.4`. GPT-6.3 Astra SHALL NOT быть основной заменой idea-analyst. Переключение модели SHALL NOT менять промпт, протокол и формат brief.

#### Scenario: Закреплённая модель и замены
- **WHEN** настраивается или запускается idea-analyst
- **THEN** используется основная модель Claude Opus 5.5, а допустимые замены заранее зафиксированы; GPT-6.3 Astra остаётся архитектурным консультантом и не подменяет idea-analyst по умолчанию

#### Scenario: Переключение при нестабильности
- **WHEN** владелец переключает idea-analyst на заранее согласованную замену или резерв из-за нестабильности основной модели
- **THEN** агент продолжает работу с тем же промптом, протоколом и форматом brief; динамический маршрутизатор моделей не добавляется
