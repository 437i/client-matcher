import { useEffect, useId, useRef, type RefObject } from 'react'

import type { CrmClient, SiteCandidateSearch } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { fieldText, formatCalendarDate } from '@/lib/format'
import type { ManualSearchState, SelectedCrmClient } from '@/lib/workflow'

type CrmCandidatesProps = {
  result: SiteCandidateSearch | undefined
  candidateError: string | undefined
  manual?: Pick<ManualSearchState, 'status' | 'candidates' | 'errorMessage'> | undefined
  selected: SelectedCrmClient | undefined
  isChoosing: boolean
  siteInputRef: RefObject<HTMLInputElement | null>
  onSelect: (client: SelectedCrmClient) => void
  onStartChanging: () => void
}

export function CrmCandidates({
  result,
  candidateError,
  manual,
  selected,
  isChoosing,
  siteInputRef,
  onSelect,
  onStartChanging,
}: CrmCandidatesProps) {
  const listRef = useRef<HTMLDivElement>(null)
  const headingId = useId()

  useEffect(() => {
    if (isChoosing) {
      (listRef.current ?? siteInputRef.current)?.focus()
    }
  }, [isChoosing, siteInputRef])

  if (selected) {
    return <SelectedCrmCard selected={selected} onStartChanging={onStartChanging} />
  }

  const automaticCandidates = result?.search_status === 'completed' ? result.candidates ?? [] : undefined
  const candidates = manual ? (manual.status === 'loaded' ? manual.candidates : undefined) : automaticCandidates
  const searchError = manual ? manual.errorMessage : candidateError
  const showHeading = Boolean(manual || result || candidateError)

  return (
    <section aria-labelledby={showHeading ? headingId : undefined} className="min-w-0">
      {showHeading && (
        <h2 id={headingId} className="mb-2 text-lg font-semibold">Кандидаты из основной базы</h2>
      )}
      <div role="status" className="flex flex-col gap-2 empty:sr-only">
        {manual?.status === 'loading' && <p>Ищем в Bitrix…</p>}
        {!manual && result?.search_status === 'not_performed' && (
          <p>По имени этой записи нельзя найти кандидатов автоматически.</p>
        )}
        {candidates && <p>{'Найдено кандидатов: ' + candidates.length}</p>}
        {candidates?.length === 0 && (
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
          <p>{manual ? 'Нажмите «искать», чтобы повторить.' : 'Нажмите «загрузить запись», чтобы повторить.'}</p>
        </div>
      )}
      {candidates && candidates.length > 0 && (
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
                <CandidateRow candidate={candidate} onSelect={onSelect} />
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  )
}

function CandidateRow({ candidate, onSelect }: {
  candidate: CrmClient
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

function SelectedCrmCard({ selected, onStartChanging }: {
  selected: SelectedCrmClient
  onStartChanging: () => void
}) {
  const nameRef = useRef<HTMLParagraphElement>(null)

  useEffect(() => {
    nameRef.current?.focus()
  }, [])

  return (
    <Card className="gap-0 border-primary/40 py-0">
      <CardContent className="flex flex-col gap-3 py-4">
        <h2 className="text-lg font-semibold">Основная база (CRM)</h2>
        <p ref={nameRef} tabIndex={-1} className="rounded-sm text-lg font-semibold wrap-anywhere focus-visible:outline-2 focus-visible:outline-ring">
          {selected.fullName?.trim() || 'Имя не указано'}
        </p>
        <CrmDetails birthday={formatCalendarDate(selected.birthday)} id={selected.id} />
        <div>
          <Button type="button" variant="outline" className="text-base" onClick={onStartChanging}>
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
        <dt className="text-muted-foreground">Номер в основной базе:</dt>
        <dd className="min-w-0 wrap-anywhere">{fieldText(id)}</dd>
      </div>
    </dl>
  )
}
