# Передача координации в новую сессию

Точечный handoff-артефакт. Каноническое состояние — `docs/PROJECT_STATUS.md` и `docs/roadmap.md`; порядок задач — `openspec/changes/deliver-site-first-matching/tasks.md`. Этот файл можно удалить после успешного старта новой сессии.

## Снимок на 2026-12-09

- Ветка: `feat/crm-name-search`
- HEAD: `d8df79c` (закрытие пакета 3.4)
- Активный change: `deliver-site-first-matching` — 18/48 закрыто, 30 открыто.
- Рабочее дерево чистое. Локальные заметки владельца в корне (`m.md`, `аномалии сайта`, `замечания по макету`, `улучшение поиска.md`) в `.gitignore` — не читать и не трогать.
- Последние пакеты закрыты с независимым ревью GLM 5.4: 3.27, 3.28, 3.4 (все READY WITH NOTES без блокирующих).
- Следующий пакет: **3.5 «Оценка конфликта title и UF»**.

## Kickoff для новой сессии координатора

1. Preflight: `git status --short --untracked-files=all`, ветка, HEAD.
2. Прочитать: `AGENTS.md`, `backend/AGENTS.md`, `docs/agent-workflow.md`, `docs/roadmap.md`, `docs/PROJECT_STATUS.md`, `rules/*.md`, `tasks.md` и `design.md` активного change.
3. Выполнить пакет 3.5 по готовому prompt ниже (Codex запускает владелец вручную).
4. После отчёта Codex: проверить diff и проверки, отправить на независимое ревью GLM 5.4, при положительном вердикте минимально закрыть 3.5 (tasks.md `[x]`, PROJECT_STATUS, roadmap §10) и закоммитить.

## Важные ограничения текущей схемы

- Автоматического моста OpenCode → Codex CLI нет. Codex запускает владелец вручную; координатор готовит самодостаточный prompt и ждёт отчёт + `git diff`.
- Subagent `reviewer`/`frontend-reviewer` ужесточён: `read/glob/grep/list/bash: deny`, работает ТОЛЬКО по переданному в задании `git diff` и фрагментам контекста. В prompt ревьюера обязательно вставлять полный diff и нужные фрагменты файлов.
- `TestSpecPathsMatchRouter` ожидаемо красный до 3.7/3.29; сейчас перечисляет `GET /api/v1/site-clients/{id}/candidates` и `POST /api/v1/crm-clients/search`. OpenAPI не обновлять до 3.7.
- Production integration-тесты не запускались (нужен `CLIENT_MATCHER_DIRECT_INTEGRATION`); фиксировать как непроверенное.
- Задачи 1.1–1.3 — legacy «Claude Plan Review», закрыты решением владельца, в `tasks.md` остаются `[ ]`; не выполнять.
- Commit разрешён владельцем; push и изменение истории — нет.
- Необязательные Low/Info не создают цикл повторного ревью.

## Порядок дальнейших пакетов (по зависимостям tasks.md)

3.5 (domain/matcher) → 3.15 (миграция аудита, после 3.5) → 3.6 (ответ assessment, после 3.5 и 3.1) → 3.10/3.17/3.11/3.18/3.19/3.20/3.21/3.22 → 3.7 (CSV/OpenAPI) → 3.29 (parity) → 3.8 (Verify) → 3.13 (Code Review) → frontend 4.x → 5.x. Брать по одной задаче, соблюдая зависимости и условия остановки.

---

## Готовый prompt для Codex: пакет 3.5

```
# Задание Codex: пакет 3.5 — оценка конфликта title и UF

## 1. Цель пакета
В domain/matcher реализовать узкий детектор конфликта между исходным CRM title и исходными UF (last_name, first_name, patronymic). В начале matcher.Assess (до очистки рабочей копии при UnstructuredName) детектор сохраняет найденные crm_name_conflicts и заставляет пару требовать подтверждения при существенном конфликте или неопределённой роли значимого UF. Добавить assessment-коды crm_title_uf_conflict и crm_title_uf_role_uncertain, чтобы ConfirmationCodes() включал name:crm_title_uf_conflict / name:crm_title_uf_role_uncertain. Scope — только domain/matcher: HTTP, DTO, сервисы, OpenAPI, миграции, алгоритм поиска и tokens не менять.

## 2. Обязательное чтение
- AGENTS.md, backend/AGENTS.md, rules/testing.md, rules/domain.md, rules/product-principles.md.
- tasks.md — задача 3.5 (полный текст).
- design.md — раздел «Оценка конфликта title и UF» (таблица примеров), «Общие правила оценки», раздел про ConfirmationCodes/аудит.
- backend/internal/domain/matcher/{assessment,title,matcher,assessment_test,matcher_test}.go.
- backend/internal/domain/client/* — существующие helpers: TitleWords, UniqueNameSpan, ConfirmedTitleRoles, NameSpan, NameWord, NormalizeName, алиасы.

## 3. Точный scope
Разрешено менять: backend/internal/domain/matcher/assessment.go, title.go, assessment_test.go (при необходимости matcher_test.go). Не менять: handlers, DTO, response.go, router, services, adapters, миграции, OpenAPI, frontend, tokens.

## 4. Контракт детектора
- В Assess получить исходные crm.SourceFullName и исходные UF crm.LastName/FirstName/Patronymic ДО любых преобразований (включая очистку при UnstructuredName); выполнить детектор независимо от совпадения title с SITE.
- Для каждого непустого UF определить роль в title. Роль установлена только при уникальном непересекающемся сопоставлении, подтверждённом строгим сравнением исходного фрагмента. Для оставшихся ролей рассматривать разбиения title, совместимые с подтверждёнными spans и доменным форматом CRM (LastName FirstName [Patronymic]). Роль установлена, только если все допустимые разбиения указывают на один и тот же непустой фрагмент. Иначе роль неопределённа. Одной позиции слова, совпадения с SITE, алиаса или произвольной перестановки недостаточно.
- Узкий компаратор (без SearchForm и поисковых алиасов): только Unicode NFC, обрезка, схлопывание Unicode-пробелов, регистронезависимость, ё/е, сведение Unicode-вариантов дефиса к одному разделителю, эквивалентность дефиса и пробела между теми же компонентами в том же порядке. Алиасы, словоформы, транслитерация, homoglyph, fuzzy, префиксы, подстроки, пропущенные компоненты НЕ доказывают эквивалентность. Строгий компаратор сохраняет апостроф, точку, подчёркивание, слеш и прочую пунктуацию.
- Результат для каждого непустого UF: (1) роль установлена + эквивалентность → отдельной проверки нет; (2) роль установлена + значения различаются → crm_title_uf_conflict + requires_confirmation; (3) title непустой, роль значимого UF не установлена однозначно → crm_title_uf_role_uncertain + requires_confirmation; при отсутствии title действует существующая оценка по UF.
- Объединить с существующими проверками и assessTitle: любой конфликт/неопределённость требует requires_confirmation независимо от оценок SITE/CRM (включая точное совпадение title и SITE и совпадение через alias). explainedRemainder продолжает объяснять остаточное слово title, но суффиксная эвристика не доказывает соответствие UF и не отменяет конфликт/неопределённость.
- Сохранить найденные конфликты в Assessment типизированно (например, CRMNameConflicts с компонентом и кодом), чтобы 3.6 мог их сериализовать. Сырой UF в публичный JSON не выводить (это 3.6).
- ConfirmationCodes() добавляет namespace name: и для каждого кода даёт name:crm_title_uf_conflict / name:crm_title_uf_role_uncertain; при единственной причине — непустой массив; сохранить прежние сортировку и дедупликацию и не ломать существующие коды (name:mismatch и т.п.).

## 5. Инварианты
- Test-first: сначала падающие тесты по примерам design, затем реализация.
- Не менять RuleVersion (это 3.17). Не менять HTTP/DTO/сервисы.
- Предположения не выдавать за требования; при неоднозначности design остановиться и описать вопрос.
- gofmt -w по изменённым файлам. Без commit/push.

## 6. Обязательные тест-кейсы (из design, минимум)
- Иванов/иванов эквивалентны; Семёнов/Семенов — ё/е; «  Анна  Мария »/«Анна Мария» — пробелы; Иванов‑Сидоров/Иванов Сидоров — дефис.
- Title «Иванов Иван», UF фамилии «Иванов», UF имени «Пётр», фамилия подтверждена, остаток однозначно имя → crm_title_uf_conflict по имени, requires_confirmation.
- Title «Иванов Иван» совпал с SITE, значимый UF имени «Пётр», надёжной привязки нет → crm_title_uf_role_uncertain, requires_confirmation.
- Согласованные имя+фамилия в title + дополнительное слово, противоречащего UF нет → само по себе не конфликт; действующая оценка пары отдельно.
- Роль установлена, «Иван»/«Ваня», «Иван»/«Iван» → разные значения даже при alias с SITE.
- Роль установлена, «Анна Мария»/«Анна.Мария», «Анна_Мария», «Анна/Мария», «Анна’Мария» → пунктуация различается, подтверждение.
- Установленное отчество проходит explainedRemainder, а UF отчества отличается → суффиксная эвристика не отменяет конфликт.
- Нестандартное SITE-имя без надёжных ролей; готовая пара (всё согласовано) остаётся ready.
- Исходные UF при UnstructuredName; алиасы; homoglyph; перестановка.
- ConfirmationCodes: для каждого кода при единственной причине непустой массив с name:crm_title_uf_conflict / name:crm_title_uf_role_uncertain; сортировка/дедуп; прежние коды сохраняются.

## 7. Команды проверки (из backend/)
gofmt -w internal/domain/matcher/assessment.go internal/domain/matcher/title.go internal/domain/matcher/assessment_test.go
go test ./internal/domain/matcher/... -count=1
go test ./internal/... -count=1
go vet ./...
go build ./...
git diff --check
Ожидаемо: TestSpecPathsMatchRouter остаётся красным (OpenAPI до 3.7). Остальное pass. Условие задачи — стоп после go test ./internal/domain/matcher; но дополнительно убедись, что не сломаны зависимые пакеты.

## 8. Условия остановки
- Остановиться после domain/matcher реализации и тестов.
- Не менять HTTP/DTO/сервисы/OpenAPI/миграции.
- Не переходить к 3.15/3.6.
- При неоднозначности design по роли/компаратору — остановиться с вопросом.

## 9. Формат отчёта
1. Изменённые файлы и структура детектора/Assessment.
2. Таблица: пример design → результат (conflict/uncertain/ok) и статус/код.
3. ConfirmationCodes: подтверждение namespace name: и сортировки.
4. Результаты команд (точные; отдельно ожидаемый TestSpecPathsMatchRouter).
5. Открытые вопросы/риски.
6. git diff --stat.
```
