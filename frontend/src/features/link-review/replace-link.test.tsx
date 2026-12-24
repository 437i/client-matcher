import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import { correctionForbiddenMessage } from '@/api/errors'
import { savedLinkEditButtonId } from '@/lib/linkCorrection'
import {
  assessmentPath, baseRoutes, confirmationAssessment, crmClientC, installFetchMock, jsonResponse,
  lookupSiteRecord, readyAssessment, renderApp, replaceLinkPath, savedLinkA, savedLinkC,
  selectFirstCandidate, siteClientB, type FetchCall, type Route,
} from '@/test/utils'

const oldLinkId = savedLinkA.id as string
const linksPath = '/api/v1/links'
const replacementHeading = 'Исправление сохранённой связи'
const bannerText = 'Сейчас сохранена связь: карточка Bitrix № 1352 и запись на сайте № 3586. Выберите правильную карточку и подтвердите замену. Старая связь не изменится, пока вы не подтвердите замену.'
const editButtonName = `Исправить связь: карточка Bitrix № ${savedLinkA.crm_id} и запись на сайте № ${savedLinkA.site_id}`
const revokeButtonName = `Отменить связь: карточка Bitrix № ${savedLinkA.crm_id} и запись на сайте № ${savedLinkA.site_id}`
const successNotice = 'Связь исправлена. Теперь сохранена связь: карточка ребёнка № 1354 в Bitrix и запись на сайте № 3586.'

function linksRoute(handler: Route['handler']): Route {
  return { method: 'GET', path: linksPath, handler }
}

function replaceRoute(handler: Route['handler']): Route {
  return { method: 'POST', path: replaceLinkPath(oldLinkId), handler }
}

function assessmentBodies(calls: FetchCall[]) {
  return calls.filter(({ method, pathname }) => method === 'POST' && pathname === assessmentPath)
    .map(({ body }) => body)
}

function replaceBodies(calls: FetchCall[]) {
  return calls.filter(({ method, pathname }) => method === 'POST' && pathname === replaceLinkPath(oldLinkId))
    .map(({ body }) => body)
}

const replaceErrorCases: [string, Route['handler'], string][] = [
  [
    'сетевой сбой',
    () => { throw new TypeError('Failed to fetch') },
    'Не удалось получить данные. Проверьте подключение и попробуйте ещё раз.',
  ],
  [
    '400 invalid_comment',
    () => jsonResponse({ code: 'invalid_comment' }, 400),
    'Проверьте комментарий: он должен быть не длиннее 1000 символов.',
  ],
  [
    '413 request_too_large',
    () => jsonResponse({ code: 'request_too_large' }, 413),
    'Не удалось отправить данные: текст слишком большой. Сократите его и попробуйте ещё раз.',
  ],
]

async function startReplacement(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole('button', { name: editButtonName }))
  const heading = await screen.findByRole('heading', { name: replacementHeading })
  expect(heading).toBeVisible()
  expect(heading).toHaveFocus()
  expect(screen.getByText(bannerText)).toBeVisible()
  await screen.findByRole('button', { name: /^выбрать: Королёв Пётр/ })
}

describe('замена сохранённой связи', () => {
  it('показывает последствия на месте, сохраняет прежнюю связь до подтверждения и обновляет список', async () => {
    let replaced = false
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse(replaced ? [savedLinkC] : [savedLinkA])),
      replaceRoute(() => {
        replaced = true
        return jsonResponse(savedLinkC, 201)
      }),
    ]))
    const user = userEvent.setup()
    renderApp()
    await startReplacement(user)
    await user.click(await screen.findByRole('button', { name: /^выбрать: Королёв Пётр/ }))
    expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
    expect(assessmentBodies(calls)).toEqual([
      { crm_id: '1354', site_id: '3586', replace_link_id: oldLinkId },
    ])

    const trigger = screen.getByRole('button', { name: 'Заменить связь' })
    await user.click(trigger)
    const panel = await screen.findByRole('group', { name: 'Заменить связь?' })
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(panel).toHaveTextContent(
      'Связь между карточкой Bitrix № 1352 и записью на сайте № 3586 будет отменена.',
    )
    expect(panel).toHaveTextContent(
      'Вместо неё сохранится связь между карточкой Bitrix № 1354 и записью на сайте № 3586.',
    )
    expect(panel).toHaveTextContent(
      /Пока вы не подтвердите замену, прежняя связь остаётся действующей\.\s+Если замена не получится, прежняя связь тоже останется\./,
    )
    expect(panel).toHaveTextContent(
      'Старые номера освободятся; автоматически прежняя пара больше не создаётся.',
    )
    expect(within(panel).getByRole('button', { name: 'Оставить как есть' })).toHaveFocus()
    expect(replaceBodies(calls)).toEqual([])
    expect(within(screen.getByRole('table')).getByText('1352')).toBeVisible()

    await user.keyboard('{Escape}')
    expect(screen.queryByRole('group', { name: 'Заменить связь?' })).not.toBeInTheDocument()
    const restoredTrigger = screen.getByRole('button', { name: 'Заменить связь' })
    expect(restoredTrigger).toHaveFocus()
    expect(replaceBodies(calls)).toEqual([])
    expect(within(screen.getByRole('table')).getByText('1352')).toBeVisible()

    await user.click(restoredTrigger)
    const reopened = await screen.findByRole('group', { name: 'Заменить связь?' })
    const comment = within(reopened).getByRole('textbox', { name: 'Комментарий к исправлению' })
    fireEvent.change(comment, { target: { value: '  Ошибочная карточка  ' } })
    await user.click(within(reopened).getByRole('button', { name: 'Заменить связь' }))

    await waitFor(() => expect(replaceBodies(calls)).toHaveLength(1))
    expect(replaceBodies(calls)).toEqual([{
      crm_id: '1354', site_id: '3586', assessment_token: 'assessment-token', comment: 'Ошибочная карточка',
    }])
    const notice = await screen.findByText(successNotice)
    expect(notice).toHaveAttribute('role', 'status')
    expect(notice).toHaveFocus()
    expect(screen.queryByRole('heading', { name: replacementHeading })).not.toBeInTheDocument()
    await waitFor(() => {
      const table = within(screen.getByRole('table'))
      expect(table.getByText('1354')).toBeVisible()
      expect(table.queryByText('1352')).not.toBeInTheDocument()
    })
  })

  it('передаёт подтверждение, причину и комментарий для оценки, требующей подтверждения', async () => {
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse([savedLinkA])),
      {
        method: 'POST',
        path: assessmentPath,
        handler: () => confirmationAssessment({ crm_client: crmClientC, site_client: siteClientB }),
      },
      replaceRoute(() => {
        return jsonResponse(savedLinkC, 201)
      }),
    ]))
    const user = userEvent.setup()
    renderApp()
    await startReplacement(user)
    await user.click(await screen.findByRole('button', { name: /^выбрать: Королёв Пётр/ }))
    expect(await screen.findByRole('heading', { name: 'Требуется подтверждение' })).toBeVisible()
    const trigger = screen.getByRole('button', { name: 'Заменить связь' })
    expect(trigger).toBeDisabled()
    expect(trigger).toHaveAccessibleDescription('Отметьте совпадение, чтобы заменить связь.')

    await user.click(screen.getByRole('checkbox', { name: 'Подтверждаю, что это один и тот же человек' }))
    await user.type(screen.getByRole('textbox', { name: 'Причина подтверждения' }), '  Сверено вручную  ')
    await user.click(screen.getByRole('button', { name: 'Заменить связь' }))
    const panel = await screen.findByRole('group', { name: 'Заменить связь?' })
    const comment = within(panel).getByRole('textbox', { name: 'Комментарий к исправлению' })
    fireEvent.change(comment, { target: { value: 'я'.repeat(1001) } })
    expect(within(panel).getByText('Сократите комментарий до 1000 символов.')).toBeVisible()
    expect(comment).toHaveAttribute('aria-invalid', 'true')
    expect(within(panel).getByRole('button', { name: 'Заменить связь' })).toBeDisabled()
    fireEvent.change(comment, { target: { value: 'Заменяю' } })
    await user.click(within(panel).getByRole('button', { name: 'Заменить связь' }))

    await waitFor(() => expect(replaceBodies(calls)).toHaveLength(1))
    expect(replaceBodies(calls)).toEqual([{
      crm_id: '1354', site_id: '3586', assessment_token: 'assessment-token',
      confirmed: true, reason: 'Сверено вручную', comment: 'Заменяю',
    }])
    expect(await screen.findByText(successNotice)).toBeVisible()
  })

  it('при ошибке сохраняет прежнюю связь, выбранную карточку и комментарий и позволяет повторить', async () => {
    let replaced = false
    let attempts = 0
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse(replaced ? [savedLinkC] : [savedLinkA])),
      replaceRoute(() => {
        attempts += 1
        if (attempts === 1) return jsonResponse({ code: 'service_unavailable' }, 503)
        replaced = true
        return jsonResponse(savedLinkC, 201)
      }),
    ]))
    const user = userEvent.setup()
    renderApp()
    await startReplacement(user)
    await user.click(await screen.findByRole('button', { name: /^выбрать: Королёв Пётр/ }))
    expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Заменить связь' }))
    const panel = await screen.findByRole('group', { name: 'Заменить связь?' })
    const comment = within(panel).getByRole('textbox', { name: 'Комментарий к исправлению' })
    await user.type(comment, 'Повторить замену')
    await user.click(within(panel).getByRole('button', { name: 'Заменить связь' }))

    expect(await screen.findByText('Данные временно недоступны. Попробуйте повторить действие.'))
      .toHaveAttribute('role', 'alert')
    await waitFor(() => expect(screen.getByText('Данные временно недоступны. Попробуйте повторить действие.'))
      .toHaveFocus())
    await user.type(comment, ' уточнение')
    expect(comment).toHaveValue('Повторить замену уточнение')
    expect(comment).toHaveFocus()
    expect(screen.getByText('Данные временно недоступны. Попробуйте повторить действие.'))
      .toBeVisible()
    expect(panel).toBeVisible()
    expect(within(panel).getByRole('button', { name: 'Заменить связь' })).toBeEnabled()
    expect(screen.getByRole('heading', { name: replacementHeading })).toBeVisible()
    expect(screen.getAllByText(crmClientC.full_name).length).toBeGreaterThan(0)
    const table = within(screen.getByRole('table'))
    expect(table.getByText('1352')).toBeVisible()
    expect(table.queryByText('1354')).not.toBeInTheDocument()
    expect(screen.queryByText(successNotice)).not.toBeInTheDocument()

    await user.click(within(panel).getByRole('button', { name: 'Заменить связь' }))
    await waitFor(() => expect(replaceBodies(calls)).toHaveLength(2))
    expect(replaceBodies(calls)).toEqual([
      { crm_id: '1354', site_id: '3586', assessment_token: 'assessment-token', comment: 'Повторить замену' },
      { crm_id: '1354', site_id: '3586', assessment_token: 'assessment-token', comment: 'Повторить замену уточнение' },
    ])
    expect(await screen.findByText(successNotice)).toBeVisible()
  })

  it.each(replaceErrorCases)(
    'при ошибке %s сохраняет прежнюю связь, выбранную пару и комментарий без повтора',
    async (_, handler, message) => {
      const { calls } = installFetchMock(baseRoutes([
        linksRoute(() => jsonResponse([savedLinkA])),
        replaceRoute(handler),
      ]))
      const user = userEvent.setup()
      renderApp()
      await startReplacement(user)
      await user.click(await screen.findByRole('button', { name: /^выбрать: Королёв Пётр/ }))
      expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
      await user.click(screen.getByRole('button', { name: 'Заменить связь' }))
      const panel = await screen.findByRole('group', { name: 'Заменить связь?' })
      const comment = within(panel).getByRole('textbox', { name: 'Комментарий к исправлению' })
      await user.type(comment, 'Ошибочная карточка')
      await user.click(within(panel).getByRole('button', { name: 'Заменить связь' }))

      const error = await screen.findByText(message)
      expect(error).toHaveAttribute('role', 'alert')
      await waitFor(() => expect(error).toHaveFocus())
      expect(panel).toBeVisible()
      expect(comment).toHaveValue('Ошибочная карточка')
      expect(screen.getByRole('heading', { name: replacementHeading })).toBeVisible()
      expect(screen.getAllByText(crmClientC.full_name).length).toBeGreaterThan(0)
      expect(screen.getAllByText(siteClientB.full_name).length).toBeGreaterThan(0)
      const table = within(screen.getByRole('table'))
      expect(table.getByText('1352')).toBeVisible()
      expect(table.queryByText('1354')).not.toBeInTheDocument()
      expect(replaceBodies(calls)).toHaveLength(1)
      expect(assessmentBodies(calls)).toHaveLength(1)
    },
  )

  it('при 422 confirmation_required перепроверяет пару с заменой, сохраняет комментарий и не повторяет замену', async () => {
    let assessmentCalls = 0
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse([savedLinkA])),
      {
        method: 'POST',
        path: assessmentPath,
        handler: () => {
          assessmentCalls += 1
          return readyAssessment({
            token: `token-${assessmentCalls}`, crm_client: crmClientC, site_client: siteClientB,
          })
        },
      },
      replaceRoute(() => jsonResponse({ code: 'confirmation_required' }, 422)),
    ]))
    const user = userEvent.setup()
    renderApp()
    await startReplacement(user)
    await user.click(await screen.findByRole('button', { name: /^выбрать: Королёв Пётр/ }))
    expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Заменить связь' }))
    const panel = await screen.findByRole('group', { name: 'Заменить связь?' })
    await user.type(within(panel).getByRole('textbox', { name: 'Комментарий к исправлению' }), 'Ошибочная карточка')
    await user.click(within(panel).getByRole('button', { name: 'Заменить связь' }))

    expect(await screen.findByText('Для сохранения этой пары нужно подтвердить совпадение.'))
      .toHaveAttribute('role', 'alert')
    await waitFor(() => expect(assessmentBodies(calls)).toHaveLength(2))
    expect(assessmentBodies(calls)).toEqual([
      { crm_id: '1354', site_id: '3586', replace_link_id: oldLinkId },
      { crm_id: '1354', site_id: '3586', replace_link_id: oldLinkId },
    ])
    expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
    expect(replaceBodies(calls)).toHaveLength(1)
    expect(screen.getByRole('heading', { name: replacementHeading })).toBeVisible()
    expect(screen.getAllByText(crmClientC.full_name).length).toBeGreaterThan(0)
    const table = within(screen.getByRole('table'))
    expect(table.getByText('1352')).toBeVisible()
    expect(table.queryByText('1354')).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Заменить связь' }))
    const reopened = await screen.findByRole('group', { name: 'Заменить связь?' })
    expect(within(reopened).getByRole('textbox', { name: 'Комментарий к исправлению' }))
      .toHaveValue('Ошибочная карточка')
    expect(replaceBodies(calls)).toHaveLength(1)
  })

  it('при 409 assessment_expired перепроверяет пару с тем же replace_link_id и сохраняет комментарий', async () => {
    let assessmentCalls = 0
    let replaceAttempts = 0
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse([savedLinkA])),
      {
        method: 'POST',
        path: assessmentPath,
        handler: () => {
          assessmentCalls += 1
          return readyAssessment({
            token: `token-${assessmentCalls}`, crm_client: crmClientC, site_client: siteClientB,
          })
        },
      },
      replaceRoute(() => {
        replaceAttempts += 1
        return jsonResponse({ code: 'assessment_expired' }, 409)
      }),
    ]))
    const user = userEvent.setup()
    renderApp()
    await startReplacement(user)
    await user.click(await screen.findByRole('button', { name: /^выбрать: Королёв Пётр/ }))
    expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Заменить связь' }))
    const panel = await screen.findByRole('group', { name: 'Заменить связь?' })
    await user.type(within(panel).getByRole('textbox', { name: 'Комментарий к исправлению' }), 'Ошибочная карточка')
    await user.click(within(panel).getByRole('button', { name: 'Заменить связь' }))

    await waitFor(() => expect(replaceAttempts).toBe(1))
    await waitFor(() => expect(assessmentBodies(calls)).toHaveLength(2))
    expect(assessmentBodies(calls)).toEqual([
      { crm_id: '1354', site_id: '3586', replace_link_id: oldLinkId },
      { crm_id: '1354', site_id: '3586', replace_link_id: oldLinkId },
    ])
    expect(screen.getByText('Не удалось сохранить связь: срок проверки истёк.')).toBeVisible()
    expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
    expect(replaceBodies(calls)).toHaveLength(1)
    expect(screen.getByRole('heading', { name: replacementHeading })).toBeVisible()
    expect(screen.getAllByText(crmClientC.full_name).length).toBeGreaterThan(0)
    const table = within(screen.getByRole('table'))
    expect(table.getByText('1352')).toBeVisible()
    expect(table.queryByText('1354')).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Заменить связь' }))
    const reopened = await screen.findByRole('group', { name: 'Заменить связь?' })
    expect(within(reopened).getByRole('textbox', { name: 'Комментарий к исправлению' }))
      .toHaveValue('Ошибочная карточка')
    expect(replaceBodies(calls)).toHaveLength(1)
  })

  it('после устаревшей оценки проверяет пару заново с той же заменой и сохраняет комментарий', async () => {
    let replaced = false
    let assessmentCalls = 0
    let replaceAttempts = 0
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse(replaced ? [savedLinkC] : [savedLinkA])),
      {
        method: 'POST',
        path: assessmentPath,
        handler: () => {
          assessmentCalls += 1
          return readyAssessment({
            token: `token-${assessmentCalls}`, crm_client: crmClientC, site_client: siteClientB,
          })
        },
      },
      replaceRoute(() => {
        replaceAttempts += 1
        if (replaceAttempts === 1) return jsonResponse({ code: 'assessment_stale' }, 409)
        replaced = true
        return jsonResponse(savedLinkC, 201)
      }),
    ]))
    const user = userEvent.setup()
    renderApp()
    await startReplacement(user)
    await user.click(await screen.findByRole('button', { name: /^выбрать: Королёв Пётр/ }))
    expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Заменить связь' }))
    const panel = await screen.findByRole('group', { name: 'Заменить связь?' })
    await user.type(within(panel).getByRole('textbox', { name: 'Комментарий к исправлению' }), 'Ошибочная карточка')
    await user.click(within(panel).getByRole('button', { name: 'Заменить связь' }))

    await waitFor(() => expect(replaceAttempts).toBe(1))
    await waitFor(() => expect(assessmentBodies(calls)).toHaveLength(2))
    expect(assessmentBodies(calls)).toEqual([
      { crm_id: '1354', site_id: '3586', replace_link_id: oldLinkId },
      { crm_id: '1354', site_id: '3586', replace_link_id: oldLinkId },
    ])
    expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
    expect(screen.queryByRole('group', { name: 'Заменить связь?' })).not.toBeInTheDocument()
    expect(screen.getAllByText(crmClientC.full_name).length).toBeGreaterThan(0)
    const focused = document.activeElement
    const replaceButton = screen.getByRole('button', { name: 'Заменить связь' })
    const bannerCancel = screen.getByRole('button', { name: 'Оставить как есть' })
    expect(focused).not.toBe(document.body)
    expect([replaceButton, bannerCancel]).toContain(focused)

    await user.click(screen.getByRole('button', { name: 'Заменить связь' }))
    const reopened = await screen.findByRole('group', { name: 'Заменить связь?' })
    expect(within(reopened).getByRole('textbox', { name: 'Комментарий к исправлению' }))
      .toHaveValue('Ошибочная карточка')
    await user.click(within(reopened).getByRole('button', { name: 'Заменить связь' }))

    await waitFor(() => expect(replaceBodies(calls)).toHaveLength(2))
    expect(replaceBodies(calls)).toEqual([
      { crm_id: '1354', site_id: '3586', assessment_token: 'token-1', comment: 'Ошибочная карточка' },
      { crm_id: '1354', site_id: '3586', assessment_token: 'token-2', comment: 'Ошибочная карточка' },
    ])
    expect(await screen.findByText(successNotice)).toBeVisible()
  })

  it('при отказе в правах на замену сохраняет режим, панель и комментарий и отключает действия', async () => {
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse([savedLinkA])),
      replaceRoute(() => jsonResponse({ code: 'correction_forbidden' }, 403)),
    ]))
    const user = userEvent.setup()
    renderApp()
    await startReplacement(user)
    await user.click(await screen.findByRole('button', { name: /^выбрать: Королёв Пётр/ }))
    expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Заменить связь' }))
    const panel = await screen.findByRole('group', { name: 'Заменить связь?' })
    const comment = within(panel).getByRole('textbox', { name: 'Комментарий к исправлению' })
    await user.type(comment, 'Ошибочная карточка')
    await user.click(within(panel).getByRole('button', { name: 'Заменить связь' }))

    const error = await screen.findByText(correctionForbiddenMessage)
    expect(error).toHaveAttribute('role', 'alert')
    await waitFor(() => expect(error).toHaveFocus())
    expect(screen.getAllByText(correctionForbiddenMessage)).toHaveLength(1)
    expect(screen.getByText('Действия исправления и отмены сейчас недоступны.')).toBeVisible()
    expect(panel).toBeVisible()
    expect(comment).toHaveValue('Ошибочная карточка')
    expect(within(panel).getByRole('button', { name: 'Заменить связь' })).toBeDisabled()
    expect(within(panel).getByRole('button', { name: 'Оставить как есть' })).toBeEnabled()
    expect(screen.getByRole('heading', { name: replacementHeading })).toBeVisible()
    expect(screen.getByText(bannerText)).toBeVisible()
    const region = screen.getByRole('region', { name: 'Сохранённые связи' })
    expect(within(region).getByRole('button', { name: editButtonName })).toBeDisabled()
    expect(within(region).getByRole('button', { name: revokeButtonName })).toBeDisabled()
    const table = within(screen.getByRole('table'))
    expect(table.getByText('1352')).toBeVisible()
    expect(table.queryByText('1354')).not.toBeInTheDocument()
    expect(screen.queryByText(successNotice)).not.toBeInTheDocument()
    expect(replaceBodies(calls)).toHaveLength(1)
    expect(replaceBodies(calls)[0]).toMatchObject({ crm_id: '1354', site_id: '3586', comment: 'Ошибочная карточка' })

    await user.click(within(panel).getByRole('button', { name: 'Оставить как есть' }))
    expect(screen.queryByRole('group', { name: 'Заменить связь?' })).not.toBeInTheDocument()
    const bannerCancel = screen.getByRole('button', { name: 'Оставить как есть' })
    expect(bannerCancel).toHaveFocus()
    expect(screen.getByRole('button', { name: 'Заменить связь' })).toBeDisabled()
    expect(screen.getByRole('heading', { name: replacementHeading })).toBeVisible()
    expect(replaceBodies(calls)).toHaveLength(1)

    await user.click(bannerCancel)
    expect(screen.queryByRole('heading', { name: replacementHeading })).not.toBeInTheDocument()
    expect(screen.queryByText(bannerText)).not.toBeInTheDocument()
    expect(screen.getAllByText(crmClientC.full_name).length).toBeGreaterThan(0)
    expect(screen.getAllByText(siteClientB.full_name).length).toBeGreaterThan(0)
    expect(within(screen.getByRole('table')).getByText('1352')).toBeVisible()
    expect(within(region).getByRole('button', { name: editButtonName })).toBeDisabled()
    expect(screen.queryByText('Действия исправления и отмены сейчас недоступны.')).not.toBeInTheDocument()
    expect(screen.getAllByText(correctionForbiddenMessage)).toHaveLength(1)
    expect(screen.getByText(correctionForbiddenMessage)).toBeVisible()
    expect(replaceBodies(calls)).toHaveLength(1)
  })

  it('при отказе в правах на оценку замены снимает режим и показывает ошибку с фокусом', async () => {
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse([savedLinkA])),
      {
        method: 'POST',
        path: assessmentPath,
        handler: ({ body }) => {
          const request = body as { replace_link_id?: string }
          return request.replace_link_id
            ? jsonResponse({ code: 'correction_forbidden' }, 403)
            : readyAssessment({ crm_client: crmClientC, site_client: siteClientB })
        },
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await startReplacement(user)
    await user.click(await screen.findByRole('button', { name: /^выбрать: Королёв Пётр/ }))

    const alert = await screen.findByText(correctionForbiddenMessage)
    expect(alert).toHaveAttribute('role', 'alert')
    await waitFor(() => expect(alert).toHaveFocus())
    expect(screen.getAllByText(correctionForbiddenMessage)).toHaveLength(1)
    expect(screen.getByText('Действия исправления и отмены сейчас недоступны.')).toBeVisible()
    expect(screen.queryByRole('heading', { name: replacementHeading })).not.toBeInTheDocument()
    expect(screen.queryByText(bannerText)).not.toBeInTheDocument()
    expect(screen.getAllByText(crmClientC.full_name).length).toBeGreaterThan(0)
    expect(screen.getAllByText(siteClientB.full_name).length).toBeGreaterThan(0)
    expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
    expect(screen.queryByText('Проверяем пару…')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Сохранить связь' })).toBeEnabled()
    const region = screen.getByRole('region', { name: 'Сохранённые связи' })
    expect(within(region).getByRole('button', { name: editButtonName })).toBeDisabled()
    expect(within(region).getByRole('button', { name: revokeButtonName })).toBeDisabled()
    const table = within(screen.getByRole('table'))
    expect(table.getByText('1352')).toBeVisible()
    expect(table.queryByText('1354')).not.toBeInTheDocument()
    await waitFor(() => expect(assessmentBodies(calls)).toEqual([
      { crm_id: '1354', site_id: '3586', replace_link_id: oldLinkId },
      { crm_id: '1354', site_id: '3586' },
    ]))
    expect(replaceBodies(calls)).toEqual([])
  })

  it('при 403 оценки без режима исправления показывает ошибку пары и не оставляет проверку висеть', async () => {
    installFetchMock(baseRoutes([
      {
        method: 'POST',
        path: assessmentPath,
        handler: () => jsonResponse({ code: 'correction_forbidden' }, 403),
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user, '3586')
    await selectFirstCandidate(user)

    expect((await screen.findAllByText(correctionForbiddenMessage)).length).toBeGreaterThanOrEqual(1)
    expect(screen.queryByText('Проверяем пару…')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Повторить проверку пары' })).toBeVisible()
    expect(screen.getByText('Действия исправления и отмены сейчас недоступны.')).toBeVisible()
  })

  it('при 404 на замену снимает режим, убирает строку, показывает alert с фокусом и обновляет списки', async () => {
    let missing = false
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse(missing ? [] : [savedLinkA])),
      replaceRoute(() => {
        missing = true
        return jsonResponse({ code: 'link_not_found' }, 404)
      }),
    ]))
    const user = userEvent.setup()
    renderApp()
    await startReplacement(user)
    await user.click(await screen.findByRole('button', { name: /^выбрать: Королёв Пётр/ }))
    expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Заменить связь' }))
    const panel = await screen.findByRole('group', { name: 'Заменить связь?' })
    await user.click(within(panel).getByRole('button', { name: 'Заменить связь' }))

    const errorText = 'Связь не найдена. Обновите список сохранённых связей.'
    const alert = await screen.findByText(errorText)
    expect(alert).toHaveAttribute('role', 'alert')
    await waitFor(() => expect(alert).toHaveFocus())
    expect(screen.getAllByText(errorText)).toHaveLength(1)
    expect(screen.queryByText(successNotice)).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: replacementHeading })).not.toBeInTheDocument()
    expect(screen.queryByRole('group', { name: 'Заменить связь?' })).not.toBeInTheDocument()
    expect(screen.getAllByText(crmClientC.full_name).length).toBeGreaterThan(0)
    expect(screen.getAllByText(siteClientB.full_name).length).toBeGreaterThan(0)
    expect(await screen.findByText(
      'Пока ни одной связи нет. Когда вы сохраните первую, она появится в этом списке.',
    )).toBeVisible()
    expect(screen.queryByRole('table')).not.toBeInTheDocument()
    expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
    expect(screen.queryByText('Проверяем пару…')).not.toBeInTheDocument()
    await waitFor(() => expect(assessmentBodies(calls)).toEqual([
      { crm_id: '1354', site_id: '3586', replace_link_id: oldLinkId },
      { crm_id: '1354', site_id: '3586' },
    ]))
    await waitFor(() => expect(
      calls.filter(({ method, pathname }) => method === 'GET' && pathname === linksPath).length,
    ).toBeGreaterThanOrEqual(2))
    await waitFor(() => expect(
      calls.filter(({ method, pathname }) => method === 'GET' && pathname === '/api/v1/matching-cases').length,
    ).toBeGreaterThanOrEqual(2))
    expect(replaceBodies(calls)).toHaveLength(1)
  })

  it.each([
    [
      'crm_already_linked',
      'Карточка этого ребёнка уже связана с другой записью на сайте. Посмотрите список сохранённых связей — нужная связь, возможно, уже есть.',
    ],
    [
      'site_already_linked',
      'Эта запись на сайте уже связана с другим ребёнком из Bitrix. Посмотрите список сохранённых связей — нужная связь, возможно, уже есть.',
    ],
  ])('при 409 %s сохраняет прежнюю связь, выбранную пару и комментарий', async (code, message) => {
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse([savedLinkA])),
      replaceRoute(() => jsonResponse({ code }, 409)),
    ]))
    const user = userEvent.setup()
    renderApp()
    await startReplacement(user)
    await user.click(await screen.findByRole('button', { name: /^выбрать: Королёв Пётр/ }))
    expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Заменить связь' }))
    const panel = await screen.findByRole('group', { name: 'Заменить связь?' })
    const comment = within(panel).getByRole('textbox', { name: 'Комментарий к исправлению' })
    await user.type(comment, 'Ошибочная карточка')
    await user.click(within(panel).getByRole('button', { name: 'Заменить связь' }))

    const error = await screen.findByText(message)
    expect(error).toHaveAttribute('role', 'alert')
    expect(panel).toBeVisible()
    expect(comment).toHaveValue('Ошибочная карточка')
    expect(within(panel).getByRole('button', { name: 'Заменить связь' })).toBeEnabled()
    expect(screen.getByRole('heading', { name: replacementHeading })).toBeVisible()
    expect(screen.getByText(bannerText)).toBeVisible()
    expect(screen.getAllByText(crmClientC.full_name).length).toBeGreaterThan(0)
    expect(screen.getAllByText(siteClientB.full_name).length).toBeGreaterThan(0)
    const table = within(screen.getByRole('table'))
    expect(table.getByText('1352')).toBeVisible()
    expect(table.queryByText('1354')).not.toBeInTheDocument()
    expect(assessmentBodies(calls)).toHaveLength(1)
    expect(replaceBodies(calls)).toHaveLength(1)
    expect(replaceBodies(calls)[0]).toMatchObject({
      crm_id: '1354', site_id: '3586', comment: 'Ошибочная карточка',
    })
    await waitFor(() => expect(
      calls.filter(({ method, pathname }) => method === 'GET' && pathname === linksPath).length,
    ).toBeGreaterThanOrEqual(2))
  })

  it('не заменяет связь той же самой парой и объясняет выбор', async () => {
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse([savedLinkA])),
    ]))
    const user = userEvent.setup()
    renderApp()
    await startReplacement(user)
    await user.click(await screen.findByRole('button', { name: /^выбрать: Иванов Иван/ }))

    expect(await screen.findByRole('heading', { name: 'Связь уже сохранена' })).toBeVisible()
    expect(screen.getByText(
      'Эта связь уже сохранена. Выберите другую карточку или закройте исправление без изменений.',
    )).toBeVisible()
    const replace = screen.getByRole('button', { name: 'Заменить связь' })
    expect(replace).toBeDisabled()
    await user.click(replace)
    expect(screen.queryByRole('group', { name: 'Заменить связь?' })).not.toBeInTheDocument()
    expect(replaceBodies(calls)).toEqual([])
    expect(within(screen.getByRole('table')).getByText('1352')).toBeVisible()
  })

  it('выходит из исправления кнопкой баннера без запроса и возвращает фокус на «Исправить связь»', async () => {
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse([savedLinkA])),
    ]))
    const user = userEvent.setup()
    renderApp()
    await startReplacement(user)
    const editButton = document.getElementById(savedLinkEditButtonId(savedLinkA.id as string))
    expect(editButton).toBeInstanceOf(HTMLButtonElement)
    expect(editButton).toBeDisabled()

    await user.click(screen.getByRole('button', { name: 'Оставить как есть' }))
    expect(screen.queryByRole('heading', { name: replacementHeading })).not.toBeInTheDocument()
    expect(screen.queryByText(bannerText)).not.toBeInTheDocument()
    expect(replaceBodies(calls)).toEqual([])
    expect(within(screen.getByRole('table')).getByText('1352')).toBeVisible()
    await waitFor(() => expect(editButton).toHaveFocus())
    expect(editButton).toBeEnabled()
  })
})
