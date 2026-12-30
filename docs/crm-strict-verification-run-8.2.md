# Runbook 8.2: контрольный прогон Gate 2 (скрипты)

Прогон выполняется на сервере: реальный портал Bitrix24 (`entityTypeId=135`) и реальная SITE PostgreSQL. Всё только на чтение, `AUTO_LINK_ENABLED=false`. Полные списки, ID, фамилии и даты остаются в контуре; координатору уходят только агрегаты.

Основной путь — скрипты `scripts/gate2-pilot/` (в репозитории). Ручные команды оставлены только для резерва и проверки.

Связанные документы: [протокол и матрица](crm-strict-verification-stand-pilot.md) · [протокол Gate 2](crm-verification-protocol.md#повторный-gate-2) · [README скриптов](../scripts/gate2-pilot/README.md) · [README диагностики](../backend/cmd/integration-diagnostic/README.md)

## 0. Что получится

| Артефакт | Содержимое | Отправлять |
|---|---|---|
| `summary.json` | покрытие, причины, p50/p95/p99 страниц/времени/HTTP-попыток, дельты с эталоном, проверка порога p95, разбивка по классам | да |
| `runs.txt` | exit и coverage по `A1…A30` | да |
| `sample.json` | сколько фамилий/записей по классам, предупреждения | да |
| `aliases_check.json` | результат проверки выборки (числа) | да |
| `reference.json` | эталонные счётчики | да |
| `baseline.json`, `post.json` | замеры интерактивного поиска | да |
| `cards.jsonl`, `site.csv`, `aliases.json`, `classes.json`, `out/` | ПДн и приватные данные | нет, удалить |

## 1. Требования

- Linux-сервер, `python3` (стандартная библиотека), `psql`.
- Go ≥ 1.26.1 для сборки диагностики.
- Production-окружение приложения: `WEBHOOK_URL`, `SITE_*`, `OD_*`, `AUTO_LINK_ENABLED=false`; калибровка `VERIFICATION_PAGE_PAUSE=250ms`, `VERIFICATION_TIMEOUT=18s`, `CASE_PROCESSING_TIMEOUT=70s`, `VERIFICATION_MAX_PAGES=20`.
- Приватный tmpfs-каталог `RUN_DIR` с правами `0700`.
- Репозиторий на сервере обновлён до коммита со скриптами (`git pull --ff-only`).

## 1.1. Каталоги: что где лежит и что с ними делать в итоге

| Каталог | Что это | Что делать |
|---|---|---|
| `<репозиторий>` | исходники и скрипты `scripts/gate2-pilot/` | обновлять `git pull --ff-only`; ничего не копировать в `RUN_DIR` |
| `$RUN_DIR` (например, `/run/user/1004/cm-gate2.dWCy1oKR`) | приватный tmpfs-каталог прогона (`0700`): бинарник, `cards.jsonl`, `site.csv`, `aliases.json`, `classes.json`, `out/`, сводки | один каталог на весь прогон, при продолжении использовать его же; в конце скопировать агрегаты и удалить целиком |
| `~/gate2-results-<дата>` (по желанию) | долговременное хранение только агрегатов (`summary.json`, `runs.txt`, `sample.json`, `aliases_check.json`, `reference.json`, `baseline.json`, `post.json`, `export.json`) | создать перед удалением `RUN_DIR`; ПДн сюда не копировать |

Важно: `$XDG_RUNTIME_DIR` (`/run/user/<uid>`) — tmpfs. Он очищается при выходе из сессии и перезагрузке, поэтому:

- прогон запускайте в `tmux`/`screen`, иначе обрыв SSH прервёт его;
- агрегаты копируйте в `~/gate2-results-*` до выхода из сессии;
- проверить свободное место: `df -h "$RUN_DIR"`.

Бинарник `integration-diagnostic` можно держать прямо в `$RUN_DIR`: при финальном `rm -rf` он удалится вместе с ПДн. Если инструмент нужен позже — пересоберите из того же коммита. Пересборка после `git pull` снимает вопрос версии:

```bash
cd <репозиторий>/backend
CGO_ENABLED=0 go build -tags=integrationdiagnostic -o "$RUN_DIR/integration-diagnostic" ./cmd/integration-diagnostic
export DIAG_BIN="$RUN_DIR/integration-diagnostic"
```

Проверка прав и размера:

```bash
ls -ld "$RUN_DIR"        # ожидается drwx------
ls -l "$RUN_DIR/integration-diagnostic"   # ожидается -rwx------
df -h "$RUN_DIR"
```

Завершение: скопировать агрегаты и удалить рабочий каталог.

```bash
mkdir -m 700 "$HOME/gate2-results-$(date +%Y%m%d)"
cp -- "$RUN_DIR"/summary.json "$RUN_DIR"/runs.txt "$RUN_DIR"/sample.json "$RUN_DIR"/aliases_check.json \
      "$RUN_DIR"/reference.json "$RUN_DIR"/baseline.json "$RUN_DIR"/post.json "$RUN_DIR"/export.json \
      "$HOME/gate2-results-$(date +%Y%m%d)"/
rm -rf -- "$RUN_DIR"
```

## 2. Быстрый старт (полный прогон)

```bash
cd <репозиторий>
git pull --ff-only

# рабочий каталог прогона (tmpfs)
export RUN_DIR=/dev/shm/cm-gate2-$(date +%Y%m%d%H%M)
mkdir -m 700 "$RUN_DIR"

# бинарник диагностики (Go-модуль лежит в backend/)
cd backend
CGO_ENABLED=0 go build -tags=integrationdiagnostic -o "$RUN_DIR/integration-diagnostic" ./cmd/integration-diagnostic
export DIAG_BIN="$RUN_DIR/integration-diagnostic"
export RUN_VERIFIED_AT=$(date -u +%Y-%m-%dT%H:%M:%SZ)
export RUN_VALID_UNTIL=$(date -u -d '+3 hours' +%Y-%m-%dT%H:%M:%SZ)

# опционально: замер влияния на интерактивный поиск
export APP_URL=http://127.0.0.1:<порт>
export SEARCH_QUERY='<одна из фамилий выборки>'

scripts/gate2-pilot/run_all.sh
```

Окружение (SITE/OD/VERIFICATION) выставляется штатным защищённым механизмом; скрипты читают его из переменных и файлы окружения не загружают.

## 3. Вы уже начали прогон: проверка и продолжение

Скрипты идемпотентны: готовые артефакты не пересоздаются, но проверяются. Действуйте так.

```bash
cd "$RUN_DIR"
ls -l
wc -l cards.jsonl site.csv 2>/dev/null

# если aliases.json уже есть — проверить его пригодность
python3 <репозиторий>/scripts/gate2-pilot/validate_aliases.py aliases.json
```

Дальше:

| Что найдено | Что делать |
|---|---|
| `cards.jsonl` отсутствует или строк < 20 000 | удалить файл, запустить `run_all.sh` — выгрузка повторится |
| `cards.jsonl` есть, строк ≥ 20 000 | оставить |
| `aliases.json` отсутствует | запустить `run_all.sh`: выборка соберётся автоматически (нужен `site.csv` либо доступ к `psql`) |
| `aliases.json` есть, `validate_aliases.py` → `"ok": true` | оставить |
| `aliases.json` есть, `"ok": false` | удалить его (`rm -- aliases.json`) и запустить `run_all.sh` |
| `site.csv` есть, но выборка ещё не сделана | оставить, скрипт использует его |
| ручной `classes.json` отсутствует | не нужен; при автоматическом подборе создастся |

Продолжение — та же команда, что и полный запуск; она выполнит недостающие шаги и перезапишет `out/`, `reference.json`, `summary.json`:

```bash
export RUN_DIR=<ваш RUN_DIR>
export DIAG_BIN=<путь к собранному бинарнику>
export RUN_VERIFIED_AT=$(date -u +%Y-%m-%dT%H:%M:%SZ)
export RUN_VALID_UNTIL=$(date -u -d '+3 hours' +%Y-%m-%dT%H:%M:%SZ)
scripts/gate2-pilot/run_all.sh
```

Если старый бинарник собран из прошлого коммита — пересоберите: диагностический код не менялся, но так снимается вопрос версии.

## 4. Что делает каждый шаг

| Шаг | Скрипт | Результат | Проверка |
|---|---|---|---|
| Выгрузка CRM | `export_entity.py` | `cards.jsonl`, `export.json` | `rows` ≈ 25 304, `rows` ≥ 20 000, `with_birthday` > 0 |
| Выгрузка SITE | `psql` (только если нужен автоподбор) | `site.csv` | число строк > 0 |
| Выборка | `select_sample.py` | `aliases.json`, `classes.json`, `sample.json` | `aliases` = 30, по 6 записей на класс, без предупреждений |
| Проверка выборки | `validate_aliases.py` | `aliases_check.json` | `"ok": true` |
| Эталон | `reference_counts.py` | `reference.json` | числа по каждому `A*` |
| Baseline | `measure_search.py` | `baseline.json` | `statuses` только `200` |
| Прогоны | `run_diagnostic.py` | `out/`, `runs.txt` | 30 строк; `exit=1` (`incomplete`) — законный результат и прогон не останавливает; `exit=2` останавливает |
| Повторный замер | `measure_search.py` | `post.json` | те же 50 запросов |
| Сводка | `summarize.py` | `summary.json` | см. §5 |

Особенности:

- `select_sample.py` берёт только записи с валидной датой и `title` ровно из двух слов (фамилия = второе слово), классы взаимоисключающие: дефис → `ё` → короткая (2–4 буквы) → частая (≥100 карточек) → редкая (1–3). Пороги меняются флагами `--frequent-min`, `--rare-max`.
- Если класс не наполняется из-за данных (например, дефисных фамилий меньше трёх), выборка добирается до 30 из оставшихся кандидатов, а отклонение пишется в `sample.json` (`sample deviation: ...`). Код 0 означает, что 30 записей набраны; отклонение обязательно фиксируется в отчёте. Код 1 остаётся только если 30 записей набрать нельзя.
- `rows` выгрузки может немного отличаться от прежних 25 304 (новые карточки). Расхождение в единицы-десятки карточек допустимо, зафиксируйте фактическое число.
- `run_diagnostic.py` сохраняет `stdout`/`stderr` каждого запуска в `out/` (0600) и печатает только псевдоним, exit и coverage.
- Подтверждения семантики профиля задаются переменными `CONFIRM_CASE_INSENSITIVE`, `CONFIRM_UNICODE_NORMALIZED`, `CONFIRM_YO_EQUIVALENT`, `CONFIRM_HYPHEN_LITERAL` (по умолчанию `true`). Если что-то не подтверждено — `false`; такие случаи дадут `unknown`, это ожидаемо.

## 5. Проверки перед отправкой

1. `aliases_check.json`: `"ok": true`, `aliases` = 30.
2. `sample.json`: `aliases` = 30. `warnings` пуст или содержит `sample deviation` — тогда отклонение (например, дефицит дефисных фамилий в данных) фиксируется в отчёте как ограничение выборки.
3. `runs.txt`: 30 строк. `exit=1` — `incomplete` (бюджет страниц, таймаут, квота, пагинация), это результат, а не сбой; `exit=2` — ошибка ввода/конфигурации, разобраться до отправки.
4. `summary.json`:
   - `coverage` — доля `complete`; всё, что `unknown`/`incomplete`, должно иметь `reason`;
   - `anomalies` — расхождения с эталоном; каждая строка должна иметь объяснение (нормализация, бюджет, `unknown`);
   - `threshold.pass` — порог p95 (≤20% и ≤150 мс, без не-200). `false` — критерий не выполнен, это результат, а не ошибка скрипта;
   - `plan_changed` — ожидается 0.
5. Проверка видимости (вручную): `total` из `export.json` сравнить с 25 304. Три карточки из интерфейса — внести ID в `$RUN_DIR/ui_ids.txt` через heredoc (не в историю shell) и проверить наличие в `cards.jsonl`:

```bash
cat > "$RUN_DIR/ui_ids.txt" <<'IDS'
<ID1>
<ID2>
<ID3>
IDS
chmod 600 "$RUN_DIR/ui_ids.txt"
found=0
while read -r id; do grep -q "\"id\": $id," "$RUN_DIR/cards.jsonl" && found=$((found+1)); done < "$RUN_DIR/ui_ids.txt"
echo "ui_checked=3 found=$found"
```

## 6. Что отправить

Только агрегаты: `summary.json`, `runs.txt`, `sample.json`, `aliases_check.json`, `reference.json`, `baseline.json`, `post.json`, плюс:

- `total` выгрузки и `ui_checked`/`found`;
- какие `CONFIRM_*` стояли `false`;
- где останавливались (429/таймаут), сколько ждали;
- нестандартные форматы дат, если встречались.

Формат сообщения:

```
Контур: <портал, дата, исполнитель>
Профиль: rule=1 predicate=1 classes=cyrillic,yo,hyphen,unicode_nfc
Подтверждения: case_insensitive=... unicode_normalized=... yo_equivalent=... hyphen_literal=...
Окно: <verified_at> -> <valid_until>
Выборка: см. sample.json
total=... ui_checked=3 found=...
Замечания: ...

summary: {...}
runs: ...
sample: {...}
aliases_check: {...}
```

## 7. Стоп-условия и типовые ошибки

| Сообщение/ситуация | Действие |
|---|---|
| `ОШИБКА: выгрузка неполная` / `подозрительно мала` | удалить `cards.jsonl`, повторить выгрузку |
| `select_sample.py` вернул код 1 | класс не наполняется: изменить `--frequent-min`/`--rare-max` или зафиксировать ограничение; не продолжать молча |
| `aliases_check.json` → `"ok": false` | удалить `aliases.json`, позволить скрипту собрать заново |
| `expected 30 aliases` | то же: выборка неполная |
| `error_category=quota` (429) | остановить прогон, cooldown ≥5 мин, продолжить; отметить |
| `exit=2`, `error=INVALID_CONFIGURATION` | в `parameter` — имя пустой переменной, в `config_error` — точное нарушение (например, `CASE_PROCESSING_TIMEOUT must be at least 2x VERIFICATION_TIMEOUT + 30s`); исправить и повторить |
| `exit=2`, `error=INVALID_INPUT` | проверить окно профиля (`valid_until`), сам профиль и `aliases.json`; не продолжать |
| Карточка из интерфейса отсутствует в выгрузке | остановиться, сообщить: допущение видимости опровергнуто |
| `plan_changed=true` или `coverage≠complete` в ожидаемом `complete` | записать, успехом не считать |
| `APP_URL` недоступен | пропустить замеры, зафиксировать ограничение: критерий p95 останется открытым |

## 8. Ручной резерв

Нужен, только если автоподбор невозможен (например, нет `psql`) или выборку требуется зафиксировать вручную.

1. Собрать `aliases.json` на 30 записей: `{"A1": {"site_id": "1001", "surname": "...", "day": "1990-05-17"}}`. Поля: `site_id` — `id` из `public.children`; `surname` — ровно второе слово `title`; `day` — дата из `birthday` (`Europe/Moscow`, `YYYY-MM-DD`).
2. Проверить: `python3 scripts/gate2-pilot/validate_aliases.py aliases.json`.
3. Запустить `run_all.sh`; шаг выгрузки SITE и автоподбора будет пропущен.

SQL для поиска записей (таблица `public.children`):

```sql
SELECT id, title,
       ((birthday AT TIME ZONE 'UTC') AT TIME ZONE 'Europe/Moscow')::date AS birthday
FROM public.children
WHERE birthday IS NOT NULL
  AND array_length(regexp_split_to_array(btrim(title), '\s+'), 1) = 2
  AND lower((regexp_split_to_array(btrim(title), '\s+'))[2]) = lower('<фамилия>')
ORDER BY id
LIMIT 10;
```

## 9. Ограничения

- Адаптер не публикует ID, поэтому сравнение с эталоном идёт по счётчикам; set-level доказательство недоступно и фиксируется как ограничение Gate 2.
- 429 на реальном портале может не воспроизводиться: тогда опора на тесты пакета 4.
- Если в выгрузке у всех карточек есть дата рождения, контроли «кандидат без даты» и «некорректная дата» (K4/K5) естественно не встречаются и фиксируются как ограничение, а не как успех.
- Контроли матрицы, которые не встречаются в выборке естественно (границы 50/51, скрытая карточка), фиксируются как ограничение, а не как успех.
- Gate 2 остаётся `insufficient` до разбора результатов и явного решения владельца.
