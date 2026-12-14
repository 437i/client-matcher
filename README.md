# Client Matcher

Внутреннее веб-приложение для сотрудников фонда. Оно помогает связать запись с сайта с карточкой в Bitrix24. Сотрудник вводит ID записи сайта, проверяет найденных кандидатов и сохраняет связь после сверки обеих записей. Карточку можно найти и вручную по ФИО, ID или ссылке. Сохранённые связи можно выгрузить в CSV.

## Запуск на сервере

[Инструкция по развёртыванию на Ubuntu](docs/production.md) содержит команды запуска, проверки подключений и просмотра логов.

## Локальная демонстрация

Нужны Docker с Compose v2 и браузер. Из корня репозитория выполните команду ниже.

```bash
docker compose up -d --build
```

Откройте [приложение](http://localhost:3000) или [Swagger UI](http://localhost:8080/docs/). Локальный режим использует синтетические CSV для сайта и CRM и запускает собственную PostgreSQL для связей. При установленном Make команда `make run` также открывает приложение в браузере, когда оно готово.

Чтобы остановить демонстрацию, выполните `docker compose stop`. Пример настроек для локальной разработки приведён в [.env.example](.env.example).

## Локальная разработка (backend и frontend напрямую)

Требования: Go 1.26.1, Node.js `^22.22.2 || ^24.15.0 || >=26.0.0`, PostgreSQL 16 для собственных связей. Минимальные версии Go и Node заданы в `backend/go.mod` и `frontend/package.json`.

### Backend (CSV + собственная PostgreSQL)

Backend читает CRM и сайт напрямую из CSV и пишет связи в собственную PostgreSQL. Сам backend применяет миграции только в режиме `production-direct`; при локальном запуске схему создаёт служба `migrate` из Compose (либо Goose вручную).

1. Поднимите только базу и примените миграции:

```bash
docker compose up -d db migrate
```

2. Запустите сервер из `backend/`. `SITE_PATH`/`CRM_PATH` указывают на синтетические фикстуры из `testdata/`:

```bash
cd backend
DB_HOST=127.0.0.1 DB_PORT=5432 \
DB_USER=client_matcher DB_PASSWORD=client_matcher DB_NAME=client_matcher DB_SSLMODE=disable \
CRM_SOURCE=csv CRM_PATH=../testdata/crm.csv \
SITE_SOURCE=csv SITE_PATH=../testdata/site.csv \
PORT=8080 go run ./cmd/server
```

Сервер слушает `http://localhost:8080`; Swagger UI — `http://localhost:8080/docs/`, проверка готовности — `GET /healthz`. `main.go` автоматически загружает `.env` из текущего каталога при локальном транспорте (`DB_TRANSPORT` не равен `production-direct`), поэтому те же значения можно вынести в `backend/.env` и не дублировать в командной строке.

### Frontend (Vite dev-сервер)

Dev-сервер проксирует `/api` на `http://localhost:8080` (см. `frontend/vite.config.ts`), поэтому backend должен быть запущен.

```bash
cd frontend
npm ci
npm run dev
```

Откройте адрес, который выведет Vite (по умолчанию `http://localhost:5173`).

## Тесты и проверки

Из корня репозитория доступен `make`, объединяющий разные наборы проверок:

```bash
make doctor         # проверить Docker CLI, Compose v2 и запущенный daemon
make backend-test   # cd backend && go test ./...
make frontend-check # npm ci и все проверки frontend (типы, lint, тесты, сборка)
make test           # backend-test + frontend-check
make verify         # проверка Compose + backend-test + frontend-check
```

Без Make те же шаги выполняются вручную.

Backend (из `backend/`):

```bash
go test ./...   # модульные и HTTP-тесты
go vet ./...    # статический анализ
go build ./...  # сборка
```

Часть тестов — интеграционные: они по умолчанию пропускаются, пока не заданы переменные окружения:

- `CLIENT_MATCHER_TEST_DSN` — одноразовая пустая PostgreSQL для тестов репозитория связей (`internal/adapters/outbound/link/postgres`). Тесту также нужен исполняемый файл `goose` в `PATH`.
- `CLIENT_MATCHER_SITE_TEST_DSN` — одноразовая синтетическая база сайта для `internal/adapters/outbound/site/postgres`; не должна совпадать с `CLIENT_MATCHER_TEST_DSN`.
- `CLIENT_MATCHER_DIRECT_INTEGRATION=1` — прямое подключение к одноразовым PostgreSQL на loopback-портах 55410/55416 (`internal/platform/db`, `cmd/server`).
- `CLIENT_MATCHER_DIRECT_RESET_INTEGRATION=1` — сценарии PgBouncer и сброса сессий OD.

Все перечисленные базы должны быть одноразовыми и содержать только синтетические данные.

Frontend (из `frontend/`):

```bash
npm run typecheck   # TypeScript, тесты и конфигурация сборки
npm run lint        # ESLint
npm run test        # Vitest (однократный прогон)
npm run test:watch  # Vitest в режиме наблюдения
npm run build       # production-сборка в dist/
npm run api:types   # перегенерировать типы из backend/openapi/swagger.yaml
```

OpenAPI-документацию перегенерируйте из `backend/` командой `go generate ./openapi` после изменения HTTP-аннотаций handlers. Python-утилита подсчёта использования Wellflow проверяется отдельно: `python3 -m unittest discover -s tests -p 'test_wellflow_usage.py' -v` (подробности в [docs/wellflow-usage.md](docs/wellflow-usage.md)).

Не отмечайте проверку как пройденную, если она фактически не запускалась. Docker-проверки требуют запущенного daemon.
