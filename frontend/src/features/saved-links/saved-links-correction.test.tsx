import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import { correctionForbiddenMessage } from '@/api/errors'
import {
  baseRoutes, installFetchMock, jsonResponse, lookupSiteRecord, matchingCase, noContent, renderApp,
  revokeLinkPath, savedLinkA, savedLinkC, siteCandidatesPath, type Route,
} from '@/test/utils'

const linksPath = '/api/v1/links'
const revokeButtonName = `Отменить связь: карточка Bitrix № ${savedLinkA.crm_id} и запись на сайте № ${savedLinkA.site_id}`
const editButtonName = `Исправить связь: карточка Bitrix № ${savedLinkA.crm_id} и запись на сайте № ${savedLinkA.site_id}`
const revokedNotice = `Связь отменена: карточка Bitrix № ${savedLinkA.crm_id} и запись на сайте № ${savedLinkA.site_id}. Автоматически эта пара больше не создаётся.`

function linksRoute(handler: Route['handler']): Route {
  return { method: 'GET', path: linksPath, handler }
}

async function openRevoke(user: ReturnType<typeof userEvent.setup>) {
  const region = await screen.findByRole('region', { name: 'Сохранённые связи' })
  const button = await within(region).findByRole('button', { name: revokeButtonName })
  await user.click(button)
  return { region, button }
}

describe('отмена сохранённой связи', () => {
  it('открывает подтверждение на месте, проверяет комментарий и убирает связь после 204', async () => {
    let revoked = false
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse(revoked ? [] : [savedLinkA])),
      {
        method: 'POST',
        path: revokeLinkPath(savedLinkA.id as string),
        handler: () => {
          revoked = true
          return noContent()
        },
      },
    ]))
    const user = userEvent.setup()
    renderApp()

    const { button } = await openRevoke(user)
    const group = await screen.findByRole('group', { name: 'Отменить связь?' })
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(group).toHaveTextContent(
      'Связь между карточкой Bitrix № 1352 и записью на сайте № 3586 будет отменена.',
    )
    expect(within(group).getByRole('button', { name: 'Оставить связь' })).toHaveFocus()

    await user.keyboard('{Escape}')
    expect(screen.queryByRole('group', { name: 'Отменить связь?' })).not.toBeInTheDocument()
    expect(button).toHaveFocus()
    expect(calls.filter(({ method }) => method === 'POST')).toEqual([])

    await user.click(button)
    const reopened = await screen.findByRole('group', { name: 'Отменить связь?' })
    const comment = within(reopened).getByRole('textbox', { name: 'Комментарий к отмене' })
    fireEvent.change(comment, { target: { value: '🙂'.repeat(1001) } })
    expect(within(reopened).getByText('Сократите комментарий до 1000 символов.')).toBeVisible()
    expect(comment).toHaveAttribute('aria-invalid', 'true')
    expect(within(reopened).getByRole('button', { name: 'Отменить связь' })).toBeDisabled()

    fireEvent.change(comment, { target: { value: '  Ошибочная связь  ' } })
    expect(comment).toHaveAttribute('aria-invalid', 'false')
    await user.click(within(reopened).getByRole('button', { name: 'Отменить связь' }))

    await waitFor(() => expect(
      calls.filter(({ method, pathname }) => method === 'POST' && pathname === revokeLinkPath(savedLinkA.id as string)),
    ).toHaveLength(1))
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === revokeLinkPath(savedLinkA.id as string)))
      .toMatchObject([{ body: { comment: 'Ошибочная связь' } }])

    const notice = await screen.findByText(revokedNotice)
    expect(notice).toHaveAttribute('role', 'status')
    expect(notice).toHaveFocus()
    expect(screen.queryByRole('group', { name: 'Отменить связь?' })).not.toBeInTheDocument()
    expect(await screen.findByText(
      'Пока ни одной связи нет. Когда вы сохраните первую, она появится в этом списке.',
    )).toBeVisible()
    expect(screen.queryByRole('table')).not.toBeInTheDocument()
    expect(screen.queryByText(savedLinkA.crm_id)).not.toBeInTheDocument()
    const download = await screen.findByRole('link', { name: 'Скачать CSV' })
    expect(download).toHaveAttribute('href', '/api/v1/links/export.csv')
    expect(calls.filter(({ method, pathname }) => method === 'GET' && pathname === linksPath).length)
      .toBeGreaterThanOrEqual(2)
  })

  it('сохраняет прежнюю связь, панель и комментарий при ошибке отмены', async () => {
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse([savedLinkA])),
      {
        method: 'POST',
        path: revokeLinkPath(savedLinkA.id as string),
        handler: () => jsonResponse({ code: 'service_unavailable' }, 503),
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await openRevoke(user)
    const group = await screen.findByRole('group', { name: 'Отменить связь?' })
    const comment = within(group).getByRole('textbox', { name: 'Комментарий к отмене' })
    await user.type(comment, 'Повторить позже')
    await user.click(within(group).getByRole('button', { name: 'Отменить связь' }))

    expect(await within(group).findByText('Данные временно недоступны. Попробуйте повторить действие.'))
      .toHaveAttribute('role', 'alert')
    expect(within(group).getByText('Данные временно недоступны. Попробуйте повторить действие.'))
      .toHaveFocus()
    expect(comment).toHaveValue('Повторить позже')
    expect(group).toBeVisible()
    expect(within(screen.getByRole('table')).getByText(savedLinkA.crm_id as string)).toBeVisible()
    expect(screen.queryByText(revokedNotice)).not.toBeInTheDocument()
    expect(within(group).getByRole('button', { name: 'Отменить связь' })).toBeEnabled()
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === revokeLinkPath(savedLinkA.id as string)))
      .toHaveLength(1)
  })

  it.each([
    ['сетевой сбой', () => { throw new TypeError('Failed to fetch') }, 'Не удалось получить данные. Проверьте подключение и попробуйте ещё раз.'],
    ['400 invalid_comment', () => jsonResponse({ code: 'invalid_comment' }, 400), 'Проверьте комментарий: он должен быть не длиннее 1000 символов.'],
  ])('при ошибке %s сохраняет панель, комментарий и связь без повтора', async (_, handler, message) => {
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse([savedLinkA])),
      {
        method: 'POST',
        path: revokeLinkPath(savedLinkA.id as string),
        handler,
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await openRevoke(user)
    const group = await screen.findByRole('group', { name: 'Отменить связь?' })
    const comment = within(group).getByRole('textbox', { name: 'Комментарий к отмене' })
    await user.type(comment, 'Повторить позже')
    await user.click(within(group).getByRole('button', { name: 'Отменить связь' }))

    const error = await within(group).findByText(message)
    expect(error).toHaveAttribute('role', 'alert')
    await waitFor(() => expect(error).toHaveFocus())
    expect(comment).toHaveValue('Повторить позже')
    expect(group).toBeVisible()
    expect(within(screen.getByRole('table')).getByText(savedLinkA.crm_id as string)).toBeVisible()
    expect(within(group).getByRole('button', { name: 'Отменить связь' })).toBeEnabled()
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === revokeLinkPath(savedLinkA.id as string)))
      .toHaveLength(1)
  })

  it('при отказе в правах оставляет панель и комментарий, показывает одно объяснение и отключает действия', async () => {
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse([savedLinkA])),
      {
        method: 'POST',
        path: revokeLinkPath(savedLinkA.id as string),
        handler: () => jsonResponse({ code: 'correction_forbidden' }, 403),
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    const { region, button: revokeButton } = await openRevoke(user)
    const group = await screen.findByRole('group', { name: 'Отменить связь?' })
    const comment = within(group).getByRole('textbox', { name: 'Комментарий к отмене' })
    await user.type(comment, 'Ошибочная связь')
    await user.click(within(group).getByRole('button', { name: 'Отменить связь' }))

    expect(await screen.findByText(correctionForbiddenMessage)).toBeVisible()
    expect(screen.getAllByText(correctionForbiddenMessage)).toHaveLength(1)
    expect(screen.getByRole('group', { name: 'Отменить связь?' })).toBeVisible()
    expect(comment).toHaveValue('Ошибочная связь')
    const keepButton = within(group).getByRole('button', { name: 'Оставить связь' })
    expect(keepButton).toBeEnabled()
    await waitFor(() => expect(keepButton).toHaveFocus())
    expect(within(group).queryByRole('button', { name: 'Отменить связь' })).not.toBeInTheDocument()
    expect(within(region).getByRole('button', { name: editButtonName })).toBeDisabled()
    expect(within(region).getByRole('button', { name: revokeButtonName })).toBeDisabled()
    expect(within(region).getByText(savedLinkA.crm_id as string)).toBeVisible()
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === revokeLinkPath(savedLinkA.id as string)))
      .toMatchObject([{ body: { comment: 'Ошибочная связь' } }])

    await user.click(within(group).getByRole('button', { name: 'Оставить связь' }))
    expect(screen.queryByRole('group', { name: 'Отменить связь?' })).not.toBeInTheDocument()
    expect(revokeButton).toBeDisabled()
    expect(screen.getByText(correctionForbiddenMessage)).toHaveFocus()
    expect(screen.getByText(correctionForbiddenMessage)).toBeVisible()
    expect(calls.filter(({ method }) => method === 'POST')).toHaveLength(1)
  })

  it('при 404 закрывает панель, сообщает об ошибке и обновляет список без повтора POST', async () => {
    let missing = false
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse(missing ? [] : [savedLinkA])),
      {
        method: 'POST',
        path: revokeLinkPath(savedLinkA.id as string),
        handler: () => {
          missing = true
          return jsonResponse({ code: 'link_not_found' }, 404)
        },
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await openRevoke(user)
    const group = await screen.findByRole('group', { name: 'Отменить связь?' })
    await user.click(within(group).getByRole('button', { name: 'Отменить связь' }))

    const error = 'Связь не найдена. Обновите список сохранённых связей.'
    expect(await screen.findByText(error)).toBeVisible()
    expect(screen.getAllByText(error)).toHaveLength(1)
    const alert = screen.getByText(error).closest('[role="alert"]') as HTMLElement
    expect(alert).toBeVisible()
    expect(alert).toHaveFocus()
    expect(screen.queryByRole('group', { name: 'Отменить связь?' })).not.toBeInTheDocument()
    await waitFor(() => expect(
      calls.filter(({ method, pathname }) => method === 'GET' && pathname === linksPath).length,
    ).toBeGreaterThanOrEqual(2))
    await waitFor(() => expect(
      calls.filter(({ method, pathname }) => method === 'GET' && pathname === '/api/v1/matching-cases').length,
    ).toBeGreaterThanOrEqual(2))
    expect(await screen.findByText(
      'Пока ни одной связи нет. Когда вы сохраните первую, она появится в этом списке.',
    )).toBeVisible()
    expect(screen.queryByRole('table')).not.toBeInTheDocument()
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === revokeLinkPath(savedLinkA.id as string)))
      .toHaveLength(1)
  })

  it('после отмены показывает дело в «Требуют внимания» с ручным выбором', async () => {
    let revoked = false
    const linkedCase = matchingCase({
      site_id: '3586', state: 'linked', allowed_actions: [], candidate_count: 1,
      linked_crm_id: savedLinkA.crm_id, manual_only: false, revision: 2,
    })
    const revokedCase = matchingCase({
      site_id: '3586', state: 'needs_review', reason_code: 'link_revoked', allowed_actions: ['retry_search'],
      candidate_count: 1, manual_only: true, revision: 3,
    })
    installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse(revoked ? [] : [savedLinkA])),
      {
        method: 'POST',
        path: revokeLinkPath(savedLinkA.id as string),
        handler: () => {
          revoked = true
          return noContent()
        },
      },
      {
        method: 'GET',
        path: '/api/v1/matching-cases',
        handler: ({ url }) => {
          const scope = new URL(url, 'http://localhost').searchParams.get('scope')
          if (scope === 'open') {
            return jsonResponse({ items: revoked ? [revokedCase] : [] })
          }
          return jsonResponse({ items: revoked ? [] : [linkedCase] })
        },
      },
    ]))
    const user = userEvent.setup()
    renderApp()

    const closed = await screen.findByRole('region', { name: 'Связи созданы' })
    expect(await within(closed).findByText('Связь создана автоматически')).toBeVisible()
    await openRevoke(user)
    const group = await screen.findByRole('group', { name: 'Отменить связь?' })
    await user.click(within(group).getByRole('button', { name: 'Отменить связь' }))

    const open = await screen.findByRole('region', { name: 'Требуют внимания' })
    expect(await within(open).findByText('Связь отменена. Проверьте и выберите карточку')).toBeVisible()
    expect(within(open).getByRole('button', { name: 'Открыть: запись на сайте № 3586' })).toBeVisible()
    expect(within(closed).getByText('Пока нет созданных связей.')).toBeVisible()
  })
})

describe('подтверждение перехода к исправлению поверх текущей работы', () => {
  it('при отказе сохраняет работу и фокус, а при согласии открывает рабочую область', async () => {
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse([savedLinkA])),
    ]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user, '3586')
    expect(await screen.findByText('Ваня Иванов')).toBeVisible()
    const edit = await screen.findByRole('button', { name: editButtonName })
    const candidateRequests = () => calls.filter(({ method, pathname }) =>
      method === 'GET' && pathname === siteCandidatesPath('3586'))
    expect(candidateRequests()).toHaveLength(1)

    await user.click(edit)
    const group = await screen.findByRole('group', { name: 'Открыть запись для исправления?' })
    expect(within(group).getByRole('button', { name: 'Оставить текущую работу' })).toHaveFocus()
    expect(group).toHaveTextContent(
      'Введённые данные и выбранная карточка в рабочей области будут заменены.',
    )

    await user.keyboard('{Escape}')
    expect(screen.queryByRole('group', { name: 'Открыть запись для исправления?' })).not.toBeInTheDocument()
    expect(edit).toHaveFocus()
    expect(screen.getByText('Ваня Иванов')).toBeVisible()
    expect(screen.queryByRole('heading', { name: 'Исправление сохранённой связи' })).not.toBeInTheDocument()
    expect(candidateRequests()).toHaveLength(1)

    await user.click(edit)
    const reopened = await screen.findByRole('group', { name: 'Открыть запись для исправления?' })
    await user.click(within(reopened).getByRole('button', { name: 'Открыть для исправления' }))

    const heading = await screen.findByRole('heading', { name: 'Исправление сохранённой связи' })
    expect(heading).toBeVisible()
    expect(heading).toHaveFocus()
    expect(heading).toHaveTextContent('Исправление сохранённой связи')
    await waitFor(() => expect(candidateRequests()).toHaveLength(2))
    expect((await screen.findAllByRole('button', { name: /^выбрать:/ }))[0]).toBeVisible()
    expect(within(screen.getByRole('table')).getByText(savedLinkA.crm_id as string)).toBeVisible()
  })

  it('не позволяет открыть конфликтующую панель и закрывает отмену при активной замене', async () => {
    const editButtonCName = `Исправить связь: карточка Bitrix № ${savedLinkC.crm_id} и запись на сайте № ${savedLinkC.site_id}`
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse([savedLinkA, savedLinkC])),
    ]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user, '3586')
    const region = await screen.findByRole('region', { name: 'Сохранённые связи' })
    const editA = await within(region).findByRole('button', { name: editButtonName })
    const revokeA = within(region).getByRole('button', { name: revokeButtonName })
    const editC = within(region).getByRole('button', { name: editButtonCName })

    await user.click(editA)
    const editAGroup = await screen.findByRole('group', { name: 'Открыть запись для исправления?' })
    expect(revokeA).toBeDisabled()
    await user.click(within(editAGroup).getByRole('button', { name: 'Оставить текущую работу' }))

    await user.click(revokeA)
    expect(await screen.findByRole('group', { name: 'Отменить связь?' })).toBeVisible()
    expect(editA).toBeDisabled()

    await user.click(editC)
    const editCGroup = await screen.findByRole('group', { name: 'Открыть запись для исправления?' })
    await user.click(within(editCGroup).getByRole('button', { name: 'Открыть для исправления' }))
    expect(await screen.findByRole('heading', { name: 'Исправление сохранённой связи' })).toBeVisible()
    await waitFor(() => expect(
      screen.queryByRole('group', { name: 'Отменить связь?' }),
    ).not.toBeInTheDocument())
    expect(revokeA).toBeDisabled()
    expect(screen.queryByRole('button', { name: 'Отменить связь' })).not.toBeInTheDocument()
    expect(calls.filter(({ method, pathname }) =>
      method === 'POST' && pathname === revokeLinkPath(savedLinkA.id as string))).toHaveLength(0)
  })
})
