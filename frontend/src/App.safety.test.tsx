import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import {
  baseRoutes,
  crmClientA,
  crmClientC,
  deferred,
  installFetchMock,
  jsonResponse,
  lookupSiteRecord,
  renderApp,
  searchForCrm,
  selectFirstCandidate,
  siteClientB,
  siteClientD,
  stepCard,
  waitForSiteRecord,
} from '@/test/utils'

/** Ждёт, пока поиск записи на сайте завершится. */
async function waitForLookupFinished() {
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Найти запись на сайте' })).toBeInTheDocument(),
  )
}

describe('актуальность поиска записи на сайте', () => {
  it('показывает подсказку для нечислового номера из ответа invalid_id', async () => {
    const user = userEvent.setup()
    const { calls } = installFetchMock(baseRoutes([{
      method: 'GET', path: '/api/v1/site-clients/abc',
      handler: () => jsonResponse({ code: 'invalid_id', message: 'Укажите оба ID' }, 400),
    }]))
    renderApp()
    await searchForCrm(user)
    await selectFirstCandidate(user)
    await lookupSiteRecord(user, 'abc')
    expect(await screen.findByText('Введите номер записи цифрами.')).toBeInTheDocument()
    expect(screen.queryByText(/Что-то пошло не так/)).not.toBeInTheDocument()
    expect(screen.getByLabelText('Номер записи на сайте')).toHaveValue('abc')
    expect(calls.filter((call) => call.pathname === '/api/v1/site-clients/abc')).toHaveLength(1)
    expect(screen.getByRole('button', { name: 'Сохранить связь' })).toBeDisabled()
  })

  it('изменение номера позволяет начать новый поиск, а поздний ответ прежнего игнорируется', async () => {
    const user = userEvent.setup()
    const gateA = deferred<void>()
    const gateB = deferred<void>()
    const { calls, fetchMock } = installFetchMock(
      baseRoutes([
        {
          method: 'GET',
          path: '/api/v1/site-clients/3586',
          handler: async () => {
            await gateA.promise
            return jsonResponse(siteClientB)
          },
        },
        {
          method: 'GET',
          path: '/api/v1/site-clients/3587',
          handler: async () => {
            await gateB.promise
            return jsonResponse(siteClientD)
          },
        },
      ]),
    )
    renderApp()

    await searchForCrm(user)
    await selectFirstCandidate(user)
    await lookupSiteRecord(user)

    // Номер меняется, пока первый поиск ещё выполняется.
    const input = screen.getByLabelText('Номер записи на сайте')
    await user.clear(input)
    await user.type(input, '3587')

    // Поиск нового номера доступен, хотя прежний ещё выполняется.
    const lookupButton = screen.getByRole('button', { name: 'Найти запись на сайте' })
    expect(lookupButton).toBeEnabled()
    await user.click(lookupButton)

    // Ответ второго поиска применяется.
    gateB.resolve()
    await waitForSiteRecord()
    const step = stepCard(/Найдите его запись на сайте/)
    expect(within(step).getByText('Маша')).toBeInTheDocument()
    await screen.findByText(/Проверка пройдена/)

    // Ответ первого поиска не меняет текущую пару.
    await act(async () => {
      gateA.resolve()
      await Promise.all(fetchMock.mock.results.map(({ value }) => value))
    })
    expect(within(step).getByText('Маша')).toBeInTheDocument()
    expect(within(step).queryByText('Ваня')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Сохранить связь' })).toBeEnabled()
    expect(calls.filter((call) => call.pathname === '/api/v1/link-assessments').map(({ body }) => body))
      .toEqual([{ crm_id: crmClientA.id, site_id: siteClientD.id }])
  })

  it.each([
    { status: 500, response: { code: 'internal_error' }, message: /Что-то пошло не так/ },
    { status: 404, response: { code: 'site_client_not_found' }, message: /Запись с таким номером не найдена/ },
    { status: 200, response: null, message: /Не удалось получить данные/ },
  ])('сохраняет CRM после ответа SITE $status и автоматически проверяет исправленную пару', async ({ status, response, message }) => {
    const user = userEvent.setup()
    const assessment = deferred<Response>()
    let assessments = 0
    const { calls } = installFetchMock(baseRoutes([
      { method: 'GET', path: '/api/v1/site-clients/9999', handler: () => jsonResponse(response, status) },
      { method: 'POST', path: '/api/v1/link-assessments', handler: () => ++assessments === 1
        ? confirmationAssessment() : assessment.promise },
    ]))
    renderApp()
    await preparePair(user)
    await user.click(await screen.findByRole('checkbox'))
    await user.type(screen.getByRole('textbox', { name: 'Причина подтверждения' }), 'Сверено')
    const save = screen.getByRole('button', { name: 'Сохранить связь' })
    expect(save).toBeEnabled()

    await lookupSiteRecord(user, '9999')
    expect(await screen.findByText(message)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Изменить выбор' })).toBeInTheDocument()
    expect(within(stepCard(/Найдите его запись на сайте/)).queryByText('База сайта')).not.toBeInTheDocument()
    expect(save).toBeDisabled()
    expect(assessments).toBe(1)

    await lookupSiteRecord(user, siteClientD.id)
    await waitFor(() => expect(assessments).toBe(2))
    expect(save).toBeDisabled()
    expect(calls.filter((call) => call.pathname === '/api/v1/link-assessments').map(({ body }) => body))
      .toEqual([siteClientB, siteClientD].map(({ id }) => ({ crm_id: crmClientA.id, site_id: id })))
    assessment.resolve(confirmationAssessment('new'))
    expect(await screen.findByRole('checkbox')).not.toBeChecked()
    expect(screen.getByRole('textbox', { name: 'Причина подтверждения' })).toHaveValue('')
    expect(save).toBeDisabled()
  })

  it('после возврата прежнего номера требует новый поиск и новую оценку', async () => {
    const user = userEvent.setup()
    const { calls } = installFetchMock(baseRoutes())
    renderApp()
    await preparePair(user)
    await screen.findByText(/Проверка пройдена/)
    const input = screen.getByLabelText('Номер записи на сайте')
    const save = screen.getByRole('button', { name: 'Сохранить связь' })
    const lookups = () => calls.filter((call) => call.pathname === '/api/v1/site-clients/3586')
    const assessments = () => calls.filter((call) => call.pathname === '/api/v1/link-assessments')

    await user.clear(input)
    await user.type(input, '3587')
    await user.clear(input)
    await user.type(input, '3586')
    expect(within(stepCard(/Найдите его запись на сайте/)).queryByText('База сайта')).not.toBeInTheDocument()
    expect(save).toBeDisabled()
    expect(lookups()).toHaveLength(1)
    expect(assessments()).toHaveLength(1)

    await user.click(screen.getByRole('button', { name: 'Найти запись на сайте' }))
    await screen.findByText(/Проверка пройдена/)
    expect(save).toBeEnabled()
    expect(lookups()).toHaveLength(2)
    expect(assessments()).toHaveLength(2)
  })
})

describe('запоздавшие ответы поиска записи на сайте', () => {
  it('ответ поиска SITE применяется по текущему номеру после смены клиента A → C → A', async () => {
    const user = userEvent.setup()
    const gate = deferred<void>()
    const { calls } = installFetchMock(
      baseRoutes([
        {
          method: 'GET',
          path: '/api/v1/site-clients/3586',
          handler: async () => {
            await gate.promise
            return jsonResponse(siteClientB)
          },
        },
      ]),
    )
    renderApp()

    await searchForCrm(user)
    await selectFirstCandidate(user)
    await lookupSiteRecord(user)

    // Пока идёт поиск, сотрудник меняет клиента на C, потом возвращается к A.
    await user.click(screen.getByRole('button', { name: 'Изменить выбор' }))
    let buttons = await screen.findAllByRole('button', { name: 'Выбрать этого клиента' })
    await user.click(buttons[1] as HTMLElement)
    await user.click(screen.getByRole('button', { name: 'Изменить выбор' }))
    buttons = await screen.findAllByRole('button', { name: 'Выбрать этого клиента' })
    await user.click(buttons[0] as HTMLElement)

    gate.resolve()
    await waitForSiteRecord()
    await screen.findByText(/Проверка пройдена/)
    expect(calls.filter((call) => call.pathname === '/api/v1/site-clients/3586')).toHaveLength(1)
    expect(calls.filter((call) => call.pathname === '/api/v1/link-assessments').map((call) => call.body)).toEqual([
      { crm_id: crmClientA.id, site_id: siteClientB.id },
    ])
  })

  it('ответ первого поиска не применяется после изменения номера записи', async () => {
    const user = userEvent.setup()
    const gate = deferred<void>()
    installFetchMock(
      baseRoutes([
        {
          method: 'GET',
          path: '/api/v1/site-clients/3586',
          handler: async () => {
            await gate.promise
            return jsonResponse(siteClientB)
          },
        },
      ]),
    )
    renderApp()

    await searchForCrm(user)
    await selectFirstCandidate(user)
    await lookupSiteRecord(user)

    const input = screen.getByLabelText('Номер записи на сайте')
    await user.clear(input)
    await user.type(input, '3587')

    gate.resolve()
    await waitForLookupFinished()

    const step = stepCard(/Найдите его запись на сайте/)
    expect(within(step).queryByText('База сайта')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Сохранить связь' })).toBeDisabled()
  })

  it('результат последнего запроса применяется', async () => {
    const user = userEvent.setup()
    const gate = deferred<void>()
    installFetchMock(
      baseRoutes([
        {
          method: 'GET',
          path: '/api/v1/site-clients/3587',
          handler: async () => {
            await gate.promise
            return jsonResponse({ id: '3587', short_name: 'Маша', last_name: 'Иванова' })
          },
        },
      ]),
    )
    renderApp()

    await searchForCrm(user)
    await selectFirstCandidate(user)
    await lookupSiteRecord(user, '3587')

    gate.resolve()
    await waitForLookupFinished()
    await waitForSiteRecord()

    const step = stepCard(/Найдите его запись на сайте/)
    expect(within(step).getByText('Маша')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Сохранить связь' })).toBeEnabled()
  })

  it('ошибка актуального поиска SITE остаётся видна после смены клиента', async () => {
    const user = userEvent.setup()
    const gate = deferred<void>()
    installFetchMock(
      baseRoutes([
        {
          method: 'GET',
          path: '/api/v1/site-clients/3586',
          handler: async () => {
            await gate.promise
            return jsonResponse({ code: 'site_client_not_found', message: 'x' }, 404)
          },
        },
      ]),
    )
    renderApp()

    await searchForCrm(user)
    await selectFirstCandidate(user)
    await lookupSiteRecord(user)

    // Пока идёт поиск, сотрудник меняет клиента основной базы.
    await user.click(screen.getByRole('button', { name: 'Изменить выбор' }))
    const buttons = await screen.findAllByRole('button', { name: 'Выбрать этого клиента' })
    await user.click(buttons[1] as HTMLElement)

    gate.resolve()
    await waitForLookupFinished()

    const step = stepCard(/Найдите его запись на сайте/)
    // Ошибка относится к SITE-записи и требует повторного поиска.
    expect(await within(step).findByText(/Запись с таким номером не найдена/)).toBeInTheDocument()
    expect(within(step).queryByText('База сайта')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Сохранить связь' })).toBeDisabled()
  })
})

describe('защита после сохранения связи', () => {
  const previousFailureTitle = 'Не удалось сохранить ранее отправленную пару'

  it.each([
    { status: 201, body: { crm_id: crmClientA.id, site_id: siteClientB.id } },
    { status: 500, body: { code: 'internal_error' } },
    { status: 409, body: { code: 'assessment_expired' } },
  ])('ответ сохранения $status после нового поиска относится к прежней паре', async ({ status, body }) => {
    const user = userEvent.setup()
    const pending = deferred<Response>()
    let saved = false
    const { calls } = installFetchMock(baseRoutes([
      { method: 'POST', path: '/api/v1/links', handler: () => pending.promise },
      { method: 'GET', path: '/api/v1/links', handler: () => jsonResponse(saved ? [{
        ...body, id: 'saved-link', created_at: '2026-11-12T16:50:46Z',
      }] : []) },
    ]))
    renderApp()

    await searchForCrm(user)
    await selectFirstCandidate(user)
    await lookupSiteRecord(user)
    await waitForSiteRecord()
    await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))
    await screen.findByRole('button', { name: 'Сохраняем связь…' })

    await user.click(screen.getByRole('button', { name: 'Найти клиента' }))
    const [candidate] = await screen.findAllByRole('button', { name: 'Выбрать этого клиента' })
    expect(candidate).toBeDisabled()

    saved = status === 201
    pending.resolve(jsonResponse(body, status))
    await waitFor(() => expect(candidate).toBeEnabled())
    if (status === 201) {
      expect(screen.queryByText(previousFailureTitle)).not.toBeInTheDocument()
      const links = within(await screen.findByRole('table'))
      expect(links.getByText(crmClientA.id)).toBeInTheDocument()
      expect(links.getByText(siteClientB.id)).toBeInTheDocument()
    } else {
      const alert = await screen.findByRole('alert')
      expect(alert).toHaveTextContent(previousFailureTitle)
      expect(alert).toHaveTextContent('Клиент основной базы № 1352 и запись на сайте № 3586.')
      expect(alert).toHaveTextContent('Проверьте список сохранённых связей ниже.')
      expect(alert).toHaveTextContent('Если этой пары там нет, повторите поиск и проверку пары перед сохранением.')
      expect(calls.filter((call) => call.pathname === '/api/v1/link-assessments')).toHaveLength(1)
    }
    await selectFirstCandidate(user)
    await user.click(screen.getByRole('button', { name: 'Найти запись на сайте' }))
    await waitForSiteRecord()

    const review = within(stepCard(/Проверьте данные и сохраните связь/))
    expect(review.queryByText(/Готово. Связь сохранена/)).not.toBeInTheDocument()
    expect(review.queryByRole('alert')).not.toBeInTheDocument()
    const save = review.getByRole('button', { name: 'Сохранить связь' })
    if (status === 201) {
      expect(save).toBeDisabled()
    } else {
      await waitFor(() => expect(save).toBeEnabled())
    }
    expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links')).toHaveLength(1)
  })

  it('показывает старый отказ отдельно, пока новая пара проходит проверку и сохраняется', async () => {
    const user = userEvent.setup()
    const previousSave = deferred<Response>()
    const newAssessment = deferred<Response>()
    const newPair = { crm_id: crmClientC.id, site_id: siteClientD.id }
    let saves = 0
    const { calls } = installFetchMock(baseRoutes([
      { method: 'POST', path: '/api/v1/link-assessments', handler: () => saves === 3
        ? newAssessment.promise : jsonResponse({ status: 'ready' }) },
      { method: 'POST', path: '/api/v1/links', handler: () => {
        saves++
        if (saves === 1) return previousSave.promise
        if (saves === 2) return jsonResponse({ code: 'site_already_linked' }, 409)
        if (saves === 3) return jsonResponse({ code: 'assessment_stale' }, 409)
        return jsonResponse(newPair, 201)
      } },
    ]))
    renderApp()
    await preparePair(user)
    await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))
    await searchForCrm(user, 'Королёв')
    const candidates = await screen.findAllByRole('button', { name: 'Выбрать этого клиента' })
    previousSave.resolve(jsonResponse({ code: 'internal_error' }, 500))
    const previousAlert = await screen.findByRole('alert')
    expect(previousAlert).toHaveTextContent('Клиент основной базы № 1352 и запись на сайте № 3586.')

    const candidate = candidates[1] as HTMLElement
    await waitFor(() => expect(candidate).toBeEnabled())
    await user.click(candidate)
    await lookupSiteRecord(user, siteClientD.id)
    await screen.findByText(/Проверка пройдена/)
    const review = within(stepCard(/Проверьте данные и сохраните связь/))
    const save = review.getByRole('button', { name: 'Сохранить связь' })
    await user.click(save)
    expect(await review.findByRole('alert')).toHaveTextContent('Эта запись на сайте уже связана с другим клиентом')
    expect(previousAlert).toBeInTheDocument()
    expect(screen.queryByText(/Готово. Связь сохранена/)).not.toBeInTheDocument()

    await user.click(save)
    await screen.findByText(/Нужна новая проверка пары/)
    expect(save).toBeDisabled()
    expect(previousAlert).toBeInTheDocument()
    expect(saves).toBe(3)
    newAssessment.resolve(jsonResponse({ status: 'ready' }))
    await waitFor(() => expect(save).toBeEnabled())
    await user.click(save)
    await review.findByText('Готово. Связь сохранена: клиент основной базы № 1354 и запись на сайте № 3587.')
    expect(previousAlert).toBeInTheDocument()
    expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links').map((call) => call.body))
      .toEqual([{ crm_id: crmClientA.id, site_id: siteClientB.id }, newPair, newPair, newPair])

    const dismiss = screen.getByRole('button', { name: 'Скрыть сообщение о паре № 1352 и № 3586' })
    dismiss.focus()
    await user.keyboard('{Enter}')
    expect(previousAlert).not.toBeInTheDocument()
    expect(screen.getByLabelText('Имя или фамилия клиента')).toHaveFocus()
    expect(review.getByText(/Готово. Связь сохранена/)).toBeInTheDocument()
  })

  it('повторный запоздавший отказ той же пары виден один раз, а последующий успех снимает уведомление', async () => {
    const user = userEvent.setup()
    const first = deferred<Response>()
    const second = deferred<Response>()
    const outcomes = [first.promise, second.promise, jsonResponse({ crm_id: crmClientA.id, site_id: siteClientB.id }, 201)]
    let saves = 0
    installFetchMock(baseRoutes([
      { method: 'POST', path: '/api/v1/links', handler: () => outcomes[saves++]! },
    ]))
    renderApp()
    await preparePair(user)
    for (const pending of [first, second]) {
      await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))
      await user.click(screen.getByRole('button', { name: 'Найти клиента' }))
      const [candidate] = await screen.findAllByRole('button', { name: 'Выбрать этого клиента' })
      expect(candidate).toBeDisabled()
      pending.resolve(jsonResponse({ code: 'internal_error' }, 500))
      await waitFor(() => expect(candidate).toBeEnabled())
      expect(screen.getAllByText(previousFailureTitle)).toHaveLength(1)
      expect(screen.queryByText(/Готово. Связь сохранена/)).not.toBeInTheDocument()
      await selectFirstCandidate(user)
      await screen.findByText(/Проверка пройдена/)
    }
    expect(saves).toBe(2)
    await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))
    await screen.findByText('Готово. Связь сохранена: клиент основной базы № 1352 и запись на сайте № 3586.')
    expect(screen.queryByText(previousFailureTitle)).not.toBeInTheDocument()
    expect(saves).toBe(3)
  })

  it('повторное сохранение той же пары не отправляет второй запрос', async () => {
    const user = userEvent.setup()
    const { calls } = installFetchMock(baseRoutes())
    renderApp()

    await searchForCrm(user)
    await selectFirstCandidate(user)
    await lookupSiteRecord(user)
    await waitForSiteRecord()

    await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))
    await screen.findByText(
      'Готово. Связь сохранена: клиент основной базы № 1352 и запись на сайте № 3586.',
    )

    expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links')).toHaveLength(1)

    // Повторное нажатие на заблокированную кнопку ничего не отправляет.
    const saveButton = screen.getByRole('button', { name: 'Сохранить связь' })
    expect(saveButton).toBeDisabled()
    await user.click(saveButton)

    expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links')).toHaveLength(1)
    expect(
      screen.getByText('Эта связь уже сохранена. Повторно сохранять её не нужно.'),
    ).toBeInTheDocument()

    await lookupSiteRecord(user, '3587')
    await screen.findByText(/Проверка пройдена/)
    await lookupSiteRecord(user, '3586')
    await screen.findByText('Эта связь уже сохранена. Повторно сохранять её не нужно.')
    expect(saveButton).toBeDisabled()
    expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links')).toHaveLength(1)
  })

  it('подтверждение называет именно сохранённую пару и исчезает при её изменении', async () => {
    const user = userEvent.setup()
    installFetchMock(baseRoutes())
    renderApp()

    await searchForCrm(user)
    await selectFirstCandidate(user)
    await lookupSiteRecord(user)
    await waitForSiteRecord()

    await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))
    const message = await screen.findByText(
      'Готово. Связь сохранена: клиент основной базы № 1352 и запись на сайте № 3586.',
    )
    expect(message).toBeInTheDocument()

    // Смена клиента убирает подтверждение: на экране уже другая пара.
    await user.click(screen.getByRole('button', { name: 'Изменить выбор' }))
    const buttons = await screen.findAllByRole('button', { name: 'Выбрать этого клиента' })
    await user.click(buttons[1] as HTMLElement)

    expect(
      screen.queryByText(
        'Готово. Связь сохранена: клиент основной базы № 1352 и запись на сайте № 3586.',
      ),
    ).not.toBeInTheDocument()
  })

  it('во время сохранения клиента и номер записи менять нельзя', async () => {
    const user = userEvent.setup()
    const gate = deferred<void>()
    const { calls } = installFetchMock(
      baseRoutes([
        {
          method: 'POST',
          path: '/api/v1/links',
          handler: async () => {
            await gate.promise
            return jsonResponse({ id: 'x', crm_id: '1352', site_id: '3586' }, 201)
          },
        },
      ]),
    )
    renderApp()

    await searchForCrm(user)
    await selectFirstCandidate(user)
    await lookupSiteRecord(user)
    await waitForSiteRecord()

    await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))
    await screen.findByRole('button', { name: 'Сохраняем связь…' })

    // Пока запрос не завершён, выбор клиента и номер записи заблокированы.
    expect(screen.getByRole('button', { name: 'Изменить выбор' })).toBeDisabled()
    expect(screen.getByLabelText('Номер записи на сайте')).toBeDisabled()

    gate.resolve()
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Сохранить связь' })).toBeInTheDocument(),
    )

    expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links')).toHaveLength(1)
    // Выбранный клиент не изменился.
    const step = stepCard(/Выберите клиента/)
    expect(within(step).getByText('Иванов Иван Бек кызы')).toBeInTheDocument()
  })

  it('поиск записи сайта во время сохранения недоступен и запрос не уходит', async () => {
    const user = userEvent.setup()
    const gate = deferred<void>()
    const { calls } = installFetchMock(
      baseRoutes([
        {
          method: 'POST',
          path: '/api/v1/links',
          handler: async () => {
            await gate.promise
            return jsonResponse(
              {
                id: '6f1b7f0e-1b1f-4a1e-9f2a-2f3b4c5d6e7f',
                crm_id: '1352',
                site_id: '3586',
                created_at: '2026-11-12T16:50:46Z',
              },
              201,
            )
          },
        },
      ]),
    )
    renderApp()

    await searchForCrm(user)
    await selectFirstCandidate(user)
    await lookupSiteRecord(user)
    await waitForSiteRecord()

    await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))
    await screen.findByRole('button', { name: 'Сохраняем связь…' })

    // Поиск записи на сайте во время сохранения недоступен.
    const lookupButton = screen.getByRole('button', { name: 'Найти запись на сайте' })
    expect(lookupButton).toBeDisabled()
    await user.click(lookupButton)

    // Повторный запрос за записью не уходит.
    expect(calls.filter((call) => call.pathname.startsWith('/api/v1/site-clients'))).toHaveLength(1)

    gate.resolve()

    expect(
      await screen.findByText(
        'Готово. Связь сохранена: клиент основной базы № 1352 и запись на сайте № 3586.',
      ),
    ).toBeInTheDocument()

    // Запись сайта остаётся на экране.
    const step = stepCard(/Найдите его запись на сайте/)
    expect(within(step).getByText('База сайта')).toBeInTheDocument()
    expect(within(step).getByText('3586')).toBeInTheDocument()
  })

  it('после неудачного сохранения данные можно исправить и попробовать снова', async () => {
    const user = userEvent.setup()
    let attempts = 0
    const { calls } = installFetchMock(
      baseRoutes([
        {
          method: 'POST',
          path: '/api/v1/links',
          handler: async () => {
            attempts += 1
            if (attempts === 1) {
              return jsonResponse({ code: 'internal_error', message: 'x' }, 500)
            }
            return jsonResponse({ id: 'x', crm_id: '1352', site_id: '3587' }, 201)
          },
        },
      ]),
    )
    renderApp()

    await searchForCrm(user)
    await selectFirstCandidate(user)
    await lookupSiteRecord(user)
    await waitForSiteRecord()

    await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))
    expect(
      await screen.findByText('Что-то пошло не так. Попробуйте чуть позже или сообщите администратору.'),
    ).toBeInTheDocument()
    expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links')).toHaveLength(1)

    // Сотрудник исправляет номер, снова находит запись и сохраняет связь.
    const input = screen.getByLabelText('Номер записи на сайте')
    await user.clear(input)
    await user.type(input, '3587')
    await user.click(screen.getByRole('button', { name: 'Найти запись на сайте' }))
    await waitForSiteRecord()
    await screen.findByText(/Проверка пройдена/)

    expect(screen.queryByText(/Что-то пошло не так/)).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))
    expect(
      await screen.findByText(
        'Готово. Связь сохранена: клиент основной базы № 1352 и запись на сайте № 3587.',
      ),
    ).toBeInTheDocument()
    expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links')).toHaveLength(2)
  })
})

describe('актуальность результатов поиска клиента', () => {
  it.each([
    { query: 'Королёв', error: false },
    { query: 'Иванов', error: true },
  ])('новый поиск $query сразу сбрасывает пару и сохраняет карточку сайта', async ({ query, error }) => {
    const user = userEvent.setup()
    const pending = deferred<Response>()
    let searchCount = 0
    const { calls } = installFetchMock(baseRoutes([
      {
        method: 'GET',
        path: '/api/v1/crm-clients',
        handler: () => {
          searchCount += 1
          if (searchCount === 2) return pending.promise
          return jsonResponse([searchCount === 1 ? crmClientA : crmClientC])
        },
      },
    ]))
    renderApp()

    await searchForCrm(user)
    await selectFirstCandidate(user)
    await lookupSiteRecord(user)
    await waitForSiteRecord()
    const save = screen.getByRole('button', { name: 'Сохранить связь' })
    expect(save).toBeEnabled()

    if (query === 'Иванов') {
      await user.click(screen.getByLabelText('Имя или фамилия клиента'))
      await user.keyboard('{Enter}')
    } else {
      await searchForCrm(user, query)
    }

    expect(screen.getByRole('button', { name: 'Ищем клиентов…' })).toBeInTheDocument()
    expect(save).toBeDisabled()
    expect(screen.queryByRole('button', { name: 'Изменить выбор' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Выбрать этого клиента' })).not.toBeInTheDocument()
    expect(within(stepCard(/Найдите его запись на сайте/)).getByText('Ваня')).toBeInTheDocument()
    expect(screen.getByLabelText('Номер записи на сайте')).toHaveValue(siteClientB.id)
    await user.click(save)
    expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links')).toHaveLength(0)

    pending.resolve(error ? jsonResponse({ code: 'internal_error' }, 500) : jsonResponse([]))
    await screen.findByText(error ? /Не удалось получить список клиентов/ : /Никого не нашли/)
    expect(screen.queryByRole('button', { name: 'Изменить выбор' })).not.toBeInTheDocument()
    expect(save).toBeDisabled()
    await waitForSiteRecord()

    await user.click(screen.getByRole('button', { name: 'Найти клиента' }))
    await selectFirstCandidate(user)
    await screen.findByText(/Проверка пройдена/)
    expect(screen.getByLabelText('Номер записи на сайте')).toHaveValue(siteClientB.id)
    expect(calls.filter((call) => call.pathname.startsWith('/api/v1/site-clients/'))).toHaveLength(1)
    expect(screen.getByRole('button', { name: 'Найти запись на сайте' })).toBeDisabled()
    expect(save).toBeEnabled()
    await user.click(save)
    await waitFor(() =>
      expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links').map((call) => call.body)).toEqual([
        { crm_id: crmClientC.id, site_id: siteClientB.id },
      ]),
    )
  })

  it('поздний ответ CRM не заменяет последнюю выдачу и сделанный в ней выбор', async () => {
    const user = userEvent.setup()
    const pending = deferred<Response>()
    let searchCount = 0
    const { calls, fetchMock } = installFetchMock(baseRoutes([
      {
        method: 'GET',
        path: '/api/v1/crm-clients',
        handler: () => {
          searchCount += 1
          if (searchCount === 2) return pending.promise
          return jsonResponse([searchCount === 1 ? crmClientA : crmClientC])
        },
      },
    ]))
    renderApp()

    await searchForCrm(user)
    await selectFirstCandidate(user)
    await lookupSiteRecord(user)
    await waitForSiteRecord()
    await user.click(screen.getByRole('button', { name: 'Найти клиента' }))
    await waitFor(() => expect(searchCount).toBe(2))

    const input = screen.getByLabelText('Имя или фамилия клиента')
    await user.clear(input)
    await user.type(input, 'Королёв{Enter}')
    await selectFirstCandidate(user)

    const oldCallIndex = calls.findLastIndex((call) =>
      call.pathname === '/api/v1/crm-clients' &&
      new URL(call.url, 'http://localhost').searchParams.get('q') === 'Иванов',
    )
    await act(async () => {
      pending.resolve(jsonResponse([crmClientA]))
      await fetchMock.mock.results[oldCallIndex]?.value
    })

    const step = within(stepCard(/Выберите клиента/))
    expect(step.getByText(crmClientC.full_name)).toBeInTheDocument()
    await screen.findByText(/Проверка пройдена/)
    expect(screen.getByRole('button', { name: 'Сохранить связь' })).toBeEnabled()
    await user.click(step.getByRole('button', { name: 'Изменить выбор' }))
    expect(step.getByText(crmClientC.full_name)).toBeInTheDocument()
    expect(step.queryByText(crmClientA.full_name)).not.toBeInTheDocument()
  })

  it('изменённый текст запроса не предлагает прежние результаты', async () => {
    const user = userEvent.setup()
    installFetchMock(baseRoutes())
    renderApp()

    await searchForCrm(user)
    const step = stepCard(/Выберите клиента/)
    expect(await within(step).findByText('Иванов Иван Бек кызы')).toBeInTheDocument()

    const input = screen.getByLabelText('Имя или фамилия клиента')
    await user.clear(input)
    await user.type(input, 'Петров')

    expect(within(step).queryByText('Иванов Иван Бек кызы')).not.toBeInTheDocument()
    expect(
      within(step).getByText(
        'Вы изменили условия поиска. Нажмите «Найти клиента», чтобы увидеть результаты по новым условиям.',
      ),
    ).toBeInTheDocument()
  })

  it('ошибка поиска не выглядит как пустой успешный поиск', async () => {
    const user = userEvent.setup()
    installFetchMock(
      baseRoutes([
        {
          method: 'GET',
          path: '/api/v1/crm-clients',
          handler: () => jsonResponse({ code: 'internal_error', message: 'x' }, 500),
        },
      ]),
    )
    renderApp()

    await searchForCrm(user)

    expect(
      await screen.findByText('Не удалось получить список клиентов. Попробуйте ещё раз.'),
    ).toBeInTheDocument()
    expect(
      screen.queryByText(
        'Никого не нашли. Проверьте написание и попробуйте ввести только фамилию или только имя.',
      ),
    ).not.toBeInTheDocument()
  })

  it('различает состояния: поиск не выполнялся, ничего не нашли, ошибка', async () => {
    const user = userEvent.setup()
    installFetchMock(
      baseRoutes([
        {
          method: 'GET',
          path: '/api/v1/crm-clients',
          handler: () => jsonResponse([]),
        },
      ]),
    )
    renderApp()

    // Поиск ещё не выполнялся.
    expect(
      screen.getByText(
        'Здесь появятся найденные клиенты. Введите имя или фамилию выше и нажмите «Найти клиента».',
      ),
    ).toBeInTheDocument()

    // Успешный поиск без результатов.
    await searchForCrm(user)
    expect(
      await screen.findByText(
        'Никого не нашли. Проверьте написание и попробуйте ввести только фамилию или только имя.',
      ),
    ).toBeInTheDocument()
  })
})

describe('проверка номера записи на сайте', () => {
  it('пустой номер объясняет ошибку, помечает поле и запрос не отправляет', async () => {
    const user = userEvent.setup()
    const { calls } = installFetchMock(baseRoutes())
    renderApp()

    await searchForCrm(user)
    await selectFirstCandidate(user)

    const input = screen.getByLabelText('Номер записи на сайте')
    await user.type(input, '   ')

    await user.click(screen.getByRole('button', { name: 'Найти запись на сайте' }))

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
    expect(input).not.toHaveAttribute('aria-invalid')
  })

  it('пустой номер с клавиатуры тоже не приводит к запросу', async () => {
    const user = userEvent.setup()
    const { calls } = installFetchMock(baseRoutes())
    renderApp()

    await searchForCrm(user)
    await selectFirstCandidate(user)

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
      await screen.findByText('Не удалось получить список сохранённых связей. Попробуйте ещё раз.'),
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

describe('подтверждение сохранения и обновление списка', () => {
  it('подтверждение появляется до обновления списка, а список обновляется после', async () => {
    const user = userEvent.setup()
    const gate = deferred<void>()
    let listCalls = 0

    installFetchMock(
      baseRoutes([
        {
          method: 'GET',
          path: '/api/v1/links',
          handler: async () => {
            listCalls += 1
            if (listCalls === 1) {
              return jsonResponse([])
            }
            await gate.promise
            return jsonResponse([
              {
                id: '6f1b7f0e-1b1f-4a1e-9f2a-2f3b4c5d6e7f',
                crm_id: '1352',
                site_id: '3586',
                created_at: '2026-11-12T16:50:46Z',
              },
            ])
          },
        },
      ]),
    )
    renderApp()

    await searchForCrm(user)
    await selectFirstCandidate(user)
    await lookupSiteRecord(user)
    await waitForSiteRecord()

    await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))

    // Подтверждение не ждёт перезагрузку списка связей.
    expect(
      await screen.findByText(
        'Готово. Связь сохранена: клиент основной базы № 1352 и запись на сайте № 3586.',
      ),
    ).toBeInTheDocument()
    expect(screen.queryByRole('table')).not.toBeInTheDocument()

    // Список обновляется, когда ответ приходит.
    gate.resolve()
    await waitFor(() => expect(screen.getByRole('table')).toBeInTheDocument())
    expect(within(screen.getByRole('table')).getByText('1352')).toBeInTheDocument()
    expect(within(screen.getByRole('table')).getByText('3586')).toBeInTheDocument()
  })
})

function confirmationAssessment(token = 'assessment-1', expiresAt = Date.now() + 300_000) {
  return jsonResponse({
    status: 'requires_confirmation', token, expires_at: new Date(expiresAt).toISOString(),
    confirmation_required: true,
    checks: [
      { field: 'first_name', code: 'alias_match', crm_value: 'Иван', site_value: 'Ваня' },
      { field: 'last_name', code: 'mismatch', crm_value: 'Иванов', site_value: 'Петров' },
      { field: 'birthday', code: 'missing', crm_value: '1982-04-15', site_value: null },
    ],
  })
}

async function preparePair(user: ReturnType<typeof userEvent.setup>) {
  await searchForCrm(user)
  await selectFirstCandidate(user)
  await lookupSiteRecord(user)
  await waitForSiteRecord()
}

describe('автоматическая проверка пары', () => {
  it('блокирует сохранение во время проверки и после ошибки, повторяет только оценку', async () => {
    const user = userEvent.setup()
    const pending = deferred<Response>()
    let assessments = 0
    const { calls } = installFetchMock(baseRoutes([{
      method: 'POST', path: '/api/v1/link-assessments',
      handler: () => ++assessments === 1 ? pending.promise : jsonResponse({ status: 'ready' }),
    }]))
    renderApp()
    await preparePair(user)
    const save = screen.getByRole('button', { name: 'Сохранить связь' })
    expect(screen.getByText('Проверяем пару…')).toBeInTheDocument()
    expect(save).toBeDisabled()
    pending.resolve(jsonResponse({ code: 'internal_error' }, 500))
    const retry = await screen.findByRole('button', { name: 'Повторить проверку пары' })
    expect(save).toBeDisabled()
    await user.click(retry)
    await waitFor(() => expect(save).toBeEnabled())
    expect(assessments).toBe(2)
    expect(calls.filter((call) => call.pathname === '/api/v1/crm-clients')).toHaveLength(1)
    expect(calls.filter((call) => call.pathname.startsWith('/api/v1/site-clients/'))).toHaveLength(1)
  })

  it('при A → C → A принимает только оценку последнего выбора', async () => {
    const user = userEvent.setup()
    const first = deferred<Response>()
    const second = deferred<Response>()
    const third = deferred<Response>()
    const pending = [first, second, third]
    let assessments = 0
    const { calls, fetchMock } = installFetchMock(baseRoutes([{
      method: 'POST', path: '/api/v1/link-assessments',
      handler: () => pending[assessments++]!.promise,
    }]))
    renderApp()
    await preparePair(user)
    await waitFor(() => expect(assessments).toBe(1))
    const save = screen.getByRole('button', { name: 'Сохранить связь' })
    await user.click(screen.getByRole('button', { name: 'Изменить выбор' }))
    await user.click(screen.getAllByRole('button', { name: 'Выбрать этого клиента' })[1]!)
    await waitFor(() => expect(assessments).toBe(2))
    await user.click(screen.getByRole('button', { name: 'Изменить выбор' }))
    await selectFirstCandidate(user)
    await waitFor(() => expect(assessments).toBe(3))

    await act(async () => {
      first.resolve(jsonResponse({ status: 'ready' }))
      second.resolve(confirmationAssessment('old'))
      await Promise.all(fetchMock.mock.results.slice(0, -1).map(({ value }) => value))
    })
    expect(save).toBeDisabled()
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
    third.resolve(jsonResponse({ status: 'ready' }))
    await waitFor(() => expect(save).toBeEnabled())
    expect(calls.filter((call) => call.pathname === '/api/v1/link-assessments').map((call) => call.body))
      .toEqual([crmClientA, crmClientC, crmClientA].map(({ id }) => ({ crm_id: id, site_id: siteClientB.id })))
  })

  it('показывает причину блокировки и запрещает сохранение', async () => {
    const user = userEvent.setup()
    const { calls } = installFetchMock(baseRoutes([{
      method: 'POST', path: '/api/v1/link-assessments',
      handler: () => jsonResponse({ status: 'blocked', blocked_reasons: ['site_already_linked'] }),
    }]))
    renderApp()
    await preparePair(user)
    const headingText = 'Почему эту пару нельзя сохранить'
    const heading = await screen.findByRole('heading', { name: headingText })
    const status = heading.closest('[role="status"]')
    expect(status).toHaveAttribute('aria-atomic', 'true')
    const list = screen.getByRole('list', { name: headingText })
    expect(list).toHaveAttribute('aria-labelledby', heading.id)
    expect(status).toContainElement(list)
    expect(within(list).getByRole('listitem')).toHaveTextContent(/Эта запись на сайте уже связана с клиентом/)
    const save = screen.getByRole('button', { name: 'Сохранить связь' })
    expect(save).toBeDisabled()
    await user.click(save)
    expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links')).toHaveLength(0)
  })

  it('показывает резервную причину для неизвестного кода блокировки', async () => {
    const user = userEvent.setup()
    installFetchMock(baseRoutes([{
      method: 'POST', path: '/api/v1/link-assessments',
      handler: () => jsonResponse({ status: 'blocked', blocked_reasons: ['future_reason'] }),
    }]))
    renderApp()
    await preparePair(user)
    expect(await screen.findByText('Проверьте выбранные записи или сообщите администратору.')).toBeInTheDocument()
    expect(screen.queryByText('future_reason')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Сохранить связь' })).toBeDisabled()
  })

  it.each([
    { problem: 'нет токена', token: undefined, expiry: () => new Date(Date.now() + 300_000).toISOString() },
    { problem: 'нет срока действия', token: 'token', expiry: () => undefined },
    { problem: 'срок действия без времени', token: 'token', expiry: () => '2099-12-01' },
    { problem: 'несуществующая дата', token: 'token', expiry: () => '2099-02-30T12:00:00Z' },
    { problem: 'срок уже истёк', token: 'token', expiry: () => new Date(Date.now() - 1000).toISOString() },
  ])('предлагает повторить только оценку, если $problem', async ({ token, expiry }) => {
    const user = userEvent.setup()
    let assessments = 0
    const { calls } = installFetchMock(baseRoutes([{
      method: 'POST', path: '/api/v1/link-assessments',
      handler: () => ++assessments === 1
        ? jsonResponse({ status: 'requires_confirmation', token, expires_at: expiry() })
        : confirmationAssessment('new'),
    }]))
    renderApp()
    await preparePair(user)
    const retry = await screen.findByRole('button', { name: 'Повторить проверку пары' })
    expect(screen.getByText('Не удалось получить результат проверки. Повторите проверку пары.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Сохранить связь' })).toBeDisabled()
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()

    await user.click(retry)
    expect(await screen.findByRole('checkbox')).not.toBeChecked()
    expect(calls.filter((call) => call.pathname === '/api/v1/link-assessments').map(({ body }) => body))
      .toEqual(Array.from({ length: 2 }, () => ({ crm_id: crmClientA.id, site_id: siteClientB.id })))
    expect(calls.filter((call) => call.pathname === '/api/v1/crm-clients')).toHaveLength(1)
    expect(calls.filter((call) => call.pathname.startsWith('/api/v1/site-clients/'))).toHaveLength(1)
  })

  it('требует отметку и причину и отправляет актуальный токен', async () => {
    const user = userEvent.setup()
    const { calls } = installFetchMock(baseRoutes([{
      method: 'POST', path: '/api/v1/link-assessments', handler: () => confirmationAssessment(),
    }]))
    renderApp()
    await preparePair(user)
    const check = await screen.findByRole('checkbox', { name: /Подтверждаю/ })
    const reason = screen.getByRole('textbox', { name: 'Причина подтверждения' })
    const save = screen.getByRole('button', { name: 'Сохранить связь' })
    expect(screen.getByText(/— похоже/)).toBeInTheDocument()
    expect(screen.getByText(/— отличается/)).toBeInTheDocument()
    expect(screen.getByText(/— не указано/)).toBeInTheDocument()
    expect(save).toBeDisabled()
    await user.type(reason, '  Сверено по документам  ')
    expect(save).toBeDisabled()
    await user.clear(reason)
    check.focus()
    await user.keyboard(' ')
    expect(check).toBeChecked()
    expect(save).toBeDisabled()
    await user.type(reason, '  Сверено по документам  ')
    await user.click(save)
    await screen.findByText(/Готово. Связь сохранена/)
    expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links').map((call) => call.body))
      .toEqual([{ crm_id: crmClientA.id, site_id: siteClientB.id, assessment_token: 'assessment-1', confirmed: true, reason: 'Сверено по документам' }])
  })

  it('по истечении срока автоматически обновляет оценку и сбрасывает отметку', async () => {
    const user = userEvent.setup()
    const pending = deferred<Response>()
    let assessments = 0
    const { calls } = installFetchMock(baseRoutes([{
      method: 'POST', path: '/api/v1/link-assessments',
      handler: () => ++assessments === 1
        ? confirmationAssessment('old', Date.now() + 1200)
        : pending.promise,
    }]))
    renderApp()
    await preparePair(user)
    await user.click(await screen.findByRole('checkbox'))
    await user.type(screen.getByRole('textbox', { name: 'Причина подтверждения' }), 'Сверено')
    const save = screen.getByRole('button', { name: 'Сохранить связь' })
    expect(save).toBeEnabled()

    await screen.findByText(/Срок проверки истёк/, {}, { timeout: 3000 })
    expect(save).toBeDisabled()
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
    await user.click(save)
    expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links')).toHaveLength(0)
    pending.resolve(confirmationAssessment('new'))
    expect(await screen.findByRole('checkbox')).not.toBeChecked()
    expect(save).toBeDisabled()
    expect(assessments).toBe(2)
  })

  it('сохраняет ошибку сохранения, если токен истёк до ответа', async () => {
    const user = userEvent.setup()
    const pendingSave = deferred<Response>()
    const newAssessment = deferred<Response>()
    const expiry = Date.now() + 300_000
    let assessments = 0
    const { calls } = installFetchMock(baseRoutes([
      { method: 'POST', path: '/api/v1/link-assessments', handler: () => {
        assessments += 1
        if (assessments === 1) return confirmationAssessment('old', expiry)
        if (assessments === 2) return newAssessment.promise
        return jsonResponse({ status: 'ready' })
      } },
      { method: 'POST', path: '/api/v1/links', handler: () => pendingSave.promise },
    ]))
    renderApp()
    await preparePair(user)
    await user.click(await screen.findByRole('checkbox'))
    await user.type(screen.getByRole('textbox', { name: 'Причина подтверждения' }), 'Сверено')
    await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))
    await screen.findByRole('button', { name: 'Сохраняем связь…' })

    const clock = vi.spyOn(Date, 'now').mockReturnValue(expiry + 1)
    try {
      pendingSave.resolve(jsonResponse({ code: 'internal_error' }, 500))
      await screen.findByText(/Срок проверки истёк/)
      await waitFor(() => expect(assessments).toBe(2))
      const error = /Что-то пошло не так. Попробуйте чуть позже/
      expect(screen.getByText(error)).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Сохранить связь' })).toBeDisabled()

      newAssessment.resolve(jsonResponse({ status: 'ready' }))
      await screen.findByText(/Проверка пройдена/)
      expect(screen.getByText(error)).toBeInTheDocument()
      expect(screen.queryByText(/Готово. Связь сохранена/)).not.toBeInTheDocument()
      expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links')).toHaveLength(1)

      await lookupSiteRecord(user, siteClientD.id)
      await waitFor(() => expect(assessments).toBe(3))
      expect(screen.queryByText(error)).not.toBeInTheDocument()
    } finally {
      clock.mockRestore()
    }
  })

  it('новый поиск очищает отметку и причину даже при повторном выборе того же клиента', async () => {
    const user = userEvent.setup()
    let assessments = 0
    installFetchMock(baseRoutes([{
      method: 'POST', path: '/api/v1/link-assessments',
      handler: () => confirmationAssessment('token-' + ++assessments),
    }]))
    renderApp()
    await preparePair(user)
    await user.click(await screen.findByRole('checkbox'))
    await user.type(screen.getByRole('textbox', { name: 'Причина подтверждения' }), 'Сверено')
    await user.click(screen.getByRole('button', { name: 'Найти клиента' }))
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
    await selectFirstCandidate(user)
    expect(await screen.findByRole('checkbox')).not.toBeChecked()
    expect(screen.getByRole('textbox', { name: 'Причина подтверждения' })).toHaveValue('')
    expect(assessments).toBe(2)
  })

  it.each(['assessment_expired', 'assessment_stale', 'invalid_assessment_token'])(
    'после %s получает новый токен и требует новую отметку', async (code) => {
      const user = userEvent.setup()
      let assessments = 0
      let saves = 0
      const { calls } = installFetchMock(baseRoutes([
        { method: 'POST', path: '/api/v1/link-assessments', handler: () => confirmationAssessment('token-' + ++assessments) },
        { method: 'POST', path: '/api/v1/links', handler: () => ++saves === 1
          ? jsonResponse({ code }, code === 'invalid_assessment_token' ? 400 : 409)
          : jsonResponse({ crm_id: crmClientA.id, site_id: siteClientB.id }, 201) },
      ]))
      renderApp()
      await preparePair(user)
      await user.click(await screen.findByRole('checkbox'))
      await user.type(screen.getByRole('textbox', { name: 'Причина подтверждения' }), 'Сверено по документам')
      await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))
      const check = await screen.findByRole('checkbox')
      await waitFor(() => expect(check).not.toBeChecked())
      expect(assessments).toBe(2)
      expect(saves).toBe(1)
      expect(screen.getByRole('button', { name: 'Сохранить связь' })).toBeDisabled()
      await user.click(check)
      await user.click(screen.getByRole('button', { name: 'Сохранить связь' }))
      await screen.findByText(/Готово. Связь сохранена/)
      expect(calls.filter((call) => call.method === 'POST' && call.pathname === '/api/v1/links').map((call) => call.body))
        .toEqual(['token-1', 'token-2'].map((token) => ({ crm_id: crmClientA.id, site_id: siteClientB.id, assessment_token: token, confirmed: true, reason: 'Сверено по документам' })))
    },
  )
})
