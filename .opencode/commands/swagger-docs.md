---
description: Спроектировать и реализовать OpenAPI 3.1 и локальный Swagger UI через OpenSpec
agent: build
---

Выполни задачу добавления Swagger/OpenAPI в существующий backend.

1. Загрузи skill `openapi-swagger` и `safe-go-change`.
2. Прочитай root/backend AGENTS и применимые rules.
3. Проверь `git status` и существующий diff. Не затрагивай пользовательские изменения.
4. Изучи реальные router, handlers, DTO, response mapping, tests, Dockerfile и compose. Не открывай клиентские CSV и `.env`.
5. Создай один OpenSpec change `add-openapi-swagger-ui`; используй установленные OpenSpec workflows. Зафиксируй фактические маршруты и контракт, совместимость выбранных библиотек с Go 1.26.1/Gin, генерацию OpenAPI 3.1, Swagger UI, Docker и тестирование.
6. Проверь, что OpenSpec artifacts согласованы и change валиден. Затем реализуй задачи этого change в текущей сессии, не спрашивая подтверждение на каждый безопасный шаг. Если обнаружится, что реализация требует изменения существующего API, бизнес-логики, миграций или чтения клиентских данных, остановись и объясни блокер.
7. После реализации выполни доступные проверки: генерация, проверка JSON/YAML/OpenAPI version, повторная генерация и diff, `go test ./...`, `go vet ./...`, `go build ./...`, `git diff --check`, Docker config/build/run если возможно.
8. Не делай commit, push, reset, `docker compose down -v`.

В конце представь короткий отчёт: решение, файлы, зависимости, путь к OpenAPI JSON/YAML, URL Swagger UI, проверки и непроверенные пункты.

Дополнительные ограничения/пожелания пользователя: $ARGUMENTS
