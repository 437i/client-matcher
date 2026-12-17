import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, renderHook, waitFor } from '@testing-library/react'
import { createElement, type PropsWithChildren } from 'react'
import { describe, expect, it } from 'vitest'

import { useManualCrmSearch, type ManualSearchRequest } from './client'
import { messageForError } from './errors'
import { crmClientA, installFetchMock, jsonResponse, manualSearchPath } from '@/test/utils'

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
