import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import {
  baseRoutes, caseDetail, crmClientA, deferred, failedAutomaticSearch, installFetchMock, jsonResponse,
  manualSearchPath, manualSearchResponse, matchingCase, noContent, renderApp, replaceLinkPath,
  revokeLinkPath, savedLinkA, savedLinkC,
} from '@/test/utils'

describe('SITE-first с клавиатуры', () => {
  it('даёт перейти по Tab к таблице связей и скачиванию файла', async () => {
    installFetchMock(baseRoutes([
      { method: 'GET', path: '/api/v1/links', handler: () => jsonResponse([savedLinkA]) },
    ]))
    const user = userEvent.setup()
    renderApp()
    const region = await screen.findByRole('region', { name: 'Сохранённые связи' })
    expect(region).toHaveAttribute('tabindex', '0')
    expect(within(region).getByRole('table', {
      name: 'Сохранённые связи между детьми из Bitrix и записями сайта',
    })).toBeVisible()
    await user.tab()
    expect(screen.getByRole('textbox', { name: 'Номер записи на сайте' })).toHaveFocus()
    await user.tab()
    expect(screen.getByRole('button', { name: 'загрузить запись' })).toHaveFocus()
    await user.tab()
    expect(region).toHaveFocus()
    expect(region).toHaveClass('focus-visible:outline-2', 'focus-visible:outline-offset-2', 'focus-visible:outline-ring')
    await user.tab()
    const edit = screen.getByRole('button', {
      name: `Исправить связь: карточка Bitrix № ${savedLinkA.crm_id} и запись на сайте № ${savedLinkA.site_id}`,
    })
    expect(edit).toHaveFocus()
    await user.tab()
    const revoke = screen.getByRole('button', {
      name: `Отменить связь: карточка Bitrix № ${savedLinkA.crm_id} и запись на сайте № ${savedLinkA.site_id}`,
    })
    expect(revoke).toHaveFocus()
    await user.tab()
    const download = screen.getByRole('link', { name: 'Скачать CSV' })
    expect(download).toHaveFocus()
    expect(download).toHaveAttribute('download')
    await user.tab({ shift: true })
    expect(revoke).toHaveFocus()
    await user.tab({ shift: true })
    expect(edit).toHaveFocus()
    await user.tab({ shift: true })
    expect(region).toHaveFocus()
  })

  it('загружает запись, даёт доступ к ссылке и возвращает фокус к выдаче после сброса', async () => {
    const user = userEvent.setup()
    installFetchMock(baseRoutes())
    renderApp()

    await user.tab()
    expect(screen.getByRole('textbox', { name: 'Номер записи на сайте' })).toHaveFocus()
    await user.keyboard('3586{Enter}')

    const list = await screen.findByRole('region', { name: 'Найденные дети' })
    await user.tab()
    expect(screen.getByRole('button', { name: 'загрузить запись' })).toHaveFocus()
    await user.tab()
    expect(screen.getByText('Поиск вручную', { selector: 'summary' })).toHaveFocus()
    await user.tab()
    expect(list).toHaveFocus()
    await user.tab()
    expect(within(list).getByRole('link', { name: 'Карточка в Bitrix № 1352 (новая вкладка)' })).toHaveFocus()
    await user.tab()
    expect(within(list).getByRole('button', { name: 'выбрать: Иванов Иван Бек кызы, 15.04.1982, № 1352' })).toHaveFocus()
    await user.keyboard('{Enter}')

    expect(screen.getByText(crmClientA.full_name)).toHaveFocus()
    const changeChoice = screen.getByRole('button', { name: 'Изменить выбор' })
    await user.tab()
    expect(changeChoice).toHaveFocus()
    await user.keyboard('{Enter}')

    const restored = screen.getByRole('region', { name: 'Найденные дети' })
    expect(restored).toHaveFocus()
    await user.tab()
    expect(within(restored).getByRole('link', { name: /Карточка в Bitrix № 1352/ })).toHaveFocus()
  })

  it('после сбоя автопоиска находит карточку и сохраняет пару только с клавиатуры', async () => {
    const pending = deferred<Response>()
    const { calls } = installFetchMock(baseRoutes([
      failedAutomaticSearch,
      { method: 'POST', path: '/api/v1/links', handler: () => pending.promise },
    ]))
    const user = userEvent.setup()
    renderApp()

    await user.tab()
    await user.keyboard('3586{Enter}')
    const summary = await screen.findByText('Поиск вручную', { selector: 'summary' })
    await user.tab()
    await user.tab()
    expect(summary).toHaveFocus()
    expect(summary).toHaveClass('focus-visible:outline-2', 'focus-visible:outline-ring')
    // jsdom не выполняет нативную активацию summary по Enter.
    summary.click()
    const search = await screen.findByRole('searchbox')
    await user.tab()
    expect(search).toHaveFocus()
    expect(search).toHaveClass('focus-visible:outline-2', 'focus-visible:outline-ring')
    await user.keyboard('1352{Enter}')
    const list = await screen.findByRole('region', { name: 'Найденные дети' })
    await user.tab()
    expect(screen.getByRole('button', { name: 'искать' })).toHaveFocus()
    await user.tab()
    expect(screen.getByRole('button', { name: 'Очистить поиск' })).toHaveFocus()
    await user.tab()
    expect(list).toHaveFocus()
    expect(list).toHaveClass('focus-visible:outline-2', 'focus-visible:outline-ring')
    await user.tab()
    expect(within(list).getByRole('link', { name: /Карточка в Bitrix № 1352/ })).toHaveFocus()
    await user.tab()
    expect(within(list).getByRole('button', { name: /^выбрать:/ })).toHaveFocus()
    await user.keyboard('{Enter}')
    const save = await screen.findByRole('button', { name: 'Сохранить связь' })
    const selectedName = screen.getByText(crmClientA.full_name)
    const changeChoice = screen.getByRole('button', { name: 'Изменить выбор' })
    const cardLink = screen.getByRole('link', { name: /Карточка в Bitrix № 1352/ })
    expect(selectedName).toHaveFocus()
    await user.tab()
    expect(changeChoice).toHaveFocus()
    await user.tab()
    expect(cardLink).toHaveFocus()
    await user.tab()
    expect(save).toHaveFocus()
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === '/api/v1/links')).toEqual([])
    await user.keyboard('{Enter}')
    expect(await screen.findByRole('button', { name: 'Сохраняем связь…' })).toBe(save)
    expect(changeChoice).toBeDisabled()
    selectedName.focus()
    changeChoice.focus()
    expect(selectedName).toHaveFocus()
    await user.keyboard('{Enter} ')
    expect(selectedName).toHaveFocus()
    expect(selectedName).toBeVisible()
    await user.tab()
    expect(cardLink).toHaveFocus()
    await user.tab({ shift: true })
    expect(summary).toHaveFocus()

    pending.resolve(jsonResponse(savedLinkA, 201))
    expect(await screen.findByText(/Готово\. Связь сохранена/)).toBeVisible()
    expect(screen.getByRole('textbox', { name: 'Номер записи на сайте' })).toHaveFocus()
  })
  it('открывает дело с клавиатуры, не запускает поиск и управляет подтверждением', async () => {
    const { calls } = installFetchMock(baseRoutes([
      {
        method: 'GET',
        path: '/api/v1/matching-cases',
        handler: ({ url }) => {
          const scope = new URL(url, 'http://localhost').searchParams.get('scope')
          return jsonResponse({
            items: scope === 'open'
              ? [matchingCase({ site_id: '3586' }), matchingCase({ site_id: '3587' })]
              : [],
          })
        },
      },
      { method: 'GET', path: '/api/v1/matching-cases/3586', handler: () => jsonResponse(caseDetail()) },
      {
        method: 'GET',
        path: '/api/v1/matching-cases/3587',
        handler: () => jsonResponse(caseDetail({ site_id: '3587', site: null })),
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    const openButton = await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3586' })
    await user.tab()
    expect(screen.getByRole('textbox', { name: 'Номер записи на сайте' })).toHaveFocus()
    await user.tab()
    expect(screen.getByRole('button', { name: 'загрузить запись' })).toHaveFocus()
    await user.tab()
    expect(openButton).toHaveFocus()
    await user.keyboard('{Enter}')
    const heading = await screen.findByRole('heading', { name: /^Открытое дело/ })
    expect(heading).toBeVisible()
    expect(heading).toHaveFocus()
    expect(calls.filter(({ method }) => method === 'POST')).toEqual([])

    const list = await screen.findByRole('region', { name: 'Найденные дети' })
    await user.click(within(list).getByRole('button', { name: /^выбрать:/ }))

    const other = screen.getByRole('button', { name: 'Открыть: запись на сайте № 3587' })
    other.focus()
    await user.keyboard('{Enter}')
    const cancel = await screen.findByRole('button', { name: 'Оставить текущую работу' })
    expect(cancel).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(other).toHaveFocus()
    expect(screen.queryByText('Открыть это дело вместо текущей работы?')).not.toBeInTheDocument()
  })

  it('оставляет фокус в ручном поиске после появления предупреждения и даёт выбрать карточку', async () => {
    installFetchMock(baseRoutes([
      { method: 'POST', path: manualSearchPath, handler: () => manualSearchResponse([crmClientA], 'partial') },
    ]))
    const user = userEvent.setup()
    renderApp()
    await user.tab()
    await user.keyboard('3586{Enter}')
    const summary = await screen.findByText('Поиск вручную', { selector: 'summary' })
    await user.tab()
    await user.tab()
    expect(summary).toHaveFocus()
    summary.click()
    await user.tab()
    const search = screen.getByRole('searchbox')
    expect(search).toHaveFocus()
    await user.keyboard('Иванов{Enter}')
    const warning = await screen.findByText(/^Проверены не все карточки\./)
    expect(warning.closest('[role="status"]')).toBeVisible()
    expect(search).toHaveFocus()

    await user.tab()
    expect(screen.getByRole('button', { name: 'искать' })).toHaveFocus()
    await user.tab()
    expect(screen.getByRole('button', { name: 'Очистить поиск' })).toHaveFocus()
    await user.tab()
    expect(screen.getByRole('region', { name: 'Найденные дети' })).toHaveFocus()
    await user.tab()
    await user.tab()
    expect(screen.getByRole('button', { name: /^выбрать:/ })).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(await screen.findByRole('button', { name: 'Сохранить связь' })).toBeEnabled()
    expect(screen.getByText(/^Проверены не все карточки\./)).toBeVisible()
  })

  it('отменяет связь с клавиатуры через панель подтверждения и возвращает фокус на уведомление', async () => {
    let revoked = false
    const { calls } = installFetchMock(baseRoutes([
      { method: 'GET', path: '/api/v1/links', handler: () => jsonResponse(revoked ? [] : [savedLinkA]) },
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
    const region = await screen.findByRole('region', { name: 'Сохранённые связи' })
    const revokeButton = within(region).getByRole('button', {
      name: `Отменить связь: карточка Bitrix № ${savedLinkA.crm_id} и запись на сайте № ${savedLinkA.site_id}`,
    })
    revokeButton.focus()
    await user.keyboard('{Enter}')
    const group = await screen.findByRole('group', { name: 'Отменить связь?' })
    expect(within(group).getByRole('button', { name: 'Оставить связь' })).toHaveFocus()
    await user.tab({ shift: true })
    expect(within(group).getByRole('button', { name: 'Отменить связь' })).toHaveFocus()
    await user.tab({ shift: true })
    const comment = within(group).getByRole('textbox', { name: 'Комментарий к отмене' })
    expect(comment).toHaveFocus()
    await user.keyboard('Ошибочная связь')
    expect(comment).toHaveValue('Ошибочная связь')
    await user.tab()
    expect(within(group).getByRole('button', { name: 'Отменить связь' })).toHaveFocus()
    await user.keyboard('{Enter}')

    await waitFor(() => expect(
      calls.filter(({ method, pathname }) => method === 'POST' && pathname === revokeLinkPath(savedLinkA.id as string)),
    ).toMatchObject([{ body: { comment: 'Ошибочная связь' } }]))
    const notice = await screen.findByText(
      `Связь отменена: карточка Bitrix № ${savedLinkA.crm_id} и запись на сайте № ${savedLinkA.site_id}. Автоматически эта пара больше не создаётся.`,
    )
    expect(notice).toHaveFocus()
  })

  it('заменяет связь с клавиатуры через панель подтверждения и возвращает фокус на уведомление', async () => {
    let replaced = false
    const { calls } = installFetchMock(baseRoutes([
      { method: 'GET', path: '/api/v1/links', handler: () => jsonResponse(replaced ? [savedLinkC] : [savedLinkA]) },
      {
        method: 'POST',
        path: replaceLinkPath(savedLinkA.id as string),
        handler: () => {
          replaced = true
          return jsonResponse(savedLinkC, 201)
        },
      },
    ]))
    const user = userEvent.setup()
    renderApp()
    const region = await screen.findByRole('region', { name: 'Сохранённые связи' })
    const editButton = within(region).getByRole('button', {
      name: `Исправить связь: карточка Bitrix № ${savedLinkA.crm_id} и запись на сайте № ${savedLinkA.site_id}`,
    })
    editButton.focus()
    await user.keyboard('{Enter}')
    const candidate = await screen.findByRole('button', { name: /^выбрать: Королёв Пётр/ })
    candidate.focus()
    await user.keyboard('{Enter}')
    const trigger = await screen.findByRole('button', { name: 'Заменить связь' })
    trigger.focus()
    await user.keyboard('{Enter}')
    const panel = await screen.findByRole('group', { name: 'Заменить связь?' })
    expect(within(panel).getByRole('button', { name: 'Оставить как есть' })).toHaveFocus()
    await user.tab({ shift: true })
    expect(within(panel).getByRole('button', { name: 'Заменить связь' })).toHaveFocus()
    await user.tab({ shift: true })
    const comment = within(panel).getByRole('textbox', { name: 'Комментарий к исправлению' })
    expect(comment).toHaveFocus()
    await user.keyboard('Ошибочная карточка')
    expect(comment).toHaveValue('Ошибочная карточка')
    await user.tab()
    expect(within(panel).getByRole('button', { name: 'Заменить связь' })).toHaveFocus()
    await user.keyboard('{Enter}')

    await waitFor(() => expect(
      calls.filter(({ method, pathname }) => method === 'POST' && pathname === replaceLinkPath(savedLinkA.id as string)),
    ).toMatchObject([{
      body: { crm_id: '1354', site_id: '3586', assessment_token: 'assessment-token', comment: 'Ошибочная карточка' },
    }]))
    const notice = await screen.findByText(
      'Связь исправлена. Теперь сохранена связь: карточка ребёнка № 1354 в Bitrix и запись на сайте № 3586.',
    )
    expect(notice).toHaveFocus()
  })

})
