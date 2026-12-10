import { useId, useRef, useState, type FormEvent } from 'react'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

type CrmSearchFormProps = {
  query: string
  disabled: boolean
  isLoading: boolean
  onQueryChange: (query: string) => void
  onSearch: () => void
  onClear: () => void
}

export function CrmSearchForm({ query, disabled, isLoading, onQueryChange, onSearch, onClear }: CrmSearchFormProps) {
  const [isOpen, setIsOpen] = useState(false)
  const [invalid, setInvalid] = useState(false)
  const inputRef = useRef<HTMLInputElement>(null)
  const inputId = useId()
  const hintId = useId()
  const errorId = useId()

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (disabled || isLoading) return
    if (!query.trim()) {
      setInvalid(true)
      inputRef.current?.focus()
      return
    }
    onSearch()
  }

  return (
    <details className="rounded-lg border border-border px-4" onToggle={(event) => setIsOpen(event.currentTarget.open)}>
      <summary className="min-h-11 cursor-pointer rounded-sm py-2.5 text-base font-medium focus-visible:outline-2 focus-visible:outline-ring">
        Поиск вручную
      </summary>
      <form hidden={!isOpen} className={isOpen ? 'flex flex-col gap-3 pb-4' : undefined} onSubmit={handleSubmit} noValidate>
        <div className="flex flex-col gap-2">
          <Label htmlFor={inputId}>Имя или фамилия клиента</Label>
          <p id={hintId} className="text-base text-muted-foreground">
            Введите фамилию или часть имени — например, Иванов. Поиск начнётся автоматически.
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
            onChange={(event) => {
              setInvalid(false)
              onQueryChange(event.target.value)
            }}
            aria-describedby={invalid ? [hintId, errorId].join(' ') : hintId}
            aria-invalid={invalid}
          />
          <p id={errorId} role="alert" className="text-base font-medium text-destructive empty:sr-only">
            {invalid ? 'Введите имя или фамилию клиента' : undefined}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button type="submit" variant="secondary" className="text-base" disabled={disabled || isLoading}>
            искать
          </Button>
          {query !== '' && (
            <Button type="button" variant="outline" className="max-w-full whitespace-normal text-base" disabled={disabled} onClick={() => {
              setInvalid(false)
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
