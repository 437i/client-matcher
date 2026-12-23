import { queryOptions, useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import createClient from 'openapi-fetch'

import { ApiError } from './errors'
import type { components, paths } from './schema'

type FetchImplementation = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>

/**
 * Реализация запроса вынесена в отдельную переменную: клиент создаётся при
 * загрузке модуля и заимствует глобальный fetch один раз, поэтому подменить
 * его позже через глобальное окружение не получится. Тесты подменяют запрос
 * через setFetchImplementation.
 */
let fetchImplementation: FetchImplementation = (input, init) => globalThis.fetch(input, init)

export function setFetchImplementation(implementation: FetchImplementation): void {
  fetchImplementation = implementation
}

/**
 * Клиент работает с относительными путями: в спецификации они уже начинаются
 * с /api/v1, поэтому префикс не дублируется. Браузер обращается к тому же
 * origin, что и само приложение, — отдельного API-origin и CORS не нужно.
 */
export const api = createClient<paths>({
  baseUrl: '/',
  fetch: (input: RequestInfo | URL, init?: RequestInit): Promise<Response> =>
    fetchImplementation(input, init),
})

export type CrmClient = components['schemas']['handlers.CRMClientResponse']
export type SiteClient = components['schemas']['handlers.SiteClientResponse']
export type SiteCandidateSearch = components['schemas']['handlers.SiteCandidateSearchResponse']
export type Link = components['schemas']['handlers.LinkResponse']
export type Assessment = components['schemas']['handlers.AssessmentResponse']
export type CreateLinkRequest = components['schemas']['handlers.CreateRequest']
export type ApiErrorBody = components['schemas']['handlers.ErrorResponse']
export type ManualSearchRequest = paths['/api/v1/crm-clients/search']['post']['requestBody']['content']['application/json']
export type ManualSearchResponse = components['schemas']['handlers.ManualSearchResponse']
export type MatchingCase = components['schemas']['handlers.CaseResponse']
export type MatchingCaseDetail = components['schemas']['handlers.CaseDetailResponse']
export type MatchingCaseList = components['schemas']['handlers.CaseListResponse']
export type MatchingCaseCandidate = components['schemas']['handlers.CaseCandidateResponse']
export type RetrySearchRequest = components['schemas']['handlers.RetrySearchRequest']
export type RevokeLinkRequest = components['schemas']['handlers.RevokeLinkRequest']
export type ReplaceLinkRequest = components['schemas']['handlers.ReplaceLinkRequest']
export type CaseScope = paths['/api/v1/matching-cases']['get']['parameters']['query']['scope']
export type CaseListQuery = paths['/api/v1/matching-cases']['get']['parameters']['query']

/**
 * Ответ без JSON (страница шлюза при недоступном backend) не содержит кода
 * ошибки: backend такого ответа не отдаёт, но прокси может. В этом случае
 * пользователю показывается сообщение о временной недоступности данных, а не
 * текст ответа.
 */
function isJsonResponse(response: Response): boolean {
  return (response.headers.get('content-type') ?? '').includes('application/json')
}

function toApiError(status: number, body: ApiErrorBody | undefined, response: Response): ApiError {
  if (!isJsonResponse(response)) {
    return new ApiError('service_unavailable', status)
  }
  return new ApiError(body?.code ?? 'internal_error', status)
}

export function useManualCrmSearch() {
  return useMutation({
    networkMode: 'always',
    retry: false,
    gcTime: 0,
    mutationFn: async (body: ManualSearchRequest) => {
      const { data, error, response } = await api.POST('/api/v1/crm-clients/search', { body })
      if (!response.ok || !data || !Array.isArray(data.candidates)) {
        throw toApiError(response.status, error, response)
      }
      const completed = data.search_status === 'completed' && !Object.hasOwn(data, 'search_reason')
      const partial = body.mode === 'name' && data.search_status === 'partial' && (data.search_reason === 'page_budget_exceeded' || data.search_reason === 'read_failed')
      if (!completed && !partial) {
        throw toApiError(response.status, error, response)
      }
      return data
    },
  })
}

/**
 * Поиск записи сайта выполняется только по явному действию сотрудника,
 * поэтому это мутация, а не фоновая загрузка по изменению поля.
 */
export function useSiteClientLookup() {
  return useMutation({
    networkMode: 'always',
    retry: false,
    mutationFn: async ({ siteId }: { siteId: string }) => {
      const { data, error, response } = await api.GET('/api/v1/site-clients/{id}', {
        params: { path: { id: siteId } },
      })
      if (!response.ok || !data) {
        throw toApiError(response.status, error, response)
      }
      return data
    },
  })
}

export function useSiteCandidates() {
  return useMutation({
    networkMode: 'always',
    retry: false,
    mutationFn: async ({ siteId }: { siteId: string }): Promise<SiteCandidateSearch> => {
      const { data, error, response } = await api.GET('/api/v1/site-clients/{id}/candidates', {
        params: { path: { id: siteId } },
      })
      if (!response.ok || !data) {
        throw toApiError(response.status, error, response)
      }
      return data
    },
  })
}

export function useLinks() {
  return useQuery({
    queryKey: ['links'],
    retry: false,
    queryFn: async ({ signal }) => {
      const { data, error, response } = await api.GET('/api/v1/links', { signal })
      if (error !== undefined) {
        throw toApiError(response.status, error, response)
      }
      return data
    },
  })
}

export function useLinkAssessment() {
  return useMutation({
    networkMode: 'always',
    retry: false,
    gcTime: 0,
    mutationFn: async (pair: components['schemas']['handlers.AssessmentRequest']) => {
      const { data, error, response } = await api.POST('/api/v1/link-assessments', { body: pair })
      if (!response.ok || !data) {
        throw toApiError(response.status, error, response)
      }
      return data
    },
  })
}

export function useCreateLink() {
  const queryClient = useQueryClient()

  return useMutation({
    networkMode: 'always',
    retry: false,
    gcTime: 0,
    mutationFn: async (pair: CreateLinkRequest) => {
      const { data, error, response } = await api.POST('/api/v1/links', {
        body: pair,
      })
      if (!response.ok || !data) {
        throw toApiError(response.status, error, response)
      }
      return data
    },
    onSuccess: () => {
      // Связи, список дел и карточка дела обновляются в фоне: подтверждение
      // сохранения не должно ждать перезагрузку, а сбой обновления не отменяет
      // уже сохранённую связь.
      void queryClient.invalidateQueries({ queryKey: ['links'] })
      void queryClient.invalidateQueries({ queryKey: ['matching-cases'] })
      void queryClient.invalidateQueries({ queryKey: ['matching-case'] })
    },
  })
}

export function useMatchingCases(query: CaseListQuery) {
  return useQuery({
    queryKey: ['matching-cases', query],
    retry: false,
    queryFn: async ({ signal }) => {
      const { data, error, response } = await api.GET('/api/v1/matching-cases', {
        params: { query },
        signal,
      })
      if (!response.ok || !data || !Array.isArray(data.items)) {
        throw toApiError(response.status, error, response)
      }
      return data
    },
  })
}

export function useMatchingCasesPages({ scope, limit }: { scope: CaseScope; limit: number }) {
  return useInfiniteQuery({
    queryKey: ['matching-cases', 'pages', { scope, limit }],
    initialPageParam: undefined as string | undefined,
    retry: false,
    queryFn: async ({ pageParam, signal }) => {
      const { data, error, response } = await api.GET('/api/v1/matching-cases', {
        params: {
          query: {
            scope,
            limit,
            ...(pageParam === undefined ? {} : { cursor: pageParam }),
          },
        },
        signal,
      })
      if (!response.ok || !data || !Array.isArray(data.items)) {
        throw toApiError(response.status, error, response)
      }
      return data
    },
    getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
  })
}

export function matchingCaseQuery(siteId: string) {
  return queryOptions({
    queryKey: ['matching-case', siteId],
    retry: false,
    // Данные только что открытого дела не перечитываются повторно при
    // подключении активного наблюдателя; обновления приходят по инвалидации.
    staleTime: 10_000,
    queryFn: async ({ signal }) => {
      const { data, error, response } = await api.GET('/api/v1/matching-cases/{site_id}', {
        params: { path: { site_id: siteId } },
        signal,
      })
      if (!response.ok || !data) {
        throw toApiError(response.status, error, response)
      }
      return data
    },
  })
}

export function useMatchingCase(siteId: string | null) {
  return useQuery({
    ...matchingCaseQuery(siteId ?? ''),
    enabled: siteId !== null && siteId.trim() !== '',
    // GET идемпотентно фиксирует first_opened_at; лишние фоновые перечитывания
    // при возврате фокуса не нужны.
    refetchOnWindowFocus: false,
  })
}

export function useRetryCaseSearch() {
  const queryClient = useQueryClient()

  return useMutation({
    networkMode: 'always',
    retry: false,
    gcTime: 0,
    mutationFn: async ({ siteId, expected_revision }: { siteId: string; expected_revision: number }) => {
      const { data, error, response } = await api.POST('/api/v1/matching-cases/{site_id}/retry-search', {
        params: { path: { site_id: siteId } },
        body: { expected_revision },
      })
      if (!response.ok || !data) {
        throw toApiError(response.status, error, response)
      }
      return data
    },
    onSuccess: (_, { siteId }) => {
      void queryClient.invalidateQueries({ queryKey: ['matching-cases'] })
      void queryClient.invalidateQueries({ queryKey: ['matching-case', siteId] })
    },
    onError: (error, { siteId }) => {
      if (!(error instanceof ApiError)) {
        return
      }
      if (error.code === 'revision_conflict' || error.code === 'case_not_retryable') {
        // Текст ошибки предлагает обновить данные — обновляем их сразу.
        void queryClient.invalidateQueries({ queryKey: ['matching-case', siteId] })
        void queryClient.invalidateQueries({ queryKey: ['matching-cases'] })
      }
    },
  })
}

export function useRevokeLink() {
  const queryClient = useQueryClient()

  return useMutation({
    networkMode: 'always',
    retry: false,
    gcTime: 0,
    mutationFn: async ({ id, comment }: { id: string; comment?: string | null }) => {
      const { error, response } = await api.POST('/api/v1/links/{id}/revoke', {
        params: { path: { id } },
        body: { comment: comment ?? null },
      })
      // Endpoint отвечает 204 без тела: успех определяется только статусом.
      if (!response.ok) {
        throw toApiError(response.status, error, response)
      }
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['links'] })
      void queryClient.invalidateQueries({ queryKey: ['matching-cases'] })
      void queryClient.invalidateQueries({ queryKey: ['matching-case'] })
    },
  })
}

export function useReplaceLink() {
  const queryClient = useQueryClient()

  return useMutation({
    networkMode: 'always',
    retry: false,
    gcTime: 0,
    mutationFn: async ({ id, body }: { id: string; body: ReplaceLinkRequest }) => {
      const { data, error, response } = await api.POST('/api/v1/links/{id}/replace', {
        params: { path: { id } },
        body,
      })
      if (!response.ok || !data) {
        throw toApiError(response.status, error, response)
      }
      return data
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['links'] })
      void queryClient.invalidateQueries({ queryKey: ['matching-cases'] })
      void queryClient.invalidateQueries({ queryKey: ['matching-case'] })
    },
  })
}
