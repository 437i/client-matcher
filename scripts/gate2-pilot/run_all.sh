#!/usr/bin/env bash
# Оркестратор прогона 8.2 на сервере. Только чтение; AUTO_LINK_ENABLED=false.
# Продолжает с любого шага: готовые артефакты в $RUN_DIR не пересоздаются,
# но проверяются на пригодность.
set -euo pipefail
umask 077

SCRIPTS_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PILOT="$SCRIPTS_DIR"

require() {
  local name=$1
  if [ -z "${!name:-}" ]; then
    echo "не задана переменная $name" >&2
    exit 2
  fi
}

require RUN_DIR
require WEBHOOK_URL
require DIAG_BIN
require RUN_VERIFIED_AT RUN_VALID_UNTIL
[ -d "$RUN_DIR" ] || { echo "RUN_DIR не существует: $RUN_DIR" >&2; exit 2; }
[ -x "$DIAG_BIN" ] || { echo "DIAG_BIN не исполняется: $DIAG_BIN" >&2; exit 2; }
command -v python3 >/dev/null || { echo "нужен python3" >&2; exit 2; }

cd "$RUN_DIR"

echo "[1/7] выгрузка CRM (эталон)"
if [ -s cards.jsonl ]; then
  rows=$(wc -l < cards.jsonl)
  echo "  cards.jsonl уже есть: строк $rows"
  if [ "$rows" -lt 20000 ]; then
    echo "  ОШИБКА: выгрузка неполная. Удалите cards.jsonl и повторите." >&2
    exit 3
  fi
else
  BITRIX_WEBHOOK="$WEBHOOK_URL" python3 "$PILOT/export_entity.py" cards.jsonl | tee export.json
  rows=$(wc -l < cards.jsonl)
  if [ "$rows" -lt 20000 ]; then
    echo "  ОШИБКА: выгрузка подозрительно мала ($rows строк)." >&2
    exit 3
  fi
fi

echo "[2/7] выборка"
if [ -s aliases.json ] && python3 "$PILOT/validate_aliases.py" aliases.json > aliases_check.json; then
  echo "  aliases.json валиден"
else
  if [ -s aliases.json ]; then
    echo "  aliases.json невалиден, пересобираю выборку"
    rm -f -- aliases.json
  fi
  command -v psql >/dev/null || { echo "нужен psql для выгрузки SITE" >&2; exit 2; }
  if [ ! -s site.csv ]; then
    PGPASSWORD="$SITE_PASSWORD" psql -X -q -v ON_ERROR_STOP=1 \
      -h "$SITE_HOST" -p "$SITE_PORT" -U "$SITE_USER" -d "$SITE_NAME" \
      -c "\copy (SELECT id, title, ((birthday AT TIME ZONE 'UTC') AT TIME ZONE 'Europe/Moscow')::date AS birthday FROM public.children WHERE birthday IS NOT NULL AND array_length(regexp_split_to_array(btrim(title), '\s+'), 1) = 2 ORDER BY id) TO STDOUT WITH (FORMAT csv)" > site.csv
    chmod 600 site.csv
    echo "  строк SITE: $(wc -l < site.csv)"
  fi
  python3 "$PILOT/select_sample.py" cards.jsonl site.csv aliases.json classes.json | tee sample.json
  python3 "$PILOT/validate_aliases.py" aliases.json | tee aliases_check.json
fi

echo "[3/7] эталонные счётчики"
python3 "$PILOT/reference_counts.py" cards.jsonl aliases.json > reference.json
chmod 600 reference.json
echo "  готово: reference.json"

echo "[4/7] baseline интерактивного поиска"
if [ -n "${APP_URL:-}" ] && [ -n "${SEARCH_QUERY:-}" ]; then
  python3 "$PILOT/measure_search.py" > baseline.json || echo "  baseline не выполнен" >&2
else
  echo "  APP_URL/SEARCH_QUERY не заданы: замеры поиска пропущены (ограничение)"
fi

echo "[5/7] 30 диагностических прогонов"
python3 "$PILOT/run_diagnostic.py" aliases.json out | tee runs.txt

echo "[6/7] повторный замер интерактивного поиска"
if [ -s baseline.json ]; then
  python3 "$PILOT/measure_search.py" > post.json || echo "  post не выполнен" >&2
else
  echo "  пропущено"
fi

echo "[7/7] сводка"
python3 "$PILOT/summarize.py" out reference.json baseline.json post.json classes.json > summary.json
python3 - "$RUN_DIR" <<'PY'
import json, sys
with open(sys.argv[1] + "/summary.json", encoding="utf-8") as fh:
    summary = json.load(fh)
print(json.dumps({k: summary[k] for k in (
    "runs", "coverage", "reason", "plan_changed", "pages", "branch_b_pages",
    "duration_ms", "http_attempts", "anomalies", "per_class", "threshold")},
    ensure_ascii=False, indent=1))
PY

echo
echo "Готово. К отправке координатору: summary.json, runs.txt, sample.json, aliases_check.json."
echo "Файлы с ПДн (cards.jsonl, site.csv, aliases.json, classes.json, out/) не отправлять."
echo "Удаление после отправки: rm -rf -- \"$RUN_DIR\""
