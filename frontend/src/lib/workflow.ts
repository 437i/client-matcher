import type {
  Assessment, CreateLinkRequest, CrmClient, ManualSearchResponse, MatchingCase, MatchingCaseDetail,
  ReplaceLinkRequest, SiteCandidateSearch, SiteClient,
} from '@/api/client'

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

export type ManualSearchState = {
  query: string
  status: 'idle' | 'loading' | 'loaded' | 'failed'
  candidates: CrmClient[]
  searchStatus?: ManualSearchResponse['search_status']
  searchReason?: ManualSearchResponse['search_reason'] | undefined
  requestId?: number
  errorMessage?: string
  validationError?: string
}

const initialManualSearch: ManualSearchState = { query: '', status: 'idle', candidates: [] }

const bitrixCardPrefix = 'https://bitrix.podari-zhizn.ru/page/children_database/deti/type/135/details/'

type ManualQuery =
  | { kind: 'empty' }
  | { kind: 'name'; query: string }
  | { kind: 'too-short' }
  | { kind: 'id'; id: string }
  | { kind: 'invalid-id' }
  | { kind: 'invalid-url' }

function isCanonicalCrmId(id: string): boolean {
  return /^[1-9][0-9]{0,18}$/.test(id) && BigInt(id) <= 9223372036854775807n
}

export function parseManualQuery(input: string): ManualQuery {
  const query = input.trim()
  if (!query) return { kind: 'empty' }

  if (/^(?:https?:|www\.|bitrix\.)|[/\\]/i.test(query)) {
    if (query.startsWith(bitrixCardPrefix) && query.endsWith('/')) {
      const id = query.slice(bitrixCardPrefix.length, -1)
      if (isCanonicalCrmId(id)) return { kind: 'id', id }
    }
    return { kind: 'invalid-url' }
  }

  if (/^[+-]?\d+$/.test(query)) {
    return isCanonicalCrmId(query) ? { kind: 'id', id: query } : { kind: 'invalid-id' }
  }
  if (Array.from(query).length < 2) return { kind: 'too-short' }
  return { kind: 'name', query }
}

export type OpenedCaseState = {
  siteId: string
  state: MatchingCase['state']
  reasonCode?: string | undefined
  allowedActions: string[]
  revision: number
  updatedAt: string
  linkedCrmId?: string | undefined
  linkedLinkId?: string | undefined
  manualOnly: boolean
  candidates: { crm_id: string; crm?: CrmClient | undefined }[]
  siteAvailable: boolean
}

export type ReplacementTarget = {
  linkId: string
  crmId: string
  siteId: string
}

export type WorkflowState = {
  selected?: SelectedCrmClient | undefined
  choosingCrm: boolean
  siteIdInput: string
  site: SiteLookupState
  manual: ManualSearchState
  openedCase?: OpenedCaseState | undefined
  replacement?: ReplacementTarget | undefined
  replacementComment: string
  correctionNotice?: string | undefined
  existingLinkNotice?: string | undefined
  // Версия меняется даже при повторном выборе той же пары.
  version: number
  assessment?: PairAssessment | undefined
  reviewSnapshot?: Assessment | undefined
  confirmed: boolean
  reason: string
  savedPairs: Pair[]
  savedConfirmation?: Pair | undefined
  saveError?: string | undefined
  previousSaveFailures: Pair[]
  reassessmentNotice?: string | undefined
}

function caseDetailSite(detail: MatchingCaseDetail): SiteClient | undefined {
  const site = detail.site
  if (!site || !site.id || !siteRecordMatches(detail.site_id, site.id)) {
    return undefined
  }
  return site
}

export function mapMatchingCaseDetail(detail: MatchingCaseDetail): OpenedCaseState {
  return {
    siteId: detail.site_id,
    state: detail.state,
    reasonCode: detail.reason_code ?? undefined,
    allowedActions: [...detail.allowed_actions],
    revision: detail.revision,
    updatedAt: detail.updated_at,
    linkedCrmId: detail.linked_crm_id ?? undefined,
    linkedLinkId: detail.linked_link_id ?? undefined,
    manualOnly: detail.manual_only,
    candidates: detail.candidates.map(({ crm_id, crm }) => ({ crm_id, crm: crm ?? undefined })),
    siteAvailable: caseDetailSite(detail) !== undefined,
  }
}

export const initialWorkflowState: WorkflowState = {
  choosingCrm: false,
  siteIdInput: '',
  site: { status: 'idle' },
  manual: initialManualSearch,
  replacementComment: '',
  version: 0,
  confirmed: false,
  reason: '',
  savedPairs: [],
  previousSaveFailures: [],
}

export type WorkflowAction =
  | { type: 'crm-search-started' }
  | { type: 'manual-query-changed'; query: string }
  | { type: 'manual-query-invalid'; message: string }
  | { type: 'manual-search-started'; requestId: number }
  | { type: 'manual-search-succeeded'; requestId: number; candidates: CrmClient[]; searchStatus: ManualSearchResponse['search_status']; searchReason?: ManualSearchResponse['search_reason'] | undefined }
  | { type: 'manual-search-failed'; requestId: number; message: string }
  | { type: 'manual-cleared' }
  | { type: 'start-changing-crm' }
  | { type: 'select-crm'; client: SelectedCrmClient }
  | { type: 'case-opened'; detail: MatchingCaseDetail }
  | { type: 'case-updated'; detail: MatchingCaseDetail }
  | { type: 'replacement-started'; target: ReplacementTarget; requestId: number }
  | { type: 'cancel-replacement' }
  | { type: 'set-replacement-comment'; value: string }
  | { type: 'link-revoked'; crmId: string; siteId: string }
  | { type: 'link-replaced'; version: number; oldCrmId: string; oldSiteId: string; crmId: string; siteId: string }
  | { type: 'replacement-failed'; version: number; message: string; reassessmentNotice?: string }
  | { type: 'clear-save-error' }
  | { type: 'set-correction-notice'; message?: string }
  | { type: 'set-existing-link-notice'; message?: string; pair?: Pair }
  | { type: 'change-site-id'; value: string }
  | { type: 'site-lookup-started'; requestId: number }
  | { type: 'site-lookup-succeeded'; requestId: number; siteId: string; record: SiteRecord }
  | { type: 'site-lookup-failed'; requestId: number; message: string }
  | { type: 'site-candidates-finished'; requestId: number; outcome: SiteCandidateOutcome }
  | { type: 'assessment-finished'; version: number; assessment: PairAssessment; now: number }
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

const automaticSearchError = 'Не удалось подобрать карточки автоматически. Найдите ребёнка вручную по ФИО, номеру карточки или ссылке.'

function hasActiveSite(site: SiteLookupState): boolean {
  return site.status !== 'idle' || Boolean(site.result || site.siteClient || site.record)
}

function invalidateAssessment(state: WorkflowState): WorkflowState {
  return {
    ...state,
    version: state.version + 1,
    assessment: undefined,
    reviewSnapshot: undefined,
    confirmed: false,
    reason: '',
    savedConfirmation: undefined,
    saveError: undefined,
    reassessmentNotice: undefined,
    existingLinkNotice: undefined,
  }
}

export function workflowReducer(state: WorkflowState, action: WorkflowAction): WorkflowState {
  switch (action.type) {
    case 'manual-query-changed':
    case 'manual-cleared':
      return invalidateAssessment({
        ...state,
        manual: action.type === 'manual-cleared' ? initialManualSearch : { ...initialManualSearch, query: action.query },
        selected: undefined,
        choosingCrm: false,
      })

    case 'manual-query-invalid':
      return { ...state, manual: { ...state.manual, validationError: action.message } }

    case 'manual-search-started':
      if (state.site.status !== 'loaded' || !state.manual.query.trim() || state.manual.status === 'loading') return state
      return invalidateAssessment({
        ...state,
        manual: { query: state.manual.query, status: 'loading', candidates: [], requestId: action.requestId },
        selected: undefined,
        choosingCrm: false,
      })

    case 'manual-search-succeeded':
    case 'manual-search-failed':
      if (state.manual.status !== 'loading' || state.manual.requestId !== action.requestId) return state
      return {
        ...state,
        manual: action.type === 'manual-search-succeeded'
          ? { ...state.manual, status: 'loaded', candidates: action.candidates, searchStatus: action.searchStatus, searchReason: action.searchReason }
          : { ...state.manual, status: 'failed', errorMessage: action.message },
      }

    case 'crm-search-started':
    case 'start-changing-crm':
      return invalidateAssessment({
        ...state,
        selected: undefined,
        choosingCrm: action.type === 'start-changing-crm',
      })

    case 'select-crm':
      return invalidateAssessment({ ...state, selected: action.client, choosingCrm: false })

    case 'case-opened': {
      const openedCase = mapMatchingCaseDetail(action.detail)
      const siteClient = caseDetailSite(action.detail)
      const site: SiteLookupState = siteClient
        ? { status: 'loaded', requestedId: openedCase.siteId, siteClient }
        : {
            status: 'failed',
            errorMessage: 'Запись сайта не найдена. Проверьте номер и попробуйте загрузить запись заново.',
          }
      return {
        ...invalidateAssessment({
          ...state,
          siteIdInput: openedCase.siteId,
          site,
          manual: initialManualSearch,
          selected: undefined,
          choosingCrm: false,
          replacement: undefined,
          replacementComment: '',
        }),
        openedCase,
      }
    }

    case 'replacement-started':
      return invalidateAssessment({
        ...state,
        selected: undefined,
        choosingCrm: false,
        manual: initialManualSearch,
        openedCase: undefined,
        replacement: action.target,
        replacementComment: '',
        correctionNotice: undefined,
        siteIdInput: action.target.siteId,
        site: {
          status: 'loading',
          requestedId: action.target.siteId,
          requestId: action.requestId,
        },
      })

    case 'cancel-replacement':
      return invalidateAssessment({
        ...state,
        replacement: undefined,
        replacementComment: '',
        correctionNotice: undefined,
      })

    case 'set-replacement-comment':
      return { ...state, replacementComment: action.value }

    case 'set-correction-notice':
      return { ...state, correctionNotice: action.message }

    case 'set-existing-link-notice': {
      const savedPairs = action.pair && !state.savedPairs.some((saved) => samePair(saved, action.pair!))
        ? [...state.savedPairs, action.pair]
        : state.savedPairs
      return { ...state, existingLinkNotice: action.message, savedPairs }
    }

    case 'link-revoked': {
      const pair = { crmId: action.crmId, siteId: action.siteId }
      const openedCase = state.openedCase && state.openedCase.siteId === action.siteId
        && state.openedCase.state === 'linked' && state.openedCase.linkedCrmId === action.crmId
        ? {
            ...state.openedCase,
            state: 'needs_review' as const,
            reasonCode: 'link_revoked',
            manualOnly: true,
            linkedCrmId: undefined,
            linkedLinkId: undefined,
          }
        : state.openedCase
      return {
        ...state,
        openedCase,
        savedPairs: state.savedPairs.filter((saved) => !samePair(saved, pair)),
        savedConfirmation: state.savedConfirmation && samePair(state.savedConfirmation, pair)
          ? undefined
          : state.savedConfirmation,
      }
    }

    case 'link-replaced': {
      const oldPair = { crmId: action.oldCrmId, siteId: action.oldSiteId }
      const newPair = { crmId: action.crmId, siteId: action.siteId }
      const current = action.version === state.version
      return {
        ...state,
        ...(current
          ? {
              replacement: undefined,
              replacementComment: '',
              saveError: undefined,
              savedConfirmation: undefined,
            }
          : {}),
        savedPairs: [
          ...state.savedPairs.filter((saved) => !samePair(saved, oldPair) && !samePair(saved, newPair)),
          newPair,
        ],
      }
    }

    case 'replacement-failed': {
      if (state.version !== action.version) return state
      const failed = { ...state, saveError: action.message }
      return action.reassessmentNotice
        ? workflowReducer(failed, { type: 'retry-assessment', version: action.version, notice: action.reassessmentNotice })
        : failed
    }

    case 'clear-save-error':
      return { ...state, saveError: undefined }

    case 'case-updated': {
      const openedCase = mapMatchingCaseDetail(action.detail)
      if (!state.openedCase || state.openedCase.siteId !== openedCase.siteId) {
        return state
      }
      return { ...state, openedCase }
    }

    case 'change-site-id': {
      const next = { ...state, siteIdInput: action.value }
      if (state.siteIdInput.trim() === action.value.trim()) {
        return next
      }
      const replacingSite = hasActiveSite(state.site) || state.site.numberChanged
      return invalidateAssessment({
        ...next,
        openedCase: undefined,
        manual: initialManualSearch,
        ...(hasActiveSite(state.site) && { selected: undefined, choosingCrm: false }),
        site: replacingSite ? { status: 'idle', numberChanged: true } : state.site,
      })
    }

    case 'site-lookup-started':
      return invalidateAssessment({
        ...state,
        openedCase: undefined,
        manual: initialManualSearch,
        ...(hasActiveSite(state.site) && { selected: undefined, choosingCrm: false }),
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
        if (siteClient?.id && siteRecordMatches(requestedId, siteClient.id)) {
          return { ...state, site: { ...next, status: 'loaded', siteClient, candidateError: automaticSearchError } }
        }
        return { ...state, site: { ...next, status: 'failed', candidateError } }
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
        !(result.search_status === 'completed' && result.search_reason === undefined) &&
        !(result.search_status === 'partial' && (result.search_reason === 'page_budget_exceeded' || result.search_reason === 'read_failed')) &&
        !(result.search_status === 'not_performed' &&
          (result.search_reason === 'no_searchable_name' || result.search_reason === 'query_too_short'))
      )) {
        return {
          ...state,
          site: {
            ...next,
            status: 'loaded',
            siteClient: result.site_client,
            candidateError: automaticSearchError,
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

    case 'assessment-finished': {
      if (state.version !== action.version || state.assessment || !isPairCurrent(state)) return state

      const { assessment } = action
      if (assessment.status === 'ready' || assessment.status === 'requires_confirmation') {
        const expiry = assessmentExpiry(assessment)
        if (expiry === undefined || expiry <= action.now) {
          return {
            ...state,
            assessment: {
              status: 'failed',
              message: 'Не удалось получить результат проверки. Повторите проверку пары.',
            },
          }
        }
      }
      return { ...state, assessment }
    }

    case 'retry-assessment':
      return state.version === action.version && isPairCurrent(state) && !isPairAlreadySaved(state)
        ? {
            ...invalidateAssessment(state),
            reviewSnapshot: state.assessment && state.assessment.status !== 'failed'
              ? state.assessment.result
              : state.reviewSnapshot,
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
        ...(current ? invalidateAssessment({
          ...state,
          siteIdInput: '',
          site: { status: 'idle' },
          manual: initialManualSearch,
          openedCase: undefined,
          replacement: undefined,
          replacementComment: '',
          selected: undefined,
          choosingCrm: false,
        }) : state),
        savedPairs: state.savedPairs.some((saved) => samePair(saved, pair))
          ? state.savedPairs
          : [...state.savedPairs, pair],
        savedConfirmation: current ? pair : state.savedConfirmation,
        previousSaveFailures: state.previousSaveFailures.filter((failure) => !samePair(failure, pair)),
      }
    }

    case 'link-save-failed': {
      if (state.version === action.version) {
        const { reassessmentNotice } = action
        const failed = { ...state, saveError: action.message }
        return reassessmentNotice
          ? workflowReducer(failed, { type: 'retry-assessment', version: action.version, notice: reassessmentNotice })
          : failed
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
      return { ...state, saveError: undefined, existingLinkNotice: undefined, correctionNotice: undefined }
  }
}

// SITE возвращает каноническую десятичную строку. BigInt сохраняет точность int64.
export function siteRecordMatches(siteId: string, recordId: string): boolean {
  return typeof recordId === 'string' && /^[+-]?\d+$/.test(siteId) && BigInt(siteId).toString() === recordId.trim()
}

export function currentSiteRecord(state: WorkflowState): SiteRecord | undefined {
  const { status, requestedId, result, siteClient, record } = state.site
  if (status !== 'loaded' || !requestedId || requestedId !== state.siteIdInput.trim()) {
    return undefined
  }
  const client = result?.site_client ?? siteClient
  if (!client) return record?.id && siteRecordMatches(requestedId, record.id) ? record : undefined

  if (!client.id || !siteRecordMatches(requestedId, client.id)) return undefined

  return { id: client.id, fullName: client.full_name, birthday: client.birthday }
}

export function isPairCurrent(state: WorkflowState): boolean {
  return Boolean(!state.choosingCrm && state.selected?.id.trim() && currentSiteRecord(state))
}

export function isPairAlreadySaved(state: WorkflowState): boolean {
  const siteId = currentSiteRecord(state)?.id
  const crmId = state.selected?.id.trim()
  if (state.savedPairs.some((pair) => pair.crmId === crmId && pair.siteId === siteId)) {
    return true
  }
  const openedCase = state.openedCase
  return Boolean(
    openedCase && openedCase.state === 'linked' && openedCase.siteId === siteId
      && openedCase.linkedCrmId !== undefined && openedCase.linkedCrmId === crmId,
  )
}

export function assessmentExpiry(assessment: PairAssessment | undefined): number | undefined {
  if (
    (assessment?.status !== 'ready' && assessment?.status !== 'requires_confirmation') ||
    typeof assessment.result.token !== 'string' || !assessment.result.token.trim()
  ) {
    return undefined
  }
  const expiresAt = assessment.result.expires_at
  if (typeof expiresAt !== 'string') return undefined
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

export function confirmationReasonError(reason: string): string | undefined {
  if (Array.from(reason.trim()).length > 1000) return 'Сократите причину подтверждения до 1000 символов.'
  if (reason.includes('\0')) return 'Удалите недопустимый символ из причины подтверждения.'
  return undefined
}

export function correctionCommentError(comment: string): string | undefined {
  if (Array.from(comment.trim()).length > 1000) return 'Сократите комментарий до 1000 символов.'
  if (comment.includes('\0')) return 'Удалите недопустимый символ из комментария.'
  return undefined
}

export function saveRequest(state: WorkflowState, now: number): CreateLinkRequest | undefined {
  const expiry = assessmentExpiry(state.assessment)
  return expiry !== undefined && now < expiry ? prepareSaveRequest(state) : undefined
}

// Таймер убирает форму по истечении срока. Обработчик отправки дополнительно проверяет часы.
export function prepareSaveRequest(state: WorkflowState): CreateLinkRequest | undefined {
  const crm_id = state.selected?.id.trim()
  const site_id = currentSiteRecord(state)?.id
  if (!crm_id || !site_id || !isPairCurrent(state) || isPairAlreadySaved(state)) {
    return undefined
  }
  const assessment = state.assessment
  if (assessment?.status !== 'ready' && assessment?.status !== 'requires_confirmation') return undefined
  const token = assessment.result.token
  if (!token) return undefined

  const request = { crm_id, site_id, assessment_token: token }
  if (assessment.status === 'ready') return request
  if (!state.confirmed || confirmationReasonError(state.reason)) return undefined
  const reason = state.reason.trim()
  return { ...request, confirmed: true, ...(reason && { reason }) }
}

export function isReplacementSamePair(state: WorkflowState): boolean {
  const replacement = state.replacement
  if (!replacement) return false
  const crmId = state.selected?.id.trim()
  const siteId = currentSiteRecord(state)?.id
  return crmId === replacement.crmId && siteId === replacement.siteId
}

export function replacementReadyForConfirmation(state: WorkflowState): boolean {
  const replacement = state.replacement
  const crmId = state.selected?.id.trim()
  const siteId = currentSiteRecord(state)?.id
  if (!replacement || !crmId || !siteId || !isPairCurrent(state)) return false
  if (crmId === replacement.crmId && siteId === replacement.siteId) return false
  if (isPairAlreadySaved(state)) return false
  const assessment = state.assessment
  if (assessment?.status !== 'ready' && assessment?.status !== 'requires_confirmation') return false
  if (!assessment.result.token) return false
  if (assessment.status === 'requires_confirmation') {
    if (!state.confirmed || confirmationReasonError(state.reason)) return false
  }
  return true
}

export function prepareReplaceRequest(state: WorkflowState): { id: string; body: ReplaceLinkRequest } | undefined {
  const replacement = state.replacement
  if (!replacement || !replacementReadyForConfirmation(state)) return undefined
  if (correctionCommentError(state.replacementComment)) return undefined
  const crmId = state.selected?.id.trim()
  const siteId = currentSiteRecord(state)?.id
  const assessment = state.assessment
  if (!crmId || !siteId || (assessment?.status !== 'ready' && assessment?.status !== 'requires_confirmation')) {
    return undefined
  }
  const token = assessment.result.token
  if (!token) return undefined
  const comment = state.replacementComment.trim()
  const body: ReplaceLinkRequest = {
    crm_id: crmId,
    site_id: siteId,
    assessment_token: token,
    comment: comment || null,
  }
  if (assessment.status === 'requires_confirmation') {
    body.confirmed = true
    const reason = state.reason.trim()
    if (reason) body.reason = reason
  }
  return { id: replacement.linkId, body }
}

export function savedPairMessage(state: WorkflowState): string | undefined {
  const pair = state.savedConfirmation
  if (!pair) {
    return undefined
  }
  return `Готово. Связь сохранена: карточка ребёнка № ${pair.crmId} в Bitrix и запись на сайте № ${pair.siteId}.`
}

export function staleNotice(state: WorkflowState): string | undefined {
  return state.site.status === 'idle' && state.site.numberChanged
    ? 'Номер изменился. Найдите запись на сайте заново, чтобы сохранить связь.'
    : undefined
}
