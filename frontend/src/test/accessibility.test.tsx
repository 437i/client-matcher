import { fireEvent, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import axe from 'axe-core'
import { describe, expect, it } from 'vitest'

import {
  assessmentPath, baseRoutes, blockedAssessment, confirmationAssessment, failedAssessment,
  installFetchMock, jsonResponse, lookupSiteRecord, readyAssessment, renderApp, savedLinkA, selectFirstCandidate,
} from '@/test/utils'

/** jsdom не позволяет axe проверить контраст, размеры и визуальный фокус. */
async function expectNoSeriousViolations(container: HTMLElement) {
  const results = await axe.run(container)
  const serious = results.violations
    .filter((violation) => violation.impact === 'serious' || violation.impact === 'critical')
    .map((violation) => violation.id + ': ' + violation.help)

  expect(serious).toEqual([])
}

describe('доступность рабочего экрана', () => {
  it('таблица связей и скачивание файла доступны и не содержат серьёзных нарушений', async () => {
    installFetchMock(baseRoutes([
      { method: 'GET', path: '/api/v1/links', handler: () => jsonResponse([savedLinkA]) },
    ]))
    const { container } = renderApp()
    const region = await screen.findByRole('region', { name: 'Сохранённые связи' })
    expect(region).toHaveAttribute('tabindex', '0')
    const table = within(region).getByRole('table', {
      name: 'Сохранённые связи между клиентами основной базы и записями сайта',
    })
    expect(table.querySelector('caption')).toHaveTextContent(
      'Сохранённые связи между клиентами основной базы и записями сайта',
    )
    for (const header of within(table).getAllByRole('columnheader')) {
      expect(header).toHaveAttribute('scope', 'col')
    }
    expect(table).toHaveClass('text-base')
    const download = screen.getByRole('link', { name: 'Скачать CSV' })
    expect(download).toHaveAttribute('href', '/api/v1/links/export.csv')
    expect(download).toHaveAttribute('download')
    expect(download).toHaveClass('min-h-11', 'min-w-11', 'text-base')
    await expectNoSeriousViolations(container)
  })

  it('начальное состояние не содержит серьёзных нарушений', async () => {
    installFetchMock(baseRoutes())
    const { container } = renderApp()

    await expectNoSeriousViolations(container)
  })

  it('найденная запись SITE и выдача кандидатов не содержат серьёзных нарушений', async () => {
    installFetchMock(baseRoutes())
    const { container } = renderApp()
    await lookupSiteRecord(userEvent.setup())
    expect(await screen.findByRole('region', { name: 'Найденные клиенты' })).toBeVisible()
    expect(screen.getByRole('heading', { name: 'База сайта' })).toBeVisible()

    await expectNoSeriousViolations(container)
  })

  it.each([
    ['ready', () => readyAssessment(), 'heading', 'Связь можно сохранить'],
    ['requires_confirmation', () => confirmationAssessment(), 'heading', 'Требуется подтверждение'],
    ['blocked', () => blockedAssessment(), 'heading', 'Связь сохранить нельзя'],
    ['ошибка оценки', failedAssessment, 'button', 'Повторить проверку пары'],
  ] as const)('состояние %s не содержит серьёзных нарушений', async (_, handler, role, name) => {
    installFetchMock(baseRoutes([{ method: 'POST', path: assessmentPath, handler }]))
    const { container } = renderApp()
    const user = userEvent.setup()
    await lookupSiteRecord(user)
    await selectFirstCandidate(user)
    expect(await screen.findByRole(role, { name })).toBeVisible()
    if (name === 'Связь можно сохранить') {
      expect(screen.getByRole('button', { name: 'Сохранить связь' })).toBeEnabled()
    }

    await expectNoSeriousViolations(container)
  })

  it('форма подтверждения имеет доступные подписи, подсказку и связанные ошибки', async () => {
    installFetchMock(baseRoutes([{ method: 'POST', path: assessmentPath, handler: () => confirmationAssessment() }]))
    const { container } = renderApp()
    const user = userEvent.setup()
    await lookupSiteRecord(user)
    await selectFirstCandidate(user)
    const checkbox = await screen.findByRole('checkbox', { name: 'Подтверждаю, что это один и тот же человек' })
    const reason = screen.getByRole('textbox', { name: 'Причина подтверждения' })
    const hint = 'Необязательно. Не указывайте имена и даты рождения. До 1000 символов.'
    expect(checkbox).toBeRequired()
    expect(reason).toHaveAccessibleDescription(hint)
    expect(reason).toHaveAttribute('aria-invalid', 'false')
    checkbox.focus()
    await user.keyboard(' ')
    expect(checkbox).toBeChecked()
    await user.tab()
    expect(reason).toHaveFocus()
    fireEvent.change(reason, { target: { value: 'я'.repeat(1001) } })
    const error = screen.getByText('Сократите причину подтверждения до 1000 символов.')
    expect(error).toHaveAttribute('role', 'alert')
    expect(reason).toHaveAttribute('aria-invalid', 'true')
    expect(reason).toHaveAccessibleDescription(hint + ' ' + error.textContent)
    expect(screen.getByRole('button', { name: 'Сохранить связь' })).toBeDisabled()
    await expectNoSeriousViolations(container)
  })
})
