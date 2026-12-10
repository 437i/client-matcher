import { act, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import {
  baseRoutes, deferred, installFetchMock, jsonResponse, lookupSiteRecord, renderApp,
  siteCandidatesPath, siteCandidatesResponse, siteClientB, siteClientD,
} from '@/test/utils'

const path = siteCandidatesPath('3586')
const input = () => screen.getByRole('textbox', { name: 'Номер записи на сайте' })
const submit = () => screen.getByRole('button', { name: 'Найти запись на сайте' })
const candidateError = 'Не удалось получить кандидатов. Попробуйте ещё раз.'

describe('SITE-first', () => {
  it('начинается с пустого поля и не запускает автопоиск до отправки', async () => {
    const { calls } = installFetchMock(baseRoutes())
    renderApp()
    expect(input()).toHaveValue('')
    expect(submit()).toBeEnabled()
    expect(screen.queryByText('База сайта')).not.toBeInTheDocument()
    expect(screen.queryByText(/Найдено кандидатов/)).not.toBeInTheDocument()
    expect(await screen.findByRole('link', { name: 'Скачать CSV' })).toHaveAttribute('href', '/api/v1/links/export.csv')
    expect(calls.every(call => call.pathname === '/api/v1/links')).toBe(true)
  })

  it.each([
    ['', 'Введите номер записи на сайте'],
    ['abc', 'Введите номер записи цифрами'],
  ])('отклоняет ввод %s без запроса', async (value, message) => {
    const { calls } = installFetchMock(baseRoutes())
    const user = userEvent.setup()
    renderApp()
    if (value) await user.type(input(), value)
    await user.click(submit())
    expect(input()).toHaveAttribute('aria-invalid', 'true')
    expect(input()).toHaveAccessibleDescription(expect.stringContaining(message))
    expect(screen.getByText(message)).toBeVisible()
    expect(calls.every(call => call.pathname === '/api/v1/links')).toBe(true)
  })

  it.each([
    [404, 'site_client_not_found', 'Запись с таким номером не найдена. Проверьте номер и попробуйте ещё раз.'],
    [400, 'invalid_id', 'Введите номер записи цифрами.'],
  ] as const)('показывает ошибку %s и сохраняет номер', async (status, code, message) => {
    installFetchMock(baseRoutes([{ method: 'GET', path, handler: () => jsonResponse({ code }, status) }]))
    renderApp()
    await lookupSiteRecord(userEvent.setup())
    expect(await screen.findByText(message)).toBeVisible()
    expect(input()).toHaveValue('3586')
    expect(submit()).toBeEnabled()
    expect(screen.queryByText('База сайта')).not.toBeInTheDocument()
  })

  it('по Enter загружает запись и объявляет число кандидатов', async () => {
    const { calls } = installFetchMock(baseRoutes())
    const user = userEvent.setup()
    renderApp()
    await user.type(input(), '3586{Enter}')
    expect(await screen.findByText('Ваня Иванов')).toBeVisible()
    expect(screen.getByText('15.04.1982')).toBeVisible()
    expect(screen.getByText('База сайта')).toBeVisible()
    expect(screen.getByText('Найдено кандидатов: 2')).toHaveAttribute('role', 'status')
    expect(screen.queryByRole('button', { name: /Выбрать|Сохранить связь/ })).not.toBeInTheDocument()
    expect(calls.filter(call => call.pathname !== '/api/v1/links').map(call => call.pathname)).toEqual([path])
  })

  it('показывает пустую выдачу', async () => {
    installFetchMock(baseRoutes())
    renderApp()
    await lookupSiteRecord(userEvent.setup(), '3587')
    expect(await screen.findByText('Подходящие карточки не найдены')).toBeVisible()
    expect(screen.getByText('Маша Иванова')).toBeVisible()
  })

  it('показывает пропущенный автопоиск и отсутствие имени', async () => {
    installFetchMock(baseRoutes([{ method: 'GET', path, handler: () => siteCandidatesResponse({
      site_client: { ...siteClientB, full_name: '', birthday: null }, candidates: [],
      search_status: 'not_performed', search_reason: 'no_searchable_name',
    }) }]))
    renderApp()
    await lookupSiteRecord(userEvent.setup())
    expect(await screen.findByText(/У записи сайта нет имени для автоматического поиска/)).toBeVisible()
    expect(screen.getByText('Имя не указано')).toBeVisible()
  })

  it('повторяет поиск с тем же номером после SITE 503', async () => {
    let attempts = 0
    installFetchMock(baseRoutes([{ method: 'GET', path, handler: () => ++attempts === 1
      ? jsonResponse({ code: 'site_source_unavailable' }, 503) : siteCandidatesResponse() }]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user)
    expect(await screen.findByText('Не удалось получить запись сайта. Проверьте подключение и попробуйте ещё раз.')).toBeVisible()
    expect(input()).toHaveValue('3586')
    await user.click(submit())
    expect(await screen.findByText('Найдено кандидатов: 2')).toBeVisible()
    expect(attempts).toBe(2)
  })

  it.each([
    [503, 'crm_source_unavailable'], [502, 'crm_source_invalid_response'],
    [502, 'crm_search_failed'], [502, 'invalid_source_client_data'],
  ] as const)('показывает карточку SITE при ошибке CRM %s %s', async (status, code) => {
    let attempts = 0
    installFetchMock(baseRoutes([{ method: 'GET', path, handler: () => ++attempts === 1
      ? jsonResponse({ code }, status) : siteCandidatesResponse() }]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user)
    expect(await screen.findByText(candidateError)).toBeVisible()
    expect(screen.getByText('Ваня Иванов')).toBeVisible()
    expect(input()).toHaveValue('3586')
    await user.click(submit())
    expect(await screen.findByText('Найдено кандидатов: 2')).toBeVisible()
  })

  it('объявляет загрузку и блокирует повторную отправку', async () => {
    const response = deferred<Response>()
    const { calls } = installFetchMock(baseRoutes([{ method: 'GET', path, handler: () => response.promise }]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user)
    expect(screen.getByText('Загружаем запись сайта и ищем кандидатов…')).toHaveAttribute('role', 'status')
    expect(submit()).toBeDisabled()
    await user.click(input())
    await user.keyboard('{Enter}')
    expect(calls.filter(call => call.pathname === path)).toHaveLength(1)
    response.resolve(siteCandidatesResponse())
    expect(await screen.findByText('Найдено кандидатов: 2')).toBeVisible()
  })

  it('отбрасывает поздний ответ после смены номера и повторного запроса', async () => {
    const old = deferred<Response>()
    let attempts = 0
    installFetchMock(baseRoutes([{ method: 'GET', path, handler: () => ++attempts === 1
      ? old.promise : siteCandidatesResponse({ candidates: [] }) }]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user)
    await user.clear(input())
    await lookupSiteRecord(user)
    expect(await screen.findByText('Подходящие карточки не найдены')).toBeVisible()
    await act(async () => {
      old.resolve(siteCandidatesResponse())
      await old.promise
    })
    expect(screen.queryByText('Найдено кандидатов: 2')).not.toBeInTheDocument()
    expect(screen.getByText('Подходящие карточки не найдены')).toBeVisible()
    await user.clear(input())
    expect(screen.queryByText('База сайта')).not.toBeInTheDocument()
    expect(screen.queryByText('Подходящие карточки не найдены')).not.toBeInTheDocument()
  })

  it('не показывает запись с другим номером', async () => {
    installFetchMock(baseRoutes([{ method: 'GET', path, handler: () => siteCandidatesResponse({ site_client: siteClientD }) }]))
    renderApp()
    await lookupSiteRecord(userEvent.setup())
    expect(await screen.findByText(/Полученная запись не соответствует введённому номеру/)).toBeVisible()
    expect(screen.queryByText('База сайта')).not.toBeInTheDocument()
  })
})

describe('сохранённые связи и выгрузка', () => {
  it('показывает пустое состояние списка', async () => {
    installFetchMock(baseRoutes())
    renderApp()

    expect(
      await screen.findByText(
        'Пока ни одной связи нет. Когда вы сохраните первую, она появится в этом списке.',
      ),
    ).toBeInTheDocument()
  })

  it('показывает сохранённые связи в таблице', async () => {
    installFetchMock(
      baseRoutes([
        {
          method: 'GET',
          path: '/api/v1/links',
          handler: () =>
            jsonResponse([
              {
                id: '6f1b7f0e-1b1f-4a1e-9f2a-2f3b4c5d6e7f',
                crm_id: '1352',
                site_id: '3586',
                created_at: '2026-11-12T16:50:46Z',
              },
            ]),
        },
      ]),
    )
    renderApp()

    const table = await screen.findByRole('table')
    expect(within(table).getByRole('columnheader', { name: 'Номер в основной базе' })).toBeInTheDocument()
    expect(within(table).getByRole('columnheader', { name: 'Номер записи на сайте' })).toBeInTheDocument()
    expect(within(table).getByRole('columnheader', { name: 'Сохранено' })).toBeInTheDocument()
    expect(within(table).getByText('1352')).toBeInTheDocument()
    expect(within(table).getByText('3586')).toBeInTheDocument()
  })

  it('скрывает вводную подсказку, когда в списке уже есть связи', async () => {
    installFetchMock(
      baseRoutes([
        {
          method: 'GET',
          path: '/api/v1/links',
          handler: () =>
            jsonResponse([
              {
                id: '6f1b7f0e-1b1f-4a1e-9f2a-2f3b4c5d6e7f',
                crm_id: '1352',
                site_id: '3586',
                created_at: '2026-11-12T16:50:46Z',
              },
            ]),
        },
      ]),
    )
    renderApp()

    await screen.findByRole('table')
    expect(
      screen.queryByText('Здесь появятся сохранённые связи. После первого сохранения они будут видны в этом списке.'),
    ).not.toBeInTheDocument()
  })

  it('делает область прокрутки таблицы доступной с клавиатуры', async () => {
    installFetchMock(
      baseRoutes([
        {
          method: 'GET',
          path: '/api/v1/links',
          handler: () =>
            jsonResponse([
              {
                id: '6f1b7f0e-1b1f-4a1e-9f2a-2f3b4c5d6e7f',
                crm_id: '1352',
                site_id: '3586',
                created_at: '2026-11-12T16:50:46Z',
              },
            ]),
        },
      ]),
    )
    renderApp()

    const region = await screen.findByRole('region', { name: 'Сохранённые связи' })
    expect(region).toHaveAttribute('tabindex', '0')
    expect(within(region).getByRole('table')).toBeInTheDocument()
  })

  it('даёт ссылку на выгрузку CSV', async () => {
    installFetchMock(baseRoutes())
    renderApp()

    const link = await screen.findByRole('link', { name: 'Скачать CSV' })
    expect(link).toHaveAttribute('href', '/api/v1/links/export.csv')
  })

  it('отдельно объясняет ошибку списка и недоступность выгрузки', async () => {
    installFetchMock(
      baseRoutes([
        {
          method: 'GET',
          path: '/api/v1/links',
          handler: () => jsonResponse({ code: 'internal_error', message: 'x' }, 500),
        },
      ]),
    )
    renderApp()

    expect(
      await screen.findByText('Не удалось получить список сохранённых связей. Попробуйте ещё раз.'),
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Повторить' })).toBeInTheDocument()
    expect(
      screen.getByText(
        'Сначала дождитесь, пока загрузится список связей, — без него файл выгрузить нельзя.',
      ),
    ).toBeInTheDocument()
  })
})
