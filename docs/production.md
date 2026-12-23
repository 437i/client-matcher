# Запуск Client Matcher на Ubuntu

## 1. Что нужно на сервере

Нужны каталог проекта, Ubuntu, Docker Engine и Docker Compose v2. Для проверки по HTTP пригодится `curl`. На целевом сервере уже установлены Ubuntu 24.04, Docker Engine 29.1.3 и Compose 2.40.3. Подключения к базе сайта SITE, хранилищу связей OD и локальному прокси Bitrix24 уже предоставлены вместе с параметрами и паролями.

## 2. Проверка Docker

```bash
docker --version
docker compose version
docker ps
```

Если Docker не распознаёт команду `compose`, попросите администратора проверить плагин Docker Compose v2. Если `docker compose version` показывает версию, но `docker ps` возвращает `permission denied` для `/var/run/docker.sock`, Compose установлен, а у вашей учётной записи нет доступа к Docker Engine. Это текущая ситуация на целевом сервере. Администратор может один раз предоставить доступ или выполнить запуск сам. Продолжайте, когда `docker ps` покажет таблицу контейнеров, даже если она пустая.

## 3. Параметры подключения

Запускайте команды из той же сессии, в которой предоставленные переменные экспортированы в окружение. Если запуск выполняет администратор, ему также нужно передать эти переменные в окружение запуска. Compose передаёт их в backend. В командах ниже автоматическое чтение локального `.env` отключено. Если ранее был задан `COMPOSE_ENV_FILES`, выполните `unset COMPOSE_ENV_FILES` в этой сессии.

Типовые значения для целевого сервера приведены ниже. Все 11 переменных обязательны, а вместо обозначений паролей нужны уже предоставленные секреты. Храните их вне репозитория.

```dotenv
WEBHOOK_URL="http://127.0.0.1:8081/"

SITE_HOST="127.0.0.1"
SITE_PORT="6432"
SITE_NAME="site"
SITE_USER="ext_gress"
SITE_PASSWORD="<УЖЕ_ПРЕДОСТАВЛЕННЫЙ_ПАРОЛЬ_PGBOUNCER>"

OD_HOST="127.0.0.1"
OD_PORT="15433"
OD_NAME="fond_storage"
OD_USER="ext_gress"
OD_PASSWORD="<УЖЕ_ПРЕДОСТАВЛЕННЫЙ_ПАРОЛЬ_ХРАНИЛИЩА>"
```

## 4. Запуск приложения

Перейдите в каталог проекта на сервере. В нём должен быть файл `docker-compose.prod.yml`. Если первая команда завершится ошибкой, исправьте указанную настройку и повторите проверку перед запуском.

```bash
COMPOSE_DISABLE_ENV_FILE=1 docker compose -f docker-compose.prod.yml config --quiet
COMPOSE_DISABLE_ENV_FILE=1 docker compose -f docker-compose.prod.yml up -d --build
COMPOSE_DISABLE_ENV_FILE=1 docker compose -f docker-compose.prod.yml ps -a
```

Первая команда проверяет конфигурацию без вывода значений. Compose собирает и запускает два сервиса. `backend` проверяет подключения к SITE и OD и сам применяет миграции в схеме `apps` в OD до запуска HTTP. `frontend` запускается, когда backend переходит в состояние `healthy`. После сборки это может занять несколько минут. В списке контейнеров у backend должно быть состояние `healthy`, а у frontend — `Up`.

## 5. Проверка приложения

До успешного завершения read-only диагностики SITE и подтверждения покрытия CRM (Gates 1–2) фоновое обнаружение и автозапись в рабочем контуре не включаются. Автозапись также требует прохождения Gates 3–4. [Диагностика SITE](site-discovery-diagnostics.md) · [Проверка покрытия CRM](crm-verification-protocol.md) · Порядок включения, пауза, диагностика и откат — в [разделе 8](#8-фоновое-обнаружение-автозапись-и-исправление-связей).

Выполните на сервере следующие команды.

```bash
curl -fsS -w '\n' http://127.0.0.1:8080/healthz
curl -fsS -o /dev/null -w '%{http_code}\n' "http://127.0.0.1:${FRONTEND_PORT-3000}/"
```

Первая команда возвращает `{"status":"ok"}`, когда backend отвечает и хранилище OD доступно. Вторая должна вывести `200`. Адрес frontend по умолчанию — `http://127.0.0.1:3000/`. Команды подставят другой порт, если в окружении задан `FRONTEND_PORT`. Оба адреса доступны на самом сервере. Для браузера на рабочем компьютере используйте предоставленный внутренний адрес приложения, если он уже настроен. Доступ сотрудников ограничивается средствами инфраструктуры, поскольку в приложении нет собственных учётных записей.

Для проверки SITE и Bitrix введите известный ID записи SITE с именем, по которому можно искать в CRM. Второй запрос проходит через Nginx по тому же маршруту `/api/`, которым пользуется браузер.

```bash
read -r -p 'ID записи SITE: ' site_id
curl -fsS -w '\n' "http://127.0.0.1:8080/api/v1/site-clients/${site_id}"
curl -fsS -w '\n' "http://127.0.0.1:${FRONTEND_PORT-3000}/api/v1/site-clients/${site_id}/candidates"
```

- SITE возвращает запись с полями `id`, `full_name` и `birthday`. Дата может быть `null`. Ответ `404` означает, что нужно проверить ID.
- Поиск возвращает `site_client`, массив `candidates` и `search_status`. Статус `completed` означает, что поиск в Bitrix выполнен. Массив может быть пустым. При `not_performed` повторите проверку с записью, у которой есть подходящее имя.

Оба запроса только читают данные. Результаты содержат персональные данные, поэтому просматривайте их на сервере и не копируйте в отчёты или переписку.

## 6. Статус, логи и управление

Выполняйте нужную команду из каталога проекта с теми же переменными окружения.

```bash
# Статус, включая остановившиеся контейнеры
COMPOSE_DISABLE_ENV_FILE=1 docker compose -f docker-compose.prod.yml ps -a

# Последние сообщения backend и frontend
COMPOSE_DISABLE_ENV_FILE=1 docker compose -f docker-compose.prod.yml logs --tail=100 backend
COMPOSE_DISABLE_ENV_FILE=1 docker compose -f docker-compose.prod.yml logs --tail=100 frontend

# Перезапуск уже собранного приложения
COMPOSE_DISABLE_ENV_FILE=1 docker compose -f docker-compose.prod.yml restart

# Остановка приложения
COMPOSE_DISABLE_ENV_FILE=1 docker compose -f docker-compose.prod.yml stop

# Повторный запуск, в том числе после обновления кода или параметров
COMPOSE_DISABLE_ENV_FILE=1 docker compose -f docker-compose.prod.yml up -d --build
```

## 7. Частые ошибки

| Что видно | Что делать |
| --- | --- |
| Docker не распознаёт `docker compose` | Проверьте наличие плагина командой `docker compose version`. Если она не работает, обратитесь к администратору. |
| `docker ps` сообщает `permission denied` для `/var/run/docker.sock` | Попросите администратора предоставить доступ к Docker Engine или запустить приложение. |
| `config --quiet` сообщает `Set SITE_HOST` или называет другую переменную | Убедитесь, что указанная переменная экспортирована в текущей сессии и имеет значение. Если backend сообщает об ошибке параметра, сверьте значение с предоставленным и повторите `up -d --build`. |
| Backend не выходит в `healthy`, есть ошибки подключения к SITE, OD или миграций | Посмотрите логи backend. Сверьте параметры указанного подключения. Если они верны, передайте ответственному за подключение время и текст ошибки без секретов. Для OD используется прямое подключение PostgreSQL или уже предоставленный адрес PgBouncer в режиме session pooling. |
| В логах backend указано, что порт `8080` занят | Попросите администратора освободить порт. В production адрес backend фиксирован. |
| SITE отвечает, а поиск кандидатов возвращает `502`, `503` или `504` | Посмотрите логи backend и сверьте `WEBHOOK_URL` с предоставленным адресом локального прокси. Если адрес верен, попросите проверить доступность прокси и Bitrix24. |
| Backend отвечает, а страница на сервере не открывается | Проверьте порт, статус и логи frontend. Если в логах указан занятый порт, попросите освободить его или задайте свободный `FRONTEND_PORT` и повторите запуск. Если `curl` на сервере возвращает `200`, проверьте внутренний адрес, по которому сотрудники открывают приложение. |
| Backend не запускается, в ошибке `AUTO_LINK_ENABLED=true requires DISCOVERY_ENABLED=true` | Автозапись можно включать только при включённом обнаружении. Сначала задайте `DISCOVERY_ENABLED=true` или выключите `AUTO_LINK_ENABLED=false`. |
| Backend не запускается, в ошибке `DISCOVERY_ENABLED=true requires SITE_SOURCE=postgres` | Фоновое обнаружение поддерживается только для PostgreSQL SITE. В production задано `SITE_SOURCE=postgres`; проверьте, что переменная не переопределена. |
| Backend не запускается, в ошибке `CORRECTION_ENABLED must be true or false`, `DISCOVERY_ENABLED must be true or false` или `AUTO_LINK_ENABLED must be true or false` | Допустимы только строки `true` или `false`. Значения `TRUE`, `1` и другие не принимаются. Исправьте указанную переменную и пересоздайте backend. |
| Backend не запускается, в ошибке `... must be a positive duration`, `... must be an integer from ... to ...` или нарушение связанного параметра (`DISCOVERY_OVERLAP must be at least DISCOVERY_INTERVAL`, `RECONCILIATION_INTERVAL must be at least DISCOVERY_INTERVAL`, `DISCOVERY_BACKOFF_BASE must not exceed DISCOVERY_BACKOFF_MAX`, `DISCOVERY_LEASE must exceed DISCOVERY_TIMEOUT`) | Проверьте значение указанной переменной по таблице в разделе 8.1. Ошибка запуска называет переменную без её значения; проверка выполняется до подключений. |
| В логах `discovery baseline exceeds limit` | Число строк SITE больше `DISCOVERY_MAX_BASELINE_IDS`, поэтому baseline не инициализирован. Обнаружение не начнёт создавать дела. Передайте владельцу число строк (`row_count`) и согласуйте увеличение лимита или иное решение; не включайте автозапись. |

## 8. Фоновое обнаружение, автозапись и исправление связей

### 8.1 Флаги и параметры

Фоновые воркеры и исправление связей управляются переменными окружения backend. В `docker-compose.prod.yml` они переданы как необязательные: незаданная или пустая переменная заменяется дефолтом, сохраняющим выключенное состояние. Обязательные 11 переменных подключений не меняются.

Флаги принимают строго `true` или `false`. Другие значения, включая `TRUE` и `1`, приводят к ошибке запуска; при прямой передаче в backend пустая строка для флага тоже считается ошибкой.

| Переменная | По умолчанию | Допустимые значения и смысл |
| --- | --- | --- |
| `CORRECTION_ENABLED` | `false` | `true` или `false`. Разрешает исправление и отмену связи. Только защищённый контур после Gate 4. |
| `DISCOVERY_ENABLED` | `false` | `true` или `false`. Запускает воркеры обнаружения и обработки дел. `true` требует `SITE_SOURCE=postgres` (в production задано). |
| `AUTO_LINK_ENABLED` | `false` | `true` или `false`. Разрешает положительную автозапись. `true` требует `DISCOVERY_ENABLED=true`. При `false` работает теневой режим. |
| `DISCOVERY_INTERVAL` | `5m` | Положительный duration. Пауза между проходами обнаружения. |
| `DISCOVERY_BATCH_SIZE` | `100` | Целое от 1 до 1000. Размер страницы чтения SITE. |
| `DISCOVERY_MAX_BASELINE_IDS` | `500000` | Целое от 1 до 10 000 000. Предел числа строк для исходного baseline. |
| `DISCOVERY_OVERLAP` | `24h` | Положительный duration, не меньше `DISCOVERY_INTERVAL`. |
| `RECONCILIATION_INTERVAL` | `24h` | Положительный duration, не меньше `DISCOVERY_INTERVAL`. |
| `WORKER_CONCURRENCY` | `1` | Целое от 1 до 8. Сейчас конфигурация принимает значение, но воркеры обрабатывают дела последовательно одним обработчиком; используйте `1`. |
| `MAX_ATTEMPTS` | `3` | Целое от 1 до 10. Число попыток обработки дела. |
| `DISCOVERY_BACKOFF_BASE` | `5m` | Положительный duration, не больше `DISCOVERY_BACKOFF_MAX`. |
| `DISCOVERY_BACKOFF_MAX` | `20m` | Положительный duration, не меньше `DISCOVERY_BACKOFF_BASE`. |
| `VERIFICATION_MAX_PAGES` | `20` | Целое от 1 до 100. Бюджет страниц одной строгой проверки CRM. |
| `VERIFICATION_TIMEOUT` | `15s` | Положительный duration. Таймаут одного вызова строгой проверки CRM (общий на обе ветви, не на HTTP-запрос страницы). |
| `VERIFICATION_MAX_AGE` | `60s` | Положительный duration. Предел свежести финальной повторной проверки перед записью. |
| `DISCOVERY_LEASE` | `2m` | Положительный duration. Должен быть больше `DISCOVERY_TIMEOUT`. |
| `DISCOVERY_TIMEOUT` | `30s` | Положительный duration. Таймаут прохода обнаружения и обработки дела. |

Невалидные значения (включая `TRUE`/`1` для флагов, нулевые и отрицательные duration, нарушение связанных условий) останавливают запуск с ошибкой, которая называет переменную и не выводит её значение. Проверка выполняется до подключений к SITE, OD и Bitrix24.

Проверка конфигурации compose не печатает значения переменных. Изменение переменных требует пересоздания backend (`restart` не перечитывает окружение существующего контейнера):

```bash
COMPOSE_DISABLE_ENV_FILE=1 docker compose -f docker-compose.prod.yml config --quiet
COMPOSE_DISABLE_ENV_FILE=1 docker compose -f docker-compose.prod.yml up -d
```

`config --quiet` проверяет только конфигурацию compose. Корректность флагов и параметров проверяет сам backend при запуске до подключений. Не запускайте `docker compose config` без `--quiet` и не пересылайте его вывод: он содержит значения обязательных переменных и webhook.

### 8.2 Обнаружение, дела и автозапись

При `DISCOVERY_ENABLED=true` discovery-воркер читает SITE только на чтение (`public.children`, только `SELECT`) и создаёт исходный baseline один раз для `source_key='site'`. Если строк больше `DISCOVERY_MAX_BASELINE_IDS`, baseline не инициализируется, в лог пишется `discovery baseline exceeds limit` с `row_count`, и дела не создаются. Новые записи создают дела в состоянии `pending`. Дальше выполняются повторные проходы, перекрытие и периодическая сверка по ID. Case-воркер обрабатывает дела, выполняет строгую проверку CRM и проверки безопасности.

- `AUTO_LINK_ENABLED=false` — теневой режим: допущенное дело получает `needs_review` с причиной `would_auto_link` и событие `would_auto_link`, связь не создаётся.
- `AUTO_LINK_ENABLED=true` — положительная автозапись выполняется атомарно в OD только при допуске, свежей повторной проверке и прохождении проверок безопасности. Связь получает происхождение `automatic` и версию правила.
- `manual_only` необратим для фона: после передачи сотруднику дела (`needs_review`, `no_candidates`, `insufficient_data`, `search_failed`), в том числе при отказе из-за паузы, фоновый процесс не сохраняет дело задним числом.

### 8.3 Строгая проверка CRM и финальная повторная актуализация

Строгая проверка `VerifyStrict` отделена от пользовательского поиска `Search`. Воркер использует режим `day_and_full`: ветвь диапазона календарного дня рождения и полный проход без фильтра по `title` для поиска того же строгого имени без валидной даты. Обе ветви используют `select` полей `id`, `title`, даты рождения, порядок `id ASC`, до 50 записей на страницу и общий бюджет `VERIFICATION_MAX_PAGES` (`20`) с таймаутом `VERIFICATION_TIMEOUT` (`15s`) на вызов. Проверяются целостность пагинации, повторы страниц и ID, противоречивые значения одной карточки; карточки дедуплицируются по ID и объединяются между ветвями. Классификация и подсчёт `eligible`/`competing` выполняются в домене. Покрытие считается `complete` только при доказанном покрытии обеих ветвей. Автозапись допускается только при покрытии `complete`, ровно одном `eligible` и нуле `competing`; `UniqueCRMID` отдаётся только в этом случае. Проверка только читает CRM и не изменяет карточки. Подробности и телеметрия — в [описании адаптера Bitrix24](bitrix24-adapter.md).

Для допущенного кандидата перед `SaveLink` воркер повторно читает SITE по ID и повторно вызывает `VerifyStrict` на свежей записи. `VERIFICATION_MAX_AGE` (`60s`) ограничивает время от начала повторного чтения SITE до записи:

- результат устарел → `retry_wait` (после исчерпания попыток `search_failed`) с причиной `verification_stale`, без записи;
- второй дубль, неполное покрытие или ошибка → соответствующие `needs_review` или повтор без записи;
- `UniqueCRMID` изменился → `needs_review` с причиной `verification_inconsistent`.

Это удваивает число строгих проверок для допущенных дел: первичная проверка и финальная повторная. В теневом режиме (`AUTO_LINK_ENABLED=false`) финальная повторная проверка не выполняется: воркер ограничивается первичной проверкой и фиксирует `would_auto_link`. Внешние HTTP-вызовы не выполняются внутри транзакции OD.

Обработка дела ограничена `DISCOVERY_TIMEOUT` (`30s`) и включает поиск, первичную строгую проверку и финальную повторную проверку. Поэтому `DISCOVERY_LEASE` (`2m`) должен превышать `DISCOVERY_TIMEOUT`. При превышении `DISCOVERY_TIMEOUT` обработка прерывается без записи связи; дело получает технический повтор (`timeout`, `verification_failed` или код ошибки стадии) до `MAX_ATTEMPTS`, затем `search_failed`. По умолчанию `VERIFICATION_MAX_AGE` (`60s`) больше `DISCOVERY_TIMEOUT`; для более строгого контроля свежести уменьшайте его согласованно с таймаутами. Если предел меньше времени финальной проверки, дела будут уходить в `verification_stale` → `retry_wait`, а после `MAX_ATTEMPTS` — в `search_failed` с `manual_only`.

### 8.4 Пауза автозаписи

Общая пауза автозаписи хранится в OD в `apps.site_discovery.auto_write_paused` для `source_key='site'`. HTTP- или CLI-команды управления паузой нет. Пауза ставится и снимается SQL-командой, зеркалирующей `SetAutoWritePaused`, и проверяется в финальной транзакции `SaveLink`. Пауза запрещает только положительную автозапись: обнаружение, поиск, дела, теневой режим и ручная работа продолжаются.

Запускайте `psql` в защищённой сессии с экспортированными `OD_HOST`, `OD_PORT`, `OD_NAME`, `OD_USER`. Пароль вводится по запросу `psql` или берётся из защищённого `.pgpass`; не указывайте пароль в командной строке и не сохраняйте его в репозитории.

Поставить паузу:

```bash
psql -h "$OD_HOST" -p "$OD_PORT" -d "$OD_NAME" -U "$OD_USER" -v ON_ERROR_STOP=1 -c "
WITH changed AS (
  INSERT INTO apps.site_discovery(source_key, auto_write_paused)
  VALUES ('site', true)
  ON CONFLICT (source_key) DO UPDATE SET auto_write_paused = EXCLUDED.auto_write_paused
  WHERE site_discovery.auto_write_paused IS DISTINCT FROM EXCLUDED.auto_write_paused
  RETURNING auto_write_paused
)
INSERT INTO apps.matching_events(event_type, actor_type)
SELECT CASE WHEN auto_write_paused THEN 'auto_paused' ELSE 'auto_resumed' END, 'system'
FROM changed;"
```

Снять паузу:

```bash
psql -h "$OD_HOST" -p "$OD_PORT" -d "$OD_NAME" -U "$OD_USER" -v ON_ERROR_STOP=1 -c "
WITH changed AS (
  INSERT INTO apps.site_discovery(source_key, auto_write_paused)
  VALUES ('site', false)
  ON CONFLICT (source_key) DO UPDATE SET auto_write_paused = EXCLUDED.auto_write_paused
  WHERE site_discovery.auto_write_paused IS DISTINCT FROM EXCLUDED.auto_write_paused
  RETURNING auto_write_paused
)
INSERT INTO apps.matching_events(event_type, actor_type)
SELECT CASE WHEN auto_write_paused THEN 'auto_paused' ELSE 'auto_resumed' END, 'system'
FROM changed;"
```

Команда требует прав `INSERT` и `UPDATE` на `apps.site_discovery`, `INSERT` на `apps.matching_events` и `SELECT` для проверки (используется upsert). При отсутствии прав обратитесь к администратору OD. Если строки `source_key='site'` ещё нет, команда создаст её с признаком паузы; baseline инициализируется при первом проходе после включения обнаружения. Событие `auto_paused` или `auto_resumed` пишется только при фактическом изменении значения, с `actor_type='system'` (кто поставил паузу, в событии не фиксируется).

Проверить результат:

```bash
psql -h "$OD_HOST" -p "$OD_PORT" -d "$OD_NAME" -U "$OD_USER" -v ON_ERROR_STOP=1 -c "SELECT source_key, auto_write_paused FROM apps.site_discovery WHERE source_key='site';"
```

После снятия паузы ранее переданные сотруднику дела (`manual_only`) не сохраняются задним числом автоматически; новые дела обрабатываются по действующему флагу.

### 8.5 Порядок включения и Gates 1–4

До включения фонового режима в рабочем контуре нужны свидетельства по всем воротам:

- **Gate 1** — read-only диагностика SITE по [протоколу](site-discovery-diagnostics.md). Без вывода `sufficient` обнаружение не включать. Удаление строки между опросами принципиально не обнаруживается; позднее заполнение полей не запускает автопоиск автоматически.
- **Gate 2** — проверка покрытия и прав CRM по [протоколу](crm-verification-protocol.md). Покрытие бывает `complete`, `incomplete` или `unknown`; автозапись допускается только при `complete`. Для целевого портала фактический замер `bitrix24: strict verification measurement` с `coverage=complete` собирается в теневом режиме (шаг 1 ниже) до включения автозаписи; если замер даёт `incomplete` или `unknown` (в том числе из-за бюджета страниц из раздела 8.6), автозапись не включается. Остаточное ограничение (карточка того же строгого имени с другой валидной датой не считается дублем) принимает владелец на Gate 2.
- **Gate 3** — проверка на стенде исправления, отмены, истории, запрета воссоздания, конкуренции с ручным сохранением и остановки автозаписи. `CORRECTION_ENABLED=true` допускается только в защищённом контуре.
- **Gate 4** — определённое ограничение прав в рабочем контуре. В приложении нет собственной авторизации; доступ ограничивается средствами инфраструктуры. До этого исправление и автозапись в рабочем контуре выключены. Публичное развёртывание с реальными данными без инфраструктурной защиты небезопасно.

Технический порядок включения:

1. После Gate 1–2 включить `DISCOVERY_ENABLED=true` при `AUTO_LINK_ENABLED=false` (теневой режим), проверить инициализацию baseline и появление дел, убедиться, что фактический замер `bitrix24: strict verification measurement` на целевом объёме CRM даёт `coverage=complete`, и посмотреть теневые события `would_auto_link`. Дела, обработанные в теневом режиме (`would_auto_link`), получают `manual_only` и после включения автозаписи задним числом не сохраняются: автоматизация применяется только к новым делам.
2. Только после Gate 3–4, подтверждённого `coverage=complete` на целевом портале и отдельного решения владельца включить `AUTO_LINK_ENABLED=true`. Перед этим обязательно должен быть включён `CORRECTION_ENABLED=true` с инфраструктурным ограничением доступа (Gate 4): иначе ошибочную связь нельзя будет штатно отменить или заменить в приложении. Режим `AUTO_LINK_ENABLED=true` при `CORRECTION_ENABLED=false` не допускается.

Например, для теневого режима в сессии с обязательными переменными:

```bash
export DISCOVERY_ENABLED=true
export AUTO_LINK_ENABLED=false
COMPOSE_DISABLE_ENV_FILE=1 docker compose -f docker-compose.prod.yml config --quiet
COMPOSE_DISABLE_ENV_FILE=1 docker compose -f docker-compose.prod.yml up -d
```

Для включения автозаписи задайте `AUTO_LINK_ENABLED=true` (и `CORRECTION_ENABLED=true` в защищённом контуре) и повторно выполните `config --quiet` и `up -d`. Выключенные по умолчанию флаги не являются разрешением включать автозапись.

### 8.6 Ограничения

- Обнаружение работает только при `SITE_SOURCE=postgres`; CSV его не поддерживает.
- SITE используется только на чтение.
- Запись, появившаяся и удалённая между опросами, не гарантируется к обнаружению.
- Изменение полей SITE после появления не запускает автопоиск автоматически; доступен только явный ручной повтор.
- Baseline хранится один раз на контур (`source_key='site'`). При объёме выше `DISCOVERY_MAX_BASELINE_IDS` baseline не инициализируется до решения владельца.
- Внешние Bitrix и SITE не блокируются атомарно с OD. Финальная повторная актуализация сокращает, но не устраняет окно между проверкой и commit; `VERIFICATION_MAX_AGE` и повторы ограничивают использование устаревших данных.
- Обе ветви строгой проверки делят общий бюджет `VERIFICATION_MAX_PAGES`: при умолчании это 20 страниц × до 50 карточек, то есть не более 1000 уникальных карточек за вызов (до 5000 при 100 страницах). Если в CRM больше карточек, чем помещается в бюджет, проверка вернёт `incomplete`/`page_budget_exhausted`, автозапись запрещена; для допуска автозаписи нужен фактический замер `coverage=complete` на целевом портале (собирается в теневом режиме).
- Карточка того же строгого имени с другой валидной датой не считается дублем по принятому правилу; остаточный риск принимается владельцем на Gate 2.
- Ограничение 1:1 сохраняется. Автоматика не перезаписывает занятые ID и не воссоздаёт отменённую пару (`link_revoked`/`link_replaced` в `matching_events`). Ручное восстановление пары возможно только явным ручным действием с событием.
- История `matching_events` неизменяема.
- Реальные данные и браузерные проверки этим документом не подтверждаются и не заявляются выполненными.

### 8.7 Диагностика

Backend пишет безопасные записи без имён, дат рождения, строк поиска и секретов:

- `matching case processed` — `state`, `reason`, `attempt`, `category`;
- `discovery pass failed` — `category`;
- `discovery baseline exceeds limit` — `row_count`;
- `bitrix24: strict verification measurement` — `purpose`, `coverage`, `reason`, `classification_reason`, `pages_read`, `records_examined`, `unique_records`, `duplicate_rows`, `eligible_count`, `competing_ambiguous_count`, `duration_ms`, `http_attempts`, `http_failures`, `error_category`.

Просмотр только этих событий:

```bash
COMPOSE_DISABLE_ENV_FILE=1 docker compose -f docker-compose.prod.yml logs backend 2>&1 | grep -E 'matching case processed|discovery pass failed|discovery baseline exceeds limit|bitrix24: strict verification measurement'
```

Read-only SQL для OD (выполняйте через `psql` в защищённой сессии, только `SELECT` с явными колонками и агрегатами; не выбирайте `snapshot` и произвольные строки `matching_events`):

```sql
SELECT initialized_at, last_success_at, last_reconciled_at, auto_write_paused, last_error_category
FROM apps.site_discovery WHERE source_key = 'site';

SELECT state, reason_code, count(*) AS cases
FROM apps.matching_cases GROUP BY state, reason_code ORDER BY state, reason_code;

SELECT event_type, count(*) AS events
FROM apps.matching_events GROUP BY event_type ORDER BY event_type;

SELECT decision_origin, count(*) AS links
FROM apps.client_links GROUP BY decision_origin ORDER BY decision_origin;
```

Назначение ключевых кодов причин:

| Код | Назначение |
| --- | --- |
| `would_auto_link` | Теневой режим: кандидат прошёл условия допуска, связь не создана; параллельно пишется событие `would_auto_link`. |
| `verification_stale` | Финальная повторная проверка перед записью превысила `VERIFICATION_MAX_AGE`; дело уходит в `retry_wait`, затем в `search_failed`, без записи. |
| `verification_inconsistent` | Результат первичной и финальной проверки не согласован или `UniqueCRMID` не равен единственному подходящему ID. |
| `verification_failed` | Ошибка вызова строгой проверки или `coverage=incomplete` без конкретной причины; выполняется повтор без записи. |
| `verification_unknown` | `coverage=unknown` без конкретной причины: покрытие CRM нельзя доказать. |
| `verification_unsupported` | Строгая проверка недоступна или режим не поддерживается. |
| `verification_read_failed` | Ошибка чтения или декодирования карточки CRM. |
| `verification_page_budget_exhausted` | Бюджет страниц исчерпан при наличии продолжения; покрытие `incomplete`. |
| другие `verification_*` | Коды от причин строгой проверки: `verification_pagination_integrity`, `verification_timeout`, `verification_quota`, `verification_access_denied`, `verification_field_not_visible`, `verification_date_filter_unverified`, `verification_title_filter_unverified`, `verification_entity_not_found`. |
| `auto_write_paused` | Действует общая пауза или проверка паузы/безопасности не позволила писать. |
| `pair_revoked` | Пара ранее отменялась или заменялась; автоматическое воссоздание запрещено. |
| `site_id_occupied` | SITE ID уже связан, автоматика не перезаписывает связь. |
| `crm_id_occupied` | CRM ID уже связан, автоматика не перезаписывает связь. |
| `manual_only` | Дело передано сотруднику; фоновый процесс не сохраняет его повторно. |
| `multiple_eligible_candidates` | Строгая проверка нашла больше одного подходящего кандидата. |
| `candidates_require_review` | Есть кандидаты, требующие ручного выбора. |
| `site_not_found` | Запись SITE не найдена при обработке дела; состояние `insufficient_data`. |
| `site_invalid_data` | Некорректные данные SITE; состояние `insufficient_data`. |
| `link_revoked` | Связь отменена; связанное дело переведено в `needs_review` с `manual_only=true`. |

Также используются доменные коды строгой проверки, например `no_eligible_candidate`, `crm_birthday_missing`, `given_name_ambiguous_short`, `title_competing_parse`, и технические причины поиска (`search_read_failed`, `search_page_budget_exceeded`, `source_error`, `site_unavailable`, `search_unavailable`, `timeout`). Это внутренние коды для диагностики, а не пользовательские тексты интерфейса. Не копируйте в отчёты и переписку имена, даты, секреты, а также технические `site_id` и `crm_id`.

### 8.8 Откат без удаления данных

- **Немедленная остановка автозаписи:** поставьте паузу SQL-командой из раздела 8.4. Она действует в финальной транзакции `SaveLink` без перезапуска.
- **Выключение автозаписи:** задайте `AUTO_LINK_ENABLED=false` и пересоздайте backend (`up -d`). Система переходит в теневой режим; существующие связи, дела и события сохраняются. Старые дела после снятия паузы задним числом не сохраняются.
- **Выключение обнаружения:** задайте `DISCOVERY_ENABLED=false` и пересоздайте backend. Оба фоновых воркера не запускаются; ручной поиск и сохранение связей работают.
- **Не удаляйте** таблицы и volumes и не выполняйте destructive SQL. Goose Down после появления данных откажет по замыслу (`site-driven linking contains data; cannot roll back without preserving history`).
- **Ошибочная связь** исправляется только штатным путём: отмена или замена при `CORRECTION_ENABLED=true` в разрешённом контуре. Не включайте `AUTO_LINK_ENABLED=true` при `CORRECTION_ENABLED=false`: штатно исправить или отменить ошибочную связь через приложение будет нельзя. Отмена пишет `link_revoked`, запрещает автоматическое воссоздание пары и освобождает ID; новое ручное восстановление пары возможно с событием. Выключение кода или флагов не удаляет историю.
