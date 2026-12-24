import { useEffect, useId, useRef } from 'react'

import type { MatchingCase } from '@/api/client'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { formatLinkDateTime } from '@/lib/format'
import { canRetryCase, caseCandidatesText, caseStateText } from './casePresentation'

type MatchingCaseItemProps = {
  item: MatchingCase
  isOpened: boolean
  isConfirming: boolean
  isRetrying: boolean
  disabled: boolean
  retryNotice?: string | undefined
  retryError?: string | undefined
  onOpen: () => void
  onConfirmOpen: () => void
  onCancelOpen: () => void
  onRetry: () => void
}

export function MatchingCaseItem({
  item,
  isOpened,
  isConfirming,
  isRetrying,
  disabled,
  retryNotice,
  retryError,
  onOpen,
  onConfirmOpen,
  onCancelOpen,
  onRetry,
}: MatchingCaseItemProps) {
  const titleId = useId()
  const confirmHeadingId = useId()
  const openRef = useRef<HTMLButtonElement>(null)
  const cancelRef = useRef<HTMLButtonElement>(null)
  const candidatesText = caseCandidatesText(item.candidate_count)

  useEffect(() => {
    if (isConfirming) {
      cancelRef.current?.focus()
    }
  }, [isConfirming])

  function handleCancel() {
    onCancelOpen()
    openRef.current?.focus()
  }

  return (
    <article aria-labelledby={titleId} className="flex flex-col gap-3 rounded-lg border border-border bg-background p-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="flex min-w-0 flex-col gap-1">
          <h4 id={titleId} className="text-base font-semibold wrap-anywhere">
            Запись на сайте № {item.site_id}
          </h4>
          <p className="text-base font-medium">{caseStateText(item.state, item.reason_code)}</p>
          {item.state === 'linked' && !item.manual_only ? (
            <p className="text-base">Связь создана автоматически</p>
          ) : null}
          {candidatesText ? <p className="text-base">{candidatesText}</p> : null}
          {item.state === 'linked' && item.linked_crm_id ? (
            <p className="text-base">Карточка Bitrix № {item.linked_crm_id}</p>
          ) : null}
          <p className="text-sm text-muted-foreground">
            Обновлено: {formatLinkDateTime(item.updated_at)}
          </p>
          {isOpened ? <p className="text-sm text-muted-foreground">Это дело сейчас открыто.</p> : null}
        </div>
        <div className="flex min-w-0 flex-wrap gap-2 sm:shrink-0">
          <Button
            ref={openRef}
            type="button"
            variant={isOpened ? 'outline' : 'secondary'}
            className="min-h-11 min-w-11 text-base"
            disabled={disabled}
            aria-label={isOpened
              ? `Обновить дело: запись на сайте № ${item.site_id}`
              : `Открыть: запись на сайте № ${item.site_id}`}
            onClick={onOpen}
          >
            {isOpened ? 'Обновить' : 'Открыть'}
          </Button>
          {!isOpened && canRetryCase(item) ? (
            <Button
              type="button"
              variant="outline"
              className="min-h-11 min-w-11 whitespace-normal text-base"
              disabled={disabled || isRetrying}
              aria-label={`Повторить поиск: запись на сайте № ${item.site_id}`}
              onClick={onRetry}
            >
              {isRetrying ? 'Повторяем поиск…' : 'Повторить поиск'}
            </Button>
          ) : null}
        </div>
      </div>

      {isConfirming ? (
        <div
          role="group"
          aria-labelledby={confirmHeadingId}
          className="flex flex-col gap-2 rounded-md border border-amber-700/40 bg-amber-50 p-3 text-amber-950"
          onKeyDown={(event) => {
            if (event.key === 'Escape') {
              event.preventDefault()
              event.stopPropagation()
              handleCancel()
            }
          }}
        >
          <p id={confirmHeadingId} className="font-medium">
            Открыть это дело вместо текущей работы?
          </p>
          <p>Введённые данные и выбранная карточка текущего поиска будут заменены.</p>
          <div className="flex flex-wrap gap-2">
            <Button
              type="button"
              className="min-h-11 min-w-11 whitespace-normal text-base"
              onClick={() => {
                openRef.current?.focus()
                onConfirmOpen()
              }}
            >
              Открыть дело
            </Button>
            <Button
              ref={cancelRef}
              type="button"
              variant="outline"
              className="min-h-11 min-w-11 whitespace-normal text-base"
              onClick={handleCancel}
            >
              Оставить текущую работу
            </Button>
          </div>
        </div>
      ) : null}

      {retryNotice ? (
        <p role="status" className="rounded-lg bg-success-surface p-3 text-base text-success">
          {retryNotice}
        </p>
      ) : null}

      {retryError ? (
        <Alert variant="destructive" className="border-destructive text-base">
          <AlertDescription className="text-base">{retryError}</AlertDescription>
        </Alert>
      ) : null}
    </article>
  )
}
