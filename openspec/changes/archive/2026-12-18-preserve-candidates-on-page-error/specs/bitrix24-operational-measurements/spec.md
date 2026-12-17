## MODIFIED Requirements

### Requirement: Безопасный состав события замера

Событие SHALL содержать только разрешённый фиксированный набор полей: перечисления, булевы признаки, целочисленные счётчики, длительность и числовые `nameScore`. Поле `http_retries` допускается только при достоверном вычислении.

#### Scenario: Точный набор ключей события
- **WHEN** поиск завершается и пишется событие замера
- **THEN** ключи события ограничены списком: `origin`, `outcome`, `duration_ms`, `window`, `pages_read`, `http_attempts`, `http_failures`, `selective`, `wide`, `fallback`, `reserve_empty`, `reserve_weak`, `strong_found`, `reserve_added_visible`, `reserve_added_visible_strong`, `reserve_added_visible_birthday_match`, `reserve_best_score_before`, `reserve_best_score_after`, `candidates_returned`, `error_category`, а опциональное `http_retries` присутствует только при достоверном вычислении

#### Scenario: Допустимые значения и категории ошибок
- **WHEN** поиск завершается успешно, частично или с ошибкой отмены, таймаута, квоты, авторизации, отсутствия объекта, сервера, транспорта, некорректного ответа, поиска или лимита условий
- **THEN** событие содержит соответствующие `outcome`, `origin`, `window`, счётчики и одну из фиксированных `error_category` (`none`, `canceled`, `timeout`, `quota`, `auth`, `not_found`, `server`, `transport`, `invalid_response`, `search_failed`, `condition_budget`, `other`) без сырых текстов и provider-кодов

#### Scenario: Приоритет классификации ошибок
- **WHEN** ошибка одновременно подходит под несколько признаков (например, обёрнутая 429/401/timeout)
- **THEN** применяется первая подходящая категория в порядке таблицы классификатора, а `search_failed` выставляется только если более конкретная категория не подошла и ошибка не является `errConditions`

#### Scenario: Частичная выдача только по бюджету страниц
- **WHEN** поиск возвращает `ErrCRMSearchIncomplete` без `ErrCRMSearchReadFailed`
- **THEN** `outcome=partial` и `error_category=none`, потому что частичная выдача вызвана исчерпанием бюджета страниц

#### Scenario: Частичная выдача при сбое чтения после страниц
- **WHEN** поиск возвращает `ErrCRMSearchIncomplete` вместе с `ErrCRMSearchReadFailed` (сбой чтения после хотя бы одной полностью декодированной страницы)
- **THEN** `outcome=partial`, `candidates_returned` отражает число возвращённых накопленных кандидатов, `pages_read` — число полностью декодированных страниц, а `error_category` содержит фактическую безопасную категорию сбоя из фиксированного классификатора, отличную от `none` (например, `timeout`, `server`, `transport`, `invalid_response`, `search_failed`, `auth`, `quota`, `other`); ошибки до первой полностью декодированной страницы и прочие ошибки без partial дают `outcome=error` с прежней категорией
