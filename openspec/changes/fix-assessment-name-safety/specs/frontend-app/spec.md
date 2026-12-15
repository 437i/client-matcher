# Spec Delta

## ADDED Requirements

### Requirement: Проверки имени и полного ФИО объясняются простым языком
Frontend SHALL отображать элементы checks с полем full_name понятными русскими сообщениями. Для full_name probable_match SHALL показываться сообщение о возможном другом порядке имени и фамилии, для full_name mismatch — о словах в карточке Bitrix, которых нет в записи сайта. Новые обязательные поля и подтверждения SHALL NOT добавляться; используется существующая форма requires_confirmation.

#### Scenario: Перестановка ролей SITE
- **WHEN** оценка вернула requires_confirmation с check field=full_name, code=probable_match
- **THEN** в различиях показано сообщение «полное имя — похоже, имя и фамилия записаны в другом порядке. Сверьте записи.»; форма подтверждения и сохранения доступна как обычно

#### Scenario: Необъяснённый остаток полного имени
- **WHEN** оценка вернула requires_confirmation с check field=full_name, code=mismatch и last_name/first_name со статусом exact или normalized_match
- **THEN** различия показывают full_name с понятным объяснением, а last_name и first_name отображаются как совпадающие; ложное сообщение о различии фамилии не показывается

#### Scenario: Неизвестное поле проверки
- **WHEN** ответ содержит неизвестное поле или код проверки
- **THEN** элемент безопасно пропускается, остальные проверки и сохранение не ломаются
