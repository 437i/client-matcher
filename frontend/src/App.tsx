import { useEffect, useReducer, useRef, useState } from 'react'

import {
  useCrmClientSearch,
  useCreateLink,
  useLinkAssessment,
  useLinks,
  useSiteClientLookup,
} from '@/api/client'
import { ApiError, messageForError } from '@/api/errors'
import { StepSection } from '@/components/StepSection'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { CrmCandidates, type CrmCandidate } from '@/features/crm-search/CrmCandidates'
import { CrmSearchForm } from '@/features/crm-search/CrmSearchForm'
import { LinkReviewStep } from '@/features/link-review/LinkReviewStep'
import { SavedLinksSection } from '@/features/saved-links/SavedLinksSection'
import { SiteLookupStep } from '@/features/site-lookup/SiteLookupStep'
import {
  confirmationExpiry,
  currentSiteRecord,
  initialWorkflowState,
  isPairAlreadySaved,
  isPairCurrent,
  savedPairMessage,
  saveRequest,
  siteRecordMatches,
  staleNotice,
  workflowReducer,
  type SelectedCrmClient,
  type SiteRecord,
} from '@/lib/workflow'

const expiredNotice = 'Срок проверки истёк. Проверяем пару ещё раз.'
const reassessmentCodes = new Set([
  'assessment_expired',
  'assessment_stale',
  'invalid_assessment_token',
  'confirmation_required',
  'invalid_confirmation',
])

export default function App() {
  const [state, dispatch] = useReducer(workflowReducer, initialWorkflowState)
  const [{ query: submittedQuery, requestId: searchRequestId }, setSubmittedSearch] = useState({
    query: '',
    requestId: 0,
  })
  const searchRequestIdRef = useRef(0)
  const [queryInput, setQueryInput] = useState('')
  const assessmentVersionRef = useRef<number | undefined>(undefined)
  // Повторное нажатие не должно создавать вторую связь: пока запрос не
  // завершён, новые запросы не отправляются.
  const savingRef = useRef(false)
  // Идентификатор запроса поиска записи: он растёт при каждом поиске, поэтому
  // запоздавший ответ нельзя применить к текущему состоянию.
  const lookupRequestIdRef = useRef(0)
  // Поле поиска: на него возвращается фокус, когда выбирать клиента нечего.
  const searchInputRef = useRef<HTMLInputElement>(null)

  const search = useCrmClientSearch(submittedQuery, searchRequestId)
  const lookup = useSiteClientLookup()
  const { mutate: assessPair } = useLinkAssessment()
  const createLink = useCreateLink()
  const links = useLinks()

  const isSaving = createLink.isPending
  const isSearching = submittedQuery !== '' && search.isPending
  const isSearchLoading = isSearching || search.isFetching
  const isQueryStale = queryInput.trim() !== submittedQuery
  const hasSearchError = search.isError
  // Кандидатов для нового выбора показывает только завершившийся поиск.
  const candidates: CrmCandidate[] =
    isSearching || hasSearchError || isQueryStale ? [] : (search.data ?? [])
  const pairIsCurrent = isPairCurrent(state)
  const siteRecord = currentSiteRecord(state)
  const crmId = pairIsCurrent ? state.selected?.id.trim() : undefined
  const siteId = siteRecord?.id
  const canLookupSite = Boolean(state.selected || state.site.numberChanged)
  const version = state.version
  const expiry = confirmationExpiry(state.assessment)
  const notice = staleNotice(state)
  const successMessage = savedPairMessage(state)
  const pairAlreadySaved = isPairAlreadySaved(state)

  useEffect(() => {
    if (!crmId || !siteId || pairAlreadySaved || assessmentVersionRef.current === version) {
      return
    }
    // Повторный запуск эффекта не должен отправлять ещё одну проверку.
    assessmentVersionRef.current = version
    assessPair({ crm_id: crmId, site_id: siteId }, {
      onSuccess: (result) => {
        const { status } = result
        if (status === 'ready' || status === 'blocked') {
          dispatch({ type: 'assessment-finished', version, assessment: { status, result } })
          return
        }
        if (status === 'requires_confirmation') {
          const assessment = { status, result } as const
          const expiresAt = confirmationExpiry(assessment)
          if (expiresAt !== undefined && expiresAt > Date.now()) {
            dispatch({ type: 'assessment-finished', version, assessment })
            return
          }
        }
        dispatch({
          type: 'assessment-finished', version,
          assessment: { status: 'failed', message: 'Не удалось получить результат проверки. Повторите проверку пары.' },
        })
      },
      onError: (error) => {
        dispatch({
          type: 'assessment-finished', version,
          assessment: { status: 'failed', message: messageForError(error) },
        })
      },
    })
  }, [assessPair, crmId, siteId, pairAlreadySaved, version])

  useEffect(() => {
    if (expiry === undefined || isSaving || pairAlreadySaved) {
      return
    }
    const timer = window.setTimeout(() => {
      if (!savingRef.current) {
        dispatch({ type: 'retry-assessment', version, notice: expiredNotice })
      }
    }, Math.max(0, expiry - Date.now()))
    return () => window.clearTimeout(timer)
  }, [expiry, isSaving, pairAlreadySaved, version])

  const searchStatusText = getSearchStatusText({
    submittedQuery,
    isFetching: isSearchLoading,
    hasSearchError,
    foundCount: candidates.length,
    isQueryStale,
  })

  function handleQueryChange(value: string) {
    setQueryInput(value)
  }

  function handleSearch(query: string) {
    const trimmed = query.trim()
    if (trimmed === '' || (trimmed === submittedQuery && isSearching)) {
      return
    }

    setQueryInput(trimmed)
    dispatch({ type: 'crm-search-started' })
    const requestId = searchRequestIdRef.current + 1
    searchRequestIdRef.current = requestId
    setSubmittedSearch({ query: trimmed, requestId })
  }

  function handleSelectCrm(client: SelectedCrmClient) {
    // Пока идёт сохранение, менять клиента нельзя: запрос уходит с той парой,
    // которую сотрудник уже проверил.
    if (savingRef.current || isSaving || isSearching || isQueryStale || hasSearchError) {
      return
    }
    dispatch({ type: 'select-crm', client })
  }

  function handleStartChangingCrm() {
    if (savingRef.current || isSaving) {
      return
    }
    dispatch({ type: 'start-changing-crm' })
  }

  function handleSiteIdChange(value: string) {
    if (savingRef.current || isSaving) {
      return
    }
    dispatch({ type: 'change-site-id', value })
  }

  function handleSiteLookup() {
    // Пока идёт сохранение, поиск записи запускать нельзя: запрос уходит с той
    // парой, которую сотрудник уже проверил.
    if (savingRef.current || isSaving) {
      return
    }

    const siteId = state.siteIdInput.trim()
    if (!siteId || !canLookupSite || siteRecord || state.site.status === 'loading') {
      return
    }

    const requestId = lookupRequestIdRef.current + 1
    lookupRequestIdRef.current = requestId
    dispatch({ type: 'site-lookup-started', requestId })

    lookup.mutate(
      { siteId },
      {
        onSuccess: (record) => {
          if (!record) {
            dispatch({
              type: 'site-lookup-failed',
              requestId,
              message: 'Не удалось получить данные. Проверьте подключение и попробуйте ещё раз.',
            })
            return
          }

          const recordId = record.id?.trim() ?? ''
          if (recordId === '') {
            dispatch({
              type: 'site-lookup-failed',
              requestId,
              message:
                'Полученная запись без номера. Найдите запись на сайте заново и попробуйте ещё раз.',
            })
            return
          }
          if (!siteRecordMatches(siteId, recordId)) {
            dispatch({
              type: 'site-lookup-failed',
              requestId,
              message:
                'Полученная запись не соответствует введённому номеру. Найдите запись на сайте заново и попробуйте ещё раз.',
            })
            return
          }

          const siteRecord: SiteRecord = {
            id: recordId,
            shortName: record.short_name,
            lastName: record.last_name,
            birthday: record.birthday,
          }
          dispatch({ type: 'site-lookup-succeeded', requestId, siteId, record: siteRecord })
        },
        onError: (error: unknown) => {
          dispatch({ type: 'site-lookup-failed', requestId, message: messageForError(error) })
        },
      },
    )
  }

  function handleSave() {
    if (savingRef.current || isSaving) {
      return
    }
    const now = Date.now()
    if (expiry !== undefined && now >= expiry) {
      dispatch({ type: 'retry-assessment', version, notice: expiredNotice })
      return
    }
    const request = saveRequest(state, now)
    if (!request) {
      return
    }

    savingRef.current = true
    const pair = { crmId: request.crm_id, siteId: request.site_id }
    dispatch({ type: 'link-save-started' })
    createLink.mutate(request, {
      onSuccess: () => {
        dispatch({ type: 'link-saved', version, ...pair })
      },
      onError: (error) => {
        const failure = { type: 'link-save-failed', version, ...pair, message: messageForError(error) } as const
        if (error instanceof ApiError && reassessmentCodes.has(error.code)) {
          dispatch({
            ...failure,
            reassessmentNotice: error.code === 'assessment_expired'
              ? expiredNotice
              : 'Нужна новая проверка пары. Проверяем данные ещё раз.',
          })
          return
        }
        dispatch(failure)
      },
      onSettled: () => {
        savingRef.current = false
      },
    })
  }

  return (
    <div className="min-h-svh bg-background">
      <header className="border-b border-border bg-card">
        <div className="mx-auto w-full max-w-4xl px-4 py-6">
          <h1 className="text-2xl font-semibold text-foreground">
            Связать клиента с записью на сайте
          </h1>
          <p className="mt-2 text-base text-muted-foreground">
            Найдите человека в основной базе, затем найдите его запись на сайте и сохраните связь.
          </p>
        </div>
      </header>

      <main className="mx-auto flex w-full max-w-4xl flex-col gap-6 px-4 py-8">
        <StepSection
          step={1}
          title="Найдите человека в основной базе (CRM)"
          description="Основная база — это CRM, где ведётся список клиентов фонда."
        >
          <CrmSearchForm
            statusText={searchStatusText}
            errorMessage={
              hasSearchError ? 'Не удалось получить список клиентов. Попробуйте ещё раз.' : undefined
            }
            isLoading={isSearchLoading}
            inputRef={searchInputRef}
            onQueryChange={handleQueryChange}
            onSearch={handleSearch}
          />
        </StepSection>

        {state.previousSaveFailures.map(({ crmId, siteId }) => (
          <div key={JSON.stringify([crmId, siteId])} className="flex flex-col items-start gap-2">
            <Alert variant="destructive" className="border-destructive">
              <AlertTitle>Не удалось сохранить ранее отправленную пару</AlertTitle>
              <AlertDescription>
                Клиент основной базы № {crmId} и запись на сайте № {siteId}.
                Проверьте список сохранённых связей ниже. Если этой пары там нет,
                повторите поиск и проверку пары перед сохранением.
              </AlertDescription>
            </Alert>
            <Button
              type="button"
              variant="outline"
              aria-label={`Скрыть сообщение о паре № ${crmId} и № ${siteId}`}
              onClick={() => {
                dispatch({ type: 'dismiss-previous-save-failure', crmId, siteId })
                searchInputRef.current?.focus()
              }}
            >
              Скрыть сообщение
            </Button>
          </div>
        ))}

        <StepSection step={2} title="Выберите клиента">
          <CrmCandidates
            candidates={candidates}
            selected={state.selected}
            isChoosing={state.choosingCrm}
            isQueryStale={isQueryStale}
            isSaving={isSaving}
            searchInputRef={searchInputRef}
            onSelect={handleSelectCrm}
            onStartChanging={handleStartChangingCrm}
          />
        </StepSection>

        <StepSection
          step={3}
          title="Найдите его запись на сайте"
          description="Номер записи вы получаете, когда добавляете клиента на сайт."
        >
          <SiteLookupStep
            siteIdInput={state.siteIdInput}
            onSiteIdChange={handleSiteIdChange}
            onSubmit={handleSiteLookup}
            isLoading={state.site.status === 'loading'}
            isSaving={isSaving}
            record={siteRecord}
            errorMessage={state.site.status === 'failed' ? state.site.errorMessage : undefined}
            staleNotice={notice}
            canLookup={canLookupSite}
          />
        </StepSection>

        <StepSection step={4} title="Проверьте данные и сохраните связь">
          <LinkReviewStep
            crmClient={state.selected}
            siteRecord={siteRecord}
            assessment={state.assessment}
            reassessmentNotice={state.reassessmentNotice}
            confirmed={state.confirmed}
            reason={state.reason}
            onConfirm={(checked) => dispatch({ type: 'set-confirmed', checked })}
            onReasonChange={(value) => dispatch({ type: 'set-reason', value })}
            onRetryAssessment={() => dispatch({ type: 'retry-assessment', version })}
            isSaveEnabled={Boolean(saveRequest(state))}
            isAlreadySaved={pairAlreadySaved}
            isSaving={isSaving}
            onSave={handleSave}
            saveError={state.saveError}
            successMessage={successMessage}
          />
        </StepSection>

        <SavedLinksSection
          links={links.data}
          isLoading={links.isFetching}
          errorMessage={
            links.isError
              ? 'Не удалось получить список сохранённых связей. Попробуйте ещё раз.'
              : undefined
          }
          onRetry={() => void links.refetch()}
        />
      </main>
    </div>
  )
}

type SearchStatus = {
  submittedQuery: string
  isFetching: boolean
  hasSearchError: boolean
  foundCount: number
  isQueryStale: boolean
}

/**
 * Больше 50 совпадений backend не отдаёт (`GET /api/v1/crm-clients` в
 * `backend/openapi/swagger.yaml`: «Возвращает не более 50 записей»).
 * Об этом сотрудник должен знать: иначе он решит, что других клиентов нет.
 */
const crmSearchLimit = 50

function getSearchStatusText({
  submittedQuery,
  isFetching,
  hasSearchError,
  foundCount,
  isQueryStale,
}: SearchStatus): string {
  if (isFetching) {
    return 'Ищем клиентов…'
  }
  if (hasSearchError) {
    // Об ошибке сообщает отдельное оповещение — здесь она не выглядит как
    // пустой успешный поиск.
    return ''
  }
  if (submittedQuery === '') {
    return 'Здесь появятся найденные клиенты. Введите имя или фамилию выше и нажмите «Найти клиента».'
  }
  if (isQueryStale) {
    return 'Вы изменили условия поиска. Нажмите «Найти клиента», чтобы увидеть результаты.'
  }
  if (foundCount === 0) {
    return 'Никого не нашли. Проверьте написание и попробуйте ввести только фамилию или только имя.'
  }
  if (foundCount >= crmSearchLimit) {
    return `Найдено записей: ${foundCount}. Показаны первые ${crmSearchLimit} совпадений. Уточните фамилию или имя, чтобы найти нужного человека`
  }
  return `Найдено записей: ${foundCount}`
}
