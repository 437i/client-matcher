import { useId, useState } from 'react'

import { type CaseScope, type MatchingCase, useMatchingCasesPages } from '@/api/client'
import { messageForMatchingCasesError } from '@/api/errors'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import type { OpenedCaseState } from '@/lib/workflow'
import { MatchingCaseItem } from './MatchingCaseItem'

const CASES_PAGE_SIZE = 50

type MatchingCasesSectionProps = {
  openedCase: OpenedCaseState | undefined
  hasDraft: boolean
  disabled: boolean
  isOpening: boolean
  openError: string | undefined
  onRetryOpen: () => void
  onOpenCase: (siteId: string) => void
  onRetryCase: (item: MatchingCase) => void
  retryingSiteId: string | null
  retryNotice: { siteId: string; message: string } | undefined
  retryFailure: { siteId: string; message: string } | undefined
}

const groups: { scope: CaseScope; title: string; empty: string; retryLabel: string }[] = [
  {
    scope: 'open',
    title: 'Требуют внимания',
    empty: 'Пока нет дел, требующих внимания.',
    retryLabel: 'Повторить загрузку: Требуют внимания',
  },
  {
    scope: 'closed',
    title: 'Связи созданы',
    empty: 'Пока нет созданных связей.',
    retryLabel: 'Повторить загрузку: Связи созданы',
  },
]

type SharedCaseProps = Pick<
  MatchingCasesSectionProps,
  'openedCase' | 'disabled' | 'onRetryCase' | 'retryingSiteId' | 'retryNotice' | 'retryFailure'
> & {
  confirmingSiteId: string | null
  requestOpen: (item: MatchingCase) => void
  confirmOpen: (item: MatchingCase) => void
  cancelOpen: () => void
}

export function MatchingCasesSection({
  openedCase,
  hasDraft,
  disabled,
  isOpening,
  openError,
  onRetryOpen,
  onOpenCase,
  onRetryCase,
  retryingSiteId,
  retryNotice,
  retryFailure,
}: MatchingCasesSectionProps) {
  const headingId = useId()
  const [confirmingSiteId, setConfirmingSiteId] = useState<string | null>(null)

  function requestOpen(item: MatchingCase) {
    if (hasDraft && openedCase?.siteId !== item.site_id) {
      setConfirmingSiteId(item.site_id)
      return
    }
    onOpenCase(item.site_id)
  }

  return (
    <section aria-labelledby={headingId} className="min-w-0">
      <Card className="gap-0 py-0">
        <CardContent className="flex flex-col gap-4 py-6">
          <h2 id={headingId} className="text-lg font-semibold text-foreground">
            Результаты и дела на проверке
          </h2>
          <p role="status" className="text-base text-muted-foreground empty:sr-only">
            {isOpening ? 'Открываем дело…' : ''}
          </p>
          {openError ? (
            <Alert variant="destructive" className="border-destructive text-base">
              <AlertDescription className="text-base">{openError}</AlertDescription>
              <div>
                <Button
                  type="button"
                  variant="outline"
                  className="min-h-11 min-w-11 text-base"
                  onClick={onRetryOpen}
                >
                  Повторить
                </Button>
              </div>
            </Alert>
          ) : null}
          {groups.map((group) => (
            <CaseGroup
              key={group.scope}
              {...group}
              openedCase={openedCase}
              disabled={disabled || isOpening}
              onRetryCase={onRetryCase}
              retryingSiteId={retryingSiteId}
              retryNotice={retryNotice}
              retryFailure={retryFailure}
              confirmingSiteId={confirmingSiteId}
              requestOpen={requestOpen}
              confirmOpen={(item) => {
                setConfirmingSiteId(null)
                onOpenCase(item.site_id)
              }}
              cancelOpen={() => setConfirmingSiteId(null)}
            />
          ))}
        </CardContent>
      </Card>
    </section>
  )
}

function CaseGroup({
  scope,
  title,
  empty,
  retryLabel,
  openedCase,
  disabled,
  onRetryCase,
  retryingSiteId,
  retryNotice,
  retryFailure,
  confirmingSiteId,
  requestOpen,
  confirmOpen,
  cancelOpen,
}: SharedCaseProps & { scope: CaseScope; title: string; empty: string; retryLabel: string }) {
  const headingId = useId()
  const query = useMatchingCasesPages({ scope, limit: CASES_PAGE_SIZE })
  const items = (query.data?.pages.flatMap((page) => page.items) ?? [])
    .filter((item, index, all) => all.findIndex((other) => other.site_id === item.site_id) === index)
  const hasItems = items.length > 0
  const error = query.isError ? messageForMatchingCasesError(query.error) : undefined
  const errorMessage = error
    ? query.isFetchNextPageError
      ? 'Не удалось загрузить следующие дела. Попробуйте ещё раз.'
      : hasItems
        ? 'Не удалось обновить список дел. Загруженные дела остаются в списке.'
        : error.message
    : undefined
  const showLoading = query.isPending
  const showRefresh = !showLoading && query.isFetching && !query.isFetchingNextPage

  function retry() {
    if (query.isFetchNextPageError) {
      void query.fetchNextPage()
    } else {
      void query.refetch()
    }
  }

  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-2">
      <h3 id={headingId} className="text-base font-semibold">{title}</h3>
      <p role="status" className="text-base text-muted-foreground empty:sr-only">
        {showLoading ? 'Загружаем дела…' : showRefresh ? 'Обновляем список дел…' : ''}
      </p>
      {errorMessage ? (
        <Alert variant="destructive" className="border-destructive text-base">
          <AlertDescription className="text-base">{errorMessage}</AlertDescription>
          {error?.retry ? (
            <div>
              <Button
                type="button"
                variant="outline"
                className="min-h-11 min-w-11 text-base"
                aria-label={retryLabel}
                onClick={retry}
              >
                Повторить
              </Button>
            </div>
          ) : null}
        </Alert>
      ) : null}
      {!query.isPending && !error && !hasItems ? (
        <p className="text-base text-muted-foreground">{empty}</p>
      ) : null}
      {hasItems ? (
        <ul role="list" className="flex flex-col gap-2">
          {items.map((item) => (
            <li key={item.site_id}>
              <MatchingCaseItem
                item={item}
                isOpened={openedCase?.siteId === item.site_id}
                isConfirming={confirmingSiteId === item.site_id}
                isRetrying={retryingSiteId === item.site_id}
                disabled={disabled || retryingSiteId !== null}
                retryNotice={retryNotice?.siteId === item.site_id && openedCase?.siteId !== item.site_id
                  ? retryNotice.message
                  : undefined}
                retryError={retryFailure?.siteId === item.site_id && openedCase?.siteId !== item.site_id
                  ? retryFailure.message
                  : undefined}
                onOpen={() => requestOpen(item)}
                onConfirmOpen={() => confirmOpen(item)}
                onCancelOpen={cancelOpen}
                onRetry={() => onRetryCase(item)}
              />
            </li>
          ))}
        </ul>
      ) : null}
      {query.hasNextPage ? (
        <div>
          <Button
            type="button"
            variant="outline"
            className="min-h-11 min-w-11 whitespace-normal text-base"
            disabled={query.isFetchingNextPage}
            aria-label={`Показать ещё: ${title}`}
            onClick={() => void query.fetchNextPage()}
          >
            {query.isFetchingNextPage ? 'Загружаем…' : 'Показать ещё'}
          </Button>
        </div>
      ) : null}
    </section>
  )
}
