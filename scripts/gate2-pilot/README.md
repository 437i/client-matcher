# Скрипты прогона Gate 2 (пакет 8.2)

Автоматизация контрольного прогона на сервере: выгрузка CRM, автоподбор выборки,
эталонные счётчики, замеры интерактивного поиска, 30 диагностических прогонов и сводка.
Все скрипты только читают данные. `AUTO_LINK_ENABLED=false`.

Инструкция и контекст: `docs/crm-strict-verification-run-8.2.md`.
Протокол и матрица: `docs/crm-strict-verification-stand-pilot.md`.

## Требования

- Linux-сервер с `python3` (стандартная библиотека) и `psql`.
- Собранный бинарник диагностики: `go build -tags=integrationdiagnostic ./cmd/integration-diagnostic` (Go >= 1.26.1).
- Production-окружение приложения, включая `WEBHOOK_URL`, `SITE_*`, `OD_*`, `AUTO_LINK_ENABLED=false`.
- Приватный tmpfs-каталог `RUN_DIR` (0700).

## Быстрый запуск

```bash
export RUN_DIR=/dev/shm/cm-gate2-$(date +%Y%m%d%H%M)
mkdir -m 700 "$RUN_DIR"
export DIAG_BIN=/path/to/integration-diagnostic
export RUN_VERIFIED_AT=$(date -u +%Y-%m-%dT%H:%M:%SZ)
export RUN_VALID_UNTIL=$(date -u -d '+3 hours' +%Y-%m-%dT%H:%M:%SZ)
# опционально, для замеров влияния на интерактивный поиск
export APP_URL=http://127.0.0.1:8080
export SEARCH_QUERY='<фамилия из выборки>'

scripts/gate2-pilot/run_all.sh
```

`run_all.sh` идемпотентен по шагам: если `cards.jsonl`, `site.csv`, `aliases.json`
уже есть, шаги пропускаются. `aliases.json` можно заполнить и вручную.

## Продолжение с середины

Если прогон уже начат, повторный запуск `run_all.sh` доделает недостающие шаги:

- `cards.jsonl` с числом строк < 20 000 считается неполным: скрипт остановится с кодом 3, файл нужно удалить и выгрузить заново;
- существующий `aliases.json` проверяется `validate_aliases.py`; при `"ok": false` его нужно удалить, и выборка соберётся заново (нужен `site.csv` или `psql`);
- `site.csv` нужен только когда `aliases.json` отсутствует;
- `out/`, `reference.json`, `summary.json` перезаписываются.

Проверить состояние перед продолжением:

```bash
python3 scripts/gate2-pilot/validate_aliases.py "$RUN_DIR/aliases.json"
wc -l "$RUN_DIR/cards.jsonl" "$RUN_DIR/site.csv" 2>/dev/null
```

## Что создаётся в RUN_DIR

| Файл | Содержимое | Можно отправлять |
| --- | --- | --- |
| `cards.jsonl` | Выгрузка CRM (ПДн) | Нет |
| `site.csv` | Записи SITE (ПДн) | Нет |
| `aliases.json` | псевдоним → site_id/surname/day (ПДн) | Нет |
| `classes.json` | псевдоним → класс (без фамилий) | Да, но не обязательно |
| `reference.json` | Эталонные счётчики (числа) | Да |
| `sample.json` | Агрегаты выборки и предупреждения | Да |
| `runs.txt` | exit и coverage по псевдонимам | Да |
| `aliases_check.json` | Результат проверки выборки (числа) | Да |
| `out/` | stdout/stderr прогонов (числа, без ПДн) | По запросу |
| `baseline.json`, `post.json` | Замеры поиска (числа) | Да |
| `summary.json` | Сводка и сравнение с эталоном | Да |

## Отдельные скрипты

- `export_entity.py <out.jsonl>` — полная выгрузка сущности 135 (`BITRIX_WEBHOOK=$WEBHOOK_URL`).
- `select_sample.py cards.jsonl site.csv aliases.json classes.json` — автоподбор 15 фамилий × 2 записи; флаги `--frequent-min` (по умолчанию 100) и `--rare-max` (3).
- `validate_aliases.py aliases.json` — проверка выборки: 30 записей, site_id, фамилия, дата, уникальность.
- `reference_counts.py cards.jsonl aliases.json` — эталонные числа по псевдонимам (дата сравнивается полностью, включая год).
- `measure_search.py` — 50 запросов к `POST /api/v1/crm-clients/search`, p50/p95/p99.
- `run_diagnostic.py aliases.json out/` — 30 двойных проходов без записи.
- `summarize.py out/ reference.json baseline.json post.json classes.json` — агрегаты, дельты с эталоном, проверка порога p95 (≤20% и ≤150 мс, без не-200).

## Ограничения

- Полные списки и ID остаются в контуре; отправляются только числа.
- На портале адаптер не публикует ID, поэтому сравнение с эталоном идёт по счётчикам; это ограничение Gate 2 фиксируется в отчёте.
- Если класс не наполняется из-за данных (например, дефисных фамилий в SITE меньше трёх), `select_sample.py` добирает выборку до 30 из оставшихся кандидатов и пишет отклонение в `sample.json` (`sample deviation`). Код 1 — только если 30 записей набрать нельзя: тогда меняйте пороги `--frequent-min`/`--rare-max` или фиксируйте ограничение выборки.
