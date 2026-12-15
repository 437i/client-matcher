# Передача координации в новую сессию

> Актуально на 2026-12-14. Каноническое состояние проекта — `docs/PROJECT_STATUS.md` и `docs/roadmap.md`; этот файл — краткая передача для чистой сессии координатора.

## 1. Снимок репозитория

- Корень: `/Users/alexfisher/Desktop/github/client-matcher-public`.
- Ветка: `main`; HEAD — вершина `main`, совпадает с `origin/main` и `organization/main`.
- Рабочее дерево: **чисто** (0 modified, 0 staged, 0 untracked).
- Последние содержательные коммиты:
  - `a12ba05` `feat(search): embedded given-name alias and spelling dictionary`
  - `c5e37dd` `docs(openspec): record given-name search expansion change and status`
  - `b7c1e7d` `docs(openspec): propose weak-selective Bitrix fallback change`
  - последний docs-коммит (синхронизация `improve-bitrix-candidate-retrieval` + эта передача) — `git log -1 --format=%h`. Сверяй инвариант (чистое дерево, `HEAD == origin/main`, ahead/behind `0 0`), а не конкретный hash.

Проверить снимок:

```sh
git status --short --untracked-files=all
git log --oneline --decorate -6
git diff --stat
git diff --check
git rev-list --left-right --count origin/main...HEAD          # ожидается 0	0
git rev-list --left-right --count organization/main...HEAD    # ожидается 0	0
openspec validate --all --strict                              # ожидается 17/17
```

## 2. Что сделано и зафиксировано

### 2.1 `expand-given-name-search` — реализовано, review пройден, запушено

- Коммиты: `a12ba05` (код/тесты/словарь) и `c5e37dd` (OpenSpec-артефакты + `PROJECT_STATUS.md`).
- Доменный поиск распознаёт краткие имена SITE и варианты написания по встроенному словарю (135 официальных имён, 13 групп вариантов) через `go:embed data/*.json`; `searchAliases` = 12 старых групп ∪ star(core) ∪ variants; `matchToken` пропускает `Alias↔Alias` (равенство/префикс/подстрока) до этих проверок. Оценочный словарь `nameAliases`/`GivenNameAliases` не тронут — оценка пары, подтверждение, сохранение, `token_hmac`, HTTP/DTO/OpenAPI, frontend, миграции не менялись.
- Проверки: `go test ./...`, `go vet ./...`, `go build ./...` — 0; `gofmt`/`git diff --check` — чисто; Stage 0 snapshot `983405…` не изменён; «Миша Петров»→«Петров Михаил» = 1820; 6 ложных пар = 0; существующие 12 групп — 0 регрессий; варианты написания = 820; Bitrix-предикаты «Слава»=24, «Алик»=12, «Даня»=12, «Саша»=8 при `maxConditions=128`.
- Code Review GLM 5.4 — READY WITH NOTES; Medium «потеря alias↔variant» опровергнут пробами (reviewer работал без словаря); остаточные пробелы `Саша↔Шура`, `Серёжа↔Сергий` — не регрессии, вне scope.
- Задачи change закрыты 22/23; задача 5.2 (теневой Bitrix fallback) перенесена в отдельный change. Change **не синхронизирован и не архивирован** — отдельное решение владельца.

### 2.2 `improve-bitrix-candidate-retrieval` — delta синхронизирована в основную спеку

- По разрешению владельца delta слита в `openspec/specs/site-first-candidate-search/spec.md`: 3 MODIFIED (Получение SITE и кандидатов одним запросом; Порядок кандидатов с учётом даты рождения; Границы tie-break по дате рождения) + 9 ADDED (избирательный серверный фильтр; область поиска слова; стратегия для одного/нестандартного имени; безопасный откат; условия отката; ошибка после чтения страниц; резерв по пустому результату; безопасная диагностика отката; общий бюджет и дедупликация).
- Change `improve-bitrix-candidate-retrieval` остаётся в `openspec/changes/` (Complete 20/20) и **не архивирован** — архивация отдельным решением владельца.
- `openspec validate --all --strict` — 17/17.

### 2.3 `improve-bitrix-fallback-on-weak-selective` — артефакты готовы, ждёт Apply (Codex)

- **Дефект (проба координатора):** запрос «Миша Петров» → избирательный проход возвращает «Петров Михаилов» (score 1620: фамилия exact 1000 + имя prefix через алиас 620); `ranked` непуст → резерв по `len(ranked)==0` не запускается; целевая «Петроов Михаил» (алиас имени 820 + fuzzy фамилии 300 = 1120) достижима только широким OR по имени и скрыта.
- **Решение (архитектор + владелец):** резерв запускать при отсутствии «сильного» кандидата во всём `ranked`. Сильное сопоставление = **существование** полного взаимно однозначного назначения всех токенов запроса только по exact/alias/гомоглиф; prefix/substring/fuzzy не сильные; проверка по `tokens` (как в `rank`), бинарная матрица через существующий `maxAssignmentScore`; чистая функция в `domain/client`; `MatchNameTokens`/`matchToken`/веса/`rank` не менять. Резерв — один широкий OR по оставшемуся общему бюджету (`maxPages=20`), без отдельного лимита страниц; дедуп first wins; новое безопасное событие `slog.WarnContext` `bitrix24: selective search weak rank reserve` (при пустом rank — прежнее `empty rank reserve`), допустимы безопасные числовые счётчики.
- **Область:** все двухсловные вызовы `CRMReader.Search`, включая ручной поиск (GET и POST по имени). Архитектор выбрал **вариант A** продукта регрессии (сохранить семантику ошибок, не маскировать), владелец его подтвердил: `errPages` → SITE-first `partial` с кандидатами, ручной ошибка; иные ошибки/таймаут → ошибка в обоих сценариях, ранее найденные слабые кандидаты теряются; до change эти запросы давали `completed`/200.
- **Plan Review GLM 5.4 — READY WITH NOTES; findings H-1, H-2, M-1, M-2, L-1…L-4, Info разобраны и внесены в артефакты** (см. `design.md`, `tasks.md`): остаточное вытеснение >50 сильными/бюджет; таблица семантики ошибок; способ вычисления «сильного»; эксплуатационные критерии (доля резерва/`partial`, p95, счётчики); sync как предусловие (выполнено); ручной поиск в main spec; перечень тестов с двухсловными запросами (включая `TestSyntheticSearchProfile` «Белова Мария»).
- **Delta:** `## RENAMED Requirements` (FROM `Резерв по пустому результату ранжирования` TO `Резерв по пустому или слабому результату ранжирования`) + MODIFIED (сохранены оба прежних сценария с обновлённой семантикой, добавлены новые) + ADDED `Безопасная диагностика резерва`. `openspec validate --all --strict` — 17/17.
- **Статус:** production-код fallback-change НЕ реализован. Артефакты закоммичены/запушены. Ждёт подготовки prompt и запуска Codex владельцем.

## 3. Решения владельца (уже приняты)

- Приоритет продукта над правилами; словарь кратких имён подключается полностью.
- Fallback-фикс — отдельным change `improve-bitrix-fallback-on-weak-selective`, не в доменном пакете.
- Синхронизация `improve-bitrix-candidate-retrieval` — разрешена и **выполнена**.
- Продуктовая регрессия (вариант A архитектора) — **подтверждена владельцем**; критерий применяется и к ручному поиску.
- Commit/push — разрешены, выполнять в подходящий момент.
- Codex (GPT-6.2 Sol) запускает владелец вручную; автоматического моста OpenCode → Codex нет.
- Reviewer (`reviewer`/`frontend-reviewer`) — read-only, получает только переданный diff/фрагменты; не читает репозиторий и не запускает команды.
- Sync/archive изменений — отдельные решения владельца (sync `improve-bitrix-candidate-retrieval` выполнен; archive любых change не выполнялся).

## 4. Открытые пункты и ограничения

- **Следующий шаг:** подготовить самодостаточный prompt для Codex на Apply `improve-bitrix-fallback-on-weak-selective` и дождаться запуска владельцем.
- После Apply: проверки координатора (`go test ./...`, `go vet ./...`, `go build ./...`, `gofmt`, `git diff --check`, `openspec validate --all --strict`), независимый Code Review GLM 5.4 по переданному diff и фрагментам, разбор findings, эксплуатационная проверка на реальном Bitrix (только агрегаты, без PII) — условия tasks.
- `expand-given-name-search`: sync/archive не выполнялись (отдельное решение владельца).
- `improve-bitrix-candidate-retrieval`: изменение остаётся в `changes/`, archive не выполнялся (отдельное решение владельца).
- Остаточные риски: редкие краткие формы вне словаря (`Шура`, `Сергий`) — ручной поиск; вытеснение целевой >50 более сильными кандидатами / остаток бюджета при `id ASC` (зафиксировано в design fallback); подтверждённая продуктовая регрессия при неуспехе слабого резерва; реальный Bitrix24/PostgreSQL не прогонялись; предметная выверка содержимого словаря — за владельцем.
- Исходные 5 проблем: №1 (краткие имена) — решено словарём (остаточные редкие формы); №2 и №3 — адресованы избирательным фильтром/окном; №4 (контракт partial для ручного поиска) — частично, отдельный пакет; №5 (форма ручного поиска при ошибке автопоиска) — открыто, frontend-пакет.

## 5. Preflight для новой сессии

1. Прочитать `AGENTS.md`, `docs/PROJECT_STATUS.md`, `docs/roadmap.md`, этот файл.
2. Выполнить команды из §1 (ожидается чистое дерево и ahead/behind `0 0` для обоих remote; `openspec validate --all --strict` — 17/17).
3. Не начинать с изменений кода. Первое действие — подготовить prompt для Codex на Apply `improve-bitrix-fallback-on-weak-selective` по артефактам `openspec/changes/improve-bitrix-fallback-on-weak-selective/` и передать владельцу.
4. Не перезаписывать незакоммиченные изменения; не делать reset/clean/stash/checkout без разрешения владельца. Не читать `.env`, секреты, credentials; CSV проекта и fixtures синтетические и допустимы.

## 6. Готовый prompt для новой сессии координатора

```text
Ты — координатор проекта client-matcher в OpenCode. Работай в /Users/alexfisher/Desktop/github/client-matcher-public.

Сначала прочитай AGENTS.md, docs/PROJECT_STATUS.md, docs/roadmap.md и docs/HANDOFF.md. Выполни preflight: git status --short --untracked-files=all, git log --oneline --decorate -6, git diff --stat, git diff --check, git rev-list --left-right --count origin/main...HEAD и organization/main...HEAD (ожидается 0 0), openspec validate --all --strict (ожидается 17/17). Не перезаписывай незакоммиченные изменения и не делай reset/clean/stash/checkout без разрешения владельца.

Текущее состояние: ветка main, рабочее дерево чистое, HEAD совпадает с origin/main и organization/main.
- improve-bitrix-candidate-retrieval: delta синхронизирована в openspec/specs/site-first-candidate-search (3 MODIFIED + 9 ADDED); change ещё в changes/ и не архивирован.
- expand-given-name-search: реализовано и запушено (a12ba05 код, c5e37dd OpenSpec/статус), Code Review READY WITH NOTES, 22/23 задач, задача 5.2 перенесена в отдельный change; change не синхронизирован/не архивирован.
- improve-bitrix-fallback-on-weak-selective: артефакты (proposal, design, tasks, delta spec) готовы; Plan Review READY WITH NOTES, findings H-1/H-2/M-1/M-2/L-1..L-4 внесены; delta: RENAMED + MODIFIED + ADDED; validate 17/17. Владелец подтвердил sync, вариант A продуктовой регрессии и применение к ручному поиску. Production-код fallback-change ещё НЕ реализован.

Твоя ближайшая задача — не кодить самому, а подготовить самодостаточный prompt для Codex (GPT-6.2 Sol) на Apply change improve-bitrix-fallback-on-weak-selective и передать владельцу; дождаться, пока владелец запустит Codex вручную в новой сессии и принесёт отчёт и git diff.

В prompt для Codex включи: цель пакета; обязательные документы (AGENTS.md, backend/AGENTS.md, rules/product-principles.md, rules/domain.md, rules/go.md, rules/testing.md, артефакты change); точный scope (domain/client/name_search.go — чистая функция сильного сопоставления; bitrix24/search.go — условие резерва и лог; тесты); инварианты (не менять MatchNameTokens/matchToken/веса/rank/порт/HTTP/OpenAPI/frontend/matcher/token_hmac; резерв один раз по общему бюджету; сильное = existing full assignment only exact/alias/гомоглиф по tokens, через maxAssignmentScore; prefix/substring/fuzzy не сильные; при пустом rank — прежнее сообщение, слабое — новое `bitrix24: selective search weak rank reserve`); граничные случаи и обязательные тесты (включая регрессию SITE-first и ручного GET/POST, тесты критерия, бюджет/partial, ошибки до/после страниц, отмену/дедлайн, wideDone, TestSyntheticSearchProfile «Белова Мария», обновление ожиданий существующих тестов); критерии приёмки; команды проверок; условия остановки; формат отчёта.

После отчёта Codex: сверь фактический diff и результаты проверок (go test/vet/build, gofmt, git diff --check, openspec validate, Stage 0), организуй независимое Code Review GLM 5.4 по переданному diff и фрагментам контекста (reviewer ничего не читает сам), разбери findings; при подтверждённых дефектах — минимальный fix и узкое повторное ревью. Commit/push — по разрешению владельца в подходящий момент. Sync/archive change — только по отдельному решению владельца.

Помни: автоматического моста OpenCode → Codex нет; не заявляй, что запускал Codex. Отвечай по-русски, компактно и доказательно: что проверено фактически, что не проверено, какие gates открыты, какой следующий шаг.
```

## 7. Обязательный фрагмент для независимого ревью

> Применяй обязательные продуктовые принципы client-matcher из rules/product-principles.md. Оцени влияние решения на время от ввода ID SITE до правильной сохранённой связи и на риск ошибочного связывания. Проверь, что система берёт на себя надёжно автоматизируемую работу, сохраняет потенциально подходящих кандидатов в выдаче и обосновывает каждое новое предупреждение, ограничение, поле и ручное действие. Оцени отдельно полноту поиска, уверенность в паре и допустимость сохранения. Окончательный выбор и сохранение выполняет сотрудник. Для каждого конфликта укажи место, конкретный сценарий, влияние и минимальную альтернативу с сопоставимой надёжностью.

## 8. Релевантный фрагмент rules/domain.md

> - **Имя в SITE:** источник `public.children.title`; стандарт — ровно 2 слова `ShortFirstName LastName`; иное число слов — нестандартное имя, сохранять как есть. SQL NULL/пусто/пробелы = «имя отсутствует».
> - **Имя в CRM:** смарт-процесс Bitrix24 «Дети» (`entityTypeId=135`); `title` = `LastName FirstName Patronymic` (отчество необязательно); отдельные поля `last_name/first_name/patronymic`; отсутствие отчества в SITE допустимо; краткая форма SITE может отличаться; существенное противоречие title↔UF должно выявляться и НЕ давать незаметно положительную оценку.
> - **Поиск:** для стандартного имени автоматический поиск; нестандартный формат сам по себе не основание отказа; формировать несколько вариантов, объединять без потери кандидатов, разные CRM ID — отдельные результаты; доп. словам нельзя автоматически назначать роль отчества; ручной поиск — резерв.
> - **Дата рождения:** SITE UTC → календарная дата Europe/Moscow; CRM — календарное значение; несовпадение/отсутствие даты само по себе не скрывает карточку; жёсткий фильтр по дате требует отдельного согласования.
> - **Сценарий SITE-first:** ID SITE → SITE-запись → автоматический поиск CRM → кандидаты → выбор → проверка пары → сохранение. Решение о выборе/сохранении принимает сотрудник; связь не создаётся автоматически. Внутренние коды matcher — технические.
