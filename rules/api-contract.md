# HTTP API contract rules

- Источник истины для существующих маршрутов — Gin registration в `backend/internal/adapters/inbound/http/router.go`.
- Источник истины для JSON request/response — DTO в `handlers/dto.go` и фактические handlers.
- Источник истины для статусов и error codes — `handlers/response.go` и код конкретного handler.
- Не додумывай параметры, поля, статусы, ошибки или примеры. Если поведение не подтверждено кодом/тестом, укажи неопределённость.
- Не меняй контракт ради генератора OpenAPI. Аннотации должны отражать реальный код.
- CSV export — отдельный бинарный/текстовый HTTP-ответ с `Content-Type: text/csv; charset=utf-8` и `Content-Disposition: attachment`. CSV содержит ровно шесть колонок в порядке `site_id, site_full_name, site_birthday, crm_id, crm_full_name, crm_birthday`; даты в формате `YYYY-MM-DD`, отсутствующие имя или дата дают пустую ячейку, при отсутствии карточки её ID сохраняется.
- Сохранение связи требует актуального `assessment_token`; без него `POST /api/v1/links` возвращает `400 assessment_token_required` до чтения источников.
- `/healthz` расположен вне `/api/v1`.
- Не путай публичные HTTP DTO с Domain-моделями.
- Не помещай внутренние ошибки, SQL, stack trace, переменные окружения и секреты в публичные ответы.
