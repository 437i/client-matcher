import { describe, expect, it } from 'vitest'

import { ApiError, messageForError, messageForLinksError, messageForMatchingCasesError } from './errors'

const forbiddenWords = [
  'endpoint',
  'API',
  'JSON',
  'HTTP',
  'payload',
  'backend',
  'frontend',
  'сервер',
  'сервис',
  'запрос',
  'мутация',
  'кэш',
  'статус-код',
  'UUID',
]

describe('messageForError', () => {
  it('различает конфликт по клиенту Bitrix и конфликт по записи сайта', () => {
    const crmConflict = messageForError(new ApiError('crm_already_linked', 409))
    const siteConflict = messageForError(new ApiError('site_already_linked', 409))

    expect(crmConflict).not.toBe(siteConflict)
    expect(crmConflict).toContain('Карточка этого ребёнка уже связана с другой записью на сайте')
    expect(siteConflict).toContain('Эта запись на сайте уже связана с другим ребёнком из Bitrix')
  })

  it('не утверждает, что текущая пара уже сохранена', () => {
    const crmConflict = messageForError(new ApiError('crm_already_linked', 409))
    const siteConflict = messageForError(new ApiError('site_already_linked', 409))

    expect(crmConflict).not.toContain('уже сохранена')
    expect(siteConflict).not.toContain('уже сохранена')
    expect(crmConflict).toContain('список сохранённых связей')
    expect(siteConflict).toContain('список сохранённых связей')
  })

  it('объясняет, как исправить некорректный номер', () => {
    expect(messageForError(new ApiError('invalid_id', 400))).toBe('Введите номер записи цифрами.')
  })

  it('переводит известные коды в понятный текст', () => {
    expect(messageForError(new ApiError('site_client_not_found', 404))).toBe(
      'Запись с таким номером не найдена. Проверьте номер и попробуйте ещё раз.',
    )
    expect(messageForError(new ApiError('query_empty', 400))).toContain(
      'Введите имя или фамилию ребёнка',
    )
    expect(messageForError(new ApiError('invalid_body', 400))).toContain('Попробуйте ещё раз')
    expect(messageForError(new ApiError('internal_error', 500))).toContain('администратору')
  })

  it('объясняет сетевой сбой и неизвестный код', () => {
    expect(messageForError(new TypeError('Failed to fetch'))).toContain('Не удалось получить данные')
    expect(messageForError(new ApiError('что-то новое', 500))).toBe(
      'Что-то пошло не так. Попробуйте ещё раз.',
    )
  })

  it('не использует технические слова ни в одном сообщении', () => {
    const codes = [
      'invalid_query',
      'query_empty',
      'invalid_body',
      'invalid_id',
      'crm_client_not_found',
      'site_client_not_found',
      'crm_already_linked',
      'site_already_linked',
      'invalid_source_client_data',
      'internal_error',
      'request_canceled',
      'timeout',
      'link_not_found',
      'service_unavailable',
      'case_not_found',
      'revision_conflict',
      'case_not_retryable',
      'correction_forbidden',
      'invalid_comment',
      'request_too_large',
    ]

    for (const code of codes) {
      const message = messageForError(new ApiError(code, 400))
      for (const word of forbiddenWords) {
        // Регистр не учитывается: запрещено и «Запрос», и «запрос».
        expect(
          message.toLowerCase(),
          `код ${code} содержит слово «${word}»`,
        ).not.toContain(word.toLowerCase())
      }
    }
  })

  it('объясняет прерванное действие без технического слова', () => {
    const message = messageForError(new ApiError('request_canceled', 499))

    expect(message).toContain('Действие было прервано')
    expect(message.toLowerCase()).not.toContain('запрос')
  })

  it('объясняет временную недоступность данных', () => {
    const message = messageForError(new ApiError('service_unavailable', 502))

    expect(message).toContain('Данные временно недоступны')
  })

  it('предлагает перевыбрать клиента, когда клиента в Bitrix нет', () => {
    const message = messageForError(new ApiError('crm_client_not_found', 404))

    expect(message).toContain('Повторите поиск и выберите карточку заново')
    expect(message).not.toContain('Проверьте данные')
  })

  it('предлагает ввести имя или фамилию клиента', () => {
    expect(messageForError(new ApiError('invalid_query', 400))).toContain(
      'Введите имя или фамилию ребёнка',
    )
  })

  it('оставляет прежний текст invalid_query для ручного поиска', () => {
    expect(messageForError(new ApiError('invalid_query', 400))).toBe(
      'Введите имя или фамилию ребёнка и попробуйте ещё раз.',
    )
  })

  it.each([
    ['case_not_found', 'Дело не найдено. Обновите список дел.'],
    ['revision_conflict', 'Дело изменилось, пока вы его смотрели. Обновите данные и повторите действие.'],
    ['case_not_retryable', 'Повторить поиск для этого дела нельзя. Обновите данные: возможно, дело уже изменилось.'],
    ['correction_forbidden', 'Исправление и отмена связей сейчас недоступны. Обратитесь к ответственному сотруднику.'],
    ['invalid_comment', 'Проверьте комментарий: он должен быть не длиннее 1000 символов.'],
    ['request_too_large', 'Не удалось отправить данные: текст слишком большой. Сократите его и попробуйте ещё раз.'],
  ] as const)('переводит код дела и исправления %s в понятный текст', (code, message) => {
    expect(messageForError(new ApiError(code, 400))).toBe(message)
  })
})

describe('messageForLinksError', () => {
  it.each([
    ['crm_source_unavailable', 'Не удалось получить сведения из Bitrix. Попробуйте повторить загрузку.', true],
    ['crm_source_invalid_response', 'Не удалось получить сведения из Bitrix. Попробуйте повторить загрузку.', true],
    ['invalid_source_client_data', 'В Bitrix или на сайте некорректные данные ребёнка. Сообщите об этом администратору.', false],
    ['timeout', 'Не удалось загрузить список сохранённых связей. Попробуйте повторить загрузку.', true],
    ['request_canceled', 'Не удалось загрузить список сохранённых связей. Попробуйте повторить загрузку.', true],
    ['internal_error', 'Не удалось загрузить список сохранённых связей. Попробуйте повторить загрузку.', true],
  ] as const)('разбирает ошибку списка %s', (code, message, retry) => {
    expect(messageForLinksError(new ApiError(code, 500))).toEqual({ message, retry })
  })
})

describe('messageForMatchingCasesError', () => {
  it('отдельно сообщает о неверных параметрах списка дел', () => {
    const result = messageForMatchingCasesError(new ApiError('invalid_query', 400))

    expect(result).toEqual({ message: 'Не удалось показать список дел. Попробуйте ещё раз.', retry: true })
    expect(result.message).not.toContain('имя или фамилию')
  })

  it.each([
    ['case_not_found', 404],
    ['revision_conflict', 409],
    ['case_not_retryable', 409],
    ['correction_forbidden', 403],
    ['invalid_comment', 400],
    ['request_too_large', 413],
    ['internal_error', 500],
    ['unknown_code', 500],
  ] as const)('для кода %s возвращает общий текст списка', (code, status) => {
    expect(messageForMatchingCasesError(new ApiError(code, status))).toEqual({
      message: 'Не удалось загрузить список дел. Попробуйте повторить загрузку.',
      retry: true,
    })
  })

  it.each([
    ['TypeError', new TypeError('Failed to fetch')],
    ['обычная ошибка', new Error('что-то пошло не так')],
  ] as const)('для ошибки %s возвращает общий текст списка', (_, error) => {
    expect(messageForMatchingCasesError(error)).toEqual({
      message: 'Не удалось загрузить список дел. Попробуйте повторить загрузку.',
      retry: true,
    })
  })
})
