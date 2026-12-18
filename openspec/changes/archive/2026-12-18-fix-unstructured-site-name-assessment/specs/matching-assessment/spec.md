## MODIFIED Requirements

### Requirement: Единые проверки и итоговый статус
Система SHALL возвращать checks в порядке last_name, first_name, birthday. При подтверждённой перестановке ролей SITE вместо last_name/first_name возвращаются full_name probable_match и birthday, а при необъяснённом остатке title перед birthday добавляется full_name mismatch. Для неструктурированного SITE возвращаются full_name unstructured_site_name и birthday. Ready требует exact/normalized_match всех проверок и пустого массива crm_name_conflicts. Missing, alias_match, probable_match, mismatch, unstructured_site_name и конфликты требуют confirmation; префикс или подстрока SHALL считаться mismatch.

#### Scenario: Частичное совпадение имени
- **WHEN** имя совпадает только по префиксу, а фамилия и дата совпадают полностью
- **THEN** first_name имеет mismatch и итоговый статус requires_confirmation

#### Scenario: Источник отсутствует и ID занят
- **WHEN** источник сообщает not found
- **THEN** blocked_reasons содержит отсутствие источника, проверка занятости не выполняется и token не выдаётся

#### Scenario: Порядок проверок
- **WHEN** активная оценка не blocked
- **THEN** обычные checks идут в порядке last_name, first_name, birthday; при необъяснённом остатке title добавляется full_name mismatch перед birthday; при перестановке ролей SITE возвращаются full_name probable_match, при необходимости full_name mismatch, и birthday; для неструктурированного SITE возвращаются full_name unstructured_site_name и birthday.

## ADDED Requirements

### Requirement: Оценка неструктурированного SITE title

Для неструктурированного непустого имени SITE matcher SHALL NOT сравнивать предполагаемые имя и фамилию и SHALL NOT применять перестановку ролей. Он SHALL возвращать проверку full_name с кодом unstructured_site_name и независимую birthday; статус — requires_confirmation. Детектор конфликтов CRM title/UF и правило отсутствующего имени сохраняются.

#### Scenario: Трёхсловный SITE совпадает с карточкой CRM
- **WHEN** SITE title содержит три слова и сохранён как неструктурированное имя, а CRM title и UF согласуются с ним и даты совпадают
- **THEN** checks содержит full_name: unstructured_site_name и birthday: exact, статус requires_confirmation, а last_name и first_name отсутствуют; ложные расхождения компонентов и full_name mismatch не выводятся

#### Scenario: Однословное SITE не считается отсутствующим
- **WHEN** SITE title содержит одно слово и сохранён как неструктурированное имя, а карточка CRM содержит совпадающее слово и дату
- **THEN** checks содержит full_name: unstructured_site_name и birthday, а имя SITE не представляется как missing по отдельным компонентам

#### Scenario: Дата проверяется независимо
- **WHEN** неструктурированный SITE имеет дату, совпадающую, отсутствующую или отличную от даты CRM
- **THEN** birthday получает exact, missing или mismatch соответственно, а full_name unstructured_site_name сохраняется

#### Scenario: Конфликт CRM title и UF сохраняется
- **WHEN** при неструктурированном SITE карточка CRM имеет конфликт title и UF или неопределённую роль значимого UF
- **THEN** crm_name_conflicts содержит соответствующий code и field, статус остаётся requires_confirmation

#### Scenario: Отсутствующее имя SITE сохраняет прежнюю семантику
- **WHEN** SITE title пуст или состоит только из пробельных символов
- **THEN** возвращаются прежние проверки last_name: missing, first_name: missing и birthday; код unstructured_site_name не используется

#### Scenario: Стандартное двухсловное имя не меняется
- **WHEN** SITE title разобран как ровно два слова и совпадает с CRM title и датой
- **THEN** прежние проверки last_name и first_name дают ready при отсутствии конфликтов
