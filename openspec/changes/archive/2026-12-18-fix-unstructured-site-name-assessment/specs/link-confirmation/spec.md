## MODIFIED Requirements

### Requirement: Версии токена и правил
После изменения логики assessment в этом change RuleVersion SHALL стать 5. TokenVersion SHALL оставаться 2 при сохранении структуры claims и формата подписанного токена.

#### Scenario: Новая версия правил при прежнем формате
- **WHEN** действующий по сроку, подписи и паре токен имеет TokenVersion=2 и RuleVersion=4, а текущая оценка использует RuleVersion=5
- **THEN** запрос отклоняется с 409 assessment_stale при сравнении RuleVersion до чтения источников. Связь и аудит не сохраняются.

#### Scenario: Токен актуальной версии правил
- **WHEN** действующий по сроку, подписи и паре токен имеет TokenVersion=2 и RuleVersion=5, а fingerprint повторного чтения совпадает
- **THEN** токен проходит проверку свежести и применяются условия сохранения по текущей оценке.

## ADDED Requirements

### Requirement: Код аудита неструктурированного SITE имени

ConfirmationCodes() SHALL включать `name:unstructured_site_name` для проверки `full_name: unstructured_site_name`. OD CHECK `chk_client_links_confirmation_codes` SHALL принимать этот код; миграция Up расширяет список, а Down проверяет совместимость и сохраняет строки аудита.

#### Scenario: Подтверждение пары с неструктурированным SITE
- **WHEN** сотрудник подтверждает пару, у которой единственная причина — `full_name: unstructured_site_name`
- **THEN** ConfirmationCodes() возвращает непустой массив с `name:unstructured_site_name`, связь и аудит сохраняются атомарно

#### Scenario: Миграция Up принимает новый код
- **WHEN** Up применяется к OD с существующими audit rows и затем вставляется подтверждённая связь с `name:unstructured_site_name`
- **THEN** прежние строки сохраняются, новая вставка принята, а неизвестный код по-прежнему отклоняется CHECK

#### Scenario: Down при наличии нового кода
- **WHEN** Down выполняется, а в client_links есть строка с `name:unstructured_site_name`
- **THEN** миграция завершается ошибкой без изменения строк и сохраняет действующий CHECK

#### Scenario: Down при совместимых строках
- **WHEN** все строки удовлетворяют прежнему списку кодов
- **THEN** Down восстанавливает прежний CHECK и сохраняет все строки аудита
