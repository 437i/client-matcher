# Tasks

## 1. Backend contract and application behavior

- [x] 1.1 Добавить `ports.ErrCRMSearchIncomplete`; в комментарии `CRMReader.Search` зафиксировать: при `errors.Is(err, ErrCRMSearchIncomplete)` кандидаты валидны, ранжированы и ограничены `limit`, при других ошибках — nil. Сохранить совместимость с `ErrCRMSearchFailed`.
- [x] 1.2 Добавить `SiteCandidateSearchPartial`, причины `page_budget_exceeded` и `query_too_short`; расширить `SearchSiteCandidates`: partial без ошибки; проверка `no_searchable_name` приоритетнее длины; короткое имя (`utf8.RuneCountInString(strings.TrimSpace(FullName)) < 2`) → `not_performed`+`query_too_short` без вызова CRM.
- [x] 1.3 Минимальная длина name query для ручного POST: проверка в handler `SearchManual` (mode=name) до вызова сервиса — `utf8.RuneCountInString(strings.TrimSpace(query)) < 2` → 400 `query_too_short`, CRM не вызывается. SHALL NOT менять общий `SearchClients`, чтобы не затронуть `GET /api/v1/crm-clients` (GET сохраняет прежнее поведение).
- [x] 1.4 В `mapError` добавить явный запасной маппинг `ErrCRMSearchIncomplete` → 502 `crm_search_failed`, чтобы ручной поиск без обработки не отдавал кандидатов вместе с ошибкой.
- [x] 1.5 Тесты сервиса: partial с кандидатами; no CRM call для короткого имени; приоритет `no_searchable_name`; ручной поиск при exhaustion → 502 без кандидатов; сохранение старых путей transport/invalid/timeout **без изменения категорий**. Приоритет контекста: входящая отмена→499, входящий дедлайн→504, внутренний `searchTimeout`→502 `ErrCRMSearchFailed` (без изменений), SDK `callTimeout`→503 `ErrCRMSourceUnavailable` (без изменений). `TestSDKSearchDeadlines` не меняется: partial никогда не подменяет ошибку контекста.

## 2. Bitrix24 partial page-budget result

- [x] 2.1 Ввести экспортируемый sentinel в unwrap chain ошибки page budget, не меняя `errPages` и `DiagnosticPageBudgetExceeded`.
- [x] 2.2 Переделать `Repo.search`: только для `errPages` ранжировать накопленные записи, применить limit и вернуть `[]CRMClient` вместе с `ErrCRMSearchIncomplete`; иные ошибки → nil candidates. Пустой накопленный набор даёт partial с `[]`, а не `completed`.
- [x] 2.3 Проверять входной контекст после `collect` и после ранжирования: отмена/дедлайн/`searchTimeout` дают исходную ошибку, не partial.
- [x] 2.4 Shared budget typo expansion: partial при exhaustion во время expansion; completed, если основной поиск завершён и expansion не запускался из-за отсутствия бюджета.
- [x] 2.5 Обновить Bitrix unit/profile tests: records и rank сохраняются при page exhaustion; empty partial; другие ошибки не дают partial; лимит после rank; число вызовов Bitrix ≤ `maxPages`.

## 3. HTTP/OpenAPI/frontend

- [x] 3.1 Расширить DTO enum и OpenAPI для `partial`, `page_budget_exceeded`, `query_too_short`; обновить handler comments и перечень `search_status`/`search_reason` в `rules/frontend.md`.
- [x] 3.2 Перегенерировать `frontend/src/api/schema.d.ts` через `npm run api:types`; проверить, что изменение содержит только ожидаемые enum.
- [x] 3.3 Workflow validation: принимать только допустимые комбинации (completed; partial+page_budget_exceeded; not_performed+no_searchable_name|query_too_short); иная комбинация → `failed`; partial candidates сохранять loaded.
- [x] 3.4 `CrmCandidates`: partial с непустым списком — предупреждение «Проверены не все карточки Основной базы. Если нужной карточки нет в списке, найдите её вручную по номеру карточки или ссылке на неё.» (текст + значок, `role=status`/`alert`, не только цвет); partial с пустым списком — отдельное состояние «Проверка остановлена: в просмотренной части совпадений нет…»; `query_too_short` — отдельное пояснение. Выбор кандидатов остаётся, автовыбора нет.
- [x] 3.5 Запретить ручной name query короче двух Unicode-кодовых точек (`Array.from(query).length < 2` → `kind:'too-short'`, debounce не срабатывает); ID path не менять.
- [x] 3.6 Frontend tests: partial с непустым и пустым списком; допустимые и недопустимые комбинации статус/причина; Unicode-минимум (`И`→отклонено, `Ив`→поиск, ` А `→отклонено, `А Б`→поиск); отсутствие запроса для одного символа; partial не выбирает пару; доступность предупреждения.

## 4. Verification and review

- [x] 4.1 Запустить `go test ./...`, `go vet ./...`, `go build ./...`, gofmt и `git diff --check`.
- [x] 4.2 Запустить `npm run typecheck`, `npm run lint`, `npm run test`, `npm run build`.
- [x] 4.3 Запустить `openspec validate partial-candidate-results --strict` и `--all`.
- [x] 4.4 Эвристический проход новичка по новым состояниям (partial непустой/пустой, `query_too_short`); зафиксировать результат как оценку по правилам, не как исследование с пользователями.
- [x] 4.5 Независимый code review готового diff; исправить подтверждённые Critical/High/Medium findings и повторить проверки.
