import { useReducer, useRef } from 'react'

import { useLinks, useSiteCandidates, useSiteClientLookup } from '@/api/client'
import { ApiError, messageForCandidateSearchError, messageForError } from '@/api/errors'
import { CrmCandidates } from '@/features/crm-search/CrmCandidates'
import { SavedLinksSection } from '@/features/saved-links/SavedLinksSection'
import { SiteLookupStep } from '@/features/site-lookup/SiteLookupStep'
import { initialWorkflowState, workflowReducer } from '@/lib/workflow'

export default function App() {
  const [state, dispatch] = useReducer(workflowReducer, initialWorkflowState)
  const nextRequestId = useRef(0)
  const pendingRequestId = useRef<number | undefined>(undefined)
  const siteInputRef = useRef<HTMLInputElement>(null)
  const search = useSiteCandidates()
  const lookup = useSiteClientLookup()
  const links = useLinks()

  function handleSiteIdChange(value: string) {
    if (value.trim() !== state.siteIdInput.trim()) {
      pendingRequestId.current = undefined
    }
    dispatch({ type: 'change-site-id', value })
  }

  async function handleSiteLookup() {
    if (pendingRequestId.current !== undefined) return

    const siteId = state.siteIdInput.trim()
    const requestId = ++nextRequestId.current
    pendingRequestId.current = requestId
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

  return (
    <div className="min-h-svh bg-background">
      <header className="border-b border-border bg-card">
        <div className="mx-auto w-full max-w-4xl px-4 py-6">
          <h1 className="text-2xl font-semibold text-foreground">
            Связать клиента с записью на сайте
          </h1>
        </div>
      </header>

      <main className="mx-auto flex w-full max-w-4xl flex-col gap-6 px-4 py-8">
        <div className="site-workspace">
          <SiteLookupStep
            siteIdInput={state.siteIdInput}
            site={state.site}
            inputRef={siteInputRef}
            onSiteIdChange={handleSiteIdChange}
            onSubmit={() => void handleSiteLookup()}
          />
          <CrmCandidates
            result={state.site.result}
            candidateError={state.site.candidateError}
            selected={state.selected}
            isChoosing={state.choosingCrm}
            siteInputRef={siteInputRef}
            onSelect={(client) => dispatch({ type: 'select-crm', client })}
            onStartChanging={() => dispatch({ type: 'start-changing-crm' })}
          />
        </div>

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
