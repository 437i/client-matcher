/**
 * Единый формат ошибок интерфейса.
 *
 * Коды и статусы сверены с backend:
 * backend/internal/adapters/inbound/http/handlers/response.go,
 * handlers/client_handler.go, handlers/link_handler.go и
 * backend/internal/adapters/inbound/http/router_test.go.
 *
 * Пользователю показывается только понятный текст: коды ответов, трассировки
 * стека и внутренние детали на экран не выводятся.
 */

export class ApiError extends Error {
  readonly code: string
  readonly status: number

  constructor(code: string, status: number) {
    super(code)
    this.name = 'ApiError'
    this.code = code
    this.status = status
  }
}

/**
 * Сообщения для кодов, которые реально возвращает backend, и для
 * frontend-состояния `service_unavailable`: его использует клиент, когда
 * ответ пришёл без JSON (страница шлюза при недоступном backend) и код
 * ошибки backend недоступен.
 */
const candidateSearchErrorMessage = 'Не удалось получить кандидатов. Попробуйте ещё раз.'

export const correctionForbiddenMessage = 'Исправление и отмена связей сейчас недоступны. Обратитесь к ответственному сотруднику.'

const messagesByCode: Record<string, string> = {
  invalid_query: 'Введите имя или фамилию ребёнка и попробуйте ещё раз.',
  query_empty: 'Введите имя или фамилию ребёнка — были введены только пробелы.',
  query_too_short: 'Введите не менее двух букв имени или фамилии.',
  case_not_found: 'Дело не найдено. Обновите список дел.',
  revision_conflict: 'Дело изменилось, пока вы его смотрели. Обновите данные и повторите действие.',
  case_not_retryable: 'Повторить поиск для этого дела нельзя. Обновите данные: возможно, дело уже изменилось.',
  correction_forbidden: correctionForbiddenMessage,
  invalid_comment: 'Проверьте комментарий: он должен быть не длиннее 1000 символов.',
  request_too_large: 'Не удалось отправить данные: текст слишком большой. Сократите его и попробуйте ещё раз.',
  invalid_body: 'Что-то пошло не так при сохранении. Попробуйте ещё раз.',
  assessment_token_required: 'Для сохранения сначала проверьте пару.',
  invalid_assessment_token: 'Не удалось сохранить связь по предыдущей проверке.',
  assessment_expired: 'Не удалось сохранить связь: срок проверки истёк.',
  assessment_stale: 'Не удалось сохранить связь: данные пары изменились.',
  confirmation_required: 'Для сохранения этой пары нужно подтвердить совпадение.',
  invalid_confirmation: 'Не удалось сохранить связь с указанным подтверждением.',
  invalid_id: 'Введите номер записи цифрами.',
  crm_client_not_found:
    'Ребёнок с таким номером не найден в Bitrix. Повторите поиск и выберите карточку заново.',
  site_client_not_found:
    'Запись с таким номером не найдена. Проверьте номер и попробуйте ещё раз.',
  site_source_unavailable:
    'Не удалось получить запись сайта. Проверьте подключение и попробуйте ещё раз.',
  crm_source_unavailable: candidateSearchErrorMessage,
  crm_source_invalid_response: candidateSearchErrorMessage,
  crm_search_failed: candidateSearchErrorMessage,
  crm_already_linked:
    'Карточка этого ребёнка уже связана с другой записью на сайте. Посмотрите список сохранённых связей — нужная связь, возможно, уже есть.',
  site_already_linked:
    'Эта запись на сайте уже связана с другим ребёнком из Bitrix. Посмотрите список сохранённых связей — нужная связь, возможно, уже есть.',
  invalid_source_client_data:
    'В Bitrix или на сайте некорректные данные ребёнка. Сообщите об этом администратору.',
  internal_error:
    'Что-то пошло не так. Попробуйте чуть позже или сообщите администратору.',
  request_canceled: 'Действие было прервано. Попробуйте ещё раз.',
  timeout: 'Ответ не поступил вовремя. Попробуйте ещё раз.',
  link_not_found: 'Связь не найдена. Обновите список сохранённых связей.',
  service_unavailable: 'Данные временно недоступны. Попробуйте повторить действие.',
}

const networkMessage =
  'Не удалось получить данные. Проверьте подключение и попробуйте ещё раз.'

const unknownMessage = 'Что-то пошло не так. Попробуйте ещё раз.'

/**
 * Возвращает текст для сотрудника. Код ошибки и HTTP-статус наружу не
 * показываются: по ним ничего понять нельзя, а различие между ситуациями
 * уже заложено в тексты.
 */
export function messageForError(error: unknown): string {
  if (error instanceof ApiError) {
    return messagesByCode[error.code] ?? unknownMessage
  }
  if (error instanceof TypeError) {
    // fetch не смог связаться с сервисом: это самая частая причина отказа.
    return networkMessage
  }
  return unknownMessage
}

export function isCorrectionForbidden(error: unknown): boolean {
  return error instanceof ApiError && error.code === 'correction_forbidden'
}

export function messageForCandidateSearchError(error: unknown): string | undefined {
  if (!(error instanceof ApiError)) return undefined

  switch (error.code) {
    case 'crm_source_unavailable':
    case 'crm_source_invalid_response':
    case 'crm_search_failed':
    case 'invalid_source_client_data':
      return candidateSearchErrorMessage
  }
}

export function messageForLinksError(error: unknown): { message: string; retry: boolean } {
  if (error instanceof ApiError) {
    switch (error.code) {
      case 'crm_source_unavailable':
      case 'crm_source_invalid_response':
        return { message: 'Не удалось получить сведения из Bitrix. Попробуйте повторить загрузку.', retry: true }
      case 'invalid_source_client_data':
        return { message: messagesByCode.invalid_source_client_data ?? unknownMessage, retry: false }
    }
  }

  return { message: 'Не удалось загрузить список сохранённых связей. Попробуйте повторить загрузку.', retry: true }
}

export function messageForMatchingCasesError(error: unknown): { message: string; retry: boolean } {
  if (error instanceof ApiError && error.code === 'invalid_query') {
    return { message: 'Не удалось показать список дел. Попробуйте ещё раз.', retry: true }
  }

  return { message: 'Не удалось загрузить список дел. Попробуйте повторить загрузку.', retry: true }
}

export const expiredAssessmentNotice = 'Срок проверки истёк. Проверяем пару ещё раз.'

export function noticeForReassessment(error: unknown): string | undefined {
  if (!(error instanceof ApiError)) return undefined

  switch (error.code) {
    case 'assessment_expired':
      return expiredAssessmentNotice
    case 'assessment_stale':
    case 'invalid_assessment_token':
    case 'confirmation_required':
    case 'invalid_confirmation':
      return 'Нужна новая проверка пары. Проверяем данные ещё раз.'
  }
}
