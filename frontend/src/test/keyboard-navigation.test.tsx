import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import { baseRoutes, crmClientA, failedAutomaticSearch, installFetchMock, jsonResponse, renderApp, savedLinkA } from '@/test/utils'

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
      name: 'Сохранённые связи между детьми основной базы и записями сайта',
    })).toBeVisible()
    await user.tab()
    expect(screen.getByRole('textbox', { name: 'Номер записи на сайте' })).toHaveFocus()
    await user.tab()
    expect(screen.getByRole('button', { name: 'загрузить запись' })).toHaveFocus()
    await user.tab()
    expect(region).toHaveFocus()
    expect(region).toHaveClass('focus-visible:outline-2', 'focus-visible:outline-offset-2', 'focus-visible:outline-ring')
    await user.tab()
    const download = screen.getByRole('link', { name: 'Скачать CSV' })
    expect(download).toHaveFocus()
    expect(download).toHaveAttribute('download')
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
    const { calls } = installFetchMock(baseRoutes([failedAutomaticSearch]))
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
    expect(screen.getByText(crmClientA.full_name)).toHaveFocus()
    await user.tab()
    expect(screen.getByRole('button', { name: 'Изменить выбор' })).toHaveFocus()
    await user.tab()
    expect(screen.getByRole('link', { name: /Карточка в Bitrix № 1352/ })).toHaveFocus()
    await user.tab()
    expect(save).toHaveFocus()
    expect(calls.filter(({ method, pathname }) => method === 'POST' && pathname === '/api/v1/links')).toEqual([])
    await user.keyboard('{Enter}')
    expect(await screen.findByText(/Готово\. Связь сохранена/)).toBeVisible()
    expect(screen.getByRole('textbox', { name: 'Номер записи на сайте' })).toHaveFocus()
  })
})
