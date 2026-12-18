## MODIFIED Requirements

### Requirement: Исходное имя SITE сохраняется для поиска и fingerprint
Адаптер SITE CSV SHALL читать поля без trim и записывать исходное поле title дословно в SiteClient.FullName до parser; PostgreSQL-адаптер SHALL так же записывать public.children.title. SQL NULL даёт пустую строку. Поиск и fingerprint SHALL использовать исходный FullName без trim и нормализации. Строка только из пробелов означает отсутствие имени для parser и поиска, но сохраняется в FullName. HTTP full_name и CSV export site_full_name MAY применять TrimSpace. Parser SHALL разбирать на компоненты только ровно два слова; одно слово и три и более слов сохраняются как неструктурированное имя.

#### Scenario: Исходное имя SITE и отображение
- **WHEN** public.children.title содержит начальные, конечные или повторяющиеся пробелы
- **THEN** SiteClient.FullName сохраняет все пробелы. При пригодном имени поиск получает исходную строку целиком. Если изменились только пробелы, fingerprint меняется даже при одинаковом результате parser и одинаковом отображении.

#### Scenario: Исходное имя SITE из CSV
- **WHEN** CSV-запись содержит title с начальными, конечными или повторяющимися пробелами
- **THEN** SiteClient.FullName сохраняет исходную строку без изменений, parser применяет действующие правила разбора (ровно два слова — компоненты; иначе неструктурированное имя), а fingerprint включает исходный title без trim и нормализации.

#### Scenario: Пустой и пробельный CSV title
- **WHEN** CSV-поле title пустое либо состоит только из пробелов
- **THEN** пустое поле даёт FullName="", строка из пробелов сохраняется в FullName, parser-компоненты пусты, HTTP full_name после TrimSpace пуст, а поиск возвращает not_performed/no_searchable_name без вызова CRM.

#### Scenario: Автоматический поиск в CSV-режиме
- **WHEN** запись SITE и карточки CRM читаются настоящими CSV-адаптерами, а исходный title SITE пригоден для поиска
- **THEN** SITE-first SearchSiteCandidates получает исходный FullName из CSV и возвращает search_status=completed с подходящими кандидатами, а не not_performed/no_searchable_name.
