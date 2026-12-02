# Spec Delta

## MODIFIED Requirements

### Requirement: Production-контейнер отдаёт собранное приложение и проксирует API
Production Compose SHALL явно выбирать build.target: production. Production-образ SHALL собираться в несколько ступеней, отдавать статические файлы собранного приложения через веб-сервер, перенаправлять неизвестные пути на индексный файл приложения и проксировать /api/ на backend того же origin.

#### Scenario: Сборка образа
- **WHEN** собирается production-образ фронтенда
- **THEN** образ содержит только статические файлы собранного приложения и конфигурацию веб-сервера, а dev-зависимости и исходники в итоговый образ не попадают

#### Scenario: Приложение открывается по корню
- **WHEN** выполняется запрос корневого пути к контейнеру фронтенда
- **THEN** возвращается индексный файл собранного приложения

#### Scenario: Неизвестный путь открывает приложение
- **WHEN** выполняется запрос пути, которого нет на диске
- **THEN** возвращается индексный файл приложения со статусом 200, а не ошибка 404

#### Scenario: API-запрос проксируется
- **WHEN** выполняется запрос GET /api/v1/links к контейнеру фронтенда
- **THEN** ответ приходит от backend и содержит список связей

#### Scenario: Файлы окружения не попадают в образ
- **WHEN** проверяется содержимое контекста сборки фронтенда
- **THEN** файлы .env и .env.* исключены правилами frontend/.dockerignore и не попадают в образ

### Requirement: Compose запускает фронтенд отдельным сервисом без изменения backend
Локальный docker-compose.yml SHALL явно выбирать build.target: local, использовать bridge upstream backend:8080 и запускать frontend на отдельном настраиваемом порту по умолчанию 3000. Порт и поведение локального backend API SHALL сохраняться. Same-origin API SHALL работать без CORS middleware.

#### Scenario: Стек запускается целиком
- **WHEN** выполняется docker compose up --build -d с локальной конфигурацией
- **THEN** поднимаются база, миграции, backend и frontend, и приложение доступно на порту frontend

#### Scenario: Backend не изменён
- **WHEN** сравнивается локальный сервис backend с прежней версией
- **THEN** его маршруты, порт, переменные окружения и том с тестовыми данными сохраняются

#### Scenario: Порт настраивается
- **WHEN** для локального Compose задан другой порт frontend
- **THEN** frontend публикуется на этом порту, а порт backend сохраняется

#### Scenario: Опубликованные порты доступны только с локального хоста
- **WHEN** разворачивается локальный docker-compose.yml
- **THEN** опубликованные host-порты frontend и backend по умолчанию привязаны к 127.0.0.1

#### Scenario: CORS не требуется
- **WHEN** приложение обращается к API через прокси того же origin
- **THEN** в backend отсутствует middleware, разрешающий кросс-доменные запросы

## REMOVED Requirements

### Requirement: Отдельный production Compose
**Reason**: Требование Stage 3 описывает SSH, монтирование ключей и production bridge. Его заменяет требование о production HTTP на loopback Linux-хоста.
**Migration**: Использовать отдельный production Compose с прямыми подключениями и host networking. Образы по-прежнему исключают runtime-файлы и данные.

## ADDED Requirements

### Requirement: Production HTTP доступен только на loopback Linux-хоста
Production Compose SHALL содержать только backend и frontend. Оба сервиса SHALL использовать host network Linux/Ubuntu без ports и service networks. Backend SHALL слушать только 127.0.0.1:8080, frontend SHALL слушать только 127.0.0.1 на FRONTEND_PORT с default 3000 только при отсутствии переменной и проксировать /api/ на http://127.0.0.1:8080. Frontend SHALL ждать успешного healthcheck backend.

#### Scenario: Запуск на Ubuntu
- **WHEN** host-local Bitrix proxy, SITE и OD доступны на своих портах, а порты HTTP свободны
- **THEN** backend достигает всех трёх endpoints, healthcheck проверяет /healthz на 127.0.0.1:8080, Nginx отдаёт UI и передаёт путь API без изменений

#### Scenario: Сборка production-образов
- **WHEN** собираются образы production Compose
- **THEN** backend включает встроенные миграции, а оба образа и их build contexts исключают runtime-файлы с секретами и данные CRM

#### Scenario: Другой порт frontend
- **WHEN** указан допустимый свободный FRONTEND_PORT
- **THEN** Nginx слушает его вместо 3000 и сохраняет маршрутизацию API и SPA

#### Scenario: Порт frontend не задан
- **WHEN** production-образ запускается через Compose или напрямую без FRONTEND_PORT
- **THEN** Nginx слушает на 127.0.0.1:3000

#### Scenario: Некорректный порт frontend
- **WHEN** FRONTEND_PORT передан пустым либо задан в форме, отличной от десятичных цифр в диапазоне 1–65535
- **THEN** frontend отклоняет запуск до подстановки значения в конфигурацию Nginx

#### Scenario: Сетевые ограничения
- **WHEN** production Compose запущен
- **THEN** backend работает непривилегированным пользователем с cap_drop ALL, Nginx запускает непривилегированных worker со штатным master и cap_drop NET_RAW, оба сервиса работают с no-new-privileges, у приложения отсутствуют слушатели на внешних интерфейсах, Compose не публикует HTTP, PostgreSQL или Bitrix proxy через Docker ports

#### Scenario: Локальный Compose
- **WHEN** используется стандартный docker-compose.yml
- **THEN** frontend и backend общаются через Compose bridge, frontend проксирует на backend:8080 и сохраняет локальную настройку порта через Compose
