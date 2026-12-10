import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it } from 'vitest'

import {
  assessmentPath, baseRoutes, blockedAssessment, confirmationAssessment, crmClientA, crmClientC,
  deferred, failedAssessment, installFetchMock, lookupSiteRecord, readyAssessment, renderApp,
  selectFirstCandidate, siteCandidatesPath, siteClientB, siteClientD,
  jsonResponse, type FetchCall,
} from '@/test/utils'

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


describe('сохранение связи', () => {
  it.todo('показывает старый отказ отдельно, пока новая пара проходит проверку и сохраняется (4.7)')
  it.todo('повторный запоздавший отказ той же пары виден один раз, а последующий успех снимает уведомление (4.7)')
  it.todo('повторное сохранение той же пары не отправляет второй запрос (4.7)')
  it.todo('подтверждение называет именно сохранённую пару и исчезает при её изменении (4.7)')
  it.todo('во время сохранения клиента и номер записи менять нельзя (4.7)')
  it.todo('поиск записи сайта во время сохранения недоступен и запрос не уходит (4.7)')
  it.todo('после неудачного сохранения данные можно исправить и попробовать снова (4.7)')
  it.todo('подтверждение появляется до обновления списка, а список обновляется после (4.7)')
  it.todo('требует отметку и причину и отправляет актуальный токен (4.7)')
  it.todo('по истечении срока автоматически обновляет оценку и сбрасывает отметку (4.7)')
  it.todo('сохраняет ошибку сохранения, если токен истёк до ответа (4.7)')
  it.todo('новый поиск очищает отметку и причину даже при повторном выборе того же клиента (4.7)')
  it.todo('ответ сохранения 201 после нового поиска относится к прежней паре (4.7)')
  it.todo('ответ сохранения 500 после нового поиска относится к прежней паре (4.7)')
  it.todo('ответ сохранения 409 после нового поиска относится к прежней паре (4.7)')
  it.todo('предлагает повторить только оценку, если нет токена (4.7)')
  it.todo('предлагает повторить только оценку, если нет срока действия (4.7)')
  it.todo('предлагает повторить только оценку, если срок действия без времени (4.7)')
  it.todo('предлагает повторить только оценку, если несуществующая дата (4.7)')
  it.todo('предлагает повторить только оценку, если срок уже истёк (4.7)')
  it.todo('после assessment_expired получает новый токен и требует новую отметку (4.7)')
  it.todo('после assessment_stale получает новый токен и требует новую отметку (4.7)')
  it.todo('после invalid_assessment_token получает новый токен и требует новую отметку (4.7)')
  it.todo('сохраняет CRM после ответа SITE 500 и автоматически проверяет исправленную пару (4.7)')
  it.todo('сохраняет CRM после ответа SITE 404 и автоматически проверяет исправленную пару (4.7)')
  it.todo('сохраняет CRM после ответа SITE 200 и автоматически проверяет исправленную пару (4.7)')
  it.todo('явно сохраняет готовую пару (4.7)')
  it.todo('показывает причину блокировки и запрещает сохранение (4.7)')
})

describe('ручной поиск CRM', () => {
  it.todo('новый поиск Королёв сразу сбрасывает пару и сохраняет карточку сайта (4.3)')
  it.todo('новый поиск Иванов сразу сбрасывает пару и сохраняет карточку сайта (4.3)')
  it.todo('поздний ответ CRM не заменяет последнюю выдачу и сделанный в ней выбор (4.3)')
  it.todo('изменённый текст запроса не предлагает прежние результаты (4.3)')
  it.todo('ошибка поиска не выглядит как пустой успешный поиск (4.3)')
  it.todo('различает состояния: поиск не выполнялся, ничего не нашли, ошибка (4.3)')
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
    expect(screen.queryByRole('button', { name: 'Сохранить связь' })).not.toBeInTheDocument()
    expect(screen.queryByText(/Связь сохранена/)).not.toBeInTheDocument()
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

  it('показывает янтарные различия и объясняет оба кода CRM по полям', async () => {
    const user = setup(confirmationAssessment)
    await choosePair(user)
    expect(await screen.findByRole('heading', { name: 'Требуется подтверждение' })).toBeVisible()
    expect(review().getByRole('list')).toHaveClass('text-warning', 'bg-warning-surface')
    expect(review().getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'имя — похоже, сверьте записи.',
      'фамилия — значения в записи сайта и в Bitrix различаются.',
      'дата рождения — не указано в одной из записей.',
      'имя — в карточке Bitrix указаны разные значения. Сверьте данные в карточке.',
      'отчество — по данным карточки Bitrix неясно, какая часть ФИО относится к этому полю. Сверьте данные в карточке.',
    ])
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
    expect(review().queryByRole('textbox')).not.toBeInTheDocument()
  })

  it('показывает отдельную блокировку и оставляет исходные карточки', async () => {
    const user = setup(() => blockedAssessment(['crm_not_found', 'site_not_found', 'crm_already_linked', 'site_already_linked', 'future_reason']))
    await choosePair(user)
    expect(await screen.findByRole('heading', { name: 'Связь сохранить нельзя' })).toBeVisible()
    const list = review().getByRole('list', { name: 'Почему эту пару нельзя сохранить' })
    expect(list.parentElement).toHaveClass('border-destructive')
    expect(within(list).getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'Клиента больше нет в основной базе. Измените выбор клиента.',
      'Запись на сайте не найдена. Проверьте номер записи.',
      'Эта запись Bitrix уже связана с другой записью сайта. Выберите другого кандидата.',
      'Эта запись сайта уже связана с записью Bitrix. Выберите другую запись сайта.',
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
      expect(await screen.findByRole('region', { name: 'Найденные клиенты' })).toBeVisible()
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
