import { fireEvent, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import axe from 'axe-core'
import { describe, expect, it } from 'vitest'

import {
  assessmentPath, automaticSearchError, baseRoutes, blockedAssessment, caseDetail, confirmationAssessment, crmClientA,
  failedAssessment, failedAutomaticSearch, installFetchMock, jsonResponse, lookupSiteRecord, manualSearchPath,
  manualSearchResponse, matchingCase, readyAssessment, renderApp, savedLinkA, selectFirstCandidate,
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
      name: 'Сохранённые связи между детьми из Bitrix и записями сайта',
    })
    expect(table.querySelector('caption')).toHaveTextContent(
      'Сохранённые связи между детьми из Bitrix и записями сайта',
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
    expect(await screen.findByRole('region', { name: 'Найденные дети' })).toBeVisible()
    expect(screen.getByRole('heading', { name: 'База сайта' })).toBeVisible()

    await expectNoSeriousViolations(container)
  })

  it('после сбоя автопоиска объявляет ошибку и ручную выдачу по одному разу', async () => {
    installFetchMock(baseRoutes([failedAutomaticSearch]))
    const { container } = renderApp()
    const user = userEvent.setup()
    await lookupSiteRecord(user)
    expect(await screen.findByText(automaticSearchError)).toHaveAttribute('role', 'alert')
    expect(screen.getAllByText(automaticSearchError)).toHaveLength(1)
    await user.click(screen.getByText('Поиск вручную', { selector: 'summary' }))
    const query = await screen.findByRole('searchbox', { name: 'ФИО, номер карточки Bitrix или ссылка на неё' })
    expect(query).toHaveAccessibleDescription(
      'Введите фамилию или часть имени, номер карточки Bitrix или полную ссылку на неё. Поиск по имени начнётся автоматически.',
    )
    await expectNoSeriousViolations(container)

    await user.type(query, '1352{Enter}')
    const region = within(screen.getByRole('region', { name: 'Кандидаты из Bitrix' }))
    const count = await region.findByText('Найдено кандидатов: 1')
    expect(count.closest('[role="status"]')).toBeVisible()
    expect(screen.getAllByText('Найдено кандидатов: 1')).toHaveLength(1)
    expect(screen.queryByText(automaticSearchError)).not.toBeInTheDocument()
    expect(region.queryByRole('alert')).not.toBeInTheDocument()
    await expectNoSeriousViolations(container)
  })

  it('объявляет неполную ручную выдачу в одной области статуса', async () => {
    installFetchMock(baseRoutes([
      { method: 'POST', path: manualSearchPath, handler: () => manualSearchResponse([crmClientA], 'partial') },
    ]))
    const { container } = renderApp()
    const user = userEvent.setup()
    await lookupSiteRecord(user)
    await user.click(screen.getByText('Поиск вручную', { selector: 'summary' }))
    const query = screen.getByRole('searchbox')
    await user.type(query, 'Иванов{Enter}')
    const warning = await screen.findByText(/^Проверены не все карточки\./)
    expect(screen.getAllByRole('status').filter((region) => region.contains(warning))).toHaveLength(1)
    expect(screen.getAllByText(/^Проверены не все карточки\./)).toHaveLength(1)
    expect(query).toHaveFocus()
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

  it('дела на проверке и открытое дело не содержат серьёзных нарушений', async () => {
    installFetchMock(baseRoutes([
      {
        method: 'GET',
        path: '/api/v1/matching-cases',
        handler: ({ url }) => {
          const scope = new URL(url, 'http://localhost').searchParams.get('scope')
          return jsonResponse({
            items: scope === 'open'
              ? [matchingCase({ site_id: '3586' })]
              : [matchingCase({ site_id: '3592', state: 'linked', allowed_actions: [], linked_crm_id: crmClientA.id })],
          })
        },
      },
      { method: 'GET', path: '/api/v1/matching-cases/3586', handler: () => jsonResponse(caseDetail()) },
    ]))
    const { container } = renderApp()
    const user = userEvent.setup()
    const openButton = await screen.findByRole('button', { name: 'Открыть: запись на сайте № 3586' })
    await expectNoSeriousViolations(container)

    await user.click(openButton)
    expect(await screen.findByRole('heading', { name: /^Открытое дело/ })).toBeVisible()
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
    const hint = 'Необязательно. До 1000 символов.'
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

  it('подтверждение отмены связи доступно с клавиатуры и не содержит серьёзных нарушений', async () => {
    installFetchMock(baseRoutes([
      { method: 'GET', path: '/api/v1/links', handler: () => jsonResponse([savedLinkA]) },
    ]))
    const { container } = renderApp()
    const user = userEvent.setup()
    const region = await screen.findByRole('region', { name: 'Сохранённые связи' })
    await user.click(within(region).getByRole('button', {
      name: `Отменить связь: карточка Bitrix № ${savedLinkA.crm_id} и запись на сайте № ${savedLinkA.site_id}`,
    }))
    const group = await screen.findByRole('group', { name: 'Отменить связь?' })
    const comment = within(group).getByRole('textbox', { name: 'Комментарий к отмене' })
    const hint = 'Необязательно. До 1000 символов.'
    expect(comment).toHaveAccessibleDescription(hint)
    expect(comment).toHaveAttribute('aria-invalid', 'false')
    expect(within(group).getByRole('button', { name: 'Оставить связь' })).toHaveFocus()
    await expectNoSeriousViolations(container)

    fireEvent.change(comment, { target: { value: 'я'.repeat(1001) } })
    const error = within(group).getByText('Сократите комментарий до 1000 символов.')
    expect(error).toHaveAttribute('role', 'alert')
    expect(comment).toHaveAttribute('aria-invalid', 'true')
    expect(comment).toHaveAccessibleDescription(hint + ' ' + error.textContent)
    expect(within(group).getByRole('button', { name: 'Отменить связь' })).toBeDisabled()
    await expectNoSeriousViolations(container)
  })

  it('подтверждение замены связи доступно и не содержит серьёзных нарушений', async () => {
    installFetchMock(baseRoutes([
      { method: 'GET', path: '/api/v1/links', handler: () => jsonResponse([savedLinkA]) },
    ]))
    const { container } = renderApp()
    const user = userEvent.setup()
    const region = await screen.findByRole('region', { name: 'Сохранённые связи' })
    await user.click(within(region).getByRole('button', {
      name: `Исправить связь: карточка Bitrix № ${savedLinkA.crm_id} и запись на сайте № ${savedLinkA.site_id}`,
    }))
    expect(await screen.findByRole('heading', { name: 'Исправление сохранённой связи' })).toBeVisible()
    await user.click(await screen.findByRole('button', { name: /^выбрать: Королёв Пётр/ }))
    expect(await screen.findByRole('heading', { name: 'Связь можно сохранить' })).toBeVisible()
    await expectNoSeriousViolations(container)

    await user.click(screen.getByRole('button', { name: 'Заменить связь' }))
    const panel = await screen.findByRole('group', { name: 'Заменить связь?' })
    const comment = within(panel).getByRole('textbox', { name: 'Комментарий к исправлению' })
    const hint = 'Необязательно. До 1000 символов.'
    expect(comment).toHaveAccessibleDescription(hint)
    expect(comment).toHaveAttribute('aria-invalid', 'false')
    expect(within(panel).getByRole('button', { name: 'Оставить как есть' })).toHaveFocus()
    await expectNoSeriousViolations(container)
  })
})
