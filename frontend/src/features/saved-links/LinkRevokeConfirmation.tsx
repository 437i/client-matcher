import { useEffect, useId, useRef } from 'react'

import type { Link } from '@/api/client'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { TableCell, TableRow } from '@/components/ui/table'
import { correctionCommentError } from '@/lib/workflow'

type LinkRevokeConfirmationProps = {
  link: Link
  comment: string
  onCommentChange: (value: string) => void
  pending: boolean
  disabled?: boolean
  correctionUnavailable?: boolean
  errorMessage?: string | undefined
  onConfirm: () => void
  onCancel: () => void
}

export function LinkRevokeConfirmation({
  link,
  comment,
  onCommentChange,
  pending,
  disabled = false,
  correctionUnavailable = false,
  errorMessage,
  onConfirm,
  onCancel,
}: LinkRevokeConfirmationProps) {
  const headingId = useId()
  const commentId = useId()
  const hintId = useId()
  const errorId = useId()
  const cancelRef = useRef<HTMLButtonElement>(null)
  const errorRef = useRef<HTMLDivElement>(null)
  const commentError = correctionCommentError(comment)
  const crmId = link.crm_id ?? '—'
  const siteId = link.site_id ?? '—'

  useEffect(() => {
    cancelRef.current?.focus()
  }, [])

  useEffect(() => {
    if (errorMessage && !correctionUnavailable) errorRef.current?.focus()
  }, [errorMessage, correctionUnavailable])

  useEffect(() => {
    if (correctionUnavailable) cancelRef.current?.focus()
  }, [correctionUnavailable])

  function handleCancel() {
    if (pending) return
    onCancel()
  }

  return (
    <TableRow className="border-b">
      <TableCell colSpan={6} className="p-0 align-top whitespace-normal">
        <div
          role="group"
          aria-labelledby={headingId}
          className="flex flex-col gap-2 rounded-md border border-destructive/40 bg-card p-3 text-base"
          onKeyDown={(event) => {
            if (event.key === 'Escape') {
              event.preventDefault()
              event.stopPropagation()
              handleCancel()
            }
          }}
        >
          <p id={headingId} className="font-semibold">Отменить связь?</p>
          <p>
            Связь между карточкой Bitrix № {crmId} и записью на сайте № {siteId} будет отменена.
            Номера освободятся — их можно будет связать заново или с другими записями.
            Автоматически эта пара больше не создаётся.
          </p>
          <div className="flex flex-col gap-1">
            <label htmlFor={commentId} className="font-medium">Комментарий к отмене</label>
            <p id={hintId} className="text-sm text-muted-foreground">
              Необязательно. До 1000 символов.
            </p>
            <textarea
              id={commentId}
              name="revoke-comment"
              rows={3}
              value={comment}
              disabled={pending || disabled}
              onChange={(event) => onCommentChange(event.target.value)}
              aria-invalid={Boolean(commentError)}
              aria-describedby={commentError ? hintId + ' ' + errorId : hintId}
              className="min-h-11 w-full resize-y rounded-lg border border-input bg-background px-3 py-2 text-base focus-visible:outline-2 focus-visible:outline-ring aria-invalid:border-destructive disabled:opacity-50"
            />
            <p id={errorId} role="alert" className="text-sm font-medium text-destructive empty:sr-only">{commentError}</p>
          </div>
          {errorMessage && !correctionUnavailable ? (
            <Alert
              ref={errorRef}
              variant="destructive"
              tabIndex={-1}
              className="border-destructive text-base focus-visible:outline-2 focus-visible:outline-ring"
            >
              {errorMessage}
            </Alert>
          ) : null}
          <div className="flex flex-wrap gap-2">
            {!correctionUnavailable ? (
              <Button
                type="button"
                variant="destructive"
                className="min-h-11 min-w-11 whitespace-normal text-base"
                disabled={pending || disabled || Boolean(commentError)}
                onClick={() => {
                  if (pending || disabled || correctionCommentError(comment)) return
                  onConfirm()
                }}
              >
                {pending ? 'Отменяем связь…' : 'Отменить связь'}
              </Button>
            ) : null}
            <Button
              ref={cancelRef}
              type="button"
              variant="outline"
              className="min-h-11 min-w-11 whitespace-normal text-base"
              disabled={pending || disabled}
              onClick={handleCancel}
            >
              Оставить связь
            </Button>
          </div>
        </div>
      </TableCell>
    </TableRow>
  )
}
