import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import { correctionForbiddenMessage } from '@/api/errors'
import {
  assessmentPath, baseRoutes, caseDetail, crmClientA, installFetchMock, jsonResponse, lookupSiteRecord,
  renderApp, revokeLinkPath, savedLinkA, savedLinkC, selectFirstCandidate, siteClientB, type FetchCall, type Route,
} from '@/test/utils'

const linksPath = '/api/v1/links'
const autoNotice = 'Связь уже создана автоматически: карточка ребёнка № 1352 в Bitrix и запись на сайте № 3586. Её можно исправить или отменить в разделе «Сохранённые связи».'
const existingNotice = 'Связь уже сохранена: карточка ребёнка № 1352 в Bitrix и запись на сайте № 3586. Её можно исправить или отменить в разделе «Сохранённые связи».'
const siteConflictMessage = 'Эта запись на сайте уже связана с другим ребёнком из Bitrix. Посмотрите список сохранённых связей — нужная связь, возможно, уже есть.'

function linksRoute(handler: Route['handler']): Route {
  return { method: 'GET', path: linksPath, handler }
}

function caseRoute(handler: Route['handler']): Route {
  return { method: 'GET', path: '/api/v1/matching-cases/3586', handler }
}

function saveBodies(calls: FetchCall[]) {
  return calls.filter(({ method, pathname }) => method === 'POST' && pathname === linksPath)
    .map(({ body }) => body)
}

function assessmentBodies(calls: FetchCall[]) {
  return calls.filter(({ method, pathname }) => method === 'POST' && pathname === assessmentPath)
    .map(({ body }) => body)
}

async function chooseReadyPair(user: ReturnType<typeof userEvent.setup>) {
  renderApp()
  await lookupSiteRecord(user, '3586')
  await selectFirstCandidate(user)
  expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
}

describe('конфликт ручного сохранения 409', () => {
  it('crm_already_linked с автоматическим делом показывает точное уведомление и обновляет список', async () => {
    let conflicted = false
    const detail = caseDetail({
      state: 'linked', allowed_actions: [], linked_crm_id: crmClientA.id,
      linked_link_id: savedLinkA.id, manual_only: false, active_link: savedLinkA,
    })
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse(conflicted ? [savedLinkA] : [])),
      {
        method: 'POST',
        path: linksPath,
        handler: () => {
          conflicted = true
          return jsonResponse({ code: 'crm_already_linked' }, 409)
        },
      },
      caseRoute(() => jsonResponse(detail)),
    ]))
    const user = userEvent.setup()
    await chooseReadyPair(user)
    await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))

    const notice = await screen.findByText(autoNotice)
    expect(notice).toHaveAttribute('role', 'status')
    expect(screen.getAllByText(autoNotice)).toHaveLength(1)
    expect(screen.getAllByRole('alert').filter((element) => element.textContent?.trim())).toEqual([])
    expect(screen.queryByText(/Не удалось сохранить|Что-то пошло не так/)).not.toBeInTheDocument()

    expect(screen.getByLabelText('Номер записи на сайте')).toHaveValue('3586')
    expect(screen.getAllByText(crmClientA.full_name).length).toBeGreaterThan(0)
    expect(screen.getAllByText(siteClientB.full_name).length).toBeGreaterThan(0)
    expect(screen.getByRole('heading', { name: 'Связь уже сохранена' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Сохранить связь' })).toBeDisabled()
    const table = within(await screen.findByRole('table'))
    expect(table.getByText('1352')).toBeVisible()
    expect(table.getByText('3586')).toBeVisible()

    await waitFor(() => expect(
      calls.filter(({ method, pathname }) => method === 'GET' && pathname === linksPath).length,
    ).toBeGreaterThanOrEqual(2))
    await waitFor(() => expect(
      calls.filter(({ method, pathname }) => method === 'GET' && pathname === '/api/v1/matching-cases').length,
    ).toBeGreaterThanOrEqual(2))
    expect(assessmentBodies(calls)).toHaveLength(1)
    expect(saveBodies(calls)).toEqual([
      { crm_id: '1352', site_id: '3586', assessment_token: 'assessment-token' },
    ])
  })

  it('site_already_linked без подтверждающего дела показывает понятную ошибку, сохраняет работу и обновляет список', async () => {
    let conflicted = false
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse(conflicted ? [savedLinkC] : [])),
      {
        method: 'POST',
        path: linksPath,
        handler: () => {
          conflicted = true
          return jsonResponse({ code: 'site_already_linked' }, 409)
        },
      },
      caseRoute(() => jsonResponse({ code: 'case_not_found' }, 404)),
    ]))
    const user = userEvent.setup()
    await chooseReadyPair(user)
    await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))

    const error = await screen.findByText(siteConflictMessage)
    expect(error).toHaveAttribute('role', 'alert')
    expect(screen.getAllByText(siteConflictMessage)).toHaveLength(1)
    expect(screen.queryByText(autoNotice)).not.toBeInTheDocument()
    expect(screen.queryByText(/Связь уже сохранена:/)).not.toBeInTheDocument()

    expect(screen.getByLabelText('Номер записи на сайте')).toHaveValue('3586')
    expect(screen.getAllByText(crmClientA.full_name).length).toBeGreaterThan(0)
    expect(screen.getAllByText(siteClientB.full_name).length).toBeGreaterThan(0)
    expect(screen.getByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Сохранить связь' })).toBeEnabled()
    const table = within(await screen.findByRole('table'))
    expect(table.getByText(savedLinkC.crm_id)).toBeVisible()
    expect(table.getByText(savedLinkC.site_id)).toBeVisible()

    await waitFor(() => expect(
      calls.filter(({ method, pathname }) => method === 'GET' && pathname === linksPath).length,
    ).toBeGreaterThanOrEqual(2))
    await waitFor(() => expect(
      calls.filter(({ method, pathname }) => method === 'GET' && pathname === '/api/v1/matching-cases').length,
    ).toBeGreaterThanOrEqual(2))
    expect(assessmentBodies(calls)).toHaveLength(1)
    expect(saveBodies(calls)).toEqual([
      { crm_id: '1352', site_id: '3586', assessment_token: 'assessment-token' },
    ])
  })

  it('при недоступных действиях не обещает исправить связь в уведомлении о конфликте', async () => {
    let conflicted = false
    const detail = caseDetail({
      state: 'linked', allowed_actions: [], linked_crm_id: crmClientA.id,
      linked_link_id: savedLinkA.id, manual_only: false, active_link: savedLinkA,
    })
    installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse([savedLinkA])),
      {
        method: 'POST',
        path: revokeLinkPath(savedLinkA.id as string),
        handler: () => jsonResponse({ code: 'correction_forbidden' }, 403),
      },
      {
        method: 'POST',
        path: linksPath,
        handler: () => {
          conflicted = true
          return jsonResponse({ code: 'crm_already_linked' }, 409)
        },
      },
      caseRoute(() => jsonResponse(detail)),
    ]))
    const user = userEvent.setup()
    renderApp()
    const region = await screen.findByRole('region', { name: 'Сохранённые связи' })
    await user.click(within(region).getByRole('button', {
      name: `Отменить связь: карточка Bitrix № ${savedLinkA.crm_id} и запись на сайте № ${savedLinkA.site_id}`,
    }))
    const group = await screen.findByRole('group', { name: 'Отменить связь?' })
    await user.click(within(group).getByRole('button', { name: 'Отменить связь' }))
    expect(await screen.findByText(correctionForbiddenMessage)).toBeVisible()
    await user.click(within(group).getByRole('button', { name: 'Оставить связь' }))

    await lookupSiteRecord(user, '3586')
    await selectFirstCandidate(user)
    expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))

    expect(await screen.findByText(
      'Связь уже создана автоматически: карточка ребёнка № 1352 в Bitrix и запись на сайте № 3586.',
    )).toBeVisible()
    expect(screen.queryByText(/Её можно исправить или отменить/)).not.toBeInTheDocument()
    expect(conflicted).toBe(true)
  })

  it('crm_already_linked с ручной связью показывает нейтральное уведомление и сохраняет работу', async () => {
    let conflicted = false
    const detail = caseDetail({
      state: 'linked', allowed_actions: [], linked_crm_id: crmClientA.id,
      linked_link_id: savedLinkA.id, manual_only: true, active_link: savedLinkA,
    })
    const { calls } = installFetchMock(baseRoutes([
      linksRoute(() => jsonResponse(conflicted ? [savedLinkA] : [])),
      {
        method: 'POST',
        path: linksPath,
        handler: () => {
          conflicted = true
          return jsonResponse({ code: 'crm_already_linked' }, 409)
        },
      },
      caseRoute(() => jsonResponse(detail)),
    ]))
    const user = userEvent.setup()
    await chooseReadyPair(user)
    await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))

    const notice = await screen.findByText(existingNotice)
    expect(notice).toHaveAttribute('role', 'status')
    expect(screen.getAllByText(existingNotice)).toHaveLength(1)
    expect(screen.queryByText(autoNotice)).not.toBeInTheDocument()
    expect(screen.getAllByRole('alert').filter((element) => element.textContent?.trim())).toEqual([])
    expect(screen.getByLabelText('Номер записи на сайте')).toHaveValue('3586')
    expect(screen.getAllByText(crmClientA.full_name).length).toBeGreaterThan(0)
    expect(screen.getByRole('heading', { name: 'Связь уже сохранена' })).toBeVisible()
    const table = within(await screen.findByRole('table'))
    expect(table.getByText('1352')).toBeVisible()
    expect(saveBodies(calls)).toEqual([
      { crm_id: '1352', site_id: '3586', assessment_token: 'assessment-token' },
    ])
  })
})
