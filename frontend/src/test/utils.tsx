import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import { StrictMode } from 'react'
import userEvent from '@testing-library/user-event'
import { vi } from 'vitest'

import App from '@/App'
import {
  setFetchImplementation, type Assessment, type CreateLinkRequest, type CrmClient, type Link,
  type ManualSearchRequest, type MatchingCase, type MatchingCaseDetail, type SiteCandidateSearch,
} from '@/api/client'

export type FetchCall = {
  method: string
  url: string
  pathname: string
  body: unknown
}

export type Route = {
  method: string
  path: string
  handler: (call: FetchCall) => Response | Promise<Response>
}

/** Ответ с JSON-телом. */
export function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'content-type': 'application/json' },
  })
}

/**
 * Подмена сетевого слоя: реальные файлы данных не используются, ответы
 * подставляются из теста.
 */
export function installFetchMock(routes: Route[]) {
  const calls: FetchCall[] = []

  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = input instanceof Request ? input : undefined
    const rawUrl =
      typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
    const method = (init?.method ?? request?.method ?? 'GET').toUpperCase()
    const pathname = new URL(rawUrl, 'http://localhost').pathname
    const rawBody = init?.body ?? (request ? await request.clone().text() : undefined)
    const body = typeof rawBody === 'string' && rawBody ? JSON.parse(rawBody) : undefined

    const call = { method, url: rawUrl, pathname, body }
    calls.push(call)

    const route = routes.find((item) => item.method === method && item.path === pathname)
    if (!route) {
      throw new TypeError(`Необработанный запрос: ${method} ${pathname}`)
    }
    return route.handler(call)
  })

  setFetchImplementation(fetchMock)
  return { fetchMock, calls }
}

/** Рендер приложения с отдельным QueryClient: тесты не зависят друг от друга. */
export function renderApp() {
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })

  const view = render(
    <QueryClientProvider client={queryClient}>
      <StrictMode><App /></StrictMode>
    </QueryClientProvider>,
  )
  return { ...view, queryClient }
}

/* ------------------------------------------------------------------ */
/* Общие фикстуры                                                       */
/* ------------------------------------------------------------------ */

export const crmClientA = {
  id: '1352',
  full_name: 'Иванов Иван Бек кызы',
  last_name: 'Иванов',
  first_name: 'Иван',
  birthday: '1982-04-15',
  bitrix_url: 'https://example.test/crm/type/135/details/1352/',
  clinic: 'Наименование Организации',
}

export const crmClientC = {
  id: '1354',
  full_name: 'Королёв Пётр Сергеевич',
  last_name: 'Королёв',
  first_name: 'Пётр',
  birthday: '2001-09-09',
  bitrix_url: '',
  clinic: 'НИИ им. Денисова',
}

export const siteClientB = {
  id: '3586',
  full_name: 'Ваня Иванов',
  short_name: 'Ваня',
  last_name: 'Иванов',
  birthday: '1982-04-15',
}

export const siteClientD = {
  id: '3587',
  full_name: 'Маша Иванова',
  short_name: 'Маша',
  last_name: 'Иванова',
  birthday: '1990-01-02',
}

export const savedLinkA = {
  id: '6f1b7f0e-1b1f-4a1e-9f2a-2f3b4c5d6e7f',
  crm_id: crmClientA.id,
  site_id: siteClientB.id,
  created_at: '2026-11-12T16:50:46Z',
  crm_title: 'Иванова Мария Сергеевна',
  crm_birthday: '2015-03-07',
} satisfies Link

export const savedLinkC = {
  id: 'a1d2c3b4-5e6f-4a7b-8c9d-0e1f2a3b4c5d',
  crm_id: crmClientC.id,
  site_id: siteClientB.id,
  created_at: '2026-11-13T09:15:00Z',
  crm_title: 'Королёв Пётр Сергеевич',
  crm_birthday: '2001-09-09',
} satisfies Link

export function revokeLinkPath(id: string): string {
  return `/api/v1/links/${id}/revoke`
}

export function replaceLinkPath(id: string): string {
  return `/api/v1/links/${id}/replace`
}

export function noContent(): Response {
  return new Response(null, { status: 204 })
}

export function siteCandidatesPath(siteId: string): string {
  return '/api/v1/site-clients/' + siteId + '/candidates'
}

export const automaticSearchError = 'Не удалось подобрать карточки автоматически. Найдите ребёнка вручную по ФИО, номеру карточки или ссылке.'

export function matchingCase(overrides: Partial<MatchingCase> = {}): MatchingCase {
  return {
    site_id: siteClientB.id,
    state: 'needs_review',
    allowed_actions: ['retry_search'],
    attempt_count: 1,
    candidate_count: 2,
    discovered_at: '2026-12-01T10:00:00Z',
    manual_only: false,
    revision: 1,
    updated_at: '2026-12-01T10:05:00Z',
    ...overrides,
  }
}

export function caseDetail(overrides: Partial<MatchingCaseDetail> = {}): MatchingCaseDetail {
  const base = matchingCase()
  return {
    ...base,
    candidates: [{ crm_id: crmClientA.id, crm: crmClientA }],
    site: siteClientB,
    ...overrides,
  }
}

export const failedAutomaticSearch: Route = {
  method: 'GET',
  path: siteCandidatesPath(siteClientB.id),
  handler: () => jsonResponse({ code: 'crm_source_unavailable' }, 503),
}

export function siteCandidatesResponse(overrides: Partial<SiteCandidateSearch> = {}): Response {
  return jsonResponse({
    site_client: siteClientB,
    candidates: [crmClientA, crmClientC],
    search_status: 'completed',
    ...overrides,
  } satisfies SiteCandidateSearch)
}

export const assessmentPath = '/api/v1/link-assessments'
export const manualSearchPath = '/api/v1/crm-clients/search'

export function manualSearchResponse(candidates: CrmClient[], searchStatus: 'completed' | 'partial' = 'completed'): Response {
  return jsonResponse(searchStatus === 'partial'
    ? { candidates, search_status: 'partial', search_reason: 'page_budget_exceeded' }
    : { candidates, search_status: 'completed' })
}

export function readyAssessment(overrides: Partial<Assessment> = {}): Response {
  return jsonResponse({
    status: 'ready',
    token: 'assessment-token',
    expires_at: new Date(Date.now() + 300_000).toISOString(),
    confirmation_required: false,
    checks: [
      { field: 'first_name', code: 'exact' },
      { field: 'last_name', code: 'normalized_match' },
      { field: 'birthday', code: 'exact' },
    ],
    site_client: siteClientB,
    crm_client: crmClientA,
    ...overrides,
  } satisfies Assessment)
}

export function confirmationAssessment(overrides: Partial<Assessment> = {}): Response {
  return readyAssessment({
    status: 'requires_confirmation',
    confirmation_required: true,
    checks: [
      { field: 'first_name', code: 'alias_match' },
      { field: 'last_name', code: 'mismatch' },
      { field: 'birthday', code: 'missing' },
    ],
    crm_name_conflicts: [
      { field: 'first_name', code: 'crm_title_uf_conflict' },
      { field: 'patronymic', code: 'crm_title_uf_role_uncertain' },
    ],
    ...overrides,
  })
}

export function blockedAssessment(reasons = ['site_already_linked']): Response {
  return jsonResponse({
    status: 'blocked', blocked_reasons: reasons,
    checks: [], crm_name_conflicts: [], confirmation_required: false,
    crm_client: null, site_client: null, token: null, expires_at: null,
  } satisfies Assessment)
}

export function failedAssessment(): Response {
  return jsonResponse({ code: 'internal_error' }, 500)
}

/**
 * Базовые маршруты для сценария. Переопределение из теста заменяет базовый
 * маршрут с тем же путём.
 */
export function baseRoutes(overrides: Route[] = []): Route[] {
  const base: Route[] = [
    {
      method: 'GET',
      path: siteCandidatesPath(siteClientB.id),
      handler: () => siteCandidatesResponse(),
    },
    {
      method: 'GET',
      path: siteCandidatesPath(siteClientD.id),
      handler: () => siteCandidatesResponse({ site_client: siteClientD, candidates: [] }),
    },
    {
      method: 'POST',
      path: manualSearchPath,
      handler: ({ body }) => {
        const request = body as ManualSearchRequest
        if (request.mode === 'id') {
          if (request.id === crmClientA.id) return manualSearchResponse([crmClientA])
          if (request.id === crmClientC.id) return manualSearchResponse([crmClientC])
        } else if (request.mode === 'name') {
          if (request.query === 'Королёв') return manualSearchResponse([crmClientC])
          if (request.query === 'Иванов') return manualSearchResponse([crmClientA])
        }
        return manualSearchResponse([])
      },
    },
    {
      method: 'GET',
      path: '/api/v1/site-clients/3586',
      handler: () => jsonResponse(siteClientB),
    },
    {
      method: 'GET',
      path: '/api/v1/site-clients/3587',
      handler: () => jsonResponse(siteClientD),
    },
    {
      method: 'GET',
      path: '/api/v1/links',
      handler: () => jsonResponse([]),
    },
    {
      method: 'GET',
      path: '/api/v1/matching-cases',
      handler: () => jsonResponse({ items: [] }),
    },
    {
      method: 'POST',
      path: assessmentPath,
      handler: ({ body }) => {
        const pair = body as { crm_id: string; site_id: string }
        return readyAssessment({
          crm_client: [crmClientA, crmClientC].find(({ id }) => id === pair.crm_id) ?? null,
          site_client: [siteClientB, siteClientD].find(({ id }) => id === pair.site_id) ?? null,
        })
      },
    },
    {
      method: 'POST',
      path: '/api/v1/links',
      handler: ({ body }) =>
        jsonResponse(
          {
            ...savedLinkA,
            crm_id: (body as CreateLinkRequest).crm_id,
            site_id: (body as CreateLinkRequest).site_id,
          } satisfies Link,
          201,
        ),
    },
  ]

  const overridden = new Set(overrides.map((route) => `${route.method} ${route.path}`))
  return [
    ...base.filter((route) => !overridden.has(`${route.method} ${route.path}`)),
    ...overrides,
  ]
}

/** Отложенный ответ: тест сам решает, когда он придёт. */
export function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((res) => {
    resolve = res
  })
  return { promise, resolve }
}

/** Блок шага по его названию: в нём ищем содержимое шага. */
export function stepCard(title: RegExp): HTMLElement {
  const heading = screen.getByRole('heading', { name: title })
  const card = heading.closest('[data-slot="card"]')
  if (!card) {
    throw new Error('Не найден блок шага')
  }
  return card as HTMLElement
}

/** Ждёт, пока запись сайта появится в блоке шага 3. */
export async function waitForSiteRecord(): Promise<void> {
  await within(stepCard(/Найдите его запись на сайте/)).findByText('База сайта')
}

/* ------------------------------------------------------------------ */
/* Шаги сценария                                                        */
/* ------------------------------------------------------------------ */

export async function selectFirstCandidate(user: ReturnType<typeof userEvent.setup>) {
  const buttons = await screen.findAllByRole('button', { name: /^выбрать:/ })
  await user.click(buttons[0] as HTMLElement)
}

export async function lookupSiteRecord(
  user: ReturnType<typeof userEvent.setup>,
  siteId = '3586',
) {
  const input = screen.getByLabelText('Номер записи на сайте')
  await user.clear(input)
  await user.type(input, siteId)
  await user.click(screen.getByRole('button', { name: 'загрузить запись' }))
}
