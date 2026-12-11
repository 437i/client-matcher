# Фактическое состояние Client Matcher

Дата обновления 2026-12-11. [Дорожная карта](roadmap.md)

## Выпуск — итоговое Code Review (5.4, закрыт)

Задача 5.4 закрыта после четырёх независимых read-only проходов GLM 5.4 по итоговому diff `d5387c3..HEAD` с использованием скиллов `backend-review` и `frontend-review` (режим «по переданному diff»). Счётчик — 45/48. Вердикт координатора: **READY WITH NOTES** — подтверждённых Critical/High/Medium-дефектов, блокирующих выпуск, нет. Открыты только задачи 1.1–1.3, заменённые решением владельца от 2026-12-09.

**Проходы и разбор.** П1 (matcher): reviewer дал NOT READY по F1 — якобы частичные разбиения title дают ложный ready при лишнем слове. F1 **опровергнут фактами**: `assessment_test.go:115` «extra title word does not create a UF conflict» и спецификация прямо разрешают дополнительное слово title без противоречия UF; это согласованное поведение, а не дефект. П2 (сохранение/экспорт): READY WITH NOTES; M1 (экспорт читает CRM в обход `readCRM`) — подтверждён как расхождение, влияние ограничено (ID связей уже канонические, проверка даты продублирована); M2 (два внешних чтения на связь) — подтверждён риск масштабирования; M3 (устаревшие правила) — **подтверждён**. L1/L2 опровергнуты: `readSite` сам проверяет `ctx.Err()`, а для ready есть `else if confirmed || reason != "" → ErrInvalidConfirmation`. П3 (HTTP/DTO/OpenAPI): NOT READY по M1/M2 **опровергнут живым API**: отсутствующий, `null` и пробельный токен дают `400 assessment_token_required`; `Birthday` имеет `extensions:"x-nullable"`, в swagger `type: [string, "null"]`; `checks` инициализирован `make(...)`, карточки/token/expires_at имеют `x-nullable`; `context.Canceled`/`DeadlineExceeded` присутствуют в `mapError`. П4 (frontend): READY WITH NOTES; Medium-1 (устаревший 201 без подтверждения) **недостижим** — ввод и выбор заблокированы на время сохранения (`disabled={isSaving}`, гарды `savingRef`); Low-3 (очистка подтверждения при переоценке) — требование спецификации, не дефект; Low-4 — `expires_at` гарантирован контрактом (подтверждено живым ответом).

**Замечания ревью.** D1 (устаревшие `rules/api-contract.md` и `rules/frontend.md`: CSV «только `crm_id` и `site_id`», POST без токена) — **закрыт** коммитом `1c681ea`: правила приведены к фактическому контракту (6 колонок, `assessment_token`, `POST /crm-clients/search`, `GET /site-clients/{id}/candidates`, актуальные DTO без `clinic`/`short_name`, SITE-first scope). D2 — `ExportLinks` читает CRM напрямую (`s.crmRepo.GetByID`) вместо `s.readCRM`, поэтому классификация `ErrInvalidCRMID` иная; на сохранённых канонических ID влияние низкое. D3 — экспорт делает по два последовательных внешних чтения на связь; при сотнях связей и Bitrix24 возможен подход к `WriteTimeout` 30 с. D4 — CSV-инъекция (`=`, `+`, `-`, `@` в ФИО) и отсутствие BOM для Excel — Low, требуют решения владельца. D5 — `parseManualQuery` отклоняет ссылку без завершающего `/`, с `?`/`#` или с верхним регистром схемы — Low UX. D2–D5 не блокируют выпуск и вынесены в бэклог.

**Проверки (координатор).** Backend `go test ./...` 1056 pass / 0 fail / 8 skip, `go vet`, `go build` — 0; frontend 227/227, lint/typecheck/build — 0; OpenAPI parity PASS; `schema.d.ts` воспроизводится из `swagger.yaml`; `openspec validate --strict` valid; `git diff --check` чисто; секретов в diff нет; рабочее дерево чистое. Живой blocked-ответ содержит ровно 9 ключей, `checks=[]`, `crm_name_conflicts=[]`, карточки/token/expires_at `null`.

**Ограничения.** Реальные Bitrix24/SITE PostgreSQL и production не проверялись; интеграционные тесты без DSN пропущены (8 skip); screen reader и реальные пользовательские сессии не проводились; экспорт на сотнях связей не измерялся.

## Выпуск — release verification (5.2, закрыт)

Задача 5.2 закрыта по фактически выполненным проверкам на HEAD `0f842c1`. Счётчик — 44/48. Следующий пакет — 5.4 (итоговое Code Review).

**Подтверждённые результаты (запускал координатор).** Backend из `backend/`: `go test ./...` — 0 (1056 pass, 0 fail, 8 skip), `go vet ./...` — 0, `go build ./...` — 0. OpenAPI parity: `TestSpecIsValidOpenAPI31`, `TestSpecYAMLIsValidOpenAPI31`, `TestRuntimeJSONMatchesOpenAPISchemas` (ready/requires_confirmation/blocked/conflict/candidates completed+empty+not_performed), `TestSuccessfulResponsesMatchOpenAPISchemas`, `TestOpenAPISchemasExcludeSourceFieldsAndManualSearchIsOneOf` — PASS. Frontend из `frontend/`: `npm test` — 8/8 файлов, 227/227 pass, todo нет; `npm run lint` — 0; `npm run typecheck` — 0; `npm run build` — 0 (Vite, dist собран). `openspec validate deliver-site-first-matching --strict` — valid. `git diff --check` — чисто, рабочее дерево чистое.

**Compose.** Стандартный `COMPOSE_DISABLE_ENV_FILE=1 docker compose config --quiet` — 0. Production `docker-compose.prod.yml` на CLI `v2.40.3-desktop.1`: без переменных `config --quiet` — exit 1 (`WEBHOOK_URL` missing), со всеми 11 синтетическими переменными — exit 0, с пустыми значениями — exit 1 (`SITE_USER`/`OD_HOST` missing). Поведение совпадает с описанием в `docs/production.md`.

**Документация.** В `docs/production.md` добавлена согласованная секция «Read-only smoke после запуска»: только чтение (`/healthz`, UI 200, GET SITE по известному ID, GET CRM по известной фамилии), ожидаемые результаты, условия остановки и явный запрет POST/записи, выгрузки персональных данных и изменения конфигурации. Production smoke не выполнялся: production-доступ вне scope.

**Ограничения.** Реальные production endpoints, Bitrix24 и SITE PostgreSQL не проверялись. `go test` использует синтетические фикстуры и скипает интеграционные тесты без DSN (8 skip). Docker-образы для 5.2 не пересобирались (build проверен локально). Production-доступ, закрытие change, sync и archive не выполнялись.

## Выпуск — визуальная приёмка React (5.3, закрыт)

Задача 5.3 закрыта по фактическому проходу в браузере (Playwright) против локального backend `SITE_SOURCE=postgres` + `CRM_SOURCE=csv` и Vite. Счётчик — 43/48. Следующий пакет — 5.2 (release verification).

**Сверка с утверждённым HTML.** Компоновка повторена: один экран, две колонки при ширине ≥900 CSS px (1fr/2fr), одна колонка на узком экране; список кандидатов прокручивается независимо (`max-height` + `overflow-y: auto`), поэтому карточка SITE и заголовок списка остаются видимыми без `position: sticky`. Порядок действий совпадает: номер SITE → автопоиск → выбор кандидата → автооценка → явное сохранение → список связей → CSV. Подписи «загрузить запись» и «выбрать» начинаются со строчной буквы; сообщения о совпадениях/расхождениях также со строчной; остальной текст в обычном регистре. Осознанные отличия от демо-макета: заголовок «Связать клиента с записью на сайте» (зафиксирован в архивном design `add-frontend-app`), «Основная база (CRM)»/«База сайта» и «Кандидаты из основной базы» вместо «Bitrix» (требование `rules/non-technical-ux.md`), сохранённые связи показаны постоянно видимой карточкой с таблицей, а не сворачиваемым `<details>` (утверждено в 4.5), демо-кнопки и демо-подзаголовок отсутствуют.

**Проверенные состояния.** Пустое поле, выдача (2 кандидата с одинаковым ФИО, разными датой и ID), зелёное `ready` («Связь можно сохранить», сохранение активно), янтарное `requires_confirmation` («Требуется подтверждение», чекбокс и необязательная причина), красное `blocked` («Связь сохранить нельзя», две причины, кнопка отключена), ошибка 404 («Запись с таким номером не найдена»), persistent-подтверждение после 201, список связей и CSV. Янтарное состояние дополнительно проверено на 320 CSS px: переполнения страницы нет, textarea 256 px, чекбокс 20×20, кнопка сохранения 172×44.

**Размеры и переполнение.** 320 CSS px: `scrollWidth = clientWidth = 320`, горизонтального переполнения страницы нет; таблица связей прокручивается внутри `region` (`overflow-x: auto`, `tabindex=0`, 256/542). Эквивалент 200% (720×450): переполнения нет, поля 16 px, кнопки 44 px.

**Контраст (расчёт в браузере).** Проверено 36–42 видимых текстовых узла в состояниях «начальное», «ready», «requires_confirmation»: 0 нарушений WCAG AA (обычный текст ≥4.5:1, крупный ≥3:1). Подсказки `muted-foreground` дают 6.39–6.77:1, основной текст 16.91:1.

**Клавиатура (полный проход без мыши).** Tab: поле SITE → «загрузить запись» → «Поиск вручную» → region выдачи → «Карточка в Bitrix» → «выбрать» → Enter. После выбора фокус на имени выбранной CRM-карточки (`tabIndex=-1`), далее «Изменить выбор» → ссылка Bitrix → «Сохранить связь» → Enter. Сохранение прошло, появилось persistent-сообщение «Готово. Связь сохранена: клиент основной базы № 1223 и запись на сайте № 1323», SITE ID очищен и получил фокус, строка добавлена в список. `:focus-visible` подтверждён на всех остановках; после «Изменить выбор» фокус возвращается в region выдачи, review скрывается.

**Восемь критериев новичка.** 1) Где начать — очевидно (единственное поле с подписью и пояснением). 2) Что вводить и откуда номер — пояснение у поля. 3) Похожие кандидаты различимы (ФИО, дата, ID, ссылка). 4) Какие две записи свяжутся — обе карточки с ID видны одновременно с областью проверки. 5) Ошибки объясняют причину и следующий шаг (404, блокировка, подтверждение). 6) Успех заметен, связь находится в списке после перезагрузки. 7) CSV скачивается кнопкой с понятной подписью. 8) Задача выполнена без мыши.

**Расхождения для ограниченных пакетов (не блокируют 5.3).** D1 — после выбора фокус остаётся на имени выбранной CRM-карточки, тогда как `design.md` говорит «фокус после выбора переходит к проверке»; текущее поведение закреплено тестом `keyboard-navigation`, результат оценки объявляется через `role=status`. D2 — область «Проверка выбранной пары» не повторяет оба ID внутри себя; обе карточки с ID видны рядом на одном экране, но буквальное требование `rules/frontend.md` «both records and both IDs in a review area» выполнено не дословно. D3 — заголовок h1 24 px против `clamp(32–48px)` в макете. Остальное — согласованные отличия выше.

**Не проверено.** Screen reader (реальный), реальное скачивание файла браузером (проверен ответ и ссылка), планшетные ширины между 320 и 900 px, пользовательские сессии с сотрудниками фонда (не заявляются). Артефакты скриншотов создавались локально и не коммитились; измерения зафиксированы в этом отчёте.

## Выпуск — синтетический сквозной прогон (5.1, закрыт)

Задача 5.1 закрыта по фактически пройденному сценарию в реальном браузере (Playwright) против локального backend `SITE_SOURCE=postgres` + `CRM_SOURCE=csv` и Vite-прокси. Счётчик — 42/48. Этап 4 (frontend) завершён; следующий пакет — 5.3 (визуальная приёмка).

**Окружение прогона.** Синтетическая БД `site_synthetic` (55 записей `public.children` из `testdata/site.csv`), CRM CSV `testdata/crm.csv`, собственная OD-БД в Compose. Локальный backend на :8080, Vite на :5173 с прокси `/api`. После прогона временное окружение остановлено, Compose-стек возвращён в исходное состояние (healthz 200, frontend 200).

**Пройденные ветки (UI, фактически).** SITE 1158 → 1 кандидат → выбор → оценка `ready` (фамилия/имя/дата совпадают) → сохранение → 201 → строка 4164/1158 появилась сразу, persistent-подтверждение «Связь сохранена: № 4164 и № 1158». SITE 276 → 6056 (уже связана) → блокировка: «Связь сохранить нельзя», две причины, кнопка отключена, «Выберите другого кандидата». SITE 1317 → 7229 (`alias_match`, точная дата) → «Требуется подтверждение», чекбокс + пустой комментарий → 201, строка 7229/1317. Несуществующий 999999 → «Запись с таким номером не найдена», повтор с 1164 снова загружает запись. Ручной поиск из одного поля: имя «Федосеев» → 3 кандидата, ссылка на Bitrix 6691 → 1 кандидат. Перезагрузка страницы → все 5 связей на месте. CSV: `200 text/csv; charset=utf-8`, `Content-Disposition: attachment`, 6 колонок `site_id,site_full_name,site_birthday,crm_id,crm_full_name,crm_birthday`, пустые ячейки для отсутствующей карточки (строка 50002/10002).

**Аудит БД (подтверждено).** ready-связь 4434/579: `manually_confirmed=f`, reason NULL, codes `{}`, confirmed_at NULL. Спорная 7229/1317 (пустой комментарий): `manually_confirmed=t`, reason пустой, codes `{name:alias_match}`, confirmed_at set, `assessment_rule_version=3`. Спорная с текстом 6056/276: reason сохранён дословно.

**API-свидетельства.** `201` на `POST /links`, список отражает сохранение, оценка `blocked` возвращает `crm_already_linked`/`site_already_linked` без токена. Задержки синтетического окружения: `/candidates` ~4 мс, `/links` ~3 мс, `/links/export.csv` ~4 мс, `/link-assessments` ~2 мс.

**Ограничение, зафиксированное прогоном.** Compose-стек на CSV-адаптере SITE даёт `search_status=not_performed, search_reason=no_searchable_name`, потому что CSV-адаптер не заполняет `SiteClient.FullName` (задача 3.9 и спецификация требовали `FullName` только для PostgreSQL-адаптера). Это ограничение демо-конфигурации, не нарушение change; сквозной автопоиск проверялся в production-подобном режиме SITE PostgreSQL. Бэклог: при необходимости — заполнять `FullName` и в CSV-адаптере.

**Не проверено в 5.1.** Реальный сбой сети и таймауты (использован локальный стабильный backend), screen reader, контраст, 320 CSS px/200% (это 5.3), production Bitrix24 и production-direct. Совместимость с реальным Bitrix не проверялась.

## SITE-first — frontend-пакет 31: сохранённые связи и экспорт (4.5, закрыт)

Задача 4.5 закрыта по фактическим свидетельствам и независимому read-only ревью GLM 5.4 (READY WITH NOTES, подтверждённых Critical/High/Medium нет). Счётчик — 41/48. Frontend-этап change завершён. После успешного 201 объект `Link` из ответа сразу добавляется в таблицу сохранённых связей, не дожидаясь фонового `GET /links`; объединение с серверным списком дедуплицирует по `id` и по паре `crm_id+site_id`; локальные записи переживают сбой/задержку GET и не дублируются, поздний 201 прежней версии добавляет строку без сброса текущего экрана. CSV-выгрузка — обычная ссылка `/api/v1/links/export.csv` с `download`, без fetch/парсинга; подпись описывает шесть колонок (номера, имена, даты рождения) и пустые ячейки.

**Изменённые файлы (7, только scope).** `App.tsx` (`recentLinks`, объединение/дедупликация, добавление `Link` после 201), `features/saved-links/SavedLinksSection.tsx` (тексты 16px, подпись CSV, `outline` фокус, цели ≥44px), `App.test.tsx`, `App.safety.test.tsx`, `test/utils.tsx` (типизированная `savedLinkA`, POST /links отвечает реальной парой), `test/keyboard-navigation.test.tsx`, `test/accessibility.test.tsx`. Backend, OpenAPI, `schema.d.ts`, `api/client.ts`, `lib/workflow.ts`, `CrmSearchForm`, `CrmCandidates`, `SiteLookupStep`, `LinkReviewStep`, `index.css` и зависимости не менялись.

**Проверки (координатор перезапускал лично).** `npx tsc -p tsconfig.app.json --noEmit` — 0; `npm run typecheck` — 0; `npm test` — 8/8 файлов, 227/227 passed, 0 todo; `npm run lint -- src` — 0; `npm run build` — успешно (tsc -b + vite build); `git diff --check` чисто.

**Ревью и разбор findings.** Вердикт READY WITH NOTES. Low-2 (дедупликация по паре якобы скрывает легитимные строки) снят: миграция `20261109141005_create_client_links.sql` задаёт `UNIQUE (crm_id)` и `UNIQUE (site_id)`, повтор пары невозможен. Low-4 (активная выгрузка при ошибке GET) снят: `canExport = links !== undefined && !isLoading && !errorMessage`. Info про пустые ячейки подтверждён: `link_csv.go` оставляет пустые значения, если карточка отсутствует. Остаются Low/Info: Low-1 — локальная строка живёт до перезагрузки страницы (осознанное допущение, эндпоинта удаления нет); Low-3 — `savedLinks` пересчитывается без `useMemo` (незаметно на сотнях связей); Low-5 — новая строка встаёт в конец таблицы; при фоновом GET на миг показывается «Загружаем список…» и кнопка выгрузки гаснет. Не блокируют.

**Остаточные риски.** Реальное скачивание файла, контраст, screen reader, прокрутка и поведение на узких экранах в браузере не проверялись (jsdom без canvas/навигации). Backend-уникальность пары и порядок строк GET подтверждены по миграции, но не прогоном. Следующий пакет — 5.1 (этап 5: инфраструктура/документация).

## SITE-first — frontend-пакет 30: ручной поиск по ID и ссылке (4.6, закрыт)

Задача 4.6 закрыта по фактическим свидетельствам и независимому read-only ревью GLM 5.4 (READY WITH NOTES, подтверждённых Critical/High/Medium нет). Счётчик — 40/48. То же поле «Поиск вручную» теперь распознаёт канонический CRM ID и полную ссылку на карточку Bitrix: ссылка разбирается локально, на сервер уходит только `{mode:"id",id}`; неканонический числовой/URL-ввод даёт ошибку поля без HTTP-запроса; введённый адрес не используется для fetch/redirect/логирования. ФИО-режим 4.3 сохранён (debounce 300 мс, Enter/«искать» сразу).

**Изменённые файлы (7, только scope).** `App.tsx` (выбор режима, ошибки поля и 404, переключение выдачи), `api/client.ts` (`ManualSearchRequest` из сгенерированного типа, тело name/id), `features/crm-search/CrmSearchForm.tsx` (подпись/подсказка «ФИО, ID или ссылка», ошибка поля, фокус), `lib/workflow.ts` (чистый `parseManualQuery`, `validationError`), `lib/workflow.test.ts` (unit-матрица парсера), `App.safety.test.tsx`, `test/utils.tsx` (маршрут name/id). Backend, OpenAPI, `schema.d.ts`, `CrmCandidates`, `SiteLookupStep`, `LinkReviewStep`, `SavedLinksSection`, `index.css`, keyboard/accessibility/App-тесты и зависимости не менялись.

**Парсер `parseManualQuery` (проверено по коду).** Принимает точный префикс `https://bitrix.podari-zhizn.ru/page/children_database/deti/type/135/details/` + канонический ID + `/`; отклоняет http, чужой host и суффикс, userinfo, любой порт (включая 443/8443), query, fragment, percent-encoding, обратный слеш, пропущенный/лишний сегмент, другой entityTypeId. ID — `^[1-9][0-9]{0,18}$` и `BigInt ≤ 9223372036854775807`; 0, знак, ведущие нули и переполнение → `invalid-id`; прочее → `name`. `BigInt` не может бросить исключение (только ASCII-цифры после regex).

**Проверки (координатор перезапускал лично).** `npx tsc -p tsconfig.app.json --noEmit` — 0; `npm run typecheck` — 0; `npm test` — 8/8 файлов, 220/220 passed, 0 todo; `npm run lint -- src` — 0; `git diff --check` чисто.

**Ревью и разбор findings.** Вердикт READY WITH NOTES. F1 (якобы `validationError` не сбрасывается и результат ID не показывается) и F4 (якобы поздний ответ ID применяется) сняты по коду: `manual-query-changed` строит `manual` из `initialManualSearch` (без `validationError`, `status: idle`, без `requestId`), а `manual-search-succeeded/failed` применяются только при `status === 'loading'` и совпадении `requestId`. F2 (эффект фокуса зависит от всего `manual`) — Low: пока ошибка установлена, поиск не стартует, ввод её снимает. F3 (подсказка не говорит «для номера/ссылки нажмите кнопку», расхождение «ID»/«номер карточки Bitrix»), F5 (имя с `/` трактуется как ссылка), F6 (регистр host), F7 (текст 502/503 в режиме id) — Low/Info, не блокируют. Тесты подтверждают: 12 невалидных значений → 0 POST, ошибка поля с фокусом, автоматическая выдача видна; поздний name-ответ после ID игнорируется; 404/502/503 обрабатываются.

**Остаточные риски.** Debounce проверен fake timers, остальное — реальными таймерами/`findBy`. Реальный браузер, контраст, screen reader и эвристический проход с сотрудниками не проводились. Следующий пакет — 4.5 (сохранённые связи и экспорт), после него этап 5 (инфраструктура/документация).

## SITE-first — frontend-пакет 29: ручной поиск по ФИО (4.3, закрыт)

Задача 4.3 закрыта по фактическим свидетельствам и независимому read-only ревью GLM 5.4 (READY WITH NOTES, подтверждённых Critical/High/Medium нет). Счётчик — 39/48. Под полем SITE ID после успешной загрузки записи появился свёрнутый блок «Поиск вручную»: одно поле ФИО, debounce 300 мс, POST `/api/v1/crm-clients/search` с `{mode:"name", query}`; Enter и «искать» отправляют сразу и отменяют таймер. Ручная выдача показывается в общей области кандидатов; SITE и его карточка сохраняются, выбранная пара/оценка/подтверждение сбрасываются при изменении критерия, поздние ответы отбрасываются по `requestId`. Режимы ID/ссылки (4.6) и сохранённые связи (4.5) остаются.

**Изменённые файлы (8, только scope).** `App.tsx` (форма, debounce-эффект, guards, общая выдача), `api/client.ts` (`useManualCrmSearch`, удалён неиспользуемый `useCrmClientSearch`; legacy GET на backend сохранён), `features/crm-search/CrmSearchForm.tsx` (details/summary, поле, «искать», «Очистить поиск»), `features/crm-search/CrmCandidates.tsx` (вынужденно: показ ручной выдачи и её состояний в общей области), `lib/workflow.ts` (`ManualSearchState` и действия), `App.safety.test.tsx`, `test/keyboard-navigation.test.tsx` (остановка Tab на summary), `test/utils.tsx` (POST-маршрут). Backend, OpenAPI, `schema.d.ts`, `SiteLookupStep`, `LinkReviewStep`, `SavedLinksSection`, `index.css`, `lib/workflow.test.ts`, `accessibility.test.tsx`, `App.test.tsx` и зависимости не менялись.

**Проверки (координатор перезапускал лично).** `npx tsc -p tsconfig.app.json --noEmit` — 0; `npm run typecheck` — 0; `npm test` — 8/8 файлов, 151/151 passed, 0 todo; `npm run lint -- src` — 0; `git diff --check` чисто.

**Ревью и разбор findings.** Вердикт READY WITH NOTES. L1 (якобы потерян `text-base` у поля) снят по коду: локальный `Input` уже задаёт `text-base` и `h-11`. L8 (кнопка «искать» со строчной буквы) снят: это ровно текст утверждённого макета/design. Остаются Low/Info: L2/L3 — автоматический пустой список и ручная ошибка/пусто не подсказывают, что есть резервный ручной поиск / «Очистить поиск»; L4 — изменение только пробелов сбрасывает выбор и шлёт лишний POST (сравнивать trim); L5 — микроокно двойной отправки (debounce + Enter) без синхронного ref-флага; L6 — смена SITE стирает текст ручного запроса (продуктовое решение за владельцем); L7 — нет `maxLength` (413 даёт бесполезный совет «повторить»); I1 — «Ищем в Bitrix…» вместо «основная база»; I2 — убрана подсказка про начало слова и ё/е; I3 — избыточный `hidden` на форме внутри `details`. Ни одно не блокирует.

**Остаточные риски.** Debounce проверен fake timers, остальные — реальными таймерами/`findBy`. Реальный браузер, контраст, screen reader и эвристический проход с сотрудниками не проводились. Следующий пакет — 4.6 (ручной поиск по ID и ссылке Bitrix), затем 4.5 (сохранённые связи и экспорт).

## SITE-first — frontend-пакет 28: явное сохранение в React (4.7, закрыт)

Задача 4.7 закрыта по фактическим свидетельствам и независимому read-only ревью GLM 5.4 (повторное узкое ревью — READY). Счётчик — 38/48. SITE-first сценарий теперь доводит пару до сохранения: ready сохраняется одной кнопкой, requires_confirmation требует отметки (комментарий необязателен, 0..1000 Unicode после trim, NUL запрещён), blocked запрещает сохранение. Токен и срок проверяются при получении оценки и перед POST; по TTL и по пяти кодам (`assessment_expired`, `assessment_stale`, `invalid_assessment_token`, `confirmation_required`, `invalid_confirmation`) выполняется автоматическая переоценка той же пары со сбросом отметки/комментария. Двойная отправка, смена пары и загрузка SITE во время POST заблокированы. После 201 — возврат к старту, фокус в поле SITE, зелёное `role="status"` с обоими ID, фоновое обновление списка. Поздние ответы прежней версии относятся к прежней паре (201 — в список, ошибка — отдельный закрываемый alert). Ошибка сохранения сохраняет рабочий контекст.

**Изменённые файлы (9).** `App.tsx` (useCreateLink, TTL-таймер, гарды, уведомления, фокус), `lib/workflow.ts` (`assessmentExpiry` вместо `confirmationExpiry`, `saveRequest`/`prepareSaveRequest`, `confirmationReasonError`, `reviewSnapshot`, `assessment-finished` с `now`, `link-saved`/`link-save-failed`), `api/errors.ts` (сообщения сохранения, `noticeForReassessment`), `features/link-review/LinkReviewStep.tsx` (кнопка сохранения, форма подтверждения, пояснения), `features/site-lookup/SiteLookupStep.tsx` (необязательный `disabled`), `lib/workflow.test.ts`, `App.safety.test.tsx`, `test/accessibility.test.tsx`, `test/utils.tsx` (token/expires_at в фикстурах). Backend, OpenAPI, `schema.d.ts`, `CrmCandidates`, `index.css`, `SavedLinksSection`, `keyboard-navigation.test.tsx`, `App.test.tsx` и зависимости не менялись.

**Проверки (координатор перезапускал лично).** `npx tsc -p tsconfig.app.json --noEmit` — 0; `npm run typecheck` — 0; `npm test` — 8/8 файлов, 140 passed, 6 todo (все — ручной поиск 4.3); `npm run lint -- src` — 0; `git diff --check` чисто.

**Ревью и разбор findings.** Первый проход — READY WITH NOTES. Два Medium подтверждены по коду и исправлены: (1) недоступная кнопка «Сохранить связь» объясняет причину через `aria-describedby` («Отметьте совпадение…» / «Эта пара уже сохранена…»), для уже сохранённой пары заголовок заменён на «Связь уже сохранена»; (2) во время POST поле «Номер записи на сайте» и кнопка «загрузить запись» получают `disabled`, в статусе SITE видно «Сохраняем связь…». Повторное узкое ревью — READY. Low/Info не блокируют.

**Отложено (Low/Info).** Для уже сохранённой пары при сбое оценки статус «Связь уже сохранена» не виден (заголовок внутри `status !== 'failed'`; форма при `failed` скрыта) — сотрудник может повторять проверку, хотя связь есть. `assessment_token_required` не входит в перечень кодов переоценки (локально недостижимо). Лимит причины считается по code points (совпадает с backend). `aria-describedby` указывает на пустой элемент, когда подсказки нет (не нарушение). При `blocked` + уже сохранённая пара возможны два разных блока статуса (не подтверждено).

**Остаточные риски.** Тесты поздних ответов имитируют новую версию на границе reducer (UI во время POST блокирует действия), сетевой ответ и отображение реальные. Реальный браузерный прогон, контраст (jsdom без canvas), screen reader и эвристический проход с сотрудниками не проводились. Следующий пакет — 4.3 (ручной поиск CRM).

## SITE-first — frontend-пакет 27: отображение оценки пары (4.4, закрыт)

Задача 4.4 закрыта по фактическим свидетельствам и независимому read-only ревью GLM 5.4 (повторное узкое ревью — READY). Счётчик — 37/48. После выбора CRM-кандидата при загруженной записи SITE автоматически выполняется `POST /api/v1/link-assessments` (один запрос на версию пары), показываются снимок обеих карточек, зелёные совпадения, янтарные различия, локализованные объяснения обоих CRM-кодов (`crm_title_uf_conflict`, `crm_title_uf_role_uncertain`), отдельный блок блокировки и повтор проверки при сбое. Явное сохранение, токен, отметка и комментарий остаются в 4.7.

**Ключевой исправленный дефект-предпосылка.** `currentSiteRecord()` читал несуществующее `site.record`, из-за чего после 4.1/4.2 `isPairCurrent()` всегда был false и автопроверка не запускалась. Теперь запись берётся из `site.result.site_client` при `status==='loaded'`, совпадении `requestedId` с введённым номером и проверке `siteRecordMatches` (BigInt); legacy `record` оставлен fallback.

**Изменённые файлы (8, только scope).** `App.tsx` (эффект автопроверки с защитой по version, снимок карточек, повтор), `lib/workflow.ts` (`currentSiteRecord`, `SiteRecord.fullName`), `features/link-review/LinkReviewStep.tsx` (переписан: заголовки/статусы/списки/блокировка/ошибка/ссылка, фокус при повторе), `lib/workflow.test.ts`, `App.safety.test.tsx`, `test/accessibility.test.tsx`, `App.test.tsx` (вынужденно: 4.2-ожидание «оценка не запрашивается»), `test/utils.tsx` (вынужденно: фикстуры/маршрут оценки). Backend, OpenAPI, `schema.d.ts`, `CrmCandidates`, `SiteLookupStep`, `index.css`, `SavedLinksSection`, `keyboard-navigation.test.tsx` и зависимости не менялись.

**Проверки (координатор перезапускал лично).** `npx tsc -p tsconfig.app.json --noEmit` — 0; `npm run typecheck` — 0; `npm test` — 8/8 файлов, 89 passed, 35 todo; `npm run lint -- src` — 0; `git diff --check` чисто; изменены только 8 файлов scope.

**Ревью и разбор findings.** Первый проход — READY WITH NOTES. Подтверждённый Medium M1 (после «Повторить проверку пары» кнопка размонтируется и фокус уходит в `<body>`, WCAG 2.4.3) исправлен: `useEffect` ловит переход `failed → undefined`, переводит фокус на контейнер `role="status"` с `tabIndex={-1}`, первичную проверку не трогает; тест фиксирует цепочку `failed → Enter → фокус на статусе → ready` и ровно два POST той же пары. Повторное узкое ревью — READY. Два «High-кандидата» сняты фактами кода: `retry-assessment` увеличивает `version` (второй POST реально уходит), коды `blockedMessages` совпадают с backend (`application/services/assessment.go`), а `ready` по matcher не содержит `missing`/`mismatch` (любой не-exact/normalized переводит в requires_confirmation), поэтому M2 не воспроизводится.

**Отложено (Low, не блокируют).** L1 — все ошибки оценки дают один текст, `messageForError` не используется (для 404/409 совет «повторить» может не помочь); L2 — при пустом `bitrix_url` в снимке ссылка из выдачи пропадает (нужен `?? candidate?.bitrix_url`); L3 — текст CRM-конфликта не уточняет, что расходятся title и отдельное поле; L4 — у кнопки повтора нет `min-h-11`; L5 — снимок попадает в карточку SITE только при наличии `site.result`. Info: фокус на статусе срабатывает и при смене кандидата из состояния ошибки (безвредно).

**Остаточные риски.** Публиковать промежуточное состояние 4.4 нельзя: заголовки «Связь можно сохранить»/«Требуется подтверждение» показываются без кнопки сохранения и формы подтверждения (появятся в 4.7). Реальный браузерный прогон, контраст (jsdom без canvas), screen reader и эвристический проход с сотрудниками не проводились. Следующий пакет — 4.7 (явное сохранение), затем 4.3/4.6/4.5.

## SITE-first — frontend-пакет 26: кандидаты, выбор и ссылки (4.2, закрыт)

Задача 4.2 закрыта по фактическим свидетельствам и независимому read-only ревью GLM 5.4. Счётчик — 36/48. После загрузки записи SITE справа показывается автоматическая выдача кандидатов CRM: заголовок «Кандидаты из основной базы», счётчик в `role="status"`, карточки в порядке backend без сортировки/фильтрации/дедупликации, ФИО/дата/номер, ссылка «Карточка в Bitrix» (`bitrix_url`, `target="_blank"`, `rel="noopener noreferrer"`, доступное имя с номером и «(новая вкладка)»), кнопка «выбрать», выбор и «Изменить выбор». Ручной поиск, оценка и сохранение остаются в 4.3/4.4/4.7.

**Изменённые файлы (8, только scope).** `App.tsx` (раскладка `site-workspace`, подключение выдачи, `siteInputRef`), `lib/workflow.ts` (сброс выбора при смене номера и повторной загрузке), `features/crm-search/CrmCandidates.tsx` (карточки, ссылки, состояния, фокус), `features/site-lookup/SiteLookupStep.tsx` (вынужденно: подпись «загрузить запись», `inputRef`, перенос статусов выдачи), `index.css` (две колонки ≥900px, независимая прокрутка списка), `App.test.tsx`, `test/keyboard-navigation.test.tsx`, `test/utils.tsx`. Backend, OpenAPI, `schema.d.ts`, зависимости, `SavedLinksSection` и чужие тесты не менялись.

**Проверки (координатор перезапускал лично).** `npx tsc -p tsconfig.app.json --noEmit` — 0; `npx vitest run src/App.test.tsx src/test/keyboard-navigation.test.tsx` — 26/26 PASS; `npm run lint -- src` — 0; `git diff --check` чисто. Полный `npm test` — 67 passed / 52 failed. Разбор падений: `App.safety` 45/47 и `accessibility` 4/5 падают на удалённой в 4.1 подписи «Имя или фамилия клиента» и старом CRM-first сценарии (закрываются в 4.4/4.5); `workflow.test` 3/21 падает на `saveRequest` для `ready` без токена — требование контракта `CreateRequest`, покрывается в 4.7. Нового регресса от 4.2 нет.

**Ревью и разбор findings.** Вердикт — READY WITH NOTES. Подтверждённых Critical/High нет. M1 (в карточке нет организации): по актуальному контракту `CRMClientResponse` содержит только `id/full_name/birthday/bitrix_url`; frontend не придумывает поле. Это следствие утверждённого сокращения DTO (3.1/3.7), а не дефект 4.2; при необходимости вернуть организацию — отдельное изменение OpenAPI/backend. M2 (нельзя доказать, что красный полный набор — только отложенные тесты) — снят: причины падений проверены по логу, все относятся к 4.1/4.4/4.5/4.7. Отложено: L1 — `not_performed` объясняет причину, но пока не предлагает следующий шаг (ручной поиск) — внести явным пунктом в 4.3; L2 — ссылка Bitrix в порядке Tab раньше кнопки «выбрать» (рекомендация: кнопка перед ссылкой); L3 — при повторной загрузке правая колонка пустеет без «Ищем кандидатов…» (добавить в 4.4); L4 — видимость карточки SITE при прокрутке обеспечена расчётом `max-height`, не sticky (проверить в браузере на 768/600px и 200% в 4.5).

**Остаточные риски.** Браузерная проверка ширины, 200% zoom, screen reader и эвристический проход новичка не проводились (не заявлялись). `role="region"` с `tabIndex=0` даёт остановку Tab даже при непрокручиваемом списке; `key={index}` безопасен, пока выдача не переупорядочивается. Следующий пакет — 4.4 (отображение оценки пары).

## SITE-first — frontend-пакет 25: SITE-first каркас (4.1, закрыт)

Задача 4.1 закрыта по фактическим свидетельствам и независимому read-only ревью GLM 5.4. Счётчик — 35/48. Экран переведён на целевой SITE-first каркас: пустой старт, ввод номера записи сайта, явная загрузка и автоматический поиск кандидатов через новый `GET /api/v1/site-clients/{id}/candidates`. Ручной поиск, выбор кандидатов, оценка пары и сохранение остаются в 4.2–4.7.

**Изменённые файлы (8, только scope).** `App.tsx`, `api/client.ts` (тип `SiteCandidateSearch`, хуки `useSiteCandidates`/`useSiteClientLookup` с `networkMode:'always'`, `retry:false`), `api/errors.ts` (русские сообщения SITE/CRM-кодов), `lib/workflow.ts` (состояние поиска, `requestId`, проверка ID через BigInt, fail-closed), `features/site-lookup/SiteLookupStep.tsx` (форма, валидация, карточка SITE, состояния), `features/link-review/LinkReviewStep.tsx` (согласованный compile-fix удалённых `crm_value`/`site_value`), `App.test.tsx`, `test/utils.tsx`. Backend, OpenAPI, `schema.d.ts`, зависимости и чужие тесты не менялись.

**Проверки (координатор перезапускал лично).** `npx tsc -p tsconfig.app.json --noEmit` — 0 ошибок; полный `npm run typecheck` (`tsc -b`) — 0; `npx vitest run src/App.test.tsx` — 22/22 PASS; `npm run lint -- src` — 0; `git diff --check` чисто. Полный `npm test` — 63 passed / 57 failed; все падения только в `App.safety.test.tsx` (45/47), `test/keyboard-navigation.test.tsx` (5/5), `test/accessibility.test.tsx` (4/5), `lib/workflow.test.ts` (3/21) — это тесты, закреплённые за 4.2/4.4/4.7, 4.1 их не трогал. Ожидаемый промежуточный drift, не дефект пакета.

**Ревью и разбор findings.** Вердикт — READY WITH NOTES. Условный High H1 («вечная загрузка» после смены номера в полёте) и M1/M2 (stale-карточка, fallback для чужого номера) сняты проверкой фактического reducer'а: `change-site-id` при изменении trimmed-значения сбрасывает `site` в `{status:'idle'}` (при `loading`/`loaded`), `handleSiteIdChange` обнуляет `pendingRequestId`, а после сброса `state.site.result` очищен — fallback-запрос идёт уже для нового номера. Подтверждённых Critical/High/Medium нет. Отложено: L1 — сообщения 404/503/сети показываются в `role="alert"`, но не входят в `aria-describedby`/`aria-invalid` (закрыть в 4.5 вместе с accessibility-тестами); L3 — `saveRequest` для `ready` теперь требует токен (compile-fix по контракту `CreateRequest`), покрыть тестом в 4.7; L4 — уточнить формулировку `not_performed` («по имени нельзя найти кандидатов автоматически», а не «нет имени»). Мёртвые действия `site-lookup-succeeded/failed` и поле `record` убрать при 4.7.

**Остаточные риски.** Полный UI-набор до 4.7 красный по плану. Реальный браузерный прогон, screen reader, измерение контраста и тестирование с сотрудниками фонда не проводились (не заявлялись). Fallback-карточка SITE при сбое CRM использует `GET /site-clients/{id}`; если и он недоступен, карточки нет, но повтор поиска доступен. Следующий пакет — 4.2 (кандидаты, выбор и ссылки).

## SITE-first — frontend-пакет 24: генерация frontend-типов (4.8, закрыт)

Задача 4.8 закрыта по фактическим свидетельствам (координатор проверил артефакт сам). Счётчик — 34/48. Перегенерирован только `frontend/src/api/schema.d.ts` штатным `npm run api:types` (openapi-typescript 7.13.0) из `backend/openapi/swagger.yaml`. Backend, OpenAPI, frontend-код, тесты, зависимости и OpenSpec-артефакты не менялись.

**Воспроизводимость.** Два прогона подряд дают побайтово идентичный файл: SHA-256 `f92d12bdabb48ddb48f301e58723be1fa50fcde4d3c4899a803619ff78a0d07e` (совпал с независимым эталонным прогоном координатора в `/tmp`). Diff к прежнему файлу: `+340/−19`. `git diff --check` чист; изменён только `schema.d.ts`.

**Состав сгенерированных типов (подтверждено по файлу).** Появились `POST /api/v1/crm-clients/search` (requestBody `oneOf` `ManualSearchByNameRequest | ManualSearchByIDRequest`, 200 = массив `CRMClientResponse`, статусы 400/404/413/499/500/502/503/504) и `GET /api/v1/site-clients/{id}/candidates` (200 = `SiteCandidateSearchResponse`). `CRMClientResponse` = `{id, full_name, birthday: string|null (format: date), bitrix_url}`, `SiteClientResponse` = `{id, full_name, birthday: string|null}`; legacy `clinic`, `short_name`, `last_name`, `first_name`, `patronymic`, `crm_value`, `site_value` в схемах отсутствуют (`last_name/first_name/patronymic` остаются только значениями enum `field`). `AssessmentResponse` содержит `crm_name_conflicts` и nullable `site_client`/`crm_client`; `AssessmentConflictResponse` enum-поля корректны; `CreateRequest.assessment_token` обязателен, `reason?: string|null`. `export.csv` описан как `text/csv` со `string`.

**Ожидаемый временный drift.** `tsc -b` падает ровно на старом коде, который адаптируется в 4.1–4.7: `App.tsx:232-233` (`short_name`/`last_name`), `LinkReviewStep.tsx:231` (`crm_value`/`site_value`), `workflow.ts:257` (нет `assessment_token` в `saveRequest`). Это не дефект 4.8; ошибки закрываются соответствующими frontend-пакетами, backend/OpenAPI ради зелёного typecheck не менялись. Следующий пакет — 4.1 (SITE-first каркас).

## SITE-first — backend-пакет 23: Backend Code Review (3.13, закрыт)

Задача 3.13 закрыта по трём независимым read-only проходам GLM 5.4 (согласовано владельцем). Счётчик — 33/48. Проверялся накопительный diff change `9dda1a4..HEAD` (база = tip upstream). Подтверждённых Critical/High/Medium дефектов в scope не осталось; вердикт каждого прохода — READY WITH NOTES.

**Проход 1 — domain/matcher + application/services.** Проверены `assessTitleUF`/`inferTitleUFRoles`, порядок `CreateLink` (наличие токена → Verify → RuleVersion до чтений → повторное чтение → fingerprint → занятость → Assess → подтверждение → Create), reason 0..1000/NUL, `ExportLinks`, приоритет входящего ctx. Reviewer-замечания разобраны: M1 (обязательное подтверждение для 2-словного title с заполненным UF-отчеством) и L4 (однословный title) соответствуют design («роль установлена только для непустого фрагмента») и являются продуктовой ценой консервативности, а не дефектом кода; M2 (N+1 при экспорте) — прямо предписан design, известный trade-off; L1 (ExportLinks/GetCRMClient обходят `readCRM`) — Low: сохранённые связи канонические, но категория ошибки не нормализована; L3 (лимит 50 без флага усечения) — UI-контракт вне backend. Проверено по коду: `NameSpan.Present()` = `End > Start` (паники нет), `ConfirmedTitleRoles` снимает пересекающиеся роли и требует точного токена.

**Проход 2 — inbound/http + OpenAPI + генератор.** Проверены маршруты, exact-set статусов, `mapError`, CSV (6 колонок, порядок, экранирование, пустые ячейки, ошибки до заголовков, `Flush/Error`), DTO-ключи, ручной decoder, `bitrix_url`, `normalizeNullable`. F1 (мнимый конфликт `binding:"required"` с `assessment_token_required`) — ОПРОВЕРГНУТ по коду: `bindLinkJSON` использует `json.Unmarshal`, а не validator; `TestCreateLinkRejectsMissingTokenBeforeService` фиксирует omitted/null/empty/whitespace → `assessment_token_required`, number → `invalid_body`. F2 (Bitrix URL зашит в inbound) и F6 (CSV BOM/формулы) — Low/вне scope, BOM/инъекция уже в бэклоге и требуют решения владельца. F3 (413 напрямую, не через `respondError`) — Low, существующая конвенция `bindLinkJSON`; F4/F5 (слабее runtime `required`/`oneOf`) — Info, задокументировано в 3.7.

**Проход 3 — outbound + cmd + platform + миграция.** Первый проход дал NOT READY по единственному High-кандидату F1 (расположение `start`/`next`/`total`). Кандидат снят фактами: в `b24gosdk v0.2.0` `start` уходит в JSON-тело (`pager.go` pageParams → `json.Marshal(params)`, `buildURL` без query), а `next`/`total` читаются из корня конверта (`internal/rest/client.go` envelope). Перехватчик `paginationIntegrityTransport` смотрит туда же; production-путь `bitrix24.New` из `cmd/server/main.go` его использует. Пустая страница даёт nil,nil (не 502); non-2xx всегда `*APIError` (F5 снят); `bitrixError.Error()`/логи не содержат cause/SDK body (F7); имена CHECK совпадают с миграцией `20261121180000`, Goose транзакционен (F8). Остался Low-риск R1: поведение реального портала при `next == total` на последней полной странице не проверено (документация молчит); закрывать env-gated проверкой на fake/реальном портале при доступе, при подтверждении — разрешить `next <= total` отдельным согласованием. Целевые пагинационные тесты прогнаны координатором: `go test ./internal/adapters/outbound/crm/bitrix24/ -run 'TestSearchRawPaginationMetadata|...|TestSearchSecondPageFailures' -count=1` → ok.

**Остаточные риски и ограничения.** Production/PostgreSQL/PgBouncer env-gated интеграционные тесты с реальными источниками не запускались. Отдельный риск вне scope change: CSV SITE-адаптер (`site/csv/repo.go parseRow`) не заполняет `SiteClient.FullName`, а `SearchSiteCandidates` и fingerprint используют именно `FullName` → в режиме `direct+csv` автопоиск SITE-first всегда вернёт `not_performed`, а fingerprint SITE-имени пуст. PostgreSQL-адаптер корректен; CSV — локальный демо-режим, изменение адаптера требует отдельного пакета/решения владельца. Нормализация ошибки `client.ErrInvalidCRMID` в `ExportLinks`/`GetCRMClient` — Low-follow-up. Следующий пакет — 4.8 (генерация frontend-типов).

## SITE-first — backend-пакет 22: Backend Verify (3.8, закрыт)

Задача 3.8 «Backend Verify» закрыта по фактическим результатам прогона (координатор выполнил проверки сам; 3.13 Code Review — отдельный следующий gate). Счётчик — 32/48.

Проверки из `backend/`: `go test ./... -count=1` PASS (все пакеты `ok`); `go test -race ./... -count=1` PASS (warning/data race нет); `go vet ./...` 0; `go build ./...` 0; `gofmt -l .` пусто; из корня `git diff --check` чисто; рабочее дерево чистое. Production/PostgreSQL/PgBouncer integration с реальными источниками по-прежнему не запускались (нужны env-флаги), зафиксировано как непроверенное. Следующий пакет — 3.13 (Backend Code Review): владелец согласовал разбиение на 3 независимых read-only прохода — (1) domain/matcher + application/services, (2) inbound/http + OpenAPI + генератор, (3) outbound-адаптеры + cmd + platform + миграция; задания и команды diff — в `docs/HANDOFF.md`.

## SITE-first — backend-пакет 21: OpenAPI parity (3.29, закрыт)

Задача 3.29 закрыта после независимого read-only ревью GLM 5.4 с вердиктом READY WITH NOTES без подтверждённых дефектов. Счётчик — 31/48. Часть 1 закоммичена (`2cd3331`); остаток (M1/L2/L4) — в текущем коммите.

**3.29-fix (устранён системный drift статусов ошибок источников).** Parity-тест ловил drift только там, где был сценарий, поэтому четыре операции возвращали реальные, но не задокументированные статусы. Добавлены `@Failure` (runtime НЕ менялся): `GET /crm-clients` +502/+503, `GET /site-clients/{id}` +503, `POST /link-assessments` +503, `POST /links` +503. Итоговые наборы в spec (exact-set `sameStatuses`): crm-clients `{200,400,499,500,502,503,504}`, site-clients `{200,400,404,499,500,502,503,504}`, link-assessments `{200,400,413,499,500,502,503,504}`, links `{201,400,404,409,413,422,499,500,502,503,504}`. Проверено по `mapError` + достижимым sentinel-ошибкам; коды 502/503 для этих операций уже закреплены в `router_test.go`/`bitrix24_test.go`.

**Schema-level parity (часть 1).** Добавлены helpers `assertJSONMatchesSchema` (`kin-openapi v0.153.0` `Schema.VisitJSON`), `responseSchema` (схема ответа по operation+status+media), `assertEnum`, `assertNoExcludedFields`. Покрыто: `POST /link-assessments` 200 для ready/requires_confirmation/blocked/синтетического конфликта (9 ключей, blocked-инварианты null/[]/непустые reasons, конфликт `first_name`→`crm_title_uf_conflict`, сырое UF не утекает); `GET /site-clients/{id}/candidates` 200 для completed с кандидатами / completed с `[]` / not_performed; `POST /crm-clients/search` 200 для mode=name и mode=id; `GET /links` 200. Enum-сверка фактических значений с enum схем; отсутствие исключённых полей (`clinic, organization, short_name, first_name, last_name, patronymic, crm_value, site_value`) и в JSON, и в свойствах схем. `TestCSVExportMatchesDocumentedSemantics`: заголовок/порядок, экранирование (запятая, кавычки, `\n`), отсутствующая карточка → пустые ячейки, пустой список → только заголовок, ошибка списка/источника → 500 JSON `{code,message}` без CSV-заголовков. `oneOf` ручного поиска валидируется на schema-level; запрет одновременных query+id — только runtime (swag v2 не эмитит `not`/`dependentSchemas`), это зафиксировано в комментарии теста.

**Ревью (GLM 5.4, READY WITH NOTES).** Findings проверены координатором: M1 (нет `VisitJSON` для `200 GET /crm-clients`, `200 GET /site-clients/{id}`, `201 POST /links`) — ПОДТВЕРЖДЁН, остаётся в остатке; L1 (мнимое расхождение описаний 503) — ОПРОВЕРГНУТ (описания в swagger побайтно совпадают с аннотациями; в задание был вложен сжатый diff, что ввело ревьюера в заблуждение); L5 (VisitJSON не валидирует `format: date`) — ОПРОВЕРГНУТ прямым прогоном kin-openapi; L2 (коды ошибок в новых сценариях проверяются только статусом) — частично открыт; L3/L4/L6/L7 — Low.

**Остаток 3.29 (закрыт в этом коммите, только тесты `openapi_parity_test.go`).** M1 — новый `TestSuccessfulResponsesMatchOpenAPISchemas`: `VisitJSON` по `responseSchema` для `200 GET /crm-clients` (непустой массив + отдельно `[]`, точные ключи карточки `id/full_name/birthday/bitrix_url`), `200 GET /site-clients/{id}` (ключи `id/full_name/birthday`), `201 POST /links` (реальный 201 с токеном оценки, ключи `id/crm_id/site_id/created_at`). L2 — в `parityScenario` добавлено поле `wantCode` (нулевое значение деактивирует проверку, остальные сценарии не затронуты); проверка `code` задана четырём source-failure сценариям: `crm_search_failed` (502), `crm_source_unavailable` (503 search), `site_source_unavailable` (503 site), `crm_source_unavailable` (503 links). L4 — два CSV-кейса в `TestCSVExportMatchesDocumentedSemantics`: отсутствует `crm_birthday`; отсутствуют обе даты → соответствующие ячейки пустые, остальные колонки заполнены (ожидания — литералы, не вычислены из `writeLinksCSV`). Production/swagger/генератор не менялись.

**Ревью остатка (GLM 5.4, READY WITH NOTES).** Подтверждённых дефектов нет. Low-1 («VisitJSON не валидирует `format: date`») — ОПРОВЕРГНУТ повторным прямым прогоном `kin-openapi v0.153.0`: `01.01.1990`, `1990-1-1`, `not-a-date` отклоняются, `1990-01-01` проходит. Info-1 (`wantCode` до guard статуса) — косметика диагностики, при регрессии статуса тест всё равно падает через `errCode`; Info-2/Info-3 (расширение M1 на links/assessment и проверка прочих кодов) — вне scope, follow-up-кандидаты.

Проверки (координатор повторил): `go test ./internal/adapters/inbound/http/... -count=1` PASS; `go test ./... -count=1` PASS; `go vet ./...`, `go build ./...` OK; `gofmt -l` пусто; `git diff --check` чисто; целевые `TestSuccessfulResponsesMatchOpenAPISchemas` (4/4) и `TestCSVExportMatchesDocumentedSemantics` (вкл. оба новых кейса) PASS; `TestSpecPathsMatchRouter` PASS. Следующий пакет — 3.8 (Backend Verify).

## SITE-first — backend-пакет 20: шестиколоночный CSV и генерация OpenAPI (3.7)

Задача 3.7 закрыта после независимого read-only ревью GLM 5.4 с вердиктом READY WITH NOTES без подтверждённых дефектов. После пакета `TestSpecPathsMatchRouter` зелёный: единственное ожидаемое падение снято.

CSV: `GET /api/v1/links/export.csv` теперь отдаёт шесть колонок в порядке `site_id,site_full_name,site_birthday,crm_id,crm_full_name,crm_birthday` (имена зафиксированы владельцем, вариант A). Обогащение выполняет `ClientLinkService.ExportLinks` — берёт `linkRepo.List`, для каждой связи читает CRM (`crmRepo.GetByID`) и SITE (`readSite`) по сохранённым ID и возвращает `ExportRow{CRMID, SiteID, *client.CRMClient, *client.SiteClient}`. Форматирование ячеек — в HTTP-слое (`writeLinksCSV`): SITE-имя через `siteClientFullName` (FullName → UnstructuredName → ShortName+LastName; обязательно, т.к. CSV SITE-адаптер не заполняет `FullName`), CRM-имя через `CRMClient.FullName()`, даты `client.Date.String()` (YYYY-MM-DD), отсутствующее имя/дата — пустая ячейка. Достоверное отсутствие карточки (`client.ErrCRMNotFound`/`client.ErrSiteNotFound`) сохраняет строку с пустыми ячейками; прочие ошибки чтения и невалидная дата CRM (`IsValid`) → безопасная JSON-ошибка через `respondError` ДО установки заголовков/статуса CSV (сначала полное обогащение, затем запись; частичный файл не стримится). Пустой список → только строка заголовков. `Content-Type`, `Content-Disposition`, `Cache-Control: no-store` сохранены.

OpenAPI: `go generate ./openapi` (swag v2.0.0-rc6 + `publish_openapi.go`). Добавлены аннотации к `GET /api/v1/site-clients/{id}/candidates` (200 `SiteCandidateSearchResponse`, `search_status` enum completed/not_performed, `search_reason` enum no_searchable_name; ошибки 400/404/499/500/502/503/504) и `POST /api/v1/crm-clients/search` (200 массив `CRMClientResponse`; `oneOf` `ManualSearchByNameRequest`/`ManualSearchByIDRequest` с `additionalProperties` по умолчанию; запрет одновременной передачи query+id описан как runtime 400 invalid_body; ошибки 400/404/413/499/500/502/503/504). AssessmentResponse — ровно 9 ключей; `AssessmentCheckResponse` — только field+code (без crm_value/site_value); `AssessmentConflictResponse` — enum crm_title_uf_conflict/crm_title_uf_role_uncertain; карточки CRM/SITE — id, full_name, обязательный nullable birthday (`format: date`), bitrix_url у CRM; `CreateRequest.assessment_token` в `required`, `reason` необязателен и nullable (`anyOf [$ref|type, null]`), `confirmed` описан. export.csv в spec: 200 = text/csv с описанием шести заголовков и YYYY-MM-DD, ошибки 499/500/502/503/504 = application/json со схемой `handlers.ErrorResponse`; набор статусов совпадает с parity-сценариями (exact-set `sameStatuses`).

`publish_openapi.go` изменён вынужденно: подтверждено прямым прогоном swag v2, что для `$ref`-свойств (`site_client`, `crm_client`) генератор эмитит `{"$ref": ..., "x-nullable": true}` без `type`, и прежняя `normalizeNullable` падала бы с ошибкой. Новая ветка превращает такие свойства в `anyOf: [{$ref}, {type: null}]`; для типизированных полей поведение прежнее. Файл был в списке обязательного чтения пакета и относится к генератору, а не к бизнес-логике.

Проверки (координатор повторил ключевые): `go generate ./openapi` дважды подряд — SHA-256 `swagger.json`/`swagger.yaml` идентичны между прогонами, повторный прогон без diff; `go test ./... -count=1` PASS; `go test ./internal/adapters/inbound/http/ -run '^TestSpecPathsMatchRouter$'` PASS; `go vet ./...`, `go build ./...`, `gofmt -l` (пусто), `git diff --check` — ок. Тесты: `TestCreateListAndExport`/`TestExportEmpty`/`TestSiteIDHTTP` переведены на 6 колонок с обогащением, добавлен `TestExportKeepsLinksWithMissingCards` (отсутствующая CRM/SITE → пустые ячейки), `searchParityScenarios` покрывает статусы обоих маршрутов, `TestNullableResponseSchemas` проверяет birthday(required)+nullable, token/expires_at, reason и `CreateRequest.required`.

Ревью-замечания проверены координатором: F1 (Medium, `binding:"required"` на `assessment_token` будто меняет runtime) — не дефект: `bindLinkJSON` использует `json.Unmarshal`, а не `ShouldBindJSON`, поэтому тег влияет только на swag; `TestCreateLinkRejectsMissingTokenBeforeService` проходит (omitted/null/empty/whitespace → `assessment_token_required`, number → `invalid_body`); F5 (асимметрия валидации даты) — не дефект: `readSite` уже проверяет `Birthday.IsValid() → ErrInvalidSourceData`; F2 (N+1 чтение при экспорте) — прямо предписано design (чтение источников по сохранённым ID), масштаб вне scope 3.7; F3 (CSV-формулы), F4 (BOM для Excel), F6/F7 — Low/Info, меняют содержимое ячеек/формат и требуют согласования владельца, вынесены в бэклог. Production/PostgreSQL интеграционные тесты не запускались. Следующий пакет — 3.29.

## SITE-first — backend-пакет 19: обязательный assessment token end-to-end (3.11 + 3.18 + 3.19 + 3.20 + 3.21 + 3.22)

Задачи 3.11, 3.18, 3.19, 3.20, 3.21, 3.22 закрыты одним вертикальным срезом после независимого read-only ревью GLM 5.4 с вердиктом READY WITH NOTES без подтверждённых дефектов в production-коде.

Сервис: `ClientLinkService.CreateLink` теперь требует непустой `assessment_token` (`ErrAssessmentTokenRequired`) для `ready` и `requires_confirmation`; порядок — trim crmID → наличие токена → `Verify` → сравнение `RuleVersion` с `matcher.RuleVersion` (несовпадение → `ErrAssessmentStale` до чтений) → чтение CRM/SITE → сверка fingerprint (несовпадение → `ErrAssessmentStale`) → занятость ID → `matcher.Assess` → подтверждение → `Create`. Убраны прежние `token != nil`-обходы. Для `requires_confirmation` нужен `confirmed=true`; комментарий 0..1000 Unicode-символов после trim, пустой допустим (создаётся `Confirmation` с пустым `Reason`), NUL и >1000 → `ErrInvalidConfirmation`. Для `ready` `confirmed=true` или непустой reason → `ErrInvalidConfirmation`.

HTTP: `LinkHandler.CreateLink` проверяет непустой `assessment_token` после декодирования и проверки ID, до вызова сервиса; нестроковое значение → `invalid_body` при декодировании. `mapError` получил ветку `ErrAssessmentTokenRequired` → 400 `assessment_token_required`; тексты `confirmation_required` и `invalid_confirmation` приведены к новым правилам (комментарий необязателен, 0..1000).

Тесты: закрыты матрицы 3.20 (fingerprint: 7 защищённых полей → stale, Clinic и SITE published → не влияют), 3.21 (CreateLink: токен nil/пустой/пробельный, чужой/повреждённый/просроченный, stale RuleVersion без чтений, stale fingerprint, requires_confirmation без confirmed, пустой/пробельный reason с полным аудитом, 1000 символов целиком, 1001/NUL, занятость, оба `name:crm_title_uf_*` кода как единственная причина) и 3.22 (HTTP: 400 `assessment_token_required` до сервиса при nil service, 400 `invalid_body` для нестрокового, 400 `invalid_assessment_token`, 409 `assessment_expired`, 409 `assessment_stale` по fingerprint и по RuleVersion, 422, 201 для всех вариантов пустого reason, 400 `invalid_confirmation`). Обновлены фикстуры, ставшие противоречивыми: `bitrix24_test` (негатив 400 без чтения/записи, счётчики get 4/8, decisions 1), `router_test` (токены через `/link-assessments`; для 404 подписанный токен пары), `openapi_parity_test` (сценарии сохранения получают токен, источник ломается в `afterAssessment`; набор статусов POST /links не изменился), `site/postgres/read_errors_test` (переход `CreateLink`→`Assess` с сохранением проверки `ErrSiteSourceUnavailable` + `*pgconn.PgError`).

Проверки: `go test ./internal/adapters/outbound/ ./internal/application/services/` 114 passed; `go test ./internal/adapters/inbound/http/` 180 passed, 1 failed (только `TestSpecPathsMatchRouter`); `go test -skip '^TestSpecPathsMatchRouter$' ./...` 1002 passed; `go test ./...` 1002 passed, 1 failed (только `TestSpecPathsMatchRouter`, OpenAPI до 3.7); `go vet`, `go build`, `gofmt -l`, `git diff --check` — ок. Ревью-замечания проверены: F1 (пустой reason / 1000 кириллицы в реальной PostgreSQL) — не дефект, проверено на PostgreSQL 16 (пустой `confirmation_reason` и 1000 рун/2000 байт вставляются, CHECK `char_length(btrim(...)) BETWEEN 0 AND 1000`); F2 (frontend/OpenAPI) — подтверждённый известный drift: `frontend/src/lib/workflow.ts:saveRequest` для `ready` шлёт `{crm_id,site_id}` без токена (даст 400), `swagger.yaml` ещё описывает «для ready достаточно двух ID», `1–1000 символов`, `assessment_token` не в required — закрывается в 3.7 (OpenAPI) и 4.7 (frontend); F3 (blocked) — не дефект: доменный `matcher.Assess` не возвращает `StatusBlocked` (только ready/requires_confirmation), в `CreateLink` занятость проверена выше, «blocked→сохранить» недостижимо, покрыто кейсами occupied; F5/F6/F7/F8 — Low/Info (413 для >16 КиБ сохраняется; пробельный токен « <valid> » даёт `invalid_assessment_token`, не регрессия; сокращение `portal.On` обосновано тем, что create без токена не читает CRM). Production/PostgreSQL/PgBouncer интеграционные тесты не запускались. Следующий пакет — 3.7.

## SITE-first — backend-пакет 18: fingerprint SITE FullName и версии assessment (3.10 + 3.17)

Задачи 3.10 и 3.17 закрыты после независимого read-only ревью GLM 5.4 с вердиктом READY WITH NOTES без подтверждённых дефектов.

3.10: в `sourceBytes` добавлено поле `site.full_name` (исходный `SiteClient.FullName` с префиксом длины, без trim и нормализации), между `site.unstructured_name` и `site.birthday`. Прежние поля (CRM id/last_name/first_name/patronymic/unstructured_name/source_full_name/birthday; SITE id/last_name/first_name/unstructured_name/birthday) и маркеры присутствия дат сохранены; clinic и прочие исключённые поля не добавлены. Изменение только пробелов в SITE FullName меняет fingerprint.

3.17: `matcher.RuleVersion` повышен с 2 до 3; `TokenVersion` остался 2, структура `TokenClaims` и формат подписи не менялись. `CreateLink` теперь сравнивает подписанный `RuleVersion` с `matcher.RuleVersion` сразу после `Verify` и до чтения CRM/SITE (несовпадение → `ErrAssessmentStale`); сверка fingerprint — после повторного чтения. Токен в этом пакете остаётся необязательным (обязательность — 3.11). Следствие по design: токены, выпущенные до 3.17 с RuleVersion=2, отклоняются как устаревшие — сотрудник повторяет оценку один раз.

Проверки: новые `TestAssessmentTokenFingerprintIncludesRawSiteFullName` (whitespace_only, different_name — меняются и sourceBytes, и fingerprint) и `TestCreateChecksAssessmentRuleVersionBeforeSourceReads` (previous RuleVersion-1 → `ErrAssessmentStale` без чтений; current → create) PASS; `go test ./internal/adapters/outbound/ ./internal/application/services/ ./internal/domain/matcher/` 151 passed; `go test -skip '^TestSpecPathsMatchRouter$' ./...` 959 passed; `go vet`, `go build`, `gofmt -l`, `git diff --check` — ок. `go test ./...` — единственный fail ожидаемый `TestSpecPathsMatchRouter`. Ревью-замечания проверены: чувствительность к пробелам подтверждена end-to-end — SITE PostgreSQL адаптер `buildSite` присваивает `FullName = title.String` дословно до парсера (3.9); CSV SITE адаптер `FullName` не заполняет, но CSV SITE вне scope 3.9/3.10 и используется только локально с синтетикой (известное ограничение). Остаточных жёстких зависимостей от RuleVersion=2 вне тестов нет; `token_hmac_test.go` использует RuleVersion=2 в claims round-trip кодека независимо от matcher; OpenAPI `rule_version` не содержит. Приоритет Verify над проверкой версии в коде соблюдён (Verify вызывается первым), отдельным тестом не зафиксирован — Low. Production/PostgreSQL/PgBouncer интеграционные тесты не запускались. Следующий пакет — 3.11 (+3.18, 3.19).

## SITE-first — backend-пакет 17: ответ assessment

Задача 3.6 закрыта после независимого read-only ревью GLM 5.4 с вердиктом READY WITH NOTES без подтверждённых дефектов. `POST /api/v1/link-assessments` теперь возвращает ровно девять ключей: `status`, `checks`, `confirmation_required`, `blocked_reasons`, `token`, `expires_at`, `site_client`, `crm_client`, `crm_name_conflicts`. Элементы `checks` и `crm_name_conflicts` содержат ровно `field` и `code`; из `AssessmentCheckResponse` удалены `crm_value`/`site_value`. Добавлен `AssessmentConflictResponse` (`field` ∈ last_name/first_name/patronymic, `code` ∈ crm_title_uf_conflict/crm_title_uf_role_uncertain). `AssessmentResult` несёт прочитанные `CRM`/`Site` — те же записи, что ушли в fingerprint; карточки строятся существующими `newCRMClientResponse`/`newSiteClientResponse` (CRM: id, full_name, birthday, bitrix_url; SITE: id, full_name, birthday; birthday всегда, nullable). При blocked карточки/token/expires_at = null, `checks`/`crm_name_conflicts` = `[]`, причины заполнены. Сигнал `FullNameMismatch` сохранён кодом `last_name: mismatch` без сырых значений. Ошибка построения CRM-карточки (неканонический ID) даёт 502 `invalid_source_client_data` без частичного JSON. Сырые UF, title и исключённые поля в JSON не попадают (структурно — DTO, плюс строковый тест на отсутствие синтетического UF и единственное вхождение фрагмента title в full_name).

Проверки: `go test ./internal/application/services/ -run Assessment` (PASS), `go test ./internal/adapters/inbound/http/ -run 'Assessment|BitrixWorkflow'` (PASS, включая новые `TestAssessmentInvalidCRMCard` и `TestBitrixWorkflowAssessmentNameConflicts` по обоим кодам), `go test -skip '^TestSpecPathsMatchRouter$' ./...` (953 passed), `go vet`, `go build`, `gofmt -l`, `git diff --check` — ок. `go test ./...` — 953 passed, единственный fail ожидаемый `TestSpecPathsMatchRouter`. Ревью-замечания F1/F2/F3/F4/F5 проверены: F1 (пробел blocked-теста) не подтверждён — caller проверяет `Checks==nil`/`len`/`ConfirmationRequired`/точные причины; F2 (`last_name: mismatch` при расхождении только по имени) — унаследованный маппинг, вопрос локализации для 4.x, не контракт 3.6; F3 (502 после выпуска токена) — токен stateless (HMAC), безвредно; F4/F5 — Info. Известный временный drift: `backend/openapi/swagger.{yaml,json}` и сгенерированные TS-типы всё ещё содержат `crm_value`/`site_value` и не содержат новых ключей/карточек — закрывается в 3.7 (`go generate` не запускался). Следующий пакет — 3.10.

## SITE-first — backend-пакет 16: ограничения аудита в OD

Задача 3.15 закрыта после независимого read-only ревью GLM 5.4 с вердиктом READY WITH NOTES без подтверждённых дефектов. Добавлена транзакционная Goose-миграция `backend/migrations/20261207120000_expand_confirmation_codes.sql`. `Up` начинается с `LOCK TABLE client_links IN ACCESS EXCLUSIVE MODE`, пересоздаёт `chk_client_links_confirmation_codes` (6 прежних кодов + `name:crm_title_uf_conflict`, `name:crm_title_uf_role_uncertain`) и `chk_client_links_confirmation_consistency` с нижней границей длины комментария `0` вместо `1`; остальные условия (NOT NULL reason при `manually_confirmed=TRUE`, `assessment_rule_version>0`, `cardinality(codes)>0`) сохранены. `Down` до изменения ограничений проверяет конфликтные строки и при наличии нового кода или подтверждённого комментария нулевой длины выдаёт понятный `RAISE EXCEPTION`, сохраняя строки и оба CHECK; иначе восстанавливает оба прежних ограничения.

Integration-тест `TestPostgresLinkAudit` перестроен под 4-ю миграцию: последовательность up/down сбалансирована (up-to ×2, полный up, down для новой миграции, down для bigint, down-to), удалён прежний негативный UPDATE с `confirmation_reason=' '` (теперь это валидное значение), добавлены именованные сценарии — пустой и пробельный комментарий с полным аудитом (успех), оба новых кода (успех), код без `name:` и неизвестный код (CHECK violation), отдельные Down-отказы для каждого нового кода и для пустого комментария со старым кодом с проверкой сохранения строки, обоих CHECK и версии миграции, успешный Down после очистки и восстановление прежних CHECK. Прежние проверки (legacy defaults, boundary IDs, audit round-trip, unique, partial insert, concurrency, list order, columns) сохранены.

Найдена и исправлена латентная регрессия вне исходного scope: три production-теста жёстко зашивали число/список миграций и стали бы красными при 3.8 Verify (сейчас они `skip` без env). `production_integration_test.go` — счётчик применённых миграций 3→4 (два места); `cmd/server/production_test.go` — список версий дополнен `20261207120000`. Значения подтверждены локальным `goose up` (4 применённые миграции, версии `{0,20261109141005,20261121180000,20261122120000,20261207120000}`).

Проверки на одноразовой PostgreSQL 16.15 (`CLIENT_MATCHER_TEST_DSN`): `TestPostgresLinkAudit` PASS (10 подтестов); прямые INSERT подтвердили границы длины (0 и 1000 — успех, 1001 — violation), оба новых кода (успех), Down-защиту с сохранением строк/версии/CHECK и восстановление старых CHECK; `go test ./... -skip '^TestSpecPathsMatchRouter$'` — 949 passed; `go vet`, `go build`, `gofmt -l`, `git diff --check` — ок. Production integration-тесты (env-gated) не запускались: нет SITE 10.23/OD 16.15 loopback. Low-гипотеза ревью о nullable `manually_confirmed` проверена — колонка `NOT NULL` в DDL и живой БД, предусловие Down корректно. Info-замечания (избыточный `LOCK TABLE` при `ALTER`, отсутствие теста блокировки конкурентных вставок, Down-отказ только для `''` без варианта из пробелов, комбинация «новый код + пустой reason») необязательны. Следующий пакет — 3.6.

## SITE-first — backend-пакет 15: оценка конфликта title и UF

Задача 3.5 закрыта после независимого read-only ревью GLM 5.4: первый проход дал NOT READY (два блокера), повторное узкое ревью исправлений — READY WITH NOTES без блокирующих findings. В `domain/matcher` добавлен узкий детектор конфликта исходного CRM title (`SourceFullName`) и исходных UF (`LastName`, `FirstName`, `Patronymic`). Он вызывается в начале `matcher.Assess` до очистки рабочей копии при `UnstructuredName` и независимо от совпадения title с SITE. Найденные конфликты сохраняются в `Assessment.CRMNameConflicts` (`Field`+`Code`) для последующей сериализации в 3.6. Добавлены коды `crm_title_uf_conflict` и `crm_title_uf_role_uncertain`; `ConfirmationCodes()` добавляет namespace `name:` и сохраняет сортировку/дедупликацию вместе с прежними кодами. Любой конфликт или неопределённая роль значимого UF даёт `requires_confirmation` независимо от оценок SITE/CRM, включая точное совпадение title и SITE и совпадение через alias.

Ролевая логика: подтверждённые `ConfirmedTitleRoles` span больше не принимаются как «роль установлена» напрямую. Все роли проходят через `inferTitleUFRoles`, который перебирает разбиения, совместимые с подтверждёнными span и доменным форматом `LastName FirstName [Patronymic]` (хвост после подтверждённого отчества допустим). Роль установлена только при единственном общем непустом фрагменте; иначе `role_uncertain`. Перестановка ролей UF (last↔first) больше не даёт `ready` — возвращается `role_uncertain`, что соответствует design («произвольной перестановки недостаточно для назначения роли»). Узкий компаратор `normalizeTitleUF` применяет только NFC, trim, схлопывание Unicode-пробелов, регистронезависимость, ё/е, сведение Unicode-дефисов и эквивалентность дефиса и пробела между компонентами; апостроф, точка, подчёркивание, слеш и прочая пунктуация сохраняются; алиасы, fuzzy, транслитерация и homoglyph эквивалентность не доказывают.

Исправлена регрессия `TestBitrixWorkflow`: фикстура `row()` задавала `first_name="Пётр"` при title «Иванов Иван», что по новым правилам корректно требует подтверждения. UF приведён к «Иван» (одна строка), assertions теста не изменены. `RuleVersion` остался 2 (повышение — в 3.17). HTTP/DTO/сервисы/OpenAPI/миграции/tokens/поиск не менялись.

Проверки: `go test ./internal/domain/matcher/... -count=1` (59 passed), `go test ./internal/adapters/inbound/http/ -run '^TestBitrixWorkflow$'` (pass), `go test ./... -count=1` (949 passed, единственный fail — ожидаемый `TestSpecPathsMatchRouter`, OpenAPI до 3.7), `go vet ./...`, `go build ./...`, `gofmt -l` по 4 файлам, `git diff --check` — ок. Production integration и миграционные тесты не запускались. Гипотеза ревью H1 (возможная паника при заполненном UF отчества и двухсловном title) проверена отдельным probe — паники нет, возвращается `role_uncertain`. Low-замечания N1/N2 (однословный title с совпадающей фамилией даёт `role_uncertain`; UF имени, равное последнему слову title, принимается) необязательны и отнесены в бэклог. Новые коды нарушат DB CHECK `chk_client_links_confirmation_codes` до миграции 3.15 — это запланированная следующая задача. Следующий пакет — 3.15.

## SITE-first — backend-пакет 14: ручной поиск по имени и ID

Задача 3.4 закрыта после независимого read-only ревью GLM 5.4 с вердиктом READY WITH NOTES без блокирующих findings (только Info). Добавлен `POST /api/v1/crm-clients/search`: режим `name` переиспользует `SearchClients` (trim, лимит 50), режим `id` вызывает новый `ClientSearchService.GetCRMClient` → `CRMReader.GetByID` с пост-проверкой `ctx.Err()`. Используется готовый decoder 3.28 (`bindManualSearchJSON`); при ошибке валидации handler делает `return` без `respondError`, поэтому нет двойной записи и источник не читается. Подтверждены 200 (массив, пусто → `[]`, один элемент для id), 404 `crm_client_not_found` только при `client.ErrCRMNotFound`, 503/502 по категориям, 502 `invalid_source_client_data` для невалидного DTO, 499/504 по контексту входящего запроса. Точные ключи CRM DTO, тело ошибки `{code, message}`, `Content-Type: application/json; charset=utf-8`, отсутствие утечек SQL/SDK/ФИО.

Проверки: `go test` по затронутым пакетам (394 passed), `go test ./...` (934 passed, единственный fail — ожидаемый `TestSpecPathsMatchRouter`, теперь перечисляет `/site-clients/{id}/candidates` и `/crm-clients/search`), `-race`, `go vet`, `go build`, `gofmt -l`, `git diff --check` — ок. Production integration не запускался. Info-замечания (switch без default, асимметрия отмены name/id, семантика 404 для name при будущих адаптерах) необязательны; последнее — задокументировать в OpenAPI 3.7. Следующий пакет — 3.5.

## SITE-first — backend-пакет 13: локальный decoder ручного поиска

Задача 3.28 закрыта после независимого read-only ревью GLM 5.4 с вердиктом READY WITH NOTES и без блокирующих findings. Добавлены два новых файла `manual_search_decode.go` и `manual_search_decode_test.go`. Decoder принимает ровно один JSON-объект до 16 КиБ, различает режимы `name` и `id`, требует обязательные строки, запрещает поле другого режима с любым значением (включая `null`), игнорирует неизвестные ключи, отклоняет URL и неканонический ID, возвращает безопасные 400 `invalid_body` и 413 `request_too_large`. Маршрут `POST /api/v1/crm-clients/search` пока не подключён (это 3.4); прочие handlers не изменены.

Проверки: `go test ./internal/adapters/inbound/http/handlers/...` (160 passed), `go test -race` по handlers, `go vet ./...`, `go build ./...`, `gofmt -l` и `git diff --check` прошли. `go test ./...` — 892 passed, единственный fail — ожидаемый `TestSpecPathsMatchRouter` до 3.7/3.29. Low-замечания ревью (зависимость проверки ID от `bitrixChildCardURL`, буквальное сравнение ключей, отдельные непокрытые кейсы) необязательны; Info о необходимости `return` без `respondError` в handler 3.4, дублировании лимита с `bindLinkJSON` и экспорте DTO для parity-проверок учтены к 3.4/3.7/3.29. Следующий пакет — 3.4.

## SITE-first — backend-пакет 12: SITE-first HTTP и регрессия DTO

Задача 3.27 закрыта после независимого read-only ревью GLM 5.4 с вердиктом READY WITH NOTES и без блокирующих findings. Закреплены все десять состояний таблицы design для `GET /api/v1/site-clients/{id}/candidates`: три ответа 200, 404 `site_client_not_found`, 400 `invalid_id`, 503 `site_source_unavailable` и `crm_source_unavailable`, 502 `crm_search_failed`, `crm_source_invalid_response` и `invalid_source_client_data`, включая одинаковый mapping для прямых и `%w`-обёрнутых ошибок. Проверены точные ключи карточек, отсутствие полей источника, `birthday: null`, пустой `candidates: []`, `search_reason` только в `not_performed` и тело ошибки ровно `{code, message}` без частичной выдачи. В `production_test.go` старые поля имени заменены на `full_name` с точными ключами; при обрыве SITE ожидается 503 `site_source_unavailable` вместо прежнего 500, что соответствует `site/postgres/repo.go`, `mapError` и design.

Целевые HTTP-тесты, `go test ./...` (единственный fail — ожидаемый `TestSpecPathsMatchRouter` до 3.7/3.29), `go test -race` по новым тестам, `go vet ./...`, `go build ./...`, `gofmt -l` и `git diff --check` прошли. Production integration-тест пропущен без `CLIENT_MATCHER_DIRECT_INTEGRATION`; фактический обрыв PostgreSQL не проверялся. Low-замечания ревью (устойчивость SITE-фикстуры к смене источника `full_name`, положительный контроль лога в Bitrix-тесте, обход `paginationIntegrityTransport` на HTTP-уровне) необязательны и отнесены к 3.8. Следующий пакет — 3.28.

## SITE-first — backend-пакет 11: HTTP route и DTO

Задача 3.1 закрыта после независимого ревью Sonnet 6.1 с вердиктом READY WITH NOTES и без блокирующих замечаний. SITE-first route и минимальные DTO подтверждены; legacy GET используют те же DTO. Известный разрыв OpenAPI временный: `TestSpecPathsMatchRouter` ожидаемо остаётся красным до обновления OpenAPI в задаче 3.7 и parity-проверки в 3.29.

## SITE-first — backend-пакет 10: helper ссылки Bitrix

Задача 3.2 закрыта после независимого ревью Sonnet 6.1 с вердиктом READY и без блокирующих findings. Подтверждены каноническая проверка положительного CRM ID, корректная граница int64 и точный HTTPS URL процесса 135 с завершающим слешем; ID не позволяет подменить hostname или path. Helper не выполняет сетевых операций.

## SITE-first — backend-пакет 9: SITE-first application use case

Задача 3.26 закрыта после независимого ревью Sonnet 6.1 с вердиктом READY и без блокирующих findings. Подтверждены чтение SITE перед CRM, передача исходного FullName, состояние `not_performed / no_searchable_name`, отсутствие фильтра CRM search по дате рождения, propagation типизированных ошибок и context, а также отсутствие частичной выдачи.

## SITE-first — backend-пакет 7: propagation в application

Задача 3.14 закрыта после независимого focused re-review Sonnet 6.1 с вердиктом READY. Application сохраняет проверку incoming context после `LookupBySourceIDs`; тесты подтверждают приоритет отмены над результатом lookup, отсутствие выпуска token и штатное поведение при активном context. Изменения реализации и тестов прошли отдельную проверку.

Задача 3.25 закрыта после независимого ревью Sonnet 6.1 с вердиктом READY WITH NOTES и без блокирующих findings. HTTP mapping сохраняет категории SITE/CRM для wrapped errors, различает входящий deadline и внутренний CRM timeout, а технический Bitrix NOT_FOUND остаётся 503. Регрессии проверяют безопасные ответы и логи, а также отсутствие ложного not-found и сохранения связи при технической ошибке.

## SITE-first — backend-пакет 6: классификация GetByID

Задача 3.3 закрыта после независимого read-only ревью Sonnet 6.1 с вердиктом READY WITH NOTES и без блокирующих findings. Текущий diff wire-тестов GetByID проверяет один точный crm.item.get, классификацию REST NOT_FOUND, HTTP 404, ACCESS_DENIED, HTTP 5xx и transport failure как ErrCRMSourceUnavailable; malformed JSON и неверную структуру как ErrCRMSourceInvalidResponse; ошибочные поля и несовпадающий ID как ErrInvalidSourceData. Проверены errors.Is/As, причины ошибок и отсутствие утечки секретов; wire-тесты проходят через SDK v0.2.0.

## SITE-first — backend-пакет 5: корректировки 3.24

M1 снят повторным запуском `TestSearchRawPaginationMetadata` и `TestSearchLatePaginationFailureReturnsNil` через настоящий SDK v0.2.0: `errors.Is` сохраняет `errInvalidPagination` и `ErrCRMSourceInvalidResponse`, категория недоступности не появляется, результат при ошибке равен nil. Реализация классификации не менялась.

Контракт Bitrix сверён с официальной статьёй «Особенности списочных методов»: `next` и `total` документированы как integer, хотя SDK допускает также строки. Адаптер теперь принимает числовой `next > 0`, отсутствие/null на последней странице; `total` — неотрицательное целое JSON-число либо отсутствие/null. Числовые строки отклоняются для обоих полей. Тест с курсором 9007199254740993 подтверждает сохранение точности через SDK без float64. Без `next` завершение допускается при `offset + len(items) >= total`, меньшее значение остаётся ошибкой. Проверки продвижения и `next < total` сохранены.

Синтетические сценарии второй страницы подтверждают nil вместо накопленных кандидатов при HTTP 5xx, transport failure и внутреннем timeout SDK с активным входящим context. Входящий deadline и общий бюджет поиска сохраняют собственные категории. Тесты также покрывают точное равенство, уменьшение total, недостающее продолжение и пустые последние страницы с допустимыми/противоречивыми метаданными. Это устраняет ложный отказ при изменении числа записей и сохраняет различие между полной выдачей и сбоем без новых действий сотрудника.

Прошли целевые тесты Bitrix и application services, полный `go test -count=1 ./...` с локальным loopback, `go vet ./...`, `go build ./...`, `git diff --check` и `openspec validate deliver-site-first-matching --strict`. Реальные источники не подключались; внешние интеграции без opt-in не выполнялись. Независимое read-only ревью Sonnet 6.1 завершилось READY WITH NOTES: категории ошибок, контракты `next` и `total`, завершение пагинации, отказ от частичной выдачи и категории deadline/timeout/бюджета подтверждены. Отдельный тест отмены входящего context на второй странице отмечен как необязательное замечание и не блокирует закрытие. Задача 3.24 выполнена.

## SITE-first — backend-пакет 3

Задача 3.23 закрыта после независимого read-only ревью Claude Sonnet 5.5: READY WITH NOTES; изменений кода не потребовалось. Bitrix-адаптер различает недоступность CRM, некорректный ответ и сбой поиска. HTTP 404 и REST NOT_FOUND остаются техническими ошибками, поскольку этих сигналов недостаточно для подтверждения отсутствия карточки. Ошибка следующей страницы завершает поиск без частичной выдачи. Это сохраняет различие между пустым результатом и несостоявшимся поиском для последующего сообщения сотруднику. [Задачи](../openspec/changes/deliver-site-first-matching/tasks.md)

Независимое read-only ревью Claude Sonnet 5.5: READY WITH NOTES; изменений кода 3.23 не потребовалось. Замечания учтены в зависимых 3.14 и 3.25, а проверка сырого `next` выполняется в 3.24.

Для 3.23 прошли целевые тесты адаптера, сервисов и диагностики, полный `go test -count=1 ./...` с локальным loopback, `go vet ./...`, `go build ./...` и строгая валидация OpenSpec. Внешние интеграции отключены. Проверка сырого `next` и метаданных пагинации относится к 3.24.

Реализация 3.24 проверяет форму ответа и исходные метаданные пагинации в HTTP transport SDK до их нормализации. Синтетические wire-тесты проверяют допустимые и повреждённые значения, поздний сбой без частичного списка и закрытие тела при отмене. Это сохраняет полноту выдачи и не требует от сотрудника дополнительных действий. Задача остаётся открытой до независимого read-only ревью.

## SITE-first — backend-пакет 2

Задача 3.16 выполнена в рабочем дереве. SITE-адаптер различает отсутствие записи, технический сбой чтения, некорректную дату и завершение входящего запроса. Причина сбоя остаётся доступной в backend. Эти категории дают последующим задачам основу для точного сообщения сотруднику, когда поиск кандидатов невозможен. [Задачи](../openspec/changes/deliver-site-first-matching/tasks.md)

Целевые тесты, полный `go test -count=1 ./...` с локальным loopback, `go vet ./...` и `go build ./...` прошли. Интеграции PostgreSQL пропущены без подтверждённого disposable DSN. Следующая зависимая задача — 3.23.

## SITE-first — backend-пакет 1

План и HTML-макет опубликованы в обоих remote на ветке `feat/crm-name-search` с HEAD `9dda1a418274bd42bd3478d0223d2ed535f0213b`. В рабочем дереве выполнена задача 3.9. PostgreSQL-адаптер сохраняет исходный `public.children.title` в `SiteClient.FullName` для последующих пакетов поиска и проверки актуальности оценки. Пробелы и все компоненты имени остаются доступны этим сценариям. Прежний разбор имени сохранён. [Задачи](../openspec/changes/deliver-site-first-matching/tasks.md)

На синтетических входах прошли тесты модели и адаптера, общий `go test -count=1 ./...`, `go vet ./...` и `go build ./...`. Интеграционный тест PostgreSQL пропущен без подтверждённой одноразовой БД. Следующая задача по плану — 3.16.

## Frontend — исправление N-4

После начала нового поиска CRM запоздавший отказ сохранить прежнюю пару виден рядом с поиском. Сообщение называет оба номера и предлагает проверить список сохранённых связей. Оно остаётся доступным до закрытия сотрудником или успешного сохранения указанной пары в текущем сеансе страницы. Новая пара проходит собственную проверку и сохраняется по явному действию сотрудника. [Требования к сценарию](../openspec/specs/frontend-app/spec.md)

Локальный Verify на синтетических HTTP-ответах пройден. Успешны 134 frontend-теста, typecheck, lint, build, строгая валидация 13 артефактов OpenSpec и проверка Git diff. Проверены отдельное сообщение об отказе, переоценка и сохранение следующей пары, запоздавший успех и повторный отказ без дубликата. Браузер подтвердил оба номера в дереве доступности, отсутствие горизонтального переполнения при ширине 320, 768 и 1280 пикселей, закрытие с клавиатуры и возврат фокуса к поиску. Прогон со скринридером и независимое ревью исправления остаются открытыми.

## Frontend-пакет 1.2 — исправления по независимому ревью

На базе 0e0d18cb3fd9d98aa2834d0de2ba4dce5896aad6 исправлены замечания H-1, M-1–M-3 и L-1–L-2. При исправлении номера SITE сотрудник сохраняет уже сделанный выбор CRM. После загрузки записи интерфейс повторяет оценку автоматически. Актуальные карточки и новая оценка остаются условиями явного сохранения, а прежнее подтверждение сбрасывается. Ошибка сохранения остаётся видна при повторной оценке той же пары.

Локальный Verify прошёл на синтетических HTTP-ответах. Успешны 131 frontend-тест, lint, typecheck, build, строгая валидация 13 артефактов OpenSpec и проверка Git diff. Объединённый пакет 1/1.1/1.2 готов к независимому повторному ревью. Браузерный и Docker-прогон остаются непроверенными. [Требования к сценарию](../openspec/specs/frontend-app/spec.md)

## Пакет 0.2 — правила предметной области

Зафиксированы согласованные требования к именам SITE и CRM, автоматическому поиску, дате рождения и целевому сценарию SITE-first. Пакет документационный. Этапы и gates разработки определяются действующим планом. [Правила предметной области](../rules/domain.md)

## Пакет 2A — диагностика аномалий Bitrix

Режим `--only bitrix-anomalies` реализован и проверен на синтетическом Bitrix. Он использует loopback-конфигурацию Bitrix без подключения к PostgreSQL. Сводка содержит агрегаты по строкам, вариантам и полям, статусы пагинации, чтения и классификации. Частичная выдача сохраняется при исчерпании бюджета, квоте и ошибках страниц или карточек. [Инструкция запуска](../backend/cmd/integration-diagnostic/README.md#диагностика-аномалий-bitrix)

Локальный Verify включает общий Go-прогон с отключёнными интеграциями PostgreSQL, tagged-тесты с race detector, vet и сборку обычного и диагностического кодов, строгую валидацию OpenSpec и проверку Git diff. HEAD и контрольная сумма frontend diff пакета 1 совпали с исходными. Независимый DeepSeek Code Review завершён с вердиктом `READY WITH NOTES`. Проверка целевого портала и допуск реального запуска остаются открытыми и выполняются владельцем отдельно. [Задачи](../openspec/changes/bitrix-anomaly-diagnostic/tasks.md)

Пакет 2A.1 уточняет по итогам ревью границы COMPLETE, лимит входного файла, бюджеты и учёт уникальных карточек, включая окончательные ошибки чтения. Строгая валидация OpenSpec и проверка размеров синтетических JSON-примеров прошли. [Инструкция запуска](../backend/cmd/integration-diagnostic/README.md#диагностика-аномалий-bitrix)

## Apply direct-postgres-production-connectivity

Apply выполнен на ветке `feat/crm-name-search` от `35c51dc37a99c2ab08e4fb6cafeaed6c46dd8afb` после разрешения владельца. Выполнены 15 задач Apply. [Задачи](../openspec/changes/direct-postgres-production-connectivity/tasks.md)

- SITE подтвердил `server_version_num=100023`, чтение ID, имени и календарной даты с переходом суток, NULL и неизвестный ID. Тот же контракт прошёл через PgBouncer 1.25.1 в transaction pooling с `max_prepared_statements=0`. На синтетической OD 16.15 проверены миграции, права и изоляция `apps` на прямых и замещающих соединениях, включая PgBouncer session pooling.
- Goose v3.27.1 прошёл проверки retry при снятии блокировки, зависшего I/O, отмены и SIGTERM. Процесс с занятой блокировкой завершил запуск за 30,09 с при закрытом HTTP и сохранил журнал. Завершение при заблокированном HTTP-запросе заняло около 10,13 с.
- Compose v2.24.0 и v2.40.3-desktop.1 прошли проверки обязательных параметров и отключения неявного dotenv. Собраны backend и frontend с целями local, production и по умолчанию. Проверены build contexts и production-образы. Локальный Compose прошёл запуск мигратора и чтение обоих CSV через Nginx. Production smoke прошёл в Linux VM Docker Desktop. Подтверждены владельцы loopback-сокетов, отказ соединений через внешний IPv4, чтение SITE, OD и Bitrix и остановка обоих контейнеров с кодом 0. Синтетический откат через SSH на образы из исходного HEAD сохранил журнал Goose и доступ к UI и API чтения.
- Прошли полный Go-прогон, race-прогоны затронутых пакетов и интеграций, vet, build и git diff --check. Сверены последовательность будущего Sync и заголовки требований в design.md.

Подтверждение фактических endpoints и эффективных прав, режимов, ёмкости и reset пулов, времени восстановления сессий, сетевого профиля целевого Ubuntu и пути отката входит в допуск P-1…P-6. [Руководство production](production.md)

### 2.5-1A.2 — production runtime shutdown integration

На 2026-12-01 production-direct использует `runWith` и координатор завершения. Unit-тесты подтверждают порядок обработки сигнала, HTTP drain, принудительное закрытие, независимое завершение SITE и OD, отсечение поздних результатов и возврат ошибки при заблокированном выводе диагностики. Прошли целевой shutdown race-прогон, race-прогон всего `cmd/server`, целевой DB race-прогон, `go test ./...`, `go vet ./...`, `go build ./...` и `git diff --check`.

### 2.5-1A.3 — Final Verify Stage 1A

На Darwin arm64 с Go 1.26.1 завершены интеграционные прогоны с race detector и без него. [Final Verify](/tmp/cm-final-verify-1a3.GPlTHq/results)

- 1A.3a — SIGTERM Delivery harness. Доставка сигнала подтверждена ACK. Race-прогон и замеры без race detector прошли по 10/10.
- 1A.3b — production `runWith` IO. Graceful и forced завершение проверены в составе IO-прогонов по 10/10 с race detector и без него. Graceful-процесс завершился с кодом 0, forced — с кодом 1. После полного drain допустим транспортный обрыв или HTTP 499 `request_canceled`.
- 1A.3c — forced-cleanup coordinator. Подтверждено закрытие HTTP и обоих пулов. OD fixture sessions исчезают до `Rollback`. В зафиксированных прогонах drain занял около 10,001 с, выход forced-процесса — около 10,004–10,014 с.
- 1A.3d — SITE/OD pool independence. В IO-прогонах с удержанием по очереди SITE и OD подтверждено независимое закрытие пулов.
- 1A.3e — отдельный production Binary. Пройдено 10/10 запусков, подтверждены остановка процесса и исчезновение fixture sessions SITE и OD.
- В составе Final Verify прошли `go test ./...`, `go vet ./...`, `go build ./...` и `git diff --check`.

В отдельном сохранённом повторном прогоне forced-сценария прошли IO с race detector и без него, а также проверка допустимости HTTP 499 `request_canceled` после полного drain. [Повторная проверка](/tmp/cm-final-1a3-fix.nOTep2h1/retry/results.txt)

В Final Verify тесты `TestPgBouncerSessionReset` и `TestODLockAfterTCPAbort` отмечены `SKIP`. Скрипт `run.sh` сбрасывал и не выставлял `CLIENT_MATCHER_DIRECT_RESET_INTEGRATION`. Проверки PgBouncer reset (`DISCARD ALL`, пустой, неполный и ошибочный reset), блокировки OD после TCP abort, `go mod verify` и `openspec validate --strict` не входят в подтверждённый набор Final Verify 1A.3. В доступных более ранних артефактах отдельного подтверждения их успешного выполнения нет.

Stage 1A не проверялся на Linux. Отдельная проверка Stage 1A в Compose отсутствует.

### Code Review Stage 1A

Владелец принял независимый Code Review DeepSeek с вердиктом `READY WITH NOTES` и явно разрешил учитывать применённые read-only Bash-команды, которые прежний регламент ограничивал. Повторное ревью не запускалось. Подтверждённых Critical, High и Medium нет. Low-1 и Low-2 устранены в этом документе. Low-3–Low-6 и два Nit остаются необязательными замечаниями. Допуск к публикации сохраняет гейты P-1…P-6.

### Close Stage 1A

Stage 1A закрыт по сохранённым результатам Verify и принятому Code Review. В задаче 2.5 подтверждено завершение работающего production backend по SIGTERM на Darwin arm64. Backend прекращает приём новых запросов, даёт активным запросам до 10 с, затем при исчерпании окна отменяет запросы и принудительно закрывает HTTP и соединения. Подтверждены фактическое завершение очистки, независимое закрытие SITE и OD в пределах 5 с и выход процесса в пределах 15 с от SIGTERM. Это shutdown-часть сценария «Запущенный backend» требования «Ограниченный запуск и штатное завершение». [Задача 2.5](../openspec/changes/direct-postgres-production-connectivity/tasks.md) · [Требование OpenSpec](../openspec/changes/direct-postgres-production-connectivity/specs/production-postgres-connectivity/spec.md)

- 1A.1 — примитивы завершения и их unit-тесты.
- 1A.2 — интеграция завершения в production runtime.
- 1A.3a — доставка SIGTERM и подтверждение ACK.
- 1A.3b — проверка I/O в production `runWith`, включая результат forced-сценария после полного окна завершения HTTP.
- 1A.3c — принудительное завершение с подтверждённым закрытием ресурсов.
- 1A.3d — независимое закрытие пулов SITE и OD.
- 1A.3e — завершение отдельного production-бинарника и исчезновение тестовых сессий SITE и OD.

Stage 1B и пакет 2 остаются открытыми. Sync блокируется на границе Stage 1A. Отдельной дельты shutdown нет, а design задаёт последовательность Sync после Close всего change. Archive отложен до завершения Stage 1B и пакета 2. [Порядок Sync](../openspec/changes/direct-postgres-production-connectivity/design.md#будущий-sync-и-вывод-из-эксплуатации-ssh-capability)

### Дополнительная проверка production-интеграций

- **Bitrix24.** Реальная проверка карточек `136` и `424` подтвердила метаданные, типы и совместимость шести полей, поиск по `title`, `last_name`, `first_name`, `patronymic`, OR-фильтр, `crm.item.get` и календарную дату. Пагинация SDK проверена на двух страницах с `NEXT_VALID` и кодом 0. Выборка содержит 4740 совпадений, её конец за две страницы не достигнут. Production `Repo.Search` получил два HTTP 200 с корректными `next` и `total`. Диагностический лимит в две страницы привёл к ожидаемому `SKIP_TOO_BROAD`. Полный поиск всех 4740 записей не подтверждён.
- **SITE PostgreSQL.** Серверная диагностика `--only site` успешно выполнила реальное production-чтение через `SiteRepo.GetByID`. Данные контрольной записи отсутствуют в диагностическом отчёте и документации. Использована статическая сборка для Linux amd64 из коммита `79ad6fe37a425cafbaecc363c7524bbad395ae0c` с SHA-256 `644e242d6583ba6e6d35de5e2b34b0a8e981c4187c6cab7fdbb2984b80dffd75`.
  - Проверки завершились с результатами `identity=PASS`, `control_lookup=PASS`, `query_exec_mode=PASS`, `schema=PASS`, `schema_usage=PASS` и `required_select=PASS`. Подтверждены идентичность backend `podari/podari` (`db_matches=true`, `role_matches=true`), PostgreSQL 10.23 (`postgres_version_num=100023`) и `QueryExecModeExec`.
  - Аттестация PgBouncer остаётся в статусе `pgbouncer=PENDING_DBA`, поэтому запуск завершился с `overall_status=BLOCKED` и кодом выхода `2`. Три предупреждения `WARN_EXCESS_PRIVILEGES` фиксируют избыточные привилегии, ранее принятые как неблокирующее условие.
- **OD.** На PostgreSQL 16.15 прошла проверка необходимых миграционных предпосылок. На момент проверки таблицы `apps.client_links` и `apps.goose_db_version` отсутствовали. Аттестация внешнего маршрута остаётся `PENDING_DBA`, его режим неизвестен.
- **SITE risk acceptance и Code Review.** Контрольное чтение выполнено с `site_db_logging_risk_accepted=true`, то есть с явным принятием риска при неизвестном состоянии SQL-логирования. Безопасность SQL-логирования остаётся неподтверждённой. По умолчанию флаг имеет значение `false`. Независимый DeepSeek Code Review дал `READY WITH NOTES`, замечаний Critical, High и Medium нет. Три Low приняты как необязательные пробелы тестового покрытия без дополнительного цикла исправлений. Два Info приняты без изменения реализации.

## Stage 4 — Bitrix24 Adapter

План `bitrix24-crm-adapter` получил `READY` после трёх раундов независимого Claude Plan Review и утверждён владельцем. Apply начался от `c6a330aa4f9f5b8dd63bd453470eb75cc57b8dbf` на ветке `feat/crm-name-search`. Реализация и локальный Verify завершены. [Задачи](../openspec/changes/bitrix24-crm-adapter/tasks.md)

- Go 1.26.1. Успешны go test -count=1 ./..., go vet ./..., go build ./..., go mod verify и проверка версии B24GoSDK v0.2.0. Пройдены CSV Stage 0 (200 CRM / 55 Site), локальные Bitrix HTTP/TLS, HTTP parity и сквозные Search, Assess и CreateLink. Интеграционные тесты с отдельными PostgreSQL оставались отключёнными.
- Успешны строгая валидация change и всех 11 элементов OpenSpec, git diff --check и обе проверки Compose config --quiet с синтетическим окружением. SHA-256 HTML-макета совпал с preflight.
- Замеры fake portal и открытые проверки прав, OR, сортировки, collation, next, пустых UF, квот, задержек, NOT_FOUND и ingress описаны в техническом документе. Проверки на реальном Bitrix24, production smoke test и работа с production PostgreSQL отложены до разрешённого доступа. [Адаптер и чеклист](bitrix24-adapter.md)
- После Code Review с вердиктом READY WITH NOTES увеличен локальный бюджет до 20 страниц, сохранены ошибки контекста при сбое декодирования GetByID и защищено сопоставление токенов для серверного фильтра. Повторный Verify прошёл на локальных синтетических данных. Целевые тесты, полный Go-прогон, race-прогон для затронутых и сквозных пакетов, vet, build, mod verify и обе строгие проверки OpenSpec успешны. Тесты с PostgreSQL были отключены.
- Исправление F-1 принято. При нарушении инварианта сопоставления токенов адаптер возвращает `errTokenAlignment` до построения фильтра и вызова Bitrix24. HTTP использует существующий `500 internal_error`. Пустой запрос по-прежнему даёт пустую выдачу. После исправления прошли целевые Go- и HTTP-тесты, `go vet`, `go build ./...`, `git diff --check` и две строгие проверки OpenSpec. Общий Go-прогон прошёл с исключением четырёх интеграционных групп, требующих отдельного окружения. Финальный независимый Code Review дал `READY` без новых подтверждённых дефектов.

Project Close Stage 4 оформлен. Владелец подтвердил выполнение задачи 13.1. Все 30 из 30 задач выполнены. Change остаётся активным в OpenSpec со статусом `complete`. Sync и Archive выполняются отдельно по запросу. Следующий gate — Explore этапа 5 «Поисковый HTTP API». [Задачи](../openspec/changes/bitrix24-crm-adapter/tasks.md) · [Дорожная карта](roadmap.md#этап-5-поисковый-http-api)

## Git

На preflight Stage 2 Propose ветка `feat/crm-name-search` и локальный tracking ref `origin/feat/crm-name-search` совпали на `cab2621fa1f81bbd316f69fbdec02686818a059c` без fetch. Исходное рабочее дерево было чистым.
Дополнительная проверка Stage 0: для site ID `1326` («Азамат Далгатов») на полном синтетическом CRM fixture подтверждено отсутствие кандидатов — `CRMRepo.Search` возвращает `[]`. Сценарий добавлен в `TestStage0FullDataset`. Производственный код не изменялся. Проверки `go test -count=1 -run '^TestStage0FullDataset$' -v ./internal/adapters/outbound/crm/csv`, `go test -count=1 ./...` и `git diff --check` завершились успешно.

На preflight Stage 3 Close ветка `feat/crm-name-search` и локальный tracking ref `origin/feat/crm-name-search` совпали на `3d02baacf7b013bf1652a6e201df1088825b53e7`. Сверка выполнена без fetch. Рабочее дерево и индекс были чистыми, включая проверку untracked-файлов.

## Этапы и фаза

Stage 0 завершён по критериям roadmap после полного dataset Verify и повторного Claude Code Review READY WITH NOTES без Critical/High/Medium. Stage 1: Explore/Propose выполнены, Plan Review пройден. Stage 1 завершён после Apply, Verify и повторного Claude Code Review.
Предыдущие исправления Венгера и csv.ErrQuote закоммичены в HEAD. Прежний интерактивный review дополнен завершённым headless Code Review текущего Stage 0 scope; отчёты сохранены ниже.

Change `reconcile-previous-stage-decisions` закрыт после повторной проверки Low-2.

## Проверенные результаты

- Пользователь подтвердил: testdata/crm.csv (200) и testdata/site.csv (55) — полный расширенный синтетический набор Stage 0.
- Отдельные package fixtures сохраняют все CSV-поля и записи; нормализованы только BOM/переводы строк. Demo не перезаписан.
- Новый TestStage0FullDataset: загружены все 200 CRM/55 Site; каждая CRM-запись находится по исходному полному ФИО; все site-запросы стабильны и ограничены 50; все именованные регрессии roadmap имеют точные ожидаемые ID, включая дубликаты и несовпадающую дату Волкова. Добавлен и подтверждён полноценный no-match сценарий для site ID 1326, «Азамат Далгатов»: `CRMRepo.Search` возвращает `[]`.
- Существующие тесты покрывают NFC/ё/е, алиасы в обе стороны, разделители, короткие запросы, опечатки, назначение токенов 63×63, ошибки CSV, context и лимиты.
- При проверке Stage 1 успешно: go test -count=1 ./..., go test -race -count=1 ./..., go vet ./..., go build ./..., git diff --check.
- Headless smoke test Sonnet 5.5 Medium из Codex: повтор вне sandbox exit 0 и CLAUDE_HEADLESS_OK; первый sandbox-запуск ENOTFOUND. Подробности в agent-infrastructure-verification.md.

## Неподтверждённое и открытые вопросы

- Stage 0 Code Review завершён; отчёт docs/stage0-code-review.md. Low-1 закрыт добавлением и проверкой no-match сценария site ID 1326, «Азамат Далгатов», с фактической выдачей `[]`. Ожидания site→CRM заданы для 14 именованных регрессий из 55 site-запросов; остальные проверены на загрузку, стабильность и лимит. Полный CRM набор проверен на находимость исходных записей и уникальность ID в выдаче.
- Дополнительные заметки в конце roadmap (родители, согласия, карточки, ручное добавление) требуют уточнения и распределения по этапам; не включать автоматически в Stage 1.
- Собственная аутентификация и роли приложения не реализуются по осознанному решению владельца и не являются незавершённой задачей разработки.
- Авторизация во внешней CRM (Bitrix), структура и права её локального индекса пока неизвестны и требуют выяснения при работе над соответствующей интеграцией.
- Production-развёртывание ещё не выполнено. Выбор, настройка и проверка инфраструктурных механизмов защиты относятся исключительно к ответственности команды деплоя, а не разработчика приложения.

## Gate и следующий шаг

Stage 0 gate закрыт. Stage 1 change: openspec/changes/matching-assessment-link-confirmation, proposal/specs/design/tasks созданы, strict validation 6/6. Первый Plan Review выявил четыре Medium; исправлены в планах, финальный review подтвердил отсутствие Critical/High/Medium.
Stage 1 gate закрыт. Выполнены OpenSpec Sync и Archive. Архивированный change находится в `openspec/changes/archive/2026-11-21-matching-assessment-link-confirmation/`. Stage 2 прошёл Explore, Propose и Plan Review.

Stage 3 gate закрыт. Перед Stage 4 необходимо отдельно выполнить `reconcile-previous-stage-decisions` в собственном OpenSpec change.

## Итоговые review gates

Stage 0: docs/stage0-code-review.md — READY WITH NOTES, без Critical/High/Medium. Low-1 закрыт: для site ID 1326 («Азамат Далгатов») добавлен полноценный no-match сценарий, фактическая выдача `CRMRepo.Search` — `[]`. Первые Medium по ожидаемым кандидатам и стабильности полного набора исправлены: таблица 14 site-регрессий, уникальность result IDs, сравнение всех 55 запросов при обратном порядке CRM. Остальные site-запросы проверены на загрузку/лимит/стабильность; ожидания не выдаются за доказанные пары.

Stage 1: docs/stage1-plan-review.md — финальная узкая проверка подтвердила закрытие M1–M4 и MD1, блокирующих Critical/High/Medium нет. Первичные отчёты сохранены отдельно как история. Все процессы review завершились exit 0; stream-json показывает модель claude-sonnet-5-5 и только Read/Grep/Glob. Reviewer не запускал тесты: результаты команд выполнены Codex.

Stage 1 Code Review завершён с вердиктом READY после исправления Medium по версии правил в аудите ready-связей. Затем выполнены Sync и Archive, результат сохранён в архивном каталоге выше. Подробности проверок и ревью приведены в [отчёте Stage 1](stage1-code-review.md). Тесты покрывают приоритет invalid CRM при отсутствующем Site и обе неизвестные роли имени при UnstructuredName. Multi-instance, авторизация и готовность к production остаются вне текущего scope.

## Stage 2 Propose

Change [site-postgresql-adapter](../openspec/changes/archive/2026-11-23-site-postgresql-adapter/proposal.md) содержит proposal, design, три delta specs и tasks. OpenSpec strict validation прошла. Успешный основной Plan Review выполнен Claude Code 2.1.329 с `claude-sonnet-5-5`, effort medium, `--permission-mode plan`, `--tools Read,Grep,Glob`, запретом Bash/PowerShell/Edit/Write/NotebookEdit/Agent, `--strict-mcp-config`, пустым MCP config `{"mcpServers":{}}`, отключёнными hooks через `--settings`, `--permission-prompts none`, `--max-turns 20`, `--output-format stream-json` и `--verbose`. Все параметры явно переданы через argv и не наследовались. Fallback model не использовался. Python wrapper использовал `p.wait(timeout=1190)`, внешний Code Mode execution — `yield_time_ms=1300000`. Wrapper elapsed составил 276.32 секунды, Claude duration — 275605 мс, `exit_code=0`, `is_error=false`, `num_turns=26`, 25 tool calls (Read 23, Glob 2), событие `result` присутствует. Verdict — `READY WITH NOTES`. Первичные findings включали один High и два Medium, исправленные в planning artifacts.

Две диагностические попытки использовали wrapper timeout 595 и 1190 секунд, получили 49 и 57 tool calls и завершились без события `result` и без verdict. В сохранённых журналах API/network errors не зафиксированы. Wrapper остановил процессы по timeout. Широкий scope, вероятно, способствовал чрезмерному исследованию, но конкретная внутренняя причина не доказана.

Успешный follow-up был ограничен `design.md` и `tasks.md`, использовал `--max-turns 4`, `p.wait(timeout=180)` и внешний `yield_time_ms=650000`. Wrapper elapsed составил 75.89 секунды, Claude duration — 75401 мс, `exit_code=0`, `is_error=false`, `num_turns=3`, два Read tool calls и событие `result`. Verdict — `READY WITH NOTES`, Critical/High/Medium отсутствуют. Оставшиеся Low-заметки касались явного сопоставления `infinity`, `-infinity` и дат вне диапазона с `client.ErrInvalidSourceData`, а также default `SITE_SOURCE=csv`. Эти уточнения внесены в текущем корректирующем изменении в `design.md` и `tasks.md`. После изменений strict validation и `git diff --check` повторно прошли. Plan Review gate закрыт. Последующее состояние реализации зафиксировано в разделе Stage 2 Apply / Verify.

- Site ID — `public.children.id` (`bigserial`). Внутренний тип переводится на `int64`, хранилище связей на `BIGINT` новой Goose-миграцией, HTTP сохраняет строки.
- `birthday` преобразуется как `((birthday AT TIME ZONE 'UTC') AT TIME ZONE 'Europe/Moscow')::date`. NULL соответствует `nil`. Некорректная дата возвращает ошибку чтения источника.
- Чтение по ключу без дополнительных фильтров. CSV-демонстрация сохраняется. PostgreSQL сайта получает отдельную конфигурацию и пул. Интеграционные проверки используют временные синтетические БД.

Для следующих этапов согласован debounce CRM-поиска около 300 мс. Внутренние учётные записи и роли приложения исключены из плана. Ограничение доступа к production-развёртыванию с реальными данными обеспечивает ответственная команда деплоя. Публичное развёртывание без соответствующей инфраструктурной защиты небезопасно.


## Stage 2 Apply / Verify

Apply завершён. Коммит `478b2cf720f55f978805a16bb8205d4fd751d7dd` с сообщением `feat: add PostgreSQL site adapter` отправлен в `origin/feat/crm-name-search`. Site ID переведён на `int64` в Go и `BIGINT` в БД связей, HTTP сохранил строковый формат. Введены токены версии 2, PostgreSQL SiteReader, выбор источника CSV или PostgreSQL и отдельный пул сайта. Выполнены все 10 задач из [tasks.md](../openspec/changes/archive/2026-11-23-site-postgresql-adapter/tasks.md).

Verify завершён. По отчёту Codex за Stage 2 прошли `go test -count=1 ./...`, `go test -race -count=1 ./...`, `go vet ./...`, `go build ./...`, `git diff --check` и `openspec validate --all --strict`. На двух отдельных временных PostgreSQL БД с синтетическими данными проверены SiteReader, репозиторий связей и миграция Up/Down, включая отказ на несовместимых данных. Сквозной запуск в режимах CSV и PostgreSQL подтвердил работу проверки состояния сервера, чтения карточки, оценки и сохранения связи. При ошибке выбранного источника сервер завершал запуск без перехода на CSV, открытые пулы закрывались.

Code Review пройден с вердиктом `READY WITH NOTES`. Подтверждённых Critical, High и Medium нет. Claude `claude-sonnet-5-5` с effort medium запущен через документированный Python wrapper с `p.wait(timeout=1190)`, внешним `yield_time_ms=1300000` и `--max-turns 20`. Использованы только `Read,Grep,Glob` и пустой MCP config. Зафиксированы `exit_code=0`, `is_error=false`, событие `result` и 85 вызовов инструментов.

Low-заметки Code Review

1. Канонизация строкового Site ID во frontend относится к Stage 5.
2. Фактический тип `birthday` в схеме сайта нужно подтвердить до подключения реальной БД.
3. Тесты можно дополнить редкими SQLSTATE и отменой запроса во время его выполнения.

Sync завершён для трёх основных спецификаций. Archive завершён. Change находится в [openspec/changes/archive/2026-11-23-site-postgresql-adapter/](../openspec/changes/archive/2026-11-23-site-postgresql-adapter/). Stage 2 завершён.


### Claude Code Review connectivity note

Claude Code в этом окружении использует кастомный провайдер ANTHROPIC_BASE_URL=https://api.wellflow.dev/v1, а не публичный Anthropic endpoint. Ошибка ENOTFOUND возникала при sandbox-запуске subprocess без сетевого доступа. Рабочий способ — запускать документированный Python wrapper через внешний Code Mode execution с сетевым разрешением, сохранять p.wait(timeout=1190) и ждать terminal session через write_stdin каждые 30 секунд до exit_code. Проверка api.wellflow.dev подтвердила DNS и HTTPS доступность без передачи credentials.


## Stage 3 Apply / Verify / Code Review / Close

Apply и Verify change [ssh-tunnel-infrastructure](../openspec/changes/ssh-tunnel-infrastructure/tasks.md) завершены. Выполнены все 12 задач. На preflight перед Apply ветка `feat/crm-name-search` и локальный upstream совпали на `1e316b69b8d47a18ac86e2643b5c4e1228882a83`. Рабочее дерево было чистым, в задачах уже было уточнение о тесте отказа при зашифрованном OD SSH-ключе. Ниже зафиксированы результаты технических проверок Codex при Verify.

- Синтетическая SITE на PostgreSQL 10.23 собрана из официального исходника. Через SSH получен server_version_num=100023. SiteReader подтвердил ID, title, преобразование даты на границе суток и NULL в birthday с доступом SELECT к трём колонкам. Для OD через SSH подтверждена PostgreSQL 16.15 (160015).
- Интеграционные и race-тесты подтвердили независимое восстановление пулов, отклонение позднего CreateResource в PrepareConn, конкурентные и прерванные Goose Up, изоляцию apps от public и освобождение ресурсов при startup и SIGTERM.
- Локальный и production Compose собраны и проверены через frontend Nginx. Production восстановился после последовательных обрывов SITE и OD без перезапуска backend. Оба backend завершились с кодом 0. В production проверены три read-only mount, чтение от app, публикация только frontend и исключение runtime-файлов из обоих build contexts и итоговых образов.
- Прошли go test -count=1 ./..., go test -race -count=1 ./..., отдельные интеграционные прогоны с синтетическими БД, go vet ./..., go build ./..., git diff --check и openspec validate --all --strict (9 из 9). Граф подтвердил Goose v3.27.1, pgx v5.12.0, puddle v2.2.3 и x/crypto v0.50.0.

Независимый Code Review Qwen 4 Max завершён с вердиктом `READY WITH NOTES`. Подтверждённых Critical, High и Medium нет. Reviewer провёл статический анализ без запуска тестов, Docker и миграций.

Low L-1 принят как необязательное улучшение. В `backend/internal/platform/sshtunnel/tunnel.go` реализован лимит `maxForwards = 32`. Отдельного теста с 32 активными пробросами и отказом 33-му пока нет. Отдельный тест half-close в `relay` также оставлен как необязательное улучшение. Reviewer упомянул его без оформления finding.

Stage 3 закрыт по текущим критериям готовности. OpenSpec change имеет статус `complete` и остаётся в списке активных изменений.

## Сверка Stage 0–2 со Stage 3

Explore и Propose завершены в [reconcile-previous-stage-decisions](../openspec/changes/reconcile-previous-stage-decisions/proposal.md). Сверка выявила недостаточную проверку прав на таблицу связей при повторном SSH-запуске и устаревшие инструкции по подключению и миграциям. OpenSpec strict validation прошла для нового change и для всех 10 проверяемых элементов. Git diff check прошёл, включая отдельно проверенные новые артефакты. Выполнено 0 из 8 задач реализации.

Независимый Plan Review Qwen 4 Max дал вердикт `READY WITH NOTES` без Critical и High. По M-1 в задаче 1.1 разделены владелец таблиц и `OD_USER`, уточнены эффективные колоночные права, отрицательные сценарии, положительный контроль под той же ролью и ожидаемое падение теста на исходном коде. По L-1–L-3 уточнены границы SSH-проверки, перечень файлов при Apply и сохранение обеих активных дельт при отдельном будущем Sync.

### Apply

Пользователь разрешил Apply после Plan Review. Перед реализацией `HEAD`, `origin/feat/crm-name-search` и опубликованный SHA ветки совпали на `7b2f82ae3bdbced225f288f2b304a83c9d2b883b`. Индекс и рабочее дерево были чистыми.

- До исправления `TestProductionProcess/OD_readiness/missing_INSERT` упал с `HTTP listened during startup` после подготовки OD отдельной ролью-владельцем.
- После исправления `TestProductionPostgres` и `TestProductionProcess` прошли на синтетических SITE 10.23 и OD 16.15. Проверены четыре отказа до открытия HTTP, включая одноимённую таблицу в `public`, успешный запуск под тем же `OD_USER` с полным набором колоночных прав, освобождение подключений и неизменность связей и журнала Goose.
- `TestLoadSiteSource` прошёл. После ручного Goose Up оба direct-режима вернули HTTP 200 на `/healthz` и `/api/v1/links`. Локальная конфигурация Compose проверена командой `docker compose --env-file .env.example -f docker-compose.yml config`.

Задачи 1.1–1.3 и 2.1–2.3 завершены. Задачи 3.1 и 3.2 ожидают отдельного Verify.

### Verify

На preflight ветка `feat/crm-name-search` и локальный `origin/feat/crm-name-search` совпали с `HEAD` на `7b2f82ae3bdbced225f288f2b304a83c9d2b883b`. Все 11 файлов Apply присутствовали в рабочем дереве. Staged и untracked-файлов не было.

- Из `backend/` прошли `go test -count=1 ./...`, `go test -race -count=1 ./...`, `go vet ./...` и `go build ./...`. Регрессии CSV, Site ID, assessment и сохранения прошли.
- Последовательный прогон `CLIENT_MATCHER_STAGE3_INTEGRATION=1 go test -p 1 -race -count=1 -v -run '^(TestProductionPostgres|TestProductionProcess)$' ./internal/platform/db ./cmd/server` прошёл. Синтетические SITE 10.23 (`100023`) и OD 16.15 (`160015`) подтверждены через локальные порты и через SSH в `TestProductionPostgres`.
- После Goose Up в полностью мигрированной OD подтверждены отказы до открытия HTTP при отсутствии `SELECT`, `INSERT`, `INSERT` на `confirmation_reason` и `apps.client_links` при наличии доступного `public.client_links`. Под той же ограниченной ролью с полным набором колоночных прав сервер открыл HTTP. Тесты подтвердили закрытие туннелей и соединений runtime-роли, неизменность строк связей и журнала Goose.
- После ручного Goose Up `direct + csv` и `direct + postgres` вернули HTTP 200 на `/healthz`, `/api/v1/links` и `/api/v1/site-clients/276`. Оба процесса штатно завершились по SIGTERM. `TestPostgresLinkAudit` и `TestSiteReaderPostgresIntegration` отдельно прошли с race detector на тех же синтетических БД.
- Прошли `openspec validate reconcile-previous-stage-decisions --strict`, `openspec validate --all --strict` (10 из 10), `git diff --check` и `git diff --cached --check`. Изменения в пределах change. Все обязательные проверки Verify выполнены.

Задачи 3.1 и 3.2 завершены, OpenSpec показывает `complete` (8 из 8).

### Code Review и исправление Low-2

Независимый Code Review Qwen 4 Max завершён с вердиктом `READY WITH NOTES` без подтверждённых Critical, High или Medium. Для Low-2 `MigrateOD` возвращает `db.ErrODLinkStorageNotReady`, а `TestProductionProcess` проверяет эту ошибку через `errors.Is`. Внешний текст ошибки сохранён дословно — `OD link storage is not ready`. Low-1 и Low-3 приняты без исправлений.

После исправления прошли `go test -count=1 ./...`, `go vet ./...` и `go build ./...`. `TestProductionPostgres` и `TestProductionProcess` прошли при последовательном запуске с `CLIENT_MATCHER_STAGE3_INTEGRATION=1` и race detector на одноразовых синтетических SITE 10.23 и OD 16.15. `git diff --check` и `git diff --cached --check` прошли.

Следующий gate — короткая независимая read-only проверка Low-2. После её успешного прохождения — Close текущего OpenSpec change.

### Close

Независимый targeted Code Review Qwen по исправлению Low-2 завершён с вердиктом `PASS`. Итог полного независимого Code Review — `READY WITH NOTES`. Low-2 исправлен через `db.ErrODLinkStorageNotReady` и проверку `errors.Is` с сохранением внешнего текста ошибки. Low-1 и Low-3 приняты без исправлений.

`reconcile-previous-stage-decisions` закрыт. Apply и Verify завершены, все 8 из 8 задач OpenSpec выполнены. Обязательные проверки Verify и повторные проверки Codex после исправления Low-2 успешно пройдены. Change остаётся активным в OpenSpec со статусом `complete`. Sync и Archive выполняются отдельно.

Итог независимого Code Review и Project Close приведены в [разделе Stage 4](#stage-4--bitrix24-adapter).
