import { Fragment, useEffect, useId, useRef, useState } from 'react'

import type { Link } from '@/api/client'
import { correctionForbiddenMessage } from '@/api/errors'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { correctionCommentError } from '@/lib/workflow'
import { savedLinkEditButtonId } from '@/lib/linkCorrection'
import { formatLinkDateTime, formatCalendarDate, fieldText } from '@/lib/format'
import { LinkRevokeConfirmation } from './LinkRevokeConfirmation'

export type RevokeOutcome =
  | { ok: true }
  | { ok: false; message: string; closePanel: boolean }

type SavedLinksSectionProps = {
  links: Link[] | undefined
  isLoading: boolean
  errorMessage?: string | undefined
  canRetry?: boolean | undefined
  onRetry: () => void
  correctionUnavailable?: boolean
  showCorrectionStatus?: boolean
  disabled?: boolean
  hasDraft: boolean
  activeReplacementLinkId?: string | undefined
  onStartReplacement: (link: Link) => void
  onRevokeLink: (link: Link, comment: string) => Promise<RevokeOutcome>
}

/** Адрес выгрузки: это обычная ссылка, браузер скачивает файл сам. */
export const exportCsvUrl = '/api/v1/links/export.csv'

/**
 * Раздел сохранённых связей, действия исправления/отмены и выгрузка CSV.
 */
export function SavedLinksSection({
  links,
  isLoading,
  errorMessage,
  canRetry = true,
  onRetry,
  correctionUnavailable = false,
  showCorrectionStatus = true,
  disabled = false,
  hasDraft,
  activeReplacementLinkId,
  onStartReplacement,
  onRevokeLink,
}: SavedLinksSectionProps) {
  const isEmpty = links !== undefined && links.length === 0
  const canExport = links !== undefined && !isLoading && !errorMessage
  const editRefs = useRef(new Map<string, HTMLButtonElement>())
  const revokeRefs = useRef(new Map<string, HTMLButtonElement>())
  const statusRef = useRef<HTMLParagraphElement>(null)
  const sectionErrorRef = useRef<HTMLDivElement>(null)
  const revokeSubmittingRef = useRef(false)
  const [revokeLinkId, setRevokeLinkId] = useState<string | null>(null)
  const [revokeComment, setRevokeComment] = useState('')
  const [revokePending, setRevokePending] = useState(false)
  const [revokeError, setRevokeError] = useState<string | undefined>()
  const [sectionError, setSectionError] = useState<string | undefined>()
  const [editConfirmLinkId, setEditConfirmLinkId] = useState<string | null>(null)
  const pendingFocusRef = useRef<{ kind: 'edit' | 'revoke'; linkId: string } | undefined>(undefined)

  useEffect(() => {
    const pendingFocus = pendingFocusRef.current
    if (!pendingFocus) return
    const buttons = pendingFocus.kind === 'edit' ? editRefs.current : revokeRefs.current
    const button = buttons.get(pendingFocus.linkId)
    if (!button) return
    if (!button.disabled) {
      pendingFocusRef.current = undefined
      button.focus()
      return
    }
    if (correctionUnavailable && statusRef.current) {
      pendingFocusRef.current = undefined
      statusRef.current.focus()
    }
  }, [links, editConfirmLinkId, revokeLinkId, correctionUnavailable])

  useEffect(() => {
    if (sectionError) sectionErrorRef.current?.focus()
  }, [sectionError])

  function clearRevoke() {
    setRevokeLinkId(null)
    setRevokeComment('')
    setRevokeError(undefined)
  }

  function handleEditClick(link: Link) {
    if (disabled || correctionUnavailable || !link.id) return
    if (revokeLinkId === link.id) return
    if (hasDraft && activeReplacementLinkId !== link.id) {
      setEditConfirmLinkId(link.id)
      return
    }
    clearRevoke()
    onStartReplacement(link)
  }

  function cancelEditConfirmation() {
    const linkId = editConfirmLinkId
    setEditConfirmLinkId(null)
    if (linkId) pendingFocusRef.current = { kind: 'edit', linkId }
  }

  function openRevoke(link: Link) {
    if (disabled || correctionUnavailable || !link.id) return
    if (editConfirmLinkId === link.id || activeReplacementLinkId) return
    setSectionError(undefined)
    setRevokeLinkId(link.id)
    setRevokeComment('')
    setRevokeError(undefined)
  }

  function cancelRevoke() {
    const linkId = revokeLinkId
    if (!linkId) return
    clearRevoke()
    pendingFocusRef.current = { kind: 'revoke', linkId }
  }

  async function confirmRevoke(link: Link) {
    if (!link.id || disabled || correctionUnavailable || activeReplacementLinkId || revokeSubmittingRef.current) return
    if (correctionCommentError(revokeComment)) return
    revokeSubmittingRef.current = true
    setRevokePending(true)
    setRevokeError(undefined)
    setSectionError(undefined)
    try {
      const outcome = await onRevokeLink(link, revokeComment)
      if (outcome.ok) {
        setRevokeLinkId(null)
        setRevokeComment('')
      } else if (outcome.closePanel) {
        setRevokeLinkId(null)
        setRevokeComment('')
        setSectionError(outcome.message)
      } else {
        setRevokeError(outcome.message)
      }
    } finally {
      revokeSubmittingRef.current = false
      setRevokePending(false)
    }
  }

  return (
    <Card className="gap-0 py-0">
      <CardContent className="flex flex-col gap-4 py-6">
        <div className="flex flex-col gap-1">
          <h2 className="text-lg font-semibold text-foreground">Сохранённые связи</h2>
          {correctionUnavailable ? (
            showCorrectionStatus && !activeReplacementLinkId ? (
              <p
                ref={statusRef}
                role="status"
                tabIndex={-1}
                className="rounded-sm text-base text-muted-foreground focus-visible:outline-2 focus-visible:outline-ring"
              >
                {correctionForbiddenMessage}
              </p>
            ) : (
              <p className="text-base text-muted-foreground">
                Действия исправления и отмены сейчас недоступны.
              </p>
            )
          ) : null}
          {links === undefined && !errorMessage ? (
            <p className="text-base text-muted-foreground">
              Здесь появятся сохранённые связи. После первого сохранения они будут видны в этом списке.
            </p>
          ) : null}
        </div>

        {isLoading ? (
          <p aria-live="polite" className="text-base text-muted-foreground">
            Загружаем список связей…
          </p>
        ) : null}

        {errorMessage ? (
          <Alert variant="destructive" className="border-destructive text-base">
            <AlertDescription className="text-base">
              {links && links.length > 0 ? 'Не удалось обновить сведения. Сохранённые связи остаются в списке. ' : ''}
              {errorMessage}
            </AlertDescription>
          </Alert>
        ) : null}

        {sectionError && !correctionUnavailable ? (
          <Alert
            ref={sectionErrorRef}
            variant="destructive"
            tabIndex={-1}
            className="border-destructive text-base focus-visible:outline-2 focus-visible:outline-ring"
          >
            <AlertDescription className="text-base">{sectionError}</AlertDescription>
          </Alert>
        ) : null}

        {isEmpty && !errorMessage ? (
          <p className="text-base text-muted-foreground">
            Пока ни одной связи нет. Когда вы сохраните первую, она появится в этом списке.
          </p>
        ) : null}

        {links && links.length > 0 ? (
          <>
            <Table
              className="text-base"
              containerProps={{
                role: 'region',
                'aria-label': 'Сохранённые связи',
                tabIndex: 0,
                className:
                  'rounded-lg focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
              }}
            >
              <TableCaption className="sr-only">
                Сохранённые связи между детьми из Bitrix и записями сайта
              </TableCaption>
              <TableHeader>
                <TableRow>
                  <TableHead scope="col">ФИО в Bitrix</TableHead>
                  <TableHead scope="col">Дата рождения в Bitrix</TableHead>
                  <TableHead scope="col">Номер в Bitrix</TableHead>
                  <TableHead scope="col">Номер записи на сайте</TableHead>
                  <TableHead scope="col">Сохранено</TableHead>
                  <TableHead scope="col">Действия</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {links.map((link) => {
                  const hasId = Boolean(link.id)
                  const crmId = link.crm_id ?? '—'
                  const siteId = link.site_id ?? '—'
                  const rowDisabled = disabled || revokePending || correctionUnavailable
                  const editDisabled = rowDisabled || activeReplacementLinkId === link.id || revokeLinkId === link.id
                  const revokeDisabled = rowDisabled || Boolean(activeReplacementLinkId) || editConfirmLinkId === link.id
                  return (
                    <Fragment key={link.id ?? `${link.crm_id ?? ''}-${link.site_id ?? ''}`}>
                      <TableRow>
                        <TableCell>{fieldText(link.crm_title)}</TableCell>
                        <TableCell>{formatCalendarDate(link.crm_birthday)}</TableCell>
                        <TableCell>{fieldText(link.crm_id)}</TableCell>
                        <TableCell>{fieldText(link.site_id)}</TableCell>
                        <TableCell>{formatLinkDateTime(link.created_at)}</TableCell>
                        <TableCell className="whitespace-normal">
                          {hasId ? (
                            <div className="flex flex-wrap gap-2">
                              <Button
                                id={savedLinkEditButtonId(link.id as string)}
                                ref={(element) => {
                                  if (element) editRefs.current.set(link.id as string, element)
                                  else editRefs.current.delete(link.id as string)
                                }}
                                type="button"
                                variant="outline"
                                className="min-h-11 min-w-11 whitespace-normal text-base"
                                disabled={editDisabled}
                                aria-label={`Исправить связь: карточка Bitrix № ${crmId} и запись на сайте № ${siteId}`}
                                onClick={() => handleEditClick(link)}
                              >
                                Исправить связь
                              </Button>
                              <Button
                                ref={(element) => {
                                  if (element) revokeRefs.current.set(link.id as string, element)
                                  else revokeRefs.current.delete(link.id as string)
                                }}
                                type="button"
                                variant="destructive"
                                className="min-h-11 min-w-11 whitespace-normal text-base"
                                disabled={revokeDisabled}
                                aria-label={`Отменить связь: карточка Bitrix № ${crmId} и запись на сайте № ${siteId}`}
                                onClick={() => openRevoke(link)}
                              >
                                Отменить связь
                              </Button>
                            </div>
                          ) : null}
                        </TableCell>
                      </TableRow>
                      {hasId && revokeLinkId === link.id && !activeReplacementLinkId ? (
                        <LinkRevokeConfirmation
                          link={link}
                          comment={revokeComment}
                          onCommentChange={setRevokeComment}
                          pending={revokePending}
                          disabled={disabled || Boolean(activeReplacementLinkId)}
                          correctionUnavailable={correctionUnavailable}
                          errorMessage={revokeError}
                          onConfirm={() => void confirmRevoke(link)}
                          onCancel={cancelRevoke}
                        />
                      ) : null}
                      {hasId && editConfirmLinkId === link.id ? (
                        <EditConfirmationRow
                          link={link}
                          disabled={rowDisabled}
                          onConfirm={() => {
                            setEditConfirmLinkId(null)
                            clearRevoke()
                            onStartReplacement(link)
                          }}
                          onCancel={cancelEditConfirmation}
                        />
                      ) : null}
                    </Fragment>
                  )
                })}
              </TableBody>
            </Table>
          </>
        ) : null}

        <div className="flex flex-col gap-2">
          <div className="flex flex-wrap items-center gap-3">
            {canExport ? (
              <Button asChild variant="outline" className="min-h-11 min-w-11 text-base">
                <a href={exportCsvUrl} download>
                  Скачать CSV
                </a>
              </Button>
            ) : (
              // Пока список не загружен, показываем настоящую отключённую
              // кнопку: ссылка <a> не умеет быть отключённой.
              <Button type="button" variant="outline" className="min-h-11 min-w-11 text-base" disabled>
                Скачать CSV
              </Button>
            )}
            {!canExport ? (
              <p className="text-base text-muted-foreground">
                Сначала дождитесь, пока загрузится список связей, — без него файл выгрузить нельзя.
              </p>
            ) : null}
          </div>
          <p className="text-base text-muted-foreground">
            В файле будут номера, имена и даты рождения обеих записей — из Bitrix и с сайта.
            Если данных нет, ячейка останется пустой. Если файл не скачался, попробуйте ещё раз.
          </p>
          {errorMessage && canRetry ? (
            <div>
              <Button type="button" variant="outline" className="min-h-11 min-w-11 text-base" onClick={onRetry}>
                Повторить
              </Button>
            </div>
          ) : null}
        </div>
      </CardContent>
    </Card>
  )
}

function EditConfirmationRow({
  link,
  disabled,
  onConfirm,
  onCancel,
}: {
  link: Link
  disabled: boolean
  onConfirm: () => void
  onCancel: () => void
}) {
  const headingId = useId()
  const cancelRef = useRef<HTMLButtonElement>(null)

  useEffect(() => {
    cancelRef.current?.focus()
  }, [])

  function handleCancel() {
    if (disabled) return
    onCancel()
  }

  return (
    <TableRow className="border-b">
      <TableCell colSpan={6} className="p-0 align-top whitespace-normal">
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
          <p id={headingId} className="font-medium">Открыть запись для исправления?</p>
          <p>
            Введённые данные и выбранная карточка в рабочей области будут заменены.
            Старая связь останется, пока вы не подтвердите замену.
          </p>
          <div className="flex flex-wrap gap-2">
            <Button
              type="button"
              className="min-h-11 min-w-11 whitespace-normal text-base"
              disabled={disabled}
              onClick={() => {
                if (disabled) return
                onConfirm()
              }}
            >
              Открыть для исправления
            </Button>
            <Button
              ref={cancelRef}
              type="button"
              variant="outline"
              className="min-h-11 min-w-11 whitespace-normal text-base"
              disabled={disabled}
              onClick={handleCancel}
            >
              Оставить текущую работу
            </Button>
          </div>
          <span className="sr-only">Связь: карточка Bitrix № {link.crm_id ?? '—'} и запись на сайте № {link.site_id ?? '—'}.</span>
        </div>
      </TableCell>
    </TableRow>
  )
}
