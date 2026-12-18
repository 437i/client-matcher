# Design

## Context

См. `proposal.md` — Why. Проверено по коду и спецификациям на HEAD `f2016c5`:

- `backend/internal/adapters/outbound/site/shared/parser.go:6-13`: `ParseTitle` после `TrimSpace`/`Fields` делит любое значение из 2+ слов на `ShortName` = первое слово и `LastName` = остальные; одно слово возвращает как `UnstructuredName`, пустое/пробельное — пустые компоненты. `FullName` в CSV (`site/csv/repo.go:59-60`) и PostgreSQL (`site/postgres/repo.go:151-153`) уже сохраняется до parser и не меняется.
- `backend/internal/domain/matcher/assessment.go:66-105`: `Assess` сначала вызывает `assessTitleUF` (до очистки CRM при `UnstructuredName`), затем при `site.UnstructuredName != ""` очищает `site.LastName`/`ShortName`, формирует checks `last_name`, `first_name`, `birthday`; при непустом CRM `SourceFullName` вызывает `assessTitle`, который для пустых SITE-компонентов даёт `missing`; `swappedSiteRoles` для пустых ролей не срабатывает. Итог для неструктурированного SITE сейчас — `last_name: missing`, `first_name: missing`, `birthday`.
- `backend/internal/domain/matcher/assessment.go:10`: `RuleVersion = 4`; `application/services/assessment.go:70` выдаёт токен с этим значением; `application/services/client_link.go:53` сравнивает версию до чтения источников; `adapters/outbound/token_hmac.go:43-69` включает `site.last_name`, `site.first_name`, `site.unstructured_name`, `site.full_name` в fingerprint.
- `backend/internal/adapters/inbound/http/handlers/dto.go:51-54`: enum кодов checks — `exact,normalized_match,alias_match,probable_match,mismatch,missing`; `handlers/assessment_handler.go` сериализует checks; `backend/openapi/swagger.yaml`/`swagger.json` генерируются из DTO.
- `backend/internal/adapters/inbound/http/handlers/dto.go:80-84`: `SiteClientResponse` содержит только `id`, `full_name`, `birthday`; `short_name`/`last_name` наружу не отдаются, `siteClientFullName` уже предпочитает `FullName` (строки 129-137). Frontend `SiteLookupStep.tsx` показывает `record.full_name`; изменение parser-компонентов не должно менять отображаемое имя 3+-словных записей. Это проверяется отдельным App-тестом (M1 Plan Review).
- `frontend/src/features/link-review/LinkReviewStep.tsx:18-25,80-93`: для `full_name` распознаются только `probable_match` и `mismatch`; остальные коды `full_name` пропускаются; неизвестный код безопасно пропускается. При `requires_confirmation` форма подтверждения показывается независимо от списка различий.
- `backend/internal/domain/matcher/assessment.go:154-173`: `ConfirmationCodes()` добавляет namespace `name:` для всех checks кроме `birthday` и коды конфликтов CRM.
- `backend/migrations/20261207120000_expand_confirmation_codes.sql`: CHECK `chk_client_links_confirmation_codes` разрешает фиксированный список audit-кодов, включая `name:alias_match`, `name:probable_match`, `name:mismatch`, `name:missing`, `birthday:mismatch`, `birthday:missing`, `name:crm_title_uf_conflict`, `name:crm_title_uf_role_uncertain`; следующий код требует новой миграции.
- `rules/domain.md:13-15,30-34`: стандарт SITE — ровно два слова; любое другое непустое число слов — нестандартное имя без разбиения на предполагаемые роли; отсутствие имени — отдельное состояние.
- `openspec/specs/site-first-candidate-search/spec.md:127-144`, `site-record-source/spec.md`, `matching-assessment/spec.md`, `link-confirmation/spec.md`, `frontend-app/spec.md:701-714` — действующие требования, изменяемые этим change.

## Goals / Non-Goals

**Goals:**

- Привести разбор SITE title к правилу `rules/domain.md`: структурировать только ровно два слова; остальные непустые значения сохранять как неструктурированное имя; не смешивать с отсутствием имени.
- Убрать ложные сравнения предполагаемых ролей SITE в `matcher.Assess` и честно показывать неопределённость одним кодом `full_name: unstructured_site_name`.
- Сохранить независимую проверку даты рождения и детектор конфликта CRM title/UF.
- Обновить API enum, OpenAPI, frontend, аудит-код, миграцию CHECK и `RuleVersion`.
- Доказать проверками, что поиск кандидатов, серверные фильтры, ранжирование и правило подтверждения/сохранения не изменились.

**Non-Goals:**

- Не менять `TokenizeSearchQuery`, `MatchNameTokens`, `MatchCRMNameTokens`, веса, релевантность, серверные фильтры, fallback/резерв, `expandTypos`, лимиты, окно 200, дату как tie-break.
- Не классифицировать автоматически несколько людей, служебные записи, частицы/отчества нестандартных культур, не строить морфологию/словари для них.
- Не менять `TokenVersion`, формат claims/HMAC, состав fingerprint.
- Не менять схему внешних источников и уже сохранённые связи/аудит.
- Не добавлять новые UI-поля, экраны и обязательные подтверждения.

## Domain Concepts

- **Стандартное имя SITE.** SITE title после trim и разбиения по пробельным символам содержит ровно два слова. Первое слово — `ShortName`, второе — `LastName`. Дефис внутри слова не разделяет слова. Для такого имени оценка ролей выполняется по действующим правилам.
- **Неструктурированное имя SITE.** Непустое значение title, которое после trim содержит одно слово или три и более слов. Хранится в `SiteClient.UnstructuredName` (trimmed исходная строка без разбиения на роли); `ShortName` и `LastName` пусты. `SiteClient.FullName` всегда сохраняет исходный title без изменений. Роли имени/фамилии для такого значения неизвестны.
- **Отсутствие имени SITE.** title равен NULL, пустой строке или строке только из пробельных символов. Все компоненты и `UnstructuredName` пусты; `FullName` сохраняет исходное пустое/пробельное значение. Отличается от неструктурированного имени.
- **Неопределённость неструктурированного имени.** Проверка `field=full_name, code=unstructured_site_name`: имя присутствует, но его компоненты нельзя достоверно выделить, поэтому сравнение ролей не выполнялось. Это не `missing` (имя не отсутствует), не `mismatch` (расхождение не установлено) и не `probable_match` (совпадение не оценивалось); требует подтверждения сотрудником.
- **Код аудита неструктурированного имени.** `name:unstructured_site_name` — стабильный namespace-код в `confirmation_codes` для проверки `full_name: unstructured_site_name`.
- **Версия правил оценки.** `RuleVersion=5` — новая версия правил оценки после изменения представления/оценки неструктурированного SITE; `TokenVersion` остаётся 2.
- **Независимые проверки.** Дата рождения и конфликт CRM title/UF оцениваются независимо от неструктурированности имени; ни один из них не повышает неструктурированное имя до `ready`.

## Decisions

### 1. Разбор title: структурировать только ровно два слова

`shared.ParseTitle` после `TrimSpace` и `Fields`:

- ровно 2 слова → `ShortName = words[0]`, `LastName = words[1]`, `UnstructuredName = ""`;
- 1 слово или 3+ слов → `UnstructuredName = strings.TrimSpace(title)`, `ShortName`/`LastName` пусты;
- 0 слов (NULL/пустая/только пробельные) → все три parser-поля пусты.

`FullName` адаптеры продолжают заполнять исходным значением до parser (CSV — `f[1]`, PostgreSQL — `pgtype.Text.String` для Valid, иначе `""`). Внутренние повторные пробелы в `UnstructuredName` сохраняются через `TrimSpace`; для сравнения/поиска они и так нормализуются. Это делает CSV и PostgreSQL эквивалентными, поскольку оба вызывают общий parser.

Почему не оставить разделение 3+ слов: оно противоречит `rules/domain.md:13-15` и создаёт ложные роли в оценке. Почему не пытаться угадывать роли по порядку/суффиксам: открытый продуктовый вопрос, нет согласованного правила; эвристика рискует дать ложный `ready` или ложный `mismatch`. Почему не считать одно слово отсутствием имени: одно слово — непустое значение, оно должно отличаться от NULL/пустой строки и сохраняться для поиска/оценки.

### 2. Оценка неструктурированного SITE: отдельный код, без сравнения ролей

В `domain/matcher` добавляется `CodeUnstructuredSiteName Code = "unstructured_site_name"`. В `Assess`:

1. Сначала, как и сейчас, вычисляется `crmNameConflicts := assessTitleUF(crm)` до очистки рабочей копии CRM при `crm.UnstructuredName != ""`.
2. Если `site.UnstructuredName != ""` (неструктурированное имя), проверки формируются как:
   - `{Field: FieldFullName, Code: CodeUnstructuredSiteName, CRMValue: nil, SiteValue: value(site.UnstructuredName)}` — или эквивалентное представление с минимальными данными; точные поля соответствуют DTO (`field`, `code`);
   - `{Field: FieldBirthday, Code: compareBirthday(crm.Birthday, site.Birthday), ...}`.
   `assessTitle` и `swappedSiteRoles` для SITE в этом случае не вызываются; `FullNameMismatch` остаётся `nil`; статус принудительно `requires_confirmation` (и `confirmation_required=true`), поскольку `unstructured_site_name` не входит в `exact/normalized_match`.
3. Отсутствующее имя SITE (`UnstructuredName == ""` и компоненты пусты) сохраняет прежнюю ветку `last_name: missing`, `first_name: missing`, `birthday`.
4. Стандартное двухсловное имя сохраняет прежнюю логику `assessTitle`/`swappedSiteRoles` без изменения результатов.
5. `ConfirmationCodes()` для нового check автоматически даёт `name:unstructured_site_name` (namespace `name:` для всех, кроме `birthday`).

Почему новый код, а не существующие: `missing` утверждает отсутствие имени, `mismatch` — установленное расхождение, `probable_match` в UI для `full_name` означает перестановку ролей. Ни одно не отражает «имя есть, но роли неизвестны». Новый код — минимальное честное расширение существующего enum `field=full_name`; новых полей DTO нет.

Почему `requires_confirmation`: правило продукта — поисковый/оценочный алгоритм не устанавливает личность; для неструктурированного имени нет согласованного алгоритма сравнения. Сотрудник видит обе исходные записи и подтверждает пару осознанно. Дата и конфликт CRM title/UF остаются видимыми и не скрываются.

### 3. HTTP/OpenAPI и frontend

- `handlers/dto.go`: в `AssessmentCheckResponse.Code` enum добавляется `unstructured_site_name`; `field` уже содержит `full_name`. `handlers/assessment_handler.go` и `response` не меняют набор ключей/статусы.
- `backend/openapi/swagger.yaml` и `swagger.json` перегенерируются штатной командой `go generate ./openapi` (из `backend/`); parity-тесты обновляются.
- `frontend/src/api/schema.d.ts` перегенерируется `npm run api:types`.
- `frontend/src/features/link-review/LinkReviewStep.tsx`: до общей ветки `if (field === 'full_name') continue` обрабатывается `field === 'full_name' && code === 'unstructured_site_name'` и добавляется в `differences` понятное сообщение: «полное имя — на сайте записано в необычном виде. Сверьте обе записи целиком перед сохранением.» (формулировка проверяется UX-проходом; без технического жаргона). Форма подтверждения и сохранения не меняется; новых полей/экранов нет.
- Неизвестные поля/коды по-прежнему безопасно пропускаются. Старый frontend без обновления пропустит новый код и покажет форму подтверждения без объяснения причины; backend и frontend следует выкатывать согласованно (в одном релизе/образе). Это операционное ограничение, не причина менять контракт.

### 4. Версия правил и токены

`matcher.RuleVersion` повышается с 4 до 5. `TokenVersion` остаётся 2, claims/HMAC/fingerprint-формат не меняются. Причина: даже для однословного SITE fingerprint не меняется (UnstructuredName уже был заполнен), а состав/коды checks меняются; без повышения версии ранее выданный токен мог бы пройти проверку после изменения правил. Следствие: все токены версии 4, включая выданные для стандартных двухсловных пар, при сохранении получат `409 assessment_stale` и потребуют повторной оценки; TTL токена короткий, UI уже обрабатывает reassessment. Обновить `openspec/specs/link-confirmation` и тесты, ожидающие RuleVersion=4/3.

### 5. Аудит и миграция OD

Новый audit-код `name:unstructured_site_name` должен приниматься `chk_client_links_confirmation_codes`. Добавляется goose-миграция (`backend/migrations/<timestamp>_add_unstructured_site_name_audit_code.sql`), по образцу `20261207120000_expand_confirmation_codes.sql`:

- Up: `LOCK TABLE client_links IN ACCESS EXCLUSIVE MODE;`, drop/add CHECK с прежним списком + `name:unstructured_site_name`; consistency CHECK не меняется.
- Down: под блокировкой проверяет наличие строк с `name:unstructured_site_name` и прежними несовместимыми значениями (если применимо), при наличии новых кодов — `RAISE EXCEPTION` без изменения данных; иначе drop/add прежний CHECK.
- Сохраняются существующие строки/аудит; изменений схемы внешних источников нет.

### 6. Документация и границы

- Обновить `docs/bitrix24-adapter.md` (упоминание RuleVersion и при необходимости описание кода оценки) и `rules/frontend.md` (если перечисляются коды/правила отображения).
- `docs/PROJECT_STATUS.md` обновляет координатор после Verify/Review; исполнитель его не меняет.
- Не менять поисковые файлы/фикстуры, кроме обновления тестов SITE-адаптеров/matcher, которые фиксируют прежний разбор/оценку; нельзя менять CSV-синтетические исходники ради прохождения тестов.

## Risks / Trade-offs

- **Потеря прежнего `ready` для неструктурированного SITE невозможна, но меняется текст и количество checks.** Ранее 3+ words давали ложные `last_name`/`first_name` mismatch/missing; теперь два checks (`full_name`, `birthday`). Это осознанное изменение контракта; тесты и спецификации обновляются. Риск: клиенты, ожидающие три checks для таких записей, должны быть обновлены согласованно (frontend/API parity).
- **Повышение `RuleVersion` инвалидирует токены версии 4.** Короткий TTL и существующий reassessment-путь смягчают; при выкатке возможно однократное `assessment_stale` для пар, оценённых до обновления. Не менять версию нельзя: для однословного SITE fingerprint не меняется, а правила оценки меняются.
- **Миграция CHECK и Down.** Как и в предыдущем расширении кодов, Down не удаляет строки с новым кодом и падает с понятной ошибкой; это сохраняет аудит. Откат кода без Down оставит CHECK с дополнительным допустимым кодом (обратная совместимость сохраняется).
- **Неструктурированное имя не сравнивается по ролям.** Сотрудник может связать запись после подтверждения даже при значительном отличии ФИО; это соответствует принципу «выбор и проверка за сотрудником» и отсутствию согласованного алгоритма. В дальнейшем отдельный change может добавить ограниченное сопоставление/подсказки без изменения этого контракта. Если у CRM-карточки имя отсутствует целиком, в неструктурированной ветке отдельная проверка `missing` по CRM не добавляется: обе записи показываются сотруднику, дата и конфликт CRM title/UF проверяются независимо; это принятая граница C (возможный follow-up при необходимости).
- **Поиск кандидатов не становится умнее.** C намеренно не чинит потери кандидатов/широкий OR — это отдельные пакеты после пострелизного замера; не смешивать изменения, чтобы сохранить доказуемость baseline.
- **Старый frontend** может пропустить новый код и показать форму подтверждения без пояснения; требуется согласованный деплой backend+frontend.
- **Изменение parser влияет на fingerprint неструктурированных title** (ShortName/LastName → UnstructuredName); старые токены дополнительно становятся stale; это ожидаемо и согласовано с фиксацией исходного FullName.

## Migration Plan

1. До Apply: выполнить Plan Review, получить подтверждение владельца (уже согласовано 2026-12-18; фиксируется в change).
2. Apply: изменить parser, matcher, миграцию, DTO/OpenAPI, frontend, тесты и документацию; выполнить Verify.
3. Deploy: применить goose-миграцию OD (Up), затем выкатить backend и frontend согласованно. Старые токены версии 4 после выкатки дают `assessment_stale` и требуют повторной оценки (штатный reassessment).
4. Rollback: откатить backend/frontend; Down миграции выполнять только при отсутствии строк с `name:unstructured_site_name` (иначе Down осознанно завершится ошибкой, сохраняя аудит). Данные внешних источников не изменяются.

## Verification

- Backend из `backend/`: `go test -count=1 ./...`, `go vet ./...`, `go build ./...`, `go test -race ./internal/domain/matcher ./internal/application/services ./internal/adapters/inbound/http ./internal/adapters/outbound/site/...`, `gofmt -l` по изменённым файлам (пусто).
- Парсер/адаптеры: тесты `site/shared` (если есть), CSV и PostgreSQL: ровно 2 слова → ShortName/LastName; 1 слово → UnstructuredName; 3/4 слова → UnstructuredName без ShortName/LastName; NULL/пусто/пробелы → пустые parser-поля; FullName сохраняет исходные пробелы; CSV/PostgreSQL эквивалентны. Обновить существующие тесты, ожидающие прежний разбор 3+ слов (`Алим Бек кызы`-подобные синтетические fixtures — на новые ожидания, не меняя исходный title).
- Matcher: матрица `matching-assessment` (3+ SITE, 1-словный SITE, отсутствие имени, дата exact/missing/mismatch, конфликт CRM title/UF, стандартное 2-словное имя, `ConfirmationCodes` → `name:unstructured_site_name`); убедиться, что `RuleVersion=5` и старые тесты, ожидающие 4, обновлены осознанно.
- Services/HTTP/OpenAPI: `Assess` выдаёт новый check; `POST /api/v1/link-assessments` JSON содержит `full_name: unstructured_site_name` и birthday; `POST /api/v1/links` с подтверждением сохраняет audit code; старая версия токена → `assessment_stale`; parity-тесты OpenAPI; `go generate ./openapi` повторно без diff.
- Миграция/OD: Up/Down тесты (или интеграционные, если доступен PostgreSQL) для нового audit code, сохранения старых строк и ошибки Down при наличии нового кода. **Skipped интеграционного теста не засчитывается как проверка:** для Verify нужно либо выполнить тест на локальном PostgreSQL (`CLIENT_MATCHER_TEST_DSN`), либо выполнить статический parity-тест: все возможные `ConfirmationCodes()` (включая новые) входят в итоговый список CHECK последней миграции; при недоступности PostgreSQL зафиксировать skipped явно и не считать миграцию проверенной.
- Frontend из `frontend/`: `npm run api:types` (повторно без diff), `npm run typecheck`, `npm run lint`, `npm run test`, `npm run build`; тесты `LinkReviewStep`/App: сообщение для `unstructured_site_name`, отсутствие сообщений о различии компонентов, форма подтверждения и сохранение доступны, неизвестный код пропускается; App-тест с трёхсловной SITE-фикстурой подтверждает, что карточка записей/подтверждения показывает исходный `full_name` (M1 Plan Review).
- Корень: `git diff --check`, `openspec validate fix-unstructured-site-name-assessment --strict`, `openspec validate --all --strict`.
- Product principles check: сценарии из proposal проверить эвристическим проходом; реальный Bitrix24/PostgreSQL/браузер и исследование с сотрудниками в этом пакете не заявляются; реальные данные/примеры не добавляются.

## Open Questions

Открытых вопросов нет. Владелец согласовал пакет C (исправление представления и оценки нестандартного SITE title без изменения поиска) 2026-12-18; точная формулировка UI-сообщения может быть уточнена в рамках UX-прохода без изменения контракта.
