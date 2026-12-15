# Spec Delta

## MODIFIED Requirements

### Requirement: Выбор источника сайта
Приложение SHALL поддерживать CSV по умолчанию и явно выбираемый PostgreSQL-режим с отдельной конфигурацией и пулом сайта. Production SHALL подключаться к SITE по SITE_HOST и SITE_PORT и выполнять чтение через pgx QueryExecModeExec без именованных prepared statements. Ошибка настройки или подключения SHALL останавливать запуск выбранного режима.

#### Scenario: Демонстрация
- **WHEN** в локальном режиме источник не задан или выбран CSV
- **THEN** существующая демонстрация работает без настроек и соединения с PostgreSQL сайта

#### Scenario: Режим PostgreSQL
- **WHEN** явно выбран PostgreSQL сайта
- **THEN** CSV сайта не требуется, подключение сайта отдельно от собственной БД и при ошибке отсутствует автоматический переход на CSV

#### Scenario: PostgreSQL в production
- **WHEN** выбран production-direct и SITE доступен напрямую или через совместимый PgBouncer, включая transaction pooling без трекинга именованных prepared statements
- **THEN** чтение по ID сохраняет действующие результаты и ошибки адаптера

#### Scenario: Интеграционная совместимость SITE с PostgreSQL 10.23
- **WHEN** проверяется production-подключение SiteReader напрямую к синтетической PostgreSQL ровно 10.23
- **THEN** Verify SHALL подтвердить успешное чтение id, title и календарного birthday по ID, включая NULL birthday как отсутствующую дату и отсутствие записи для неизвестного ID. Несовместимость блокирует завершение Verify

#### Scenario: Недопустимая конфигурация
- **WHEN** транспорт или источник SITE неизвестен либо production-direct задан с другим источником, чем postgres
- **THEN** backend отклоняет конфигурацию до подключения к источникам и запуска HTTP

#### Scenario: Прямая локальная проверка PostgreSQL
- **WHEN** вне production выбрана отдельная PostgreSQL сайта
- **THEN** сохраняются настройки SITE_DB_*, включая SITE_DB_SSLMODE
