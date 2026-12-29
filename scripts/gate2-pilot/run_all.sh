#!/usr/bin/env bash
# Оркестратор прогона 8.2 на сервере. Только чтение; AUTO_LINK_ENABLED=false.
# Все приватные артефакты остаются в $RUN_DIR (tmpfs, 0700) и удаляются после.
set -euo pipefail
umask 077

SCRIPTS_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

require() {
  local name=$1
  if [ -z "${!name:-}" ]; then
    echo "не задана переменная $name" >&2
    exit 2
  fi
}

require RUN_DIR
require WEBHOOK_URL
require SITE_HOST SITE_PORT SITE_NAME SITE_USER SITE_PASSWORD
[ -d "$RUN_DIR" ] || { echo "RUN_DIR не существует: $RUN_DIR" >&2; exit 2; }
command -v python3 >/dev/null || { echo "нужен python3" >&2; exit 2; }
command -v psql >/dev/null || { echo "нужен psql (клиент PostgreSQL)" >&2; exit 2; }

cd "$RUN_DIR"

echo "[1/7] выгрузка CRM (эталон)"
if [ ! -s cards.jsonl ]; then
  BITRIX_WEBHOOK="$WEBHOOK_URL" python3 "$SCRIPTS_DIR/export_entity.py" cards.jsonl
else
  echo "  cards.jsonl уже есть, пропускаю"
fi

echo "[2/7] выгрузка записей SITE"
if [ ! -s site.csv ]; then
  PGPASSWORD="$SITE_PASSWORD" psql -X -q -v ON_ERROR_STOP=1 \
    -h "$SITE_HOST" -p "$SITE_PORT" -U "$SITE_USER" -d "$SITE_NAME" \
    -c "\copy (SELECT id, title, ((birthday AT TIME ZONE 'UTC') AT TIME ZONE 'Europe/Moscow')::date AS birthday FROM public.children WHERE birthday IS NOT NULL AND array_length(regexp_split_to_array(btrim(title), '\s+'), 1) = 2 ORDER BY id) TO STDOUT WITH (FORMAT csv)" > site.csv
  chmod 600 site.csv
  echo "  строк SITE: $(wc -l < site.csv)"
else
  echo "  site.csv уже есть, пропускаю"
fi

echo "[3/7] автоподбор выборки (15 фамилий x 2 записи)"
if [ ! -s aliases.json ]; then
  python3 "$SCRIPTS_DIR/select_sample.py" cards.jsonl site.csv aliases.json classes.json | tee sample.json
else
  echo "  aliases.json уже есть, пропускаю"
fi

echo "[4/7] эталонные счётчики"
python3 "$SCRIPTS_DIR/reference_counts.py" cards.jsonl aliases.json > reference.json
chmod 600 reference.json
echo "  готово: reference.json"

echo "[5/7] baseline интерактивного поиска"
if [ -n "${APP_URL:-}" ] && [ -n "${SEARCH_QUERY:-}" ]; then
  python3 "$SCRIPTS_DIR/measure_search.py" > baseline.json || echo "  baseline не выполнен" >&2
else
  echo "  APP_URL/SEARCH_QUERY не заданы: замеры поиска пропущены (ограничение)"
fi

echo "[6/7] 30 диагностических прогонов"
python3 "$SCRIPTS_DIR/run_diagnostic.py" aliases.json out | tee runs.txt

echo "[6.1/7] повторный замер интерактивного поиска"
if [ -s baseline.json ]; then
  python3 "$SCRIPTS_DIR/measure_search.py" > post.json || echo "  post не выполнен" >&2
else
  echo "  пропущено"
fi

echo "[7/7] сводка"
python3 "$SCRIPTS_DIR/summarize.py" out reference.json baseline.json post.json classes.json > summary.json
python3 - "$RUN_DIR" <<'PY'
import json, sys
run_dir = sys.argv[1]
with open(run_dir + "/summary.json", encoding="utf-8") as fh:
    s = json.load(fh)
print(json.dumps({k: s[k] for k in ("runs", "coverage", "reason", "plan_changed", "pages",
                                    "branch_b_pages", "duration_ms", "http_attempts",
                                    "anomalies", "per_class", "threshold")}, ensure_ascii=False, indent=1))
PY

echo
echo "Готово. К отправке координатору: summary.json (или его вывод выше), runs.txt,"
echo "sample.json (агрегаты выборки). Файлы с ПДн (cards.jsonl, site.csv, aliases.json,"
echo "classes.json, out/) не отправлять и удалить: rm -rf -- \"$RUN_DIR\""
