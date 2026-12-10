import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import { baseRoutes, crmClientA, installFetchMock, renderApp } from '@/test/utils'

describe('SITE-first с клавиатуры', () => {
  it('загружает запись, даёт доступ к ссылке и возвращает фокус к выдаче после сброса', async () => {
    const user = userEvent.setup()
    installFetchMock(baseRoutes())
    renderApp()

    await user.tab()
    expect(screen.getByRole('textbox', { name: 'Номер записи на сайте' })).toHaveFocus()
    await user.keyboard('3586{Enter}')

    const list = await screen.findByRole('region', { name: 'Найденные клиенты' })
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

    const restored = screen.getByRole('region', { name: 'Найденные клиенты' })
    expect(restored).toHaveFocus()
    await user.tab()
    expect(within(restored).getByRole('link', { name: /Карточка в Bitrix № 1352/ })).toHaveFocus()
  })
})
