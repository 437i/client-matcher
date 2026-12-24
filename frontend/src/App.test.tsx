import { act, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import {
  assessmentPath, automaticSearchError, baseRoutes, caseDetail, confirmationAssessment, failedAutomaticSearch, crmClientA, crmClientC, deferred, installFetchMock, jsonResponse, lookupSiteRecord,
  manualSearchPath, manualSearchResponse, matchingCase, renderApp, savedLinkA, selectFirstCandidate,
  siteCandidatesPath, siteCandidatesResponse, siteClientB, siteClientD,
} from '@/test/utils'

const path = siteCandidatesPath('3586')
const input = () => screen.getByRole('textbox', { name: 'Номер записи на сайте' })
const submit = () => screen.getByRole('button', { name: 'загрузить запись' })
const candidateError = 'Не удалось получить кандидатов. Попробуйте ещё раз.'
const birthdayMatches = 'Дата рождения совпадает'
const birthdayDiffers = 'Дата рождения не совпадает'
const truncatedResultsMessage = /^Показаны первые 50 совпадений\./
const fullCandidateList = [crmClientA, crmClientC, ...Array.from({ length: 48 }, (_, index) => ({
  ...crmClientA,
  id: String(2000 + index),
  bitrix_url: '',
}))]

describe('SITE-first', () => {
  it('начинается с пустого поля и не запускает автопоиск до отправки', async () => {
    const { calls } = installFetchMock(baseRoutes())
    renderApp()
    expect(input()).toHaveValue('')
    expect(submit()).toBeEnabled()
    expect(screen.queryByText('База сайта')).not.toBeInTheDocument()
    expect(screen.queryByText(/Найдено кандидатов/)).not.toBeInTheDocument()
    expect(await screen.findByRole('link', { name: 'Скачать CSV' })).toHaveAttribute('href', '/api/v1/links/export.csv')
    expect(calls.every(call => call.pathname === '/api/v1/links' || call.pathname === '/api/v1/matching-cases')).toBe(true)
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
    expect(calls.every(call => call.pathname === '/api/v1/links' || call.pathname === '/api/v1/matching-cases')).toBe(true)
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
    expect(within(screen.getByText('База сайта').closest('[data-slot="card"]') as HTMLElement)
      .getByText('15.04.1982')).toBeVisible()
    expect(screen.getByText('База сайта')).toBeVisible()
    expect(screen.getByText('Найдено кандидатов: 2').closest('[role="status"]')).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Сохранить связь' })).not.toBeInTheDocument()
    expect(calls.filter(call => call.pathname !== '/api/v1/links' && call.pathname !== '/api/v1/matching-cases').map(call => call.pathname)).toEqual([path])
  })

  it('сохраняет полное имя из трёх слов при проверке и ручном подтверждении пары', async () => {
    const site = { ...siteClientB, full_name: 'Иван  Петрович Иванов' }
    const { calls } = installFetchMock(baseRoutes([
      { method: 'GET', path, handler: () => siteCandidatesResponse({ site_client: site }) },
      { method: 'POST', path: assessmentPath, handler: () => confirmationAssessment({
        site_client: site,
        checks: [
          { field: 'full_name', code: 'unstructured_site_name' },
          { field: 'birthday', code: 'exact' },
        ],
        crm_name_conflicts: [],
      }) },
    ]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user)
    expect(await screen.findByText(site.full_name, { normalizer: (text) => text })).toBeVisible()
    await selectFirstCandidate(user)
    await screen.findByRole('heading', { name: 'Требуется подтверждение' })

    expect(screen.getByText(site.full_name, { normalizer: (text) => text })).toBeVisible()
    const review = within(screen.getByRole('region', { name: 'Проверка выбранной пары' }))
    expect(review.getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'дата рождения — совпадает.',
      'полное имя — на сайте записано в необычном виде. Сверьте обе записи целиком перед сохранением.',
    ])
    const save = review.getByRole('button', { name: 'Сохранить связь' })
    expect(save).toBeDisabled()
    expect(review.getByRole('textbox')).toHaveValue('')
    const checkbox = review.getByRole('checkbox')
    expect(checkbox).not.toBeChecked()
    await user.click(checkbox)
    expect(save).toBeEnabled()
    await user.click(save)
    expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links')).toEqual([
      expect.objectContaining({ body: {
        crm_id: crmClientA.id, site_id: site.id, assessment_token: 'assessment-token', confirmed: true,
      } }),
    ])
  })

  it('различает похожих кандидатов и восстанавливает выдачу без повторного запроса', async () => {
    const similar = { ...crmClientA, id: '1359', bitrix_url: '' }
    const { calls } = installFetchMock(baseRoutes([{ method: 'GET', path, handler: () =>
      siteCandidatesResponse({ candidates: [similar, crmClientA] }) }]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user)

    const list = await screen.findByRole('region', { name: 'Найденные дети' })
    expect(screen.getByRole('heading', { name: 'Кандидаты из Bitrix' })).toBeVisible()
    expect(screen.queryByRole('heading', { name: 'Bitrix (CRM)' })).not.toBeInTheDocument()
    const candidates = within(list).getAllByRole('listitem')
    const first = within(candidates[0]!)
    const second = within(candidates[1]!)
    expect(first.getByText('1359')).toBeVisible()
    expect(second.getByText('1352')).toBeVisible()
    expect(first.queryByRole('link')).not.toBeInTheDocument()
    const bitrixLink = second.getByRole('link', { name: 'Карточка в Bitrix № 1352 (новая вкладка)' })
    expect(bitrixLink).toHaveAttribute('href', crmClientA.bitrix_url)
    expect(bitrixLink).toHaveAttribute('target', '_blank')
    expect(bitrixLink).toHaveAttribute('rel', 'noopener noreferrer')

    await user.click(second.getByRole('button', { name: 'выбрать: Иванов Иван Бек кызы, 15.04.1982, № 1352' }))
    expect(screen.getByRole('heading', { name: 'Bitrix (CRM)' })).toBeVisible()
    expect(screen.getByText('1352')).toBeVisible()
    expect(screen.queryByText('1359')).not.toBeInTheDocument()
    expect(list).not.toBeInTheDocument()
    expect(screen.getByText(crmClientA.full_name)).toHaveFocus()

    await screen.findByRole('heading', { name: 'Связь можно сохранить' })
    await user.click(screen.getByRole('button', { name: 'Изменить выбор' }))
    const restored = screen.getByRole('region', { name: 'Найденные дети' })
    const [restoredFirst, restoredSecond] = within(restored).getAllByRole('listitem')
    expect(within(restoredFirst!).getByText('1359')).toBeVisible()
    expect(within(restoredSecond!).getByText('1352')).toBeVisible()
    expect(restored).toHaveFocus()
    expect(calls.filter(call => call.pathname === path)).toHaveLength(1)
    expect(calls.filter(call => call.pathname === '/api/v1/link-assessments')).toEqual([
      expect.objectContaining({ method: 'POST', body: { crm_id: '1352', site_id: '3586' } }),
    ])
    expect(calls.filter(call => call.method === 'POST' && call.pathname === '/api/v1/links')).toEqual([])
  })

  it('показывает кандидата без номера и не даёт его выбрать', async () => {
    installFetchMock(baseRoutes([{ method: 'GET', path, handler: () => siteCandidatesResponse({
      candidates: [{ birthday: null, bitrix_url: 'http://example.test/card' }],
    }) }]))
    renderApp()
    await lookupSiteRecord(userEvent.setup())

    const list = within(await screen.findByRole('region', { name: 'Найденные дети' }))
    expect(list.getByRole('heading', { name: 'Имя не указано' })).toBeVisible()
    expect(list.getByRole('button', { name: /^выбрать:/ })).toBeDisabled()
    expect(list.getByText('У этого ребёнка нет номера, сохранить связь с ним нельзя.')).toBeVisible()
    expect(list.queryByRole('link')).not.toBeInTheDocument()
  })

  it('сбрасывает выбранного кандидата при смене номера SITE', async () => {
    installFetchMock(baseRoutes())
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user)
    await user.click(await screen.findByRole('button', { name: /выбрать: Иванов/ }))
    expect(screen.getByRole('heading', { name: 'Bitrix (CRM)' })).toBeVisible()

    await lookupSiteRecord(user, '3587')
    expect(await screen.findByText('Подходящие карточки не найдены.')).toBeVisible()
    expect(screen.getByText('Маша Иванова')).toBeVisible()
    expect(screen.queryByRole('heading', { name: 'Bitrix (CRM)' })).not.toBeInTheDocument()
  })

  it('показывает обе метки даты в строках автоматической выдачи', async () => {
    const { calls } = installFetchMock(baseRoutes())
    renderApp()
    await lookupSiteRecord(userEvent.setup())

    const list = within(await screen.findByRole('region', { name: 'Найденные дети' }))
    const [matching, different] = list.getAllByRole('listitem')
    expect(matching).toHaveTextContent(birthdayMatches)
    expect(different).toHaveTextContent(birthdayDiffers)
    expect(screen.queryByRole('heading', { name: 'Bitrix (CRM)' })).not.toBeInTheDocument()
    expect(calls.some(({ method }) => method === 'POST')).toBe(false)
  })

  it.each([
    [undefined, crmClientA.birthday],
    ['1900-02-29', '1900-02-29'],
    [siteClientB.birthday, undefined],
    [siteClientB.birthday, '1982-04-31'],
    [siteClientB.birthday, '1982-4-15'],
    [siteClientB.birthday, '1982-04-15\n'],
    ['0000-01-01', '0000-01-01'],
  ])('не показывает меток при датах SITE %j и CRM %j', async (siteBirthday, crmBirthday) => {
    installFetchMock(baseRoutes([{ method: 'GET', path, handler: () => siteCandidatesResponse({
      site_client: { ...siteClientB, ...(siteBirthday === undefined ? { birthday: null } : { birthday: siteBirthday }) },
      candidates: [{ ...crmClientA, ...(crmBirthday === undefined ? { birthday: null } : { birthday: crmBirthday }) }],
    }) }]))
    renderApp()
    await lookupSiteRecord(userEvent.setup())

    const list = within(await screen.findByRole('region', { name: 'Найденные дети' }))
    expect(list.getByRole('button', { name: /^выбрать:/ })).toBeEnabled()
    expect(list.queryByText(birthdayMatches)).not.toBeInTheDocument()
    expect(list.queryByText(birthdayDiffers)).not.toBeInTheDocument()
  })

  it('показывает метки в ручном поиске и сохраняет порядок CRM', async () => {
    installFetchMock(baseRoutes([{ method: 'POST', path: manualSearchPath, handler: () =>
      manualSearchResponse([crmClientC, crmClientA]) }]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user)
    await user.click(await screen.findByText('Поиск вручную', { selector: 'summary' }))
    await user.type(await screen.findByRole('searchbox', { name: 'ФИО, номер карточки Bitrix или ссылка на неё' }), 'Иванов{Enter}')

    const list = within(await screen.findByRole('region', { name: 'Найденные дети' }))
    expect(list.getAllByRole('heading', { level: 3 }).map((heading) => heading.textContent)).toEqual([
      crmClientC.full_name, crmClientA.full_name,
    ])
    const [different, matching] = list.getAllByRole('listitem')
    expect(different).toHaveTextContent(birthdayDiffers)
    expect(matching).toHaveTextContent(birthdayMatches)
  })

  it('объясняет выдачу из 50 автоматических кандидатов в области статуса', async () => {
    installFetchMock(baseRoutes([{ method: 'GET', path, handler: () =>
      siteCandidatesResponse({ candidates: fullCandidateList }) }]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user)

    const results = within(await screen.findByRole('region', { name: 'Кандидаты из Bitrix' }))
    const status = within(results.getByRole('status'))
    expect(status.getByText('Найдено кандидатов: 50')).toBeVisible()
    expect(status.getByText('Показаны первые 50 совпадений. Если нужного ребёнка нет, найдите его вручную по номеру карточки или ссылке ниже.')).toBeVisible()
    expect(results.getByText(birthdayDiffers)).toBeVisible()

    await selectFirstCandidate(user)
    expect(screen.getByRole('heading', { name: 'Bitrix (CRM)' })).toBeVisible()
    expect(screen.queryByText(truncatedResultsMessage)).not.toBeInTheDocument()
  })

  it('не показывает подсказку о первых 50 при 49 автоматических кандидатах', async () => {
    installFetchMock(baseRoutes([{ method: 'GET', path, handler: () =>
      siteCandidatesResponse({ candidates: fullCandidateList.slice(0, 49) }) }]))
    renderApp()
    await lookupSiteRecord(userEvent.setup())

    expect(await screen.findByText('Найдено кандидатов: 49')).toBeVisible()
    expect(screen.queryByText(truncatedResultsMessage)).not.toBeInTheDocument()
  })

  it('объясняет выдачу из 50 кандидатов после ручного поиска', async () => {
    installFetchMock(baseRoutes([{ method: 'POST', path: manualSearchPath, handler: () =>
      manualSearchResponse(fullCandidateList) }]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user)
    await user.click(await screen.findByText('Поиск вручную', { selector: 'summary' }))
    await user.type(await screen.findByRole('searchbox', { name: 'ФИО, номер карточки Bitrix или ссылка на неё' }), 'Иванов{Enter}')

    expect(await screen.findByText('Найдено кандидатов: 50')).toBeVisible()
    const results = within(screen.getByRole('region', { name: 'Кандидаты из Bitrix' }))
    expect(within(results.getByRole('status')).getByText('Показаны первые 50 совпадений. Если нужного ребёнка нет, уточните фамилию или имя.')).toBeVisible()
  })

  it('показывает пустую выдачу без подсказки о первых 50', async () => {
    installFetchMock(baseRoutes())
    renderApp()
    await lookupSiteRecord(userEvent.setup(), '3587')
    expect(await screen.findByText('Подходящие карточки не найдены.')).toBeVisible()
    expect(screen.getByText('Проверьте номер записи и попробуйте ещё раз.')).toBeVisible()
    expect(screen.getByText('Найдено кандидатов: 0')).toBeVisible()
    expect(screen.queryByText(truncatedResultsMessage)).not.toBeInTheDocument()
    expect(screen.getByText('Маша Иванова')).toBeVisible()
  })

  it.each(['page_budget_exceeded', 'read_failed'] as const)('объявляет неполную выдачу (%s) и сохраняет предупреждение после выбора', async (reason) => {
    const { calls } = installFetchMock(baseRoutes([{ method: 'GET', path, handler: () => siteCandidatesResponse({
      candidates: fullCandidateList, search_status: 'partial', search_reason: reason,
    }) }]))
    const user = userEvent.setup()
    const warning = 'Проверены не все карточки Bitrix. Если нужной карточки нет в списке, найдите её вручную по номеру карточки или ссылке на неё.'
    const selectedCard = () => screen.queryByRole('heading', { name: 'Bitrix (CRM)' })
    renderApp()
    await lookupSiteRecord(user)

    expect((await screen.findByText(warning)).closest('[role="status"]')).toBeVisible()
    expect(screen.getByText(birthdayDiffers)).toBeVisible()
    expect(screen.getByText('Найдено кандидатов: 50')).toBeVisible()
    expect(screen.queryByText(truncatedResultsMessage)).not.toBeInTheDocument()
    const first = screen.getByRole('button', { name: new RegExp('^выбрать: ' + crmClientA.full_name + '.*№ ' + crmClientA.id + '$') })
    const second = screen.getByRole('button', { name: new RegExp('^выбрать: ' + crmClientC.full_name) })
    expect(first).toBeEnabled()
    expect(second).toBeEnabled()
    expect(selectedCard()).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Сохранить связь' })).not.toBeInTheDocument()
    expect(calls.filter(({ method, pathname }) =>
      method === 'POST' && [assessmentPath, '/api/v1/links'].includes(pathname),
    )).toHaveLength(0)

    await user.click(second)
    expect(selectedCard()).toBeVisible()
    expect(screen.getByText(warning).closest('[role="status"]')).toBeVisible()
  })

  it.each(['page_budget_exceeded', 'read_failed'] as const)('объясняет остановку поиска при пустой неполной выдаче (%s)', async (reason) => {
    installFetchMock(baseRoutes([{ method: 'GET', path, handler: () => siteCandidatesResponse({
      candidates: [], search_status: 'partial', search_reason: reason,
    }) }]))
    renderApp()
    await lookupSiteRecord(userEvent.setup())

    expect(await screen.findByText('Проверка остановлена: в просмотренной части совпадений нет. Найдите карточку вручную по номеру или ссылке.')).toBeVisible()
    expect(screen.queryByText('Подходящие карточки не найдены.')).not.toBeInTheDocument()
    expect(screen.queryByText('Найдено кандидатов: 0')).not.toBeInTheDocument()
  })

  it('объясняет пропуск автопоиска из-за слишком короткого имени', async () => {
    installFetchMock(baseRoutes([{ method: 'GET', path, handler: () => siteCandidatesResponse({
      site_client: { ...siteClientB, full_name: 'И' }, candidates: [],
      search_status: 'not_performed', search_reason: 'query_too_short',
    }) }]))
    renderApp()
    await lookupSiteRecord(userEvent.setup())

    expect(await screen.findByText('Имя в записи сайта слишком короткое для поиска. Найдите карточку вручную по номеру или ссылке.')).toBeVisible()
    expect(screen.queryByText('По имени этой записи нельзя найти кандидатов автоматически.')).not.toBeInTheDocument()
  })

  it('показывает пропущенный автопоиск и сохраняет имя записи SITE', async () => {
    installFetchMock(baseRoutes([{ method: 'GET', path, handler: () => siteCandidatesResponse({
      site_client: { ...siteClientB, full_name: 'Иванов', birthday: null }, candidates: [],
      search_status: 'not_performed', search_reason: 'no_searchable_name',
    }) }]))
    renderApp()
    await lookupSiteRecord(userEvent.setup())
    expect(await screen.findByText('По имени этой записи нельзя найти кандидатов автоматически.')).toBeVisible()
    expect(screen.getByText('Иванов')).toBeVisible()
    expect(screen.queryByRole('region', { name: 'Найденные дети' })).not.toBeInTheDocument()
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
    expect(await screen.findByText(automaticSearchError)).toHaveAttribute('role', 'alert')
    expect(screen.queryByText('Нажмите «загрузить запись», чтобы повторить.')).not.toBeInTheDocument()
    expect(screen.getByText('Поиск вручную', { selector: 'summary' })).toBeVisible()
    expect(screen.getByText('Ваня Иванов')).toBeVisible()
    expect(input()).toHaveValue('3586')
    await user.click(submit())
    expect(await screen.findByText('Найдено кандидатов: 2')).toBeVisible()
  })

  it('сохраняет ручной путь при повторном сбое автопоиска с тем же номером', async () => {
    const { calls } = installFetchMock(baseRoutes([failedAutomaticSearch]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user)
    expect(await screen.findByText(automaticSearchError)).toBeVisible()
    await user.click(submit())
    expect(await screen.findByText(automaticSearchError)).toBeVisible()
    expect(screen.getByText(siteClientB.full_name)).toBeVisible()
    expect(screen.getByText('Поиск вручную', { selector: 'summary' })).toBeVisible()
    expect(calls.filter(({ pathname }) => pathname === path)).toHaveLength(2)
  })

  it.each([
    ['недоступен', () => Promise.reject(new TypeError('offline'))],
    ['404', () => jsonResponse({ code: 'site_client_not_found' }, 404)],
    ['чужой ID', () => jsonResponse(siteClientD)],
    ['ID неправильного типа', () => jsonResponse({ ...siteClientB, id: 3586 })],
    ['invalid_id', () => jsonResponse({ code: 'invalid_id' }, 400)],
  ] as const)('предлагает повторить загрузку, если отдельный GET SITE вернул %s', async (_, handler) => {
    const { calls } = installFetchMock(baseRoutes([failedAutomaticSearch, {
      method: 'GET', path: '/api/v1/site-clients/3586', handler,
    }]))
    renderApp()
    await lookupSiteRecord(userEvent.setup())
    expect(await screen.findByText(candidateError)).toHaveAttribute('role', 'alert')
    expect(screen.getByText('Нажмите «загрузить запись», чтобы повторить.')).toBeVisible()
    expect(input()).toHaveValue('3586')
    expect(screen.queryByText(automaticSearchError)).not.toBeInTheDocument()
    expect(screen.queryByText('Поиск вручную')).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'База сайта' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Сохранить связь' })).not.toBeInTheDocument()
    expect(calls.filter(({ method }) => method === 'POST')).toEqual([])
  })

  it('закрывает ручной путь при invalid_source_client_data без отдельной карточки SITE', async () => {
    const { calls } = installFetchMock(baseRoutes([{
      method: 'GET', path, handler: () => jsonResponse({ code: 'invalid_source_client_data' }, 502),
    }, {
      method: 'GET', path: '/api/v1/site-clients/3586', handler: () => jsonResponse({ code: 'invalid_source_client_data' }, 502),
    }]))
    renderApp()
    await lookupSiteRecord(userEvent.setup())
    expect(await screen.findByText(candidateError)).toHaveAttribute('role', 'alert')
    expect(screen.getByText('Нажмите «загрузить запись», чтобы повторить.')).toBeVisible()
    expect(screen.queryByText(automaticSearchError)).not.toBeInTheDocument()
    expect(screen.queryByText('Поиск вручную')).not.toBeInTheDocument()
    expect(calls.filter(({ method }) => method === 'POST')).toEqual([])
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
    expect(await screen.findByText('Подходящие карточки не найдены.')).toBeVisible()
    await act(async () => {
      old.resolve(siteCandidatesResponse())
      await old.promise
    })
    expect(screen.queryByText('Найдено кандидатов: 2')).not.toBeInTheDocument()
    expect(screen.getByText('Подходящие карточки не найдены.')).toBeVisible()
    await user.clear(input())
    expect(screen.queryByText('База сайта')).not.toBeInTheDocument()
    expect(screen.queryByText('Подходящие карточки не найдены.')).not.toBeInTheDocument()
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
  it('показывает загрузку списка и запрещает скачивание до её завершения', async () => {
    const pending = deferred<Response>()
    installFetchMock(baseRoutes([
      { method: 'GET', path: '/api/v1/links', handler: () => pending.promise },
    ]))
    renderApp()
    expect(screen.getByText('Загружаем список связей…')).toBeVisible()
    expect(screen.getByRole('button', { name: 'Скачать CSV' })).toBeDisabled()
    expect(screen.queryByRole('table')).not.toBeInTheDocument()
    pending.resolve(jsonResponse([]))
    expect(await screen.findByRole('link', { name: 'Скачать CSV' })).toHaveAttribute('download')
    expect(screen.queryByText('Загружаем список связей…')).not.toBeInTheDocument()
  })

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
              savedLinkA,
            ]),
        },
      ]),
    )
    renderApp()

    const table = await screen.findByRole('table')
    expect(within(table).getByRole('columnheader', { name: 'ФИО в Bitrix' })).toBeInTheDocument()
    expect(within(table).getByRole('columnheader', { name: 'Дата рождения в Bitrix' })).toBeInTheDocument()
    expect(within(table).getByRole('columnheader', { name: 'Номер в Bitrix' })).toBeInTheDocument()
    expect(within(table).getByRole('columnheader', { name: 'Номер записи на сайте' })).toBeInTheDocument()
    expect(within(table).getByRole('columnheader', { name: 'Сохранено' })).toBeInTheDocument()
    expect(within(table).getByText('1352')).toBeInTheDocument()
    expect(within(table).getByText('3586')).toBeInTheDocument()
    expect(within(table).getByText('Иванова Мария Сергеевна')).toBeInTheDocument()
    expect(within(table).getByText('07.03.2015')).toBeInTheDocument()
  })

  it('показывает тире для пустых и неверных сведений CRM и не сдвигает календарную дату', async () => {
    installFetchMock(baseRoutes([{
      method: 'GET',
      path: '/api/v1/links',
      handler: () => jsonResponse([{
        ...savedLinkA,
        crm_title: '   ',
        crm_birthday: '2024-02-30',
      }, {
        ...savedLinkA,
        id: 'second',
        site_id: '3587',
        crm_title: '',
        crm_birthday: null,
      }]),
    }]))
    renderApp()
    const table = await screen.findByRole('table')
    expect(within(table).getAllByText('—')).toHaveLength(4)
    expect(within(table).queryByText('30.02.2024')).not.toBeInTheDocument()
  })

  it('скрывает вводную подсказку, когда в списке уже есть связи', async () => {
    installFetchMock(
      baseRoutes([
        {
          method: 'GET',
          path: '/api/v1/links',
          handler: () =>
            jsonResponse([
              savedLinkA,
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
              savedLinkA,
            ]),
        },
      ]),
    )
    renderApp()

    const region = await screen.findByRole('region', { name: 'Сохранённые связи' })
    expect(region).toHaveAttribute('tabindex', '0')
    expect(within(region).getByRole('table')).toBeInTheDocument()
  })

  it('скачивает файл обычной ссылкой без fetch', async () => {
    const { calls } = installFetchMock(baseRoutes())
    renderApp()

    const link = await screen.findByRole('link', { name: 'Скачать CSV' })
    expect(link).toHaveAttribute('href', '/api/v1/links/export.csv')
    expect(link).toHaveAttribute('download')
    expect(screen.getByText(/В файле будут номера, имена и даты рождения обеих записей/)).toHaveTextContent(
      'Если данных нет, ячейка останется пустой.',
    )
    await userEvent.setup().click(link)
    expect(calls.filter(call => call.pathname === '/api/v1/links/export.csv')).toEqual([])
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
      await screen.findByText('Не удалось загрузить список сохранённых связей. Попробуйте повторить загрузку.'),
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Повторить' })).toBeInTheDocument()
    expect(
      screen.getByText(
        'Сначала дождитесь, пока загрузится список связей, — без него файл выгрузить нельзя.',
      ),
    ).toBeInTheDocument()
  })

  it('сразу показывает связь из ответа 201 и сохраняет её после устаревшего GET', async () => {
    const oldGet = deferred<Response>()
    let getCalls = 0
    const { calls } = installFetchMock(baseRoutes([
      {
        method: 'GET',
        path: '/api/v1/links',
        handler: () => {
          getCalls += 1
          return getCalls === 1 ? oldGet.promise : jsonResponse([])
        },
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    await lookupSiteRecord(user)
    await selectFirstCandidate(user)
    await user.click(await screen.findByRole('button', { name: 'Сохранить связь' }))

    expect(await screen.findByText('Иванова Мария Сергеевна')).toBeVisible()
    expect(screen.getByText('07.03.2015')).toBeVisible()
    await act(async () => {
      oldGet.resolve(jsonResponse([]))
      await oldGet.promise
    })
    expect(await screen.findByText('Иванова Мария Сергеевна')).toBeVisible()
    expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links')).toHaveLength(1)
  })

  it.each([
    ['crm_source_unavailable', 'Не удалось получить сведения из Bitrix. Попробуйте повторить загрузку.', true],
    ['crm_source_invalid_response', 'Не удалось получить сведения из Bitrix. Попробуйте повторить загрузку.', true],
    ['invalid_source_client_data', 'В Bitrix или на сайте некорректные данные ребёнка. Сообщите об этом администратору.', false],
    ['timeout', 'Не удалось загрузить список сохранённых связей. Попробуйте повторить загрузку.', true],
    ['request_canceled', 'Не удалось загрузить список сохранённых связей. Попробуйте повторить загрузку.', true],
    ['internal_error', 'Не удалось загрузить список сохранённых связей. Попробуйте повторить загрузку.', true],
  ] as const)(
    'объясняет %s без ложного пустого списка', async (code, message, canRetry) => {
      const { calls } = installFetchMock(baseRoutes([{
        method: 'GET', path: '/api/v1/links',
        handler: () => jsonResponse({ code, message: 'private diagnostics' }, 503),
      }]))
      const { queryClient } = renderApp()
      expect(await screen.findByText(message)).toBeVisible()
      expect(queryClient.getQueryCache().find({ queryKey: ['links'] })?.options.retry).toBe(false)
      expect(screen.queryByText(/Здесь появятся сохранённые связи/)).not.toBeInTheDocument()
      expect(screen.queryByText(/Пока ни одной связи нет/)).not.toBeInTheDocument()
      const linkCalls = () => calls.filter((call) => call.pathname === '/api/v1/links')
      expect(linkCalls()).toHaveLength(1)
      const retryButton = screen.queryByRole('button', { name: 'Повторить' })
      if (canRetry) {
        expect(retryButton).toBeVisible()
        await userEvent.setup().click(retryButton!)
        expect(linkCalls()).toHaveLength(2)
      } else {
        expect(retryButton).not.toBeInTheDocument()
      }
      expect(calls.every((call) => call.method === 'GET' && ['/api/v1/links', '/api/v1/matching-cases'].includes(call.pathname))).toBe(true)
    },
  )

  it('обновляет сведения той же связи и не возвращает старые после сбоя', async () => {
    const refresh = deferred<Response>()
    let phase = 'empty'
    const { calls } = installFetchMock(baseRoutes([{
      method: 'GET', path: '/api/v1/links',
      handler: () => phase === 'empty' ? jsonResponse([]) : phase === 'refresh' ? refresh.promise
        : jsonResponse({ code: 'crm_source_unavailable' }, 503),
    }]))
    const { queryClient } = renderApp()
    await screen.findByText(/Пока ни одной связи нет/)
    const user = userEvent.setup()
    await lookupSiteRecord(user)
    await selectFirstCandidate(user)
    phase = 'refresh'
    await user.click(await screen.findByRole('button', { name: 'Сохранить связь' }))
    expect(await screen.findByText('Иванова Мария Сергеевна')).toBeVisible()
    expect(screen.getByText(/Готово. Связь сохранена/)).toBeVisible()
    await act(async () => {
      refresh.resolve(jsonResponse([{ ...savedLinkA, crm_title: 'Актуальное имя Bitrix', crm_birthday: '2016-02-29' }]))
      await refresh.promise
    })
    expect(await screen.findByText('Актуальное имя Bitrix')).toBeVisible()
    expect(screen.getByText('29.02.2016')).toBeVisible()
    expect(screen.queryByText('Иванова Мария Сергеевна')).not.toBeInTheDocument()
    phase = 'error'
    await act(async () => { await queryClient.invalidateQueries({ queryKey: ['links'] }) })
    expect(await screen.findByText(/Сохранённые связи остаются в списке/)).toBeVisible()
    expect(screen.getByText('Актуальное имя Bitrix')).toBeVisible()
    expect(screen.getByText('29.02.2016')).toBeVisible()
    expect(screen.getByText(/Готово. Связь сохранена/)).toBeVisible()
    expect(within(screen.getByRole('table')).getAllByRole('row')).toHaveLength(2)
    await user.click(screen.getByRole('button', { name: 'Повторить' }))
    expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links')).toHaveLength(1)
  })
})

describe('частичный ручной поиск', () => {
  const automaticWarning = /^Проверены не все карточки Bitrix./
  const manualWarning = 'Проверены не все карточки. Если нужной карточки нет в списке, уточните фамилию или имя либо найдите её по номеру или ссылке.'
  const emptyWarning = 'Проверены не все карточки. В просмотренной части совпадений нет. Уточните фамилию или имя либо найдите карточку по номеру или ссылке.'

  async function search(user: ReturnType<typeof userEvent.setup>) {
    await lookupSiteRecord(user)
    await user.click(await screen.findByText('Поиск вручную', { selector: 'summary' }))
    const input = screen.getByRole('searchbox')
    await user.type(input, 'Иванов{Enter}')
    return input
  }

  it.each(['completed', 'partial'] as const)('показывает только активное предупреждение при ручном %s и очистке', async (status) => {
    installFetchMock(baseRoutes([
      { method: 'GET', path, handler: () => siteCandidatesResponse({ search_status: 'partial', search_reason: 'page_budget_exceeded' }) },
      { method: 'POST', path: manualSearchPath, handler: () => manualSearchResponse([crmClientC], status) },
    ]))
    const user = userEvent.setup()
    renderApp()
    await search(user)
    expect(await screen.findByText('Найдено кандидатов: 1')).toBeVisible()
    expect(screen.queryByText(automaticWarning)).not.toBeInTheDocument()
    if (status === 'partial') expect(screen.getByText(manualWarning)).toBeVisible()
    else expect(screen.queryByText(manualWarning)).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Очистить поиск' }))
    expect(screen.getByText(automaticWarning)).toBeVisible()
    expect(screen.queryByText(manualWarning)).not.toBeInTheDocument()
    expect(screen.getByText('Найдено кандидатов: 2')).toBeVisible()
  })

  it.each(['page_budget_exceeded', 'read_failed'])('оставляет 50 карточек доступными (%s), сохраняет предупреждение и позволяет сохранить пару', async (reason) => {
    const { calls } = installFetchMock(baseRoutes([
      { method: 'POST', path: manualSearchPath, handler: () => jsonResponse({ candidates: fullCandidateList, search_status: 'partial', search_reason: reason }) },
    ]))
    const user = userEvent.setup()
    renderApp()
    await search(user)
    expect(await screen.findByText(manualWarning)).toBeVisible()
    expect(screen.getByText('Найдено кандидатов: 50')).toBeVisible()
    expect(screen.queryByText(truncatedResultsMessage)).not.toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: /^выбрать:/ })).toHaveLength(50)
    expect(calls.some(({ pathname }) => pathname === assessmentPath)).toBe(false)

    await selectFirstCandidate(user)
    expect(screen.getByText(manualWarning)).toBeVisible()
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
    await user.click(await screen.findByRole('button', { name: 'Сохранить связь' }))
    expect(await screen.findByText(/Готово. Связь сохранена/)).toBeVisible()
  })

  it.each(['page_budget_exceeded', 'read_failed'])('отличает пустую частичную выдачу (%s) от полного поиска без совпадений и ошибки', async (reason) => {
    installFetchMock(baseRoutes([
      { method: 'POST', path: manualSearchPath, handler: () => jsonResponse({ candidates: [], search_status: 'partial', search_reason: reason }) },
    ]))
    renderApp()
    const input = await search(userEvent.setup())
    expect(await screen.findByText(emptyWarning)).toBeVisible()
    expect(input).toHaveValue('Иванов')
    expect(screen.queryByText('Подходящие карточки не найдены.')).not.toBeInTheDocument()
    expect(screen.queryByText('Найдено кандидатов: 0')).not.toBeInTheDocument()
    const results = within(screen.getByRole('region', { name: 'Кандидаты из Bitrix' }))
    expect(results.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^выбрать:/ })).not.toBeInTheDocument()
  })
})

describe('результаты и дела на проверке', () => {
  it('открывает дело без сохранения и повторяет поиск только по явному действию', async () => {
    const item = matchingCase({
      site_id: '3586', state: 'needs_review', allowed_actions: ['retry_search'], revision: 3,
    })
    const { calls } = installFetchMock(baseRoutes([
      {
        method: 'GET',
        path: '/api/v1/matching-cases',
        handler: ({ url }) => {
          const scope = new URL(url, 'http://localhost').searchParams.get('scope')
          return jsonResponse({ items: scope === 'open' ? [item] : [] })
        },
      },
      { method: 'GET', path: '/api/v1/matching-cases/3586', handler: () => jsonResponse(caseDetail(item)) },
      { method: 'POST', path: '/api/v1/matching-cases/3586/retry-search', handler: () => jsonResponse({ ...item, revision: 4 }) },
    ]))
    const user = userEvent.setup()
    renderApp()
    const region = await screen.findByRole('region', { name: 'Требуют внимания' })
    expect(await within(region).findByText('Нужно выбрать карточку')).toBeVisible()

    await user.click(await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3586' }))
    expect(await screen.findByRole('heading', { name: 'Открытое дело: запись на сайте № 3586' })).toBeVisible()
    expect(input()).toHaveValue('3586')
    expect(calls.filter(({ method }) => method === 'POST')).toEqual([])

    await user.click(await screen.findByRole('button', { name: 'Повторить поиск: запись на сайте № 3586' }))
    expect(await screen.findByText('Поиск для записи на сайте № 3586 повторён. Список дел и открытое дело обновляются.')).toBeVisible()
    expect(calls.filter(({ method }) => method === 'POST')).toMatchObject([
      { method: 'POST', pathname: '/api/v1/matching-cases/3586/retry-search', body: { expected_revision: 3 } },
    ])
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === '/api/v1/links')).toEqual([])
  })
})
