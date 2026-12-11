# matching-assessment Specification

## Purpose

Объяснимая оценка выбранной пары CRM и сайта отделяет поиск кандидатов от решения сотрудника и позволяет безопасно обнаружить расхождения и устаревшие данные.

## Requirements

### Requirement: Объяснимая оценка полей
Система SHALL оценивать выбранную пару без создания связи, возвращая ready, requires_confirmation или blocked, проверки имени и даты и confirmation_required. Проценты идентичности SHALL NOT использоваться.

#### Scenario: Безвредные различия
- **WHEN** фамилии и имена совпадают после NFC, регистра, пробелов, ё/е, даты известны и равны, а отсутствует только отчество сайта
- **THEN** оценка ready и confirmation_required=false; это не доказательство уникальной личности

#### Scenario: Расхождение или недостаток информации
- **WHEN** требуется алиас, визуальная подмена или fuzzy, различаются компоненты имени или даты, отсутствует имя/фамилия либо дата в одном или обоих источниках
- **THEN** оценка requires_confirmation с кодами alias_match, probable_match, mismatch или missing по соответствующим полям

#### Scenario: Отчество сайта неизвестно
- **WHEN** SiteReader не предоставляет отдельного отчества
- **THEN** оно не выводится эвристически из многословной фамилии и не создаёт самостоятельного расхождения

### Requirement: Невозможная связь заблокирована
Система SHALL блокировать отсутствие исходной записи и занятый CRM/Site ID; техническая недоступность источника SHALL NOT интерпретироваться как совпадение или преодолимое расхождение.

#### Scenario: Отсутствие записи
- **WHEN** один источник сообщает not found
- **THEN** оценка blocked с checks=[], confirmation_required=false, blocked_reasons=[crm_not_found или site_not_found], token=null и expires_at=null; подтверждение не разрешает сохранение

#### Scenario: Источник недоступен
- **WHEN** чтение источника завершилось timeout или ошибкой
- **THEN** возвращается безопасная техническая ошибка без ready-токена и без записи связи

### Requirement: Assessment связан с актуальными источниками
Система SHALL выдавать проверяемый короткоживущий assessment token, связанный с обоими ID, значениями полей оценки и версией правил. Изменение любой из этих частей SHALL делать подтверждение устаревшим.

#### Scenario: Изменение данных
- **WHEN** после оценки изменилось ФИО, дата или версия правил
- **THEN** сохранение с прежним токеном возвращает assessment_stale и требует повторной оценки

#### Scenario: Подмена токена
- **WHEN** токен повреждён, истёк или относится к другим ID
- **THEN** backend отклоняет его без создания связи

#### Scenario: Каноническая идентичность сайта
- **WHEN** запросы используют допустимые варианты записи одного Site ID
- **THEN** токен связан с одним числовым ключом. Другой ключ отклоняется.

#### Scenario: Прежняя версия токена
- **WHEN** после обновления передан токен прежнего формата
- **THEN** backend возвращает invalid_assessment_token и требует новой оценки

### Requirement: Некорректный источник не является недостатком информации
Система SHALL возвращать 502 invalid_source_client_data без assessment и token для непустых некорректных полей источника; некорректный ID SHALL возвращать 400 invalid_id.

#### Scenario: Некорректная дата
- **WHEN** источник возвращает непустую некорректную календарную дату
- **THEN** ответ 502 не может быть преодолён подтверждением или трактоваться как missing

#### Scenario: Идентификатор уже занят
- **WHEN** advisory lookup обнаружил занятый CRM или Site ID
- **THEN** ответ 200 blocked содержит crm_already_linked или site_already_linked в blocked_reasons и не содержит действующего token

### Requirement: Единые проверки и итоговый статус
Система SHALL возвращать checks в порядке last_name, first_name, birthday. Missing, alias_match, probable_match, mismatch или отдельная проверка существенного конфликта либо неопределённой роли CRM title и UF SHALL требовать confirmation. Ready требует exact/normalized_match всех проверок и пустого массива crm_name_conflicts. Совпадение только по префиксу или подстроке SHALL считаться mismatch.

#### Scenario: Частичное совпадение имени
- **WHEN** имя совпадает только по префиксу, а фамилия и дата совпадают полностью
- **THEN** first_name имеет mismatch и итоговый статус requires_confirmation

#### Scenario: Источник отсутствует и ID занят
- **WHEN** источник сообщает not found
- **THEN** blocked_reasons содержит отсутствие источника, проверка занятости не выполняется и token не выдаётся

### Requirement: Детектор конфликта CRM title и UF
В начале matcher.Assess система SHALL получить исходные CRM SourceFullName и UF LastName, FirstName, Patronymic, выполнить детектор и сохранить результат в crm_name_conflicts до очистки рабочей копии при UnstructuredName. Детектор SHALL использовать узкое сравнение исходных значений без SearchForm и поисковых алиасов, независимо от сравнения с SITE. При объединении результатов найденные конфликты и неопределённые роли SHALL сохраняться и требовать подтверждения.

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

### Requirement: Коды конфликта CRM title и UF в assessment
Frontend SHALL получать assessment codes `crm_title_uf_conflict` и `crm_title_uf_role_uncertain` без SQL-префикса. ConfirmationCodes() SHALL добавлять namespace `name:` и формировать `name:crm_title_uf_conflict` и `name:crm_title_uf_role_uncertain` для действующего после миграции CHECK OD. Каждый код как единственная причина подтверждения SHALL давать непустой массив аудита.

#### Scenario: Коды конфликта без SQL-префикса
- **WHEN** assessment возвращает конфликт CRM title и UF или неопределённую роль значимого UF
- **THEN** Frontend получает коды `crm_title_uf_conflict` и `crm_title_uf_role_uncertain` без SQL-префикса, а ConfirmationCodes() формирует persisted audit codes с namespace `name:` и непустым массивом.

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
