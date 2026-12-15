# Spec Delta

## MODIFIED Requirements

### Requirement: Единые проверки и итоговый статус
Система SHALL возвращать checks в порядке last_name, first_name, birthday. При подтверждённой перестановке ролей SITE вместо last_name/first_name возвращаются full_name probable_match и birthday, а при необъяснённом остатке title перед birthday добавляется full_name mismatch. Ready требует exact/normalized_match всех проверок и пустого массива crm_name_conflicts. Missing, alias_match, probable_match, mismatch и конфликты требуют confirmation; префикс или подстрока SHALL считаться mismatch.

#### Scenario: Частичное совпадение имени
- **WHEN** имя совпадает только по префиксу, а фамилия и дата совпадают полностью
- **THEN** first_name имеет mismatch и итоговый статус requires_confirmation

#### Scenario: Источник отсутствует и ID занят
- **WHEN** источник сообщает not found
- **THEN** blocked_reasons содержит отсутствие источника, проверка занятости не выполняется и token не выдаётся

#### Scenario: Порядок проверок
- **WHEN** активная оценка не blocked
- **THEN** обычные checks идут в порядке last_name, first_name, birthday; при необъяснённом остатке title добавляется full_name mismatch перед birthday; при перестановке ролей SITE возвращаются full_name probable_match, при необходимости full_name mismatch, и birthday.

## ADDED Requirements

### Requirement: Сравнение с подтверждёнными ролями CRM
Если для роли last_name или first_name нет конфликта CRM title/UF и UF подтверждает роль, matcher SHALL сравнивать компонент SITE с подтверждённым диапазоном этой роли. Прямое слово SITE в title SHALL использоваться только при совпадении с тем же диапазоном или без подтверждённой роли; при конфликте роли сохраняется прежнее поведение. Перестановка двух подтверждённых ролей SITE SHALL давать requires_confirmation, а не ready.

#### Scenario: Перестановка ролей SITE
- **WHEN** CRM title «Егорова Дарья» с подтверждёнными UF last_name=Егорова и first_name=Дарья, дата совпадает, а SITE разобран как ShortName=Егорова, LastName=Дарья
- **THEN** оценка requires_confirmation, checks содержит full_name probable_match и birthday exact, ready не возвращается

#### Scenario: Перестановка с краткой формой имени
- **WHEN** CRM title «Егорова Дарья» с подтверждёнными UF, а SITE разобран как ShortName=Егорова, LastName=Даша
- **THEN** краткая форма распознаётся, но оценка requires_confirmation с full_name probable_match, а не ready

#### Scenario: Перестановка с лишним словом в title
- **WHEN** CRM title «Егорова Дарья Лишнее» с подтверждёнными UF last_name=Егорова и first_name=Дарья, а SITE разобран как ShortName=Егорова, LastName=Дарья
- **THEN** оценка requires_confirmation, checks содержит full_name probable_match, full_name mismatch и birthday; лишнее слово не теряется

#### Scenario: Слово другой роли не даёт exact
- **WHEN** CRM title «Иванов Иван» с подтверждёнными UF last_name=Иванов и first_name=Иван, а SITE ShortName=Иван и LastName=Иван
- **THEN** слово не подменяет роль: оценка не становится ready

#### Scenario: Конфликт CRM title и UF сохраняет прежнее поведение
- **WHEN** CRM title «Иванов Иван» с UF last_name=Иван и first_name=Иванов (переставленные UF) и SITE «Иван Иванов»
- **THEN** оценка requires_confirmation с crm_name_conflicts crm_title_uf_role_uncertain; direct-проверки не подменяются ролью UF

#### Scenario: Подтверждена только одна роль
- **WHEN** CRM UF last_name=Егорова, first_name пуст, а SITE разобран как ShortName=Егорова, LastName=Дарья
- **THEN** оценка requires_confirmation и не ready; точность сообщений полей может быть ограничена

#### Scenario: Без подтверждённых ролей поведение сохраняется
- **WHEN** CRM title «Иванов Иван» без UF, а SITE «Иван Иванов» с совпадающей датой
- **THEN** оценка остаётся ready, как прежде

### Requirement: Необъяснённый остаток title не подменяет проверку фамилии
При необъяснённом остатке CRM title matcher SHALL сохранять проверки last_name и first_name и добавлять проверку full_name с кодом mismatch перед birthday. Статус SHALL быть requires_confirmation; аудит SHALL сохранять name:mismatch. Проверка last_name SHALL NOT заменяться на mismatch из-за остатка.

#### Scenario: Лишнее слово в title
- **WHEN** CRM title «Иванов Иван Петрович Лишнее», SITE «Иван Иванов», дата совпадает
- **THEN** checks содержит last_name exact, first_name exact, full_name mismatch, birthday exact; статус requires_confirmation

#### Scenario: Фамилия не переписывается
- **WHEN** HTTP возвращает оценку с необъяснённым остатком
- **THEN** элемент last_name сохраняет исходный код, а в checks присутствует отдельный элемент field=full_name, code=mismatch

### Requirement: Прямые алиасы официальных имён в оценке
Оценка SHALL считать алиасом только прямую связь краткой формы с официальным именем. «Саша» SHALL оставаться алиасом «Александр» и «Александра», а «Александр» и «Александра» SHALL NOT считаться взаимным алиасом; при их сравнении SHALL возвращаться mismatch, а не alias_match.

#### Scenario: Александр против Александры
- **WHEN** SITE ShortName «Александр», CRM FirstName «Александра», фамилия и дата совпадают
- **THEN** first_name mismatch и статус requires_confirmation

#### Scenario: Саша против Александры
- **WHEN** SITE ShortName «Саша», CRM FirstName «Александра», фамилия и дата совпадают
- **THEN** first_name alias_match и статус requires_confirmation
