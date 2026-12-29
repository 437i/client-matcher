# Операторский runbook 8.2: контрольный прогон Gate 2

Пошаговая инструкция для владельца/уполномоченного. Выполняется на разрешённом контуре: реальный портал Bitrix24 (`entityTypeId=135`) и реальная SITE PostgreSQL. Все действия только на чтение; `AUTO_LINK_ENABLED=false`. Полные списки, ID, фамилии и даты остаются в защищённом контуре и удаляются в конце. Координатору передаются только агрегаты по шаблону §12.

Связанные документы: [протокол и матрица](crm-strict-verification-stand-pilot.md) · [протокол Gate 2](crm-verification-protocol.md#повторный-gate-2) · [README диагностики](../backend/cmd/integration-diagnostic/README.md)

## 0. Что должно получиться на выходе

1. 30 JSON-ответов диагностики (по 2 стадии в каждом) и 30 файлов stderr-событий.
2. Эталонные счётчики по 15 фамилиям.
3. Два замера интерактивного поиска (до и после).
4. Проверка видимости: `total` выгрузки и наличие 3 карточек из интерфейса.
5. Замечания по остановкам и отклонениям.

## 0.1. Автоматический путь (рекомендуется)

Шаги 3–9 автоматизированы скриптами `scripts/gate2-pilot/` (в репозитории; на сервере после `git pull --ff-only`). Один запуск на сервере:

```bash
export RUN_DIR=/dev/shm/cm-gate2-$(date +%Y%m%d%H%M)
mkdir -m 700 "$RUN_DIR"
export DIAG_BIN=/path/to/integration-diagnostic
export RUN_VERIFIED_AT=$(date -u +%Y-%m-%dT%H:%M:%SZ)
export RUN_VALID_UNTIL=$(date -u -d '+3 hours' +%Y-%m-%dT%H:%M:%SZ)
# опционально, для замера влияния на интерактивный поиск:
export APP_URL=http://127.0.0.1:<порт>
export SEARCH_QUERY='<одна из фамилий выборки>'

scripts/gate2-pilot/run_all.sh
```

Что делает `run_all.sh`: выгрузка CRM (`export_entity.py`) → выгрузка записей SITE через `psql` (только чтение) → автоподбор 15 фамилий и 30 записей (`select_sample.py`, классы взаимоисключающие, 6 записей на класс) → эталонные счётчики (`reference_counts.py`) → baseline (`measure_search.py`) → 30 прогонов (`run_diagnostic.py`) → повторный замер → сводка `summary.json` (`summarize.py`: агрегаты, дельты с эталоном, проверка порога p95). Шаги идемпотентны: готовые `cards.jsonl`, `site.csv`, `aliases.json` не пересоздаются.

Требования: `python3` (стандартная библиотека), `psql`, Go для сборки, приватный tmpfs. Ручные шаги 4–9 ниже остаются как резерв и для проверки результатов.

К отправке координатору: `summary.json`, `runs.txt`, `sample.json`. Файлы с ПДн (`cards.jsonl`, `site.csv`, `aliases.json`, `classes.json`, `out/`) не отправлять и удалить.

## 1. Безопасность и подготовка каталога (на сервере)

Все шаги выполняются на сервере под своей учётной записью. `$XDG_RUNTIME_DIR` там может отсутствовать — используйте tmpfs `/dev/shm`.

```bash
set +x
umask 077
BASE="${XDG_RUNTIME_DIR:-/dev/shm}"
[ -d "$BASE" ] || { echo "нет tmpfs: $BASE"; exit 1; }
RUN_DIR=$(mktemp -d "$BASE/cm-gate2.XXXXXXXX")
chmod 700 "$RUN_DIR"
cd "$RUN_DIR"
pwd
python3 --version   # нужен python3 со стандартной библиотекой (urllib, json, unicodedata)
```

Всё, что создаётся дальше, лежит в `$RUN_DIR` с правами `0600`/`0700`. Не выводите содержимое файлов в терминал, не копируйте в Git и переписку. В конце каталог удаляется.

## 2. Сборка бинарника на сервере

Исходники должны быть на сервере (тот же commit, из которого собран стенд). Проверьте версию Go и commit.

```bash
cd <путь к репозиторию>/backend
go version                    # требуется Go >= 1.26.1
git rev-parse --short HEAD    # ожидается 8859dcc; другой HEAD — сообщите какой
go vet -tags=integrationdiagnostic ./cmd/integration-diagnostic/...
CGO_ENABLED=0 go build -tags=integrationdiagnostic \
  -o "$RUN_DIR/integration-diagnostic" ./cmd/integration-diagnostic
chmod 700 "$RUN_DIR/integration-diagnostic"
file "$RUN_DIR/integration-diagnostic"
```

`go vet` с тегом — быстрая проверка компиляции без подключений к БД. Если `go` на сервере нет, остановитесь и сообщите: тогда вернёмся к сборке на машине разработки. Если `go build` падает — пришлите текст ошибки без путей к секретам.

## 3. Окружение и smoke-проверка конфигурации

Используйте штатный защищённый механизм передачи production-окружения. Обязательные значения (без секретов в примерах):

```bash
export CRM_SOURCE=bitrix24
export DB_TRANSPORT=production-direct
export SITE_SOURCE=postgres
export WEBHOOK_URL='http://127.0.0.1:8081/'
export SITE_HOST=127.0.0.1 SITE_PORT=6432 SITE_NAME=... SITE_USER=... SITE_PASSWORD=...
export OD_HOST=127.0.0.1 OD_PORT=15433 OD_NAME=... OD_USER=... OD_PASSWORD=...
export AUTO_LINK_ENABLED=false
# Калибровка варианта B (решение владельца 2026-12-29)
export VERIFICATION_MAX_PAGES=20
export VERIFICATION_TIMEOUT=18s
export CASE_PROCESSING_TIMEOUT=70s
export VERIFICATION_PAGE_PAUSE=250ms
export VERIFICATION_MAX_HTTP_ATTEMPTS=24
export VERIFICATION_COOLDOWN_BASE=60s
export VERIFICATION_COOLDOWN_MAX=5m
export VERIFICATION_MAX_AGE=60s
```

Smoke-проверка конфигурации без подключений к БД и без запросов в CRM: заведомо неверный `--input` должен вернуть `BLOCKED`/`INVALID_INPUT` и код 2. Если вернулось `INVALID_CONFIGURATION` — исправьте окружение и повторите.

```bash
./integration-diagnostic --only strict-verification-diagnostic --input /nonexistent
# ожидаемо: {"scope":"strict-verification-diagnostic","overall_status":"BLOCKED","error":"INVALID_INPUT"} и exit code 2
```

## 4. Выборка: 15 фамилий (C1–C15) и 30 записей SITE (A1–A30)

Автоматически этот шаг выполняет `scripts/gate2-pilot/select_sample.py` (в составе `run_all.sh`): он сам раскладывает фамилии по классам, берёт по 2 записи и пишет `aliases.json` + `classes.json`. Ручной порядок ниже нужен, если выборку требуется зафиксировать вручную или проверить результат.

Нужны 5 классов × 3 фамилии = 15 фамилий и по 2 записи SITE на фамилию = 6 записей на класс, всего 30.

Правила выбора фамилий (без реальных значений в отчёте):

| Класс | Правило выбора |
| --- | --- |
| частая | фамилия, у которой в выгрузке (шаг 5) ожидается много карточек (≥100) |
| редкая | 1–3 карточки |
| короткая | 2–4 буквы |
| дефисная | содержит `-` |
| с `е/ё` | содержит `е` или `ё`; желательно разные позиции |

Памятка: для класса «с `е/ё`» полезно взять фамилию, где SITE-запись содержит `ё`, а в CRM есть карточка с `е` (или наоборот) — это проверяет перечисление вариантов.

### 4.1. Зачем нужен `aliases.json`

Это приватная таблица «псевдоним → реальная запись SITE». Её читают два скрипта:

- `run_diagnostic.py` (шаг 8) берёт `site_id` и передаёт его CLI через `--input`: диагностика должна прочитать именно эту запись SITE;
- `reference_counts.py` (шаг 6) берёт `surname` и `day`, чтобы посчитать эталонные числа: сколько карточек содержит фамилию и сколько попадает в календарный день.

Поэтому поля означают ровно следующее:

| Поле | Что это | Кто использует |
| --- | --- | --- |
| `site_id` | `id` записи в `public.children` | `run_diagnostic.py` |
| `surname` | ровно второе слово `title` (в текущем формате «Имя Фамилия») | `reference_counts.py` (подстрочный поиск) |
| `day` | календарная дата из `birthday` в `Europe/Moscow`, формат `YYYY-MM-DD` | `reference_counts.py` (сравнение месяца-дня) |

Класс `C1…C15` в файле не нужен: это ярлык для отчёта, скрипты его не читают. Права `0600` — потому что содержит реальные фамилии и даты; файл не покидает контур и удаляется в конце.

### 4.2. Как набрать 30 записей

Нужно 15 разных фамилий и по 2 записи SITE на фамилию (6 записей на класс). Если для фамилии существует только одна запись — возьмите одну и добавьте ещё одну фамилию того же класса.

Классы — рамка выборки, а не поле файла. Раскладка: 3 дефисные, 3 с `е/ё`, 3 короткие (2–4 буквы, без дефиса и `ё`), 3 частые, 3 редкие. Частоту окончательно определяет выгрузка (шаг 5) по `surname_matches`: поэтому сначала набираете кандидатов, после шага 6 раскладываете по классам, и при необходимости меняете одну фамилию и её записи до запуска 30 прогонов (пересчёт эталона после этого дешёвый — выгрузка уже есть).

### 4.3. SQL для выбора записей

`$1` из предыдущей версии инструкции — это не переменная shell, а placeholder параметра: в `psql` он подставляется через `\set`/`-v`, но проще заменить его конкретным числом. Пример по точному ID (замените `12345` на нужный ID):

```sql
SELECT id, title,
       ((birthday AT TIME ZONE 'UTC') AT TIME ZONE 'Europe/Moscow')::date AS birthday
FROM public.children
WHERE id = 12345;
```

Список кандидатов — последние записи с непустой датой (выберите из них подходящие по классам):

```sql
SELECT id, title,
       ((birthday AT TIME ZONE 'UTC') AT TIME ZONE 'Europe/Moscow')::date AS birthday
FROM public.children
WHERE birthday IS NOT NULL
ORDER BY id DESC
LIMIT 300;
```

Записи по конкретной фамилии (фамилия = второе слово `title`, регистр не важен):

```sql
SELECT id, title,
       ((birthday AT TIME ZONE 'UTC') AT TIME ZONE 'Europe/Moscow')::date AS birthday
FROM public.children
WHERE birthday IS NOT NULL
  AND lower((regexp_split_to_array(btrim(title), '\s+'))[2]) = lower('<фамилия>')
ORDER BY id
LIMIT 10;
```

`LIMIT 10` — только чтобы удобно выбрать; возьмите 2 строки, по возможности с разными датами. Фамилия без записей (0 строк) или с одной — замените её на другую из того же класса.

### 4.4. Формат `aliases.json`

Создайте приватный файл `$RUN_DIR/aliases.json` (права `0600`). Ровно 30 записей `A1…A30`:

```json
{
  "A1": {"site_id": "1001", "surname": "...", "day": "1990-05-17"},
  "A2": {"site_id": "1002", "surname": "...", "day": "1985-11-02"}
}
```

Проверьте перед продолжением: 30 пар; `site_id` — положительное число без ведущих нулей; `day` в формате `YYYY-MM-DD` и совпадает с `birthday` из SQL; `surname` — действительно второе слово `title`; права `0600`. Одинаковые `surname` у двух псевдонимов — норма (это две записи одной фамилии).

## 5. Экспорт CRM для независимого эталона

Полная выгрузка сущности `135` (ожидается 25 304 карточки, ~507 страниц). Экспорт не использует предикаты адаптера — только `order[id]` и `select`, поэтому эталон не зависит от проверяемой логики фильтра.

Создайте `$RUN_DIR/export_entity.py`:

```python
import json, os, sys, time, urllib.parse, urllib.request

webhook = os.environ["BITRIX_WEBHOOK"].rstrip("/")
out = sys.argv[1]
if os.path.exists(out):
    sys.exit("refusing to overwrite")
select = ["id", "title", "ufCrm7_1656048422"]
params = {"entityTypeId": "135", "order[id]": "ASC"}
for i, f in enumerate(select):
    params[f"select[{i}]"] = f
start, pages, rows, with_birthday = 0, 0, 0, 0
total = None
with open(out, "w", encoding="utf-8") as fh:
    os.chmod(out, 0o600)
    while True:
        p = dict(params)
        if start:
            p["start"] = str(start)
        data = urllib.parse.urlencode(p).encode()
        req = urllib.request.Request(webhook + "/crm.item.list.json", data=data, method="POST")
        with urllib.request.urlopen(req, timeout=30) as resp:
            body = json.load(resp)
        if "error" in body:
            sys.exit("api error: %s %s" % (body["error"], body.get("error_description", "")))
        result = body.get("result") or {}
        items = result.get("items") or []
        if total is None:
            total = result.get("total")
        for it in items:
            b = it.get("ufCrm7_1656048422")
            if b:
                with_birthday += 1
            fh.write(json.dumps({"id": it.get("id"), "title": it.get("title") or "", "birthday": b}, ensure_ascii=False) + "\n")
        rows += len(items)
        pages += 1
        nxt = body.get("next")
        if nxt is None:
            break
        start = int(nxt)
        time.sleep(0.3)
print(json.dumps({"pages": pages, "rows": rows, "with_birthday": with_birthday, "total": total}))
```

Запуск:

```bash
export BITRIX_WEBHOOK='<полный URL webhook, не печатать>'
python3 export_entity.py "$RUN_DIR/cards.jsonl"
```

Ожидаемо: `rows` около 25 304, `with_birthday` > 0. Если `rows` сильно отличается или `with_birthday=0` — остановитесь и сообщите (возможна другая сущность/поле/видимость). Файл `cards.jsonl` содержит ПДн — не открывать без необходимости, удалить в конце.

## 6. Эталонные счётчики

Создайте `$RUN_DIR/reference_counts.py`:

```python
import json, sys, unicodedata

export_path, aliases_path = sys.argv[1], sys.argv[2]

def norm(value):
    return unicodedata.normalize("NFC", (value or "").lower()).replace("ё", "е")

def day_of(value):
    if not isinstance(value, str):
        return None
    s = value.strip()
    if len(s) >= 10 and s[4] == "-" and s[7] == "-":
        return s[5:10]
    return None

cards = []
with open(export_path, encoding="utf-8") as fh:
    for line in fh:
        c = json.loads(line)
        cards.append((norm(c.get("title")), day_of(c.get("birthday"))))

aliases = json.load(open(aliases_path, encoding="utf-8"))
out = {}
for alias, meta in aliases.items():
    surname, day = norm(meta["surname"]), meta["day"][5:10]
    matches = [d for (t, d) in cards if surname and surname in t]
    out[alias] = {
        "surname_matches": len(matches),
        "day_matches": sum(1 for (_, d) in cards if d == day),
        "union": sum(1 for (t, d) in cards if (surname and surname in t) or d == day),
        "surname_no_valid_date": sum(1 for d in matches if d is None),
        "surname_other_day": sum(1 for d in matches if d is not None and d != day),
    }
print(json.dumps(out, ensure_ascii=False, indent=1))
```

```bash
python3 reference_counts.py "$RUN_DIR/cards.jsonl" "$RUN_DIR/aliases.json" > "$RUN_DIR/reference.json"
chmod 600 "$RUN_DIR/reference.json"
cat "$RUN_DIR/reference.json"   # содержит только числа
```

Нормализация намеренно повторяет семантику приложения (NFC, нижний регистр, `ё→е`), поэтому счётчики сопоставимы. Даты в нестандартном формате считаются «без валидной даты» — отметьте это, если такие есть.

## 7. Baseline интерактивного поиска (до нагрузки)

Нужен развёрнутый экземпляр приложения на контуре. Проверка доступности:

```bash
export APP_URL='http://127.0.0.1:<порт приложения>'
curl -s -o /dev/null -w '%{http_code}\n' -X POST "$APP_URL/api/v1/crm-clients/search" \
  -H 'Content-Type: application/json' -d '{"mode":"name","query":"тест"}'
# 200 — доступно; 000/connection refused — приложение не развёрнуто (зафиксируйте ограничение)
```

Создайте `$RUN_DIR/measure_search.py`:

```python
import json, os, time, urllib.error, urllib.request

url = os.environ["APP_URL"].rstrip("/") + "/api/v1/crm-clients/search"
query = os.environ["SEARCH_QUERY"]
n = int(os.environ.get("N", "50"))
payload = json.dumps({"mode": "name", "query": query}).encode()
times, statuses = [], {}
for _ in range(n):
    req = urllib.request.Request(url, data=payload, headers={"Content-Type": "application/json"}, method="POST")
    started = time.perf_counter()
    try:
        with urllib.request.urlopen(req, timeout=20) as resp:
            resp.read()
            code = str(resp.status)
    except urllib.error.HTTPError as e:
        code = str(e.code)
        e.read()
    except Exception:
        code = "connection_error"
    times.append((time.perf_counter() - started) * 1000)
    statuses[code] = statuses.get(code, 0) + 1
    time.sleep(0.2)

def pct(values, p):
    values = sorted(values)
    return round(values[max(0, int(round((p / 100) * (len(values) - 1))))], 1)

print(json.dumps({"n": n, "p50_ms": pct(times, 50), "p95_ms": pct(times, 95),
                  "p99_ms": pct(times, 99), "statuses": statuses}, ensure_ascii=False))
```

Запуск (в `SEARCH_QUERY` — одна из контрольных фамилий; значение не печатать):

```bash
export SEARCH_QUERY='<одна из фамилий C1–C15>'
python3 measure_search.py | tee "$RUN_DIR/baseline.json"
chmod 600 "$RUN_DIR/baseline.json"
```

## 8. 30 диагностических прогонов

Проверьте окно профиля: `verified_at` не позже текущего времени, `valid_until` строго позже, окно не более суток.

```bash
export RUN_VERIFIED_AT=$(date -u +%Y-%m-%dT%H:%M:%SZ)
export RUN_VALID_UNTIL=$(date -u -d '+3 hours' +%Y-%m-%dT%H:%M:%SZ)
echo "$RUN_VERIFIED_AT -> $RUN_VALID_UNTIL"
```

Создайте `$RUN_DIR/run_diagnostic.py`:

```python
import json, os, subprocess, sys

aliases_path, outdir = sys.argv[1], sys.argv[2]
binary = os.environ.get("DIAG_BIN", "./integration-diagnostic")
os.makedirs(outdir, exist_ok=True)
os.chmod(outdir, 0o700)
profile = {
    "rule_version": 1,
    "predicate_version": 1,
    "character_classes": ["cyrillic", "yo", "hyphen", "unicode_nfc"],
    "filter_semantics": {
        "substring": True,
        "or_logic": True,
        "case_insensitive": os.environ.get("CONFIRM_CASE_INSENSITIVE", "true") == "true",
        "unicode_normalized": os.environ.get("CONFIRM_UNICODE_NORMALIZED", "true") == "true",
        "yo_equivalent": os.environ.get("CONFIRM_YO_EQUIVALENT", "true") == "true",
        "hyphen_literal": os.environ.get("CONFIRM_HYPHEN_LITERAL", "true") == "true",
    },
    "entity_type_id": 135,
    "fields": {"id": "id", "title": "title", "birthday": "ufCrm7_1656048422"},
    "visibility": "owner_assumption_all",
    "verified_at": os.environ["RUN_VERIFIED_AT"],
    "valid_until": os.environ["RUN_VALID_UNTIL"],
    "review_condition": "reconfirm on platform, entity, fields, rights or predicate changes",
}
aliases = json.load(open(aliases_path, encoding="utf-8"))
if len(aliases) != 30:
    sys.exit("expected 30 aliases, got %d" % len(aliases))
for alias, meta in aliases.items():
    inp = {"site_id": str(meta["site_id"]), "profile": profile}
    ipath = os.path.join(outdir, alias + ".input.json")
    with open(ipath, "w", encoding="utf-8") as fh:
        os.chmod(ipath, 0o600)
        json.dump(inp, fh)
    res = subprocess.run([binary, "--only", "strict-verification-diagnostic", "--input", ipath],
                         capture_output=True, text=True)
    for suffix, data in ((".stdout.json", res.stdout), (".stderr.log", res.stderr)):
        path = os.path.join(outdir, alias + suffix)
        with open(path, "w", encoding="utf-8") as fh:
            os.chmod(path, 0o600)
            fh.write(data)
    coverage = ""
    try:
        parsed = json.loads(res.stdout)
        stages = (parsed.get("strict_diagnostic") or {}).get("stages") or []
        coverage = ",".join(s.get("coverage", "?") for s in stages)
    except Exception:
        pass
    print("%s exit=%d coverage=%s" % (alias, res.returncode, coverage))
```

Перед запуском подтвердите семантику профиля. Если какой-то пункт не подтверждён, выставьте соответствующий `CONFIRM_*=false`: такие случаи должны дать `unknown/title_filter_unverified` — это ожидаемый результат, а не ошибка.

```bash
export DIAG_BIN="$RUN_DIR/integration-diagnostic"
python3 run_diagnostic.py "$RUN_DIR/aliases.json" "$RUN_DIR/out" | tee "$RUN_DIR/runs.txt"
```

30 запусков последовательно, по одному; каждый может занять до ~40 с. Не запускайте параллельно и не нагружайте портал другими проходами.

Если появился `error_category=quota` (429) — остановите прогон, выдержите cooldown (не менее 5 минут), затем продолжите с текущего псевдонима; отметьте это в замечаниях. Если запуск вернул exit 1 или 2 — запишите псевдоним, код, `overall_status` и `error` и продолжайте.

## 9. Повторный замер интерактивного поиска (после нагрузки)

Сразу после последнего прогона:

```bash
python3 measure_search.py | tee "$RUN_DIR/post.json"
chmod 600 "$RUN_DIR/post.json"
```

## 10. Проверка видимости

1. `total` из выгрузки (шаг 5): сравните с ожидаемыми 25 304. Отклонение — сигнал, что область видимости отличается от допущения владельца.
2. Выберите в интерфейсе портала 3 карточки из разных классов, видимые вашей учётной записью. Внесите их ID в приватный файл на сервере через heredoc (ID не попадут в историю shell):

```bash
cat > "$RUN_DIR/ui_ids.txt" <<'IDS'
<ID первой карточки>
<ID второй карточки>
<ID третьей карточки>
IDS
chmod 600 "$RUN_DIR/ui_ids.txt"
```

3. Проверьте наличие в выгрузке (только счётчик):

```bash
found=0
while read -r id; do
  if grep -q "\"id\": $id," "$RUN_DIR/cards.jsonl"; then found=$((found+1)); fi
done < "$RUN_DIR/ui_ids.txt"
echo "ui_checked=3 found=$found"
```

Если карточка из интерфейса отсутствует в выгрузке — это опровержение допущения о видимости: остановитесь и сообщите.

## 11. Очистка

```bash
rm -rf -- "$RUN_DIR"
```

Приватные данные (выгрузка, входные файлы, эталон, UI ID) не сохраняются.

## 12. Что прислать координатору

Только агрегаты, без ID, фамилий, дат и URL. Записи — псевдонимами `A1…A30`, фамилии — `C1…C15`.

1. **Сводка:** `summary.json` (при автоматическом пути) — в нём уже есть покрытие, причины, перцентили страниц/времени/HTTP-попыток, дельты с эталоном, проверка порога p95 и разбивка по классам.
2. **Коды выхода:** `runs.txt`.
3. **Выборка:** `sample.json` (только агрегаты: сколько фамилий и записей по классам, предупреждения).
4. **Эталон (если без автоматизации):** содержимое `reference.json` (только числа).
5. **Диагностика (если без автоматизации или по запросу):** дословный `stdout` JSON и строки `stderr` с событиями `bitrix24: strict verification measurement` по каждому `A*`.
6. **Замеры поиска:** `baseline.json` и `post.json`.
7. **Видимость:** `total` выгрузки, `ui_checked`/`found`.
8. **Замечания:** где остановились (429/таймаут), сколько ждали, что подтвердили/не подтвердили в профиле (какие `CONFIRM_*` стояли `false`), были ли нестандартные форматы дат.

Формат сообщения:

```
Контур: <стенд/портал, дата, исполнитель>
Профиль: rule=1 predicate=1 classes=cyrillic,yo,hyphen,unicode_nfc
Подтверждения: case_insensitive=true unicode_normalized=true yo_equivalent=true hyphen_literal=true
Окно: 2026-12-30T10:00:00Z -> 2026-12-30T13:00:00Z
Выборка: 15 фамилий (5 классов × 3), 30 записей (6 на класс)

reference: {...}
baseline: {...}
post: {...}
total=25304 ui_checked=3 found=3
Замечания: ...

--- A1 stdout ---
{...}
--- A1 stderr ---
...

--- A2 ...
```

## 13. Условия остановки

- 429/квота: остановить текущий прогон, выдержать cooldown, продолжить с того же псевдонима, отметить.
- `error_category` timeout/read_failed, exit 2 `INVALID_INPUT`/`INVALID_CONFIGURATION`: остановиться, проверить вход/окружение, отметить.
- Карточка из интерфейса отсутствует в выгрузке: остановиться, сообщить (опровержение допущения видимости).
- `plan_changed=true` или `coverage≠complete` в контроле, где ожидался `complete`: не считать успехом, записать.
- Приложение недоступно: пропустить замеры поиска и сообщить — критерий p95 останется открытым.

## 14. Что не делать

- Не включать автозапись, обнаружение, исправление связи.
- Не запускать диагностику параллельно и не снимать «на всякий случай» дополнительные проходы.
- Не повышать бюджет страниц до полного обхода 25k.
- Не выводить и не пересылать выгрузку, ID, фамилии, даты, URL webhook, тела запросов.
- Не менять код, конфиги приложения, миграции и схему Bitrix24.
