import { useEffect, useId, useRef, useState, type FormEvent } from 'react'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import type { ManualSearchState } from '@/lib/workflow'

type CrmSearchFormProps = {
  manual: Pick<ManualSearchState, 'query' | 'status' | 'validationError'>
  disabled: boolean
  onQueryChange: (query: string) => void
  onSearch: () => void
  onClear: () => void
}

export function CrmSearchForm({ manual, disabled, onQueryChange, onSearch, onClear }: CrmSearchFormProps) {
  const { query, status, validationError } = manual
  const isLoading = status === 'loading'
  const [isOpen, setIsOpen] = useState(false)
  const inputRef = useRef<HTMLInputElement>(null)
  const inputId = useId()
  const hintId = useId()
  const errorId = useId()

  useEffect(() => {
    if (manual.validationError) inputRef.current?.focus()
  }, [manual])

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (disabled || isLoading) return
    onSearch()
  }

  return (
    <details className="rounded-lg border border-border bg-card px-4" onToggle={(event) => setIsOpen(event.currentTarget.open)}>
      <summary className="min-h-11 cursor-pointer rounded-sm py-2.5 text-base font-medium focus-visible:outline-2 focus-visible:outline-ring">
        Поиск вручную
      </summary>
      <form hidden={!isOpen} className={isOpen ? 'flex flex-col gap-3 pb-4' : undefined} onSubmit={handleSubmit} noValidate>
        <div className="flex flex-col gap-2">
          <Label htmlFor={inputId}>ФИО, номер карточки Bitrix или ссылка на неё</Label>
          <p id={hintId} className="text-base text-muted-foreground">
            Введите фамилию или часть имени, номер карточки Bitrix или полную ссылку на неё. Поиск по имени начнётся автоматически.
          </p>
          <Input
            id={inputId}
            ref={inputRef}
            type="search"
            name="crm-query"
            value={query}
            enterKeyHint="search"
            autoComplete="off"
            disabled={disabled}
            onChange={(event) => onQueryChange(event.target.value)}
            aria-describedby={validationError ? [hintId, errorId].join(' ') : hintId}
            aria-invalid={Boolean(validationError)}
            className="focus-visible:outline-2 focus-visible:outline-ring"
          />
          <p id={errorId} role="alert" className="text-base font-medium text-destructive empty:sr-only">
            {validationError}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button type="submit" variant="secondary" className="text-base" disabled={disabled || isLoading}>
            искать
          </Button>
          {query !== '' && (
            <Button type="button" variant="outline" className="max-w-full whitespace-normal text-base" disabled={disabled} onClick={() => {
              onClear()
              inputRef.current?.focus()
            }}>
              Очистить поиск
            </Button>
          )}
        </div>
      </form>
    </details>
  )
}
