# Read-only диагностика SITE (Gate 1)

Владелец или уполномоченный разработчик выполняет протокол до включения обнаружения. Цель — подтвердить, что новые записи из PostgreSQL `public.children` можно обнаруживать после исходной границы, в том числе после простоя и запоздалого коммита, с приемлемой нагрузкой. CSV фоновое обнаружение не поддерживает. [Утверждённое решение](../openspec/changes/site-driven-linking/design.md)

Используйте роль чтения и только `SELECT`, чтение метаданных и планирование `SELECT`. Заранее согласуйте окно замера, размер пакета, таймаут, паузу между пакетами и допустимое время полной сверки. Не выполняйте полное сканирование без согласования, не меняйте SITE, не вызывайте функции с побочными эффектами, не используйте DML, DDL, временные таблицы, сброс статистики, `VACUUM`, `ANALYZE` или `EXPLAIN ANALYZE`. Индивидуальные значения и подставленные параметры остаются в разрешённом контуре. В отчёт идут счётчики, безопасные метаданные и выводы. [Правила работы с данными](../rules/data-safety.md)

## Метаданные и видимость

```sql
SELECT column_name, data_type, udt_name, datetime_precision, numeric_precision,
       is_nullable, column_default, is_identity, identity_generation, identity_cycle
FROM information_schema.columns
WHERE table_schema = 'public' AND table_name = 'children'
  AND column_name IN ('id', 'created_at', 'birthday', 'title');

SELECT attname, pg_catalog.format_type(atttypid, atttypmod) AS declared_type,
       attnotnull, attidentity, attgenerated
FROM pg_catalog.pg_attribute
WHERE attrelid = 'public.children'::regclass AND attnum > 0 AND NOT attisdropped
  AND attname IN ('id', 'created_at', 'birthday', 'title');

SELECT indisprimary, indisunique, indisvalid, indisready,
       pg_catalog.pg_get_indexdef(indexrelid) AS index_definition
FROM pg_catalog.pg_index WHERE indrelid = 'public.children'::regclass;

SELECT tgname, tgenabled, tgisinternal, pg_catalog.pg_get_triggerdef(oid) AS definition
FROM pg_catalog.pg_trigger WHERE tgrelid = 'public.children'::regclass;

SELECT rulename, definition FROM pg_catalog.pg_rules
WHERE schemaname = 'public' AND tablename = 'children';

SELECT pg_catalog.pg_get_serial_sequence('public.children', 'id') AS owned_sequence;
SELECT current_setting('TimeZone') AS session_zone, now() AS transaction_time,
       pg_is_in_recovery() AS standby, pg_last_xact_replay_timestamp() AS last_replay;

SELECT n_live_tup, n_dead_tup, n_tup_ins, n_tup_del
FROM pg_catalog.pg_stat_all_tables WHERE relid = 'public.children'::regclass;
```

- Проверьте, что `id` стабилен, однозначен, целочисленный и имеет пригодный PK либо глобальный уникальный индекс с запретом NULL. Для связанной или фактически используемой последовательности проверьте `increment_by`, `cycle` и `cache_size` в `pg_catalog.pg_sequences`. С владельцем SITE подтвердите все пути вставки, ручное назначение ID, сброс последовательности, удаление и повторное использование ID. PK доказывает уникальность текущих строк. Последовательность и отсутствие инверсий в выборке сами по себе не доказывают порядок коммитов или видимости.
- Проверьте источник `created_at` (приложение, default, триггер, импорт), тип, точность, NULL, возможность изменения и вставки задним числом. Для `timestamp without time zone` подтвердите, в какой зоне пишет SITE, прежде чем сравнивать с текущим временем. Зафиксируйте пригодность хранения ключа без округления до секунд и без переинтерпретации зоны по правилам `birthday`. Для `birthday` отдельно проверьте тип, точность, default и nullable и совместимость с действующим преобразованием UTC → календарная дата `Europe/Moscow`. [Текущий адаптер SITE](../backend/internal/adapters/outbound/site/postgres/repo.go)
- Проверьте реплику и наблюдаемую задержку по разрешённым метрикам воспроизведения WAL или метрикам ответственной команды. Время последнего replay на простаивающей реплике само по себе не измеряет отставание. Сравнивайте агрегаты удаления и изменения видимости между наблюдениями с учётом сбросов статистики. Исторические метрики и метаданные могут не показывать все способы вставки, удаления и повторного использования ID. Ненаблюдаемое отмечайте как `unknown`.

## Планы и ограниченные замеры

Сначала оцените объём по `n_live_tup`. Проверьте наличие индекса по `created_at`, пригодность B-tree для порядка `(created_at,id)` и индекса для порядка `id`. Учитывайте предикаты частичных индексов, валидность, сортировку и узлы сканирования в плане. Ниже `$N` — типизированные параметры диагностического клиента. Для оценки планов подставляйте согласованные границы и размер пакета без публикации значений.

```sql
EXPLAIN (FORMAT JSON)
SELECT id, created_at FROM public.children
WHERE (created_at, id) > ($1, $2) AND created_at <= $3
ORDER BY created_at, id LIMIT $4;

EXPLAIN (FORMAT JSON)
SELECT id FROM public.children WHERE id > $1 AND id <= $2 ORDER BY id LIMIT $3;

EXPLAIN (FORMAT JSON)
SELECT id FROM public.children ORDER BY id LIMIT $1;

EXPLAIN (FORMAT JSON)
SELECT count(*), min(id), max(id), min(created_at), max(created_at) FROM public.children;
```

- После проверки плана выполните согласованные ограниченные замеры. Для объёма фиксируйте оценки и, где разрешено, точные `count(*)`, `min/max(id)`, `min/max(created_at)`. Для отчёта достаточно объёма и диапазонов без ID и исходных значений строк. Учитывайте, что даже ограничение результата агрегата не ограничивает сканирование. Полная агрегация требует согласованного бюджета.
- На согласованном интервале по индексу используйте ограниченную подвыборку внутренним `SELECT … ORDER BY id LIMIT …` и агрегируйте снаружи. Посчитайте NULL, будущие и аномально старые `created_at` по согласованным границам в подтверждённой зоне. Сгруппируйте по `created_at` и посчитайте группы с `count(*) > 1` и число строк в них. Для инверсий используйте `lag(created_at) OVER (ORDER BY id)` и счётчик случаев, где текущее время меньше предыдущего, включая границу соседних пакетов. Выводите только агрегаты. Зафиксируйте размер выборки и пределы выводов.
- Оцените чтение всех baseline ID в едином согласованном read-only снимке вместе с максимумами и числом строк. Снимок при будущем включении сохраняется один раз в OD, а диагностика SITE выполняет только чтение. Проверьте полную сверку всех видимых ID (включая диапазон ниже `baseline_max_id`) ограниченными страницами до фиксированного верхнего ID прохода, с сопоставлением с baseline-множеством и принятыми делами. Записи с ID ниже `baseline_max_id`, отсутствующие в baseline, тоже должны обнаруживаться. При неподтверждённой монотонности/полноте baseline передайте вариант владельцу для решения до включения.
- Оцените время baseline и полного цикла сверки по числу страниц и замерам нескольких согласованных пакетов. Учтите паузы, хвост задержки, рост таблицы и пиковые вставки. `EXPLAIN` даёт оценку плана и стоимости, время оценивают по ограниченным чтениям. В отчёте укажите способ оценки, объём и максимальную допустимую длительность снимка и сверки.

Пример агрегатов для одной страницы по ID. Параметры `$4` и `$5` — верхняя и нижняя границы допустимого времени в типе `created_at` после проверки зоны. Запрос выводит счётчики внутри страницы. Границы между соседними страницами проверяйте отдельно.

```sql
WITH page AS (
    SELECT id, created_at FROM public.children
    WHERE id > $1 AND id <= $2 ORDER BY id LIMIT $3
), ordered AS (
    SELECT created_at, lag(created_at) OVER (ORDER BY id) AS previous_created_at
    FROM page
), ties AS (
    SELECT count(*) AS rows_at_time FROM page
    WHERE created_at IS NOT NULL
    GROUP BY created_at HAVING count(*) > 1
)
SELECT count(*) AS sampled,
       count(*) FILTER (WHERE created_at IS NULL) AS missing,
       count(*) FILTER (WHERE created_at > $4) AS future,
       count(*) FILTER (WHERE created_at < $5) AS anomalously_old,
       count(*) FILTER (WHERE created_at < previous_created_at) AS inversions,
       (SELECT count(*) FROM ties) AS tied_groups,
       (SELECT coalesce(sum(rows_at_time), 0) FROM ties) AS tied_rows
FROM ordered;
```

## Контроль сценариев на синтетике

| Сценарий | Ожидаемое наблюдение |
| --- | --- |
| Одинаковый `created_at` на границе страницы | Следующая страница продолжает строго после пары `(created_at,id)`. Каждая строка принята однократно. |
| Поздний коммит, `created_at` за пределами 24-часового перекрытия | Независимая сверка по ID находит видимую строку, отсутствующую в baseline. |
| Простой и сбой до или после принятия страницы | Продолжение от сохранённых baseline и прогресса. Повтор страницы оставляет одно дело. |
| Массовая вставка во время сверки | Текущий проход завершается в фиксированном верхнем пределе. Следующий проход охватывает новые строки и повторно проверяет диапазон на запоздалую видимость. |
| Позднее заполнение имени или даты SITE | Данные перечитываются при явном повторе сотрудника. Автоматический повтор по изменению полей отсутствует. |
| Строка появилась и удалена между опросами | Read-only механизм не гарантирует обнаружение такой записи. |

## Метрика перехода на title-only

На согласованном объёме SITE снимите только счётчики непустых `title` с 2, 3 и 4+ словами, отдельно с 0 или 1 словом и общий знаменатель. Возможная SQL-оценка — `regexp_split_to_array` по `[[:space:]]+` после удаления краевых пробельных символов. Сверьте её на синтетике с Unicode-разбиением Go, иначе пометьте как приближение. Число слов не доказывает разбираемость и не измеряет фактическую потерю кандидатов. UF фамилии, имени и отчества — поля CRM. Счётчики непустых UF и их пересечение с неразборчивым CRM `title` снимаются только по [протоколу CRM](crm-verification-protocol.md). При недоступности парсера, полей или согласованной выборки отметьте ограничение.

## Решение и запись результата

`sufficient` — подтверждены типы, семантика времени, стабильность и монотонность ID для выбранного диапазона, наблюдаемая видимость и пригодные планы. Baseline и повторяемая полная сверка укладываются в согласованные пределы объёма, времени и нагрузки. Зафиксируйте ограничение удаления между опросами. `insufficient` — любое существенное условие не подтверждено или бюджет превышен. Обнаружение и автозапись остаются выключенными в рабочем контуре до решения владельца.

Шаблон отчёта

- Дата, контур и ответственный исполнитель.
- Метаданные и шаблоны запросов без подставленных значений, доступные метрики видимости, планы без значений параметров.
- Объём и метод выборки, агрегаты и время пакетов, расчёт baseline и сверки, согласованные пределы.
- Стратегия сверки, вывод `sufficient / insufficient`, основания, остаточные риски и решение владельца. Секреты, персональные значения и ID в отчёт не включаются.
