# Синтетический стенд 8.4: недостающие контроли Gate 2

Runbook пакета 8.4 change `crm-strict-verification-at-scale`. Стенд закрывает
контроли матрицы [crm-strict-verification-stand-pilot.md](crm-strict-verification-stand-pilot.md#4-матрица-ожидаемых-контролей-title),
которые нельзя надёжно воспроизвести на реальном портале естественным образом:
K4, K5, K18, K19, K20, K11b, K12, K13, K25, K26, K27, K30. Используются только
локальный fake-портал Bitrix24, временная PostgreSQL и синтетический корпус.
Существующий Go-код, OpenAPI, миграции, правила и `scripts/gate2-pilot/` не
изменяются. Реальные данные, реальный портал и реальные БД не используются.

Стенд не заменяет независимое ревью и не является разрешением на автозапись.
Наружу печатаются только агрегаты и метки контролей; фамилии, заголовки,
даты и ID карточек в `summary.json`, stdout-логи и документацию не выносятся.

## 1. Состав пакета

Каталог `scripts/gate2-stand/`:

| Файл | Роль |
| --- | --- |
| `corpus.py` | 13 семейств контролей + шум; ожидания стадий `initial`/`final` и независимый эталон счётчиков по корпусу. |
| `fake_portal.py` | HTTP `127.0.0.1:8081`, только `POST /crm.item.list.json`. |
| `load_site.py` | `public.children(id,title,birthday)` через `psql`, проверка UTC → Europe/Moscow. |
| `run_controls.py` | Проверка env, сборка приватных входных файлов `0600`, запуск CLI, сбор stdout/stderr и `summary.json`. |
| `summarize_stand.py` | Сравнение наблюдаемых стадий с ожиданиями и дельтами к эталону. |
| `test_fake_portal.py` | `unittest` семантики fake-портала. |
| `README.md` | Краткая справка по пакету. |

Python 3.9+ только со stdlib. Нужны `psql`, `go` (для сборки CLI) и локальный
PostgreSQL.

## 2. Семантика синтетического портала и профиль

`fake_portal.py` реализует контракт `adapters/outbound/crm/bitrix24/verify.go`:

- Только `POST /crm.item.list.json`; иной метод — 405, иной путь — 404;
  невалидный JSON/параметры/фильтр — 400 с `error`/`error_description`.
- Параметры: `entityTypeId=135`, `select` (строки), `order={"id":"ASC"}`,
  `filter`, `start` (неотрицательное целое). Лишние параметры отклоняются.
- `filter` — диапазон даты `>=ufCrm7_1656048422` / `<ufCrm7_1656048422`
  (даты `YYYY-MM-DD`, правая граница исключительно) и OR-группа в ключе `"0"`
  с `logic="OR"` и условиями `{"%title": "<строка>"}`.
- `%title` — подстрока после `NFC` + `lower`; `ё` и дефис сравниваются
  **буквально** (без сворачивания `ё → е` и без нормализации дефиса).
  Поэтому профиль стенда объявляет `unicode_normalized=true`,
  `case_insensitive=true`, `substring=true`, `or_logic=true`,
  `hyphen_literal=true`, `yo_equivalent=false`. Переменные `CONFIRM_*` не
  читаются: профиль захардкожен в `run_controls.PROFILE_TEMPLATE` и совпадает
  с порталом. С `yo_equivalent=false` адаптер перечисляет варианты `е/ё`,
  и `predicates_count` равен `2^(число «е» в нормализованной фамилии)`.
- Пагинация: страница 50 строк, сортировка по числовому `id`;
  `result.items`, `total`, `next` только при `start + len(page) < total`.
- Отказы по семействам через уникальный день SITE или фамилию предиката:
  403 `ACCESS_DENIED`; 429 `QUERY_LIMIT_EXCEEDED` с `Retry-After`.
- Карточки семейств: `hidden=true` полностью исключается из выдачи и `total`;
  `omit_birthday=true` отдаёт карточку без поля `ufCrm7_1656048422` в `select`.

## 3. Временная PostgreSQL на 6432

Каталог данных создаётся во временном приватном месте, кластер живёт только на
время прогона. Порт `6432` и loopback `127.0.0.1` обязательны для проверок
`run_controls.py`.

```sh
BASE=$(mktemp -d /private/tmp/gate2stand-pg.XXXXXXXX)
mkdir -m 700 "$BASE" "$BASE/sock"
initdb -D "$BASE/data" -U standadmin --auth=trust --encoding=UTF8 --locale=C
pg_ctl -D "$BASE/data" -l "$BASE/pg.log" \
  -o "-p 6432 -h 127.0.0.1 -k $BASE/sock" start
psql -X -q -h 127.0.0.1 -p 6432 -U standadmin -d postgres \
  -c 'CREATE DATABASE stand_site OWNER standadmin;'
```

`load_site.py` создаёт `public.children(id BIGINT PRIMARY KEY, title VARCHAR NULL,
birthday TIMESTAMP NULL)` (либо `--recreate` для пересоздания) и вставляет
синтетические SITE-записи семейств. `birthday` пишется как timestamp без зоны
`D 00:00:00`; после вставки SQL-запрос проверяет, что
`((birthday AT TIME ZONE 'UTC') AT TIME ZONE 'Europe/Moscow')::date` даёт
целевую дату.

```sh
SITE_HOST=127.0.0.1 SITE_PORT=6432 SITE_NAME=stand_site \
SITE_USER=standadmin SITE_PASSWORD=synthetic \
  python3 scripts/gate2-stand/load_site.py
# sites=13 verified=13
```

Допустим также `SITE_DSN` (пароль берётся из `SITE_PASSWORD`, если задан).
По завершении кластер останавливается:

```sh
pg_ctl -D "$BASE/data" stop -m fast
```

## 4. Сборка CLI и окружение прогона

```sh
cd backend
go build -tags=integrationdiagnostic \
  -o /private/tmp/gate2stand-bin/integration-diagnostic \
  ./cmd/integration-diagnostic
```

Диагностический CLI в `production-direct` требует полный набор `SITE_*`/`OD_*`
и **запрещает любые `PG*` переменные** (`productionPoolConfig` падает при
наличии даже пустой переменной). Перед прогоном их нужно снять, например
`env -u PGDATABASE`. `run_controls.py` проверяет это заранее и возвращает 2.

Соединение с OD в режиме `--only strict-verification-diagnostic` не выполняется:
`OD_*` нужны только для валидации production-конфигурации, значения
синтетические.

| Переменная | Значение |
| --- | --- |
| `DIAG_BIN` | путь к собранному `integration-diagnostic` |
| `CRM_SOURCE` | `bitrix24` |
| `SITE_SOURCE` | `postgres` |
| `DB_TRANSPORT` | `production-direct` |
| `WEBHOOK_URL` | строго `http://127.0.0.1:8081/` |
| `AUTO_LINK_ENABLED` | `false` (или не задана) |
| `SITE_HOST`, `SITE_PORT` | `127.0.0.1`, `6432` |
| `SITE_NAME`, `SITE_USER`, `SITE_PASSWORD` | синтетические значения кластера |
| `OD_HOST`, `OD_PORT` | `127.0.0.1`, `15433` |
| `OD_NAME`, `OD_USER`, `OD_PASSWORD` | синтетические непустые значения |
| `RUN_VERIFIED_AT`, `RUN_VALID_UNTIL` | RFC3339, текущее время внутри окна (не более суток) |
| `VERIFICATION_PAGE_PAUSE` | `0ms` (необязательно; допустимо неотрицательное значение) |
| `VERIFICATION_PROFILE_*` | не задавать: частичная группа отклоняется валидацией конфигурации |

Остальные параметры (`VERIFICATION_TIMEOUT=15s`, `CASE_PROCESSING_TIMEOUT=60s`,
`VERIFICATION_MAX_PAGES=20`, `DISCOVERY_LEASE=2m`) можно не переопределять:
дефолты удовлетворяют инварианту `CASE_PROCESSING_TIMEOUT ≥ 2×VERIFICATION_TIMEOUT+30s`
и `DISCOVERY_LEASE > CASE_PROCESSING_TIMEOUT`, а при паузе `0ms` таймаут с
запасом.

## 5. Порядок прогона

```sh
NOW=$(python3 -c "from datetime import datetime,timezone; print(datetime.now(timezone.utc).replace(microsecond=0).strftime('%Y-%m-%dT%H:%M:%SZ'))")
UNTIL=$(python3 -c "from datetime import datetime,timedelta,timezone; print((datetime.now(timezone.utc).replace(microsecond=0)+timedelta(hours=2)).strftime('%Y-%m-%dT%H:%M:%SZ'))")
OUT=$(mktemp -d /private/tmp/gate2stand-run.XXXXXXXX)

env -u PGDATABASE \
  DIAG_BIN=/private/tmp/gate2stand-bin/integration-diagnostic \
  CRM_SOURCE=bitrix24 SITE_SOURCE=postgres DB_TRANSPORT=production-direct \
  WEBHOOK_URL=http://127.0.0.1:8081/ AUTO_LINK_ENABLED=false \
  SITE_HOST=127.0.0.1 SITE_PORT=6432 SITE_NAME=stand_site \
  SITE_USER=standadmin SITE_PASSWORD=synthetic \
  OD_HOST=127.0.0.1 OD_PORT=15433 OD_NAME=stand_od \
  OD_USER=stand_od OD_PASSWORD=synthetic \
  VERIFICATION_PAGE_PAUSE=0ms \
  RUN_VERIFIED_AT="$NOW" RUN_VALID_UNTIL="$UNTIL" \
  python3 scripts/gate2-stand/run_controls.py "$OUT"
```

`run_controls.py`:

1. проверяет окружение (при ошибке — код 2, CLI не запускается);
2. собирает в каталоге `$OUT` (`0700`) `portal_corpus.json` и входные файлы
   `<CONTROL>.input.json` (`0600`, `{site_id, profile}`);
3. поднимает `fake_portal.py` на `127.0.0.1:8081` (или ждёт внешний при
   `--external-portal`), для каждого контроля последовательно запускает
   `integration-diagnostic --only strict-verification-diagnostic --input <file>`;
4. сохраняет `<CONTROL>.stdout.json`, `<CONTROL>.stderr.log` (`0600`) и
   `runs.json` с кодами выхода;
5. останавливает портал и формирует `summary.json`.

Коды выхода `run_controls.py`: `0` — все контроли `pass`/`observation`
совпали; `1` — есть `fail` или несовпавшее наблюдение, либо неожиданный код
CLI; `2` — окружение/предусловие не выполнены или CLI вернул 2 (невалидный
вход/конфигурация, «BLOCKED»).

Повторная сводка без запуска CLI:

```sh
python3 scripts/gate2-stand/summarize_stand.py "$OUT"
```

`summary.json` содержит по каждому контролю: статус (`pass`/`fail`/`observation`),
`matched`, `mismatches`, наблюдаемые поля стадий `initial`/`final`
(`coverage`, `reason`, `classification_reason`, `predicates_count`, `pages_read`,
`records_examined`, `unique_records`, `duplicate_rows`, `eligible_count`,
`competing_count`, `http_attempts`, `http_failures`, `branch_a_*`, `branch_b_*`),
эталонные счётчики корпуса и дельты `unique_records`/`branch_b_records` к
`reference.surname_matches`, `branch_a_records` к `reference.day_matches`.
Фамилии и ID в сводку не входят.

## 6. Протокол ожидаемых исходов

Обозначения: `A/B` — ветви `VerifyStrict` (диапазон даты / `%title`).
При успешном чтении адаптер всегда проходит обе ветви, поэтому
`pages_read = branch_a_pages + branch_b_pages`, `http_attempts = pages_read`.
`exit` — код `integration-diagnostic`; `overall` — `overall_status` из stdout.
Ожидания совпадают с фактическим поведением адаптера и unit-тестами; при
расхождении с матрицей пилота приоритет у фактического поведения (см. §7).

| Контроль | Тип | Ожидаемый исход (`initial`; `final` при отличии) | Источник в тестах/коде |
| --- | --- | --- | --- |
| K4 | assert | `complete`, `competing=1` (`crm_birthday_missing`), `eligible=0`, B=1, `pages=2`, `http=2`, exit 0, `COMPLETE`. | `verify_test.go::TestVerifyStrictDayAndFullMissingAndInvalidDates`, `strict_test.go::TestClassifyCandidate`, `strict_verification_test.go`, `test_fake_portal.py::FilterSemanticsTest` |
| K5 | assert | то же с `crm_birthday_invalid`; `predicates_count=4` (2 «е» в фамилии), B=1. | `TestVerifyStrictDayAndFullMissingAndInvalidDates`, `TestClassifyCandidate`, `TestVerifyStrictTitlePredicatesYooVariants` |
| K18 | assert | 50 карточек: `complete`, `eligible=1`, `competing=0`, A=1 (дата), B=1 (50 строк), `records=51`, `unique=50`, `dup=1`, `pages=2`, `http=2`, exit 0. | `verify_test.go::TestVerifyStrictTwoEligibleCandidatesBeyondTop50`, `TestVerifyStrictDayAndTitlePageBoundary`, `test_fake_portal.py::PaginationTest::test_fifty_cards_have_no_next` |
| K19 | assert | 51 карточка: `complete`, B=2 (`branch_b_records=51`), A=1, `records=52`, `unique=51`, `dup=1`, `pages=3`, `http=3`, exit 0. | `TestVerifyStrictTwoEligibleCandidatesBeyondTop50`, `TestVerifyStrictTwoEligibleCandidatesOnLastAllowedPage`, `PaginationTest::test_fifty_one_cards_second_page` |
| K20 | assert | 51 + конкурент без даты в конце B: `complete`, `eligible=1`, `competing=1` (`crm_birthday_missing`), B=2, `records=52`, `unique=51`, `pages=3`, exit 0. | `TestVerifyStrictDayAndFullMissingAndInvalidDates`, `TestVerifyStrictDayAndTitleDedupAndConflict`, `PaginationTest::test_fifty_one_cards_second_page` |
| K11b | assert | Дефис с пробелами: A=1 (дата), B=0 (литеральный дефис), `complete`, `competing=1` (`crm_multiple_people`), `eligible=0`, `pages=2`, exit 0. | `strict_test.go::TestClassifyCandidate` (hyphen/4 tokens), `verify_test.go::TestBuildStrictTitlePredicatesProof` (`hyphen literal`), `test_fake_portal.py::FilterSemanticsTest::test_hyphen_is_literal` |
| K12 | assert | Несколько людей в title: A=1, B=1, `complete`, `competing=1` (`crm_multiple_people`), `records=2`, `unique=1`, `dup=1`, `pages=2`, exit 0. | `TestClassifyCandidate` (`crm multiple people`, `and conjunction`), `TestVerifyStrictDayAndTitleDedupAndConflict`, `test_fake_portal.py::FilterSemanticsTest::test_or_group_matches_any_predicate` |
| K13a | assert | Латиница в SITE: `unknown`, `reason=site_name_unusable`, `classification_reason=site_mixed_script`, `predicates_count=0`, `pages=0`, `http=0`, exit 1, `INCOMPLETE`, `plan_changed=false`. | `strict_verification_test.go::TestStrictSiteReason`, `strict_verification_plan_test.go::TestBuildStrictVerificationPlan`, `strict_verification_diagnostic_test.go::TestStrictVerificationDiagnosticPreflightUnknownDoesNotCallVerifier` |
| K13b | assert | Латиница в title CRM: A=1 (дата), B=0 (кириллический предикат), `complete`, `eligible=0`, `competing=0`, `classification_reason=no_eligible_candidate`, `pages=2`, exit 0. | `TestClassifyCandidate` (`crm all latin`, `crm mixed script`), `TestVerifyStrictDayAndTitleModeStage` |
| K25 | assert | Карточка без поля даты: `unknown`, `reason=field_not_visible`, `classification_reason=no_eligible_candidate`, `pages=0`, `records=0`, `http_attempts=1`, `http_failures=0`, exit 1; `final` то же. | `verify_test.go::TestVerifyStrictMissingFieldNotVisible`, `TestVerifyStrictDayAndTitleModeStage`, `test_fake_portal.py::PaginationTest::test_select_and_omitted_birthday` |
| K26 | assert | 403 `ACCESS_DENIED`: `unknown`, `reason=access_denied`, `classification_reason=no_eligible_candidate`, `http_attempts=1`, `http_failures=1`, `pages=0`, exit 1. | `verify_test.go::TestVerifyStrictRightsAndErrors`, `test_fake_portal.py::HTTPContractTest::test_access_denied_fault` |
| K27 | observation | Скрытая карточка-конкурент есть в корпусе и эталоне (`surname_matches=2`), но портал её не отдаёт: `complete`, `eligible=1`, `competing=0`, `records=2`, `unique=1`, `dup=1`, `pages=2`, exit 0; дельта `unique` к эталону `-1`, `matched=true`, статус `observation`. | эталон `corpus.py::reference_counts`; `test_fake_portal.py::PaginationTest::test_hidden_cards_excluded_from_total`; `TestVerifyStrictDayAndTitleDedupAndConflict` |
| K30 | assert | 429 + `Retry-After: 120` на A: `initial` — `incomplete`, `reason=quota`, `classification_reason=no_eligible_candidate`, `http=1`, `http_failures=1`, `pages=0`; `final` в том же процессе — cooldown: `incomplete`, `reason=quota`, `classification_reason=""`, `http=0`, `http_failures=0`; exit 1, `INCOMPLETE`, `plan_changed=false`. | `verify_test.go::TestVerifyStrictQuotaCooldown`, `TestVerifyStrictQuotaHonorsServerRetryAfter`, `TestVerifyStrictQuotaServerRetryAfterNotCapped`, `test_fake_portal.py::HTTPContractTest::test_rate_limit_fault_with_retry_after` |

Сквозные инварианты двойного прохода и CLI подтверждаются также:
`strict_verification_diagnostic_test.go::TestStrictVerificationDiagnosticDoublePass`,
`TestStrictVerificationDiagnosticSamePlanAcrossStages`,
`cmd/integration-diagnostic/strict_diagnostic_test.go::TestStrictDiagnosticScenarioWithoutWrites`,
`TestStrictDiagnosticInputValidation`, `TestStrictDiagnosticRejectsUnsafeInputFile`.

## 7. Примечания и отличия от матрицы пилота

Зафиксированы фактические исходы стенда; корпус и ожидания подгонялись только
под подтверждённое unit-тестами поведение адаптера, не под матрицу §4 пилота.

- **`pages_read` в K18/K19/K20**: матрица пилота указывала `pages_read=1` для
  K18, но успешный `VerifyStrict` всегда читает и ветвь A (диапазон даты), и
  ветвь B (`%title`), поэтому фактическое `pages_read` равно 2 (A=1, B=1) и
  `http_attempts=2`. Для K19/K20 — 3 (A=1, B=2).
- **K11b**: матрица допускала `complete` либо `unknown/title_filter_unverified`.
  Фактически при `hyphen_literal=true` и `yo_equivalent=false` ветвь B по
  литеральному дефису карточку с раздельными дефисом и пробелами не находит
  (B=0), но ветвь A того же дня возвращает карточку; title из 4 токенов даёт
  `competing=1` (`crm_multiple_people`). «Тихого» пропуска нет, но и допуска
  нет, поэтому контроль — `assert` на эти счётчики.
- **K13**: разделён на K13a (латиница SITE) и K13b (латиница CRM). Для SITE
  порт-причина `site_name_unusable` (в `classification_reason` сохраняется
  `site_mixed_script`); исполнение останавливается до HTTP (`http=0`). Для CRM
  карточка читается (A=1), но классифицируется `not_eligible`, итог `complete`
  с `no_eligible_candidate`.
- **K25**: ошибка декодирования отсутствующего поля фиксируется до инкремента
  страницы: `pages_read=0`, `records=0`, но `http_attempts=1` и
  `http_failures=0` (транспорт ответил 200).
- **K27**: статус `observation`, а не `assert`: скрытая карточка опровергает
  допущение видимости только как наблюдение. При совпадении дельты `-1` и
  `competing=0` статус остаётся `observation`, а `run_controls.py`/`summarize_stand.py`
  возвращают 0; несовпадение наблюдения — код 1.
- **K30**: `final` стадия в том же процессе срабатывает на cooldown и
  возвращается раньше `finalizeStrictVerification`, поэтому
  `classification_reason` пустая, а `http_attempts=0`. Это ожидаемое
  эксплуатационное поведение квоты. Корректность `final` зависит от
  внутрипроцессного cooldown: семейство K30 должно оставаться последним в
  `_build_families` (`corpus.py`), иначе cooldown может «протечь» в следующий
  контроль (review M5). Счётчик `predicates_count = 2^(число «е»)` в `corpus.py`
  валиден только при фиксированном профиле стенда (`hyphen_literal=true`,
  лимит 16; review M6).
- Стадии диагностического CLI не экспортируют `retry_after` и `unique_crm_id`,
  поэтому сводка не проверяет их (review M4; изменение Go-кода вне scope 8.4).
- `fake_portal._parse_day` принимает `YYYY-MM-DD HH:MM:SS` по первым десяти
  символам, тогда как адаптер классифицирует такой формат как invalid-дату;
  корпус этот формат не использует (review M2).
- `fake_portal.matches_filter` допускает фильтр с одной границей даты; контракт
  адаптера — всегда пара `>=`/`<`, регресс с одной границей отловится только по
  счётчикам (review M3).
- **K28** (неподтверждённая семантика профиля) в стенд не входит: профиль
  стенда фиксирован и валиден, контроль покрыт Go unit-тестами плана и
  профиля. K21/K22 (бюджет страниц), K29 (целостность пагинации), K6/K6b,
  K1–K3, K7–K10, K14–K17, K23, K24 остаются на unit/integration-тестах
  адаптера и реальном пилоте.
- Синтетический портал моделирует только чтение `crm.item.list` и отказы
  403/429; права реального портала и реальная область видимости не
  моделируются.

## 8. Проверки пакета без сети и БД

```sh
python3 -m unittest discover -s scripts/gate2-stand -p 'test_*.py'
python3 scripts/gate2-stand/corpus.py
python3 scripts/gate2-stand/load_site.py --dry-run
RUN_VERIFIED_AT=2026-12-30T00:00:00Z RUN_VALID_UNTIL=2026-12-30T23:59:59Z \
  python3 scripts/gate2-stand/run_controls.py /private/tmp/gate2stand-out --prepare-only
git status --short
git diff --check
```

`run_controls.py --prepare-only` не поднимает портал, не запускает CLI и не
обращается к БД; он создаёт только приватные входные файлы и
`portal_corpus.json` с правами `0600` в каталоге `0700`.
