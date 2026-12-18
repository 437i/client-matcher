## ADDED Requirements

### Requirement: Разбор SITE title по числу слов

Система SHALL разбирать SITE title только при наличии ровно двух слов: первое слово — ShortName, остальные слова — LastName. Одно слово и три и более слов SHALL сохраняться как неструктурированное имя без предполагаемых ролей; NULL, пустая строка и строка только из пробельных символов SHALL означать отсутствие имени. FullName SHALL сохранять исходный title.

#### Scenario: Ровно два слова
- **WHEN** title содержит ровно два слова (допустимы крайние и повторяющиеся пробельные символы, дефис внутри слова)
- **THEN** ShortName содержит первое слово, LastName — второе, UnstructuredName пуст

#### Scenario: Одно слово
- **WHEN** title содержит одно непустое слово
- **THEN** UnstructuredName содержит это слово без крайних пробелов, ShortName и LastName пусты

#### Scenario: Три и более слов
- **WHEN** title содержит три или четыре непустых слова, в том числе с дополнительными частями имени
- **THEN** UnstructuredName сохраняет строку без разбиения на предполагаемые имя и фамилию, ShortName и LastName пусты

#### Scenario: Отсутствие имени
- **WHEN** title равен NULL, пустой строке или строке только из пробельных символов
- **THEN** UnstructuredName, ShortName и LastName пусты; FullName сохраняет исходное пустое или пробельное значение

#### Scenario: Эквивалентность CSV и PostgreSQL
- **WHEN** один и тот же title читается из CSV и PostgreSQL-источников
- **THEN** оба адаптера возвращают одинаковые UnstructuredName, ShortName, LastName и FullName
