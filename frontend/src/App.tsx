import { useCallback, useEffect, useReducer, useRef, useState } from 'react'

import { useCreateLink, useLinkAssessment, useLinks, useManualCrmSearch, useSiteCandidates, useSiteClientLookup } from '@/api/client'
import type { Link } from '@/api/client'
import { ApiError, expiredAssessmentNotice, messageForCandidateSearchError, messageForError, messageForLinksError, noticeForReassessment } from '@/api/errors'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { CrmCandidates } from '@/features/crm-search/CrmCandidates'
import { CrmSearchForm } from '@/features/crm-search/CrmSearchForm'
import { LinkReviewStep } from '@/features/link-review/LinkReviewStep'
import { SavedLinksSection } from '@/features/saved-links/SavedLinksSection'
import { SiteLookupStep } from '@/features/site-lookup/SiteLookupStep'
import {
  assessmentExpiry, currentSiteRecord, initialWorkflowState, isPairAlreadySaved,
  parseManualQuery, prepareSaveRequest, savedPairMessage, saveRequest, workflowReducer,
} from '@/lib/workflow'

const manualValidationMessages = {
  empty: 'Введите имя, номер карточки Bitrix или полную ссылку.',
  'too-short': 'Введите не менее двух букв имени или фамилии.',
  'invalid-id': 'Введите положительный номер карточки Bitrix цифрами, без знака и нулей в начале.',
  'invalid-url': 'Неверная ссылка на карточку Bitrix. Скопируйте полный адрес карточки или введите её номер.',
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
  const savingRef = useRef(false)
  const requestedAssessmentVersion = useRef<number | undefined>(undefined)
  const { assessment, manual, selected, site, version } = state
  const activeManual = manual.query.trim() && !manual.validationError ? manual : undefined
  const crmId = state.choosingCrm ? undefined : selected?.id.trim()
  const siteId = currentSiteRecord(state)?.id
  const expiry = assessmentExpiry(assessment)
  const alreadySaved = isPairAlreadySaved(state)
  const confirmation = savedPairMessage(state)

  const handleManualSearch = useCallback(async () => {
    if (savingRef.current || isSaving || site.status !== 'loaded' || manual.status === 'loading') return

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
  }, [isSaving, manual.query, manual.status, searchManually, site.status])

  useEffect(() => {
    if (site.status !== 'loaded' || isSaving || manual.status !== 'idle' || parseManualQuery(manual.query).kind !== 'name') return
    const timer = setTimeout(() => void handleManualSearch(), 300)
    manualTimer.current = timer
    return () => clearTimeout(timer)
  }, [handleManualSearch, isSaving, manual.query, manual.status, site.status])

  useEffect(() => {
    if (!crmId || !siteId || requestedAssessmentVersion.current === version) return
    requestedAssessmentVersion.current = version

    void assessPair({ crm_id: crmId, site_id: siteId })
      .then((result) => {
        if (result.status !== 'ready' && result.status !== 'requires_confirmation' && result.status !== 'blocked') {
          throw new Error('Unexpected assessment status')
        }
        dispatch({ type: 'assessment-finished', version, now: Date.now(), assessment: { status: result.status, result } })
      })
      .catch(() => dispatch({
        type: 'assessment-finished', version, now: Date.now(),
        assessment: { status: 'failed', message: 'Не удалось проверить пару. Попробуйте ещё раз.' },
      }))
  }, [assessPair, crmId, siteId, version])

  useEffect(() => {
    if (expiry === undefined || isSaving || alreadySaved) return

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
  }, [alreadySaved, expiry, isSaving, version])

  useEffect(() => {
    if (confirmation) siteInputRef.current?.focus()
  }, [confirmation])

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
    : (activeManual?.candidates ?? site.result?.candidates)?.find((candidate) => candidate.id?.trim() === crmId)?.bitrix_url

  function handleManualQueryChange(query: string) {
    if (savingRef.current || isSaving) return
    clearTimeout(manualTimer.current)
    dispatch({ type: 'manual-query-changed', query })
  }

  function handleManualClear() {
    if (savingRef.current || isSaving) return
    clearTimeout(manualTimer.current)
    dispatch({ type: 'manual-cleared' })
  }

  function handleSiteIdChange(value: string) {
    if (savingRef.current || isSaving) return
    if (value.trim() !== state.siteIdInput.trim()) {
      pendingRequestId.current = undefined
      clearTimeout(manualTimer.current)
    }
    dispatch({ type: 'change-site-id', value })
  }

  async function handleSiteLookup() {
    if (savingRef.current || isSaving || pendingRequestId.current !== undefined) return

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
    if (savingRef.current || isSaving) return
    const now = Date.now()
    const body = saveRequest(state, now)
    if (!body) {
      if (!alreadySaved && expiry !== undefined && expiry <= now) {
        dispatch({ type: 'retry-assessment', version, notice: expiredAssessmentNotice })
      }
      return
    }

    const pair = { crmId: body.crm_id, siteId: body.site_id }
    savingRef.current = true
    dispatch({ type: 'link-save-started' })
    try {
      const link = await createLink(body)
      setRecentLinks((current) => [...current, link])
      dispatch({ type: 'link-saved', version, ...pair })
    } catch (error) {
      const notice = noticeForReassessment(error)
      dispatch({
        type: 'link-save-failed', version, ...pair, message: messageForError(error),
        ...(notice && { reassessmentNotice: notice }),
      })
    } finally {
      savingRef.current = false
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
        <div className="site-workspace">
          <div className="flex min-w-0 flex-col gap-4">
            <SiteLookupStep
              siteIdInput={state.siteIdInput}
              site={displayedSite}
              disabled={isSaving}
              inputRef={siteInputRef}
              onSiteIdChange={handleSiteIdChange}
              onSubmit={() => void handleSiteLookup()}
            />
            {site.status === 'loaded' && (
              <CrmSearchForm
                manual={manual}
                disabled={isSaving}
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
              selected={displayedCrm}
              isChoosing={state.choosingCrm}
              isSaving={isSaving}
              siteInputRef={siteInputRef}
              onSelect={(client) => {
                if (!savingRef.current && !isSaving) dispatch({ type: 'select-crm', client })
              }}
              onStartChanging={() => {
                if (!savingRef.current && !isSaving) dispatch({ type: 'start-changing-crm' })
              }}
            />
            <LinkReviewStep
              crmId={crmId && siteId ? displayedCrm?.id : undefined}
              bitrixUrl={bitrixUrl}
              assessment={assessment}
              confirmed={state.confirmed}
              reason={state.reason}
              isSaving={isSaving}
              canSave={expiry !== undefined && Boolean(prepareSaveRequest(state))}
              alreadySaved={alreadySaved}
              saveError={state.saveError}
              reassessmentNotice={state.reassessmentNotice}
              onSave={() => void handleSave()}
              onConfirm={(checked) => dispatch({ type: 'set-confirmed', checked })}
              onReasonChange={(value) => dispatch({ type: 'set-reason', value })}
              onRetryAssessment={() => dispatch({ type: 'retry-assessment', version })}
            />
          </div>
        </div>

        <SavedLinksSection
          links={savedLinks}
          isLoading={links.isFetching}
          errorMessage={linksError?.message}
          canRetry={linksError?.retry}
          onRetry={() => void links.refetch()}
        />
      </main>
    </div>
  )
}
