import { useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useId, useReducer, useRef, useState } from 'react'

import {
  matchingCaseQuery, useCreateLink, useLinkAssessment, useLinks, useManualCrmSearch, useMatchingCase,
  useReplaceLink, useRetryCaseSearch, useRevokeLink, useSiteCandidates, useSiteClientLookup,
} from '@/api/client'
import type { Link, MatchingCase, MatchingCaseDetail } from '@/api/client'
import {
  ApiError, expiredAssessmentNotice, isCorrectionForbidden, messageForCandidateSearchError,
  messageForError, messageForLinksError, noticeForReassessment,
} from '@/api/errors'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { CrmCandidates } from '@/features/crm-search/CrmCandidates'
import { CrmSearchForm } from '@/features/crm-search/CrmSearchForm'
import { LinkReviewStep } from '@/features/link-review/LinkReviewStep'
import { MatchingCasesSection } from '@/features/matching-cases/MatchingCasesSection'
import { OpenedCaseNotice } from '@/features/matching-cases/OpenedCaseNotice'
import { caseCandidateClients, isCaseStale } from '@/features/matching-cases/casePresentation'
import { SavedLinksSection, type RevokeOutcome } from '@/features/saved-links/SavedLinksSection'
import { SiteLookupStep } from '@/features/site-lookup/SiteLookupStep'
import { savedLinkEditButtonId } from '@/lib/linkCorrection'
import {
  assessmentExpiry, currentSiteRecord, initialWorkflowState, isPairAlreadySaved, isReplacementSamePair,
  parseManualQuery, prepareReplaceRequest, prepareSaveRequest, savedPairMessage, saveRequest, workflowReducer,
} from '@/lib/workflow'

type CaseLoadMode = 'open' | 'refresh'

const manualValidationMessages = {
  empty: 'Введите имя, номер карточки Bitrix или полную ссылку.',
  'too-short': 'Введите не менее двух букв имени или фамилии.',
  'invalid-id': 'Введите положительный номер карточки Bitrix цифрами, без знака и нулей в начале.',
  'invalid-url': 'Неверная ссылка на карточку Bitrix. Скопируйте полный адрес карточки или введите её номер.',
}

const correctionActionSuffix = ' Её можно исправить или отменить в разделе «Сохранённые связи».'
const autoCreatedNotice = (crmId: string, siteId: string) =>
  `Связь уже создана автоматически: карточка ребёнка № ${crmId} в Bitrix и запись на сайте № ${siteId}.${correctionActionSuffix}`
const existingSavedNotice = (crmId: string, siteId: string) =>
  `Связь уже сохранена: карточка ребёнка № ${crmId} в Bitrix и запись на сайте № ${siteId}.${correctionActionSuffix}`

function withoutCorrectionAction(notice: string): string {
  return notice.endsWith(correctionActionSuffix)
    ? notice.slice(0, -correctionActionSuffix.length)
    : notice
}

function isLinkConflict(error: unknown): boolean {
  return error instanceof ApiError && (error.code === 'crm_already_linked' || error.code === 'site_already_linked')
}

export default function App() {
  const [state, dispatch] = useReducer(workflowReducer, initialWorkflowState)
  const nextRequestId = useRef(0)
  const pendingRequestId = useRef<number | undefined>(undefined)
  const manualTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const siteInputRef = useRef<HTMLInputElement>(null)
  const search = useSiteCandidates()
  const lookup = useSiteClientLookup()
  const links = useLinks()
  const [recentLinks, setRecentLinks] = useState<Link[]>([])
  // Сохраняем ответы 201 на время страницы: даже следующий успешный GET
  // может ещё не содержать новую связь из-за задержки чтения.
  const savedLinks = links.data === undefined && recentLinks.length === 0
    ? undefined
    : [...recentLinks, ...(links.data ?? [])].reduce<Link[]>((result, link) => {
      const sameID = link.id ? result.findIndex((existing) => existing.id === link.id) : -1
      const samePair = result.findIndex((existing) => existing.crm_id === link.crm_id && existing.site_id === link.site_id)
      const index = sameID >= 0 ? sameID : samePair
      if (index >= 0) {
        // Серверные CRM-поля заменяют ответ 201 только у той же строки.
        // Старый GET с другим id не должен вытеснить строку, показанную после сохранения.
        if (sameID >= 0) result[index] = link
      } else {
        result.push(link)
      }
      return result
    }, [])
  const linksError = links.isError ? messageForLinksError(links.error) : undefined
  const { mutateAsync: searchManually } = useManualCrmSearch()
  const { mutateAsync: assessPair } = useLinkAssessment()
  const { mutateAsync: createLink, isPending: isSaving } = useCreateLink()
  const { mutateAsync: revokeLink, isPending: isRevoking } = useRevokeLink()
  const { mutateAsync: replaceLink, isPending: isReplacing } = useReplaceLink()
  const queryClient = useQueryClient()
  const retrySearch = useRetryCaseSearch()
  const caseLoadingRef = useRef(false)
  const [caseOpening, setCaseOpening] = useState(false)
  const [caseOpenError, setCaseOpenError] = useState<{ siteId: string; mode: CaseLoadMode; message: string } | undefined>()
  const [retryingSiteId, setRetryingSiteId] = useState<string | null>(null)
  const [retryNotice, setRetryNotice] = useState<{ siteId: string; message: string } | undefined>()
  const [retryFailure, setRetryFailure] = useState<{ siteId: string; message: string } | undefined>()
  const [correctionUnavailable, setCorrectionUnavailable] = useState(false)
  const [correctionError, setCorrectionError] = useState<string | undefined>()
  const [correctionErrorTick, setCorrectionErrorTick] = useState(0)
  const [linkOperationPending, setLinkOperationPending] = useState(false)
  const pendingEditFocusRef = useRef<string | undefined>(undefined)
  const [noticeFocusTick, setNoticeFocusTick] = useState(0)
  const correctionNoticeRef = useRef<HTMLParagraphElement>(null)
  const correctionErrorRef = useRef<HTMLDivElement>(null)
  const replacementBannerHeadingRef = useRef<HTMLHeadingElement>(null)
  const replacementCancelRef = useRef<HTMLButtonElement>(null)
  const replacementBannerHeadingId = useId()
  const savingRef = useRef(false)
  const stateRef = useRef(state)
  useEffect(() => {
    stateRef.current = state
  }, [state])
  const requestedAssessmentVersion = useRef<number | undefined>(undefined)
  const { assessment, manual, openedCase, selected, site, version } = state
  const isBusy = isSaving || isReplacing || isRevoking || linkOperationPending
  const replacementLinkId = state.replacement?.linkId
  const openedCaseDetail = useMatchingCase(openedCase?.siteId ?? null)
  const activeManual = manual.query.trim() && !manual.validationError ? manual : undefined
  const crmId = state.choosingCrm ? undefined : selected?.id.trim()
  const siteId = currentSiteRecord(state)?.id
  const expiry = assessmentExpiry(assessment)
  const alreadySaved = isPairAlreadySaved(state)
  const confirmation = savedPairMessage(state)
  const activeOpenedCase = openedCase && openedCase.siteId === state.siteIdInput.trim() ? openedCase : undefined
  const caseCandidates = activeOpenedCase?.candidates
  const caseClientCandidates = activeOpenedCase ? caseCandidateClients(activeOpenedCase) : []
  const caseStale = activeOpenedCase ? isCaseStale(activeOpenedCase.state) : false
  const openCaseError = caseOpenError?.message
  const isOpeningCase = caseOpening
  const hasDraft = openedCase
    ? selected !== undefined
      || manual.query.trim() !== ''
      || manual.candidates.length > 0
      || assessment !== undefined
      || state.confirmed
      || state.reason.trim() !== ''
      || state.siteIdInput.trim() !== openedCase.siteId
      || state.site.numberChanged === true
    : state.siteIdInput.trim() !== ''
      || state.site.status !== 'idle'
      || Boolean(state.site.result || state.site.siteClient || state.site.record)
      || selected !== undefined
      || manual.query.trim() !== ''

  const handleManualSearch = useCallback(async () => {
    if (savingRef.current || isBusy || site.status !== 'loaded' || manual.status === 'loading') return

    clearTimeout(manualTimer.current)
    const parsed = parseManualQuery(manual.query)
    if (parsed.kind !== 'name' && parsed.kind !== 'id') {
      dispatch({ type: 'manual-query-invalid', message: manualValidationMessages[parsed.kind] })
      return
    }

    const requestId = ++nextRequestId.current
    dispatch({ type: 'manual-search-started', requestId })
    try {
      const { candidates, search_status: searchStatus, search_reason: searchReason } = await searchManually(parsed.kind === 'name'
        ? { mode: 'name', query: parsed.query }
        : { mode: 'id', id: parsed.id })
      dispatch({ type: 'manual-search-succeeded', requestId, candidates, searchStatus, searchReason })
    } catch (error) {
      const candidateError = error instanceof ApiError && (error.status === 502 || error.status === 503)
        ? messageForCandidateSearchError(error)
        : undefined
      const idNotFound = parsed.kind === 'id' && error instanceof ApiError
        && error.status === 404 && error.code === 'crm_client_not_found'
      dispatch({
        type: 'manual-search-failed', requestId,
        message: idNotFound
          ? 'Карточка с таким номером не найдена в Bitrix. Проверьте номер или ссылку.'
          : candidateError ?? 'Не удалось выполнить поиск. Попробуйте ещё раз.',
      })
    }
  }, [isBusy, manual.query, manual.status, searchManually, site.status])

  useEffect(() => {
    if (site.status !== 'loaded' || isBusy || manual.status !== 'idle' || parseManualQuery(manual.query).kind !== 'name') return
    const timer = setTimeout(() => void handleManualSearch(), 300)
    manualTimer.current = timer
    return () => clearTimeout(timer)
  }, [handleManualSearch, isBusy, manual.query, manual.status, site.status])

  useEffect(() => {
    if (!crmId || !siteId || requestedAssessmentVersion.current === version) return
    requestedAssessmentVersion.current = version

    void assessPair({
      crm_id: crmId,
      site_id: siteId,
      ...(replacementLinkId ? { replace_link_id: replacementLinkId } : {}),
    })
      .then((result) => {
        if (result.status !== 'ready' && result.status !== 'requires_confirmation' && result.status !== 'blocked') {
          throw new Error('Unexpected assessment status')
        }
        dispatch({ type: 'assessment-finished', version, now: Date.now(), assessment: { status: result.status, result } })
      })
      .catch((error) => {
        if (isCorrectionForbidden(error)) {
          setCorrectionUnavailable(true)
          setCorrectionError(messageForError(error))
          setCorrectionErrorTick((tick) => tick + 1)
          if (stateRef.current.version === version) {
            if (stateRef.current.replacement) {
              dispatch({ type: 'cancel-replacement' })
            } else {
              dispatch({
                type: 'assessment-finished', version, now: Date.now(),
                assessment: { status: 'failed', message: messageForError(error) },
              })
            }
          }
          return
        }
        dispatch({
          type: 'assessment-finished', version, now: Date.now(),
          assessment: { status: 'failed', message: 'Не удалось проверить пару. Попробуйте ещё раз.' },
        })
      })
  }, [assessPair, crmId, replacementLinkId, siteId, version])

  useEffect(() => {
    if (expiry === undefined || isBusy || alreadySaved) return

    let timer: ReturnType<typeof setTimeout>
    function checkExpiry(expiresAt: number) {
      const remaining = expiresAt - Date.now()
      if (remaining <= 0) {
        if (!savingRef.current) {
          dispatch({ type: 'retry-assessment', version, notice: expiredAssessmentNotice })
        }
      } else {
        timer = setTimeout(() => checkExpiry(expiresAt), Math.min(remaining, 2_147_483_647))
      }
    }
    checkExpiry(expiry)
    return () => clearTimeout(timer)
  }, [alreadySaved, expiry, isBusy, version])

  useEffect(() => {
    if (confirmation) siteInputRef.current?.focus()
  }, [confirmation])

  useEffect(() => {
    if (state.correctionNotice) correctionNoticeRef.current?.focus()
  }, [state.correctionNotice, noticeFocusTick])

  useEffect(() => {
    if (correctionError) correctionErrorRef.current?.focus()
  }, [correctionError, correctionErrorTick])

  useEffect(() => {
    if (replacementLinkId) replacementBannerHeadingRef.current?.focus()
  }, [replacementLinkId])

  useEffect(() => {
    const linkId = pendingEditFocusRef.current
    if (!linkId || state.replacement) return
    const button = document.getElementById(savedLinkEditButtonId(linkId))
    if (!(button instanceof HTMLButtonElement)) return
    pendingEditFocusRef.current = undefined
    if (!button.disabled) button.focus()
  }, [savedLinks, state.replacement])

  useEffect(() => {
    const detail = openedCaseDetail.data
    if (!detail || !openedCase || detail.site_id !== openedCase.siteId) return
    if (detail.revision === openedCase.revision && detail.updated_at === openedCase.updatedAt) return
    dispatch({ type: 'case-updated', detail })
  }, [openedCaseDetail.data, openedCase])

  const snapshot = (assessment?.status === 'failed' ? undefined : assessment?.result) ?? state.reviewSnapshot
  const crmSnapshot = snapshot?.crm_client
  const siteSnapshot = snapshot?.site_client
  const displayedSite = site.status === 'loaded' && siteSnapshot
    ? {
        ...site,
        ...(site.result && { result: { ...site.result, site_client: siteSnapshot } }),
        ...(site.siteClient && { siteClient: siteSnapshot }),
      }
    : site
  const displayedCrm = selected && crmSnapshot
    ? { id: crmSnapshot.id ?? selected.id, fullName: crmSnapshot.full_name, birthday: crmSnapshot.birthday }
    : selected
  const bitrixUrl = crmSnapshot
    ? crmSnapshot.bitrix_url
    : (activeManual?.candidates ?? site.result?.candidates ?? caseClientCandidates)?.find((candidate) => candidate.id?.trim() === crmId)?.bitrix_url

  function linkMatches(item: Link, target: Pick<Link, 'id' | 'crm_id' | 'site_id'>): boolean {
    if (target.id && item.id === target.id) return true
    return target.crm_id !== undefined && target.site_id !== undefined
      && item.crm_id === target.crm_id && item.site_id === target.site_id
  }

  function removeLinkFromView(target: Pick<Link, 'id' | 'crm_id' | 'site_id'>) {
    setRecentLinks((current) => current.filter((item) => !linkMatches(item, target)))
    queryClient.setQueryData<Link[]>(['links'], (current) =>
      current === undefined ? current : current.filter((item) => !linkMatches(item, target)))
  }

  function upsertLinkInView(link: Link) {
    setRecentLinks((current) => [...current.filter((item) => !linkMatches(item, link)), link])
    queryClient.setQueryData<Link[]>(['links'], (current) =>
      current === undefined
        ? current
        : [...current.filter((item) => !linkMatches(item, link)), link])
  }

  function showCorrectionNotice(message: string) {
    dispatch({ type: 'set-correction-notice', message })
    setNoticeFocusTick((tick) => tick + 1)
  }

  function showCorrectionError(message: string) {
    setCorrectionError(message)
    setCorrectionErrorTick((tick) => tick + 1)
  }

  async function lookupLinkedPair(siteId: string, crmId: string): Promise<{ detail: MatchingCaseDetail; automatic: boolean } | undefined> {
    try {
      const detail = await queryClient.fetchQuery({ ...matchingCaseQuery(siteId), staleTime: 0 })
      if (detail.site_id !== siteId) return undefined
      if (stateRef.current.openedCase?.siteId === siteId) {
        dispatch({ type: 'case-updated', detail })
      }
      if (detail.state !== 'linked') return undefined
      const linkedCrmId = detail.linked_crm_id?.trim()
      if (linkedCrmId !== crmId.trim()) return undefined
      if (detail.active_link && (
        detail.active_link.site_id !== undefined && detail.active_link.site_id !== siteId
      )) {
        return undefined
      }
      return { detail, automatic: !detail.manual_only }
    } catch {
      return undefined
    }
  }

  async function handleStartReplacement(link: Link) {
    if (savingRef.current || isBusy || correctionUnavailable || !link.id || !link.crm_id || !link.site_id) return
    setCorrectionError(undefined)
    const target = { linkId: link.id, crmId: link.crm_id, siteId: link.site_id }
    const requestId = ++nextRequestId.current
    clearTimeout(manualTimer.current)
    pendingRequestId.current = requestId
    setRetryNotice(undefined)
    setRetryFailure(undefined)
    setCaseOpenError(undefined)
    dispatch({ type: 'replacement-started', target, requestId })

    try {
      const result = await search.mutateAsync({ siteId: target.siteId })
      dispatch({ type: 'site-candidates-finished', requestId, outcome: { result } })
    } catch (error) {
      if (pendingRequestId.current !== requestId) return
      const candidateError = messageForCandidateSearchError(error)
      if (candidateError) {
        const siteClient = await lookup.mutateAsync({ siteId: target.siteId }).catch(() => undefined)
        dispatch({
          type: 'site-candidates-finished', requestId,
          outcome: siteClient ? { siteClient, candidateError } : { candidateError },
        })
      } else {
        dispatch({
          type: 'site-candidates-finished', requestId,
          outcome: {
            errorMessage: messageForError(error),
            invalidId: error instanceof ApiError && error.code === 'invalid_id',
          },
        })
      }
    } finally {
      if (pendingRequestId.current === requestId) {
        pendingRequestId.current = undefined
      }
    }
  }

  function handleCancelReplacement() {
    if (savingRef.current || isReplacing || linkOperationPending) return
    const linkId = state.replacement?.linkId
    if (!linkId) return
    dispatch({ type: 'cancel-replacement' })
    pendingEditFocusRef.current = linkId
  }

  async function loadCase(caseSiteId: string, mode: CaseLoadMode) {
    if (savingRef.current || isBusy || caseLoadingRef.current) return
    caseLoadingRef.current = true
    setCaseOpening(true)
    setCaseOpenError(undefined)
    try {
      const detail = await queryClient.fetchQuery({ ...matchingCaseQuery(caseSiteId), staleTime: 0 })
      if (detail.site_id !== caseSiteId) {
        throw new ApiError('internal_error', 200)
      }
      dispatch(mode === 'open'
        ? { type: 'case-opened', detail }
        : { type: 'case-updated', detail })
    } catch (error) {
      setCaseOpenError({ siteId: caseSiteId, mode, message: messageForError(error) })
    } finally {
      caseLoadingRef.current = false
      setCaseOpening(false)
    }
  }

  function handleOpenCase(caseSiteId: string) {
    if (savingRef.current || isBusy) return
    setRetryNotice(undefined)
    setRetryFailure(undefined)
    void loadCase(caseSiteId, state.openedCase?.siteId === caseSiteId ? 'refresh' : 'open')
  }

  async function handleRetryCase(item: Pick<MatchingCase, 'site_id' | 'revision'>) {
    if (savingRef.current || isBusy || retryingSiteId !== null) return
    setRetryNotice(undefined)
    setRetryFailure(undefined)
    setRetryingSiteId(item.site_id)
    try {
      await retrySearch.mutateAsync({ siteId: item.site_id, expected_revision: item.revision })
      const openedSameSite = state.openedCase?.siteId === item.site_id
      setRetryNotice({
        siteId: item.site_id,
        message: openedSameSite
          ? `Поиск для записи на сайте № ${item.site_id} повторён. Список дел и открытое дело обновляются.`
          : `Поиск для записи на сайте № ${item.site_id} повторён. Список дел обновлён.`,
      })
    } catch (error) {
      setRetryFailure({ siteId: item.site_id, message: messageForError(error) })
    } finally {
      setRetryingSiteId(null)
    }
  }

  function handleManualQueryChange(query: string) {
    if (savingRef.current || isBusy) return
    clearTimeout(manualTimer.current)
    dispatch({ type: 'manual-query-changed', query })
  }

  function handleManualClear() {
    if (savingRef.current || isBusy) return
    clearTimeout(manualTimer.current)
    dispatch({ type: 'manual-cleared' })
  }

  function handleSiteIdChange(value: string) {
    if (savingRef.current || isBusy) return
    if (value.trim() !== state.siteIdInput.trim()) {
      pendingRequestId.current = undefined
      clearTimeout(manualTimer.current)
    }
    dispatch({ type: 'change-site-id', value })
  }

  async function handleSiteLookup() {
    if (savingRef.current || isBusy || pendingRequestId.current !== undefined) return

    const siteId = state.siteIdInput.trim()
    const requestId = ++nextRequestId.current
    pendingRequestId.current = requestId
    clearTimeout(manualTimer.current)
    dispatch({ type: 'site-lookup-started', requestId })

    try {
      const result = await search.mutateAsync({ siteId })
      dispatch({ type: 'site-candidates-finished', requestId, outcome: { result } })
    } catch (error) {
      if (pendingRequestId.current !== requestId) return

      const candidateError = messageForCandidateSearchError(error)
      if (candidateError) {
        // Ответ об ошибке поиска содержит только код и сообщение. При первом
        // сбое карточку можно получить отдельным запросом к базе сайта.
        const siteClient = state.site.result?.site_client ?? state.site.siteClient ??
          await lookup.mutateAsync({ siteId }).catch(() => undefined)
        dispatch({
          type: 'site-candidates-finished', requestId,
          outcome: siteClient ? { siteClient, candidateError } : { candidateError },
        })
      } else {
        dispatch({
          type: 'site-candidates-finished', requestId,
          outcome: {
            errorMessage: messageForError(error),
            invalidId: error instanceof ApiError && error.code === 'invalid_id',
          },
        })
      }
    } finally {
      if (pendingRequestId.current === requestId) {
        pendingRequestId.current = undefined
      }
    }
  }

  async function handleSave() {
    if (savingRef.current || isBusy) return
    setCorrectionError(undefined)
    const now = Date.now()
    const body = saveRequest(state, now)
    if (!body) {
      if (!alreadySaved && expiry !== undefined && expiry <= now) {
        dispatch({ type: 'retry-assessment', version, notice: expiredAssessmentNotice })
      }
      return
    }

    const pair = { crmId: body.crm_id, siteId: body.site_id }
    const submittedVersion = version
    savingRef.current = true
    setLinkOperationPending(true)
    dispatch({ type: 'link-save-started' })
    try {
      const link = await createLink(body)
      upsertLinkInView(link)
      dispatch({ type: 'link-saved', version: submittedVersion, ...pair })
    } catch (error) {
      const notice = noticeForReassessment(error)
      if (notice) {
        dispatch({
          type: 'link-save-failed', version: submittedVersion, ...pair, message: messageForError(error),
          reassessmentNotice: notice,
        })
        return
      }
      if (isLinkConflict(error)) {
        const linked = await lookupLinkedPair(pair.siteId, pair.crmId)
        void queryClient.invalidateQueries({ queryKey: ['links'] })
        void queryClient.invalidateQueries({ queryKey: ['matching-cases'] })
        void queryClient.invalidateQueries({ queryKey: ['matching-case'] })
        if (linked) {
          const message = linked.automatic
            ? autoCreatedNotice(pair.crmId, pair.siteId)
            : existingSavedNotice(pair.crmId, pair.siteId)
          if (linked.detail.active_link) upsertLinkInView(linked.detail.active_link)
          if (stateRef.current.version === submittedVersion) {
            dispatch({ type: 'set-existing-link-notice', message, pair })
          }
          return
        }
      }
      dispatch({
        type: 'link-save-failed', version: submittedVersion, ...pair, message: messageForError(error),
      })
    } finally {
      savingRef.current = false
      setLinkOperationPending(false)
    }
  }

  async function handleReplace() {
    if (savingRef.current || isBusy || correctionUnavailable) return
    setCorrectionError(undefined)
    const target = state.replacement
    const request = prepareReplaceRequest(state)
    if (!target || !request) {
      const now = Date.now()
      if (target && expiry !== undefined && expiry <= now) {
        dispatch({ type: 'retry-assessment', version, notice: expiredAssessmentNotice })
      }
      return
    }
    if (expiry === undefined || Date.now() >= expiry) {
      dispatch({ type: 'retry-assessment', version, notice: expiredAssessmentNotice })
      return
    }

    const submittedVersion = version
    const pair = { crmId: request.body.crm_id, siteId: request.body.site_id }
    savingRef.current = true
    setLinkOperationPending(true)
    dispatch({ type: 'link-save-started' })
    try {
      const link = await replaceLink(request)
      removeLinkFromView({ id: target.linkId, crm_id: target.crmId, site_id: target.siteId })
      upsertLinkInView(link)
      const newCrmId = link.crm_id ?? pair.crmId
      const newSiteId = link.site_id ?? pair.siteId
      dispatch({
        type: 'link-replaced', version: submittedVersion,
        oldCrmId: target.crmId, oldSiteId: target.siteId,
        crmId: newCrmId, siteId: newSiteId,
      })
      if (stateRef.current.version === submittedVersion) {
        showCorrectionNotice(
          `Связь исправлена. Теперь сохранена связь: карточка ребёнка № ${newCrmId} в Bitrix и запись на сайте № ${newSiteId}.`,
        )
      }
    } catch (error) {
      if (isCorrectionForbidden(error)) {
        setCorrectionUnavailable(true)
        if (stateRef.current.version === submittedVersion && stateRef.current.replacement) {
          dispatch({
            type: 'replacement-failed', version: submittedVersion, message: messageForError(error),
          })
        }
        return
      }
      if (error instanceof ApiError && error.code === 'link_not_found') {
        removeLinkFromView({ id: target.linkId, crm_id: target.crmId, site_id: target.siteId })
        dispatch({ type: 'link-revoked', crmId: target.crmId, siteId: target.siteId })
        void queryClient.invalidateQueries({ queryKey: ['links'] })
        void queryClient.invalidateQueries({ queryKey: ['matching-cases'] })
        void queryClient.invalidateQueries({ queryKey: ['matching-case'] })
        if (stateRef.current.version === submittedVersion && stateRef.current.replacement) {
          dispatch({ type: 'cancel-replacement' })
          showCorrectionError(messageForError(error))
        }
        return
      }
      const notice = noticeForReassessment(error)
      if (notice) {
        dispatch({
          type: 'replacement-failed', version: submittedVersion, message: messageForError(error),
          reassessmentNotice: notice,
        })
        return
      }
      if (isLinkConflict(error)) {
        const linked = await lookupLinkedPair(pair.siteId, pair.crmId)
        void queryClient.invalidateQueries({ queryKey: ['links'] })
        void queryClient.invalidateQueries({ queryKey: ['matching-cases'] })
        void queryClient.invalidateQueries({ queryKey: ['matching-case'] })
        if (linked) {
          const message = linked.automatic
            ? autoCreatedNotice(pair.crmId, pair.siteId)
            : existingSavedNotice(pair.crmId, pair.siteId)
          if (linked.detail.active_link) upsertLinkInView(linked.detail.active_link)
          if (stateRef.current.version === submittedVersion) {
            dispatch({ type: 'set-existing-link-notice', message, pair })
            dispatch({
              type: 'replacement-failed', version: submittedVersion,
              message: 'Не удалось заменить связь: выбранная пара уже сохранена. Прежняя связь осталась.',
            })
          }
          return
        }
      }
      dispatch({
        type: 'replacement-failed', version: submittedVersion, message: messageForError(error),
      })
    } finally {
      savingRef.current = false
      setLinkOperationPending(false)
    }
  }

  async function handleRevokeLink(link: Link, comment: string): Promise<RevokeOutcome> {
    if (!link.id || savingRef.current || isBusy || correctionUnavailable) {
      return { ok: false, message: 'Не удалось отменить связь. Попробуйте ещё раз.', closePanel: false }
    }
    setCorrectionError(undefined)
    savingRef.current = true
    setLinkOperationPending(true)
    dispatch({ type: 'link-save-started' })
    try {
      await revokeLink({ id: link.id, comment: comment.trim() || null })
      removeLinkFromView(link)
      dispatch({ type: 'link-revoked', crmId: link.crm_id ?? '', siteId: link.site_id ?? '' })
      showCorrectionNotice(
        `Связь отменена: карточка Bitrix № ${link.crm_id ?? '—'} и запись на сайте № ${link.site_id ?? '—'}. Автоматически эта пара больше не создаётся.`,
      )
      void queryClient.invalidateQueries({ queryKey: ['links'] })
      void queryClient.invalidateQueries({ queryKey: ['matching-cases'] })
      void queryClient.invalidateQueries({ queryKey: ['matching-case'] })
      return { ok: true }
    } catch (error) {
      if (isCorrectionForbidden(error)) {
        setCorrectionUnavailable(true)
        return { ok: false, message: messageForError(error), closePanel: false }
      }
      if (error instanceof ApiError && error.code === 'link_not_found') {
        removeLinkFromView(link)
        dispatch({ type: 'link-revoked', crmId: link.crm_id ?? '', siteId: link.site_id ?? '' })
        void queryClient.invalidateQueries({ queryKey: ['links'] })
        void queryClient.invalidateQueries({ queryKey: ['matching-cases'] })
        void queryClient.invalidateQueries({ queryKey: ['matching-case'] })
        return { ok: false, message: messageForError(error), closePanel: true }
      }
      return { ok: false, message: messageForError(error), closePanel: false }
    } finally {
      savingRef.current = false
      setLinkOperationPending(false)
    }
  }

  return (
    <div className="min-h-svh bg-background">
      <header className="border-b border-border bg-card">
        <div className="mx-auto w-full max-w-[1440px] px-4 py-6 sm:px-6 lg:px-8">
          <h1 className="text-2xl font-semibold text-foreground">
            Связать ребёнка с записью на сайте
          </h1>
        </div>
      </header>

      <main className="mx-auto flex w-full max-w-[1440px] flex-col gap-6 px-4 py-8 sm:px-6 lg:px-8">
        <p role="status" className="rounded-lg bg-success-surface p-3 text-success empty:sr-only">
          {confirmation}
        </p>
        {state.correctionNotice ? (
          <p
            ref={correctionNoticeRef}
            role="status"
            tabIndex={-1}
            className="rounded-lg border border-border bg-card p-3 text-base text-foreground focus-visible:outline-2 focus-visible:outline-ring"
          >
            {state.correctionNotice}
          </p>
        ) : null}
        {correctionError ? (
          <Alert
            ref={correctionErrorRef}
            variant="destructive"
            role="alert"
            tabIndex={-1}
            className="border-destructive text-base focus-visible:outline-2 focus-visible:outline-ring"
          >
            {correctionError}
          </Alert>
        ) : null}
        {state.existingLinkNotice ? (
          <p
            role="status"
            tabIndex={-1}
            className="rounded-lg border border-border bg-card p-3 text-base text-foreground focus-visible:outline-2 focus-visible:outline-ring"
          >
            {correctionUnavailable ? withoutCorrectionAction(state.existingLinkNotice) : state.existingLinkNotice}
          </p>
        ) : null}
        {state.previousSaveFailures.map((pair) => (
          <Alert key={pair.crmId + ':' + pair.siteId} variant="destructive" className="gap-2 border-destructive text-base">
            <p className="font-semibold">Не удалось сохранить ранее отправленную пару</p>
            <p>Карточка ребёнка № {pair.crmId} в Bitrix и запись на сайте № {pair.siteId}.</p>
            <Button type="button" variant="outline" className="w-fit max-w-full whitespace-normal text-base" onClick={() => {
              dispatch({ type: 'dismiss-previous-save-failure', ...pair })
              siteInputRef.current?.focus()
            }}>
              Скрыть сообщение
            </Button>
          </Alert>
        ))}
        {openedCase ? (
          <OpenedCaseNotice
            openedCase={openedCase}
            disabled={isBusy}
            isOpening={isOpeningCase}
            onRefresh={() => void loadCase(openedCase.siteId, 'refresh')}
            onRetry={() => void handleRetryCase({ site_id: openedCase.siteId, revision: openedCase.revision })}
            isRetrying={retryingSiteId === openedCase.siteId}
            retryDisabled={retryingSiteId !== null}
            retryNotice={retryNotice?.siteId === openedCase.siteId ? retryNotice.message : undefined}
            retryError={retryFailure?.siteId === openedCase.siteId ? retryFailure.message : undefined}
            refreshError={caseOpenError?.siteId === openedCase.siteId ? caseOpenError.message : undefined}
          />
        ) : null}
        {state.replacement ? (
          <section
            aria-labelledby={replacementBannerHeadingId}
            className="flex flex-col gap-2 rounded-lg border border-primary/40 bg-card p-4 text-base"
          >
            <h2
              ref={replacementBannerHeadingRef}
              id={replacementBannerHeadingId}
              tabIndex={-1}
              className="rounded-sm text-lg font-semibold focus-visible:outline-2 focus-visible:outline-ring"
            >
              Исправление сохранённой связи
            </h2>
            <p>
              {`Сейчас сохранена связь: карточка Bitrix № ${state.replacement.crmId} и запись на сайте № ${state.replacement.siteId}. Выберите правильную карточку и подтвердите замену. Старая связь не изменится, пока вы не подтвердите замену.`}
            </p>
            <Button
              ref={replacementCancelRef}
              type="button"
              variant="outline"
              className="w-fit max-w-full whitespace-normal text-base"
              disabled={isReplacing || linkOperationPending}
              onClick={handleCancelReplacement}
            >
              Оставить как есть
            </Button>
          </section>
        ) : null}
        <div className="site-workspace">
          <div className="flex min-w-0 flex-col gap-4">
            <SiteLookupStep
              siteIdInput={state.siteIdInput}
              site={displayedSite}
              disabled={isBusy}
              inputRef={siteInputRef}
              onSiteIdChange={handleSiteIdChange}
              onSubmit={() => void handleSiteLookup()}
            />
            {site.status === 'loaded' && (
              <CrmSearchForm
                manual={manual}
                disabled={isBusy}
                onQueryChange={handleManualQueryChange}
                onSearch={() => void handleManualSearch()}
                onClear={handleManualClear}
              />
            )}
          </div>
          <div className="flex min-w-0 flex-col gap-4">
            <CrmCandidates
              result={site.result}
              siteClient={displayedSite.result?.site_client ?? displayedSite.siteClient}
              candidateError={state.site.candidateError}
              manual={activeManual}
              caseCandidates={caseCandidates}
              caseStale={caseStale}
              selected={displayedCrm}
              isChoosing={state.choosingCrm}
              isSaving={isBusy}
              siteInputRef={siteInputRef}
              onSelect={(client) => {
                if (!savingRef.current && !isBusy) dispatch({ type: 'select-crm', client })
              }}
              onStartChanging={() => {
                if (!savingRef.current && !isBusy) dispatch({ type: 'start-changing-crm' })
              }}
            />
            <LinkReviewStep
              crmId={crmId && siteId ? displayedCrm?.id : undefined}
              siteId={crmId && siteId ? siteId : undefined}
              bitrixUrl={bitrixUrl}
              assessment={assessment}
              confirmed={state.confirmed}
              reason={state.reason}
              isSaving={isBusy}
              canSave={expiry !== undefined && Boolean(prepareSaveRequest(state))}
              canReplace={!correctionUnavailable && expiry !== undefined && Boolean(state.replacement && prepareReplaceRequest(state))}
              replacement={state.replacement}
              sameReplacementPair={isReplacementSamePair(state)}
              replacementComment={state.replacementComment}
              alreadySaved={alreadySaved}
              saveError={state.saveError}
              reassessmentNotice={state.reassessmentNotice}
              onSave={() => void handleSave()}
              onReplace={() => void handleReplace()}
              onConfirm={(checked) => dispatch({ type: 'set-confirmed', checked })}
              onReasonChange={(value) => dispatch({ type: 'set-reason', value })}
              onReplacementCommentChange={(value) => dispatch({ type: 'set-replacement-comment', value })}
              onRetryAssessment={() => dispatch({ type: 'retry-assessment', version })}
              confirmationCancelFocusRef={replacementCancelRef}
            />
          </div>
        </div>

        <MatchingCasesSection
          openedCase={state.openedCase}
          hasDraft={hasDraft}
          disabled={isBusy}
          isOpening={isOpeningCase}
          openError={caseOpenError?.siteId === state.openedCase?.siteId ? undefined : openCaseError}
          onRetryOpen={() => { if (caseOpenError) void loadCase(caseOpenError.siteId, caseOpenError.mode) }}
          onOpenCase={handleOpenCase}
          onRetryCase={(item) => void handleRetryCase({ site_id: item.site_id, revision: item.revision })}
          retryingSiteId={retryingSiteId}
          retryNotice={retryNotice}
          retryFailure={retryFailure}
        />

        <SavedLinksSection
          links={savedLinks}
          isLoading={links.isFetching}
          errorMessage={linksError?.message}
          canRetry={linksError?.retry}
          onRetry={() => void links.refetch()}
          correctionUnavailable={correctionUnavailable}
          showCorrectionStatus={!correctionError}
          disabled={isBusy}
          hasDraft={hasDraft}
          activeReplacementLinkId={state.replacement?.linkId}
          onStartReplacement={(link) => void handleStartReplacement(link)}
          onRevokeLink={handleRevokeLink}
        />
      </main>
    </div>
  )
}
