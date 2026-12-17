import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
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
      // Список связей обновляется в фоне: подтверждение сохранения не должно
      // ждать перезагрузку списка, а сбой обновления не отменяет уже
      // сохранённую связь.
      void queryClient.invalidateQueries({ queryKey: ['links'] })
    },
  })
}
