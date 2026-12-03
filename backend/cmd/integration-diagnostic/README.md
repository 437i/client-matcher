# Диагностика интеграций на Ubuntu

Команда проверяет классический REST Bitrix24 через локальный прокси на порту 8081, SITE PostgreSQL на порту 6432 и OD PostgreSQL на порту 15433. Запускайте бинарник непосредственно на целевом Ubuntu-хосте в том сетевом пространстве, где приложению доступен IPv4 loopback. Утилита выполняет диагностические чтения. HTTP API приложения, Compose и Goose в этом запуске отсутствуют. Единственная настройка состояния сессии PostgreSQL — штатный OD-хук `SET SESSION search_path TO apps`. Таблицы, схемы и временные объекты не создаются.

## Окружение и сборка

Используйте тот же защищённый механизм передачи окружения, который подготовлен для приложения. `config.Load()` вызывается один раз и требует полную production-конфигурацию при любом `--only`. Флаг выбирает только фактически открываемые соединения и выполняемые проверки. Окружение содержит `CRM_SOURCE=bitrix24`, `DB_TRANSPORT=production-direct`, `SITE_SOURCE=postgres`, `WEBHOOK_URL` с loopback HTTP base path `/`, а также `SITE_HOST`, `SITE_PORT`, `SITE_NAME`, `SITE_USER`, `SITE_PASSWORD` и одноимённые параметры с префиксом `OD_`. Хосты должны быть `127.0.0.1`. Для SITE и OD используется production `sslmode=disable`. Поддерживается штатный запрет конфликтующих переменных `PG*`. Файлы окружения утилита не загружает.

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
    "expected_birthday": "2000-01-01"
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
