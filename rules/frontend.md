# Frontend rules — client-matcher

Read and follow `rules/non-technical-ux.md`. Its requirements are mandatory product requirements, not optional polish.
Apply the [product principles](product-principles.md) when designing, implementing or reviewing changes.

## Product scope

Frontend — небольшое русскоязычное SPA для сотрудника фонда. Текущий реализованный сценарий SITE-first:
1. Ввести известный `site_id` и получить запись сайта.
2. Получить автоматических кандидатов CRM или найти вручную по ФИО, ID либо ссылке на карточку Bitrix.
3. Выбрать конкретную карточку ребёнка в CRM.
4. Проверить пару и при необходимости подтвердить расхождения.
5. Явно сохранить связь.
6. Видеть ранее сохранённые связи после перезапуска и скачать CSV со всеми связями.

Это внутренний рабочий инструмент, а не публичный сайт, CRM-клон или полноценная админ-платформа.

## Source of truth: backend API

- OpenAPI contract: `backend/openapi/swagger.yaml` (OpenAPI 3.1).
- Verify it against `backend/internal/adapters/inbound/http/router.go`, handlers, `handlers/dto.go`, `handlers/response.go` before coding.
- Do not invent endpoints, fields, request bodies, statuses, or business rules.
- Do not change Go backend or OpenAPI contract to make frontend implementation easier unless a separately approved OpenSpec change explicitly requires it.
- Generate TypeScript API types from the local OpenAPI file; do not manually duplicate DTO types.
- Backend is authoritative for name/date matching. Do not implement a second matching algorithm in the browser. Show source data side-by-side and display backend validation errors.

## Existing API (verify before implementation)

- `GET /api/v1/crm-clients?q=...` — CRM search; query param `q` is required; returns an array of CRM client DTOs.
- `POST /api/v1/crm-clients/search` — manual search; JSON body `{ mode: "name", query }` or `{ mode: "id", id }`; returns { candidates, search_status, search_reason? }. The candidates field is always an array of CRM client DTOs. A completed search omits search_reason. Name search can return partial with search_reason set to page_budget_exceeded or read_failed. ID search returns completed with one card.
- `GET /api/v1/site-clients/{id}` — loads a site record by known ID.
- `GET /api/v1/site-clients/{id}/candidates` — loads the site record and up to 50 automatic CRM candidates. Returns `site_client`, `candidates` and `search_status` (`completed` | `partial` | `not_performed`). Includes `search_reason` for `partial` (`page_budget_exceeded` | `read_failed`) and `not_performed` (`no_searchable_name` | `query_too_short`).
- `POST /api/v1/link-assessments` — JSON body `{ crm_id, site_id }`; returns status, checks, conflicts, optional token/expiry and minimal site/CRM cards.
- `POST /api/v1/links` — JSON body `{ crm_id, site_id, assessment_token }`, plus `confirmed` and optional `reason` for `requires_confirmation`; creates a link after backend validation.
- `GET /api/v1/links` — returns saved ID pairs, creation timestamps and CRM details. This response contains PII and uses `Cache-Control: no-store`.
- `GET /api/v1/links/export.csv` — downloads a six-column CSV (`site_id, site_full_name, site_birthday, crm_id, crm_full_name, crm_birthday`). Use normal browser download/navigation, not JSON parsing.
- `GET /healthz` — operational endpoint, not a user workflow requirement.

Actual DTO fields are defined by OpenAPI. In the checked-in contract:
- CRM: `id`, `full_name`, `birthday` (nullable), `bitrix_url`.
- Site: `id`, `full_name`, `birthday` (nullable).
- Link: `id`, `crm_id`, `site_id`, `created_at`, mandatory `crm_title` and `crm_birthday` (nullable calendar date `YYYY-MM-DD`). GET and POST 201 `/api/v1/links` use the same fields. `crm_title` comes only from Bitrix `title`, without trim, UF fields or fallback, unlike CSV `crm_full_name`. The local CSV reader does not populate `SourceFullName`; this limitation must not be compensated with an HTTP/frontend fallback.
- Error: `code`, `message`.

## Recommended stack

- React + strict TypeScript + Vite.
- Tailwind CSS v4 + shadcn/ui; use accessible generated primitives rather than building bespoke controls unnecessarily.
- Lucide icons.
- TanStack Query for remote/server state, caching, loading/error states, and invalidating saved links after creation.
- `openapi-typescript` (dev dependency) to generate `src/api/schema.d.ts` from `../backend/openapi/swagger.yaml`.
- `openapi-fetch` for type-safe calls using generated `paths`.
- Vitest + React Testing Library + user-event for component/workflow tests.
- npm is the package manager unless repository evidence gives a reason to use another one.

Avoid: Next.js/SSR, React Router for this one-screen app, Redux, Zustand, Axios, GraphQL, UI component mega-frameworks, extra form-state libraries, and unnecessary runtime validation layers. Add a dependency only when its purpose is clear.

## API integration

- Use same-origin relative API paths beginning with `/api/v1`.
- In Vite dev mode proxy `/api` to `http://localhost:8080`.
- In Docker, frontend Nginx proxies `/api/` to the `backend:8080` Compose service. This avoids CORS and avoids exposing a separate frontend API origin.
- `openapi-fetch` client should use the current origin as base URL. Confirm generated paths and avoid duplicating `/api/v1`.
- Keep API calls in a small central API module; do not scatter raw fetch calls through components.
- Handle all error responses using the actual `{ code, message }` payload. Show understandable Russian feedback; do not swallow errors or display raw stack/SQL details.
- Use query/mutation hooks; after successful link creation keep the background invalidation/refetch of `GET /api/v1/links`. Show the 201 row immediately; prefer server details only for the same link ID. A GET started before 201 must not remove a recent row missing from its response. Set `useLinks` retry to false; explicit «Повторить» retries only the list GET.
- Disable duplicate submissions while a mutation is pending.
- The CSV export should use an ordinary link/button to `/api/v1/links/export.csv`, allowing the browser to download the attachment.

## UX requirements

- The target users are fund staff with mixed and often low computer confidence. Design for a first-time user who should not need training or developer help.
- Follow `rules/non-technical-ux.md` for Russian plain-language copy, guided workflow, visual hierarchy, safe actions, recovery states, accessibility and novice walkthrough.
- Keep one focused screen and a clearly visible path to reviewing both records and explicitly saving the link. Evaluate the order of search and lookup steps against the product principles when proposing workflow changes.
- Show a separate saved-links section with a clear empty state and CSV export.
- The saved-links table shows «ФИО в Bitrix», «Дата рождения в Bitrix», «Номер в Bitrix», «Номер записи на сайте», «Сохранено». Use `crm_title` and format `crm_birthday` as дд.мм.гггг without a timezone shift. Missing, empty or invalid values show «—». Preserve the accessible scroll region, semantic headers and full names without truncation. Distinguish initial loading, successful empty list, initial error and refresh error with retained rows and save confirmation.
- Do not use unexplained technical vocabulary, icon-only controls, dense dashboards, unnecessary tabs, nested navigation or decorative metrics.
- Make the selected CRM record and loaded site record unmistakable. Never auto-select a candidate or save a relationship without explicit action.
- Before save, show the two records and both IDs in a review area. The save button must communicate exactly what it does.
- Preserve user input on errors. Explain errors in plain Russian and suggest a safe next action. Do not show raw status codes, stack traces or server internals.
- Provide visible loading, no-results, empty, error, success and disabled states. After success, confirm the saved pair and refresh the saved list.
- Use clear hierarchy, adequate text size and large controls. Do not rely on colour alone. Target WCAG 2.2 AA and aim for 44×44 CSS px interaction targets where practical.
- Responsive layout is required, but desktop workflow is the primary layout. Support keyboard-only operation and visible focus.
- Do not claim real-user usability testing unless actual representative users participated. Perform and report a novice-style heuristic walkthrough instead.

## Deployment

- Local development: `cd frontend && npm run dev`; Vite proxy targets the backend on `localhost:8080`.
- Demo/compose: add a `frontend` service that builds static assets and serves them with Nginx.
- Nginx serves the SPA and proxies `/api/` to `http://backend:8080` on the Compose network.
- Publish the frontend on a separate configurable host port, default `3000`; preserve the existing backend/Swagger port and service.
- Do not modify backend business logic, routes, database schema, or CSV source paths.
- Do not use a development Vite server as the production/demo container server; serve the built `dist/` directory.

## Tests and verification

- TypeScript must be strict; use `noUncheckedIndexedAccess` where compatible.
- Provide scripts for `typecheck`, `lint`, `test`, `build`, and `api:types`.
- Unit/component tests cover search, candidate selection, site lookup, link creation, backend errors, list refresh and empty states.
- Mock HTTP in UI tests; confirmed synthetic CSV fixtures are allowed under rules/data-safety.md.
- Verify generated API types are reproducible from the committed OpenAPI file.
- Verify frontend Docker build, Compose config, SPA fallback, same-origin API proxy and browser workflows when tools are available.
- Never mark checks successful unless actually run.
