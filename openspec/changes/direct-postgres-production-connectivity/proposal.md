# Proposal

## Why

На Ubuntu Bitrix proxy, SITE и OD доступны приложению через TCP на loopback хоста. Production Compose должен использовать эти endpoints напрямую, сохранив ограничения доступа к HTTP и гарантии готовности OD перед запуском. Host networking согласован владельцем для Linux/Ubuntu. Режимы и настройки промежуточных пулов предстоит подтвердить на инфраструктуре. Этот change касается production-подключений и сохраняет отдельный gate Stage 5.

## What Changes

- **BREAKING для production deployment.** Прямые независимые пулы SITE и OD заменяют SSH. Production получает по пять обязательных параметров PostgreSQL и `WEBHOOK_URL` из окружения запуска. Удаляются production SSH-настройки, монтирования и восстановление туннелей.
- **BREAKING для конфигурации Bitrix24.** Используется `WEBHOOK_URL`. Допустимы классический HTTPS webhook и корневой HTTP endpoint на loopback IP для reverse proxy.
- Production backend и Nginx работают в host network на Linux/Ubuntu. Оба HTTP-слушателя ограничены IPv4 loopback, Nginx сохраняет настраиваемый frontend-порт и same-origin проксирование API. Оба Compose явно выбирают свой target фронтенда.
- В OD сохраняются схема `apps`, встроенный Goose, проверка прав и готовности перед HTTP, проверка OD в healthcheck и ограниченное по времени завершение зависшего старта. До выкладки команда деплоя подтверждает прямой PostgreSQL либо эффективный PgBouncer session pooling с безопасным reset и достаточной ёмкостью для OD. Ожидание lock ограничено, а время освобождения lock при занятой серверной сессии зависит от инфраструктуры. SITE использует расширенный протокол pgx без именованных prepared statements.
- Локальный Compose сохраняет bridge-сеть, синтетические CSV, собственную PostgreSQL и отдельный мигратор. Сохраняется локальный режим с отдельной SITE PostgreSQL.

## Capabilities

### New Capabilities

- `production-postgres-connectivity` описывает прямые SITE и OD, конфигурацию, схему OD и жизненный цикл production backend. Заменяет реализованные production SSH-требования Stage 3 и сверки прав OD.

### Modified Capabilities

- `frontend-delivery` описывает production host networking и same-origin проксирование с loopback-слушателями.
- `site-record-source` уточняет прямое подключение SITE в production и локальные режимы.
- `crm-record-source` обновляет требования к URL и транспорту Bitrix24 из завершённого change `bitrix24-crm-adapter`.

## Impact

Затронуты backend config, composition root, платформенные PostgreSQL и SSH-пакеты, создание Bitrix24 HTTP-клиента, оба Compose, конфигурация Nginx, тесты и инструкции по развёртыванию. Исторические документы Stage 3 и предшествующие OpenSpec changes сохраняются. HTTP API, OpenAPI, frontend UX, правила matching, SQL-запросы адаптеров данных и SQL-миграции вне scope.
