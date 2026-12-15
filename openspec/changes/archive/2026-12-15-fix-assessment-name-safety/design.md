# Design

## Context

См. `proposal.md` — Why. Текущее состояние проверено по коду на `895b185`:

- `backend/internal/domain/matcher/title.go`:
  - `assessTitle` получает `ufLast`, `ufFirst`, `ufPatronymic` через `client.ConfirmedTitleRoles(words, crm)`, затем вызывает `resolveTitleRole(words, site.LastName, ufLast)` и `resolveTitleRole(words, site.ShortName, ufFirst)`.
  - `resolveTitleRole` сначала ищет `UniqueNameSpan(words, site)` в title и при нахождении возвращает direct-диапазон, игнорируя подтверждённый UF-диапазон. Поэтому слово SITE может совпасть с чужим словом CRM title.
  - `titleCheck` при `role.direct && code != CodeExact` заменяет код на `CodeNormalizedMatch`; `assessTitle` возвращает `FullNameMismatch` при необъяснённом остатке.
  - `Assess` инициализирует checks `last_name`, `first_name`, `birthday`; при непустом `SourceFullName` перезаписывает первые две проверки результатом `assessTitle`.
- `backend/internal/adapters/inbound/http/handlers/assessment_handler.go`: при `FullNameMismatch != nil` заменяет `check.Code` для `FieldLastName` на `matcher.CodeMismatch`; других полей проверок нет.
- `backend/internal/domain/client/name_title.go`: `ConfirmedTitleRoles` находит уникальные диапазоны `LastName`/`FirstName`/`Patronymic` в `title` без проверки канонического порядка. При переставленных UF (title «Иванов Иван», last=Иван, first=Иванов) оба диапазона подтверждены, но `assessTitleUF` фиксирует `crm_title_uf_role_uncertain`; существующий тест ожидает только этот код, без дополнительных mismatch.
- `backend/internal/domain/client/name_search.go`: `nameAliasGroups` содержит группу `{"саша","александр","александра"}`; `buildNameAliases` создаёт все попарные связи, включая `александр ↔ александра`. `GivenNameAliases` используется matcher, `searchAliases` — поиском и `StrongMatchNameTokens`. Аудит групп и словаря: единственная старая группа с двумя официальными именами — «саша/александр/александра»; остальные прямые пары официальных имён в `searchAliases` (`георгий/егор`, `даниил/данил`, `савва/савелий`, `наталия/наталья`, `софия/софья`) — согласованные группы вариантов написания, их не меняем. Общие краткие формы (`женя`, `валя`, `слава`, `даня` и т.д.) не создают прямой пары официальных имён из-за запрета `Alias↔Alias` в `matchToken`.
- `backend/migrations` и `link/postgres`: для `assessment_rule_version` нет верхней границы или перечня значений — только `INTEGER` и CHECK `> 0` (`20261207120000_expand_confirmation_codes.sql`); отдельного хранилища токенов нет. Поэтому `RuleVersion=4` не требует миграции.
- `backend/internal/domain/matcher/assessment.go`: `RuleVersion = 3`; `ConfirmationCodes()` добавляет `name:mismatch` при `FullNameMismatch != nil` и `name:<code>` для остальных проверок кроме `exact`/`normalized_match`. `name:probable_match` и `name:mismatch` уже разрешены CHECK-ограничением OD (`20261207120000_expand_confirmation_codes.sql`).
- HTTP DTO `AssessmentCheckResponse` (`handlers/dto.go`, OpenAPI) имеет enum `field`: `last_name`, `first_name`, `birthday`; `frontend/src/features/link-review/LinkReviewStep.tsx` сопоставляет поле и код с русскими текстами.
- Пробы координатора (без изменения репозитория) подтвердили:
  - SITE, разобранный как ShortName=Егорова, LastName=Дарья, против CRM title «Егорова Дарья» (UF last=Егорова, first=Дарья, дата совпадает) → `status=ready`, `codes=[]`, checks exact/exact/birthday exact; то же для «Роман Лев».
  - `GivenNameAliases("александр","александра")=true`; `MatchNameTokens("Александр Ким","Ким Александра")=1820`; `StrongMatchNameTokens=true`.
  - `FullNameMismatch`-сценарий в HTTP превращает `last_name` в mismatch.

## Goals / Non-Goals

**Goals:**
- Исключить `ready` при перестановке ролей SITE относительно подтверждённых ролей CRM; требовать подтверждения с понятной проверкой `full_name: probable_match`.
- Сравнивать компоненты SITE с подтверждёнными ролями CRM, не позволяя прямому слову title подменять роль.
- Показывать необъяснённый остаток title отдельной проверкой `full_name: mismatch`, сохраняя корректные `last_name`/`first_name`.
- Убрать прямую алиасную связь `Александр` ↔ `Александра`, сохранив `Саша` ↔ оба официальных имени.
- Повысить `RuleVersion` до 4, чтобы старые токены оценки стали недействительными.
- Сохранить существующие статусы, коды проверок, audit-коды, схему БД и API-ключи (кроме добавления значения enum поля проверки).

**Non-Goals:**
- Изменение парсера SITE (`shared.ParseTitle`) и правил нестандартных имён (`rules/domain.md`).
- Изменение поисковой стратегии, бюджета, резерва, полноты и ранжирования кандидатов (кроме состава алиасов).
- Добавление новых кодов проверок/конфликтов, новых top-level полей assessment, новых audit-кодов и миграций OD.
- Изменение правил сохранения, fingerprint, уникальности, подтверждения и аудита (кроме версии правил).
- Изменение других находок аудита (CSV FullName, окно 200, удаление связи, авторизация).

## Domain Concepts

- **Подтверждённая роль CRM.** Диапазон слова/слов в `title`, однозначно сопоставленный с непустым UF (`ConfirmedTitleRoles`), без пересечений и без конфликта ролей CRM title/UF.
- **Перестановка ролей SITE.** Ситуация, когда оба подтверждённых CRM-диапазона согласованы с форматом title (last_name идёт первым, first_name — сразу после), а разобранные компоненты SITE совпадают с противоположными ролями: site.LastName соответствует CRM FirstName (с учётом given-алиасов), site.ShortName соответствует CRM LastName. Это не доказательство личности, а сигнал проверить порядок имени и фамилии.
- **Необъяснённый остаток title.** Случай `FullNameMismatch`: `last_name` и `first_name` согласованы, но в CRM title остаётся слово, которое не объяснено ни отчеством, ни действующей суффиксной эвристикой.
- **Прямой алиас.** Соответствие краткой формы и одного официального имени в обе стороны. Общая краткая форма не создаёт прямого алиаса между двумя официальными именами.

## Decisions

### 1. Приоритет подтверждённых ролей CRM

`Assess` уже вычисляет `crmNameConflicts := assessTitleUF(crm)` до `assessTitle`; передаём в `assessTitle` сведения о надёжности ролей. Роль `last_name`/`first_name` считается надёжной, если для неё нет конфликта `crm_title_uf_conflict` или `crm_title_uf_role_uncertain` (и UF-диапазон подтверждён). Если роли CRM противоречивы (например, переставленные UF в существующем тесте «A swapped UF roles»), для этой роли сохраняется прежний порядок выбора роли, чтобы не менять существующие checks/коды конфликта.

`resolveTitleRole(words, site, uf, preferUF)`:
- `direct := UniqueNameSpan(words, site)`.
- Если `preferUF && uf.Present()`:
  - если `direct == uf` — вернуть `{uf, direct:true}` (сохраняет normalized-совместимость дефисов/пробелов);
  - иначе вернуть `{uf, direct:false}` — подтверждённая роль имеет приоритет, слово из другого места title не используется.
- Если `preferUF` ложно или `uf` отсутствует — прежнее поведение: `direct`, если найден; иначе `uf` (при пустом `NormalizeName(site)` — пустая роль).

Это сохраняет существующие сценарии без UF и CRM title/UF конфликты (включая `TestAssessTitleUFConfirmation` и `TestAssessTitleUFRoleOrder`), но не позволяет слову SITE «украсть» слово другой подтверждённой роли.

### 2. Перестановка ролей SITE

Перед обычным расчётом `lastCheck`/`firstCheck` и до определения статуса определяем перестановку:
- обе роли `last_name` и `first_name` надёжны: подтверждены UF и для них нет CRM title/UF конфликта;
- роли CRM согласованы с порядком title: `ufLast.Start == 0 && ufLast.End <= ufFirst.Start` (не срабатывает на конфликтный случай «A swapped UF roles» и на title с ведущим лишним словом, где срабатывает `crm_title_uf_role_uncertain`);
- `titleCheck(raw, words, {NameSpan: ufFirst}, site.LastName, FieldFirstName)` имеет согласующий код (`exact`, `normalized_match`, `alias_match`, `probable_match`) и `titleCheck(raw, words, {NameSpan: ufLast}, site.ShortName, FieldLastName)` имеет согласующий код. Это покрывает и `Егорова Дарья`, и `Егорова Даша` (алиас `Даша ↔ Дарья`).

Если перестановка найдена:
- `Assess` возвращает checks `[full_name probable_match, birthday <код>]`; `last_name`/`first_name` не добавляются.
- Если `explainedRemainder(raw, words, ufLast, ufFirst, ufPatronymic)` ложно (в CRM title есть лишнее/несверенное слово), перед `birthday` добавляется также `full_name mismatch`: checks `[full_name probable_match, full_name mismatch, birthday <код>]`. Это сохраняет сигнал о лишнем слове.
- `FullNameMismatch` не устанавливается только в простом случае перестановки; при лишнем слове допустимо оставить его nil, так как проверка `full_name mismatch` уже даёт аудит `name:mismatch`; при необходимости поле заполняется для совместимости, но HTTP его не использует.
- `Status = requires_confirmation`, `ConfirmationRequired = true`.
- `ConfirmationCodes()` даёт `name:probable_match` (и `name:mismatch`, `birthday:*` при наличии); все эти коды уже разрешены CHECK OD.
- `crm_name_conflicts` формируется как обычно (если есть отдельный конфликт по отчеству и т.п.).
- `fingerprint` не меняется.

Если подтверждённые роли есть, но перестановка не найдена, используются проверки по подтверждённым диапазонам; при отсутствии подтверждённых ролей или конфликте роли — прежнее поведение. Если подтверждена только одна роль (L3), приоритет применяется только к ней; перестановка не распознаётся, но `ready` не возвращается (проверка missing/mismatch), это документированное ограничение точности сообщения.

### 3. Отдельная проверка `full_name` для необъяснённого остатка

`Assess` при `FullNameMismatch != nil` добавляет `FieldCheck{Field: FieldFullName, Code: CodeMismatch}` в checks перед `birthday`:
- обычные checks: `[last_name, first_name, birthday]` (без изменений);
- при остатке: `[last_name, first_name, full_name mismatch, birthday]`;
- `last_name`/`first_name` сохраняют свои коды (exact/normalized/alias/probable) и больше не переписываются HTTP-слоем; `assessment_handler.go` удаляет ветку подмены `FieldLastName`.
- `FullNameMismatch` остаётся в домене для совместимости `ConfirmationCodes()` (ветка добавляет `name:mismatch`; дубль с проверкой `full_name` удаляется `slices.Compact`).
- HTTP DTO/OpenAPI: в `AssessmentCheckResponse.field` добавляется значение `full_name`; `code` не меняется. Top-level ключи и `crm_name_conflicts` не меняются. Новых audit-кодов и миграций нет.
- Потребители `Assessment.Checks` итеративны: сервис/`ConfirmationCodes` обходят checks без привязки к индексам, handler сериализует как есть, frontend пропускает неизвестные пары; зависимости от обязательного наличия `last_name`/`first_name` в ветке перестановки нет (кроме тестов, которые обновляются).

### 4. Алиасы кратких имён

В `name_search.go`:
```go
var nameAliasGroups = [][]string{
    {"ваня", "иван"},
    {"саша", "александр"},
    {"саша", "александра"},
    ...
}
```
`buildNameAliases` создаёт `саша ↔ александр` и `саша ↔ александра`, но не `александр ↔ александра`. `GivenNameAliases("александр","александра")` становится `false`; оценка даёт `mismatch` (не `alias_match`), потому что `ProbableNameMatch` отклоняет вложение слова. `searchAliases` не получает прямой пары; серверный фильтр больше не формирует алиасную форму другого официального имени. Если карточка получена по другому слову или широкому проходу, локальное сопоставление может дать только префиксное/редактирующее совпадение (`MatchNameTokens` < 820), `StrongMatchNameTokens=false`, резерв не подавляется ложным сильным кандидатом. `Саша` по-прежнему даёт alias 820 и сильное совпадение с обоими официальными именами. Направление поиска `Александр`→`Александра` (кандидат длиннее) даёт префикс 700; обратное `Александра`→`Александр` — 300 (одна вставка); оба варианта не являются сильными.

Аудит словаря показал: других старых групп с двумя официальными именами нет; остальные прямые пары официальных имён (`георгий/егор`, `даниил/данил`, `савва/савелий`, `наталия/наталья`, `софия/софья`) — согласованные варианты написания из `name_spelling_variants.json`; общие краткие формы (`женя`, `валя`, `слава` и др.) не создают прямой пары официальных имён из-за запрета `Alias↔Alias`. Их не меняем; задача 1.1 фиксирует этот аудит table-driven проверкой. Если серверный фильтр Bitrix не вернёт карточку по другим условиям, она в выдачу не попадёт; это фиксируется поисковым тестом на fake portal и документацией, ручной поиск остаётся путём для таких пар.

### 5. Версия правил

`matcher.RuleVersion` повышается до 4. `TokenVersion` остаётся 2; структура claims и подпись не меняются. Токены с `RuleVersion=3` отклоняются `CreateLink` как `assessment_stale` до чтения источников; существующие тесты обновляются на новые значения. Спецификация `link-confirmation` и тесты, ссылающиеся на 3, обновляются. Проверено по миграциям: ограничений на верхнюю границу `assessment_rule_version` нет (`INTEGER` и CHECK `> 0`); миграция не требуется. Добавляется тест сохранения с актуальной версией 4 (без БД — существующие сервисные/HTTP-тесты; интеграционный тест Testcontainers — если доступен).

### 6. Frontend

- `schema.d.ts` перегенерируется `npm run api:types`; `full_name` появляется в enum поля проверки.
- `LinkReviewStep.tsx`: `fieldLabels.full_name = 'полное имя'` (строчная, как остальные подписи); сообщения:
  - `full_name` + `probable_match`: «полное имя — похоже, имя и фамилия записаны в другом порядке. Сверьте записи.»;
  - `full_name` + `mismatch`: «полное имя — в карточке Bitrix есть слова, которых нет в записи сайта. Сверьте записи.»;
  - остальные комбинации используют существующие сообщения; неизвестные пары поле/код по-прежнему безопасно пропускаются. При одновременных `probable_match` и `mismatch` показываются оба сообщения.
- `requires_confirmation` использует существующую форму подтверждения (checkbox и необязательный комментарий); новых обязательных полей и подтверждений нет, автоперехода фокуса нет. `ready` остаётся без подтверждения.

## Risks / Trade-offs

- **Перестановка ролей требует подтверждения и может добавить шаг сотруднику** для записей SITE в порядке «Фамилия Имя», которые раньше ошибочно считались `ready`. Это осознанная цена безопасности; ручной поиск и выбор не меняются, форма подтверждения уже существует.
- **Возможны ложные срабатывания перестановки**, если в разных системах слова действительно совпадают в перекрёстном порядке. Это редкий случай; он требует явного подтверждения, а не блокировки, и не создаёт связь автоматически.
- **Префиксное совпадение `Александр` → `Александра` остаётся в поиске (700).** Это не сильное совпадение и не даёт `alias_match`; полное удаление потребовало бы менять общие правила prefix/подстроки и не входит в scope.
- **Изменение RuleVersion инвалидирует действующие токены оценки.** Сотрудник увидит повторную оценку пары; это безопасно и соответствует существующему механизму `assessment_stale`.
- **Новый enum `full_name` в HTTP** требует обновления OpenAPI и сгенерированных типов; старые клиенты, игнорирующие неизвестное поле, продолжат работать, так как top-level набор ключей не меняется. Backend и frontend следует выпускать вместе: старый frontend пропустит `full_name` и покажет форму подтверждения без объяснения причины.
- **Остаточный риск без UF (M1):** для CRM-карточек с пустыми UF сохраняется прежний direct-поиск слов SITE в title; при переставленном SITE и пустых UF возможен прежний `ready`. Это вне согласованной границы «перестановка установленных ролей» и требует отдельного решения (позиционные роли title / доля карточек без UF); фиксируется в PROJECT_STATUS. Аналогично при подтверждённой только одной роли перестановка не распознаётся как `full_name probable_match`, но `ready` не возвращается (missing/mismatch).

## Verification

- Backend: `go test -count=1 ./...`, `go vet ./...`, `go build ./...`, `go test -race ./internal/domain/matcher ./internal/domain/client ./internal/application/services ./internal/adapters/inbound/http`, `gofmt -l` по изменённым файлам, `go generate ./openapi` из `backend/` (если генератор недоступен в среде, зафиксировать это отдельно и проверить parity-тесты).
- Frontend: `npm run api:types`, `npm run typecheck`, `npm run lint`, `npm run test`, `npm run build`.
- Корень: `git diff --check`, `openspec validate fix-assessment-name-safety --strict`, `openspec validate --all --strict`.
- Тесты домена: перестановка SITE (`Егорова Дарья`, `Роман Лев`, `Егорова Даша`) даёт `requires_confirmation` с `full_name probable_match`; нормальный порядок и записи без UF сохраняют прежние результаты; `FullNameMismatch` даёт checks `last_name, first_name, full_name, birthday` и сохраняет коды last/first; `ConfirmationCodes()` содержит `name:probable_match`/`name:mismatch`; `GivenNameAliases("александр","александра")==false`, `Саша` сохраняет true; `MatchNameTokens` для прямой пары не ≥820, `Strong=false`.
- Тесты HTTP/API: проверка `full_name` в `checks`, отсутствие подмены `last_name` при остатке, новые enum OpenAPI, parity-тесты, `RuleVersion=4` и отклонение токена с версией 3, существующие оценки ready/confirmation/blocked без регрессий.
- Frontend: отображение сообщений `full_name probable_match` и `full_name mismatch`, сохранение существующих сообщений и доступности, обновление mock-ответов/типов, тесты `App.safety`, `LinkReviewStep`/`App` при необходимости.
- Эвристический проход новичка по двум новым сценариям на синтетических ответах (перестановка ролей и лишнее слово в Bitrix) — как оценка по правилам, не исследование с сотрудниками.

## Open Questions

Нет: владелец уже определил, что `ready` при перестановке ролей не допускается, а `Александр` и `Александра` не являются прямыми алиасами.
