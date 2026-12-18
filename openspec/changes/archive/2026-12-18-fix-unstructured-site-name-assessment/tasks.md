# Tasks

## 1. Backend: разбор SITE title

- [x] 1.1 Добавить/обновить тесты ДО реализации для общего разбора SITE title (`backend/internal/adapters/outbound/site/shared/`, `backend/internal/adapters/outbound/site/csv/repo_test.go`, `backend/internal/adapters/outbound/site/postgres/repo_test.go`):
  - ровно два слова (включая крайние/повторяющиеся пробельные символы и дефис внутри слова) → `ShortName` + `LastName`, `UnstructuredName` пуст;
  - одно слово → `UnstructuredName` (без крайних пробелов), `ShortName`/`LastName` пусты;
  - три и четыре слова (синтетические примеры, в том числе с дополнительными частями) → `UnstructuredName` содержит строку без разбиения на роли, `ShortName`/`LastName` пусты;
  - NULL/пустая строка/строка только из пробельных символов → все parser-поля пусты; `FullName` сохраняет исходное значение (включая пробелы);
  - CSV и PostgreSQL дают эквивалентный результат для одинаковых title; `FullName` нигде не обрезается и не меняется;
  - обновить существующие ожидания тестов, которые фиксировали прежний разбор 3+ слов (`Last Name` из двух слов и т.п.), не изменяя исходные синтетические title;
  - подтвердить, что поиск SITE-first/ручной поиск продолжает получать исходный `FullName` (тесты application service не меняют поведение).
- [x] 1.2 Изменить `backend/internal/adapters/outbound/site/shared/parser.go`: после `TrimSpace`/`Fields` структурировать только ровно два слова; для 1 слова и 3+ слов заполнять только `UnstructuredName` (trimmed исходная строка без разбиения); для 0 слов — пустые parser-поля. Не менять `FullName`, CSV/PostgreSQL адаптеры и поисковые функции.
  Проверка: `go test ./internal/adapters/outbound/site/... ./internal/application/services`.

## 2. Backend: оценка неструктурированного SITE и версия правил

- [x] 2.1 Добавить/обновить тесты ДО реализации в `backend/internal/domain/matcher/assessment_test.go` и связанных тестах:
  - неструктурированный SITE (3+ слова) с совпадающей карточкой CRM: checks `full_name: unstructured_site_name`, `birthday: exact`; статус `requires_confirmation`; нет `last_name`/`first_name` и ложного `full_name: mismatch`; `ConfirmationCodes()` содержит `name:unstructured_site_name`;
  - однословный SITE: `full_name: unstructured_site_name` + `birthday`, не `name:missing` по компонентам;
  - отсутствующее имя SITE: прежние `last_name: missing`, `first_name: missing`, `birthday`; код `unstructured_site_name` не используется;
  - дата: `exact`/`missing`/`mismatch` оценивается независимо и не отменяет `unstructured_site_name`;
  - конфликт CRM title/UF сохраняется и требует подтверждения вместе с новым кодом;
  - стандартное двухсловное имя и все прежние сценарии оценки не меняются;
  - `RuleVersion` стал `5`; обновить осознанно тесты, ожидающие `RuleVersion=4`/`RuleVersion=3` (включая application services/HTTP и токены), проверить, что токен `TokenVersion=2, RuleVersion=4` даёт `409 assessment_stale` до чтения источников.
- [x] 2.2 В `backend/internal/domain/matcher/assessment.go` добавить `CodeUnstructuredSiteName Code = "unstructured_site_name"`, повысить `RuleVersion` до `5`. В `Assess`: детектор `assessTitleUF` оставить до очистки CRM; при `site.UnstructuredName != ""` не вызывать `assessTitle`/`swappedSiteRoles`, возвращать checks `full_name: unstructured_site_name` и `birthday` (в этом порядке), статус `requires_confirmation`, `ConfirmationRequired=true`, `FullNameMismatch=nil`; при отсутствующем имени SITE и стандартном 2-словном SITE сохранить прежние ветки. `ConfirmationCodes()` должен давать `name:unstructured_site_name`.
- [x] 2.3 Проверить потребителей `SiteClient.UnstructuredName`/`ShortName`/`LastName` и `RuleVersion` в backend и на границе API (application services, token verifier, тесты, fake-данные, `handlers/dto.go`): обновить ожидания и убедиться, что контракт `TokenVersion=2`, формат claims/HMAC и состав fingerprint не изменены; `application/services/assessment.go` и `client_link.go` меняются только если требуются для новых ожиданий; бизнес-логика подтверждения/сохранения не меняется. Подтвердить, что `SiteClientResponse` отдаёт только `id/full_name/birthday` (без `ShortName`/`LastName`), а `siteClientFullName`/frontend показывают `full_name` для 3+-словной записи; результат закрепить тестом (см. 4.2).
  Проверка: `go test ./internal/domain/matcher ./internal/application/services ./internal/adapters/outbound/...` (целевые пакеты).

## 3. Backend: HTTP, OpenAPI, аудит и миграция

- [x] 3.1 Добавить/обновить тесты ДО реализации:
  - `backend/internal/adapters/inbound/http/assessment_test.go`/`bitrix24_test.go` и parity-тесты: для неструктурированного SITE ответ `POST /api/v1/link-assessments` содержит checks точно `[{field:"full_name", code:"unstructured_site_name"}, {field:"birthday", ...}]` в порядке, без лишних ключей; `confirmation_required=true`; при подтверждении `POST /api/v1/links` сохраняет audit code `name:unstructured_site_name`; прежние статусы/ключи/ошибки и стандартные пары не меняются;
  - OpenAPI enum check code содержит `unstructured_site_name`; parity-тесты проходят после генерации;
  - миграция OD: Up принимает `name:unstructured_site_name` и сохраняет существующие строки; неизвестный код по-прежнему отклоняется CHECK; Down при наличии строки с новым кодом завершается понятной ошибкой и сохраняет данные, при совместимых строках восстанавливает прежний CHECK (интеграционный тест; skipped не засчитывается как проверка — см. 3.3/5.3).
- [x] 3.2 В `backend/internal/adapters/inbound/http/handlers/dto.go` добавить `unstructured_site_name` в enum кодов `AssessmentCheckResponse`; проверить `handlers/assessment_handler.go` (DTO не меняет состав ключей). Перегенерировать `backend/openapi/swagger.yaml` и `swagger.json` из `backend/` командой `go generate ./openapi`; обновить parity-тесты; повторить генерацию и убедиться в отсутствии diff.
- [x] 3.3 Добавить goose-миграцию `backend/migrations/<timestamp>_add_unstructured_site_name_audit_code.sql` по образцу `20261207120000_expand_confirmation_codes.sql`: Up с `LOCK TABLE client_links IN ACCESS EXCLUSIVE MODE`, drop/add `chk_client_links_confirmation_codes` с прежним списком + `name:unstructured_site_name`; consistency CHECK и схема не меняются; Down проверяет наличие новых кодов и при их наличии делает `RAISE EXCEPTION`, иначе восстанавливает прежний CHECK. Обновить/добавить тесты миграций/репозитория, если они перечисляют коды. Для Verify: выполнить интеграционный тест на локальном PostgreSQL (`CLIENT_MATCHER_TEST_DSN`); если PostgreSQL недоступен, skipped не засчитывается — добавить и выполнить статический parity-тест, что все возможные `ConfirmationCodes()` (включая `name:unstructured_site_name`) входят в итоговый SQL-список CHECK последней миграции.
  Проверка: `go test ./internal/adapters/inbound/http ./internal/adapters/outbound/link/postgres/... ./internal/application/services` (доступные пакеты; skipped зафиксировать).

## 4. Frontend

- [x] 4.1 После обновления OpenAPI перегенерировать `frontend/src/api/schema.d.ts` командой `npm run api:types`; проверить, что тип check code содержит `unstructured_site_name`.
- [x] 4.2 Добавить/обновить тесты ДО реализации в `frontend/src/features/link-review/` и `frontend/src/App.test.tsx`: при `requires_confirmation` с `full_name: unstructured_site_name` показывается понятное сообщение о необычном формате ФИО на сайте и необходимости сверить обе записи целиком; нет сообщений о различии отдельных компонентов и технического жаргона; форма подтверждения и сохранение доступны как обычно; неизвестный код по-прежнему безопасно пропускается; стандартные `probable_match`/`mismatch` не меняются; App-тест с трёхсловной SITE-фикстурой подтверждает, что отображаемое имя записи сайта остаётся исходным `full_name`.
- [x] 4.3 В `frontend/src/features/link-review/LinkReviewStep.tsx` добавить обработку `field === 'full_name' && code === 'unstructured_site_name'` до общей ветки пропуска `full_name`; текст сообщения — понятный русский (например, «полное имя — на сайте записано в необычном виде. Сверьте обе записи целиком перед сохранением.»), проверить novice-style эвристическим проходом. Новых полей/подтверждений/экранов не добавлять.
  Проверка: из `frontend/`: `npm run api:types`, `npm run typecheck`, `npm run lint`, `npm run test`, `npm run build`; повторный `npm run api:types` без diff.

## 5. Документация, инварианты и проверки

- [x] 5.1 Обновить `docs/bitrix24-adapter.md` (актуальное значение `RuleVersion` и описание нового кода check/audit при необходимости); при необходимости `rules/frontend.md` (отображение `full_name: unstructured_site_name`). `docs/PROJECT_STATUS.md` обновляет координатор после Verify/Review; исполнитель его не меняет.
- [x] 5.2 Сверить отсутствие изменений вне scope: `TokenizeSearchQuery`, `MatchNameTokens`, `MatchCRMNameTokens`, веса, ранжирование, серверные фильтры Bitrix, `expandTypos`, fallback/резерв, лимиты, дата как tie-break, `TokenVersion`, формат HMAC/fingerprint, схема внешних источников, сохранённые связи и аудит не меняются; поисковые тесты/CSV fixtures не изменяются (кроме тестовых ожиданий разбора SITE, где это прямо требуется).
- [x] 5.3 Выполнить проверки: из `backend/` — `go test -count=1 ./...`, `go vet ./...`, `go build ./...`, `go test -race ./internal/domain/matcher ./internal/application/services ./internal/adapters/inbound/http ./internal/adapters/outbound/site/...`, `gofmt -l` по изменённым файлам (пусто); из корня — `git diff --check`, `openspec validate fix-unstructured-site-name-assessment --strict`, `openspec validate --all --strict`; из `frontend/` — команды 4.3. Обязательно подтвердить миграцию OD: интеграционный тест на локальном PostgreSQL либо статический parity-тест CHECK (skipped не засчитывается). Реальный Bitrix24/PostgreSQL production/браузер не запускаются; skipped-тесты фиксируются явно.
- [x] 5.4 Сверить критерии `rules/product-principles.md` и `rules/domain.md`: неструктурированное имя не исчезает и не показывается как отсутствующее; ложные расхождения не выводятся; дата и CRM title/UF проверяются независимо; поиск/выдача не изменены; выбор и сохранение остаются за сотрудником; автоматического `ready`/связи нет. Зафиксировать сценарии в отчёте исполнителя.

## Workflow follow-up

- Решение владельца 2026-12-18: пакет C согласован (исправление представления и оценки неструктурированного SITE title без изменения поведения поиска); Apply выполняется в новой сессии исполнителем GPT-6.2 Sol в Codex CLI вручную владельцем; координатор Codex не запускает.
- Plan Review независимым reviewer (GLM 5.4) выполнен: вердикт READY WITH NOTES. M1 закрыт добавлением проверки API DTO/frontend-отображения и App-теста; M2 закрыт требованием фактической/статической проверки CHECK миграции; L1 отражён в proposal Why; L4 сверен координатором: MODIFIED-блоки полные, в `site-record-source` отдельного требования о разборе title не было (ADDED не конфликтует). L2/L3/L5 приняты как задокументированные риски; блокирующих замечаний нет — change готов к Apply.
- Apply выполняет исполнитель GPT-6.2 Sol в Codex CLI вручную владельцем; координатор Codex не запускает.
- Sync specs, Archive, commit/push — отдельные действия по отдельному решению владельца; не выполнять автоматически.
