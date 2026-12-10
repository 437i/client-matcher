import { useEffect, useId, useRef } from 'react'

import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import type { PairAssessment } from '@/lib/workflow'

const headings = {
  ready: 'Связь можно сохранить',
  requires_confirmation: 'Требуется подтверждение',
  blocked: 'Связь сохранить нельзя',
}

const fieldLabels = {
  first_name: 'имя', last_name: 'фамилия', patronymic: 'отчество', birthday: 'дата рождения',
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
  crm_not_found: 'Клиента больше нет в основной базе. Измените выбор клиента.',
  site_not_found: 'Запись на сайте не найдена. Проверьте номер записи.',
  crm_already_linked: 'Эта запись Bitrix уже связана с другой записью сайта. Выберите другого кандидата.',
  site_already_linked: 'Эта запись сайта уже связана с записью Bitrix. Выберите другую запись сайта.',
}

const blockedFallback = 'Проверьте выбранные записи или сообщите администратору.'

export function LinkReviewStep({ crmId, bitrixUrl, assessment, onRetryAssessment }: {
  crmId: string | undefined
  bitrixUrl: string | undefined
  assessment: PairAssessment | undefined
  onRetryAssessment: () => void
}) {
  const headingId = useId()
  const blockedHeadingId = useId()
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
    if (!field || !code || !Object.hasOwn(fieldLabels, field) || !Object.hasOwn(checkMessages, code)) continue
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

  return (
    <section aria-labelledby={headingId} hidden={!crmId}>
      <Card className="gap-0 py-0">
        <CardContent className="flex flex-col gap-3 py-4 text-base">
          <h2 id={headingId} className="text-lg font-semibold">Проверка выбранной пары</h2>
          <div ref={statusRef} role="status" aria-atomic="true" tabIndex={-1} className="empty:sr-only">
            {crmId && (!assessment ? <p>Проверяем пару…</p> : assessment.status !== 'failed' && (
              <>
                <h3 className="text-lg font-semibold">{headings[assessment.status]}</h3>
                {assessment.status === 'ready' && <p>существенных расхождений в данных пары нет.</p>}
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
        </CardContent>
      </Card>
    </section>
  )
}
