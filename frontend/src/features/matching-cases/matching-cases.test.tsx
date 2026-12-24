import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import {
  baseRoutes, caseDetail, crmClientA, crmClientC, installFetchMock, jsonResponse, lookupSiteRecord,
  matchingCase, renderApp, siteClientD, type Route,
} from '@/test/utils'

function listRoute(byScope: (scope: string, cursor: string | null) => Response): Route {
  return {
    method: 'GET',
    path: '/api/v1/matching-cases',
    handler: (call) => {
      const url = new URL(call.url, 'http://localhost')
      return byScope(url.searchParams.get('scope') ?? '', url.searchParams.get('cursor'))
    },
  }
}

function caseDetailPath(siteId: string): string {
  return `/api/v1/matching-cases/${siteId}`
}

describe('результаты и дела на проверке', () => {
  it('показывает группы сверху вниз и простые тексты состояний без внутренних кодов', async () => {
    const openCases = [
      matchingCase({ site_id: '3586', state: 'needs_review', candidate_count: 2, allowed_actions: ['retry_search'] }),
      matchingCase({ site_id: '3587', state: 'no_candidates', candidate_count: 0, allowed_actions: ['retry_search'] }),
      matchingCase({ site_id: '3588', state: 'insufficient_data', candidate_count: 0, allowed_actions: ['retry_search'] }),
      matchingCase({ site_id: '3589', state: 'search_failed', candidate_count: 0, allowed_actions: ['retry_search'], reason_code: 'crm_source_unavailable' }),
      matchingCase({ site_id: '3590', state: 'retry_wait', candidate_count: 0, allowed_actions: [] }),
      matchingCase({ site_id: '3591', state: 'pending', candidate_count: 0, allowed_actions: [] }),
    ]
    const closedCases = [
      matchingCase({
        site_id: '3592', state: 'linked', candidate_count: 1, allowed_actions: [],
        linked_crm_id: crmClientA.id, linked_link_id: '8b5f2a5e-7f1d-4c67-9d3a-6f3c7b8d9e10',
      }),
    ]
    installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? openCases : closedCases })),
    ]))
    renderApp()

    const openRegion = await screen.findByRole('region', { name: 'Требуют внимания' })
    const closedRegion = screen.getByRole('region', { name: 'Связи созданы' })
    expect(
      openRegion.compareDocumentPosition(closedRegion) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()

    expect(await within(openRegion).findByText('Нужно выбрать карточку')).toBeVisible()
    expect(within(openRegion).getByText('Карточки не найдены')).toBeVisible()
    expect(within(openRegion).getByText('Недостаточно данных для сравнения')).toBeVisible()
    expect(within(openRegion).getAllByText('Поиск не завершён — повторите позже')).toHaveLength(2)
    expect(within(openRegion).getByText('Поиск ещё не выполнен')).toBeVisible()
    expect(within(openRegion).getByText('Кандидатов: 2')).toBeVisible()
    expect(within(closedRegion).getByText('Связь создана')).toBeVisible()
    expect(within(closedRegion).queryByText('Нужно выбрать карточку')).not.toBeInTheDocument()

    const retryButtons = within(openRegion).getAllByRole('button', { name: /^Повторить поиск:/ })
    expect(retryButtons).toHaveLength(4)
    expect(within(closedRegion).queryByRole('button', { name: /^Повторить поиск:/ })).not.toBeInTheDocument()
    expect(within(openRegion).getAllByRole('button', { name: /^Открыть:/ })).toHaveLength(6)

    expect(screen.queryByText(/needs_review|no_candidates|retry_search|reason_code|crm_source_unavailable/)).not.toBeInTheDocument()
  })

  it('открывает дело без сохранения связи и без автоматического поиска', async () => {
    const { calls } = installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? [matchingCase({ site_id: '3586', candidate_count: 2 })] : [] })),
      {
        method: 'GET',
        path: caseDetailPath('3586'),
        handler: () => jsonResponse(caseDetail({
          candidates: [
            { crm_id: crmClientA.id, crm: crmClientA },
            { crm_id: crmClientC.id, crm: crmClientC },
          ],
        })),
      },
    ]))
    const user = userEvent.setup()
    renderApp()

    await user.click(await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3586' }))

    const heading = await screen.findByRole('heading', { name: /^Открытое дело/ })
    expect(heading).toBeVisible()
    expect(heading).toHaveFocus()
    const candidates = await screen.findByRole('region', { name: 'Найденные дети' })
    expect(within(candidates).getByRole('button', { name: /^выбрать: Иванов Иван/ })).toBeVisible()
    expect(within(candidates).getByRole('button', { name: /^выбрать: Королёв Пётр/ })).toBeVisible()
    expect(screen.getByRole('textbox', { name: 'Номер записи на сайте' })).toHaveValue('3586')
    expect(screen.getByText('База сайта')).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Сохранить связь' })).not.toBeInTheDocument()

    expect(calls.filter(({ method }) => method === 'POST')).toEqual([])
    expect(calls.filter(({ method, pathname }) => method === 'GET' && pathname === caseDetailPath('3586'))).toHaveLength(1)
  })

  it('сохраняет текущую работу при отмене открытия и заменяет её только после подтверждения', async () => {
    const { calls } = installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? [matchingCase({ site_id: '3587', candidate_count: 1 })] : [] })),
      {
        method: 'GET',
        path: caseDetailPath('3587'),
        handler: () => jsonResponse(caseDetail({
          site_id: siteClientD.id,
          site: siteClientD,
          candidates: [{ crm_id: crmClientC.id, crm: crmClientC }],
        })),
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user, '3586')
    expect(await screen.findByText('Ваня Иванов')).toBeVisible()

    const openButton = await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3587' })
    await user.click(openButton)
    expect(screen.getByText('Открыть это дело вместо текущей работы?')).toBeVisible()
    expect(calls.some(({ pathname }) => pathname === caseDetailPath('3587'))).toBe(false)

    await user.click(screen.getByRole('button', { name: 'Оставить текущую работу' }))
    expect(screen.queryByText('Открыть это дело вместо текущей работы?')).not.toBeInTheDocument()
    expect(openButton).toHaveFocus()
    expect(screen.getByRole('textbox', { name: 'Номер записи на сайте' })).toHaveValue('3586')
    expect(screen.getByText('Ваня Иванов')).toBeVisible()
    expect(calls.some(({ pathname }) => pathname === caseDetailPath('3587'))).toBe(false)

    await user.click(openButton)
    await user.click(screen.getByRole('button', { name: 'Открыть дело' }))
    expect(await screen.findByRole('heading', { name: /^Открытое дело/ })).toBeVisible()
    expect(screen.getByRole('textbox', { name: 'Номер записи на сайте' })).toHaveValue('3587')
    expect(screen.getByText('Маша Иванова')).toBeVisible()
    expect(screen.getByRole('button', { name: /^выбрать: Королёв Пётр/ })).toBeVisible()
    expect(calls.filter(({ method }) => method === 'POST')).toEqual([])
  })

  it('повторяет поиск только по явному действию с ожидаемой ревизией и не сохраняет связь', async () => {
    const initial = matchingCase({
      site_id: '3586', state: 'search_failed', revision: 3, candidate_count: 0, allowed_actions: ['retry_search'],
    })
    const updated = matchingCase({
      site_id: '3586', state: 'needs_review', revision: 4, candidate_count: 1, allowed_actions: ['retry_search'],
    })
    const { calls } = installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? [initial] : [] })),
      {
        method: 'POST',
        path: '/api/v1/matching-cases/3586/retry-search',
        handler: () => jsonResponse(updated),
      },
    ]))
    const user = userEvent.setup()
    renderApp()

    await user.click(await screen.findByRole('button', { name: 'Повторить поиск: запись на сайте № 3586' }))

    expect(await screen.findByText('Поиск для записи на сайте № 3586 повторён. Список дел обновлён.')).toBeVisible()
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === '/api/v1/matching-cases/3586/retry-search'))
      .toMatchObject([{ body: { expected_revision: 3 } }])
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === '/api/v1/links')).toEqual([])
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === '/api/v1/link-assessments')).toEqual([])
    await waitFor(() => expect(
      calls.filter(({ method, url }) => method === 'GET' && url.includes('scope=open')).length,
    ).toBeGreaterThanOrEqual(2))
  })

  it('объясняет конфликт ревизии при повторе и не создаёт связь', async () => {
    const { calls } = installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? [matchingCase({ site_id: '3586' })] : [] })),
      {
        method: 'POST',
        path: '/api/v1/matching-cases/3586/retry-search',
        handler: () => jsonResponse({ code: 'revision_conflict' }, 409),
      },
    ]))
    const user = userEvent.setup()
    renderApp()

    await user.click(await screen.findByRole('button', { name: 'Повторить поиск: запись на сайте № 3586' }))

    expect(await screen.findByText('Дело изменилось, пока вы его смотрели. Обновите данные и повторите действие.')).toBeVisible()
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === '/api/v1/links')).toEqual([])
  })

  it('не выдаёт ошибку списка за пустой список и повторяет загрузку', async () => {
    let openRequests = 0
    installFetchMock(baseRoutes([
      listRoute((scope) => {
        if (scope === 'closed') return jsonResponse({ items: [] })
        openRequests += 1
        return openRequests === 1
          ? jsonResponse({ code: 'crm_source_unavailable' }, 503)
          : jsonResponse({ items: [matchingCase({ site_id: '3586' })] })
      }),
    ]))
    const user = userEvent.setup()
    renderApp()

    const openRegion = await screen.findByRole('region', { name: 'Требуют внимания' })
    expect(await within(openRegion).findByText('Не удалось загрузить список дел. Попробуйте повторить загрузку.')).toBeVisible()
    expect(within(openRegion).queryByText('Пока нет дел, требующих внимания.')).not.toBeInTheDocument()

    await user.click(within(openRegion).getByRole('button', { name: 'Повторить загрузку: Требуют внимания' }))
    expect(await within(openRegion).findByRole('button', { name: 'Открыть: запись на сайте № 3586' })).toBeVisible()
    expect(within(openRegion).queryByText('Не удалось загрузить список дел. Попробуйте повторить загрузку.')).not.toBeInTheDocument()
    expect(within(screen.getByRole('region', { name: 'Связи созданы' })).getByText('Пока нет созданных связей.')).toBeVisible()
  })

  it('показывает прежних кандидатов при неполном поиске с отметкой неактуальности', async () => {
    installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? [matchingCase({ site_id: '3586', state: 'search_failed', candidate_count: 1 })] : [] })),
      {
        method: 'GET',
        path: caseDetailPath('3586'),
        handler: () => jsonResponse(caseDetail({
          state: 'search_failed',
          candidate_count: 1,
          candidates: [{ crm_id: crmClientA.id, crm: crmClientA }],
        })),
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await user.click(await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3586' }))

    expect(await screen.findByText(
      'Показаны карточки из прошлого поиска. Возможно, список неполный — повторите поиск или найдите карточку вручную.',
    )).toBeVisible()
    expect(screen.getByText('Найдено кандидатов: 1')).toBeVisible()
    expect(screen.getByRole('button', { name: /^выбрать: Иванов Иван/ })).toBeVisible()
    expect(screen.queryByText('Подходящие карточки не найдены.')).not.toBeInTheDocument()
  })

  it('сохраняет текущую работу при ошибке открытия и повторяет открытие', async () => {
    let detailRequests = 0
    installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? [matchingCase({ site_id: '3587' })] : [] })),
      {
        method: 'GET',
        path: caseDetailPath('3587'),
        handler: () => {
          detailRequests += 1
          return detailRequests === 1
            ? jsonResponse({ code: 'case_not_found' }, 404)
            : jsonResponse(caseDetail({ site_id: siteClientD.id, site: siteClientD, candidates: [] }))
        },
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user, '3586')
    expect(await screen.findByText('Ваня Иванов')).toBeVisible()

    await user.click(await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3587' }))
    await user.click(screen.getByRole('button', { name: 'Открыть дело' }))

    expect(await screen.findByText('Дело не найдено. Обновите список дел.')).toBeVisible()
    expect(screen.getByRole('textbox', { name: 'Номер записи на сайте' })).toHaveValue('3586')
    expect(screen.getByText('Ваня Иванов')).toBeVisible()

    await user.click(screen.getByRole('button', { name: 'Повторить' }))
    expect(await screen.findByRole('heading', { name: /^Открытое дело/ })).toBeVisible()
    expect(screen.getByRole('textbox', { name: 'Номер записи на сайте' })).toHaveValue('3587')
    expect(screen.getByText('Маша Иванова')).toBeVisible()
  })

  it('показывает недоступного кандидата дела и не даёт его выбрать', async () => {
    installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? [matchingCase({ site_id: '3586', candidate_count: 2 })] : [] })),
      {
        method: 'GET',
        path: caseDetailPath('3586'),
        handler: () => jsonResponse(caseDetail({
          candidate_count: 2,
          candidates: [
            { crm_id: '1355', crm: null },
            { crm_id: crmClientA.id, crm: crmClientA },
          ],
        })),
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await user.click(await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3586' }))

    const list = await screen.findByRole('region', { name: 'Найденные дети' })
    expect(within(list).getByText('Карточка недоступна')).toBeVisible()
    expect(within(list).getByText('Сведения о карточке сейчас не загрузились из Bitrix.')).toBeVisible()
    expect(within(list).getByText('1355')).toBeVisible()
    expect(screen.getByText('Найдено кандидатов: 2')).toBeVisible()
    expect(screen.getByRole('button', { name: 'выбрать: карточка № 1355 недоступна' })).toBeDisabled()
    expect(within(list).getByRole('button', { name: /^выбрать: Иванов Иван/ })).toBeEnabled()
  })

  it('отменяет открытие дела клавишей Escape и возвращает фокус', async () => {
    const { calls } = installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? [matchingCase({ site_id: '3587' })] : [] })),
      {
        method: 'GET',
        path: caseDetailPath('3587'),
        handler: () => jsonResponse(caseDetail({ site_id: siteClientD.id, site: siteClientD })),
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user, '3586')
    expect(await screen.findByText('Ваня Иванов')).toBeVisible()

    const openButton = await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3587' })
    await user.click(openButton)
    expect(screen.getByText('Открыть это дело вместо текущей работы?')).toBeVisible()
    expect(screen.getByRole('button', { name: 'Оставить текущую работу' })).toHaveFocus()

    await user.keyboard('{Escape}')

    expect(screen.queryByText('Открыть это дело вместо текущей работы?')).not.toBeInTheDocument()
    expect(openButton).toHaveFocus()
    expect(screen.getByRole('textbox', { name: 'Номер записи на сайте' })).toHaveValue('3586')
    expect(screen.getByText('Ваня Иванов')).toBeVisible()
    expect(calls.some(({ pathname }) => pathname === caseDetailPath('3587'))).toBe(false)
  })

  it('заменяет дело сразу после открытия, если сотрудник ещё ничего не менял', async () => {
    const { calls } = installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({
        items: scope === 'open' ? [matchingCase({ site_id: '3586' }), matchingCase({ site_id: '3587' })] : [],
      })),
      { method: 'GET', path: caseDetailPath('3586'), handler: () => jsonResponse(caseDetail()) },
      {
        method: 'GET',
        path: caseDetailPath('3587'),
        handler: () => jsonResponse(caseDetail({ site_id: siteClientD.id, site: siteClientD })),
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await user.click(await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3586' }))
    expect(await screen.findByRole('heading', { name: 'Открытое дело: запись на сайте № 3586' })).toBeVisible()

    await user.click(screen.getByRole('button', { name: 'Открыть: запись на сайте № 3587' }))

    expect(screen.queryByText('Открыть это дело вместо текущей работы?')).not.toBeInTheDocument()
    expect(await screen.findByRole('heading', { name: 'Открытое дело: запись на сайте № 3587' })).toBeVisible()
    expect(screen.getByRole('textbox', { name: 'Номер записи на сайте' })).toHaveValue('3587')
    expect(screen.getByText('Маша Иванова')).toBeVisible()
    expect(calls.filter(({ method }) => method === 'POST')).toEqual([])
  })

  it('обновляет открытое дело после повтора поиска и сохраняет выбранную карточку', async () => {
    const initial = matchingCase({
      site_id: '3586', state: 'search_failed', revision: 1, updated_at: '2026-12-01T10:05:00Z',
      candidate_count: 1, allowed_actions: ['retry_search'],
    })
    const updated = matchingCase({
      site_id: '3586', state: 'needs_review', revision: 2, updated_at: '2026-12-01T11:05:00Z',
      candidate_count: 1, allowed_actions: ['retry_search'],
    })
    let retried = false
    let detailRequests = 0
    const { calls } = installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? [retried ? updated : initial] : [] })),
      {
        method: 'POST',
        path: '/api/v1/matching-cases/3586/retry-search',
        handler: () => {
          retried = true
          return jsonResponse(updated)
        },
      },
      {
        method: 'GET',
        path: caseDetailPath('3586'),
        handler: () => {
          detailRequests += 1
          return detailRequests === 1
            ? jsonResponse(caseDetail({ ...initial, candidates: [{ crm_id: crmClientA.id, crm: crmClientA }] }))
            : jsonResponse(caseDetail({ ...updated, candidates: [{ crm_id: crmClientC.id, crm: crmClientC }] }))
        },
      },
    ]))
    const user = userEvent.setup()
    renderApp()

    await user.click(await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3586' }))
    const noticeHeading = await screen.findByRole('heading', { name: 'Открытое дело: запись на сайте № 3586' })
    const notice = noticeHeading.closest('[data-slot="card"]') as HTMLElement
    expect(within(notice).getByText('Поиск не завершён — повторите позже')).toBeVisible()

    const list = await screen.findByRole('region', { name: 'Найденные дети' })
    await user.click(within(list).getByRole('button', { name: /^выбрать: Иванов Иван/ }))
    expect(await screen.findByRole('heading', { name: 'Bitrix (CRM)' })).toBeVisible()

    const row = screen.getByRole('article', { name: 'Запись на сайте № 3586' })
    expect(within(row).queryByRole('button', { name: /^Повторить поиск:/ })).not.toBeInTheDocument()
    await user.click(within(notice).getByRole('button', { name: 'Повторить поиск: запись на сайте № 3586' }))

    await waitFor(() => expect(within(notice).getByText('Нужно выбрать карточку')).toBeVisible())
    const success = 'Поиск для записи на сайте № 3586 повторён. Список дел и открытое дело обновляются.'
    expect(within(notice).getByText(success)).toBeVisible()
    expect(screen.getAllByText(success)).toHaveLength(1)
    expect(screen.getByRole('heading', { name: 'Bitrix (CRM)' })).toBeVisible()
    expect(screen.getAllByText(crmClientA.full_name).length).toBeGreaterThan(0)

    await user.click(screen.getByRole('button', { name: 'Изменить выбор' }))
    const updatedList = await screen.findByRole('region', { name: 'Найденные дети' })
    expect(within(updatedList).getByRole('button', { name: /^выбрать: Королёв Пётр/ })).toBeVisible()
    expect(within(updatedList).queryByRole('button', { name: /^выбрать: Иванов Иван/ })).not.toBeInTheDocument()

    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === '/api/v1/links')).toEqual([])
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === '/api/v1/matching-cases/3586/retry-search'))
      .toMatchObject([{ body: { expected_revision: 1 } }])
    expect(calls.filter(({ method, pathname }) => method === 'GET' && pathname === caseDetailPath('3586'))).toHaveLength(2)
  })

  it('повторяет поиск из блока открытого дела с актуальной ревизией', async () => {
    const initial = matchingCase({
      site_id: '3586', revision: 5, updated_at: '2026-12-01T10:05:00Z',
      allowed_actions: ['retry_search'], manual_only: true,
    })
    const { calls } = installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? [initial] : [] })),
      {
        method: 'POST',
        path: '/api/v1/matching-cases/3586/retry-search',
        handler: () => jsonResponse(matchingCase({ ...initial, revision: 6 })),
      },
      {
        method: 'GET',
        path: caseDetailPath('3586'),
        handler: () => jsonResponse(caseDetail({ ...initial, candidates: [{ crm_id: crmClientA.id, crm: crmClientA }] })),
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await user.click(await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3586' }))
    const noticeHeading = await screen.findByRole('heading', { name: 'Открытое дело: запись на сайте № 3586' })
    const notice = noticeHeading.closest('[data-slot="card"]') as HTMLElement
    expect(within(notice).getByText('Поиск по этому делу не запускается автоматически. Выберите карточку вручную или повторите поиск.')).toBeVisible()

    await user.click(within(notice).getByRole('button', { name: 'Повторить поиск: запись на сайте № 3586' }))

    expect(await within(notice).findByText('Поиск для записи на сайте № 3586 повторён. Список дел и открытое дело обновляются.')).toBeVisible()
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === '/api/v1/matching-cases/3586/retry-search'))
      .toMatchObject([{ body: { expected_revision: 5 } }])
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === '/api/v1/links')).toEqual([])
  })

  it('показывает понятное пустое состояние открытого дела без текста автопоиска', async () => {
    const emptyCase = matchingCase({
      site_id: '3586', state: 'no_candidates', candidate_count: 0, allowed_actions: [], manual_only: true,
    })
    installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? [emptyCase] : [] })),
      {
        method: 'GET',
        path: caseDetailPath('3586'),
        handler: () => jsonResponse(caseDetail({ ...emptyCase, candidates: [] })),
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await user.click(await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3586' }))
    const noticeHeading = await screen.findByRole('heading', { name: 'Открытое дело: запись на сайте № 3586' })
    const notice = noticeHeading.closest('[data-slot="card"]') as HTMLElement

    expect(await screen.findByText(
      'В этом деле нет карточек. Можно найти карточку вручную по ФИО, номеру карточки или ссылке.',
    )).toBeVisible()
    expect(screen.queryByText('Подходящие карточки не найдены.')).not.toBeInTheDocument()
    expect(screen.queryByText(/^Найдено кандидатов:/)).not.toBeInTheDocument()
    expect(within(notice).getByText('Поиск по этому делу не запускается автоматически. Выберите карточку вручную.')).toBeVisible()
    expect(within(notice).queryByRole('button', { name: 'Повторить поиск: запись на сайте № 3586' })).not.toBeInTheDocument()
  })

  it('обновляет открытое дело кнопкой «Обновить» без перехвата фокуса заголовком', async () => {
    const initial = matchingCase({
      site_id: '3586', state: 'search_failed', revision: 1, updated_at: '2026-12-01T10:05:00Z', candidate_count: 0,
    })
    const updated = matchingCase({
      site_id: '3586', state: 'needs_review', revision: 2, updated_at: '2026-12-01T11:05:00Z', candidate_count: 1,
    })
    let detailRequests = 0
    const { calls } = installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? [initial] : [] })),
      {
        method: 'GET',
        path: caseDetailPath('3586'),
        handler: () => {
          detailRequests += 1
          return detailRequests === 1
            ? jsonResponse(caseDetail({ ...initial, candidates: [] }))
            : jsonResponse(caseDetail({ ...updated, candidates: [{ crm_id: crmClientA.id, crm: crmClientA }] }))
        },
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await user.click(await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3586' }))
    const noticeHeading = await screen.findByRole('heading', { name: 'Открытое дело: запись на сайте № 3586' })
    const notice = noticeHeading.closest('[data-slot="card"]') as HTMLElement
    expect(within(notice).getByText('Если поиск ещё идёт, нажмите „Обновить“, чтобы получить новые результаты.')).toBeVisible()

    await user.click(within(notice).getByRole('button', { name: 'Обновить дело: запись на сайте № 3586' }))

    await waitFor(() => expect(within(notice).getByText('Нужно выбрать карточку')).toBeVisible())
    expect(noticeHeading).not.toHaveFocus()
    expect(calls.filter(({ method }) => method === 'POST')).toEqual([])
    expect(calls.filter(({ method, pathname }) => method === 'GET' && pathname === caseDetailPath('3586'))).toHaveLength(2)
  })

  it('обновляет кандидатов открытого дела при «Обновить» без изменения ревизии', async () => {
    const refreshedClient = {
      id: '1355', full_name: 'Петров Пётр', birthday: '2012-03-04', bitrix_url: '',
    }
    let detailRequests = 0
    const { calls } = installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? [matchingCase({ site_id: '3586', candidate_count: 1 })] : [] })),
      {
        method: 'GET',
        path: caseDetailPath('3586'),
        handler: () => {
          detailRequests += 1
          return jsonResponse(caseDetail({
            revision: 1,
            updated_at: '2026-12-01T10:05:00Z',
            candidate_count: 1,
            candidates: detailRequests === 1
              ? [{ crm_id: '1355', crm: null }]
              : [{ crm_id: '1355', crm: refreshedClient }],
          }))
        },
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await user.click(await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3586' }))
    const noticeHeading = await screen.findByRole('heading', { name: 'Открытое дело: запись на сайте № 3586' })
    const notice = noticeHeading.closest('[data-slot="card"]') as HTMLElement
    expect(await screen.findByText('Карточка недоступна')).toBeVisible()

    await user.click(within(notice).getByRole('button', { name: 'Обновить дело: запись на сайте № 3586' }))

    expect(await screen.findByText('Петров Пётр')).toBeVisible()
    expect(screen.queryByText('Карточка недоступна')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^выбрать: Петров Пётр/ })).toBeEnabled()
    expect(screen.getByText('Найдено кандидатов: 1')).toBeVisible()
    expect(calls.filter(({ method }) => method === 'POST')).toEqual([])
    expect(calls.filter(({ method, pathname }) => method === 'GET' && pathname === caseDetailPath('3586'))).toHaveLength(2)
  })

  it('показывает ошибку обновления открытого дела рядом с кнопкой и повторяет обновление', async () => {
    let detailRequests = 0
    const { calls } = installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? [matchingCase({ site_id: '3586' })] : [] })),
      {
        method: 'GET',
        path: caseDetailPath('3586'),
        handler: () => {
          detailRequests += 1
          return detailRequests === 2
            ? jsonResponse({ code: 'service_unavailable' }, 503)
            : jsonResponse(caseDetail())
        },
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await user.click(await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3586' }))
    const noticeHeading = await screen.findByRole('heading', { name: 'Открытое дело: запись на сайте № 3586' })
    const notice = noticeHeading.closest('[data-slot="card"]') as HTMLElement

    await user.click(within(notice).getByRole('button', { name: 'Обновить дело: запись на сайте № 3586' }))

    const error = 'Данные временно недоступны. Попробуйте повторить действие.'
    expect(await within(notice).findByText(error)).toBeVisible()
    expect(screen.getAllByText(error)).toHaveLength(1)

    await user.click(within(notice).getByRole('button', { name: 'Повторить' }))

    await waitFor(() => expect(
      calls.filter(({ method, pathname }) => method === 'GET' && pathname === caseDetailPath('3586')),
    ).toHaveLength(3))
    expect(within(notice).queryByText(error)).not.toBeInTheDocument()
    expect(calls.filter(({ method }) => method === 'POST')).toEqual([])
  })

  it('догружает следующую страницу списка по курсору и не повторяет дела', async () => {
    const { calls } = installFetchMock(baseRoutes([
      listRoute((scope, cursor) => {
        if (scope !== 'open') return jsonResponse({ items: [] })
        return cursor === 'cursor-2'
          ? jsonResponse({ items: [matchingCase({ site_id: '3586' }), matchingCase({ site_id: '3587' })], next_cursor: null })
          : jsonResponse({ items: [matchingCase({ site_id: '3586' })], next_cursor: 'cursor-2' })
      }),
    ]))
    const user = userEvent.setup()
    renderApp()
    const openRegion = await screen.findByRole('region', { name: 'Требуют внимания' })
    await within(openRegion).findByRole('button', { name: 'Открыть: запись на сайте № 3586' })

    await user.click(within(openRegion).getByRole('button', { name: 'Показать ещё: Требуют внимания' }))

    expect(await within(openRegion).findByRole('button', { name: 'Открыть: запись на сайте № 3587' })).toBeVisible()
    expect(within(openRegion).getAllByRole('button', { name: 'Открыть: запись на сайте № 3586' })).toHaveLength(1)
    expect(within(openRegion).queryByRole('button', { name: 'Показать ещё: Требуют внимания' })).not.toBeInTheDocument()
    const pageCall = calls.find(({ method, url }) => method === 'GET' && url.includes('cursor=cursor-2'))
    expect(pageCall).toBeDefined()
    const url = new URL(pageCall?.url ?? '', 'http://localhost')
    expect(url.searchParams.get('cursor')).toBe('cursor-2')
    expect(url.searchParams.get('limit')).toBe('50')
  })
})

describe('пометки дел после отмены и автозаписи', () => {
  it('различает отменённую связь и автоматически созданную связь в списке', async () => {
    const openCases = [
      matchingCase({
        site_id: '3586', state: 'needs_review', reason_code: 'link_revoked',
        manual_only: true, candidate_count: 1, allowed_actions: ['retry_search'],
      }),
      matchingCase({
        site_id: '3587', state: 'needs_review', reason_code: 'link_revoked',
        manual_only: false, candidate_count: 2, allowed_actions: [],
      }),
    ]
    const closedCases = [
      matchingCase({
        site_id: '3588', state: 'linked', allowed_actions: [], linked_crm_id: crmClientA.id,
        manual_only: false, candidate_count: 1,
      }),
      matchingCase({
        site_id: '3589', state: 'linked', allowed_actions: [], linked_crm_id: crmClientC.id,
        manual_only: true, candidate_count: 1,
      }),
    ]
    installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? openCases : closedCases })),
    ]))
    renderApp()

    const openRegion = await screen.findByRole('region', { name: 'Требуют внимания' })
    expect(await within(openRegion).findAllByText('Связь отменена. Проверьте и выберите карточку'))
      .toHaveLength(2)
    expect(within(openRegion).queryByText('Нужно выбрать карточку')).not.toBeInTheDocument()
    expect(screen.queryByText(/link_revoked|manual_only/)).not.toBeInTheDocument()

    const closedRegion = await screen.findByRole('region', { name: 'Связи созданы' })
    expect(await within(closedRegion).findAllByText('Связь создана автоматически')).toHaveLength(1)
    const automatic = (await within(closedRegion).findByText('Запись на сайте № 3588')).closest('article') as HTMLElement
    const manual = (await within(closedRegion).findByText('Запись на сайте № 3589')).closest('article') as HTMLElement
    expect(within(automatic).getByText('Связь создана автоматически')).toBeVisible()
    expect(within(automatic).getByText('Связь создана')).toBeVisible()
    expect(within(manual).queryByText('Связь создана автоматически')).not.toBeInTheDocument()
    expect(within(manual).getByText('Связь создана')).toBeVisible()
  })

  it('показывает отмену связи в открытом деле и предлагает ручной выбор', async () => {
    const revoked = matchingCase({
      site_id: '3586', state: 'needs_review', reason_code: 'link_revoked',
      manual_only: true, candidate_count: 1, allowed_actions: ['retry_search'],
    })
    installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'open' ? [revoked] : [] })),
      {
        method: 'GET',
        path: caseDetailPath('3586'),
        handler: () => jsonResponse(caseDetail({
          state: 'needs_review', reason_code: 'link_revoked', manual_only: true,
          allowed_actions: ['retry_search'], linked_crm_id: null,
          candidates: [{ crm_id: crmClientA.id, crm: crmClientA }],
        })),
      },
    ]))
    const user = userEvent.setup()
    renderApp()

    await user.click(await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3586' }))
    const noticeHeading = await screen.findByRole('heading', { name: 'Открытое дело: запись на сайте № 3586' })
    const notice = noticeHeading.closest('[data-slot="card"]') as HTMLElement
    expect(within(notice).getByText('Связь отменена. Проверьте и выберите карточку')).toBeVisible()
    expect(within(notice).getByText(
      'Поиск по этому делу не запускается автоматически. Выберите карточку вручную или повторите поиск.',
    )).toBeVisible()
    expect(within(notice).queryByText('Связь создана автоматически')).not.toBeInTheDocument()
    expect(screen.queryByText(/link_revoked|manual_only/)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^выбрать: Иванов Иван/ })).toBeVisible()
  })

  it('показывает пометку автозаписи и в открытом связанном деле', async () => {
    const linked = matchingCase({
      site_id: '3586', state: 'linked', allowed_actions: [],
      linked_crm_id: crmClientA.id, manual_only: false, candidate_count: 1,
    })
    installFetchMock(baseRoutes([
      listRoute((scope) => jsonResponse({ items: scope === 'closed' ? [linked] : [] })),
      {
        method: 'GET',
        path: caseDetailPath('3586'),
        handler: () => jsonResponse(caseDetail({
          state: 'linked', allowed_actions: [], linked_crm_id: crmClientA.id, manual_only: false,
        })),
      },
    ]))
    const user = userEvent.setup()
    renderApp()

    await user.click(await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3586' }))
    const noticeHeading = await screen.findByRole('heading', { name: 'Открытое дело: запись на сайте № 3586' })
    const notice = noticeHeading.closest('[data-slot="card"]') as HTMLElement
    expect(within(notice).getByText('Связь создана автоматически')).toBeVisible()
    expect(within(notice).getByText('Связь создана с карточкой Bitrix № 1352.')).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Сохранить связь' })).not.toBeInTheDocument()
  })
})
