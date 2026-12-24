import { useEffect, useRef } from 'react'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import type { OpenedCaseState } from '@/lib/workflow'
import { caseStateText, isCaseStale } from './casePresentation'

type OpenedCaseNoticeProps = {
  openedCase: OpenedCaseState
  disabled?: boolean
  isOpening?: boolean
  onRefresh: () => void
  onRetry?: () => void
  isRetrying?: boolean
  retryDisabled?: boolean
  retryNotice?: string | undefined
  retryError?: string | undefined
  refreshError?: string | undefined
}

export function OpenedCaseNotice({
  openedCase,
  disabled = false,
  isOpening = false,
  onRefresh,
  onRetry,
  isRetrying = false,
  retryDisabled = false,
  retryNotice,
  retryError,
  refreshError,
}: OpenedCaseNoticeProps) {
  const headingRef = useRef<HTMLHeadingElement>(null)
  const unavailableCandidates = openedCase.candidates.filter((candidate) => !candidate.crm).length
  const canRetry = Array.isArray(openedCase.allowedActions) && openedCase.allowedActions.includes('retry_search')

  useEffect(() => {
    headingRef.current?.focus()
  }, [openedCase.siteId])

  return (
    <Card className="gap-0 border-primary/40 py-0">
      <CardContent className="flex flex-col gap-2 py-4 text-base">
        <h2
          ref={headingRef}
          tabIndex={-1}
          className="rounded-sm text-lg font-semibold wrap-anywhere focus-visible:outline-2 focus-visible:outline-ring"
        >
          Открытое дело: запись на сайте № {openedCase.siteId}
        </h2>
        <p>{caseStateText(openedCase.state, openedCase.reasonCode)}</p>
        {openedCase.state === 'linked' && !openedCase.manualOnly ? (
          <p>Связь создана автоматически</p>
        ) : null}
        {openedCase.state === 'linked' && openedCase.linkedCrmId ? (
          <p>Связь создана с карточкой Bitrix № {openedCase.linkedCrmId}.</p>
        ) : null}
        {!openedCase.siteAvailable ? (
          <p>Запись сайта не найдена. Проверьте номер и попробуйте загрузить запись заново.</p>
        ) : null}
        {unavailableCandidates > 0 ? (
          <p>Часть карточек из списка сейчас недоступна. Можно найти нужную карточку вручную.</p>
        ) : null}
        {isCaseStale(openedCase.state) ? (
          <p>Если поиск ещё идёт, нажмите „Обновить“, чтобы получить новые результаты.</p>
        ) : null}
        {openedCase.manualOnly && openedCase.state !== 'linked' ? (
          <p>{canRetry
            ? 'Поиск по этому делу не запускается автоматически. Выберите карточку вручную или повторите поиск.'
            : 'Поиск по этому делу не запускается автоматически. Выберите карточку вручную.'}</p>
        ) : null}
        <div className="flex flex-wrap gap-2">
          <Button
            type="button"
            variant="outline"
            className="min-h-11 min-w-11 whitespace-normal text-base"
            disabled={disabled || isOpening}
            aria-label={`Обновить дело: запись на сайте № ${openedCase.siteId}`}
            onClick={onRefresh}
          >
            Обновить
          </Button>
          {canRetry && onRetry ? (
            <Button
              type="button"
              variant="outline"
              className="min-h-11 min-w-11 whitespace-normal text-base"
              disabled={disabled || isOpening || isRetrying || retryDisabled}
              aria-label={`Повторить поиск: запись на сайте № ${openedCase.siteId}`}
              onClick={onRetry}
            >
              {isRetrying ? 'Повторяем поиск…' : 'Повторить поиск'}
            </Button>
          ) : null}
        </div>
        {refreshError ? (
          <Alert variant="destructive" className="border-destructive text-base">
            <AlertDescription className="text-base">{refreshError}</AlertDescription>
            <div>
              <Button
                type="button"
                variant="outline"
                className="min-h-11 min-w-11 text-base"
                disabled={disabled || isOpening}
                onClick={onRefresh}
              >
                Повторить
              </Button>
            </div>
          </Alert>
        ) : null}
        {retryNotice ? (
          <p role="status" className="rounded-lg bg-success-surface p-3 text-success">
            {retryNotice}
          </p>
        ) : null}
        {retryError ? (
          <Alert variant="destructive" className="border-destructive text-base">
            <AlertDescription className="text-base">{retryError}</AlertDescription>
          </Alert>
        ) : null}
      </CardContent>
    </Card>
  )
}
