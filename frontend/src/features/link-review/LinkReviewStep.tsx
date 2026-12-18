import { useEffect, useId, useRef } from 'react'

import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { confirmationReasonError, type PairAssessment } from '@/lib/workflow'

const headings = {
  ready: 'Связь можно сохранить',
  requires_confirmation: 'Требуется подтверждение',
  blocked: 'Связь сохранить нельзя',
}

const fieldLabels = {
  first_name: 'имя', last_name: 'фамилия', full_name: 'полное имя', patronymic: 'отчество', birthday: 'дата рождения',
}

const checkMessages = {
  exact: 'совпадает.',
  normalized_match: 'совпадает.',
  alias_match: 'похоже, сверьте записи.',
  probable_match: 'похоже, сверьте записи.',
  mismatch: 'значения в записи сайта и в Bitrix различаются.',
  missing: 'не указано в одной из записей.',
}

const conflictMessages = {
  crm_title_uf_conflict: 'в карточке Bitrix указаны разные значения. Сверьте данные в карточке.',
  crm_title_uf_role_uncertain: 'по данным карточки Bitrix неясно, какая часть ФИО относится к этому полю. Сверьте данные в карточке.',
}

const blockedMessages: Record<string, string> = {
  crm_not_found: 'Карточки ребёнка больше нет в Bitrix. Выберите другого ребёнка.',
  site_not_found: 'Запись на сайте не найдена. Проверьте номер записи.',
  crm_already_linked: 'Карточка этого ребёнка уже связана с другой записью на сайте. Посмотрите список сохранённых связей — нужная связь, возможно, уже есть.',
  site_already_linked: 'Эта запись на сайте уже связана с другим ребёнком из Bitrix. Посмотрите список сохранённых связей — нужная связь, возможно, уже есть.',
}

const blockedFallback = 'Проверьте выбранные записи или сообщите администратору.'

export function LinkReviewStep({
  crmId, bitrixUrl, assessment, confirmed, reason, isSaving, canSave, alreadySaved, saveError, reassessmentNotice,
  onSave, onConfirm, onReasonChange, onRetryAssessment,
}: {
  crmId: string | undefined
  bitrixUrl: string | undefined
  assessment: PairAssessment | undefined
  confirmed: boolean
  reason: string
  isSaving: boolean
  canSave: boolean
  alreadySaved: boolean
  saveError: string | undefined
  reassessmentNotice: string | undefined
  onSave: () => void
  onConfirm: (checked: boolean) => void
  onReasonChange: (value: string) => void
  onRetryAssessment: () => void
}) {
  const headingId = useId()
  const blockedHeadingId = useId()
  const checkboxId = useId()
  const reasonId = useId()
  const reasonHintId = useId()
  const reasonErrorId = useId()
  const saveHintId = useId()
  const statusRef = useRef<HTMLDivElement>(null)
  const previousAssessmentStatus = useRef<PairAssessment['status'] | undefined>(undefined)

  useEffect(() => {
    if (crmId && previousAssessmentStatus.current === 'failed' && assessment === undefined) {
      statusRef.current?.focus()
    }
    previousAssessmentStatus.current = assessment?.status
  }, [assessment, crmId])

  const result = assessment?.status === 'failed' ? undefined : assessment?.result
  const matches: string[] = []
  const differences: string[] = []
  for (const { field, code } of result?.checks ?? []) {
    if (code === 'unstructured_site_name') {
      if (field === 'full_name') {
        differences.push('полное имя — на сайте записано в необычном виде. Сверьте обе записи целиком перед сохранением.')
      }
      continue
    }
    if (!field || !code || !Object.hasOwn(fieldLabels, field) || !Object.hasOwn(checkMessages, code)) continue
    if (field === 'full_name' && code === 'probable_match') {
      differences.push('полное имя — похоже, имя и фамилия записаны в другом порядке. Сверьте записи.')
      continue
    }
    if (field === 'full_name' && code === 'mismatch') {
      differences.push('полное имя — в карточке Bitrix есть слова, которых нет в записи сайта. Сверьте записи.')
      continue
    }
    if (field === 'full_name') continue
    const messages = code === 'exact' || code === 'normalized_match' ? matches : differences
    messages.push(fieldLabels[field] + ' — ' + checkMessages[code])
  }
  for (const { field, code } of result?.crm_name_conflicts ?? []) {
    if (!field || !code || !Object.hasOwn(fieldLabels, field) || !Object.hasOwn(conflictMessages, code)) continue
    differences.push(fieldLabels[field] + ' — ' + conflictMessages[code])
  }
  const reasons = (result?.blocked_reasons ?? []).map((code) =>
    Object.hasOwn(blockedMessages, code) ? blockedMessages[code] ?? blockedFallback : blockedFallback,
  )
  const reasonError = confirmationReasonError(reason)
  const saveHint = alreadySaved
    ? 'Эта пара уже сохранена. Повторно сохранять её не нужно.'
    : assessment?.status === 'requires_confirmation' && !confirmed
      ? 'Отметьте совпадение, чтобы сохранить связь.'
      : undefined

  return (
    <section aria-labelledby={headingId} hidden={!crmId}>
      <Card className="gap-0 py-0">
        <CardContent className="flex flex-col gap-3 py-4 text-base">
          <h2 id={headingId} className="text-lg font-semibold">Проверка выбранной пары</h2>
          <div ref={statusRef} role="status" aria-atomic="true" tabIndex={-1} className="empty:sr-only">
            {crmId && (!assessment ? <p>{reassessmentNotice ?? 'Проверяем пару…'}</p> : assessment.status !== 'failed' && (
              <>
                <h3 className="text-lg font-semibold">{alreadySaved ? 'Связь уже сохранена' : headings[assessment.status]}</h3>
                {!alreadySaved && assessment.status === 'ready' && <p>существенных расхождений в данных пары нет.</p>}
              </>
            ))}
          </div>
          {result && assessment?.status !== 'blocked' && matches.length > 0 && (
            <ul className="list-disc rounded-lg bg-success-surface p-3 pl-8 text-success">
              {[...new Set(matches)].map((message) => <li key={message}>{message}</li>)}
            </ul>
          )}
          {assessment?.status === 'requires_confirmation' && differences.length > 0 && (
            <ul className="list-disc rounded-lg bg-warning-surface p-3 pl-8 text-warning">
              {[...new Set(differences)].map((message) => <li key={message}>{message}</li>)}
            </ul>
          )}
          {assessment?.status === 'blocked' && (
            <div className="rounded-lg border border-destructive p-3 text-destructive">
              <h4 id={blockedHeadingId} className="font-semibold">Почему эту пару нельзя сохранить</h4>
              <ul aria-labelledby={blockedHeadingId} className="mt-2 list-disc pl-5">
                {(reasons.length ? [...new Set(reasons)] : [blockedFallback]).map((message) => (
                  <li key={message}>{message}</li>
                ))}
              </ul>
            </div>
          )}
          {assessment?.status === 'failed' && (
            <>
              <Alert variant="destructive" className="border-destructive text-base">{assessment.message}</Alert>
              <Button type="button" onClick={onRetryAssessment} className="w-fit max-w-full whitespace-normal text-base">
                Повторить проверку пары
              </Button>
            </>
          )}
          {crmId && bitrixUrl?.startsWith('https://') && (
            <a
              href={bitrixUrl}
              target="_blank"
              rel="noopener noreferrer"
              aria-label={'Карточка в Bitrix № ' + crmId + ' (новая вкладка)'}
              className="inline-flex min-h-11 w-fit items-center rounded-sm text-primary underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-ring"
            >
              Карточка в Bitrix
            </a>
          )}
          {saveError && (
            <Alert variant="destructive" className="border-destructive text-base">{saveError}</Alert>
          )}
          {assessment && assessment.status !== 'failed' && (
            <form className="flex flex-col gap-3" aria-labelledby={headingId} onSubmit={(event) => {
              event.preventDefault()
              onSave()
            }}>
              {assessment.status === 'requires_confirmation' && (
                <>
                  <div className="flex items-center gap-3">
                    <input
                      type="checkbox"
                      id={checkboxId}
                      name="confirmed"
                      required
                      checked={confirmed}
                      disabled={isSaving}
                      onChange={(event) => onConfirm(event.target.checked)}
                      className="size-5 shrink-0 accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                    />
                    <label htmlFor={checkboxId} className="flex min-h-11 items-center font-medium">
                      Подтверждаю, что это один и тот же человек
                    </label>
                  </div>
                  <div className="flex flex-col gap-1">
                    <label htmlFor={reasonId} className="font-medium">Причина подтверждения</label>
                    <p id={reasonHintId} className="text-sm text-muted-foreground">
                      Необязательно. До 1000 символов.
                    </p>
                    <textarea
                      id={reasonId}
                      name="reason"
                      rows={3}
                      value={reason}
                      disabled={isSaving}
                      onChange={(event) => onReasonChange(event.target.value)}
                      aria-invalid={Boolean(reasonError)}
                      aria-describedby={reasonError ? reasonHintId + ' ' + reasonErrorId : reasonHintId}
                      className="min-h-11 w-full resize-y rounded-lg border border-input bg-background px-3 py-2 text-base focus-visible:outline-2 focus-visible:outline-ring aria-invalid:border-destructive disabled:opacity-50"
                    />
                    <p id={reasonErrorId} role="alert" className="text-sm font-medium text-destructive empty:sr-only">{reasonError}</p>
                  </div>
                </>
              )}
              <Button
                type="submit"
                disabled={isSaving || !canSave}
                aria-describedby={saveHintId}
                className="w-fit max-w-full whitespace-normal text-base"
              >
                {isSaving ? 'Сохраняем связь…' : 'Сохранить связь'}
              </Button>
              <p id={saveHintId} className="text-base text-muted-foreground empty:sr-only">{saveHint}</p>
            </form>
          )}
        </CardContent>
      </Card>
    </section>
  )
}
