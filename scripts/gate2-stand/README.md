# Синтетический стенд 8.4 для недостающих контролей Gate 2

Пакет 8.4 change `crm-strict-verification-at-scale` (продолжение
`scripts/gate2-pilot/`). Набор воспроизводимых контролей строгой проверки на
синтетическом корпусе и локальном fake-портале Bitrix24. Реальные данные,
реальный портал и существующий Go-код не используются и не меняются.

Полный порядок прогона и таблица ожиданий — в
[docs/crm-strict-verification-stand-8.4.md](../../docs/crm-strict-verification-stand-8.4.md).

## Состав

| Файл | Назначение |
| --- | --- |
| `corpus.py` | Синтетический корпус семейств контролей, ожидания стадий и независимый эталон счётчиков по корпусу. |
| `fake_portal.py` | Loopback fake Bitrix24 (`127.0.0.1`, только `POST /crm.item.list.json`) по контракту `verify.go`. |
| `load_site.py` | Загрузка синтетических SITE-записей в `public.children` через `psql` с проверкой даты UTC → Europe/Moscow. |
| `run_controls.py` | Проверка окружения, подготовка приватных входных файлов `0600`, запуск `integration-diagnostic --only strict-verification-diagnostic`, сбор артефактов и `summary.json`. |
| `summarize_stand.py` | Сравнение наблюдаемых стадий с ожиданиями и дельтами к независимому эталону; только агрегаты. |
| `test_fake_portal.py` | `unittest` семантики фильтра, пагинации, отказов и HTTP-контракта fake-портала (без сети за пределами loopback и без БД). |

## Требования

- Python 3.9+ только со stdlib.
- `psql` (для `load_site.py`), локальный PostgreSQL на `127.0.0.1:6432` (для прогона).
- Собранный диагностический CLI:
  `cd backend && go build -tags=integrationdiagnostic -o /private/tmp/integration-diagnostic ./cmd/integration-diagnostic`.

## Быстрые проверки без сети и БД

```sh
python3 -m unittest discover -s scripts/gate2-stand -p 'test_*.py'
python3 scripts/gate2-stand/corpus.py
python3 scripts/gate2-stand/load_site.py --dry-run
RUN_VERIFIED_AT=2026-12-30T00:00:00Z RUN_VALID_UNTIL=2026-12-30T23:59:59Z \
  python3 scripts/gate2-stand/run_controls.py /private/tmp/gate2stand-out --prepare-only
```

## Безопасность и данные

- Корпус синтетический; наружу печатаются только агрегаты, метки контролей и
  коды выхода. Фамилии, заголовки и ID не выводятся и не попадают в `summary.json`.
- Артефакты прогона (входные файлы, stdout/stderr, `summary.json`,
  `portal_corpus.json`) создаются с правами `0600` в приватном каталоге `0700`.
- `load_site.py` читает `SITE_DSN` либо `SITE_HOST/SITE_PORT/SITE_NAME/SITE_USER/SITE_PASSWORD`;
  пароль передаётся только в окружение своего `psql`. Запись разрешена только в
  `127.0.0.1:6432` — иной хост/порт (в том числе в `SITE_DSN`) отклоняется
  защитой `_reject_unsafe_target` (review M1).
- Диагностический CLI в режиме `production-direct` запрещает любые `PG*`
  переменные окружения; перед прогоном их нужно снять. `run_controls.py`
  проверяет это заранее.
- `fake_portal.py` слушает только `127.0.0.1`; иной `--host` отклоняется.
