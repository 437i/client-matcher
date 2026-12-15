# Spec Delta

## MODIFIED Requirements

### Requirement: Версии токена и правил
После изменения логики assessment в этом change RuleVersion SHALL стать 4. TokenVersion SHALL оставаться 2 при сохранении структуры claims и формата подписанного токена.

#### Scenario: Новая версия правил при прежнем формате
- **WHEN** действующий по сроку, подписи и паре токен имеет TokenVersion=2 и RuleVersion=3, а текущая оценка использует RuleVersion=4
- **THEN** запрос отклоняется с 409 assessment_stale при сравнении RuleVersion до чтения источников. Связь и аудит не сохраняются.

#### Scenario: Токен актуальной версии правил
- **WHEN** действующий по сроку, подписи и паре токен имеет TokenVersion=2 и RuleVersion=4, а fingerprint повторного чтения совпадает
- **THEN** токен проходит проверку свежести и применяются условия сохранения по текущей оценке.
