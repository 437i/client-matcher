# Передача координации в новую сессию

> **УСТАРЕЛО (2026-12-11).** Передача завершена: пакет frontend закоммичен (`2403b95`, `81cd37f`), push выполнен в `origin/main` и `organization/main`. Файл сохранён как шаблон handoff для будущих передач; его факты больше не актуальны.
>
> Что устарело в содержимом ниже: §1 — дерево и HEAD (`4a9f9a7`, 18 modified); §2 — «не закоммичено»; §4 — Low-замечание закрыто в `81cd37f`; §5 — пункты 1–2 (commit/push) выполнены, п.4 (синхронизация спеки) отложен и зафиксирован в `docs/PROJECT_STATUS.md`; §7 — preflight-ожидания по 18 файлам; §8 — стартовый prompt.
>
> Каноническое состояние проекта — `docs/PROJECT_STATUS.md` и `docs/roadmap.md`.

## 1. Снимок репозитория

- Корень: `/Users/alexfisher/Desktop/github/client-matcher-public`.
- Ветка: `main`; HEAD `4a9f9a7`; `origin/main` указывает на тот же коммит.
- `feat/crm-name-search` — `843d388`, на нём же тег `v1.0.0`. `main` на один docs-коммит впереди (`4a9f9a7`).
- Рабочее дерево: **18 modified, 0 staged, 0 untracked**. Это принятый владельцем, но **не закоммиченный** пакет frontend вместе с обновлёнными `docs/PROJECT_STATUS.md` и `docs/HANDOFF.md`. Не перезаписывать, не делать `reset`, `clean`, `checkout` или `stash` без прямого разрешения владельца.
- Compose-стек запущен: `db` healthy, `backend` healthy на `127.0.0.1:8080`, `frontend` на `127.0.0.1:3000`. В этой сессии состав стека и данные не менялись. Не удалять volumes.
- `openspec validate --all --strict`: 14 passed, 0 failed. Есть предсуществующее INFO про `crm-record-source/spec.md` (target spec отсутствует, допустимы только ADDED requirements); к текущему пакету отношения не имеет.

Проверить снимок:

```sh
git status --short --untracked-files=all
git log --oneline --decorate -5
git diff --stat
git diff --check
```

## 2. Что сделано и принято

Владелец принял пакет 2026-12-11. Commit/push **не выполнялись**.

### Layout

- Рабочий контейнер расширен с `max-w-4xl` до `max-w-[1440px]`, добавлены адаптивные отступы.
- При ширине ≥1024 px: `grid-template-columns: minmax(0, 24rem) minmax(0, 1fr)`, gap `2rem`. Ниже 1024 px — одна колонка.
- `SiteLookupStep` объединяет форму SITE ID и карточку «База сайта» в одну панель «Запись сайта». Отдельной второй карточки больше нет.
- `CrmCandidates` показывает кандидатов плотными строками в одном списке с разделителями; список прокручивается независимо, высота `max(24rem, calc(100dvh - 13rem))`, `scrollbar-gutter: stable`, `overscroll-behavior: contain`.
- `LinkReviewStep` перенесён внутрь правой колонки сразу под `CrmCandidates`: после выбора проверка пары и сохранение находятся рядом с выбранной карточкой CRM.
- `SavedLinksSection` остаётся широкой секцией ниже рабочей области.

### Терминология

Пользовательские тексты «клиент» заменены на «ребёнок/дети»:

- заголовок и `<title>` — «Связать ребёнка с записью на сайте»;
- «Найденные дети» — доступное имя списка;
- сообщения об ошибках, блокировках и успешном сохранении;
- подпись таблицы сохранённых связей;
- подсказка у поля SITE ID.

Backend, `backend/openapi/swagger.yaml`, `frontend/src/api/schema.d.ts` и зависимости **не менялись**. В generated `schema.d.ts` и комментариях про HTTP-клиент слово «клиент» остаётся техническим и не является пользовательским текстом.

### Изменённые файлы (18)

- `docs/PROJECT_STATUS.md` — запись о пакете, проверках и остаточных рисках.
- `docs/HANDOFF.md` — этот handoff.
- `frontend/index.html`
- `frontend/src/App.tsx`
- `frontend/src/index.css`
- `frontend/src/api/errors.ts`
- `frontend/src/features/site-lookup/SiteLookupStep.tsx`
- `frontend/src/features/crm-search/CrmCandidates.tsx`
- `frontend/src/features/crm-search/CrmSearchForm.tsx`
- `frontend/src/features/link-review/LinkReviewStep.tsx`
- `frontend/src/features/saved-links/SavedLinksSection.tsx`
- `frontend/src/lib/workflow.ts`
- `frontend/src/App.test.tsx`
- `frontend/src/App.safety.test.tsx`
- `frontend/src/api/errors.test.ts`
- `frontend/src/lib/workflow.test.ts`
- `frontend/src/test/accessibility.test.tsx`
- `frontend/src/test/keyboard-navigation.test.tsx`

## 3. Фактические проверки

Выполнены на текущем коде; после них изменялись только `docs/PROJECT_STATUS.md` и этот handoff, то есть frontend-код не менялся.

| Команда | Результат |
|---|---|
| `cd frontend && npm run typecheck` | успешно |
| `cd frontend && npm run lint` | успешно |
| `cd frontend && npm test` | 8 файлов, 227/227 passed |
| `cd frontend && npm run build` | успешно, `dist` собран |
| `git diff --check` | чисто |
| `openspec validate --all --strict` | 14 passed, 0 failed |

Визуальные замеры в Chromium на синтетических ответах API (Playwright, без реального backend):

- **1440×900** — колонки `384 px / 960 px`; 5 кандидатов видны целиком; при 24 кандидатах список имеет видимую высоту 690 px и `scrollHeight` 2519 px; `scrollWidth = clientWidth = 1440`.
- **1024×768** — колонки `384 px / 544 px`; 5 кандидатов видны целиком; форма подтверждения имеет ширину 544 px; горизонтального переполнения нет.
- **390×844** — одна колонка 358 px; действия переносятся под данные; переполнения нет.
- **320×720** — одна колонка 288 px; кнопка «выбрать» 44 px; `scrollWidth = clientWidth = 320`.
- Блок проверки находится примерно в 16 px под выбранной карточкой CRM.
- Клавиатура: после выбора фокус на имени ребёнка; после «Изменить выбор» — в списке с видимой обводкой; после сохранения — к полю SITE; пустое поле сохраняет фокус и `aria-describedby`.
- Контраст подсказки 6.39:1, ссылки Bitrix 6.70:1 (замер исполнителя).

Не проверялись: реальный backend/Bitrix24, screen reader, другие браузеры, zoom 200–400%, сессии с сотрудниками фонда.

## 4. Независимое review

GLM 5.4 (`reviewer`, read-only по переданному diff): **READY WITH NOTES**. Подтверждённых Critical/High/Medium нет.

- **Low, не блокирует.** В `LinkReviewStep.blockedMessages` рядом с «ребёнок» остались формулировки «запись Bitrix» и «кандидат»:
  - `crm_already_linked`: «Эта запись Bitrix уже связана с другой записью сайта. Выберите другого кандидата.»
  - `site_already_linked`: «Эта запись сайта уже связана с записью Bitrix. Выберите другую запись сайта.»
  Требование «клиент → ребёнок/дети» выполнено. Если владелец хочет единый словарь, минимально заменить на формулировки из `api/errors.ts` и обновить две строки в `App.safety.test.tsx`. Это отдельная необязательная правка.
- **Info.** `overscroll-behavior: contain` не даёт странице прокручиваться, пока курсор находится над списком. Поведение существовало до изменения; при 5 и менее кандидатах не проявляется. Убирать не обязательно.
- **Вне scope.** `openspec/specs/frontend-app/spec.md` и примеры в `rules/non-technical-ux.md` не синхронизированы с новой компоновкой и словарём. Это документация; менять только по отдельному решению владельца.

## 5. Что осталось сделать

1. **Commit.** Владелец должен явно разрешить. Рекомендуемые сообщения:
   - `feat(frontend): rebuild workspace layout and use child terminology` — 16 frontend-файлов;
   - `docs(status): record frontend layout and terminology package` — `docs/PROJECT_STATUS.md` и `docs/HANDOFF.md`.
   Можно одним коммитом, если владелец предпочитает.
2. **Push / merge / tag.** Не выполнять без отдельного решения. Учесть, что текущая работа находится на `main`, а `feat/crm-name-search` и тег `v1.0.0` — на `843d388`. Не делать rebase/merge вслепую.
3. **Необязательный Low-fix** словаря `LinkReviewStep` (см. §4). После правки: `npm test`, `npm run typecheck`, `npm run lint`, `git diff --check`; при желании — узкое повторное review.
4. **Необязательная синхронизация документации:** `openspec/specs/frontend-app/spec.md` (требование «React воспроизводит утверждённый макет» и layout), `rules/non-technical-ux.md` (примеры «Найти клиента» и CRM-first-описание). Только по запросу владельца.
5. **Production:** запуск и read-only smoke по `docs/production.md`; в этой сессии не выполнялись.

## 6. Инварианты и ограничения

- Не перезаписывать незакоммиченные изменения и не делать destructive Git/Docker-операции.
- Не менять backend, OpenAPI, `schema.d.ts` и зависимости в рамках этого пакета.
- Не выполнять commit/push/reset/clean/merge/tag без прямого разрешения владельца.
- Не читать `.env`, секреты, credentials и реальные клиентские данные.
- Codex запускает владелец вручную; автоматического моста OpenCode → Codex CLI нет.
- Независимый reviewer работает только по переданному diff и фрагментам; он не читает репозиторий и не запускает команды.
- Стиль коммитов: `feat(scope): summary`, `docs(scope): summary`.

## 7. Preflight для новой сессии

1. Прочитать `AGENTS.md`, `docs/PROJECT_STATUS.md`, `docs/roadmap.md`, этот файл.
2. Выполнить `git status --short --untracked-files=all`, `git log --oneline -5`, `git diff --stat`, `git diff --check`.
3. Убедиться, что в дереве те же 18 файлов (16 frontend + 2 docs) и нет неожиданных untracked-файлов.
4. Не начинать с изменений кода: сначала решить с владельцем вопрос commit/branch.
5. Для проверки копийного словаря:
   ```sh
   rg -n -i "клиент" frontend/src frontend/index.html -g '!api/schema.d.ts'
   ```
   Допустимые остатки: generated `schema.d.ts`, комментарии про HTTP-клиент в `api/client.ts` и `api/errors.ts`, названия тестов в `errors.test.ts`/`workflow.test.ts`. Это не пользовательский интерфейс.

## 8. Готовый prompt для новой сессии координатора

```text
Ты — координатор проекта client-matcher в OpenCode. Работай в /Users/alexfisher/Desktop/github/client-matcher-public.

Сначала прочитай AGENTS.md, docs/PROJECT_STATUS.md, docs/roadmap.md и docs/HANDOFF.md. Выполни preflight: git status --short --untracked-files=all, git log --oneline -5, git diff --stat, git diff --check. Не перезаписывай незакоммиченные изменения и не делай reset/clean/stash/checkout без разрешения владельца.

Текущее состояние: ветка main, HEAD 4a9f9a7. В рабочем дереве лежит принятый владельцем, но не закоммиченный пакет frontend: перестроен рабочий экран (ширина до 1440 px, сетка 24rem/1fr от 1024 px, объединённая панель «Запись сайта», плотные строки кандидатов, независимая прокрутка, проверка пары под выбранной карточкой CRM) и пользовательские тексты «клиент» заменены на «ребёнок/дети». Backend, OpenAPI, schema.d.ts и зависимости не менялись.

Пакет уже прошёл проверки: npm run typecheck, npm run lint, npm test (227/227), npm run build, git diff --check, openspec validate --all --strict (14/14). Независимое review GLM 5.4 — READY WITH NOTES; подтверждённых Critical/High/Medium нет. Не запускай повторно всё без причины; при изменениях кода запускай затронутые проверки.

Твоя ближайшая задача — не кодить, а помочь владельцу безопасно зафиксировать и перенести пакет:
1. Сверь фактическое дерево с handoff.
2. Предложи один конкретный вариант commit (или два: frontend + docs) и дождись разрешения владельца. Commit/push/merge/tag без явного разрешения не выполняй.
3. Если владелец захочет закрыть Low-замечание review, подготовь минимальный пакет: выровнять формулировки crm_already_linked/site_already_linked в LinkReviewStep.blockedMessages и обновить две строки App.safety.test.tsx; затем проверки и при необходимости узкое review.
4. Синхронизацию openspec/specs/frontend-app/spec.md и rules/non-technical-ux.md не выполняй автоматически — это отдельное решение владельца.
5. Помни: Codex запускается владельцем вручную; автоматического моста OpenCode → Codex нет. Reviewer — read-only и получает только переданный diff и фрагменты.

Отвечай по-русски, компактно и доказательно: что проверено фактически, что не проверено, какие gates открыты, какой следующий шаг.
```

## 9. Обязательный фрагмент для независимого ревью

> Применяй обязательные продуктовые принципы client-matcher из rules/product-principles.md. Оцени влияние решения на время от ввода ID SITE до правильной сохранённой связи и на риск ошибочного связывания. Проверь, что система берёт на себя надёжно автоматизируемую работу, сохраняет потенциально подходящих кандидатов в выдаче и обосновывает каждое новое предупреждение, ограничение, поле и ручное действие. Оцени отдельно полноту поиска, уверенность в паре и допустимость сохранения. Окончательный выбор и сохранение выполняет сотрудник. Для каждого конфликта укажи место, конкретный сценарий, влияние и минимальную альтернативу с сопоставимой надёжностью.

## 10. Релевантный фрагмент rules/domain.md

> - **Имя в SITE:** источник `public.children.title`; стандарт — ровно 2 слова `ShortFirstName LastName`; иное число слов — нестандартное имя, сохранять как есть. SQL NULL/пусто/пробелы = «имя отсутствует».
> - **Имя в CRM:** смарт-процесс Bitrix24 «Дети» (`entityTypeId=135`); `title` = `LastName FirstName Patronymic` (отчество необязательно); отдельные поля `last_name/first_name/patronymic`; отсутствие отчества в SITE допустимо; краткая форма SITE может отличаться; существенное противоречие title↔UF должно выявляться и НЕ давать незаметно положительную оценку.
> - **Поиск:** для стандартного имени автоматический поиск; нестандартный формат сам по себе не основание отказа; формировать несколько вариантов, объединять без потери кандидатов, разные CRM ID — отдельные результаты; доп. словам нельзя автоматически назначать роль отчества; ручной поиск — резерв.
> - **Дата рождения:** SITE UTC → календарная дата Europe/Moscow; CRM — календарное значение; несовпадение/отсутствие даты само по себе не скрывает карточку; жёсткий фильтр по дате требует отдельного согласования.
> - **Сценарий SITE-first:** ID SITE → SITE-запись → автоматический поиск CRM → кандидаты → выбор → проверка пары → сохранение. Решение о выборе/сохранении принимает сотрудник; связь не создаётся автоматически. Внутренние коды matcher — технические.
