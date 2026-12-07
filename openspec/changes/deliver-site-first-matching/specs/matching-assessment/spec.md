## MODIFIED Requirements

### Requirement: Единые проверки и итоговый статус
Система SHALL возвращать checks в порядке last_name, first_name, birthday. Missing, alias_match, probable_match, mismatch или отдельная проверка существенного конфликта либо неопределённой роли CRM title и UF SHALL требовать confirmation. Ready требует exact/normalized_match всех проверок и пустого массива crm_name_conflicts. Совпадение только по префиксу или подстроке SHALL считаться mismatch.

В начале matcher.Assess система SHALL получить исходные CRM SourceFullName и UF LastName, FirstName, Patronymic, выполнить детектор и сохранить результат в crm_name_conflicts. Только после этого выполняются очистка рабочей копии при UnstructuredName, остальные преобразования, стандартные проверки и assessTitle. Детектор SHALL использовать отдельное узкое сравнение исходных значений без SearchForm и поисковых алиасов, независимо от сравнения с SITE. При объединении результатов найденные конфликты и неопределённые роли SHALL сохраняться и требовать подтверждения.

Frontend SHALL получать assessment codes `crm_title_uf_conflict` и `crm_title_uf_role_uncertain` без SQL-префикса. ConfirmationCodes() SHALL добавлять namespace `name:` и формировать `name:crm_title_uf_conflict` и `name:crm_title_uf_role_uncertain` для действующего после миграции CHECK OD. Каждый код как единственная причина подтверждения SHALL давать непустой массив аудита.

#### Scenario: Частичное совпадение имени
- **WHEN** имя совпадает только по префиксу, а фамилия и дата совпадают полностью
- **THEN** first_name имеет mismatch и итоговый статус requires_confirmation

#### Scenario: Источник отсутствует и ID занят
- **WHEN** источник сообщает not found
- **THEN** blocked_reasons содержит отсутствие источника, проверка занятости не выполняется и token не выдаётся

#### Scenario: Совпавший с SITE title и конфликтующий UF
- **WHEN** title совпадает с SITE, а непустой UF имени, фамилии или присутствующего отчества существенно расходится с соответствующим компонентом title
- **THEN** ответ requires_confirmation содержит элемент crm_name_conflicts с code=crm_title_uf_conflict, field из enum last_name, first_name, patronymic в элементе с точным набором ключей {code, field}.

#### Scenario: Несовпавший с SITE title и конфликтующий UF
- **WHEN** title расходится с SITE и исходный UF существенно расходится с установленным компонентом title
- **THEN** requires_confirmation включает тот же crm_title_uf_conflict по UF независимо от проверок SITE.

#### Scenario: Нормализация и пустые UF
- **WHEN** поля согласуются после безвредной нормализации или отдельный UF не заполнен при достаточном совпавшем title
- **THEN** дополнительный конфликт title и UF отсутствует. Отсутствие отчества SITE не создаёт расхождение само по себе.

#### Scenario: Роль значимого непустого UF не подтверждена
- **WHEN** у исходного CRM есть непустой title, но соответствующую роль значимого непустого UF нельзя установить однозначно
- **THEN** requires_confirmation с code=crm_title_uf_role_uncertain, тем же enum field.

#### Scenario: Эквивалентные формы и лишнее слово
- **WHEN** разница сводится к NFC, регистру, ё/е, крайним или повторным пробелам или эквивалентным дефисам и пробелам между теми же компонентами в том же порядке
- **THEN** дополнительного конфликта нет. Само по себе дополнительное слово в title без противоречия UF также не создаёт такую проверку. Алиасы, словоформы, транслитерация, похожие буквы, fuzzy, prefix, substring, пропуски и неподтверждённые перестановки не дают эквивалентности.

#### Scenario: Исходный UF переживает очистку рабочей копии
- **WHEN** UnstructuredName приводит к очистке полей рабочей копии CRM
- **THEN** detector использует исходные title и UF до очистки. Публичный crm_name_conflicts передаёт результат сверки через code и field.

#### Scenario: Поисковый алиас не маскирует конфликт
- **WHEN** установленный компонент title и UF различаются только формой, признаваемой существующим словарём алиасов, и uniqueAlias находит совпадение с SITE
- **THEN** crm_title_uf_conflict сохраняется и требует подтверждения.

#### Scenario: Похожие буквы разных алфавитов не маскируют конфликт
- **WHEN** установленный компонент title и UF отличаются только визуально похожими буквами разных алфавитов
- **THEN** crm_title_uf_conflict сохраняется и требует подтверждения.

#### Scenario: Объяснённый остаток title не отменяет проверку UF
- **WHEN** explainedRemainder объясняет остаточное слово по действующей эвристике, а детектор установил конфликт с UF или неопределённую роль значимого UF
- **THEN** crm_name_conflicts сохраняет результат детектора. Эвристика сама по себе не доказывает соответствие исходного UF и не переводит оценку в ready.

#### Scenario: Пунктуация сохраняется
- **WHEN** TitleWords даёт сходные токены у значений с пробелом и с точкой, апострофом, подчёркиванием или слешем
- **THEN** токены могут указать границы, а строгая сверка исходных значений учитывает пунктуацию.

## ADDED Requirements

### Requirement: Оценка предоставляет проверенный снимок пары
Для ready и requires_confirmation assessment SHALL вернуть минимальные карточки SITE и CRM из того же свежего чтения, по которому выдан токен. Обе оценки SHALL выдавать token. Для blocked карточки и токен SHALL быть null, crm_name_conflicts пуст.

#### Scenario: Карточка изменилась со времени выдачи
- **WHEN** Кандидат или SITE изменился между поиском и оценкой
- **THEN** интерфейс получает актуальные значения для проверки и сохранения. Токен относится к этим актуальным значениям.

### Requirement: HTTP DTO оценки содержит только карточки и технические поля
Assessment SHALL возвращать ровно status, checks, confirmation_required, blocked_reasons, token, expires_at, site_client, crm_client и crm_name_conflicts. Элементы checks и crm_name_conflicts SHALL иметь ровно field и code. Бизнес-данные SHALL ограничиваться ID, полным ФИО и датой рождения в минимальных карточках.

#### Scenario: Точный состав JSON для каждого статуса оценки
- **WHEN** handler сериализует ready, requires_confirmation или blocked, включая оба кода конфликта CRM и пустую дату рождения
- **THEN** HTTP и OpenAPI parity tests проверяют точные ключи верхнего уровня, вложенных карточек и элементов массивов. Сырые UF, clinic, organization, title_value, uf_value, crm_value, site_value и прочие бизнес-поля отсутствуют. Названия компонентов имени допустимы как значения field. У blocked карточки, token и expires_at равны null, а checks и crm_name_conflicts пусты.
