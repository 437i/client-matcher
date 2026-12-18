# HANDOFF — краткая передача

Этот файл больше не дублирует историю и локальные пути. Актуальное состояние проекта — [docs/PROJECT_STATUS.md](PROJECT_STATUS.md) и [docs/roadmap.md](roadmap.md). Полная история пакетов и старый handoff от 2026-12-14 — в [docs/archive/](archive/).

Для чистой сессии: прочитай `AGENTS.md`, `docs/PROJECT_STATUS.md`, `docs/roadmap.md`, применимые `rules/`, выполни preflight (`git status`, ветка, HEAD, diff) и не перезаписывай пользовательские изменения. Commit, push, Sync specs и Archive — только по отдельному решению владельца.

## Последний закрытый пакет: `fix-unstructured-site-name-assessment` (2026-12-18)

- **Change:** заархивирован в `openspec/changes/archive/2026-12-18-fix-unstructured-site-name-assessment/`; delta-спецификации синхронизированы в `openspec/specs/` (`site-record-source`, `site-first-candidate-search`, `matching-assessment`, `link-confirmation`, `frontend-app`). Активных changes нет.
- **Итог:** parser разбирает на `ShortName`/`LastName` только ровно два слова; одно слово и 3+ слов сохраняются в `UnstructuredName`; `FullName` не меняется. `matcher.Assess` для неструктурированного SITE возвращает `full_name: unstructured_site_name` + независимую `birthday` и `requires_confirmation`, сохраняя конфликты CRM title/UF и прежнее поведение для отсутствующего и двухсловного имени. `RuleVersion=5`; добавлены audit code `name:unstructured_site_name`, миграция `20261218120000_add_unstructured_site_name_audit_code.sql`, enum/OpenAPI, frontend-сообщение и тесты.
- **Gates:** Plan Review — READY WITH NOTES; Apply — выполнен; Verify — целевые backend-тесты, frontend `typecheck`/`lint`/`test` (354 passed), `openspec validate --all --strict`, `git diff --check`; миграционный PostgreSQL-тест 18 passed выполнен исполнителем на локальной синтетической БД. Независимый Code Review: backend/API и frontend — READY WITH NOTES, подтверждённых дефектов нет. Задачи закрыты, change синхронизирован и заархивирован, commit/push выполнены 2026-12-18.
- **Не проверялось:** реальный Bitrix24, production PostgreSQL/PgBouncer, браузер/WCAG, 200% zoom, скринридер и сессии с сотрудниками; 6 production-тестов PostgreSQL/PgBouncer skipped.
- **Остаточные ограничения:** старые токены `RuleVersion=4` требуют повторной оценки (`assessment_stale`); пояснение нового кода зависит от согласованного обновления backend и frontend; Down новой миграции при наличии строк с `name:unstructured_site_name` осознанно завершается ошибкой, сохраняя аудит.
- **Следующий шаг:** после релиза — отдельный пострелизный замер production-телеметрии SITE-first; до него поведение поиска не менять.
