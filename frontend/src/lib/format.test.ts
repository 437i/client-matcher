import { describe, expect, it } from 'vitest'

import { fieldText, formatCalendarDate, formatLinkDateTime, missingValue } from './format'

describe('formatCalendarDate', () => {
	 it.each([
	    ['2024-02-29', '29.02.2024'],
	    ['2000-02-29', '29.02.2000'],
	  ])('форматирует валидную дату %s', (value, expected) => {
	    expect(formatCalendarDate(value)).toBe(expected)
	  })

	 it.each([
	    '1900-02-29', '2024-04-31', '2024-13-01', '2024-00-10', '2024-01-00', '0000-01-01',
	    null, undefined, '', 'не дата', '1982-4-5',
	 ])('возвращает тире для отсутствующей или некорректной даты %s', (value) => {
	    expect(formatCalendarDate(value)).toBe('—')
	 })

  it('не смещает дату в часовом поясе, отличном от UTC', () => {
    const original = process.env['TZ']
    try {
      // В поясах со смещением назад разбор "1982-04-15" как полуночи UTC
      // сдвинул бы дату на сутки назад.
      process.env['TZ'] = 'America/Los_Angeles'
      expect(formatCalendarDate('1982-04-15')).toBe('15.04.1982')

      process.env['TZ'] = 'Pacific/Kiritimati'
      expect(formatCalendarDate('1982-04-15')).toBe('15.04.1982')

      process.env['TZ'] = 'Asia/Almaty'
      expect(formatCalendarDate('1982-04-15')).toBe('15.04.1982')
    } finally {
      process.env['TZ'] = original
    }
  })

  it('показывает обозначение отсутствия данных вместо пустого места', () => {
    expect(formatCalendarDate(undefined)).toBe(missingValue)
    expect(formatCalendarDate('')).toBe(missingValue)
    expect(formatCalendarDate('не дата')).toBe(missingValue)
    expect(formatCalendarDate('1982-4-5')).toBe(missingValue)
  })
})

describe('formatLinkDateTime', () => {
  it('показывает дату и время в локальном часовом поясе', () => {
    const value = formatLinkDateTime('2026-11-12T16:50:46Z')
    expect(value).toMatch(/^\d{2}\.\d{2}\.\d{4}, \d{2}:\d{2}$/)
  })

  it('показывает обозначение отсутствия данных вместо пустого места', () => {
    expect(formatLinkDateTime(undefined)).toBe(missingValue)
    expect(formatLinkDateTime('не дата')).toBe(missingValue)
  })
})

describe('fieldText', () => {
  it('возвращает значение, если оно есть', () => {
    expect(fieldText('1352')).toBe('1352')
  })

  it('возвращает обозначение отсутствия данных, если значения нет', () => {
    expect(fieldText(undefined)).toBe(missingValue)
    expect(fieldText('')).toBe(missingValue)
    expect(fieldText('   ')).toBe(missingValue)
  })
})
