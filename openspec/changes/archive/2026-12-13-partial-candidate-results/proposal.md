# Proposal: Частичная выдача кандидатов и минимальная длина поиска

## Why

При исчерпании бюджета страниц Bitrix24 адаптер выбрасывает уже собранные записи и возвращает 502. Сотрудник не видит даже полезную часть выдачи и не получает понятного сигнала, что поиск был неполным. Кроме того, запросы из одного символа запускают широкий поиск по Bitrix и расходуют бюджет без практической пользы.

## What Changes

- Bitrix24 SHALL сохранить, ранжировать и вернуть накопленные кандидаты при исчерпании именно бюджета страниц, сообщая отдельный sentinel `ErrCRMSearchIncomplete`.
- Application service SHALL expose this result as a successful `partial` search with reason `page_budget_exceeded`; candidates remain selectable, but the result is explicitly marked incomplete.
- Transport failures, invalid responses, timeouts, condition-budget failures and invalid source data SHALL retain their existing error behavior and SHALL NOT be converted to partial results.
- HTTP/OpenAPI and frontend types SHALL add `partial` and `page_budget_exceeded`.
- Frontend SHALL display partial candidates with a clear warning and SHALL reject name queries shorter than two Unicode characters before sending them. This applies to automatic SITE search and manual name search; ID search is unchanged. Server-side validation remains the authority: SITE-first returns `not_performed` + `query_too_short` without calling CRM, manual name search returns 400 `query_too_short`.

## Impact

- Backend ports, Bitrix24 search flow, application service, HTTP DTO/OpenAPI, and related tests.
- Frontend generated API types, workflow validation, candidate rendering, and tests.
- Minimal-length rule for manual name search is enforced in the POST `/api/v1/crm-clients/search` handler path only. `GET /api/v1/crm-clients` keeps its current contract (required non-empty `q`, no new length limit) because it is outside this change's delta.
- No database, migration, link-saving, assessment, ranking-score, or candidate-selection changes.
