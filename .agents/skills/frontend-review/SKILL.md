---
name: frontend-review
description: Independently review client-matcher frontend for correctness, API contract drift, UX, accessibility, security, tests and deployment regressions without modifying files.
compatibility: Codex, Claude Code, OpenCode
---

# Frontend review

Work read-only. Do not create, edit, format, generate or delete files.

Работай в одном из двух режимов, заданных в задании:

- **«по переданному diff»** (используется subagent frontend-reviewer с запретом чтения): весь материал уже есть в задании — готовый `git diff` (включая новые/untracked файлы), фрагменты `AGENTS.md`, `rules/frontend.md`, `rules/non-technical-ux.md`, `frontend/AGENTS.md`, OpenSpec change artifacts, нужные части `backend/openapi/swagger.yaml`, frontend package scripts и результаты проверок. Не запускай `git`, не читай репозиторий, не ищи файлы. Если diff или контекст неполны — не додумывай, укажи это как ограничение анализа.
- **«с доступом к репозиторию»** (только если задание это явно разрешает): начни с `git status --short --untracked-files=all`, staged и unstaged diff; обычного `git diff` недостаточно для новых/untracked файлов. Прочитай перечисленные выше документы.

Далее в обоих режимах проверь:

1. Compare frontend requests and response handling against `backend/openapi/swagger.yaml` and actual backend routes/handlers when necessary.
2. Check all user flows: CRM search, candidate selection, site ID lookup, pair creation, list refresh after success, persistent saved links and CSV export.
3. Check API typing is generated from the committed OpenAPI spec; no hand-maintained duplicate DTOs or invented endpoints.
4. Check error states for 400/404/409/422/499/500/502/504 as present in OpenAPI; user-friendly fallback on network failures.
5. Check duplicate-submit prevention, async loading, query invalidation, empty states and no stale selected candidate/site record after changing inputs.
6. Check usability for staff with low computer confidence: can a first-time user identify the next action, understand the site ID field, distinguish similar CRM candidates, review both records before saving, recover from each error, and find the saved result without training?
7. Check content and visual design: plain Russian, familiar action labels, no unexplained technical jargon, no cluttered dashboard, clear hierarchy, readable text, appropriately large controls, no placeholder-only labels or icon-only primary actions.
8. Check accessibility against WCAG 2.2 AA: semantic labels, keyboard navigation, visible focus, accessible errors/statuses, table semantics, contrast and responsive layouts.
9. Check security: no secrets in VITE_* variables, no tokens or credentials in browser bundle, no direct database access, no protected CSV reads, no raw server internals in UI.
10. Check Vite proxy and Docker Nginx same-origin proxy preserve `/api/v1` exactly and avoid CORS/path duplication. Check SPA fallback and frontend service wiring in Compose.
11. Run safe checks only when the задание явно это разрешает. Never start/stop containers or delete volumes in a read-only audit unless explicitly instructed.

Do not claim actual user testing unless representative staff actually participated; distinguish a heuristic novice walkthrough from user research.

Report only concrete findings, ordered Critical/High/Medium/Low. For each finding include file/line, scenario, impact and minimal correction. Separate confirmed defects from hypotheses. Mention checks actually performed and not performed. End with READY / READY WITH NOTES / NOT READY.
