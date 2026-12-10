import type { Assessment, CreateLinkRequest, SiteCandidateSearch, SiteClient } from '@/api/client'

export type SelectedCrmClient = {
  id: string
  fullName?: string | undefined
  birthday?: string | null | undefined
  clinic?: string | undefined
}

export type SiteRecord = {
  id: string
  fullName?: string | undefined
  shortName?: string | undefined
  lastName?: string | undefined
  birthday?: string | null | undefined
}

type Pair = { crmId: string; siteId: string }

function samePair(first: Pair, second: Pair): boolean {
  return first.crmId === second.crmId && first.siteId === second.siteId
}

export type SiteLookupState = {
  status: 'idle' | 'loading' | 'loaded' | 'failed'
  result?: SiteCandidateSearch
  siteClient?: SiteClient
  candidateError?: string
  invalidId?: boolean
  record?: SiteRecord
  requestedId?: string
  requestId?: number
  numberChanged?: boolean | undefined
  errorMessage?: string
}

export type PairAssessment =
  | { status: 'failed'; message: string }
  | { status: 'ready' | 'requires_confirmation' | 'blocked'; result: Assessment }

export type WorkflowState = {
  selected?: SelectedCrmClient | undefined
  choosingCrm: boolean
  siteIdInput: string
  site: SiteLookupState
  // Версия меняется даже при повторном выборе той же пары.
  version: number
  assessment?: PairAssessment | undefined
  confirmed: boolean
  reason: string
  savedPairs: Pair[]
  savedConfirmation?: Pair | undefined
  saveError?: string | undefined
  previousSaveFailures: Pair[]
  reassessmentNotice?: string | undefined
}

export const initialWorkflowState: WorkflowState = {
  choosingCrm: false,
  siteIdInput: '',
  site: { status: 'idle' },
  version: 0,
  confirmed: false,
  reason: '',
  savedPairs: [],
  previousSaveFailures: [],
}

export type WorkflowAction =
  | { type: 'crm-search-started' }
  | { type: 'start-changing-crm' }
  | { type: 'select-crm'; client: SelectedCrmClient }
  | { type: 'change-site-id'; value: string }
  | { type: 'site-lookup-started'; requestId: number }
  | { type: 'site-lookup-succeeded'; requestId: number; siteId: string; record: SiteRecord }
  | { type: 'site-lookup-failed'; requestId: number; message: string }
  | { type: 'site-candidates-finished'; requestId: number; outcome: SiteCandidateOutcome }
  | { type: 'assessment-finished'; version: number; assessment: PairAssessment }
  | { type: 'retry-assessment'; version: number; notice?: string }
  | { type: 'set-confirmed'; checked: boolean }
  | { type: 'set-reason'; value: string }
  | ({ type: 'link-saved'; version: number } & Pair)
  | ({ type: 'link-save-failed'; version: number; message: string; reassessmentNotice?: string } & Pair)
  | { type: 'link-save-started' }
  | ({ type: 'dismiss-previous-save-failure' } & Pair)

type SiteCandidateOutcome =
  | { result: SiteCandidateSearch }
  | { candidateError: string; siteClient?: SiteClient }
  | { errorMessage: string; invalidId: boolean }

function invalidateAssessment(state: WorkflowState): WorkflowState {
  return {
    ...state,
    version: state.version + 1,
    assessment: undefined,
    confirmed: false,
    reason: '',
    savedConfirmation: undefined,
    saveError: undefined,
    reassessmentNotice: undefined,
  }
}

export function workflowReducer(state: WorkflowState, action: WorkflowAction): WorkflowState {
  switch (action.type) {
    case 'crm-search-started':
    case 'start-changing-crm':
      return invalidateAssessment({
        ...state,
        selected: undefined,
        choosingCrm: action.type === 'start-changing-crm',
      })

    case 'select-crm':
      return invalidateAssessment({ ...state, selected: action.client, choosingCrm: false })

    case 'change-site-id': {
      const next = { ...state, siteIdInput: action.value }
      if (state.siteIdInput.trim() === action.value.trim()) {
        return next
      }
      const replacingSite = state.site.status !== 'idle' || state.site.numberChanged
      return invalidateAssessment({
        ...next,
        ...(state.site.result && { selected: undefined, choosingCrm: false }),
        site: replacingSite ? { status: 'idle', numberChanged: true } : state.site,
      })
    }

    case 'site-lookup-started':
      return invalidateAssessment({
        ...state,
        ...(state.site.result && { selected: undefined, choosingCrm: false }),
        site: {
          status: 'loading',
          requestedId: state.siteIdInput.trim(),
          requestId: action.requestId,
          numberChanged: state.site.numberChanged,
        },
      })

    case 'site-candidates-finished': {
      const { requestedId, requestId, status } = state.site
      if (!requestedId || requestId !== action.requestId || status !== 'loading') {
        return state
      }

      const next = { requestedId, requestId }
      const { outcome } = action
      if ('errorMessage' in outcome) {
        return { ...state, site: { ...next, status: 'failed', ...outcome } }
      }

      if ('candidateError' in outcome) {
        const { siteClient, candidateError } = outcome
        const verifiedSite = siteClient?.id && siteRecordMatches(requestedId, siteClient.id)
          ? { siteClient }
          : {}
        return { ...state, site: { ...next, ...verifiedSite, status: 'failed', candidateError } }
      }

      const { result } = outcome
      if (!result.site_client?.id || !siteRecordMatches(requestedId, result.site_client.id)) {
        return {
          ...state,
          site: {
            ...next,
            status: 'failed',
            errorMessage: 'Полученная запись не соответствует введённому номеру. Попробуйте ещё раз.',
          },
        }
      }

      if (!Array.isArray(result.candidates) || (
        result.search_status !== 'completed' &&
        !(result.search_status === 'not_performed' && result.search_reason === 'no_searchable_name')
      )) {
        return {
          ...state,
          site: {
            ...next,
            status: 'failed',
            siteClient: result.site_client,
            candidateError: 'Не удалось получить кандидатов. Попробуйте ещё раз.',
          },
        }
      }

      return { ...state, site: { ...next, status: 'loaded', result } }
    }

    case 'site-lookup-succeeded':
      if (
        state.site.requestId !== action.requestId ||
        state.site.status !== 'loading' ||
        state.siteIdInput.trim() !== action.siteId ||
        !siteRecordMatches(action.siteId, action.record.id)
      ) {
        return state
      }
      return {
        ...state,
        site: { status: 'loaded', record: action.record, requestedId: action.siteId },
      }

    case 'site-lookup-failed':
      if (state.site.requestId !== action.requestId || state.site.status !== 'loading') {
        return state
      }
      return {
        ...state,
        site: {
          status: 'failed',
          errorMessage: action.message,
          numberChanged: state.site.numberChanged,
        },
      }

    case 'assessment-finished':
      return state.version === action.version && !state.assessment && isPairCurrent(state)
        ? { ...state, assessment: action.assessment }
        : state

    case 'retry-assessment':
      return state.version === action.version && isPairCurrent(state) && !isPairAlreadySaved(state)
        ? {
            ...invalidateAssessment(state),
            reason: state.reason,
            saveError: state.saveError,
            reassessmentNotice: action.notice,
          }
        : state

    case 'set-confirmed':
      return { ...state, confirmed: action.checked }

    case 'set-reason':
      return { ...state, reason: action.value }

    case 'link-saved': {
      const pair = { crmId: action.crmId, siteId: action.siteId }
      const current = action.version === state.version
      return {
        ...(current ? invalidateAssessment(state) : state),
        savedPairs: [...state.savedPairs, pair],
        savedConfirmation: current ? pair : state.savedConfirmation,
        previousSaveFailures: state.previousSaveFailures.filter((failure) => !samePair(failure, pair)),
      }
    }

    case 'link-save-failed': {
      if (state.version === action.version) {
        const { reassessmentNotice } = action
        return reassessmentNotice
          ? workflowReducer(state, { type: 'retry-assessment', version: action.version, notice: reassessmentNotice })
          : { ...state, saveError: action.message }
      }
      if (state.previousSaveFailures.some((failure) => samePair(failure, action))) {
        return state
      }
      const { crmId, siteId } = action
      return { ...state, previousSaveFailures: [...state.previousSaveFailures, { crmId, siteId }] }
    }

    case 'dismiss-previous-save-failure':
      return {
        ...state,
        previousSaveFailures: state.previousSaveFailures.filter((failure) => !samePair(failure, action)),
      }

    case 'link-save-started':
      return { ...state, saveError: undefined }
  }
}

// SITE возвращает каноническую десятичную строку. BigInt сохраняет точность int64.
export function siteRecordMatches(siteId: string, recordId: string): boolean {
  return /^[+-]?\d+$/.test(siteId) && BigInt(siteId).toString() === recordId.trim()
}

export function currentSiteRecord(state: WorkflowState): SiteRecord | undefined {
  const { status, requestedId, result, record } = state.site
  if (status !== 'loaded' || !requestedId || requestedId !== state.siteIdInput.trim()) {
    return undefined
  }
  const siteClient = result?.site_client
  if (!siteClient) return record

  if (!siteClient.id || !siteRecordMatches(requestedId, siteClient.id)) return undefined

  return { id: siteClient.id, fullName: siteClient.full_name, birthday: siteClient.birthday }
}

export function isPairCurrent(state: WorkflowState): boolean {
  return Boolean(!state.choosingCrm && state.selected?.id.trim() && currentSiteRecord(state))
}

export function isPairAlreadySaved(state: WorkflowState): boolean {
  const siteId = currentSiteRecord(state)?.id
  const crmId = state.selected?.id.trim()
  return state.savedPairs.some((pair) => pair.crmId === crmId && pair.siteId === siteId)
}

export function confirmationExpiry(assessment: PairAssessment | undefined): number | undefined {
  if (assessment?.status !== 'requires_confirmation' || !assessment.result.token?.trim()) {
    return undefined
  }
  const expiresAt = assessment.result.expires_at ?? ''
  // Backend передаёт RFC 3339. Date.parse также принимает неполные даты и нормализует некоторые несуществующие даты.
  if (!/^\d{4}-\d{2}-\d{2}T(?:[01]\d|2[0-3]):[0-5]\d:[0-5]\d(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/.test(expiresAt)) {
    return undefined
  }
  const calendarDate = expiresAt.slice(0, 10)
  const date = new Date(calendarDate)
  if (!Number.isFinite(date.getTime()) || !date.toISOString().startsWith(calendarDate)) {
    return undefined
  }
  const expiry = Date.parse(expiresAt)
  return Number.isFinite(expiry) ? expiry : undefined
}

// Таймер обновляет состояние формы. Перед отправкой дополнительно проверяем текущее время.
export function saveRequest(state: WorkflowState, now?: number): CreateLinkRequest | undefined {
  const crm_id = state.selected?.id.trim()
  const site_id = currentSiteRecord(state)?.id
  if (!crm_id || !site_id || !isPairCurrent(state) || isPairAlreadySaved(state)) {
    return undefined
  }
  if (state.assessment?.status === 'ready') {
    const token = state.assessment.result.token?.trim()
    return token ? { crm_id, site_id, assessment_token: token } : undefined
  }
  if (state.assessment?.status !== 'requires_confirmation' || !state.confirmed) {
    return undefined
  }
  const expiry = confirmationExpiry(state.assessment)
  const token = state.assessment.result.token
  const reason = state.reason.trim()
  if (
    !token || expiry === undefined || (now !== undefined && now >= expiry) ||
    !reason || Array.from(reason).length > 1000 || reason.includes('\0')
  ) {
    return undefined
  }
  return { crm_id, site_id, assessment_token: token, confirmed: true, reason }
}

export function savedPairMessage(state: WorkflowState): string | undefined {
  const pair = state.savedConfirmation
  if (!pair) {
    return undefined
  }
  return `Готово. Связь сохранена: клиент основной базы № ${pair.crmId} и запись на сайте № ${pair.siteId}.`
}

export function staleNotice(state: WorkflowState): string | undefined {
  return state.site.status === 'idle' && state.site.numberChanged
    ? 'Номер изменился. Найдите запись на сайте заново, чтобы сохранить связь.'
    : undefined
}
