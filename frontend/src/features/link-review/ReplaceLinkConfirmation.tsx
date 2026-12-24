import { useEffect, useId, useRef } from 'react'

import { Button } from '@/components/ui/button'
import { correctionCommentError } from '@/lib/workflow'

type ReplaceLinkConfirmationProps = {
  oldCrmId: string
  oldSiteId: string
  newCrmId: string
  newSiteId: string
  comment: string
  onCommentChange: (value: string) => void
  pending: boolean
  disabled?: boolean
  canConfirm: boolean
  onConfirm: () => void
  onCancel: () => void
}

export function ReplaceLinkConfirmation({
  oldCrmId,
  oldSiteId,
  newCrmId,
  newSiteId,
  comment,
  onCommentChange,
  pending,
  disabled = false,
  canConfirm,
  onConfirm,
  onCancel,
}: ReplaceLinkConfirmationProps) {
  const headingId = useId()
  const commentId = useId()
  const hintId = useId()
  const errorId = useId()
  const cancelRef = useRef<HTMLButtonElement>(null)
  const commentError = correctionCommentError(comment)
  const locked = pending || disabled

  useEffect(() => {
    cancelRef.current?.focus()
  }, [])

  function handleCancel() {
    if (locked) return
    onCancel()
  }

  return (
    <div
      role="group"
      aria-labelledby={headingId}
      className="flex flex-col gap-2 rounded-md border border-amber-700/40 bg-amber-50 p-3 text-base text-amber-950"
      onKeyDown={(event) => {
        if (event.key === 'Escape') {
          event.preventDefault()
          event.stopPropagation()
          handleCancel()
        }
      }}
    >
      <p id={headingId} className="font-semibold">Заменить связь?</p>
      <p>
        Связь между карточкой Bitrix № {oldCrmId} и записью на сайте № {oldSiteId} будет отменена.
        Вместо неё сохранится связь между карточкой Bitrix № {newCrmId} и записью на сайте № {newSiteId}.
      </p>
      <p>
        Пока вы не подтвердите замену, прежняя связь остаётся действующей.
        Если замена не получится, прежняя связь тоже останется.
      </p>
      <p>Старые номера освободятся; автоматически прежняя пара больше не создаётся.</p>
      <div className="flex flex-col gap-1">
        <label htmlFor={commentId} className="font-medium">Комментарий к исправлению</label>
        <p id={hintId} className="text-sm text-muted-foreground">
          Необязательно. До 1000 символов.
        </p>
        <textarea
          id={commentId}
          name="replacement-comment"
          rows={3}
          value={comment}
          disabled={locked}
          onChange={(event) => onCommentChange(event.target.value)}
          aria-invalid={Boolean(commentError)}
          aria-describedby={commentError ? hintId + ' ' + errorId : hintId}
          className="min-h-11 w-full resize-y rounded-lg border border-input bg-background px-3 py-2 text-base focus-visible:outline-2 focus-visible:outline-ring aria-invalid:border-destructive disabled:opacity-50"
        />
        <p id={errorId} role="alert" className="text-sm font-medium text-destructive empty:sr-only">
          {commentError}
        </p>
      </div>
      <div className="flex flex-wrap gap-2">
        <Button
          type="button"
          className="min-h-11 min-w-11 whitespace-normal text-base"
          disabled={pending || disabled || !canConfirm || Boolean(commentError)}
          onClick={() => {
            if (pending || disabled || !canConfirm || correctionCommentError(comment)) return
            onConfirm()
          }}
        >
          {pending ? 'Заменяем связь…' : 'Заменить связь'}
        </Button>
        <Button
          ref={cancelRef}
          type="button"
          variant="outline"
          className="min-h-11 min-w-11 whitespace-normal text-base"
          disabled={locked}
          onClick={handleCancel}
        >
          Оставить как есть
        </Button>
      </div>
    </div>
  )
}
