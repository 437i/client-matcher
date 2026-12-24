import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  assessmentPath, automaticSearchError, baseRoutes, failedAutomaticSearch, blockedAssessment, caseDetail, confirmationAssessment, crmClientA, crmClientC,
  deferred, failedAssessment, installFetchMock, lookupSiteRecord, matchingCase, manualSearchPath, manualSearchResponse, readyAssessment, renderApp,
  selectFirstCandidate, siteCandidatesResponse, siteCandidatesPath, siteClientB, siteClientD,
  jsonResponse, savedLinkA, type FetchCall, type Route,
} from '@/test/utils'
import * as workflow from '@/lib/workflow'

describe('проверка номера записи на сайте', () => {
  it('пустой номер объясняет ошибку, помечает поле и запрос не отправляет', async () => {
    const user = userEvent.setup()
    const { calls } = installFetchMock(baseRoutes())
    renderApp()

    const input = screen.getByLabelText('Номер записи на сайте')
    await user.type(input, '   ')

    await user.click(screen.getByRole('button', { name: 'загрузить запись' }))

    expect(await screen.findByText('Введите номер записи на сайте')).toBeInTheDocument()
    expect(input).toHaveAttribute('aria-invalid', 'true')
    const describedBy = input.getAttribute('aria-describedby') ?? ''
    expect(describedBy.split(' ')).toHaveLength(2)
    expect(
      calls.filter((call) => call.pathname.startsWith('/api/v1/site-clients')),
    ).toHaveLength(0)

    // Ошибка исчезает, как только сотрудник исправил поле.
    await user.clear(input)
    await user.type(input, '3586')
    expect(screen.queryByText('Введите номер записи на сайте')).not.toBeInTheDocument()
    expect(input).toHaveAttribute('aria-invalid', 'false')
  })

  it('пустой номер с клавиатуры тоже не приводит к запросу', async () => {
    const user = userEvent.setup()
    const { calls } = installFetchMock(baseRoutes())
    renderApp()

    const input = screen.getByLabelText('Номер записи на сайте')
    input.focus()
    await user.keyboard('   {Enter}')

    expect(await screen.findByText('Введите номер записи на сайте')).toBeInTheDocument()
    expect(
      calls.filter((call) => call.pathname.startsWith('/api/v1/site-clients')),
    ).toHaveLength(0)
  })
})

describe('выгрузка CSV', () => {
  it('до успешной загрузки списка ссылки нет, а кнопка отключена', async () => {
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
      await screen.findByText('Не удалось загрузить список сохранённых связей. Попробуйте повторить загрузку.'),
    ).toBeInTheDocument()

    expect(screen.queryByRole('link', { name: 'Скачать CSV' })).not.toBeInTheDocument()
    const button = screen.getByRole('button', { name: 'Скачать CSV' })
    expect(button).toBeDisabled()
    expect(button).not.toHaveAttribute('href')
  })

  it('после успешной загрузки доступна ссылка на выгрузку', async () => {
    installFetchMock(baseRoutes())
    renderApp()

    const link = await screen.findByRole('link', { name: 'Скачать CSV' })
    expect(link).toHaveAttribute('href', '/api/v1/links/export.csv')
  })
})


describe('ручной поиск CRM', () => {
  const queryLabel = 'ФИО, номер карточки Bitrix или ссылка на неё'
  const bitrixCard = 'https://bitrix.podari-zhizn.ru/page/children_database/deti/type/135/details/1352/'
  const invalidUrl = 'Неверная ссылка на карточку Bitrix. Скопируйте полный адрес карточки или введите её номер.'
  const invalidId = 'Введите положительный номер карточки Bitrix цифрами, без знака и нулей в начале.'
  const summary = () => screen.getByText('Поиск вручную', { selector: 'summary' })
  const input = () => screen.getByRole('searchbox', { name: queryLabel })
  const searchButton = () => screen.getByRole('button', { name: 'искать' })
  const clearButton = () => screen.getByRole('button', { name: 'Очистить поиск' })
  const candidates = () => within(screen.getByRole('region', { name: 'Кандидаты из Bitrix' }))
  const manualCalls = (calls: FetchCall[]) => calls.filter(({ pathname }) => pathname === manualSearchPath)
  const manualRoute = (handler: Route['handler']): Route => ({ method: 'POST', path: manualSearchPath, handler })
  const advance = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })

  async function setup(routes: Route[] = []) {
    const user = userEvent.setup()
    const { calls } = installFetchMock(baseRoutes(routes))
    renderApp()
    expect(screen.queryByText('Поиск вручную')).not.toBeInTheDocument()
    await lookupSiteRecord(user)
    expect(await screen.findByText('Поиск вручную', { selector: 'summary' })).toBeVisible()
    expect(screen.queryByRole('searchbox')).not.toBeInTheDocument()
    await user.click(summary())
    await screen.findByRole('searchbox', { name: queryLabel })
    return { user, calls }
  }

  function enterQuery(query: string) {
    fireEvent.change(input(), { target: { value: query } })
  }

  function expectSitePreserved() {
    expect(screen.getByText(siteClientB.full_name)).toBeVisible()
    expect(siteInput()).toHaveValue(siteClientB.id)
  }

  it('отправляет один POST через 300 мс после последнего ввода и показывает выдачу рядом с SITE', async () => {
    const { calls } = await setup()
    vi.useFakeTimers()
    try {
      enterQuery('Коро')
      await advance(200)
      enterQuery(' Королёв ')
      await advance(299)
      expect(manualCalls(calls)).toHaveLength(0)
      await advance(1)
      expect(manualCalls(calls)).toMatchObject([{ method: 'POST', body: { mode: 'name', query: 'Королёв' } }])
      await advance(300)
      expect(manualCalls(calls)).toHaveLength(1)
    } finally {
      vi.useRealTimers()
    }
    expect(await candidates().findByRole('heading', { name: crmClientC.full_name })).toBeVisible()
    expect(candidates().queryByRole('heading', { name: crmClientA.full_name })).not.toBeInTheDocument()
    expectSitePreserved()
  })

  it.each([
    ['Иванов', 'debounce', { mode: 'name', query: 'Иванов' }],
    ['Иванов', 'Enter', { mode: 'name', query: 'Иванов' }],
    ['Иванов', 'кнопка', { mode: 'name', query: 'Иванов' }],
    ['1352', 'Enter', { mode: 'id', id: '1352' }],
    [bitrixCard, 'кнопка', { mode: 'id', id: '1352' }],
  ] as const)('после сбоя автопоиска ищет %s через %s', async (query, submit, body) => {
    const response = deferred<Response>()
    const { user, calls } = await setup([failedAutomaticSearch, manualRoute(() => response.promise)])
    expect(candidates().getByRole('alert')).toHaveTextContent(automaticSearchError)
    await user.click(input())
    if (submit === 'debounce') {
      vi.useFakeTimers()
      try {
        enterQuery(query)
        await advance(299)
        expect(manualCalls(calls)).toHaveLength(0)
        await advance(1)
      } finally {
        vi.useRealTimers()
      }
    } else {
      enterQuery(query)
      if (submit === 'Enter') await user.keyboard('{Enter}')
      else fireEvent.click(searchButton())
    }
    expect(await candidates().findByText('Ищем в Bitrix…')).toBeVisible()
    expect(candidates().queryByRole('alert')).not.toBeInTheDocument()
    expect(manualCalls(calls)).toMatchObject([{ body }])
    response.resolve(manualSearchResponse([crmClientA, crmClientC]))
    expect(await candidates().findByText('Найдено кандидатов: 2')).toBeVisible()
    expect(candidates().getByText('Дата рождения совпадает')).toBeVisible()
    expect(candidates().getByText('Дата рождения не совпадает')).toBeVisible()
    expect(candidates().queryByRole('alert')).not.toBeInTheDocument()
    await user.click(clearButton())
    expect(candidates().getByRole('alert')).toHaveTextContent(automaticSearchError)
    expect(candidates().queryByText('Найдено кандидатов: 2')).not.toBeInTheDocument()
    expectSitePreserved()
  })

  it('после сбоя автопоиска показывает ошибку ручного поиска и сохраняет ввод', async () => {
    const { user } = await setup([failedAutomaticSearch, manualRoute(() => jsonResponse({ code: 'crm_search_failed' }, 502))])
    enterQuery('Иванов')
    fireEvent.click(searchButton())
    expect(await candidates().findByRole('alert')).toHaveTextContent('Не удалось получить кандидатов. Попробуйте ещё раз.')
    expect(candidates().getByText('Нажмите «искать», чтобы повторить.')).toBeVisible()
    expect(candidates().queryByText(/Подходящие карточки не найдены|Найдено кандидатов/)).not.toBeInTheDocument()
    expect(candidates().queryByText(automaticSearchError)).not.toBeInTheDocument()
    expect(input()).toHaveValue('Иванов')
    expectSitePreserved()
    await user.click(clearButton())
    expect(candidates().getByRole('alert')).toHaveTextContent(automaticSearchError)
  })

  it('не планирует поиск и не отправляет POST для одного символа', async () => {
    const { calls } = await setup()
    vi.useFakeTimers()
    const schedule = vi.spyOn(globalThis, 'setTimeout')
    try {
      enterQuery('И')
      expect(schedule.mock.calls.some(([, delay]) => delay === 300)).toBe(false)
      await advance(300)
      expect(manualCalls(calls)).toHaveLength(0)

      fireEvent.click(searchButton())
      expect(screen.getByText('Введите не менее двух букв имени или фамилии.')).toBeVisible()
      expect(manualCalls(calls)).toHaveLength(0)
    } finally {
      schedule.mockRestore()
      vi.useRealTimers()
    }
  })

  it.each([
    ['1352', 'Enter'],
    [bitrixCard, 'кнопку'],
  ])('ищет %s только по ID после отправки через %s', async (query, submit) => {
    const { user, calls } = await setup()
    await user.click(input())
    if (submit === 'Enter') enterQuery(query)
    else await user.paste(query)
    expect(input()).toHaveValue(query)
    expect(candidates().queryByRole('button', { name: /^выбрать:/ })).not.toBeInTheDocument()
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 350)) })
    expect(manualCalls(calls)).toHaveLength(0)

    if (submit === 'Enter') {
      await user.keyboard('{Enter}')
    } else {
      await user.click(searchButton())
    }
    expect(await candidates().findByRole('heading', { name: crmClientA.full_name })).toBeVisible()
    expect(candidates().queryByRole('heading', { name: crmClientC.full_name })).not.toBeInTheDocument()
    expect(manualCalls(calls)).toEqual([expect.objectContaining({
      method: 'POST', pathname: manualSearchPath, body: { mode: 'id', id: '1352' },
    })])
    expect(calls.some(({ url }) => new URL(url, window.location.href).hostname === 'bitrix.podari-zhizn.ru')).toBe(false)
    expect(candidates().getByRole('link', { name: /Карточка в Bitrix/ })).toHaveAttribute('href', crmClientA.bitrix_url)
    expectSitePreserved()

    await user.click(clearButton())
    expect(input()).toHaveValue('')
    expect(input()).toHaveFocus()
    expect(candidates().getAllByRole('heading', { level: 3 }).map((heading) => heading.textContent)).toEqual([
      crmClientA.full_name, crmClientC.full_name,
    ])
    expect(manualCalls(calls)).toHaveLength(1)
  })

  it.each([
    [bitrixCard.replace('https:', 'http:'), invalidUrl],
    [bitrixCard.replace('bitrix.podari-zhizn.ru', 'evil.example'), invalidUrl],
    [bitrixCard.replace('.ru/', '.ru:443/'), invalidUrl],
    [bitrixCard + '?x=1', invalidUrl],
    [bitrixCard.slice(0, -1), invalidUrl],
    [bitrixCard + 'extra/', invalidUrl],
    [bitrixCard.replace('/1352/', '/%31352/'), invalidUrl],
    ['0', invalidId],
    ['-5', invalidId],
    ['+5', invalidId],
    ['05', invalidId],
    ['9223372036854775808', invalidId],
  ])('показывает ошибку поля для %s и возвращает автоматическую выдачу без POST', async (query, message) => {
    const { user, calls } = await setup()
    vi.useFakeTimers()
    try {
      enterQuery(query)
      await advance(600)
      expect(manualCalls(calls)).toHaveLength(0)
    } finally {
      vi.useRealTimers()
    }

    await user.click(searchButton())
    expect(screen.getByText(message)).toHaveAttribute('role', 'alert')
    expect(input()).toHaveAttribute('aria-invalid', 'true')
    expect(input()).toHaveAccessibleDescription(expect.stringContaining(message))
    expect(input()).toHaveFocus()
    expect(input()).toHaveValue(query)
    expect(candidates().getByRole('heading', { name: crmClientA.full_name })).toBeVisible()
    expect(candidates().getByRole('heading', { name: crmClientC.full_name })).toBeVisible()
    expect(manualCalls(calls)).toHaveLength(0)
    expectSitePreserved()

    await user.click(clearButton())
    expect(input()).toHaveValue('')
    expect(input()).toHaveAttribute('aria-invalid', 'false')
    expect(screen.queryByText(message)).not.toBeInTheDocument()
    expect(candidates().getByRole('heading', { name: crmClientA.full_name })).toBeVisible()
    expect(manualCalls(calls)).toHaveLength(0)
  })

  it('игнорирует позднюю выдачу по имени после отправки ссылки', async () => {
    const slow = deferred<Response>()
    const { user, calls } = await setup([manualRoute(({ body }) =>
      (body as { mode: string }).mode === 'name' ? slow.promise : manualSearchResponse([crmClientA]))])
    enterQuery('Королёв')
    await user.click(searchButton())
    await waitFor(() => expect(manualCalls(calls)).toHaveLength(1))
    expect(candidates().getByRole('status')).toHaveTextContent('Ищем в Bitrix…')

    enterQuery(bitrixCard)
    await user.click(searchButton())
    expect(await candidates().findByRole('heading', { name: crmClientA.full_name })).toBeVisible()
    await act(async () => slow.resolve(manualSearchResponse([crmClientC])))
    expect(candidates().getByRole('heading', { name: crmClientA.full_name })).toBeVisible()
    expect(candidates().queryByRole('heading', { name: crmClientC.full_name })).not.toBeInTheDocument()
    expect(manualCalls(calls).map(({ body }) => body)).toEqual([
      { mode: 'name', query: 'Королёв' }, { mode: 'id', id: '1352' },
    ])
    expectSitePreserved()
  })

  it.each([
    [404, 'crm_client_not_found', 'Карточка с таким номером не найдена в Bitrix. Проверьте номер или ссылку.'],
    [404, 'internal_error', 'Не удалось выполнить поиск. Попробуйте ещё раз.'],
    [502, 'crm_search_failed', 'Не удалось получить кандидатов. Попробуйте ещё раз.'],
    [503, 'crm_source_unavailable', 'Не удалось получить кандидатов. Попробуйте ещё раз.'],
  ])('для поиска по ID отображает ошибку %s %s в области кандидатов', async (status, code, message) => {
    const { user, calls } = await setup([manualRoute(() => jsonResponse({ code }, status))])
    enterQuery('1354')
    await user.click(searchButton())
    expect(await candidates().findByRole('alert')).toHaveTextContent(message)
    expect(input()).toHaveAttribute('aria-invalid', 'false')
    expect(input()).toHaveValue('1354')
    expect(manualCalls(calls).map(({ body }) => body)).toEqual([{ mode: 'id', id: '1354' }])
    expectSitePreserved()
  })

  it('сбрасывает выбор, оценку и подтверждение, затем проверяет новую пару с тем же SITE', async () => {
    const { user, calls } = await setup([{ method: 'POST', path: assessmentPath, handler: () => confirmationAssessment() }])
    await selectFirstCandidate(user)
    expect(await screen.findByRole('heading', { name: 'Требуется подтверждение' })).toBeVisible()
    await user.click(screen.getByRole('checkbox'))
    await user.type(review().getByRole('textbox'), 'Сверено')

    enterQuery('Королёв')
    expect(screen.queryByRole('heading', { name: reviewName })).not.toBeInTheDocument()
    expect(screen.queryByText(crmClientA.full_name)).not.toBeInTheDocument()
    expectSitePreserved()
    await user.click(searchButton())
    await selectFirstCandidate(user)
    expect(await screen.findByRole('heading', { name: 'Требуется подтверждение' })).toBeVisible()
    expect(screen.getByRole('checkbox')).not.toBeChecked()
    expect(review().getByRole('textbox')).toHaveValue('')
    expect(assessmentBodies(calls)).toEqual([originalPair, { ...originalPair, crm_id: crmClientC.id }])

    await user.click(changeChoice())
    expect(candidates().getByRole('region', { name: 'Найденные дети' })).toHaveFocus()
    expect(candidates().getByRole('heading', { name: crmClientC.full_name })).toBeVisible()
    expect(input()).toHaveValue('Королёв')
    expect(manualCalls(calls)).toHaveLength(1)
    expectSitePreserved()
  })

  it('игнорирует поздний ответ по Иванову после более быстрой выдачи по Королёву', async () => {
    const slow = deferred<Response>()
    const { user, calls } = await setup([manualRoute(({ body }) =>
      (body as { query: string }).query === 'Иванов' ? slow.promise : manualSearchResponse([crmClientC]))])
    enterQuery('Иванов')
    await user.click(searchButton())
    await waitFor(() => expect(manualCalls(calls)).toHaveLength(1))
    expect(candidates().getByRole('status')).toHaveTextContent('Ищем в Bitrix…')
    expect(searchButton()).toBeDisabled()

    enterQuery('Королёв')
    await user.click(searchButton())
    expect(await candidates().findByRole('heading', { name: crmClientC.full_name })).toBeVisible()
    await act(async () => slow.resolve(manualSearchResponse([crmClientA])))
    expect(candidates().getByRole('heading', { name: crmClientC.full_name })).toBeVisible()
    expect(candidates().queryByRole('heading', { name: crmClientA.full_name })).not.toBeInTheDocument()
    expectSitePreserved()
  })

  it('сразу скрывает прежнюю выдачу при изменении текста до следующего запроса', async () => {
    const { user } = await setup()
    enterQuery('Иванов')
    await user.click(searchButton())
    expect(await candidates().findByRole('heading', { name: crmClientA.full_name })).toBeVisible()
    enterQuery('Королёв')
    expect(candidates().queryByRole('button', { name: /^выбрать:/ })).not.toBeInTheDocument()
    expect(candidates().getByRole('status')).toBeEmptyDOMElement()
    expect(await candidates().findByRole('heading', { name: crmClientC.full_name })).toBeVisible()
  })

  it.each(['', '  '])('отличает пропущенный автопоиск, пустой ввод %j и пустую ручную выдачу', async (emptyQuery) => {
    const { user, calls } = await setup([{
      method: 'GET', path: siteCandidatesPath(siteClientB.id),
      handler: () => siteCandidatesResponse({ search_status: 'not_performed', search_reason: 'no_searchable_name', candidates: [] }),
    }])
    expect(candidates().getByText('По имени этой записи нельзя найти кандидатов автоматически.')).toBeVisible()
    enterQuery(emptyQuery)
    await user.click(searchButton())
    expect(input()).toHaveAttribute('aria-invalid', 'true')
    expect(input()).toHaveAccessibleDescription(/Введите имя, номер карточки Bitrix или полную ссылку./)
    expect(input()).toHaveFocus()
    expect(manualCalls(calls)).toHaveLength(0)

    enterQuery('Никого')
    expect(input()).toHaveAttribute('aria-invalid', 'false')
    await user.click(searchButton())
    expect(await candidates().findByText('Подходящие карточки не найдены.')).toBeVisible()
    expect(candidates().getByRole('status')).toHaveTextContent('Найдено кандидатов: 0')
    expect(candidates().getByText('Проверьте написание имени или попробуйте другую часть ФИО.')).toBeVisible()
    expect(candidates().queryByRole('alert')).not.toBeInTheDocument()
    await user.click(clearButton())
    expect(candidates().getByText('По имени этой записи нельзя найти кандидатов автоматически.')).toBeVisible()
    expectSitePreserved()
  })

  it.each([
    [500, 'internal_error', 'Не удалось выполнить поиск. Попробуйте ещё раз.'],
    [503, 'crm_source_unavailable', 'Не удалось получить кандидатов. Попробуйте ещё раз.'],
  ])('показывает ошибку %s и выполняет повторный поиск с тем же SITE', async (status, code, message) => {
    const handler = vi.fn(() => manualSearchResponse([crmClientC]))
      .mockImplementationOnce(() => jsonResponse({ code }, status))
    const { user, calls } = await setup([manualRoute(handler)])
    enterQuery('Королёв')
    await user.click(searchButton())
    expect(await candidates().findByRole('alert')).toHaveTextContent(message)
    expect(candidates().getByText('Нажмите «искать», чтобы повторить.')).toBeVisible()
    expect(candidates().queryByText(/Никого не нашли|Подходящие карточки не найдены/)).not.toBeInTheDocument()
    await user.click(searchButton())
    expect(await candidates().findByRole('heading', { name: crmClientC.full_name })).toBeVisible()
    expect(manualCalls(calls).map(({ body }) => body)).toEqual(Array(2).fill({ mode: 'name', query: 'Королёв' }))
    expectSitePreserved()
  })

  it('запускает поиск по Enter и кнопке сразу, отменяя ожидающий таймер', async () => {
    const { user, calls } = await setup()
    await user.click(input())
    const schedule = vi.spyOn(globalThis, 'setTimeout')
    const cancel = vi.spyOn(globalThis, 'clearTimeout')
    const debounceTimer = () => schedule.mock.results[schedule.mock.calls.findLastIndex(([, delay]) => delay === 300)]?.value
    try {
      enterQuery('Иванов')
      const firstTimer = debounceTimer()
      expect(firstTimer).toBeDefined()
      await user.keyboard('{Enter}')
      await candidates().findByRole('heading', { name: crmClientA.full_name })
      expect(cancel).toHaveBeenCalledWith(firstTimer)
      expect(manualCalls(calls)).toMatchObject([{ body: { mode: 'name', query: 'Иванов' } }])
      enterQuery('Королёв')
      const secondTimer = debounceTimer()
      expect(secondTimer).toBeDefined()
      expect(secondTimer).not.toBe(firstTimer)
      fireEvent.click(searchButton())
      await candidates().findByRole('heading', { name: crmClientC.full_name })
      expect(cancel).toHaveBeenCalledWith(secondTimer)
      expect(manualCalls(calls)).toHaveLength(2)
      expect(manualCalls(calls)[1]?.body).toEqual({ mode: 'name', query: 'Королёв' })
    } finally {
      schedule.mockRestore()
      cancel.mockRestore()
    }
    expectSitePreserved()
  })

  it('очищает ручной поиск и выбранную пару и восстанавливает автоматический список', async () => {
    const { user, calls } = await setup()
    enterQuery('Королёв')
    await user.click(searchButton())
    await selectFirstCandidate(user)
    expect(await screen.findByRole('heading', { name: readyHeading })).toBeVisible()
    await user.click(clearButton())
    expect(input()).toHaveValue('')
    expect(input()).toHaveFocus()
    expect(screen.queryByRole('button', { name: 'Изменить выбор' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: reviewName })).not.toBeInTheDocument()
    expect(candidates().getAllByRole('heading', { level: 3 }).map((heading) => heading.textContent)).toEqual([
      crmClientA.full_name, crmClientC.full_name,
    ])
    expect(manualCalls(calls)).toHaveLength(1)
    expectSitePreserved()
  })

  it('при смене SITE очищает поле и игнорирует ответ ручного поиска для прежней записи', async () => {
    const pending = deferred<Response>()
    const { user, calls } = await setup([manualRoute(() => pending.promise)])
    enterQuery('Королёв')
    await user.click(searchButton())
    await waitFor(() => expect(manualCalls(calls)).toHaveLength(1))
    await lookupSiteRecord(user, siteClientD.id)
    expect(await screen.findByText(siteClientD.full_name)).toBeVisible()
    await user.click(summary())
    expect(await screen.findByRole('searchbox')).toHaveValue('')
    await act(async () => pending.resolve(manualSearchResponse([crmClientC])))
    expect(candidates().getByText('Проверьте номер записи и попробуйте ещё раз.')).toBeVisible()
    expect(screen.queryByText(crmClientC.full_name)).not.toBeInTheDocument()
  })

  it('отключает ручной поиск и очистку до сохранения ручной пары', async () => {
    const pending = deferred<Response>()
    const { user, calls } = await setup([saveRoute(() => pending.promise)])
    enterQuery('Иванов')
    await user.click(searchButton())
    await selectFirstCandidate(user)
    expect(await screen.findByRole('heading', { name: readyHeading })).toBeVisible()
    await user.click(saveButton())
    expect(input()).toBeDisabled()
    expect(searchButton()).toBeDisabled()
    expect(clearButton()).toBeDisabled()
    await user.click(clearButton())
    expect(input()).toHaveValue('Иванов')
    expect(manualCalls(calls)).toHaveLength(1)
    await waitFor(() => expect(saveBodies(calls)).toEqual([{ ...originalPair, assessment_token: 'assessment-token' }]))
    pending.resolve(success())
    await expectStartAfterSave()
    await lookupSiteRecord(user)
    await user.click(await screen.findByText('Поиск вручную', { selector: 'summary' }))
    expect(await screen.findByRole('searchbox')).toHaveValue('')
  })
})

const reviewName = 'Проверка выбранной пары'
const readyHeading = 'Связь можно сохранить'
const retryName = 'Повторить проверку пары'
const originalPair = { crm_id: crmClientA.id, site_id: siteClientB.id }
const crmSnapshot = { ...crmClientA, full_name: 'Иванов Иван Иванович', birthday: '1983-05-16', bitrix_url: 'https://example.test/fresh' }
const siteSnapshot = { ...siteClientB, full_name: 'Иван Иванов', birthday: '1983-05-16' }
const review = () => within(screen.getByRole('region', { name: reviewName }))
const changeChoice = () => screen.getByRole('button', { name: 'Изменить выбор' })
const assessmentBodies = (calls: FetchCall[]) => calls.filter(({ method, pathname }) =>
  method === 'POST' && pathname === assessmentPath).map(({ body }) => body)

async function choosePair(user: ReturnType<typeof userEvent.setup>) {
  await lookupSiteRecord(user)
  await selectFirstCandidate(user)
}

describe('автоматическая проверка пары', () => {
  let calls: FetchCall[]

  function setup(handler: () => Response | Promise<Response>) {
    calls = installFetchMock(baseRoutes([{ method: 'POST', path: assessmentPath, handler }])).calls
    renderApp()
    return userEvent.setup()
  }

  afterEach(() => {
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === '/api/v1/links')).toEqual([])
  })

  it('показывает совпадения и заменяет обе карточки свежим снимком после одного POST', async () => {
    const user = setup(() => readyAssessment({ crm_client: crmSnapshot, site_client: siteSnapshot }))
    await choosePair(user)
    expect(await screen.findByRole('heading', { name: readyHeading })).toBeVisible()
    expect(review().getByRole('status')).toHaveAttribute('aria-atomic', 'true')
    expect(review().getByText('существенных расхождений в данных пары нет.')).toBeVisible()
    expect(review().getByRole('list')).toHaveClass('text-success', 'bg-success-surface')
    expect(review().getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'имя — совпадает.', 'фамилия — совпадает.', 'дата рождения — совпадает.',
    ])
    expect(screen.getByText(crmSnapshot.full_name)).toHaveFocus()
    expect(screen.getByText(siteSnapshot.full_name)).toBeVisible()
    expect(screen.queryByText(crmClientA.full_name)).not.toBeInTheDocument()
    expect(screen.queryByText(siteClientB.full_name)).not.toBeInTheDocument()
    expect(screen.getAllByText('16.05.1983')).toHaveLength(2)
    expect(screen.getByText(crmClientA.id)).toBeVisible()
    expect(screen.getByText(siteClientB.id)).toBeVisible()
    const link = review().getByRole('link', { name: 'Карточка в Bitrix № 1352 (новая вкладка)' })
    expect(link).toHaveAttribute('href', crmSnapshot.bitrix_url)
    expect(link).toHaveAttribute('target', '_blank')
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
    expect(assessmentBodies(calls)).toEqual([originalPair])
  })

  it('показывает янтарные различия по проверкам без UF-сообщений', async () => {
    const user = setup(confirmationAssessment)
    await choosePair(user)
    expect(await screen.findByRole('heading', { name: 'Требуется подтверждение' })).toBeVisible()
    expect(review().getByRole('list')).toHaveClass('text-warning', 'bg-warning-surface')
    expect(review().getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'имя — похоже, сверьте записи.',
      'фамилия — значения в записи сайта и в Bitrix различаются.',
      'дата рождения — не указано в одной из записей.',
    ])
    expect(screen.queryByText(/в карточке Bitrix указаны разные значения/)).not.toBeInTheDocument()
    expect(screen.queryByText(/неясно, какая часть ФИО/)).not.toBeInTheDocument()
    expect(screen.getByRole('checkbox')).not.toBeChecked()
    expect(review().getByRole('textbox')).toHaveValue('')
  })

  it('не показывает старые UF-сообщения, даже если backend вернул legacy-конфликты', async () => {
    const user = setup(() => confirmationAssessment({
      crm_name_conflicts: [
        { field: 'first_name', code: 'crm_title_uf_conflict' },
        { field: 'patronymic', code: 'crm_title_uf_role_uncertain' },
      ],
    }))
    await choosePair(user)
    expect(await screen.findByRole('heading', { name: 'Требуется подтверждение' })).toBeVisible()
    expect(review().getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'имя — похоже, сверьте записи.',
      'фамилия — значения в записи сайта и в Bitrix различаются.',
      'дата рождения — не указано в одной из записей.',
    ])
    expect(screen.queryByText(/в карточке Bitrix указаны разные значения/)).not.toBeInTheDocument()
    expect(screen.queryByText(/неясно, какая часть ФИО/)).not.toBeInTheDocument()
  })

  it('объясняет перестановку и остаток полного имени без ложного расхождения фамилии', async () => {
    const user = setup(() => confirmationAssessment({
      checks: [
        { field: 'full_name', code: 'probable_match' },
        { field: 'full_name', code: 'mismatch' },
        { field: 'birthday', code: 'exact' },
        { field: 'future_field', code: 'future_code' },
        { field: 'first_name', code: 'future_code' },
      ] as never,
      crm_name_conflicts: [],
    }))
    await choosePair(user)
    expect(await screen.findByRole('heading', { name: 'Требуется подтверждение' })).toBeVisible()
    expect(review().getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'дата рождения — совпадает.',
      'полное имя — похоже, имя и фамилия записаны в другом порядке. Сверьте записи.',
      'полное имя — в карточке Bitrix есть слова, которых нет в записи сайта. Сверьте записи.',
    ])
    expect(review().queryByText(/фамилия — значения различаются/)).not.toBeInTheDocument()
  })

  it('показывает отдельную блокировку и оставляет исходные карточки', async () => {
    const user = setup(() => blockedAssessment(['crm_not_found', 'site_not_found', 'crm_already_linked', 'site_already_linked', 'future_reason']))
    await choosePair(user)
    expect(await screen.findByRole('heading', { name: 'Связь сохранить нельзя' })).toBeVisible()
    const list = review().getByRole('list', { name: 'Почему эту пару нельзя сохранить' })
    expect(list.parentElement).toHaveClass('border-destructive')
    expect(within(list).getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'Карточки ребёнка больше нет в Bitrix. Выберите другого ребёнка.',
      'Запись на сайте не найдена. Проверьте номер записи.',
      'Карточка этого ребёнка уже связана с другой записью на сайте. Посмотрите список сохранённых связей — нужная связь, возможно, уже есть.',
      'Эта запись на сайте уже связана с другим ребёнком из Bitrix. Посмотрите список сохранённых связей — нужная связь, возможно, уже есть.',
      'Проверьте выбранные записи или сообщите администратору.',
    ])
    expect(screen.getByText(crmClientA.full_name)).toBeVisible()
    expect(screen.getByText(siteClientB.full_name)).toBeVisible()
    expect(review().queryByRole('button', { name: retryName })).not.toBeInTheDocument()
  })

  it('блокирует сохранение во время проверки и после ошибки, повторяет только оценку', async () => {
    const pending = deferred<Response>()
    const retry = deferred<Response>()
    let attempts = 0
    const user = setup(() => ++attempts === 1 ? pending.promise : retry.promise)
    await choosePair(user)
    expect(review().getByRole('status')).toHaveTextContent('Проверяем пару…')
    expect(screen.getByText(crmClientA.full_name)).toHaveFocus()
    pending.resolve(failedAssessment())
    const alert = await review().findByRole('alert')
    expect(alert).toHaveTextContent('Не удалось проверить пару. Попробуйте ещё раз.')
    expect(screen.getByText(crmClientA.full_name)).toBeVisible()
    expect(screen.getByText(siteClientB.full_name)).toBeVisible()
    await user.tab()
    expect(changeChoice()).toHaveFocus()
    await user.tab()
    expect(review().getByRole('button', { name: retryName })).toHaveFocus()
    await user.keyboard('{Enter}')
    const status = review().getByRole('status')
    expect(status).toHaveFocus()
    expect(status).toHaveTextContent('Проверяем пару…')
    retry.resolve(readyAssessment({ crm_client: crmSnapshot, site_client: siteSnapshot }))
    expect(await screen.findByRole('heading', { name: readyHeading })).toBeVisible()
    expect(review().queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.getByText(crmSnapshot.full_name)).toBeVisible()
    expect(screen.getByText(siteSnapshot.full_name)).toBeVisible()
    expect(assessmentBodies(calls)).toEqual([originalPair, originalPair])
    expect(calls.filter(({ pathname }) => pathname.startsWith('/api/v1/site-clients/'))).toHaveLength(1)
  })

  it('при A → C → A принимает только оценку последнего выбора', async () => {
    const first = deferred<Response>()
    const last = deferred<Response>()
    let attempt = 0
    const user = setup(() => {
      attempt += 1
      if (attempt === 1) return first.promise
      if (attempt === 2) return readyAssessment({ crm_client: crmClientC })
      return last.promise
    })
    await choosePair(user)
    await waitFor(() => expect(assessmentBodies(calls)).toEqual([originalPair]))
    await user.click(changeChoice())
    expect(screen.queryByRole('region', { name: reviewName })).not.toBeInTheDocument()
    await user.click(await screen.findByRole('button', { name: /выбрать: Королёв/ }))
    expect(await screen.findByRole('heading', { name: readyHeading })).toBeVisible()
    expect(screen.getByText(crmClientC.full_name)).toBeVisible()
    await user.click(changeChoice())
    await selectFirstCandidate(user)
    await waitFor(() => expect(attempt).toBe(3))
    await act(async () => {
      first.resolve(blockedAssessment())
      await first.promise
    })
    expect(review().getByRole('status')).toHaveTextContent('Проверяем пару…')
    expect(screen.queryByRole('heading', { name: 'Связь сохранить нельзя' })).not.toBeInTheDocument()
    last.resolve(readyAssessment({ crm_client: crmSnapshot }))
    expect(await screen.findByText(crmSnapshot.full_name)).toBeVisible()
    expect(assessmentBodies(calls)).toEqual([originalPair, { ...originalPair, crm_id: crmClientC.id }, originalPair])
  })

  it.each(['Изменить выбор', 'смена номера SITE', 'загрузить запись'])('сбрасывает оценку и снимок при действии «%s»', async (action) => {
    const user = setup(() => readyAssessment({ crm_client: crmSnapshot, site_client: siteSnapshot }))
    await choosePair(user)
    expect(await screen.findByText(siteSnapshot.full_name)).toBeVisible()
    if (action === 'смена номера SITE') {
      await lookupSiteRecord(user, siteClientD.id)
      expect(await screen.findByText(siteClientD.full_name)).toBeVisible()
    } else {
      await user.click(screen.getByRole('button', { name: action }))
      expect(await screen.findByRole('region', { name: 'Найденные дети' })).toBeVisible()
      expect(screen.getByText(siteClientB.full_name)).toBeVisible()
    }
    expect(screen.queryByRole('region', { name: reviewName })).not.toBeInTheDocument()
    expect(screen.queryByText(siteSnapshot.full_name)).not.toBeInTheDocument()
    expect(screen.queryByText(crmSnapshot.full_name)).not.toBeInTheDocument()
    expect(assessmentBodies(calls)).toEqual([originalPair])
  })

  it('после возврата прежнего номера требует новый поиск и новую оценку', async () => {
    const user = setup(() => readyAssessment())
    await choosePair(user)
    await screen.findByRole('heading', { name: readyHeading })
    const input = screen.getByRole('textbox', { name: 'Номер записи на сайте' })
    await user.clear(input)
    await user.type(input, siteClientB.id)
    expect(screen.queryByRole('heading', { name: 'База сайта' })).not.toBeInTheDocument()
    expect(screen.queryByRole('region', { name: reviewName })).not.toBeInTheDocument()
    expect(assessmentBodies(calls)).toEqual([originalPair])

    await user.click(screen.getByRole('button', { name: 'загрузить запись' }))
    await selectFirstCandidate(user)
    await screen.findByRole('heading', { name: readyHeading })
    expect(calls.filter(({ pathname }) => pathname === siteCandidatesPath(siteClientB.id))).toHaveLength(2)
    expect(assessmentBodies(calls)).toEqual([originalPair, originalPair])
  })
})

const linksPath = '/api/v1/links'
const saveName = 'Сохранить связь'
const confirmationHeading = 'Требуется подтверждение'
const failedSaveMessage = 'Что-то пошло не так. Попробуйте чуть позже или сообщите администратору.'
const expiredNotice = 'Срок проверки истёк. Проверяем пару ещё раз.'
const previousFailure = 'Не удалось сохранить ранее отправленную пару'
const savedLink = savedLinkA
const success = () => jsonResponse(savedLink, 201)
const saveButton = () => screen.getByRole('button', { name: saveName })
const siteInput = () => screen.getByRole('textbox', { name: 'Номер записи на сайте' })
const checkbox = () => screen.getByRole('checkbox', { name: 'Подтверждаю, что это один и тот же человек' })
const reason = () => screen.getByRole('textbox', { name: 'Причина подтверждения' })
const saveBodies = (calls: FetchCall[]) => calls.filter(({ method, pathname }) =>
  method === 'POST' && pathname === linksPath).map(({ body }) => body)
const saveRoute = (handler: Route['handler']): Route => ({ method: 'POST', path: linksPath, handler })
const assessmentRoute = (handler: Route['handler']): Route => ({ method: 'POST', path: assessmentPath, handler })

async function setupSave(routes: Route[] = [], heading = readyHeading) {
  const { calls } = installFetchMock(baseRoutes(routes))
  const user = userEvent.setup()
  renderApp()
  await choosePair(user)
  await screen.findByRole('heading', { name: heading })
  return { calls, user }
}

async function expectStartAfterSave() {
  const message = await screen.findByText(/Готово\. Связь сохранена/)
  expect(message).toHaveAttribute('role', 'status')
  expect(message).toHaveClass('bg-success-surface', 'text-success')
  expect(message).toHaveTextContent('карточка ребёнка № 1352 в Bitrix и запись на сайте № 3586')
  expect(siteInput()).toHaveValue('')
  expect(siteInput()).toHaveFocus()
  expect(screen.queryByRole('heading', { name: 'База сайта' })).not.toBeInTheDocument()
  expect(screen.queryByRole('heading', { name: 'Bitrix (CRM)' })).not.toBeInTheDocument()
  expect(screen.queryByRole('region', { name: reviewName })).not.toBeInTheDocument()
  expect(screen.queryByRole('region', { name: 'Найденные дети' })).not.toBeInTheDocument()
  expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
  expect(screen.queryByRole('textbox', { name: 'Причина подтверждения' })).not.toBeInTheDocument()
}

describe('автоматическая связь из фона', () => {
  it('показывается как сохранённая и не предлагает ручное сохранение', async () => {
    const linked = matchingCase({
      site_id: '3586', state: 'linked', allowed_actions: [],
      linked_crm_id: crmClientA.id, manual_only: false, candidate_count: 1,
    })
    const { calls } = installFetchMock(baseRoutes([
      {
        method: 'GET',
        path: '/api/v1/matching-cases',
        handler: ({ url }) => {
          const scope = new URL(url, 'http://localhost').searchParams.get('scope')
          return jsonResponse({ items: scope === 'closed' ? [linked] : [] })
        },
      },
      {
        method: 'GET',
        path: '/api/v1/matching-cases/3586',
        handler: () => jsonResponse(caseDetail({
          state: 'linked', allowed_actions: [], linked_crm_id: crmClientA.id, manual_only: false,
        })),
      },
      { method: 'GET', path: '/api/v1/links', handler: () => jsonResponse([savedLinkA]) },
    ]))
    renderApp()
    const closed = await screen.findByRole('region', { name: 'Связи созданы' })
    expect(await within(closed).findByText('Связь создана автоматически')).toBeVisible()
    const saved = await screen.findByRole('table')
    expect(within(saved).getByText(savedLinkA.crm_id)).toBeVisible()
    expect(within(saved).getByText(savedLinkA.site_id)).toBeVisible()

    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3586' }))
    const noticeHeading = await screen.findByRole('heading', { name: 'Открытое дело: запись на сайте № 3586' })
    const notice = noticeHeading.closest('[data-slot="card"]') as HTMLElement
    expect(within(notice).getByText('Связь создана автоматически')).toBeVisible()
    expect(within(notice).getByText('Связь создана с карточкой Bitrix № 1352.')).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Сохранить связь' })).not.toBeInTheDocument()
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === '/api/v1/links')).toEqual([])
  })
})

describe('явное сохранение пары', () => {
  it('сохраняет готовую пару вручную с токеном и возвращает старт после 201', async () => {
    const { user, calls } = await setupSave()
    expect(saveBodies(calls)).toEqual([])
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
    saveButton().focus()
    await user.keyboard('{Enter}')
    await expectStartAfterSave()
    expect(saveBodies(calls)).toEqual([{ ...originalPair, assessment_token: 'assessment-token' }])
  })

  it('имена сохранённых записей остаются в статусе до смены номера SITE', async () => {
    const { user } = await setupSave()
    await user.click(saveButton())
    await expectStartAfterSave()
    await user.type(siteInput(), siteClientD.id)
    expect(screen.queryByText(/Связь сохранена/)).not.toBeInTheDocument()
  })

  it.each([
    ['та же связь', savedLinkA],
    ['совпадает номер связи', { ...savedLinkA, crm_id: '9999', site_id: '9998' }],
    ['совпадает пара', { ...savedLinkA, id: 'another-link' }],
  ])('показывает строку и подтверждение до фонового GET и убирает дубли: %s', async (_, serverLink) => {
    const refresh = deferred<Response>()
    let saved = false
    const { user, calls } = await setupSave([
      saveRoute(() => { saved = true; return success() }),
      { method: 'GET', path: linksPath, handler: () => saved ? refresh.promise : jsonResponse([]) },
    ])
    await screen.findByRole('link', { name: 'Скачать CSV' })
    await user.click(saveButton())
    await expectStartAfterSave()
    const immediateTable = within(screen.getByRole('table'))
    expect(immediateTable.getByText(crmClientA.id)).toBeVisible()
    expect(immediateTable.getByText(siteClientB.id)).toBeVisible()
    expect(immediateTable.getAllByRole('row')).toHaveLength(2)
    expect(screen.getByRole('button', { name: 'Скачать CSV' })).toBeDisabled()
    expect(calls.filter(({ method, pathname }) => method === 'GET' && pathname === linksPath)).toHaveLength(2)
    await act(async () => {
      refresh.resolve(jsonResponse([serverLink]))
      await refresh.promise
    })
    await screen.findByRole('link', { name: 'Скачать CSV' })
    const table = within(screen.getByRole('table'))
    expect(table.getByText(serverLink.crm_id)).toBeVisible()
    expect(table.getByText(serverLink.site_id)).toBeVisible()
    expect(table.getAllByRole('row')).toHaveLength(2)
    expect(screen.getByText(/Связь сохранена/)).toBeVisible()
  })

  it.each([500, 200])('сохраняет строку при фоновом GET %i без новой связи, при ошибке — и после повтора', async (status) => {
    const refresh = deferred<Response>()
    let saved = false
    let retried = false
    const { user } = await setupSave([
      saveRoute(() => { saved = true; return success() }),
      { method: 'GET', path: linksPath, handler: () => saved && !retried ? refresh.promise : jsonResponse([]) },
    ])
    await user.click(saveButton())
    await expectStartAfterSave()
    expect(within(screen.getByRole('table')).getByText(siteClientB.id)).toBeVisible()
    await act(async () => {
      refresh.resolve(status === 500 ? failedAssessment() : jsonResponse([]))
      await refresh.promise
    })
    if (status === 500) {
      await screen.findByText(/Не удалось обновить сведения\. Сохранённые связи остаются в списке\./)
      expect(screen.getByRole('button', { name: 'Скачать CSV' })).toBeDisabled()
      expect(within(screen.getByRole('table')).getByText(siteClientB.id)).toBeVisible()
      retried = true
      await user.click(screen.getByRole('button', { name: 'Повторить' }))
      await screen.findByRole('link', { name: 'Скачать CSV' })
      expect(screen.queryByText(/Не удалось обновить сведения\. Сохранённые связи остаются в списке\./)).not.toBeInTheDocument()
    } else {
      await screen.findByRole('link', { name: 'Скачать CSV' })
    }
    const table = within(screen.getByRole('table'))
    expect(table.getByText(crmClientA.id)).toBeVisible()
    expect(table.getByText(siteClientB.id)).toBeVisible()
    expect(table.getAllByRole('row')).toHaveLength(2)
    expect(screen.getByText(/Связь сохранена/)).toBeVisible()
  })

  it('отметка обязательна, комментарий необязателен', async () => {
    const { user, calls } = await setupSave([assessmentRoute(() => confirmationAssessment())], confirmationHeading)
    const confirmationHint = 'Отметьте совпадение, чтобы сохранить связь.'
    expect(checkbox()).toBeRequired()
    expect(saveButton()).toBeDisabled()
    expect(saveButton()).toHaveAccessibleDescription(confirmationHint)
    expect(review().getByText(confirmationHint)).toBeVisible()
    await user.click(saveButton())
    expect(saveBodies(calls)).toEqual([])
    await user.click(checkbox())
    expect(saveButton()).toBeEnabled()
    expect(saveButton()).not.toHaveAccessibleDescription()
    expect(review().queryByText(confirmationHint)).not.toBeInTheDocument()
    await user.click(saveButton())
    await expectStartAfterSave()
    expect(saveBodies(calls)).toEqual([{ ...originalPair, assessment_token: 'assessment-token', confirmed: true }])
  })

  it.each([['   ', {}], ['  Сверено  ', { reason: 'Сверено' }]])('отправляет необязательную причину после trim %#', async (comment, fields) => {
    const { user, calls } = await setupSave([assessmentRoute(() => confirmationAssessment())], confirmationHeading)
    await user.click(checkbox())
    await user.type(reason(), comment)
    await user.click(saveButton())
    await expectStartAfterSave()
    expect(saveBodies(calls)).toEqual([{ ...originalPair, assessment_token: 'assessment-token', confirmed: true, ...fields }])
  })

  it('ограничивает причину 1000 Unicode-символами после trim', async () => {
    const { user, calls } = await setupSave([assessmentRoute(() => confirmationAssessment())], confirmationHeading)
    await user.click(checkbox())
    fireEvent.change(reason(), { target: { value: ' ' + '🙂'.repeat(1001) + ' ' } })
    expect(saveButton()).toBeDisabled()
    expect(reason()).toHaveAccessibleDescription(/Сократите причину подтверждения до 1000 символов/)
    expect(saveBodies(calls)).toEqual([])
    const valid = '🙂'.repeat(1000)
    fireEvent.change(reason(), { target: { value: ' ' + valid + ' ' } })
    await user.click(saveButton())
    await expectStartAfterSave()
    expect(saveBodies(calls)).toEqual([{ ...originalPair, assessment_token: 'assessment-token', confirmed: true, reason: valid }])
  })

  it('объясняет блокировку и не отправляет POST', async () => {
    const { user, calls } = await setupSave([assessmentRoute(() => blockedAssessment())], 'Связь сохранить нельзя')
    expect(saveButton()).toBeDisabled()
    expect(review().getByText(/уже связана с другим ребёнком из Bitrix/)).toBeVisible()
    await user.click(saveButton())
    expect(saveBodies(calls)).toEqual([])
  })

  it('двойное нажатие отправляет один POST и отключает форму', async () => {
    const pending = deferred<Response>()
    const { user, calls } = await setupSave([
      assessmentRoute(() => confirmationAssessment()), saveRoute(() => pending.promise),
    ], confirmationHeading)
    await user.click(checkbox())
    await user.dblClick(saveButton())
    expect(screen.getByRole('button', { name: 'Сохраняем связь…' })).toBeDisabled()
    expect(checkbox()).toBeDisabled()
    expect(reason()).toBeDisabled()
    await waitFor(() => expect(saveBodies(calls)).toHaveLength(1))
    pending.resolve(success())
    await expectStartAfterSave()
    expect(saveBodies(calls)).toHaveLength(1)
  })

  it('не отправляет повторный POST для уже сохранённой пары', async () => {
    const { user, calls } = await setupSave()
    await user.click(saveButton())
    await expectStartAfterSave()
    await choosePair(user)
    expect(await screen.findByRole('heading', { name: 'Связь уже сохранена' })).toBeVisible()
    expect(review().queryByRole('heading', { name: readyHeading })).not.toBeInTheDocument()
    expect(review().queryByText(/существенных расхождений в данных пары нет/)).not.toBeInTheDocument()
    const savedHint = 'Эта пара уже сохранена. Повторно сохранять её не нужно.'
    expect(review().getByText(savedHint)).toBeVisible()
    expect(saveButton()).toHaveAccessibleDescription(savedHint)
    expect(saveButton()).toBeDisabled()
    await user.click(saveButton())
    expect(saveBodies(calls)).toHaveLength(1)
  })

  it('игнорирует смену номера и сброс выбора во время POST', async () => {
    const pending = deferred<Response>()
    const { user, calls } = await setupSave([saveRoute(() => pending.promise)])
    await user.click(saveButton())
    const saving = await screen.findByRole('button', { name: 'Сохраняем связь…' })
    expect(changeChoice()).toBeDisabled()
    // Нативное поле отключено. Синтетическое событие также проверяет гард App.
    fireEvent.change(siteInput(), { target: { value: '' } })
    await user.type(siteInput(), '9')
    await user.click(changeChoice())
    await user.click(saving)
    expect(siteInput()).toHaveValue(siteClientB.id)
    expect(screen.getByText(crmClientA.full_name)).toBeVisible()
    expect(screen.getByText(siteClientB.full_name)).toBeVisible()
    expect(saving).toBeVisible()
    expect(assessmentBodies(calls)).toEqual([originalPair])
    const expectedSave = { ...originalPair, assessment_token: 'assessment-token' }
    expect(saveBodies(calls)).toEqual([expectedSave])
    pending.resolve(success())
    await expectStartAfterSave()
    expect(saveBodies(calls)).toEqual([expectedSave])
  })

  it('игнорирует загрузку SITE кнопкой и Enter во время POST', async () => {
    const pending = deferred<Response>()
    const { user, calls } = await setupSave([saveRoute(() => pending.promise)])
    await user.click(saveButton())
    const lookupButton = screen.getByRole('button', { name: 'загрузить запись' })
    expect(siteInput()).toBeDisabled()
    expect(lookupButton).toBeDisabled()
    const savingStatus = screen.getByText('Сохраняем связь…', { selector: '[role="status"]' })
    expect(savingStatus).toBeVisible()
    await user.click(lookupButton)
    siteInput().focus()
    await user.keyboard('{Enter}')
    expect(calls.filter(({ pathname }) => pathname.startsWith('/api/v1/site-clients/'))).toHaveLength(1)
    pending.resolve(success())
    await expectStartAfterSave()
    expect(siteInput()).toBeEnabled()
    expect(lookupButton).toBeEnabled()
    expect(savingStatus).toBeEmptyDOMElement()
  })

  it('сохраняет карточки, отметку и причину после 500 и позволяет повторить POST', async () => {
    let attempts = 0
    const { user, calls } = await setupSave([
      assessmentRoute(() => confirmationAssessment({ crm_client: crmSnapshot, site_client: siteSnapshot })),
      saveRoute(() => ++attempts === 1 ? failedAssessment() : success()),
    ], confirmationHeading)
    await user.click(checkbox())
    await user.type(reason(), 'Сверено')
    await user.click(saveButton())
    expect(await screen.findByText(failedSaveMessage)).toHaveAttribute('role', 'alert')
    expect(changeChoice()).toBeEnabled()
    expect(screen.queryByText(/Готово|Связь сохранена/)).not.toBeInTheDocument()
    expect(siteInput()).toHaveValue(siteClientB.id)
    expect(screen.getByText(crmSnapshot.full_name)).toBeVisible()
    expect(screen.getByText(siteSnapshot.full_name)).toBeVisible()
    expect(checkbox()).toBeChecked()
    expect(reason()).toHaveValue('Сверено')
    await user.click(saveButton())
    await expectStartAfterSave()
    expect(saveBodies(calls)).toHaveLength(2)
    expect(saveBodies(calls)[1]).toEqual(saveBodies(calls)[0])
  })

  it('новый поиск сбрасывает отметку и причину даже для прежнего CRM', async () => {
    const { user, calls } = await setupSave([assessmentRoute(() => confirmationAssessment())], confirmationHeading)
    await user.click(checkbox())
    await user.type(reason(), 'Сверено')
    await choosePair(user)
    await screen.findByRole('heading', { name: confirmationHeading })
    expect(checkbox()).not.toBeChecked()
    expect(reason()).toHaveValue('')
    expect(saveButton()).toBeDisabled()
    expect(assessmentBodies(calls)).toEqual([originalPair, originalPair])
  })

  it.each([
    [500, () => failedAssessment()],
    [404, () => jsonResponse({ code: 'site_client_not_found' }, 404)],
    [200, () => siteCandidatesResponse({ site_client: siteClientD })],
  ] as const)('после смены SITE и ответа %s проверяет только заново выбранную пару', async (_, lookupResponse) => {
    let attempts = 0
    const { user, calls } = await setupSave([{
      method: 'GET', path: siteCandidatesPath(siteClientD.id),
      handler: () => ++attempts === 1 ? lookupResponse() : siteCandidatesResponse({ site_client: siteClientD }),
    }])
    await lookupSiteRecord(user, siteClientD.id)
    expect(screen.queryByRole('region', { name: reviewName })).not.toBeInTheDocument()
    if (attempts === 0 || !screen.queryByRole('region', { name: 'Найденные дети' })) {
      await waitFor(() => expect(screen.getByRole('button', { name: 'загрузить запись' })).toBeEnabled())
    }
    if (!screen.queryByRole('region', { name: 'Найденные дети' })) {
      await user.click(screen.getByRole('button', { name: 'загрузить запись' }))
    }
    await selectFirstCandidate(user)
    await screen.findByRole('heading', { name: readyHeading })
    expect(screen.getByText(siteClientD.full_name)).toBeVisible()
    expect(assessmentBodies(calls)).toEqual([originalPair, { ...originalPair, site_id: siteClientD.id }])
  })
})

describe('срок оценки и повторная проверка пары', () => {
  it.each([
    ['без токена', { token: null }],
    ['без срока', { expires_at: null }],
    ['со сроком без времени', { expires_at: '2099-01-01' }],
    ['с несуществующей датой', { expires_at: '2099-02-30T10:00:00Z' }],
    ['с истёкшим сроком', { expires_at: '2000-01-01T00:00:00Z' }],
  ] as const)('предлагает повторить оценку %s в обеих ветках сохранения', async (_, fields) => {
    for (const assessment of [readyAssessment, confirmationAssessment]) {
      let attempts = 0
      const { calls } = installFetchMock(baseRoutes([
        assessmentRoute(() => ++attempts === 1 ? assessment(fields) : assessment()),
      ]))
      const { unmount } = renderApp()
      const user = userEvent.setup()
      await choosePair(user)
      const retry = await screen.findByRole('button', { name: retryName })
      expect(review().getByRole('alert')).toHaveTextContent('Не удалось получить результат проверки. Повторите проверку пары.')
      expect(review().queryByRole('checkbox')).not.toBeInTheDocument()
      expect(review().queryByRole('button', { name: saveName })).not.toBeInTheDocument()
      await user.click(retry)
      expect(await screen.findByRole('button', { name: saveName })).toBeVisible()
      expect(assessmentBodies(calls)).toEqual([originalPair, originalPair])
      expect(saveBodies(calls)).toEqual([])
      unmount()
    }
  })

  it.each([readyHeading, confirmationHeading])('по TTL автоматически переоценивает %s и больше не отправляет старый токен', async (heading) => {
    const next = deferred<Response>()
    let attempts = 0
    const assessment = heading === readyHeading ? readyAssessment : confirmationAssessment
    const { user, calls } = await setupSave([assessmentRoute(() => ++attempts === 1
      ? assessment({ token: 'old-token', expires_at: new Date(Date.now() + 650).toISOString(), crm_client: crmSnapshot, site_client: siteSnapshot })
      : next.promise)], heading)
    if (heading === confirmationHeading) {
      await user.click(checkbox())
      await user.type(reason(), 'Сверено')
    }
    expect(saveButton()).toBeEnabled()
    expect((await screen.findByText(expiredNotice, {}, { timeout: 2500 })).closest('[role="status"]')).toBeVisible()
    expect(review().queryByRole('button', { name: saveName })).not.toBeInTheDocument()
    expect(screen.getByText(crmSnapshot.full_name)).toBeVisible()
    expect(screen.getByText(siteSnapshot.full_name)).toBeVisible()
    expect(saveBodies(calls)).toEqual([])
    next.resolve(confirmationAssessment({ token: 'fresh-token' }))
    await screen.findByRole('heading', { name: confirmationHeading })
    expect(checkbox()).not.toBeChecked()
    expect(reason()).toHaveValue('')
    expect(saveButton()).toBeDisabled()
    await user.click(checkbox())
    await user.click(saveButton())
    await expectStartAfterSave()
    expect(assessmentBodies(calls)).toEqual([originalPair, originalPair])
    expect(saveBodies(calls)).toEqual([{ ...originalPair, assessment_token: 'fresh-token', confirmed: true }])
  })

  it.each([
    [409, 'assessment_expired', expiredNotice],
    [409, 'assessment_stale', 'Нужна новая проверка пары. Проверяем данные ещё раз.'],
    [400, 'invalid_assessment_token', 'Нужна новая проверка пары. Проверяем данные ещё раз.'],
    [422, 'confirmation_required', 'Нужна новая проверка пары. Проверяем данные ещё раз.'],
    [400, 'invalid_confirmation', 'Нужна новая проверка пары. Проверяем данные ещё раз.'],
  ])('после %i %s требует свежую отметку и отправляет новый токен', async (status, code, notice) => {
    const next = deferred<Response>()
    let assessments = 0
    let saves = 0
    const { user, calls } = await setupSave([
      assessmentRoute(() => ++assessments === 1 ? confirmationAssessment({ token: 'old-token' }) : next.promise),
      saveRoute(() => ++saves === 1 ? jsonResponse({ code }, status) : success()),
    ], confirmationHeading)
    await user.click(checkbox())
    await user.type(reason(), 'Сверено')
    await user.click(saveButton())
    expect((await screen.findByText(notice)).closest('[role="status"]')).toBeVisible()
    expect(review().queryByRole('button', { name: saveName })).not.toBeInTheDocument()
    expect(review().getByRole('alert')).toBeVisible()
    next.resolve(confirmationAssessment({ token: 'fresh-token' }))
    await screen.findByRole('heading', { name: confirmationHeading })
    expect(checkbox()).not.toBeChecked()
    expect(reason()).toHaveValue('')
    expect(saveButton()).toBeDisabled()
    await user.click(checkbox())
    await user.click(saveButton())
    await expectStartAfterSave()
    expect(assessmentBodies(calls)).toEqual([originalPair, originalPair])
    expect(saveBodies(calls)).toEqual([
      { ...originalPair, assessment_token: 'old-token', confirmed: true, reason: 'Сверено' },
      { ...originalPair, assessment_token: 'fresh-token', confirmed: true },
    ])
  })

  it('сохраняет ошибку 500 и проверяет пару заново, если срок истёк во время POST', async () => {
    const pending = deferred<Response>()
    const next = deferred<Response>()
    const expiry = Date.now() + 300_000
    let attempts = 0
    const { user, calls } = await setupSave([
      assessmentRoute(() => ++attempts === 1 ? readyAssessment({ expires_at: new Date(expiry).toISOString() }) : next.promise),
      saveRoute(() => pending.promise),
    ])
    await user.click(saveButton())
    await screen.findByRole('button', { name: 'Сохраняем связь…' })
    const clock = vi.spyOn(Date, 'now').mockReturnValue(expiry + 1)
    try {
      expect(assessmentBodies(calls)).toEqual([originalPair])
      pending.resolve(failedAssessment())
      await screen.findByText(expiredNotice)
      expect(review().getByRole('alert')).toHaveTextContent(failedSaveMessage)
      next.resolve(readyAssessment({ token: 'fresh-token' }))
      await screen.findByRole('heading', { name: readyHeading })
      expect(review().getByRole('alert')).toHaveTextContent(failedSaveMessage)
      expect(screen.queryByText(/Связь сохранена/)).not.toBeInTheDocument()
      expect(assessmentBodies(calls)).toEqual([originalPair, originalPair])
      expect(saveBodies(calls)).toHaveLength(1)
    } finally {
      clock.mockRestore()
    }
  })
})

describe('поздний ответ сохранения', () => {
  it.each([201, 500, 409])('ответ %i относится к прежней паре после смены версии', async (status) => {
    const pending = deferred<Response>()
    const { user, calls } = await setupSave([
      saveRoute(() => pending.promise),
      { method: 'GET', path: linksPath, handler: () => jsonResponse([]) },
    ])
    await user.click(saveButton())
    await screen.findByRole('button', { name: 'Сохраняем связь…' })

    // Обработчики App блокируют новый поиск во время POST. Имитируем более новую
    // версию на границе reducer, оставляя сетевой ответ и отображение реальными.
    const reduce = workflow.workflowReducer
    const spy = vi.spyOn(workflow, 'workflowReducer').mockImplementation((state, action) => {
      if (action.type === 'link-saved' || action.type === 'link-save-failed') {
        const next = reduce(state, { type: 'change-site-id', value: siteClientD.id })
        return reduce(next, action)
      }
      return reduce(state, action)
    })
    try {
      const saved = status === 201
      pending.resolve(saved ? success() : jsonResponse({ code: status === 409 ? 'assessment_expired' : 'internal_error' }, status))
      await waitFor(() => expect(siteInput()).toHaveValue(siteClientD.id))
      expect(screen.queryByText(/Связь сохранена/)).not.toBeInTheDocument()
      expect(assessmentBodies(calls)).toEqual([originalPair])
      if (saved) {
        const table = within(await screen.findByRole('table'))
        expect(table.getByText(crmClientA.id)).toBeVisible()
        expect(table.getByText(siteClientB.id)).toBeVisible()
        expect(table.getAllByRole('row')).toHaveLength(2)
        expect(screen.queryByText(previousFailure)).not.toBeInTheDocument()
      } else {
        const alert = (await screen.findByText(previousFailure)).closest('[role="alert"]') as HTMLElement
        expect(alert).toHaveTextContent('Карточка ребёнка № 1352 в Bitrix и запись на сайте № 3586')
        await user.click(within(alert).getByRole('button', { name: 'Скрыть сообщение' }))
        expect(screen.queryByText(previousFailure)).not.toBeInTheDocument()
        expect(siteInput()).toHaveFocus()
        expect(siteInput()).toHaveValue(siteClientD.id)
      }
    } finally {
      spy.mockRestore()
    }
  })

  it('показывает прежний отказ отдельно, пока другая пара проверяется и сохраняется', async () => {
    const pending = deferred<Response>()
    let attempts = 0
    const { user } = await setupSave([saveRoute(() => ++attempts === 1 ? pending.promise : jsonResponse({
      ...savedLink, crm_id: crmClientC.id,
    }, 201))])
    await user.click(saveButton())
    await screen.findByRole('button', { name: 'Сохраняем связь…' })
    const reduce = workflow.workflowReducer
    const spy = vi.spyOn(workflow, 'workflowReducer').mockImplementation((state, action) => {
      if (action.type === 'link-save-failed') {
        return reduce(reduce(state, { type: 'start-changing-crm' }), action)
      }
      return reduce(state, action)
    })
    try {
      pending.resolve(failedAssessment())
      expect(await screen.findByText(previousFailure)).toBeVisible()
      await user.click(await screen.findByRole('button', { name: /выбрать: Королёв/ }))
      await screen.findByRole('heading', { name: readyHeading })
      await user.click(saveButton())
      expect(await screen.findByText(/Готово.*№ 1354/)).toBeVisible()
      expect(screen.getByText(previousFailure)).toBeVisible()
    } finally {
      spy.mockRestore()
    }
  })

  it('объединяет поздние отказы одной пары и убирает сообщение после её сохранения', async () => {
    let attempts = 0
    const { user } = await setupSave([saveRoute(() => ++attempts < 3 ? failedAssessment() : success())])
    const reduce = workflow.workflowReducer
    const spy = vi.spyOn(workflow, 'workflowReducer').mockImplementation((state, action) => {
      if (action.type === 'link-save-failed') {
        return reduce(reduce(state, { type: 'start-changing-crm' }), action)
      }
      return reduce(state, action)
    })
    try {
      await user.click(saveButton())
      expect(await screen.findByText(previousFailure)).toBeVisible()
      await selectFirstCandidate(user)
      await screen.findByRole('heading', { name: readyHeading })
      await user.click(saveButton())
      await screen.findByRole('region', { name: 'Найденные дети' })
      expect(screen.getAllByText(previousFailure)).toHaveLength(1)
      await selectFirstCandidate(user)
      await screen.findByRole('heading', { name: readyHeading })
      await user.click(saveButton())
      await expectStartAfterSave()
      expect(screen.queryByText(previousFailure)).not.toBeInTheDocument()
    } finally {
      spy.mockRestore()
    }
  })
})


describe('выбор и сохранение после сбоя автопоиска', () => {
  async function selectManualPair(handler: Route['handler']) {
    const { calls } = installFetchMock(baseRoutes([failedAutomaticSearch, assessmentRoute(handler)]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user)
    await user.click(await screen.findByText('Поиск вручную', { selector: 'summary' }))
    const query = await screen.findByRole('searchbox')
    await user.type(query, '1352{Enter}')
    await selectFirstCandidate(user)
    return { user, calls }
  }

  it.each([
    [readyHeading, () => readyAssessment({ site_client: siteSnapshot }), false],
    [confirmationHeading, () => confirmationAssessment({ site_client: siteSnapshot }), true],
  ] as const)('явно сохраняет пару после оценки «%s»', async (heading, handler, needsConfirmation) => {
    const { user, calls } = await selectManualPair(handler)
    expect(await screen.findByRole('heading', { name: heading })).toBeVisible()
    expect(screen.getByText(siteSnapshot.full_name)).toBeVisible()
    expect(review().getByRole('link', { name: /Карточка в Bitrix/ })).toHaveAttribute('href', crmClientA.bitrix_url)
    expect(assessmentBodies(calls)).toEqual([originalPair])
    expect(saveBodies(calls)).toEqual([])
    if (needsConfirmation) {
      expect(saveButton()).toBeDisabled()
      await user.click(checkbox())
    }
    expect(saveButton()).toBeEnabled()
    await user.click(saveButton())
    await expectStartAfterSave()
    expect(saveBodies(calls)).toEqual([{
      ...originalPair, assessment_token: 'assessment-token', ...(needsConfirmation && { confirmed: true }),
    }])
  })

  it.each([
    [() => blockedAssessment(), 'Связь сохранить нельзя'],
    [failedAssessment, 'Не удалось проверить пару. Попробуйте ещё раз.'],
  ] as const)('не сохраняет пару при состоянии «%s»', async (handler, message) => {
    const { calls } = await selectManualPair(handler)
    expect(await screen.findByText(message)).toBeVisible()
    expect(screen.getByText(siteClientB.full_name)).toBeVisible()
    const save = screen.queryByRole('button', { name: saveName })
    if (save) expect(save).toBeDisabled()
    expect(assessmentBodies(calls)).toEqual([originalPair])
    expect(saveBodies(calls)).toEqual([])
  })

  it('при истечении токена заново оценивает ту же пару и сохраняет только со свежим токеном', async () => {
    const next = deferred<Response>()
    let attempts = 0
    const { user, calls } = await selectManualPair(() => ++attempts === 1
      ? readyAssessment({ token: 'old-token', expires_at: new Date(Date.now() + 650).toISOString() })
      : next.promise)
    expect(await screen.findByRole('heading', { name: readyHeading })).toBeVisible()
    expect(await screen.findByText(expiredNotice, {}, { timeout: 2500 })).toBeVisible()
    expect(screen.queryByRole('button', { name: saveName })).not.toBeInTheDocument()
    expect(screen.getByText(siteClientB.full_name)).toBeVisible()
    expect(saveBodies(calls)).toEqual([])
    next.resolve(readyAssessment({ token: 'fresh-token' }))
    await screen.findByRole('heading', { name: readyHeading })
    await user.click(saveButton())
    await expectStartAfterSave()
    expect(assessmentBodies(calls)).toEqual([originalPair, originalPair])
    expect(saveBodies(calls)).toEqual([{ ...originalPair, assessment_token: 'fresh-token' }])
  })

  it('при смене SITE сбрасывает выбранную пару и подтверждение', async () => {
    const { user, calls } = await selectManualPair(() => confirmationAssessment())
    await screen.findByRole('heading', { name: confirmationHeading })
    await user.click(checkbox())
    await user.type(reason(), 'Сверено')
    expect(saveButton()).toBeEnabled()
    await lookupSiteRecord(user, siteClientD.id)
    expect(await screen.findByText(siteClientD.full_name)).toBeVisible()
    expect(screen.queryByText(crmClientA.full_name)).not.toBeInTheDocument()
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: saveName })).not.toBeInTheDocument()
    expect(assessmentBodies(calls)).toEqual([originalPair])
    expect(saveBodies(calls)).toEqual([])
  })

  it.each([
    { candidates: null },
    { search_status: 'unknown' },
    { search_status: 'completed', search_reason: 'page_budget_exceeded' },
    { search_status: 'completed', search_reason: 'read_failed' },
    { search_status: 'not_performed', search_reason: 'read_failed' },
    { search_status: 'partial', search_reason: 'unknown' },
    { search_status: 'partial' },
  ])('сохраняет SITE и отбрасывает непригодную автовыдачу %j', async (fields) => {
    installFetchMock(baseRoutes([{
      method: 'GET', path: siteCandidatesPath(siteClientB.id),
      handler: () => jsonResponse({ site_client: siteClientB, candidates: [crmClientA], search_status: 'completed', ...fields }),
    }]))
    renderApp()
    await lookupSiteRecord(userEvent.setup())
    expect(await screen.findByText(automaticSearchError)).toBeVisible()
    expect(screen.getByText(siteClientB.full_name)).toBeVisible()
    expect(screen.getByText('Поиск вручную', { selector: 'summary' })).toBeVisible()
    expect(screen.queryByRole('region', { name: 'Найденные дети' })).not.toBeInTheDocument()
  })
})
