import { useId, useRef, useState, type FormEvent, type RefObject } from 'react'

import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { formatCalendarDate } from '@/lib/format'
import type { SiteLookupState } from '@/lib/workflow'

type SiteLookupStepProps = {
  siteIdInput: string
  site: SiteLookupState
  disabled?: boolean
  inputRef?: RefObject<HTMLInputElement | null>
  onSiteIdChange: (value: string) => void
  onSubmit: () => void
}

export function SiteLookupStep({ siteIdInput, site, disabled = false, inputRef, onSiteIdChange, onSubmit }: SiteLookupStepProps) {
  const [validationMessage, setValidationMessage] = useState<string | undefined>()
  const localInputRef = useRef<HTMLInputElement>(null)
  const fieldRef = inputRef ?? localInputRef
  const inputId = useId()
  const hintId = useId()
  const errorId = useId()
  const isLoading = site.status === 'loading'
  const record = site.result?.site_client ?? site.siteClient
  const fieldError = validationMessage ?? (site.invalidId ? site.errorMessage : undefined)

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (disabled || isLoading) return

    const id = siteIdInput.trim()
    if (id === '' || !/^[+-]?\d+$/.test(id)) {
      setValidationMessage(id ? 'Введите номер записи цифрами' : 'Введите номер записи на сайте')
      fieldRef.current?.focus()
      return
    }

    setValidationMessage(undefined)
    onSubmit()
  }

  return (
    <div className="flex flex-col gap-4">
      <Card>
        <CardContent>
          <form className="flex flex-col gap-3" onSubmit={handleSubmit} noValidate>
            <div className="flex flex-col gap-2">
              <Label htmlFor={inputId} className="text-base">Номер записи на сайте</Label>
              <p id={hintId} className="text-base text-muted-foreground">
                Это номер, который вы получили при добавлении клиента на сайт. Кандидаты из основной базы появятся автоматически.
              </p>
              <Input
                ref={fieldRef}
                id={inputId}
                name="site-id"
                value={siteIdInput}
                inputMode="numeric"
                enterKeyHint="search"
                autoComplete="off"
                disabled={disabled}
                required
                onChange={(event) => {
                  setValidationMessage(undefined)
                  onSiteIdChange(event.target.value)
                }}
                aria-describedby={fieldError ? [hintId, errorId].join(' ') : hintId}
                aria-invalid={Boolean(fieldError)}
              />
              <p id={errorId} role="alert" className="text-base font-medium text-destructive empty:sr-only">
                {fieldError ?? site.errorMessage}
              </p>
            </div>

            <Button type="submit" disabled={disabled || isLoading} className="w-fit max-w-full whitespace-normal text-base">
              загрузить запись
            </Button>
          </form>
        </CardContent>
      </Card>

      <p role="status" className="text-base empty:sr-only">
        {disabled ? 'Сохраняем связь…' : isLoading ? 'Загружаем запись сайта и ищем кандидатов…' : ''}
      </p>

      {record && (
        <Card className="border-primary/40">
          <CardContent className="flex flex-col gap-3">
            <h2 className="text-lg font-semibold">База сайта</h2>
            <p className="break-words text-base font-medium">{record.full_name?.trim() || 'Имя не указано'}</p>
            <dl className="flex flex-col gap-1 text-base">
              <div className="flex flex-wrap gap-x-2">
                <dt className="text-muted-foreground">Дата рождения:</dt>
                <dd>{formatCalendarDate(record.birthday)}</dd>
              </div>
              <div className="flex flex-wrap gap-x-2">
                <dt className="text-muted-foreground">Номер записи на сайте:</dt>
                <dd>{record.id}</dd>
              </div>
            </dl>
          </CardContent>
        </Card>
      )}
    </div>
  )
}
