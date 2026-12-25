# Диагностика интеграций на Ubuntu

Команда проверяет классический REST Bitrix24 через локальный прокси на порту 8081, SITE PostgreSQL на порту 6432 и OD PostgreSQL на порту 15433. Запускайте бинарник непосредственно на целевом Ubuntu-хосте в том сетевом пространстве, где приложению доступен IPv4 loopback. Утилита выполняет диагностические чтения. HTTP API приложения, Compose и Goose в этом запуске отсутствуют. Единственная настройка состояния сессии PostgreSQL — штатный OD-хук `SET SESSION search_path TO apps`. Таблицы, схемы и временные объекты не создаются.

## Окружение и сборка

Используйте тот же защищённый механизм передачи окружения, который подготовлен для приложения. `config.Load()` вызывается один раз и требует полную production-конфигурацию для `--only all`, `--only bitrix`, `--only site` и `--only od`. Флаг выбирает только фактически открываемые соединения и выполняемые проверки. Окружение содержит `CRM_SOURCE=bitrix24`, `DB_TRANSPORT=production-direct`, `SITE_SOURCE=postgres`, `WEBHOOK_URL` с loopback HTTP base path `/`, а также `SITE_HOST`, `SITE_PORT`, `SITE_NAME`, `SITE_USER`, `SITE_PASSWORD` и одноимённые параметры с префиксом `OD_`. Хосты должны быть `127.0.0.1`. Для SITE и OD используется production `sslmode=disable`. Поддерживается штатный запрет конфликтующих переменных `PG*`. Файлы окружения утилита не загружает.

Сборка выполняется на машине разработки. На Ubuntu достаточно подходящего бинарника. Go, Docker и клиенты баз данных для запуска не требуются. Все диагностические Go-файлы компилируются по тегу `integrationdiagnostic`.

```bash
cd backend

go test -tags=integrationdiagnostic ./cmd/integration-diagnostic/... ./internal/platform/db ./internal/adapters/outbound/crm/bitrix24 ./internal/adapters/outbound/site/postgres
go vet -tags=integrationdiagnostic ./cmd/integration-diagnostic/... ./internal/platform/db ./internal/adapters/outbound/crm/bitrix24 ./internal/adapters/outbound/site/postgres

GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -tags=integrationdiagnostic -o /tmp/integration-diagnostic-linux-amd64 ./cmd/integration-diagnostic
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -tags=integrationdiagnostic -o /tmp/integration-diagnostic-linux-arm64 ./cmd/integration-diagnostic
```

## Защищённый файл контрольных значений

Создайте файл с правами `0600` в `$XDG_RUNTIME_DIR` или другом подтверждённом tmpfs под текущим пользователем. Редактируйте локальным редактором без swap, backup и истории. Для Vim подходит следующий способ. Значения вводятся внутри редактора. Выключите shell xtrace и исключите печать файла или подстановку его содержимого в аргументы команды.

```bash
set +x
umask 077
: "${XDG_RUNTIME_DIR:?укажите доступный приватный tmpfs}"
diagnostic_input=$(mktemp "$XDG_RUNTIME_DIR/integration-diagnostic.XXXXXXXX")
vim -n -i NONE -u NONE -- "$diagnostic_input"
```

Максимальный размер файла — 16 KiB. Допустим обычный файл текущего эффективного пользователя с правами только владельца. JSON проверяется на точные имена ключей, типы, дубликаты, лишний документ, диапазоны и длины. Ниже синтетический пример. Поля и блоки можно опускать.

```json
{
  "bitrix": {
    "control_item_id": "123",
    "field_fragments": {"title":"имер","last_name":"разец","first_name":"зец","patronymic":"мер"},
    "or_probe_field": "last_name",
    "adapter_search_query": "пример запроса",
    "pagination_query": "пример фильтра",
    "expected_birthday": "2000-01-01",
    "date_filter_field": "last_name"
  },
  "site": {
    "control_site_id": "123",
    "expected_backend_database": "podari",
    "expected_backend_user": "podari"
  },
  "admin_confirmations": {
    "bitrix_ingress_logging_confirmed": false,
    "bitrix_ingress_logging_risk_accepted": false,
    "site_db_logging_confirmed": false,
    "site_db_logging_risk_accepted": false,
    "site_pgbouncer": {"pool_mode":"unknown","pgbouncer_version":"unknown","max_prepared_statements":null,"dba_confirmed":false},
    "od_route": {"route":"unknown","pool_mode":"unknown","dba_confirmed":false}
  }
}
```

- Для Bitrix выберите одну известную видимую карточку. Подберите редкий буквенный фрагмент внутри значения каждого доступного поля. Фрагмент должен позволить встретить карточку на первой странице. Для `or_probe_field` укажите имя одного из заполненных ключей `title`, `last_name`, `first_name`, `patronymic`. Остальные условия получат случайные неперсональные значения с крайне малой вероятностью совпадения. `adapter_search_query` укажите так, чтобы при обычном поиске карточка вошла в ранжированный результат. `expected_birthday` задаётся как календарная дата, известная администратору.
- Для `pagination_query` используйте уже известную ограниченную выборку с чуть более чем 50 совпадениями. Утилита проверит до двух страниц. Для `site.control_site_id` укажите одну существующую запись, доступную штатной роли. ID задаются положительными десятичными строками без ведущих нулей.
- Перед `bitrix_ingress_logging_confirmed=true` получите подтверждение оператора, что локальный proxy и ingress не сохраняют тела POST, фильтры и ответы с записями. Если состояние логирования неизвестно, `bitrix_ingress_logging_risk_accepted=true` разрешает `list/get` с явным принятием риска. При первой попытке запроса `list/get` с этим разрешением в `bitrix.observations` появляется `"ingress_logging_risk_accepted": true`. Если оба флага равны `true`, действует подтверждение оператора. По умолчанию оба флага равны `false`, выполняется только `fields`, а все необязательные Bitrix-проверки, зависящие от `list/get`, получают статус `SKIP_INGRESS_LOGGING_NOT_CONFIRMED`. При успешном `fields` такой прогон завершается с кодом 2.
- Укажите `site_db_logging_confirmed=true`, если для целевого SITE endpoint и этого диагностического запуска подтверждено, что SQL-логирование и инфраструктурное логирование не сохраняют bind-параметры и значения записей. При неизвестном состоянии логирования `site_db_logging_risk_accepted=true` разрешает контрольное чтение с явным принятием риска. Состояние логирования при этом остаётся неизвестным.
- Если разрешение получено только через принятие риска, `site.observations.site_db_logging_risk_accepted=true` появляется при фактической попытке контрольного чтения, в том числе при ошибке чтения. Если оба флага равны `true`, действует подтверждение оператора и отметка о принятии риска отсутствует.
- По умолчанию оба флага равны `false`. Если задан `control_site_id`, контрольное чтение пропускается со статусом `SKIP_SITE_DB_LOGGING_NOT_CONFIRMED`. Каталожные проверки выполняются, а итоговый код при отсутствии технических отказов равен 2.
- Для SITE DBA подтверждает точную пару endpoint/database/user, эффективный режим PgBouncer, версию и `max_prepared_statements`. Режимы `session` и `transaction` проверяются вместе с фактическим параметризованным чтением через `QueryExecModeExec`. Этот путь не зависит от именованных prepared statements, поэтому допустим `0`. `null` означает, что значение отсутствует в аттестации, например для версии без настройки. `statement` в подтверждённой конфигурации даёт отказ.
- Для OD `route` принимает `direct`, `pgbouncer`, `unknown`. `pool_mode` принимает `session`, `transaction`, `statement`, `unknown`, `not_applicable`. Для прямого маршрута используйте `direct` и `not_applicable`. Для PgBouncer требуется `session`. `dba_confirmed=true` означает внешнюю аттестацию фактического маршрута и пары endpoint/database/user. Утилита достоверность заявления не устанавливает.

`SITE_NAME` и `SITE_USER` задают клиентские параметры подключения к PgBouncer. В текущем окружении клиент запрашивает `site` под ролью `ext_gress`, а PostgreSQL возвращает базу `podari` и роль `podari`. Укажите `expected_backend_database` и `expected_backend_user` вместе, чтобы сравнить с ними `current_database()` и обе роли `current_user` и `session_user`. Сетевой маршрут и параметры подключения определяет окружение. Если оба поля опущены, диагностика сравнивает фактические значения с `SITE_NAME` и `SITE_USER`. В отчёте для проверки идентичности выводятся только `db_matches`, `role_matches` и `postgres_version_num`. Для режима, версии и параметров PgBouncer требуется отдельная аттестация DBA.

```bash
./integration-diagnostic --only bitrix --input "$diagnostic_input"
./integration-diagnostic --only site --input "$diagnostic_input"
./integration-diagnostic --only od --input "$diagnostic_input"
./integration-diagnostic --only all --input "$diagnostic_input"
# После окончания нужных запусков
rm -- "$diagnostic_input"
```

По умолчанию `--only all`. Файл удаляет администратор после проверки. В stdout выводится один обезличенный JSON-объект. Неизвестные ошибки заменяются фиксированными категориями. HTTP-ответы обрабатываются в памяти. Максимальный размер всего тела ответа, включая JSON-обёртку, составляет 2 MiB для `crm.item.fields` и 1 MiB для `crm.item.list` и `crm.item.get`. При превышении соответствующего лимита возвращается статус `RESPONSE_TOO_LARGE`. Отчёт содержит только разрешённые статусы, формы полей и признаки проверок. Память процесса освобождается обычными средствами Go.

## Проба фильтра даты рождения

Для `--only bitrix` задайте `bitrix.date_filter_field` со значением `title`, `last_name`, `first_name` или `patronymic`, непустой фрагмент в соответствующем ключе `field_fragments` и канонический `expected_birthday` в формате `YYYY-MM-DD`. Пустой или отсутствующий ключ даёт `SKIP_NO_CONTROL`. Некорректная комбинация, неизвестный ключ или файл крупнее 16 KiB дают `INVALID_INPUT`.

Проба требует подтверждения ingress или принятия риска, успешных `fields`, нахождения контрольной карточки по `substring_<field>` на первой странице и подтверждения её даты через `get` и `date_format`. При отсутствии допуска используется `SKIP_INGRESS_LOGGING_NOT_CONFIRMED`. Следующие гейты дают `SKIP_FIELDS_FAILED`, `SKIP_ANCHOR_NOT_CONFIRMED` или `SKIP_CONTROL_BIRTHDAY_NOT_CONFIRMED`. Пропуск не добавляет list-запросов.

| Проверка | Условия и результат |
|---|---|
| `date_filter_day_range` | `>=` полуночи ожидаемой даты и `<` полуночи следующей. Ожидается наличие контроля. |
| `date_filter_other_day` | Дневной диапазон для следующего дня. Ожидается отсутствие контроля. |
| `date_filter_eq` | `=` с `YYYY-MM-DD`. Результат `OBSERVED_CONTROL_PRESENT` или `OBSERVED_CONTROL_ABSENT`. |
| `date_filter_invalid` | `=` с синтетическим значением `2000-02-30`. Наблюдение формы ответа. |
| `date_filter_empty` | `SKIP_EMPTY_DATE_UNSUPPORTED` без HTTP-вызова. Пропуски даты измеряет `dates.missing` в `bitrix-anomalies`. |

Каждая активная проба запрашивает одну первую страницу без повторов. Сейчас отправляется до четырёх дополнительных `crm.item.list` при верхнем пределе в пять. В объекте `filter` условия даты соединяются по AND с вложенной OR-группой якоря. Границы ISO-8601 используют `+03:00` как допущение Europe/Moscow. Документация описывает операторы даты и смещение. Фактические тип `date` или `datetime` и формат ответа учитываются при интерпретации. [Официальная документация crm.item.list](https://apidocs.bitrix24.ru/api-reference/crm/universal/crm-item-list.html)

Первые две пробы дают `PASS`, `FAIL_CONTROL_NOT_FOUND` или `FAIL_CONTROL_PRESENT`. `FAIL_FILTER_FORM` возможен только для `date_filter_day_range` и `date_filter_other_day` при явном отказе формы фильтра. Отказ портала на наблюдательных `date_filter_eq` и `date_filter_invalid` даёт `OBSERVED_FORM_REJECTED` и не влияет на итог проверки. HTTP 401/403/404 и прочие 4xx без признака отказа фильтра, 5xx, таймаут и транспортная ошибка дают `UNKNOWN`. `observations.date_filter` содержит только число строк первой страницы, присутствие контроля и фиксированные признаки формы или причины. Проба измеряет поведение на первой странице якорной выборки. INFO адаптера с `origin=diagnostic` пишется в stderr, stdout содержит один JSON.

## Диагностика аномалий Bitrix

Режим `--only bitrix-anomalies` использует только `WEBHOOK_URL=http://127.0.0.1:8081/`. Передайте через `--input` обычный файл текущего пользователя без прав группы и остальных и без симлинка. Максимальный фактический размер всего JSON-файла составляет 16 KiB (16 384 байта), включая ключи, пробелы и JSON-экранирование. Значение `bitrix_ingress_logging_confirmed=true` подтверждает, что локальный proxy и ingress не сохраняют тела запросов, фильтры и ответы с записями.

```json
{
  "version": 1,
  "bitrix_ingress_logging_confirmed": true,
  "rows": [{
    "row": 1,
    "category": "multi_word",
    "site_title": "Синтетический пример записи",
    "site_date": "2001-02-03",
    "variants": [
      {"id": 1, "category": "fragment", "query": "Синтетический"},
      {"id": 2, "category": "alternative", "query": "Пример"}
    ]
  }]
}
```

- Допустимы 1–8 строк и 1–8 вариантов на строку. `row` и `id` задаются целыми числами от 1 до 8 и уникальны в своём списке.
- Категории строк — `missing_title`, `single_word`, `multi_word`, `other`. Категории вариантов — `exact`, `fragment`, `alternative`, `other`. Категория отражает замысел оператора. Для каждого варианта отправляется отдельный `%`-фильтр по каждому из четырёх CRM-полей.
- `site_title` обязателен, допустима пустая строка. `site_date` принимает `YYYY-MM-DD`, `null` или отсутствие поля. Декодированные значения `site_title` и `query` ограничены 512 байтами каждое. `query` должен быть непустым и без управляющих символов, `%_*?` и обратной косой черты. Лимиты полей и количества элементов действуют вместе с лимитом файла. Например, уже 64 запроса по 512 байт занимают 32 KiB без остального JSON.

```bash
./integration-diagnostic --only bitrix-anomalies --input "$diagnostic_input"
```

| Флаг | По умолчанию | Допустимые значения |
|---|---:|---|
| `--max-http-attempts` | 100 HTTP-попыток | 1–1000 за запуск, включая повторы |
| `--max-pages-per-variant` | 8 страниц на вариант | 4–100 суммарно по четырём полям |
| `--max-gets` | 40 HTTP-попыток `get` | 1–1000 за запуск, включая повторы |
| `--deadline` | 45 секунд на проверку | Положительная длительность до 10m |
| `--min-request-interval` | 100 мс между запросами | Положительная длительность в пределах deadline |

Первые страницы четырёх полей запрашиваются перед продолжениями. HTTP 429 и REST-коды `QUERY_LIMIT_EXCEEDED` и `OPERATION_TIME_LIMIT` останавливают дальнейшие запросы. При HTTP 500/502/503/504 без REST-ошибки допускается один повтор внутри логического вызова с учётом `Retry-After` и общих бюджетов.

Вместимость запуска зависит от количества вариантов, страниц, уникальных карточек и повторных HTTP-попыток. Перед запуском оцените бюджет. На вариант планируйте четыре запроса первых страниц, плюс ожидаемые продолжения. На уникальный CRM ID планируйте одну попытку `get`, оставляя запас попыток и времени на повторы. При необходимости проверяйте записи небольшими партиями.

Один CRM ID может встретиться в нескольких вариантах. Счётчик `found_unique` строки учитывает объединение уникальных ID, поэтому сложение счётчиков вариантов может завысить итог. Для каждого уникального ID выполняется один логический `get` за запуск. После окончательной ошибки `get` карточка учитывается как непрочитанная и повторно в этом запуске не запрашивается, даже если тот же ID встречается в другой строке.

JSON в stdout содержит `overall_status` и `rows`. Каждая строка и вариант содержат счётчики найденных уникальных и полученных карточек, агрегаты имени и даты и фиксированные причины неполноты. `missing_name_fields` перечисляет счётчики в порядке `title`, `last_name`, `first_name`, `patronymic`. `fields` содержит `pagination_status`, `search_status` и счётчик наблюдавшихся ID для каждого поля. `card_status` относится к получению наблюдавшихся карточек, `analysis_status` отражает возможность классификации. На каждую найденную карточку приходится один исход даты из `match`, `different`, `missing`, `invalid_or_unread` и `site_unavailable`. После изменения между `list` и `get` классификация использует данные `get` и отмечает изменение кодом `CARD_CHANGED`.

Код выхода 0 соответствует `COMPLETE`. Код 1 сопровождает `INCOMPLETE` при установленном сбое или `UNKNOWN` при недостатке сведений для подтверждения полноты. Уже наблюдавшиеся результаты входят в обе сводки. Код 2 означает отказ до запросов.

Итоговый `COMPLETE` означает полноту обработки видимой выдачи каждого конкретного фильтра в запуске. Страницы получены до подтверждённого конца, `next` и `total` согласованы, возвращённые карточки получены и проверены. При чтении отчёта различайте четыре свойства.

- **Полнота поискового фильтра** зависит от того, находит ли Bitrix все подходящие карточки. `search_status` отражает только проверку совпадений на возвращённых данных. Для выводов о покрытии отдельно подтвердите на целевом портале семантику `%` для `title`, `last_name`, `first_name` и `patronymic`, фактическую работу пагинации и область видимости используемой роли.
- **Полнота пагинации** (`pagination_status`) показывает, пройдена ли вся выдача, которую портал сообщил для конкретного фильтра.
- **Полнота получения карточек** (`card_status`) показывает, получены ли через `get` все наблюдавшиеся уникальные карточки.
- **Достоверность классификации** (`analysis_status`) зависит от пригодности полей и стабильности данных между `list` и `get`. Статус отражает возможность применить правила диагностики к полученным данным.

Перед отдельным реальным запуском оператор подтверждает права чтения, логирование маршрута и допустимую нагрузку.

## Диагностический двойной проход строгой проверки

Режим `--only strict-verification-diagnostic` выполняет диагностический двойной проход без записи: читает SITE по ID штатным production `SiteRepo.GetByID`, строит план строгой проверки из первой записи, вызывает `VerifyStrict` стадии `initial` с `Purpose=diagnostic`, повторно читает SITE, заново строит план и вызывает `VerifyStrict` стадии `final` с `Purpose=diagnostic`. Связи не сохраняются, дело и OD не изменяются; у сценария нет доступа к `SaveLink` и репозиторию дел. Используются те же требования к окружению и loopback-маршруту, что и для `--only all` (`WEBHOOK_URL=http://127.0.0.1:8081/`, production-конфигурация SITE и OD); аргументы, кроме `--only` и `--input`, запрещены.

Входной файл создаётся с правами `0600` (обычный файл текущего пользователя, без симлинка, до 16 KiB). `site_id` — положительная десятичная строка без ведущих нулей. Профиль подтверждения задаётся явно и проверяется до подключений: совместимая версия правила (`rule_version=1`), версия предикатов (`predicate_version=1`), непустые валидные классы (`cyrillic`, `yo`, `hyphen`, `unicode_nfc`), `substring=true` и `or_logic=true` в семантике, `entity_type_id=135`, поля `id`/`title`/`ufCrm7_1656048422`, валидная область видимости (`owner_assumption_all` или `verified_all`), сроки `verified_at`/`valid_until` в RFC3339 с текущим временем внутри окна и непустое условие пересмотра.

```json
{
  "site_id": "123",
  "profile": {
    "rule_version": 1,
    "predicate_version": 1,
    "character_classes": ["cyrillic", "yo", "hyphen", "unicode_nfc"],
    "filter_semantics": {
      "substring": true,
      "or_logic": true,
      "case_insensitive": true,
      "unicode_normalized": true,
      "yo_equivalent": true,
      "hyphen_literal": true
    },
    "entity_type_id": 135,
    "fields": {"id": "id", "title": "title", "birthday": "ufCrm7_1656048422"},
    "visibility": "owner_assumption_all",
    "verified_at": "2026-12-25T10:00:00Z",
    "valid_until": "2026-12-25T14:00:00Z",
    "review_condition": "reconfirm on platform, entity, fields, rights or predicate changes"
  }
}
```

```bash
./integration-diagnostic --only strict-verification-diagnostic --input "$diagnostic_input"
```

В stdout выводится один обезличенный JSON с `scope`, `overall_status` и `strict_diagnostic`: стадии `initial`/`final`, `mode`, `coverage`, `reason`, `classification_reason`, версии правила и предикатов, `predicates_count`, счётчики страниц/записей/ветвей/HTTP-попыток и длительность, а также `plan_changed`. Фамилия, имя, дата рождения, ID SITE/CRM, значения фильтров, URL webhook и тела не выводятся. Информационные события `bitrix24: strict verification measurement` для обеих стадий пишутся в stderr без ПДн. Код 0 означает, что обе стадии завершились `complete` и план между чтениями не изменился; код 1 — `INCOMPLETE` или техническую ошибку; код 2 — некорректный ввод или конфигурацию. Запуск на портале выполняется только с отдельным разрешением владельца при `AUTO_LINK_ENABLED=false`.

## Интерпретация

| Код | Значение |
|---|---|
| 0 | Обязательные выполненные проверки успешны, условия допуска выполнены. `PASS_WITH_WARNINGS` отмечает предупреждения, `PASS_WITH_SKIPS` — необязательные пропуски, `PASS_WITH_WARNINGS_AND_SKIPS` — их сочетание |
| 1 | Технический отказ или фактическое несоответствие. При сочетании с блокирующим статусом технический отказ имеет приоритет |
| 2 | Некорректный или небезопасный ввод, отсутствие условия запуска, `SITE_NOT_FOUND` либо `PENDING_DBA` |

- `SKIP_NO_CONTROL` означает отсутствие предоставленного контроля. `SKIP_CONTROL_NOT_IN_FIRST_PAGE` требует более точного фрагмента. `SKIP_NO_NEXT` означает, что переход на следующую страницу не наблюдался. `NEXT_VALID` с `pagination_end_observed=false` означает, что выполнены две страницы и портал сообщает о продолжении. `UNKNOWN_TOTAL` оставляет полноту неподтверждённой.
- SITE проверяет фактическую роль, базу, версию, типы трёх колонок и эффективные grants через PostgreSQL privilege-функции. Параметризованное чтение использует production `SiteRepo.GetByID`. DBA отдельно подтверждает маршрут и режим, а при отсутствии контрольного чтения совместимость выбранного режима остаётся `PENDING_DBA`.
- `WARN_EXCESS_PRIVILEGES` отмечает `CREATE` в схеме `public`, лишний `SELECT` или права записи в соответствующей проверке SITE. Эти предупреждения не блокируют диагностику. Утилита только читает сведения о правах. Отсутствие обязательных `USAGE` или `SELECT` остаётся техническим отказом.
- `SITE_NOT_FOUND` означает, что после успешного подключения к PostgreSQL контрольный ID не найден среди записей, видимых данной роли. Если технических отказов нет, диагностика возвращает `BLOCKED` с кодом 2. Ошибки подключения, прав доступа, схемы, SQL и декодирования сохраняют статус технического отказа и код 1.
- OD проверяет `CONNECT`, наличие схемы `apps`, `USAGE`, `CREATE` и разрешение на `gen_random_uuid()`, `now()`, обе сигнатуры `btrim`, `char_length`, `cardinality` и агрегат `count(*)`. Первая миграция создаёт `client_links` с UUID default, встроенным `NOW()` и уникальными ограничениями. Следующие миграции меняют созданную этой же ролью таблицу и преобразуют SITE ID в bigint. Диагностика проверяет наличие `plpgsql` и эффективный `USAGE` для блока `DO`, а также `EXECUTE` на реализации операторов ограничений и проверок данных, включая `!~` для текста и `<@` для массивов.
- Для штатного `Up` Goose v3.27.1 проверяются `SELECT` на `pg_catalog.pg_tables.schemaname` и `tablename`, а также `EXECUTE` на `pg_try_advisory_lock(bigint)` и `pg_advisory_unlock(bigint)`. Диагностика проверяет эти права через каталоги. До первого штатного запуска обе таблицы `apps.client_links` и `apps.goose_db_version` должны отсутствовать. `PREREQUISITES_PASS` требует `EXPECTED_ABSENT`, стабильной сессии и успешных проверок всех предпосылок. При `EXISTING_SCHEMA` готовность существующей схемы требует проверки структуры, ownership и истории миграций со стороны DBA. При `PARTIAL_OR_UNEXPECTED_STATE` проверка готовности прекращается.
- Для OD стабильность PID и `search_path` наблюдается на одном удерживаемом клиентском соединении между autocommit-запросами. Неустойчивость приводит к `FAIL_SESSION_COMPATIBILITY` при любой аттестации. При стабильной сессии без `dba_confirmed=true` возвращается `PENDING_DBA`. `DIRECT_ROUTE_CONFIRMED` и `SESSION_MODE_CONFIRMED` требуют соответствующей аттестации. Подтверждённые `transaction` и `statement` для OD несовместимы с session-level advisory lock. Захват lock, reset при сбое, ёмкость и освобождение lock при TCP abort остаются за отдельной проверкой DBA.
- Соглашение для будущих, отдельно согласованных диагностических таблиц — `apps.test_<name>`. Целевое соглашение прикладных таблиц — `apps.prod_<name>`. Историческая `apps.client_links` и служебная `apps.goose_db_version` сохраняют текущие имена в этом пакете.
