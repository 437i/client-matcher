import { useId } from 'react'

import type { Assessment } from '@/api/client'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { formatCalendarDate, fieldText } from '@/lib/format'
import type { PairAssessment, SelectedCrmClient, SiteRecord } from '@/lib/workflow'

type LinkReviewStepProps = {
  crmClient?: SelectedCrmClient | undefined
  siteRecord?: SiteRecord | undefined
  assessment?: PairAssessment | undefined
  reassessmentNotice?: string | undefined
  confirmed: boolean
  reason: string
  onConfirm: (checked: boolean) => void
  onReasonChange: (value: string) => void
  onRetryAssessment: () => void
  isSaveEnabled: boolean
  /** Пара уже сохранена — повторно сохранять её нельзя. */
  isAlreadySaved: boolean
  isSaving: boolean
  onSave: () => void
  /** Текст ошибки сохранения. */
  saveError?: string | undefined
  /** Текст подтверждения сохранённой пары. */
  successMessage?: string | undefined
}

/**
 * Шаг 4: сверка обеих записей и явное сохранение связи.
 * Связь создаётся только по нажатию кнопки — автоматического сохранения нет.
 */
export function LinkReviewStep({
  crmClient,
  siteRecord,
  assessment,
  reassessmentNotice,
  confirmed,
  reason,
  onConfirm,
  onReasonChange,
  onRetryAssessment,
  isSaveEnabled,
  isAlreadySaved,
  isSaving,
  onSave,
  saveError,
  successMessage,
}: LinkReviewStepProps) {
  const confirmationId = useId()
  const reasonId = useId()
  const reasonHintId = useId()
  const reasonErrorId = useId()
  const blockedHeadingId = useId()
  const reasonTooLong = Array.from(reason.trim()).length > 1000
  const assessmentStatus = !crmClient || !siteRecord || isAlreadySaved ? '' :
    !assessment ? (reassessmentNotice ?? 'Проверяем пару…') :
    assessment.status === 'ready' ? 'Проверка пройдена. Сверьте записи и сохраните связь.' :
    assessment.status === 'requires_confirmation' ? 'Сверьте данные. Для сохранения подтвердите, что обе записи относятся к одному человеку.' :
    assessment.status === 'blocked' ? 'Эту пару нельзя сохранить.' : ''
  const crmId = crmClient?.id?.trim() ?? ''
  const siteId = siteRecord?.id?.trim() ?? ''

  return (
    <div className="flex flex-col gap-4">
      <Card className="gap-0 py-0">
        <CardContent className="flex flex-col gap-4 py-4">
          <h3 className="text-base font-semibold text-foreground">Проверьте данные</h3>

          <div className="grid gap-4 md:grid-cols-2">
            <div className="flex flex-col gap-2 rounded-lg border border-border p-4">
              <Badge variant="secondary" className="w-fit">
                Основная база (CRM)
              </Badge>
              <p className="text-base font-semibold text-foreground">
                {fieldText(crmClient?.fullName)}
              </p>
              <dl className="flex flex-col gap-1 text-sm">
                <div className="flex flex-wrap gap-x-2">
                  <dt className="text-muted-foreground">Дата рождения:</dt>
                  <dd className="text-foreground">{formatCalendarDate(crmClient?.birthday)}</dd>
                </div>
                <div className="flex flex-wrap gap-x-2">
                  <dt className="text-muted-foreground">Организация:</dt>
                  <dd className="text-foreground">{fieldText(crmClient?.clinic)}</dd>
                </div>
                <div className="flex flex-wrap gap-x-2">
                  <dt className="text-muted-foreground">Номер в основной базе:</dt>
                  <dd className="text-foreground">{fieldText(crmId)}</dd>
                </div>
              </dl>
            </div>

            <div className="flex flex-col gap-2 rounded-lg border border-border p-4">
              <Badge variant="secondary" className="w-fit">
                База сайта
              </Badge>
              <p className="text-base font-semibold text-foreground">
                {fieldText(siteRecord?.shortName)} {fieldText(siteRecord?.lastName)}
              </p>
              <dl className="flex flex-col gap-1 text-sm">
                <div className="flex flex-wrap gap-x-2">
                  <dt className="text-muted-foreground">Дата рождения:</dt>
                  <dd className="text-foreground">{formatCalendarDate(siteRecord?.birthday)}</dd>
                </div>
                <div className="flex flex-wrap gap-x-2">
                  <dt className="text-muted-foreground">Номер записи на сайте:</dt>
                  <dd className="text-foreground">{fieldText(siteId)}</dd>
                </div>
              </dl>
            </div>
          </div>
        </CardContent>
      </Card>

      <div className="flex flex-col gap-3">
        <div role="status" aria-atomic="true" className={assessmentStatus ? 'text-base' : 'sr-only'}>
          {!isAlreadySaved && assessment?.status === 'blocked' ? (
            <>
              <h4 id={blockedHeadingId} className="font-semibold">Почему эту пару нельзя сохранить</h4>
              <ul aria-labelledby={blockedHeadingId} className="mt-2 list-disc pl-5">
                {blockedMessages(assessment.result).map((message) => <li key={message}>{message}</li>)}
              </ul>
            </>
          ) : assessmentStatus}
        </div>
        {!isAlreadySaved && assessment?.status === 'failed' ? (
          <div className="flex flex-col items-start gap-3">
            <Alert variant="destructive"><AlertDescription>{assessment.message}</AlertDescription></Alert>
            <Button type="button" onClick={onRetryAssessment}>Повторить проверку пары</Button>
          </div>
        ) : null}
        {!isAlreadySaved && assessment?.status === 'requires_confirmation' ? (
          <>
            <AssessmentDifferences result={assessment.result} />
            <fieldset disabled={isSaving} className="flex flex-col gap-3">
              <legend className="sr-only">Подтверждение связи</legend>
              <div className="flex min-h-11 items-center gap-3">
                <input id={confirmationId} type="checkbox" checked={confirmed}
                  onChange={(event) => onConfirm(event.target.checked)}
                  className="size-5 shrink-0 accent-primary focus-visible:outline-2 focus-visible:outline-offset-2" />
                <label htmlFor={confirmationId} className="flex min-h-11 items-center">
                  Подтверждаю, что это один и тот же человек
                </label>
              </div>
              <div className="flex flex-col gap-2">
                <label htmlFor={reasonId} className="font-medium">Причина подтверждения</label>
                <p id={reasonHintId} className="text-sm text-muted-foreground">
                  Кратко объясните, по чему вы убедились, что это один человек. Не указывайте имена и даты рождения. До 1000 символов.
                </p>
                <textarea id={reasonId} value={reason} required
                  onChange={(event) => onReasonChange(event.target.value)}
                  aria-describedby={reasonTooLong ? reasonHintId + ' ' + reasonErrorId : reasonHintId} aria-invalid={reasonTooLong || undefined}
                  className="min-h-24 w-full rounded-md border border-input bg-background p-3 text-base focus-visible:outline-2 focus-visible:outline-offset-2" />
                {reasonTooLong ? <p id={reasonErrorId} role="alert">Сократите причину до 1000 символов.</p> : null}
              </div>
            </fieldset>
          </>
        ) : null}
        <div className="flex flex-wrap items-center gap-3">
          <Button type="button" disabled={!isSaveEnabled || isSaving} onClick={onSave}>
            {isSaving ? 'Сохраняем связь…' : 'Сохранить связь'}
          </Button>
          {isSaveEnabled && !successMessage && !saveError ? (
            <p className="text-sm text-muted-foreground">
              Связь сохранится и появится в списке сохранённых связей ниже.
            </p>
          ) : null}
        </div>

        {isAlreadySaved || !crmClient || !siteRecord ? (
          <p className="text-sm text-muted-foreground">
            {isAlreadySaved
              ? 'Эта связь уже сохранена. Повторно сохранять её не нужно.'
              : crmClient ? 'Сначала найдите запись на сайте — без неё сохранить связь нельзя.'
                : 'Выберите клиента в основной базе.'}
          </p>
        ) : null}

        {successMessage ? (
          <Alert role="status" className="border-success bg-success-surface text-success">
            <AlertTitle>Готово</AlertTitle>
            <AlertDescription>{successMessage}</AlertDescription>
          </Alert>
        ) : null}

        {saveError ? (
          <Alert variant="destructive" className="border-destructive">
            <AlertDescription>{saveError}</AlertDescription>
          </Alert>
        ) : null}
      </div>
    </div>
  )
}

const blockedReasonText: Record<string, string> = {
  crm_not_found: 'Клиента больше нет в основной базе. Повторите поиск клиента.',
  site_not_found: 'Запись на сайте не найдена. Проверьте номер записи.',
  crm_already_linked: 'Этот клиент уже связан с записью на сайте. Посмотрите список сохранённых связей.',
  site_already_linked: 'Эта запись на сайте уже связана с клиентом. Посмотрите список сохранённых связей.',
}

function blockedMessages(result: Assessment): string[] {
  const fallback = 'Проверьте выбранные записи или сообщите администратору.'
  const messages = (result.blocked_reasons ?? []).map((reason) =>
    Object.hasOwn(blockedReasonText, reason) ? blockedReasonText[reason] ?? fallback : fallback,
  )
  return messages.length ? [...new Set(messages)] : [fallback]
}

// При расхождении полных имён API передаёт их в проверке last_name.
const fieldLabels = { first_name: 'Имя', last_name: 'Фамилия или полное имя', birthday: 'Дата рождения' }
const checkLabels = {
  exact: 'совпадает', normalized_match: 'совпадает', alias_match: 'похоже',
  probable_match: 'похоже', mismatch: 'отличается', missing: 'не указано',
}

function AssessmentDifferences({ result }: { result: Assessment }) {
  const differences = (result.checks ?? []).filter(({ code }) =>
    code && checkLabels[code] && checkLabels[code] !== 'совпадает',
  )
  if (!differences.length) {
    return <p>Сверьте имя, фамилию и дату рождения в обеих карточках.</p>
  }
  return (
    <ul className="list-disc pl-5 text-base">
      {differences.map(({ field, code, crm_value, site_value }) => {
        if (!field || !code || !fieldLabels[field]) return null
        const format = field === 'birthday' ? formatCalendarDate : fieldText
        return (
          <li key={field}>
            <strong>{fieldLabels[field]}</strong> — {checkLabels[code]}.
            {' '}В основной базе — {format(crm_value)}, на сайте — {format(site_value)}.
          </li>
        )
      })}
    </ul>
  )
}
