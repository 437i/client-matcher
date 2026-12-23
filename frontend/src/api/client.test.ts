import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, renderHook, waitFor } from '@testing-library/react'
import { createElement, type PropsWithChildren } from 'react'
import { describe, expect, it, vi } from 'vitest'

import {
  useCreateLink,
  useManualCrmSearch,
  useMatchingCase,
  useMatchingCases,
  useMatchingCasesPages,
  useReplaceLink,
  useRetryCaseSearch,
  useRevokeLink,
  type CaseListQuery,
  type CreateLinkRequest,
  type ManualSearchRequest,
  type MatchingCase,
  type MatchingCaseDetail,
  type MatchingCaseList,
  type ReplaceLinkRequest,
} from './client'
import { ApiError, messageForError } from './errors'
import {
  crmClientA,
  crmClientC,
  installFetchMock,
  jsonResponse,
  manualSearchPath,
  savedLinkA,
  siteClientB,
  type FetchCall,
} from '@/test/utils'

const byName = { mode: 'name', query: 'Иванов' } satisfies ManualSearchRequest
const byID = { mode: 'id', id: crmClientA.id } satisfies ManualSearchRequest
const completed = { candidates: [crmClientA], search_status: 'completed' }
const partial = { candidates: [crmClientA], search_status: 'partial', search_reason: 'page_budget_exceeded' }

function renderSearch(response: unknown) {
  installFetchMock([{ method: 'POST', path: manualSearchPath, handler: () => jsonResponse(response) }])
  const client = new QueryClient()
  return renderHook(useManualCrmSearch, {
    wrapper: ({ children }: PropsWithChildren) => createElement(QueryClientProvider, { client }, children),
  })
}

function renderApiHook<T>(hook: () => T, queryClient = new QueryClient()) {
  const view = renderHook(hook, {
    wrapper: ({ children }: PropsWithChildren) =>
      createElement(QueryClientProvider, { client: queryClient }, children),
  })
  return { ...view, queryClient }
}

function requireCall(calls: FetchCall[]): FetchCall {
  const call = calls[0]
  if (!call) {
    throw new Error('Ожидался запрос')
  }
  return call
}

const openCase = {
  site_id: siteClientB.id,
  state: 'needs_review',
  allowed_actions: ['retry_search'],
  attempt_count: 1,
  candidate_count: 1,
  discovered_at: '2026-12-01T10:00:00Z',
  manual_only: false,
  revision: 3,
  updated_at: '2026-12-01T10:05:00Z',
  first_opened_at: null,
  linked_crm_id: null,
  linked_link_id: null,
  reason_code: null,
  retry_at: null,
  search_completed_at: '2026-12-01T10:02:00Z',
  search_status: 'completed',
  source_created_at: '2026-11-30T09:00:00Z',
} satisfies MatchingCase

const caseList = {
  items: [openCase],
  next_cursor: 'next-page',
} satisfies MatchingCaseList

const caseDetail = {
  ...openCase,
  candidates: [{ crm_id: crmClientA.id, crm: crmClientA }],
  site: siteClientB,
  active_link: null,
} satisfies MatchingCaseDetail

const openCasesQuery = {
  scope: 'open',
  state: 'needs_review',
  limit: 20,
  cursor: 'cursor-1',
} satisfies CaseListQuery

const replacement = {
  assessment_token: 'assessment-token',
  crm_id: crmClientC.id,
  comment: 'Исправили выбор карточки',
  site_id: siteClientB.id,
} satisfies ReplaceLinkRequest

const replacedLink = { ...savedLinkA, crm_id: crmClientC.id }

describe('useManualCrmSearch', () => {
  it.each([
    ['полный ответ по имени', byName, completed],
    ['частичный ответ по имени', byName, partial],
    ['сбой чтения с кандидатами', byName, { ...partial, search_reason: 'read_failed' }],
    ['сбой чтения без кандидатов', byName, { ...partial, candidates: [], search_reason: 'read_failed' }],
    ['полный ответ по номеру', byID, completed],
  ] as const)('принимает %s', async (_, request, response) => {
    const { result } = renderSearch(response)
    await act(async () => {
      await expect(result.current.mutateAsync(request)).resolves.toEqual(response)
    })
  })

  it.each([
    ['неизвестный статус', byName, { ...completed, search_status: 'not_performed' }],
    ['partial без причины', byName, { ...partial, search_reason: undefined }],
    ['partial с другой причиной', byName, { ...partial, search_reason: 'query_too_short' }],
    ['completed с причиной', byName, { ...completed, search_reason: 'page_budget_exceeded' }],
    ['candidates не массив', byName, { ...completed, candidates: null }],
    ['partial по номеру', byID, partial],
    ['read_failed по номеру', byID, { ...partial, search_reason: 'read_failed' }],
    ['completed с read_failed', byName, { ...completed, search_reason: 'read_failed' }],
    ['not_performed с read_failed', byName, { ...partial, search_status: 'not_performed', search_reason: 'read_failed' }],
  ] as const)('отклоняет %s и очищает предыдущий результат', async (_, request, response) => {
    const { result } = renderSearch(completed)
    await act(async () => { await result.current.mutateAsync(byName) })
    await waitFor(() => expect(result.current.data).toEqual(completed))

    installFetchMock([{ method: 'POST', path: manualSearchPath, handler: () => jsonResponse(response) }])
    await act(async () => {
      await expect(result.current.mutateAsync(request)).rejects.toMatchObject({ code: 'internal_error', status: 200 })
    })
    await waitFor(() => expect(result.current.isError).toBe(true))
    expect(result.current.data).toBeUndefined()
    expect(messageForError(result.current.error)).toBe('Что-то пошло не так. Попробуйте чуть позже или сообщите администратору.')
  })
})

describe('useCreateLink', () => {
  it('после сохранения обновляет связи, список дел и карточку дела', async () => {
    const { calls } = installFetchMock([
      {
        method: 'POST',
        path: '/api/v1/links',
        handler: () => jsonResponse(savedLinkA, 201),
      },
    ])
    const queryClient = new QueryClient()
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderApiHook(() => useCreateLink(), queryClient)
    const body = {
      assessment_token: 'assessment-token',
      crm_id: crmClientA.id,
      site_id: siteClientB.id,
    } satisfies CreateLinkRequest

    await act(async () => {
      await expect(result.current.mutateAsync(body)).resolves.toEqual(savedLinkA)
    })

    expect(requireCall(calls).body).toEqual(body)
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['links'] })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['matching-cases'] })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['matching-case'] })
  })
})

describe('useMatchingCases', () => {
  it('передаёт параметры списка в URL и возвращает дела', async () => {
    const { calls } = installFetchMock([
      {
        method: 'GET',
        path: '/api/v1/matching-cases',
        handler: () => jsonResponse(caseList),
      },
    ])
    const { result } = renderApiHook(() => useMatchingCases(openCasesQuery))

    await waitFor(() => expect(result.current.data).toEqual(caseList))

    const call = requireCall(calls)
    expect(calls).toHaveLength(1)
    expect(call.method).toBe('GET')
    expect(call.pathname).toBe('/api/v1/matching-cases')
    const url = new URL(call.url, 'http://localhost')
    expect(url.searchParams.get('scope')).toBe('open')
    expect(url.searchParams.get('state')).toBe('needs_review')
    expect(url.searchParams.get('limit')).toBe('20')
    expect(url.searchParams.get('cursor')).toBe('cursor-1')
  })

  it('пробрасывает ошибку JSON-ответа', async () => {
    installFetchMock([
      {
        method: 'GET',
        path: '/api/v1/matching-cases',
        handler: () => jsonResponse({ code: 'invalid_query' }, 400),
      },
    ])
    const { result } = renderApiHook(() => useMatchingCases({ scope: 'open' }))

    await waitFor(() => expect(result.current.isError).toBe(true))
    expect(result.current.error).toBeInstanceOf(ApiError)
    expect(result.current.error).toMatchObject({ code: 'invalid_query', status: 400 })
  })

  it('считает некорректный payload ошибкой internal_error', async () => {
    installFetchMock([
      {
        method: 'GET',
        path: '/api/v1/matching-cases',
        handler: () => jsonResponse({ items: null }),
      },
    ])
    const { result } = renderApiHook(() => useMatchingCases({ scope: 'open' }))

    await waitFor(() => expect(result.current.isError).toBe(true))
    expect(result.current.error).toBeInstanceOf(ApiError)
    expect(result.current.error).toMatchObject({ code: 'internal_error', status: 200 })
  })
})

describe('useMatchingCasesPages', () => {
  it('передаёт limit и запрашивает следующую страницу по курсору', async () => {
    let requests = 0
    const { calls } = installFetchMock([
      {
        method: 'GET',
        path: '/api/v1/matching-cases',
        handler: () => {
          requests += 1
          return requests === 1
            ? jsonResponse(caseList)
            : jsonResponse({ items: [openCase], next_cursor: null })
        },
      },
    ])
    const { result } = renderApiHook(() => useMatchingCasesPages({ scope: 'open', limit: 50 }))

    await waitFor(() => expect(result.current.data?.pages).toHaveLength(1))
    expect(result.current.hasNextPage).toBe(true)
    const firstUrl = new URL(requireCall(calls).url, 'http://localhost')
    expect(firstUrl.searchParams.get('scope')).toBe('open')
    expect(firstUrl.searchParams.get('limit')).toBe('50')
    expect(firstUrl.searchParams.has('cursor')).toBe(false)

    await act(async () => {
      await result.current.fetchNextPage()
    })
    await waitFor(() => expect(result.current.data?.pages).toHaveLength(2))
    expect(result.current.hasNextPage).toBe(false)
    const secondUrl = new URL(calls[1]?.url ?? '', 'http://localhost')
    expect(secondUrl.searchParams.get('cursor')).toBe('next-page')
    expect(secondUrl.searchParams.get('limit')).toBe('50')
  })

  it('пробрасывает ошибку JSON-ответа', async () => {
    installFetchMock([
      {
        method: 'GET',
        path: '/api/v1/matching-cases',
        handler: () => jsonResponse({ code: 'invalid_query' }, 400),
      },
    ])
    const { result } = renderApiHook(() => useMatchingCasesPages({ scope: 'open', limit: 50 }))

    await waitFor(() => expect(result.current.isError).toBe(true))
    expect(result.current.error).toBeInstanceOf(ApiError)
    expect(result.current.error).toMatchObject({ code: 'invalid_query', status: 400 })
  })

  it('считает некорректный payload ошибкой internal_error', async () => {
    installFetchMock([
      {
        method: 'GET',
        path: '/api/v1/matching-cases',
        handler: () => jsonResponse({ items: null }),
      },
    ])
    const { result } = renderApiHook(() => useMatchingCasesPages({ scope: 'closed', limit: 50 }))

    await waitFor(() => expect(result.current.isError).toBe(true))
    expect(result.current.error).toBeInstanceOf(ApiError)
    expect(result.current.error).toMatchObject({ code: 'internal_error', status: 200 })
  })
})

describe('useMatchingCase', () => {
  it('загружает дело по номеру записи на сайте', async () => {
    const { calls } = installFetchMock([
      {
        method: 'GET',
        path: '/api/v1/matching-cases/3586',
        handler: () => jsonResponse(caseDetail),
      },
    ])
    const { result } = renderApiHook(() => useMatchingCase('3586'))

    await waitFor(() => expect(result.current.data).toEqual(caseDetail))

    const call = requireCall(calls)
    expect(calls).toHaveLength(1)
    expect(call.method).toBe('GET')
    expect(call.pathname).toBe('/api/v1/matching-cases/3586')
  })

  it('пробрасывает отсутствие дела', async () => {
    installFetchMock([
      {
        method: 'GET',
        path: '/api/v1/matching-cases/3586',
        handler: () => jsonResponse({ code: 'case_not_found' }, 404),
      },
    ])
    const { result } = renderApiHook(() => useMatchingCase('3586'))

    await waitFor(() => expect(result.current.isError).toBe(true))
    expect(result.current.error).toBeInstanceOf(ApiError)
    expect(result.current.error).toMatchObject({ code: 'case_not_found', status: 404 })
  })

  it('не отправляет запрос, если дело не выбрано', async () => {
    const { fetchMock } = installFetchMock([])
    const { result } = renderApiHook(() => useMatchingCase(null))

    await act(async () => {
      await Promise.resolve()
    })
    expect(result.current.fetchStatus).toBe('idle')
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('не отправляет запрос для пустого номера', async () => {
    const { fetchMock } = installFetchMock([])
    const { result } = renderApiHook(() => useMatchingCase(''))

    await act(async () => {
      await Promise.resolve()
    })
    expect(result.current.fetchStatus).toBe('idle')
    expect(fetchMock).not.toHaveBeenCalled()
  })
})

describe('useRetryCaseSearch', () => {
  it('передаёт ожидаемую ревизию и обновляет дело и список', async () => {
    const updatedCase = {
      ...openCase,
      state: 'no_candidates',
      manual_only: true,
      revision: 4,
    } satisfies MatchingCase
    const { calls } = installFetchMock([
      {
        method: 'POST',
        path: '/api/v1/matching-cases/3586/retry-search',
        handler: () => jsonResponse(updatedCase),
      },
    ])
    const queryClient = new QueryClient()
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderApiHook(() => useRetryCaseSearch(), queryClient)

    await act(async () => {
      await expect(
        result.current.mutateAsync({ siteId: '3586', expected_revision: 3 }),
      ).resolves.toEqual(updatedCase)
    })

    const call = requireCall(calls)
    expect(call.method).toBe('POST')
    expect(call.pathname).toBe('/api/v1/matching-cases/3586/retry-search')
    expect(call.body).toEqual({ expected_revision: 3 })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['matching-cases'] })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['matching-case', '3586'] })
  })

  it('пробрасывает конфликт ревизии и обновляет дело', async () => {
    installFetchMock([
      {
        method: 'POST',
        path: '/api/v1/matching-cases/3586/retry-search',
        handler: () => jsonResponse({ code: 'revision_conflict' }, 409),
      },
    ])
    const queryClient = new QueryClient()
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderApiHook(() => useRetryCaseSearch(), queryClient)

    await act(async () => {
      await expect(
        result.current.mutateAsync({ siteId: '3586', expected_revision: 2 }),
      ).rejects.toMatchObject({ code: 'revision_conflict', status: 409 })
    })

    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['matching-case', '3586'] })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['matching-cases'] })
  })

  it('при недопустимости повтора обновляет дело и список', async () => {
    installFetchMock([
      {
        method: 'POST',
        path: '/api/v1/matching-cases/3586/retry-search',
        handler: () => jsonResponse({ code: 'case_not_retryable' }, 409),
      },
    ])
    const queryClient = new QueryClient()
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderApiHook(() => useRetryCaseSearch(), queryClient)

    await act(async () => {
      await expect(
        result.current.mutateAsync({ siteId: '3586', expected_revision: 2 }),
      ).rejects.toMatchObject({ code: 'case_not_retryable', status: 409 })
    })

    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['matching-case', '3586'] })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['matching-cases'] })
  })

  it('при прочих ошибках не инвалидирует дело и список', async () => {
    installFetchMock([
      {
        method: 'POST',
        path: '/api/v1/matching-cases/3586/retry-search',
        handler: () => jsonResponse({ code: 'internal_error' }, 500),
      },
    ])
    const queryClient = new QueryClient()
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderApiHook(() => useRetryCaseSearch(), queryClient)

    await act(async () => {
      await expect(
        result.current.mutateAsync({ siteId: '3586', expected_revision: 2 }),
      ).rejects.toMatchObject({ code: 'internal_error', status: 500 })
    })

    expect(invalidateSpy).not.toHaveBeenCalled()
  })
})

describe('useRevokeLink', () => {
  it('считает успехом ответ 204 без тела и передаёт комментарий', async () => {
    const { calls } = installFetchMock([
      {
        method: 'POST',
        path: `/api/v1/links/${savedLinkA.id}/revoke`,
        handler: () => new Response(null, { status: 204 }),
      },
    ])
    const queryClient = new QueryClient()
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderApiHook(() => useRevokeLink(), queryClient)

    await act(async () => {
      await expect(
        result.current.mutateAsync({ id: savedLinkA.id, comment: 'Ошибочно выбрали карточку' }),
      ).resolves.toBeUndefined()
    })

    const call = requireCall(calls)
    expect(call.method).toBe('POST')
    expect(call.pathname).toBe(`/api/v1/links/${savedLinkA.id}/revoke`)
    expect(call.body).toEqual({ comment: 'Ошибочно выбрали карточку' })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['links'] })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['matching-cases'] })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['matching-case'] })
  })

  it('передаёт null вместо отсутствующего комментария', async () => {
    const { calls } = installFetchMock([
      {
        method: 'POST',
        path: `/api/v1/links/${savedLinkA.id}/revoke`,
        handler: () => new Response(null, { status: 204 }),
      },
    ])
    const { result } = renderApiHook(() => useRevokeLink())

    await act(async () => {
      await expect(result.current.mutateAsync({ id: savedLinkA.id })).resolves.toBeUndefined()
    })

    expect(requireCall(calls).body).toEqual({ comment: null })
  })

  it('пробрасывает запрет исправления', async () => {
    installFetchMock([
      {
        method: 'POST',
        path: `/api/v1/links/${savedLinkA.id}/revoke`,
        handler: () => jsonResponse({ code: 'correction_forbidden' }, 403),
      },
    ])
    const { result } = renderApiHook(() => useRevokeLink())

    await act(async () => {
      await expect(result.current.mutateAsync({ id: savedLinkA.id })).rejects.toMatchObject({
        code: 'correction_forbidden',
        status: 403,
      })
    })
  })

  it('считает не-JSON ответ шлюза временной недоступностью', async () => {
    installFetchMock([
      {
        method: 'POST',
        path: `/api/v1/links/${savedLinkA.id}/revoke`,
        handler: () =>
          new Response('<html>502</html>', {
            status: 502,
            headers: { 'content-type': 'text/html' },
          }),
      },
    ])
    const { result } = renderApiHook(() => useRevokeLink())

    await act(async () => {
      await expect(result.current.mutateAsync({ id: savedLinkA.id })).rejects.toMatchObject({
        code: 'service_unavailable',
        status: 502,
      })
    })
  })
})

describe('useReplaceLink', () => {
  it('передаёт проверенную пару и возвращает заменённую связь', async () => {
    const { calls } = installFetchMock([
      {
        method: 'POST',
        path: `/api/v1/links/${savedLinkA.id}/replace`,
        handler: () => jsonResponse(replacedLink, 201),
      },
    ])
    const queryClient = new QueryClient()
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderApiHook(() => useReplaceLink(), queryClient)

    await act(async () => {
      await expect(
        result.current.mutateAsync({ id: savedLinkA.id, body: replacement }),
      ).resolves.toEqual(replacedLink)
    })

    const call = requireCall(calls)
    expect(call.method).toBe('POST')
    expect(call.pathname).toBe(`/api/v1/links/${savedLinkA.id}/replace`)
    expect(call.body).toEqual(replacement)
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['links'] })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['matching-cases'] })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['matching-case'] })
  })

  it.each([
    [403, 'correction_forbidden'],
    [409, 'crm_already_linked'],
  ] as const)('пробрасывает ошибку замены %s', async (status, code) => {
    installFetchMock([
      {
        method: 'POST',
        path: `/api/v1/links/${savedLinkA.id}/replace`,
        handler: () => jsonResponse({ code }, status),
      },
    ])
    const { result } = renderApiHook(() => useReplaceLink())

    await act(async () => {
      await expect(
        result.current.mutateAsync({ id: savedLinkA.id, body: replacement }),
      ).rejects.toMatchObject({ code, status })
    })
  })
})
