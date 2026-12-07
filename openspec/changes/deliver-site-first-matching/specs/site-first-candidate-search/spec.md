## Purpose

Получить запись сайта и ранжированных кандидатов Bitrix по одному номеру, с резервным поиском карточки по имени или номеру.

## ADDED Requirements

### Requirement: Получение SITE и кандидатов одним запросом
GET /api/v1/site-clients/{id}/candidates SHALL вернуть объект site_client, search_status и массив candidates в порядке backend. Application service SHALL читать SITE через SiteReader и искать через CRMReader по исходному FullName при наличии поискового токена и SHALL NOT исключать кандидата по дате рождения. Поиск SHALL NOT выбирать карточку или создавать связь.

#### Scenario: Стандартное имя и разные даты
- **WHEN** запись SITE найдена и CRM возвращает подходящих по имени кандидатов с разными датами
- **THEN** ответ 200 содержит SITE, search_status=completed и ранжированный список до 50 кандидатов. Разные CRM ID остаются отдельными результатами.

#### Scenario: Поиск завершился без совпадений
- **WHEN** CRM успешно обработал выражение и совпадений нет
- **THEN** 200 с SITE, search_status=completed и candidates=[]. Поле search_reason отсутствует во всех ответах completed.

#### Scenario: Нестандартное пригодное имя
- **WHEN** исходное SITE FullName содержит хотя бы один поисковый токен, включая нестандартное имя из трёх или четырёх слов
- **THEN** CRM search получает исходную строку целиком одним выражением. Роли словам не назначаются, успешный поиск даёт completed.

#### Scenario: Автопоиск пропущен
- **WHEN** у найденного SITE нет имени, пригодного для существующего поиска
- **THEN** 200 с SITE, search_status=not_performed, search_reason=no_searchable_name и candidates=[]. Вызов CRM не выполняется.

#### Scenario: Запись SITE отсутствует
- **WHEN** SITE ID не найден
- **THEN** 404 site_client_not_found.

#### Scenario: SITE недоступен
- **WHEN** SiteReader сообщает о технической недоступности SITE
- **THEN** 503 site_source_unavailable.

#### Scenario: CRM недоступен
- **WHEN** CRM недоступен по причине транспорта, прав, авторизации, квоты или дочернего таймаута при активном HTTP-запросе
- **THEN** 503 crm_source_unavailable.

#### Scenario: Некорректный ответ Bitrix и неопределённое продолжение списка
- **WHEN** ответ crm.item.list содержит битый JSON, неверную структуру списка, повреждённый next или метаданные, по которым нельзя достоверно определить продолжение
- **THEN** 502 crm_source_invalid_response без частичной выдачи. Адаптер проверяет сырой next до того, как SDK сможет свести повреждённое значение к nil.

#### Scenario: Сбой после получения страницы
- **WHEN** следующую страницу прочитать не удалось или бюджет чтений исчерпан до завершения
- **THEN** запрос завершается безопасной ошибкой по её категории, без накопленных кандидатов и без completed. Лимит 50 применяется после успешного ранжирования.

#### Scenario: Некорректная карточка источника
- **WHEN** данные записи SITE или строки CRM некорректны
- **THEN** 502 invalid_source_client_data.

#### Scenario: Завершение входящего запроса и внутренняя ошибка
- **WHEN** истекает входящий дедлайн, клиент отменяет запрос или возникает неизвестная внутренняя ошибка
- **THEN** дедлайн даёт 504 timeout, для отмены сохраняется служебный 499 request_canceled и освобождаются ресурсы без требования доставки ответа после закрытия соединения. Внутренняя ошибка даёт 500 internal_error. Ответы ошибок содержат только безопасные code и message.

### Requirement: Минимальные карточки и точная ссылка Bitrix
SITE DTO SHALL содержать ровно id, full_name и birthday. CRM DTO SHALL содержать ровно id, full_name, birthday и bitrix_url. id SHALL быть строкой. birthday SHALL присутствовать всегда как YYYY-MM-DD или null. Assessment SHALL использовать те же DTO карточек.

#### Scenario: Паритет JSON и OpenAPI
- **WHEN** сериализуются карточки SITE и CRM, в том числе без даты рождения
- **THEN** тесты проверяют точные множества ключей каждого DTO, отсутствие clinic, organization, first_name, last_name, patronymic, short_name и прочих полей источника, а также явный null в birthday. OpenAPI требует те же ключи и допускает nullable birthday. Parity tests проверяют соответствие фактическим ответам.

#### Scenario: Ссылка для кандидата
- **WHEN** в автоматической или ручной выдаче есть карточка 26176
- **THEN** bitrix_url равен https://bitrix.podari-zhizn.ru/page/children_database/deti/type/135/details/26176/. Для каждого ID применяется точный шаблон https://bitrix.podari-zhizn.ru/page/children_database/deti/type/135/details/{id}/ с проверенным положительным десятичным ID, завершающим слешем и без query или fragment. Адрес собирает отдельный серверный helper из фиксированного шаблона без данных webhook.

### Requirement: Исходное имя SITE сохраняется для поиска и fingerprint
Адаптер SITE PostgreSQL SHALL записывать public.children.title дословно в SiteClient.FullName до вызова существующего parser. SQL NULL даёт пустую строку. Поиск и fingerprint SHALL использовать исходный FullName. Fingerprint SHALL сериализовать его без trim и нормализации. HTTP full_name MAY применять TrimSpace для отображения. Parser сохраняет прежнее поведение.

#### Scenario: Исходное имя SITE и отображение
- **WHEN** public.children.title содержит начальные, конечные или повторяющиеся пробелы
- **THEN** SiteClient.FullName сохраняет все пробелы. При пригодном имени поиск получает исходную строку целиком. Если изменились только пробелы, fingerprint меняется даже при одинаковом результате parser и одинаковом отображении.

### Requirement: Два режима ручного поиска
POST /api/v1/crm-clients/search SHALL принимать mode=name со строковым непустым после trim query либо mode=id со строковым каноническим положительным десятичным id. Режим id SHALL использовать CRMReader.GetByID. Оба режима SHALL возвращать массив того же DTO. Режим имени SHALL поддерживать части ФИО и несколько компонентов в любом порядке.

#### Scenario: Явный ID и ошибки CRM
- **WHEN** передан корректный id
- **THEN** найденная карточка возвращается массивом из одного элемента. Достоверный ErrCRMNotFound от CRMReader даёт 404 crm_client_not_found. Для Bitrix неоднозначный REST NOT_FOUND и бескодовый HTTP 404 дают 503 crm_source_unavailable, битый JSON или неверная структура crm.item.get дают 502 crm_source_invalid_response, некорректные поля карточки дают 502 invalid_source_client_data.

#### Scenario: Неверный ввод или режим
- **WHEN** передан пустой query в name, недопустимый ID или URL в id, пропуск или неверный тип обязательного поля, неизвестный mode, id в name или query в id, включая null
- **THEN** 400 invalid_body до обращения к источнику.

#### Scenario: Границы локального JSON decoder
- **WHEN** проверяется тело ручного POST
- **THEN** принимается один JSON-объект до 16 КиБ. Ошибка синтаксиса, null верхнего уровня и другие типы верхнего уровня дают 400 invalid_body. Превышение лимита даёт 413 request_too_large. Декодирование остальных маршрутов сохраняет своё поведение.

#### Scenario: Неизвестное свойство JSON
- **WHEN** корректный запрос содержит дополнительный неизвестный ключ
- **THEN** ключ игнорируется, известные поля проверяются согласно выбранному режиму.

#### Scenario: Части имени
- **WHEN** введены части имени и фамилии в любом порядке
- **THEN** действующее ранжирование возвращает до 50 результатов в стабильном порядке либо [] при отсутствии совпадений.
