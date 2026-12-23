import { useEffect, useId, useRef, type RefObject } from 'react'
import { Info, TriangleAlert } from 'lucide-react'

import type { CrmClient, SiteCandidateSearch, SiteClient } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { fieldText, formatCalendarDate } from '@/lib/format'
import type { ManualSearchState, SelectedCrmClient } from '@/lib/workflow'

// Лимит выдачи backend (searchLimit = 50).
const SEARCH_LIMIT = 50

type CaseCandidate = {
  crm_id: string
  crm?: CrmClient | null | undefined
}

type CaseCandidateEntry = {
  key: string
  crmId: string
  candidate?: CrmClient | undefined
}

type CrmCandidatesProps = {
  result: SiteCandidateSearch | undefined
  siteClient: SiteClient | undefined
  candidateError: string | undefined
  manual?: Pick<ManualSearchState, 'status' | 'candidates' | 'errorMessage' | 'searchStatus'> | undefined
  caseCandidates?: CaseCandidate[] | undefined
  caseStale?: boolean | undefined
  selected: SelectedCrmClient | undefined
  isChoosing: boolean
  isSaving: boolean
  siteInputRef: RefObject<HTMLInputElement | null>
  onSelect: (client: SelectedCrmClient) => void
  onStartChanging: () => void
}

export function CrmCandidates({
  result,
  siteClient,
  candidateError,
  manual,
  caseCandidates,
  caseStale,
  selected,
  isChoosing,
  isSaving,
  siteInputRef,
  onSelect,
  onStartChanging,
}: CrmCandidatesProps) {
  const listRef = useRef<HTMLDivElement>(null)
  const headingId = useId()
  const partial = manual ? manual.searchStatus === 'partial' : result?.search_status === 'partial'
  let partialMessage: string | undefined
  if (partial) {
    partialMessage = manual
      ? (manual.candidates.length > 0
        ? 'Проверены не все карточки. Если нужной карточки нет в списке, уточните фамилию или имя либо найдите её по номеру или ссылке.'
        : 'Проверены не все карточки. В просмотренной части совпадений нет. Уточните фамилию или имя либо найдите карточку по номеру или ссылке.')
      : (result?.candidates?.length
        ? 'Проверены не все карточки Bitrix. Если нужной карточки нет в списке, найдите её вручную по номеру карточки или ссылке на неё.'
        : 'Проверка остановлена: в просмотренной части совпадений нет. Найдите карточку вручную по номеру или ссылке.')
  }
  const partialNotice = partialMessage && (
    <p className="flex items-start gap-2 rounded-md border border-amber-700/40 bg-amber-50 p-3 text-amber-950">
      <TriangleAlert aria-hidden="true" className="mt-0.5 size-5 shrink-0" />
      <span>{partialMessage}</span>
    </p>
  )
  const hasCaseCandidates = caseCandidates !== undefined
  const activeCaseCandidates = manual ? undefined : caseCandidates
  const inCaseMode = activeCaseCandidates !== undefined
  const caseEntries: CaseCandidateEntry[] = activeCaseCandidates
    ? activeCaseCandidates.map((entry, index) => {
        const crmId = entry.crm_id.trim()
        return entry.crm
          ? { key: `${crmId}:${index}`, crmId, candidate: { ...entry.crm, id: crmId } }
          : { key: `${crmId}:${index}`, crmId }
      })
    : []
  const caseStaleNotice = inCaseMode && caseStale && caseEntries.length > 0 && (
    <p className="flex items-start gap-2 rounded-md border border-amber-700/40 bg-amber-50 p-3 text-amber-950">
      <TriangleAlert aria-hidden="true" className="mt-0.5 size-5 shrink-0" />
      <span>Показаны карточки из прошлого поиска. Возможно, список неполный — повторите поиск или найдите карточку вручную.</span>
    </p>
  )

  useEffect(() => {
    if (isChoosing) {
      (listRef.current ?? siteInputRef.current)?.focus()
    }
  }, [isChoosing, siteInputRef])

  if (selected) {
    return (
      <>
        {partialNotice && <div role="status">{partialNotice}</div>}
        {caseStaleNotice && <div role="status">{caseStaleNotice}</div>}
        <SelectedCrmCard selected={selected} isSaving={isSaving} onStartChanging={onStartChanging} />
      </>
    )
  }

  const automaticCandidates = result && (result.search_status === 'completed' || result.search_status === 'partial') ? result.candidates ?? [] : undefined
  const candidates = manual
    ? (manual.status === 'loaded' ? manual.candidates : undefined)
    : (inCaseMode ? undefined : automaticCandidates)
  const siteBirthday = siteClient?.birthday
  const validSiteBirthday = isCalendarDate(siteBirthday) ? siteBirthday : undefined
  const searchError = manual ? manual.errorMessage : candidateError
  const showHeading = Boolean(manual || result || candidateError || hasCaseCandidates)
  const caseCount = inCaseMode ? caseEntries.length : undefined
  const showCount = inCaseMode
    ? (caseCount ?? 0) > 0
    : Boolean(candidates && (!partial || candidates.length > 0))

  return (
    <section aria-labelledby={showHeading ? headingId : undefined} className="min-w-0">
      {showHeading && (
        <h2 id={headingId} className="mb-2 text-lg font-semibold">Кандидаты из Bitrix</h2>
      )}
      <div role="status" className="flex flex-col gap-2 empty:sr-only">
        {partialNotice}
        {caseStaleNotice}
        {manual?.status === 'loading' && <p>Ищем в Bitrix…</p>}
        {!manual && result?.search_status === 'not_performed' && (
          <p>{result.search_reason === 'query_too_short'
            ? 'Имя в записи сайта слишком короткое для поиска. Найдите карточку вручную по номеру или ссылке.'
            : 'По имени этой записи нельзя найти кандидатов автоматически.'}</p>
        )}
        {showCount && (
          <p>{'Найдено кандидатов: ' + (inCaseMode ? caseCount ?? 0 : candidates?.length ?? 0)}</p>
        )}
        {!partial && !searchError && !inCaseMode && candidates && candidates.length >= SEARCH_LIMIT && (
          <p className="flex items-start gap-2 rounded-md bg-muted p-3 text-foreground">
            <Info aria-hidden="true" className="mt-0.5 size-5 shrink-0" />
            <span>
              Показаны первые {SEARCH_LIMIT} совпадений. Если нужного ребёнка нет, {manual
                ? 'уточните фамилию или имя.'
                : 'найдите его вручную по номеру карточки или ссылке ниже.'}
            </span>
          </p>
        )}
        {inCaseMode && caseEntries.length === 0 && (
          <p>
            В этом деле нет карточек.{siteClient ? ' Можно найти карточку вручную по ФИО, номеру карточки или ссылке.' : ''}
          </p>
        )}
        {!partial && !inCaseMode && candidates?.length === 0 && (
          <>
            <p>Подходящие карточки не найдены.</p>
            <p>{manual
              ? 'Проверьте написание имени или попробуйте другую часть ФИО.'
              : 'Проверьте номер записи и попробуйте ещё раз.'}</p>
          </>
        )}
      </div>
      {searchError && (
        <div className="flex flex-col gap-2">
          <p role="alert" className="font-medium text-destructive">{searchError}</p>
          {manual && <p>Нажмите «искать», чтобы повторить.</p>}
          {!manual && !siteClient && <p>Нажмите «загрузить запись», чтобы повторить.</p>}
        </div>
      )}
      {inCaseMode && caseEntries.length > 0 ? (
        <div
          ref={listRef}
          role="region"
          tabIndex={0}
          aria-label="Найденные дети"
          className="crm-candidate-list mt-2 rounded-lg border border-border bg-card focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        >
          <ul role="list" className="divide-y divide-border">
            {caseEntries.map((entry) => (
              <li key={entry.key}>
                {entry.candidate
                  ? <CandidateRow candidate={entry.candidate} siteBirthday={validSiteBirthday} onSelect={onSelect} />
                  : <UnavailableCandidateRow crmId={entry.crmId} />}
              </li>
            ))}
          </ul>
        </div>
      ) : !inCaseMode && candidates && candidates.length > 0 ? (
        <div
          ref={listRef}
          role="region"
          tabIndex={0}
          aria-label="Найденные дети"
          className="crm-candidate-list mt-2 rounded-lg border border-border bg-card focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        >
          <ul role="list" className="divide-y divide-border">
            {candidates.map((candidate, index) => (
              <li key={index}>
                <CandidateRow candidate={candidate} siteBirthday={validSiteBirthday} onSelect={onSelect} />
              </li>
            ))}
          </ul>
        </div>
      ) : null}
    </section>
  )
}

function isCalendarDate(value: string | null | undefined): value is string {
  if (!value || value.length !== 10 || !/^\d{4}-\d{2}-\d{2}$/.test(value) || value.startsWith('0000')) return false

  const date = new Date(value)
  return Number.isFinite(date.getTime()) && date.toISOString().slice(0, 10) === value
}

function UnavailableCandidateRow({ crmId }: { crmId: string }) {
  const id = fieldText(crmId)
  return (
    <div className="flex flex-col gap-x-4 gap-y-2 px-4 py-3 sm:flex-row sm:items-center sm:justify-between">
      <div className="min-w-0">
        <h3 className="text-lg font-semibold wrap-anywhere">Карточка недоступна</h3>
        <p className="mt-1">Сведения о карточке сейчас не загрузились из Bitrix.</p>
        <dl className="flex flex-col gap-1 text-base">
          <div className="flex flex-wrap gap-x-2">
            <dt className="text-muted-foreground">Номер в Bitrix:</dt>
            <dd className="min-w-0 wrap-anywhere">{id}</dd>
          </div>
        </dl>
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2 sm:shrink-0">
        <Button
          type="button"
          variant="secondary"
          className="text-base"
          aria-label={`выбрать: карточка № ${id} недоступна`}
          disabled
        >
          выбрать
        </Button>
      </div>
    </div>
  )
}

function CandidateRow({ candidate, siteBirthday, onSelect }: {
  candidate: CrmClient
  siteBirthday: string | undefined
  onSelect: (client: SelectedCrmClient) => void
}) {
  const id = candidate.id?.trim() ?? ''
  const name = candidate.full_name?.trim() || 'Имя не указано'
  const birthday = formatCalendarDate(candidate.birthday)

  return (
    <div className="flex flex-col gap-x-4 gap-y-2 px-4 py-3 sm:flex-row sm:items-center sm:justify-between">
      <div className="min-w-0">
        <h3 className="text-lg font-semibold wrap-anywhere">{name}</h3>
        <CrmDetails birthday={birthday} id={id} />
        {siteBirthday && isCalendarDate(candidate.birthday) && (
          <p className="mt-1">
            {candidate.birthday === siteBirthday ? 'Дата рождения совпадает' : 'Дата рождения не совпадает'}
          </p>
        )}
        {!id && <p className="mt-1">У этого ребёнка нет номера, сохранить связь с ним нельзя.</p>}
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2 sm:shrink-0">
        {candidate.bitrix_url?.startsWith('https://') && (
          <a
            href={candidate.bitrix_url}
            target="_blank"
            rel="noopener noreferrer"
            aria-label={`Карточка в Bitrix № ${fieldText(id)} (новая вкладка)`}
            className="inline-flex min-h-11 items-center rounded-sm text-primary underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-ring"
          >
            Карточка в Bitrix
          </a>
        )}
        <Button
          type="button"
          variant="secondary"
          className="text-base"
          aria-label={`выбрать: ${name}, ${birthday}, № ${fieldText(id)}`}
          disabled={!id}
          onClick={() => onSelect({ id, fullName: candidate.full_name, birthday: candidate.birthday })}
        >
          выбрать
        </Button>
      </div>
    </div>
  )
}

function SelectedCrmCard({ selected, isSaving, onStartChanging }: {
  selected: SelectedCrmClient
  isSaving: boolean
  onStartChanging: () => void
}) {
  const nameRef = useRef<HTMLParagraphElement>(null)

  useEffect(() => {
    nameRef.current?.focus()
  }, [])

  return (
    <Card className="gap-0 border-primary/40 py-0">
      <CardContent className="flex flex-col gap-3 py-4">
        <h2 className="text-lg font-semibold">Bitrix (CRM)</h2>
        <p ref={nameRef} tabIndex={-1} className="rounded-sm text-lg font-semibold wrap-anywhere focus-visible:outline-2 focus-visible:outline-ring">
          {selected.fullName?.trim() || 'Имя не указано'}
        </p>
        <CrmDetails birthday={formatCalendarDate(selected.birthday)} id={selected.id} />
        <div>
          <Button type="button" variant="outline" className="text-base" disabled={isSaving} onClick={onStartChanging}>
            Изменить выбор
          </Button>
        </div>
      </CardContent>
    </Card>
  )
}

function CrmDetails({ birthday, id }: { birthday: string; id: string }) {
  return (
    <dl className="flex flex-col gap-1 text-base">
      <div className="flex flex-wrap gap-x-2">
        <dt className="text-muted-foreground">Дата рождения:</dt>
        <dd>{birthday}</dd>
      </div>
      <div className="flex flex-wrap gap-x-2">
        <dt className="text-muted-foreground">Номер в Bitrix:</dt>
        <dd className="min-w-0 wrap-anywhere">{fieldText(id)}</dd>
      </div>
    </dl>
  )
}
