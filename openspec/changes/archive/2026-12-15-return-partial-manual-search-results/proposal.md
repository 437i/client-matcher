# Proposal: Частичная выдача ручного поиска при исчерпании бюджета страниц

## Why

При исчерпании бюджета страниц Bitrix24 SITE-first уже возвращает накопленных кандидатов со статусом `partial` и причиной `page_budget_exceeded`. Ручной поиск по имени (`POST /api/v1/crm-clients/search`) в той же ситуации теряет накопленных кандидатов и отвечает `502 crm_search_failed`: `ClientSearchService.SearchClients` возвращает ошибку, а handler сразу передаёт её в `respondError`. Сотрудник, который ищет карточку вручную по ФИО, не видит уже найденных совпадений и не понимает, что поиск был неполным.

## What Changes

- **BREAKING** Успешный ответ `POST /api/v1/crm-clients/search` меняется с массива на объект `{ candidates, search_status, search_reason? }` для обоих режимов (`name` и `id`).
- Для `mode=name`: `search_status` равен `completed` (поиск завершён, 0–50 кандидатов) или `partial` (исчерпан общий бюджет страниц, накопленные 0–50 кандидатов), `search_reason=page_budget_exceeded` только при `partial`.
- Пустая частичная выдача (`partial` с `candidates=[]`) возвращается как `200 partial` и не подменяется на `completed` или ошибку.
- Для `mode=id`: `search_status` равен `completed`, в `candidates` ровно одна карточка; прежние 404 и ошибки сохраняются.
- Legacy `GET /api/v1/crm-clients?q=...` остаётся массивом и при исчерпании бюджета сохраняет `502 crm_search_failed` без кандидатов.
- Классификация остальных ошибок не меняется: транспорт/недоступность источника — 503, внутренний таймаут и некорректный ответ/данные — 502, входящий дедлайн — 504, отмена — 499, валидация — 400/413.
- Frontend: типы из OpenAPI, проверка нового ответа POST, хранение статуса и причины ручной выдачи, предупреждения для непустой и пустой частичной выдачи (приоритет над подсказкой о 50), сохранение предупреждения после выбора, привязка предупреждения к активной выдаче при переключении автопоиск/ручной/очистка.
- Документация: `rules/frontend.md` и `docs/bitrix24-adapter.md` приводятся к новому контракту.
- Backend: новый результат ручного поиска по имени в application service (существующий `SearchClients` остаётся для legacy GET), новый DTO, handler, OpenAPI (`swagger.yaml`/`swagger.json`). Порт `CRMReader`, Bitrix-адаптер, бюджет, matching, оценка пары, подтверждение и сохранение не меняются.

## Capabilities

### New Capabilities

Нет.

### Modified Capabilities

- `site-first-candidate-search`: контракт POST ручного поиска (объект вместо массива), статусы и причина ручного результата, поведение при исчерпании бюджета для POST и legacy GET, обновлённые сценарии резерва и общего бюджета.
- `frontend-app`: отображение непустой и пустой частичной ручной выдачи, приоритет предупреждения о неполноте над лимитом 50, сохранение предупреждения после выбора, переключение активной выдачи, обработка непригодного ответа POST.

## Impact

- Backend: `backend/internal/application/services/client_search.go`, `backend/internal/adapters/inbound/http/handlers/client_handler.go`, `backend/internal/adapters/inbound/http/handlers/dto.go`, `backend/openapi/swagger.{yaml,json}`, тесты `client_search_test.go`, `router_test.go`, `openapi_parity_test.go`, `bitrix24_test.go`.
- Frontend: `frontend/src/api/schema.d.ts` (генерация), `frontend/src/api/client.ts`, `frontend/src/lib/workflow.ts`, `frontend/src/App.tsx`, `frontend/src/features/crm-search/CrmCandidates.tsx`, тесты `frontend/src/api/client.test.ts` (новый), `App.test.tsx`, `App.safety.test.tsx`, `workflow.test.ts`, `test/utils.tsx`, `test/keyboard-navigation.test.tsx`, `test/accessibility.test.tsx`.
- Документация: `rules/frontend.md`, `docs/bitrix24-adapter.md`, `docs/PROJECT_STATUS.md`.
- Не меняются: порт `CRMReader`, Bitrix-адаптер и его бюджет/резерв, domain matching, `response.go` (`mapError`), правила оценки, подтверждения и сохранения, миграции. `h.clientService` в handler — конкретный `*services.ClientSearchService`, интерфейс не вводится.

## Product principles check

- Время до правильной связи: сотрудник сразу видит уже найденных кандидатов и понимает, что поиск неполный, вместо повторения запроса с тем же результатом.
- Система не скрывает потенциально подходящих кандидатов: накопленная выдача возвращается; пустая частичная выдача честно сообщает, что проверена только часть базы.
- Риск ошибочной связи не растёт: неполнота — характеристика просмотренного множества, а не идентичности; оценка, подтверждение и сохранение не меняются, новых обязательных подтверждений и полей нет.
- Ручной поиск остаётся резервным путём и использует ту же область кандидатов и те же правила выбора.
