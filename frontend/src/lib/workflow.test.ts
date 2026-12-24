import { describe, expect, it } from 'vitest'

import type { SiteCandidateSearch } from '@/api/client'
import { automaticSearchError, caseDetail, crmClientA, siteClientB } from '@/test/utils'

import {
  assessmentExpiry,
  correctionCommentError,
  isReplacementSamePair,
  mapMatchingCaseDetail,
  prepareReplaceRequest,
  replacementReadyForConfirmation,
  saveRequest,
  siteRecordMatches,
  currentSiteRecord,
  initialWorkflowState,
  isPairAlreadySaved,
  isPairCurrent,
  parseManualQuery,
  savedPairMessage,
  staleNotice,
  workflowReducer,
  type PairAssessment,
  type WorkflowAction,
  type WorkflowState,
} from './workflow'

describe('parseManualQuery', () => {
  const cardPrefix = 'https://bitrix.podari-zhizn.ru/page/children_database/deti/type/135/details/'
  const card = cardPrefix + '1352/'

  it.each([
    ['1352', { kind: 'id', id: '1352' }],
    [' 1352 ', { kind: 'id', id: '1352' }],
    ['1', { kind: 'id', id: '1' }],
    ['9223372036854775807', { kind: 'id', id: '9223372036854775807' }],
    [card, { kind: 'id', id: '1352' }],
    [' ' + cardPrefix + '9223372036854775807/ ', { kind: 'id', id: '9223372036854775807' }],
    ['Иванов', { kind: 'name', query: 'Иванов' }],
    ['И', { kind: 'too-short' }],
    ['Ив', { kind: 'name', query: 'Ив' }],
    [' А ', { kind: 'too-short' }],
    ['А Б', { kind: 'name', query: 'А Б' }],
    ['  Иван Петров  ', { kind: 'name', query: 'Иван Петров' }],
    ['', { kind: 'empty' }],
    [' \t\n ', { kind: 'empty' }],
  ])('распознаёт %j', (input, result) => {
    expect(parseManualQuery(input)).toEqual(result)
  })

  it.each(['0', '-1352', '+1352', '01352', '9223372036854775808', '10000000000000000000'])(
    'отклоняет неканонический номер %s', (input) => {
      expect(parseManualQuery(input)).toEqual({ kind: 'invalid-id' })
    },
  )

  it.each([
    card.replace('https:', 'http:'),
    card.replace('bitrix.podari-zhizn.ru', 'evil.example'),
    card.replace('.ru/', '.ru.evil.example/'),
    card.replace('://bitrix', '://evilbitrix'),
    card.replace('/type/135/', '/type/136/'),
    card.replace('://bitrix', '://user:pass@bitrix'),
    card.replace('.ru/', '.ru:443/'),
    card.replace('.ru/', '.ru:8443/'),
    card + '?x=1',
    card + '#frag',
    card.slice(0, -1),
    card + 'extra/',
    card.replace('/deti/', '/%64eti/'),
    card.replace('/1352/', '/%31352/'),
    card.replace('/details/', '\\details/'),
    'https://bitrix.podari-zhizn.ru/',
    cardPrefix,
    cardPrefix + 'abc/',
    cardPrefix + '0/',
    cardPrefix + '-1352/',
    cardPrefix + '+1352/',
    cardPrefix + '01352/',
    cardPrefix + '9223372036854775808/',
    cardPrefix + '1352\n/',
    card.replace('https:', 'HTTPS:'),
    'http:example.test',
    'https:example.test',
    '//example.test',
    'prefix://example.test',
    'www.example.test',
    'bitrix.podari-zhizn.ru',
    'foo/bar',
    'foo\\bar',
  ])('отклоняет неканонический адрес %j', (input) => {
    expect(parseManualQuery(input)).toEqual({ kind: 'invalid-url' })
  })
})

const clientA = { id: '1352', fullName: 'Иванов Иван', birthday: '1982-04-15', clinic: 'Организация' }
const clientC = { id: '1354', fullName: 'Королёв Пётр', birthday: '2001-09-09', clinic: 'НИИ' }
const siteRecord = { id: '3586', shortName: 'Ваня', lastName: 'Иванов', birthday: '1982-04-15' }

const candidateError = 'Не удалось получить кандидатов. Попробуйте ещё раз.'

describe('site-candidates-finished', () => {
  const requestId = 1
  const loading = workflowReducer(
    workflowReducer(initialWorkflowState, { type: 'change-site-id', value: siteClientB.id }),
    { type: 'site-lookup-started', requestId },
  )

  const cases = [
    ['completed', undefined, 'loaded'],
    ['partial', 'page_budget_exceeded', 'loaded'],
    ['partial', 'read_failed', 'loaded'],
    ['not_performed', 'no_searchable_name', 'loaded'],
    ['not_performed', 'query_too_short', 'loaded'],
  ] satisfies [SiteCandidateSearch['search_status'], SiteCandidateSearch['search_reason'], 'loaded'][]

  it.each(cases)('для статуса %s и причины %s переходит в %s', (status, reason, expected) => {
    const result: SiteCandidateSearch = {
      site_client: siteClientB,
      candidates: [],
      search_status: status,
      ...(reason === undefined ? {} : { search_reason: reason }),
    }
    const state = workflowReducer(loading, { type: 'site-candidates-finished', requestId, outcome: { result } })

    expect(state.site.status).toBe(expected)
    expect(state.site.result).toEqual(result)
  })

  it.each([
    { candidates: [], search_status: 'partial' },
    { candidates: [], search_status: 'partial', search_reason: 'no_searchable_name' },
    { candidates: [], search_status: 'completed', search_reason: 'page_budget_exceeded' },
    { candidates: [], search_status: 'not_performed' },
    { candidates: [], search_status: 'not_performed', search_reason: 'page_budget_exceeded' },
    { candidates: [], search_status: 'completed', search_reason: 'read_failed' },
    { candidates: [], search_status: 'not_performed', search_reason: 'read_failed' },
    { search_status: 'completed' },
    { candidates: [] },
  ] satisfies Partial<SiteCandidateSearch>[])('сохраняет только SITE при непригодной выдаче %j', (fields) => {
    const result = { site_client: siteClientB, ...fields }
    const state = workflowReducer(loading, { type: 'site-candidates-finished', requestId, outcome: { result } })
    expect(state.site).toMatchObject({ status: 'loaded', siteClient: siteClientB, candidateError: automaticSearchError })
    expect(state.site.result).toBeUndefined()
  })

  it.each([
    ['проверенная', siteClientB, 'loaded', automaticSearchError],
    ['нет карточки', undefined, 'failed', candidateError],
    ['чужая', { ...siteClientB, id: '9999' }, 'failed', candidateError],
  ] as const)('обрабатывает сбой автопоиска, карточка %s', (_, siteClient, status, message) => {
    const state = workflowReducer(loading, {
      type: 'site-candidates-finished', requestId, outcome: { candidateError, ...(siteClient && { siteClient }) },
    })
    expect(state.site).toMatchObject({ status, candidateError: message })
    expect(state.site.result).toBeUndefined()
    expect(state.site.siteClient).toEqual(status === 'loaded' ? siteClient : undefined)
    if (status === 'failed') {
      const withQuery = workflowReducer(state, { type: 'manual-query-changed', query: 'Иванов' })
      expect(workflowReducer(withQuery, { type: 'manual-search-started', requestId: 2 })).toBe(withQuery)
    }
  })
})

function stateWithLoadedPair(): WorkflowState {
  let state = workflowReducer(initialWorkflowState, { type: 'select-crm', client: clientA })
  state = workflowReducer(state, { type: 'change-site-id', value: '3586' })
  state = workflowReducer(state, { type: 'site-lookup-started', requestId: 1 })
  state = workflowReducer(state, {
    type: 'site-lookup-succeeded',
    requestId: 1,
    siteId: '3586',
    record: siteRecord,
  })
  return withReadyAssessment(state)
}

function withReadyAssessment(state: WorkflowState, token: string | null = null): WorkflowState {
  return workflowReducer(state, {
    type: 'assessment-finished', now: 0, version: state.version,
    assessment: { status: 'ready', result: { status: 'ready', token, expires_at: '2030-01-01T00:00:00Z' } },
  })
}

function canSave(state: WorkflowState): boolean {
  return Boolean(saveRequest(state, 0))
}

describe('актуальность пары', () => {
  it('пара актуальна, когда клиент и запись найдены и совпадают', () => {
    const state = stateWithLoadedPair()
    expect(isPairCurrent(state)).toBe(true)
    expect(saveRequest(state, 0)).toBeUndefined()
    expect(saveRequest(withReadyAssessment({ ...state, assessment: undefined }, 'token'), 0)).toEqual({
      crm_id: clientA.id, site_id: siteRecord.id, assessment_token: 'token',
    })
  })

  it('сохраняет карточку сайта и сбрасывает оценку при смене клиента', () => {
    const previous = stateWithLoadedPair()
    const state = workflowReducer(previous, { type: 'select-crm', client: clientC })
    expect(currentSiteRecord(state)).toEqual(siteRecord)
    expect(isPairCurrent(state)).toBe(true)
    expect(canSave(state)).toBe(false)
    expect(state.version).toBeGreaterThan(previous.version)
  })

  it('повторный выбор того же клиента требует новой оценки', () => {
    const state = workflowReducer(stateWithLoadedPair(), { type: 'select-crm', client: clientA })
    expect(currentSiteRecord(state)).toEqual(siteRecord)
    expect(canSave(state)).toBe(false)
  })

  it('возврат к выбору сохраняет карточку сайта и сбрасывает выбранного клиента', () => {
    const state = workflowReducer(stateWithLoadedPair(), { type: 'start-changing-crm' })
    expect(state.selected).toBeUndefined()
    expect(currentSiteRecord(state)).toEqual(siteRecord)
    expect(canSave(state)).toBe(false)
  })

  it('изменение номера сбрасывает выбор CRM и делает прежнюю запись сайта и оценку недействительными', () => {
    const state = workflowReducer(stateWithLoadedPair(), { type: 'change-site-id', value: '3587' })

    expect(state.selected).toBeUndefined()
    expect(currentSiteRecord(state)).toBeUndefined()
    expect(state.assessment).toBeUndefined()
    expect(isPairCurrent(state)).toBe(false)
    expect(canSave(state)).toBe(false)
    expect(staleNotice(state)).toContain('Номер изменился')
  })

  it('введение того же номера не сбрасывает запись', () => {
    const state = workflowReducer(stateWithLoadedPair(), { type: 'change-site-id', value: ' 3586 ' })

    expect(isPairCurrent(state)).toBe(true)
    expect(state.assessment?.status).toBe('failed')
    expect(saveRequest(state, 0)).toBeUndefined()
  })

  it('запись без номера не позволяет сохранить связь', () => {
    let state = workflowReducer(initialWorkflowState, { type: 'select-crm', client: clientA })
    state = workflowReducer(state, { type: 'change-site-id', value: '3586' })
    state = workflowReducer(state, { type: 'site-lookup-started', requestId: 1 })
    state = workflowReducer(state, {
      type: 'site-lookup-succeeded',
      requestId: 1,
      siteId: '3586',
      record: { id: '', shortName: 'Ваня' },
    })

    expect(isPairCurrent(state)).toBe(false)
    expect(canSave(state)).toBe(false)
  })

  it('номер возвращённой записи должен совпадать с номером поиска', () => {
    let state = workflowReducer(initialWorkflowState, { type: 'select-crm', client: clientA })
    state = workflowReducer(state, { type: 'change-site-id', value: '3586' })
    state = workflowReducer(state, { type: 'site-lookup-started', requestId: 1 })
    state = workflowReducer(state, {
      type: 'site-lookup-succeeded',
      requestId: 1,
      siteId: '3586',
      record: { id: '9999', shortName: 'Ваня' },
    })

    expect(isPairCurrent(state)).toBe(false)
    expect(canSave(state)).toBe(false)
  })

  it('ошибка поиска записи не оставляет прежние данные действительными', () => {
    let state = stateWithLoadedPair()
    state = workflowReducer(state, { type: 'site-lookup-started', requestId: 2 })
    state = workflowReducer(state, {
      type: 'site-lookup-failed',
      requestId: 2,
      message: 'Запись не найдена',
    })

    expect(isPairCurrent(state)).toBe(false)
    expect(state.site.record).toBeUndefined()
    expect(state.site.errorMessage).toBe('Запись не найдена')
  })
})

describe('устаревшие ответы поиска', () => {
  it('новый CRM-поиск сохраняет SITE и отклоняет прежнюю оценку даже после выбора A → C → A', () => {
    const first = stateWithLoadedPair()
    let state = workflowReducer(first, { type: 'crm-search-started' })
    expect(state.selected).toBeUndefined()
    expect(currentSiteRecord(state)).toEqual(siteRecord)
    expect(canSave(state)).toBe(false)
    state = workflowReducer(state, { type: 'select-crm', client: clientC })
    state = workflowReducer(state, { type: 'select-crm', client: clientA })
    expect(workflowReducer(state, {
      type: 'assessment-finished', now: 0, version: first.version,
      assessment: { status: 'ready', result: { status: 'ready' } },
    })).toBe(state)
    expect(canSave(state)).toBe(false)
  })

  it('ответ актуального поиска SITE применим после смены CRM', () => {
    let state = workflowReducer(initialWorkflowState, { type: 'change-site-id', value: siteRecord.id })
    state = workflowReducer(state, { type: 'site-lookup-started', requestId: 1 })
    state = workflowReducer(state, { type: 'select-crm', client: clientC })
    state = workflowReducer(state, {
      type: 'site-lookup-succeeded', requestId: 1, siteId: siteRecord.id, record: siteRecord,
    })
    expect(isPairCurrent(state)).toBe(true)
    expect(canSave(state)).toBe(false)
  })

  it('успешный ответ старого запроса не применяется после изменения номера', () => {
    let state = workflowReducer(initialWorkflowState, { type: 'select-crm', client: clientA })
    state = workflowReducer(state, { type: 'change-site-id', value: '3586' })
    state = workflowReducer(state, { type: 'site-lookup-started', requestId: 1 })
    state = workflowReducer(state, { type: 'change-site-id', value: '3587' })

    const afterStale = workflowReducer(state, {
      type: 'site-lookup-succeeded',
      requestId: 1,
      siteId: '3586',
      record: siteRecord,
    })

    expect(afterStale).toBe(state)
    expect(isPairCurrent(afterStale)).toBe(false)
    expect(afterStale.site.record).toBeUndefined()
  })

  it('ошибка старого запроса не заменяет состояние нового поиска', () => {
    let state = workflowReducer(initialWorkflowState, { type: 'select-crm', client: clientA })
    state = workflowReducer(state, { type: 'change-site-id', value: '3586' })
    state = workflowReducer(state, { type: 'site-lookup-started', requestId: 1 })
    state = workflowReducer(state, { type: 'change-site-id', value: '3587' })
    state = workflowReducer(state, { type: 'site-lookup-started', requestId: 2 })
    state = workflowReducer(state, {
      type: 'site-lookup-succeeded',
      requestId: 2,
      siteId: '3587',
      record: { id: '3587', shortName: 'Маша' },
    })

    const afterStaleError = workflowReducer(state, {
      type: 'site-lookup-failed',
      requestId: 1,
      message: 'Старая ошибка',
    })

    expect(afterStaleError).toBe(state)
    expect(afterStaleError.site.status).toBe('loaded')
    expect(afterStaleError.site.errorMessage).toBeUndefined()
  })

  it('результат последнего запроса принимается', () => {
    let state = workflowReducer(initialWorkflowState, { type: 'select-crm', client: clientA })
    state = workflowReducer(state, { type: 'change-site-id', value: '3587' })
    state = workflowReducer(state, { type: 'site-lookup-started', requestId: 2 })
    state = workflowReducer(state, {
      type: 'site-lookup-succeeded',
      requestId: 2,
      siteId: '3587',
      record: { id: '3587', shortName: 'Маша' },
    })

    expect(state.site.status).toBe('loaded')
    expect(isPairCurrent(state)).toBe(true)
    expect(canSave(state)).toBe(false)
  })
})

describe('повторное сохранение той же пары', () => {
  it('новый поиск скрывает прежнее подтверждение и сохраняет защиту от дубля', () => {
    let state = stateWithLoadedPair()
    state = workflowReducer(state, { type: 'link-saved', version: state.version, crmId: clientA.id, siteId: siteRecord.id })
    state = { ...stateWithLoadedPair(), savedPairs: state.savedPairs }
    expect(savedPairMessage(state)).toBeUndefined()
    expect(isPairCurrent(state)).toBe(true)
    expect(savedPairMessage(state)).toBeUndefined()
    expect(isPairAlreadySaved(state)).toBe(true)
    expect(canSave(state)).toBe(false)
  })

  it('после сохранения ту же пару сохранить повторно нельзя', () => {
    let state = stateWithLoadedPair()
    state = workflowReducer(state, { type: 'link-saved', version: state.version, crmId: '1352', siteId: '3586' })

    const repeated = withReadyAssessment({ ...stateWithLoadedPair(), assessment: undefined, savedPairs: state.savedPairs }, 'token')
    expect(isPairAlreadySaved(repeated)).toBe(true)
    expect(canSave(repeated)).toBe(false)
  })

  it('подтверждение показывается только для сохранённой пары', () => {
    let state = stateWithLoadedPair()
    state = workflowReducer(state, { type: 'link-saved', version: state.version, crmId: '1352', siteId: '3586' })

    expect(savedPairMessage(state)).toBe(
      'Готово. Связь сохранена: карточка ребёнка № 1352 в Bitrix и запись на сайте № 3586.',
    )
  })

  it('подтверждение исчезает, когда пара изменилась', () => {
    let state = stateWithLoadedPair()
    state = workflowReducer(state, { type: 'link-saved', version: state.version, crmId: '1352', siteId: '3586' })
    state = workflowReducer(state, { type: 'change-site-id', value: '3587' })

    expect(savedPairMessage(state)).toBeUndefined()
  })

  it('другая пара после сохранения первой сохраняется', () => {
    let state = stateWithLoadedPair()
    state = workflowReducer(state, { type: 'link-saved', version: state.version, crmId: '1352', siteId: '3586' })
    state = workflowReducer(state, { type: 'change-site-id', value: '3587' })
    state = workflowReducer(state, { type: 'site-lookup-started', requestId: 2 })
    state = workflowReducer(state, {
      type: 'site-lookup-succeeded',
      requestId: 2,
      siteId: '3587',
      record: { id: '3587', shortName: 'Маша' },
    })

    state = workflowReducer(state, { type: 'select-crm', client: clientC })
    expect(saveRequest(state, 0)).toBeUndefined()
    expect(saveRequest(withReadyAssessment(state, 'token'), 0)).toEqual({
      crm_id: clientC.id, site_id: '3587', assessment_token: 'token',
    })
  })
})


describe('токен и причина подтверждения', () => {
  const expiry = 300_000
  const expires_at = new Date(expiry).toISOString()
  const assessedPair = {
    ...stateWithLoadedPair(),
    assessment: { status: 'requires_confirmation', result: { token: 'token', expires_at } },
    confirmed: true,
  } satisfies WorkflowState

  it.each(['ready', 'requires_confirmation'] as const)('проверяет токен и срок для %s', (status) => {
    const assessment = { status, result: { token: 'token', expires_at } } satisfies PairAssessment
    const state = { ...assessedPair, assessment }
    expect(assessmentExpiry(assessment)).toBe(expiry)
    expect(saveRequest(state, expiry - 1)).toEqual({
      crm_id: clientA.id, site_id: siteRecord.id, assessment_token: 'token',
      ...(status === 'requires_confirmation' && { confirmed: true }),
    })
    expect(saveRequest(state, expiry)).toBeUndefined()
    for (const token of [undefined, null, '', '  ']) {
      const invalid = { status, result: { expires_at, ...(token !== undefined && { token }) } }
      expect(assessmentExpiry(invalid)).toBeUndefined()
      expect(saveRequest({ ...state, assessment: invalid }, 0)).toBeUndefined()
    }
  })

  it.each([null, '2030-01-01', '2030-02-30T00:00:00Z', '2030-01-01T00:00:00+00:60'])('отклоняет некорректный срок %s', (expires_at) => {
    expect(assessmentExpiry({ status: 'ready', result: { token: 'token', expires_at } })).toBeUndefined()
  })

  it('принимает дату с допустимым смещением и долями секунды', () => {
    expect(assessmentExpiry({ status: 'ready', result: { token: 'token', expires_at: '1970-01-01T03:05:00.000+03:00' } })).toBe(expiry)
    expect(assessmentExpiry({ status: 'blocked', result: { token: 'token', expires_at } })).toBeUndefined()
  })

  it.each([
    ['', {}],
    [' \t ', {}],
    ['  Сверено ', { reason: 'Сверено' }],
    [' ' + '🙂'.repeat(1000) + ' ', { reason: '🙂'.repeat(1000) }],
  ])('собирает подтверждение с допустимой причиной %#', (reason, expected) => {
    expect(saveRequest({ ...assessedPair, reason }, 0)).toEqual({
      crm_id: clientA.id, site_id: siteRecord.id, assessment_token: 'token', confirmed: true, ...expected,
    })
  })

  it('отклоняет отсутствие отметки, слишком длинную причину и NUL', () => {
    expect(saveRequest({ ...assessedPair, confirmed: false }, 0)).toBeUndefined()
    expect(saveRequest({ ...assessedPair, reason: ' ' + '🙂'.repeat(1001) + ' ' }, 0)).toBeUndefined()
    expect(saveRequest({ ...assessedPair, reason: 'текст\0' }, 0)).toBeUndefined()
  })

  it('сверяет канонический номер сайта без потери точности int64', () => {
    expect(siteRecordMatches('+009223372036854775806', '9223372036854775806')).toBe(true)
    expect(siteRecordMatches('9223372036854775806', '9223372036854775807')).toBe(false)
  })
})

const siteClient = { id: '3586', full_name: 'Ваня Иванов', birthday: '1982-04-15' }
const siteFirstPair: WorkflowState = {
  ...initialWorkflowState,
  selected: clientA,
  siteIdInput: ' +003586 ',
  site: {
    status: 'loaded', requestedId: '+003586',
    result: { site_client: siteClient, candidates: [], search_status: 'completed' },
  },
}

describe('актуальность пары SITE-first', () => {
  it('использует SITE из актуального результата поиска кандидатов', () => {
    expect(currentSiteRecord(siteFirstPair)).toEqual({
      id: siteClient.id, fullName: siteClient.full_name, birthday: siteClient.birthday,
    })
    expect(isPairCurrent(siteFirstPair)).toBe(true)
    expect(isPairCurrent({ ...siteFirstPair, selected: undefined })).toBe(false)
  })

  it('отбрасывает SITE с неподходящим номером или неактуальным запросом', () => {
    const state: WorkflowState = {
      ...siteFirstPair,
      site: { ...siteFirstPair.site, record: siteRecord, result: {
        site_client: { ...siteClient, id: '3587' },
      } },
    }
    expect(currentSiteRecord(state)).toBeUndefined()
    expect(isPairCurrent(state)).toBe(false)
    expect(currentSiteRecord({ ...siteFirstPair, siteIdInput: '3587' })).toBeUndefined()
    expect(currentSiteRecord({ ...siteFirstPair, site: { ...siteFirstPair.site, status: 'loading' } })).toBeUndefined()
  })

  it('сбрасывает оценку при смене CRM, SITE и повторной загрузке SITE', () => {
    const previous = { ...withReadyAssessment(siteFirstPair, 'token'), confirmed: true, reason: 'Сверено' }
    const changedCrm = workflowReducer(previous, { type: 'select-crm', client: clientC })
    expect(isPairCurrent(changedCrm)).toBe(true)
    const changedSite = workflowReducer(previous, { type: 'change-site-id', value: '3587' })
    const reloadedSite = workflowReducer(previous, { type: 'site-lookup-started', requestId: 2 })
    for (const state of [changedSite, reloadedSite]) {
      expect(state.selected).toBeUndefined()
      expect(currentSiteRecord(state)).toBeUndefined()
      expect(isPairCurrent(state)).toBe(false)
    }
    for (const state of [changedCrm, changedSite, reloadedSite]) {
      expect(state.assessment).toBeUndefined()
      expect(state.version).toBe(previous.version + 1)
      expect(state.confirmed).toBe(false)
      expect(state.reason).toBe('')
    }
  })
})


describe('пара после сбоя автопоиска', () => {
  const loaded: WorkflowState = {
    ...siteFirstPair, selected: undefined,
    site: { status: 'loaded', requestedId: '+003586', requestId: 1, siteClient, candidateError: automaticSearchError },
  }

  it('использует проверенный siteClient и отклоняет record с чужим ID', () => {
    expect(currentSiteRecord(loaded)).toEqual({ id: siteClient.id, fullName: siteClient.full_name, birthday: siteClient.birthday })
    const foreignRecord: WorkflowState = {
      ...loaded, selected: clientA,
      site: { status: 'loaded', requestedId: '+003586', record: { ...siteRecord, id: '3587' } },
    }
    expect(currentSiteRecord(foreignRecord)).toBeUndefined()
    expect(isPairCurrent(foreignRecord)).toBe(false)
    expect(currentSiteRecord({ ...loaded, site: { ...foreignRecord.site, record: siteRecord } })).toEqual(siteRecord)
  })

  it.each([
    { type: 'change-site-id', value: '3587' },
    { type: 'site-lookup-started', requestId: 3 },
    { type: 'manual-query-changed', query: 'Королёв' },
  ] as const)('инвалидирует выбранную пару при $type и игнорирует старые ответы', (action) => {
    const typed = workflowReducer(loaded, { type: 'manual-query-changed', query: 'Иванов' })
    const searching = workflowReducer(typed, { type: 'manual-search-started', requestId: 2 })
    const found = workflowReducer(searching, { type: 'manual-search-succeeded', requestId: 2, candidates: [], searchStatus: 'completed' })
    const selected = workflowReducer(found, { type: 'select-crm', client: clientA })
    const assessed = withReadyAssessment(selected, 'token')
    const previous = { ...assessed, confirmed: true, reason: 'Сверено' }
    expect(canSave(previous)).toBe(true)
    const reset = workflowReducer(previous, action)
    expect(reset).toMatchObject({
      selected: undefined, choosingCrm: false, assessment: undefined,
      confirmed: false, reason: '', version: previous.version + 1,
    })
    expect(canSave(reset)).toBe(false)
    expect(workflowReducer(reset, { type: 'manual-search-succeeded', requestId: 2, candidates: [], searchStatus: 'completed' })).toBe(reset)
    expect(workflowReducer(reset, {
      type: 'site-candidates-finished', requestId: 1, outcome: { siteClient, candidateError },
    })).toBe(reset)
    const reselected = workflowReducer({ ...reset, site: loaded.site, siteIdInput: loaded.siteIdInput }, {
      type: 'select-crm', client: clientA,
    })
    expect(workflowReducer(reselected, {
      type: 'assessment-finished', version: previous.version, now: 0,
      assessment: { status: 'ready', result: { status: 'ready', token: 'old', expires_at: '2030-01-01T00:00:00Z' } },
    })).toBe(reselected)
  })
})

describe('ответ сохранения', () => {
  const pair = { crmId: clientA.id, siteId: siteRecord.id }

  it('201 для текущей версии возвращает старт и оставляет подтверждение', () => {
    const previous = { ...withReadyAssessment(siteFirstPair, 'token'), confirmed: true, reason: 'Сверено', saveError: 'Ошибка' }
    const state = workflowReducer(previous, { type: 'link-saved', version: previous.version, ...pair })
    expect(state).toEqual({
      ...initialWorkflowState, version: previous.version + 1,
      savedPairs: [pair], savedConfirmation: pair,
    })
  })

  it('201 для прежней версии добавляет запись один раз и сохраняет экран', () => {
    const current = { ...siteFirstPair, selected: clientC, version: 2, confirmed: true, reason: 'Текущий комментарий' }
    const success = { type: 'link-saved', version: 1, ...pair } as const
    const state = workflowReducer(current, success)
    expect(state).toEqual({ ...current, savedPairs: [pair] })
    expect(workflowReducer(state, success)).toEqual(state)
  })

  it.each([undefined, 'Срок проверки истёк. Проверяем пару ещё раз.'])('поздний отказ не сбрасывает новую пару (notice=%s)', (notice) => {
    const current = { ...siteFirstPair, selected: clientC, version: 2, confirmed: true, reason: 'Текущий комментарий' }
    const failure = {
      type: 'link-save-failed', version: 1, ...pair, message: 'Ошибка',
      ...(notice && { reassessmentNotice: notice }),
    } as const
    const state = workflowReducer(current, failure)
    expect(state).toEqual({ ...current, previousSaveFailures: [pair] })
    expect(workflowReducer(state, failure)).toBe(state)
    expect(workflowReducer(state, { type: 'dismiss-previous-save-failure', ...pair })).toEqual(current)
    expect(workflowReducer(state, { type: 'link-saved', version: 1, ...pair })).toEqual({ ...current, savedPairs: [pair] })
  })
})

describe('открытое дело', () => {
  it('переносит данные дела в рабочий сценарий без выбора карточки', () => {
    const detail = caseDetail({ revision: 4 })
    const state = workflowReducer(initialWorkflowState, { type: 'case-opened', detail })

    expect(state.siteIdInput).toBe(siteClientB.id)
    expect(state.site).toEqual({ status: 'loaded', requestedId: siteClientB.id, siteClient: siteClientB })
    expect(currentSiteRecord(state)).toEqual({
      id: siteClientB.id, fullName: siteClientB.full_name, birthday: siteClientB.birthday,
    })
    expect(state.openedCase).toEqual(mapMatchingCaseDetail(detail))
    expect(state.openedCase).toMatchObject({
      siteId: siteClientB.id, state: 'needs_review', revision: 4, siteAvailable: true,
    })
    expect(state.selected).toBeUndefined()
    expect(state.assessment).toBeUndefined()
  })

  it('отмечает недоступность записи сайта и сохраняет кандидатов', () => {
    const detail = caseDetail({ site: null, candidates: [{ crm_id: crmClientA.id, crm: crmClientA }] })
    const state = workflowReducer(initialWorkflowState, { type: 'case-opened', detail })

    expect(state.openedCase?.siteAvailable).toBe(false)
    expect(state.site).toMatchObject({ status: 'failed' })
    expect(currentSiteRecord(state)).toBeUndefined()
    expect(mapMatchingCaseDetail(detail).candidates).toEqual([{ crm_id: crmClientA.id, crm: crmClientA }])
  })

  it('сохраняет прежние пары и сообщения о прежних отказах при открытии дела', () => {
    const previous: WorkflowState = {
      ...stateWithLoadedPair(),
      savedPairs: [{ crmId: clientC.id, siteId: siteRecord.id }],
      previousSaveFailures: [{ crmId: clientC.id, siteId: siteRecord.id }],
    }
    const state = workflowReducer(previous, { type: 'case-opened', detail: caseDetail() })

    expect(state.savedPairs).toEqual([{ crmId: clientC.id, siteId: siteRecord.id }])
    expect(state.previousSaveFailures).toEqual([{ crmId: clientC.id, siteId: siteRecord.id }])
    expect(state.confirmed).toBe(false)
  })

  it('обновляет только то же открытое дело', () => {
    const opened = workflowReducer(initialWorkflowState, { type: 'case-opened', detail: caseDetail() })
    const updated = workflowReducer(opened, {
      type: 'case-updated', detail: caseDetail({ revision: 5, state: 'no_candidates', allowed_actions: [] }),
    })
    expect(updated.openedCase).toMatchObject({ revision: 5, state: 'no_candidates', allowedActions: [] })

    const foreign = { ...updated, openedCase: { ...updated.openedCase!, siteId: '9999' } }
    expect(workflowReducer(foreign, { type: 'case-updated', detail: caseDetail({ revision: 6 }) })).toBe(foreign)
  })

  it('сохраняет дело при ручном поиске и сбрасывает при смене записи или сохранении', () => {
    const opened = workflowReducer(initialWorkflowState, { type: 'case-opened', detail: caseDetail() })
    const typed = workflowReducer(opened, { type: 'manual-query-changed', query: 'Иванов' })
    expect(typed.openedCase).toEqual(opened.openedCase)
    expect(workflowReducer(typed, { type: 'manual-cleared' }).openedCase).toEqual(opened.openedCase)
    expect(workflowReducer(opened, { type: 'change-site-id', value: ` ${siteClientB.id} ` }).openedCase).toEqual(opened.openedCase)
    expect(workflowReducer(opened, { type: 'change-site-id', value: '3587' }).openedCase).toBeUndefined()
    expect(workflowReducer(opened, { type: 'site-lookup-started', requestId: 3 }).openedCase).toBeUndefined()
    const saved = workflowReducer(opened, {
      type: 'link-saved', version: opened.version, crmId: crmClientA.id, siteId: siteClientB.id,
    })
    expect(saved.openedCase).toBeUndefined()
  })

  it('блокирует повторное сохранение связанной пары из открытого дела', () => {
    const linked = workflowReducer(initialWorkflowState, {
      type: 'case-opened',
      detail: caseDetail({ state: 'linked', allowed_actions: [], linked_crm_id: crmClientA.id }),
    })
    const selected = workflowReducer(linked, { type: 'select-crm', client: clientA })
    expect(isPairAlreadySaved(selected)).toBe(true)
    expect(saveRequest(withReadyAssessment(selected, 'token'), 0)).toBeUndefined()

    const other = workflowReducer(linked, { type: 'select-crm', client: clientC })
    expect(isPairAlreadySaved(other)).toBe(false)
  })
})

describe('полнота ручной выдачи', () => {
  it.each([
    ['completed', undefined, [crmClientA]],
    ['partial', 'page_budget_exceeded', [crmClientA]],
    ['partial', 'page_budget_exceeded', []],
    ['partial', 'read_failed', [crmClientA]],
    ['partial', 'read_failed', []],
  ] as const)('хранит %s отдельно от состояния запроса и сбрасывает при смене выдачи', (searchStatus, searchReason, candidates) => {
    const typed = workflowReducer(siteFirstPair, { type: 'manual-query-changed', query: 'Иванов' })
    const searching = workflowReducer(typed, { type: 'manual-search-started', requestId: 10 })
    const success: WorkflowAction = {
      type: 'manual-search-succeeded', requestId: 10, candidates: [...candidates], searchStatus, searchReason,
    }
    const loaded = workflowReducer(searching, success)
    expect(loaded.manual).toMatchObject({ status: 'loaded', candidates, searchStatus, searchReason })

    for (const action of [
      { type: 'manual-search-started', requestId: 11 },
      { type: 'manual-query-changed', query: 'Петров' },
      { type: 'manual-cleared' },
    ] as const) {
      const reset = workflowReducer(loaded, action)
      expect(reset.manual.candidates).toEqual([])
      expect(reset.manual.searchStatus).toBeUndefined()
      expect(reset.manual.searchReason).toBeUndefined()
      expect(workflowReducer(reset, success)).toBe(reset)
    }

    const retry = workflowReducer(loaded, { type: 'manual-search-started', requestId: 11 })
    const failed = workflowReducer(retry, { type: 'manual-search-failed', requestId: 11, message: 'Повторите поиск' })
    expect(failed.manual).toMatchObject({ status: 'failed', candidates: [] })
    expect(failed.manual.searchStatus).toBeUndefined()
    expect(failed.manual.searchReason).toBeUndefined()
  })
})

describe('исправление и отмена сохранённой связи', () => {
  const replacementTarget = { linkId: 'link-old', crmId: clientA.id, siteId: siteRecord.id }

  function replacementState(overrides: Partial<WorkflowState> = {}): WorkflowState {
    let state = workflowReducer(initialWorkflowState, {
      type: 'replacement-started', target: replacementTarget, requestId: 1,
    })
    state = workflowReducer(state, {
      type: 'site-lookup-succeeded', requestId: 1, siteId: siteRecord.id, record: siteRecord,
    })
    state = workflowReducer(state, { type: 'select-crm', client: clientC })
    state = workflowReducer(state, {
      type: 'assessment-finished', now: 0, version: state.version,
      assessment: { status: 'ready', result: { status: 'ready', token: 'replace-token', expires_at: '2030-01-01T00:00:00Z' } },
    })
    return { ...state, ...overrides }
  }

  it('проверяет комментарий к исправлению на границах 1000/1001 и NUL', () => {
    expect(correctionCommentError('')).toBeUndefined()
    expect(correctionCommentError('  ' + 'я'.repeat(1000) + '  ')).toBeUndefined()
    expect(correctionCommentError('я'.repeat(1001))).toBe('Сократите комментарий до 1000 символов.')
    expect(correctionCommentError('текст\0')).toBe('Удалите недопустимый символ из комментария.')
  })

  it('передаёт в замену пару, токен, подтверждение, причину и необязательный комментарий', () => {
    const state = replacementState()
    expect(isReplacementSamePair(state)).toBe(false)
    expect(replacementReadyForConfirmation(state)).toBe(true)
    expect(prepareReplaceRequest(state)).toEqual({
      id: 'link-old',
      body: { crm_id: clientC.id, site_id: siteRecord.id, assessment_token: 'replace-token', comment: null },
    })
    expect(prepareReplaceRequest({ ...state, replacementComment: '  Ошибочная карточка  ' })).toEqual({
      id: 'link-old',
      body: {
        crm_id: clientC.id, site_id: siteRecord.id, assessment_token: 'replace-token',
        comment: 'Ошибочная карточка',
      },
    })
    expect(prepareReplaceRequest({ ...state, replacementComment: 'я'.repeat(1001) })).toBeUndefined()
    expect(prepareReplaceRequest({ ...state, replacementComment: 'x\0' })).toBeUndefined()
  })

  it('требует подтверждение и причину для пары, которая требует подтверждения', () => {
    const base = {
      ...replacementState(),
      assessment: {
        status: 'requires_confirmation',
        result: { status: 'requires_confirmation', token: 'confirm-token', expires_at: '2030-01-01T00:00:00Z' },
      },
    } satisfies WorkflowState
    expect(replacementReadyForConfirmation(base)).toBe(false)
    expect(prepareReplaceRequest(base)).toBeUndefined()
    expect(replacementReadyForConfirmation({ ...base, confirmed: true })).toBe(true)
    expect(prepareReplaceRequest({ ...base, confirmed: true })).toEqual({
      id: 'link-old',
      body: { crm_id: clientC.id, site_id: siteRecord.id, assessment_token: 'confirm-token', comment: null, confirmed: true },
    })
    expect(prepareReplaceRequest({ ...base, confirmed: true, reason: '  Сверено вручную  ' })).toEqual({
      id: 'link-old',
      body: {
        crm_id: clientC.id, site_id: siteRecord.id, assessment_token: 'confirm-token',
        comment: null, confirmed: true, reason: 'Сверено вручную',
      },
    })
    expect(replacementReadyForConfirmation({ ...base, confirmed: true, reason: 'я'.repeat(1001) })).toBe(false)
    expect(prepareReplaceRequest({ ...base, confirmed: true, reason: 'x\0' })).toBeUndefined()
  })

  it('блокирует замену той же парой, уже сохранённой парой и без оценки', () => {
    const base = replacementState()
    const samePair = replacementState({ selected: clientA })
    expect(isReplacementSamePair(samePair)).toBe(true)
    expect(replacementReadyForConfirmation(samePair)).toBe(false)
    expect(prepareReplaceRequest(samePair)).toBeUndefined()

    const alreadySaved = replacementState({
      savedPairs: [{ crmId: clientC.id, siteId: siteRecord.id }],
    })
    expect(replacementReadyForConfirmation(alreadySaved)).toBe(false)
    expect(prepareReplaceRequest(alreadySaved)).toBeUndefined()

    expect(replacementReadyForConfirmation({ ...base, assessment: undefined })).toBe(false)
    expect(replacementReadyForConfirmation({ ...base, assessment: { status: 'failed', message: 'Ошибка' } })).toBe(false)
    expect(replacementReadyForConfirmation({ ...base, replacement: undefined })).toBe(false)
    expect(isReplacementSamePair({ ...base, replacement: undefined })).toBe(false)
  })

  it('начинает замену, очищает прежнюю работу и сбрасывает её при отмене', () => {
    const opened = workflowReducer(initialWorkflowState, { type: 'case-opened', detail: caseDetail() })
    const started = workflowReducer({
      ...opened, correctionNotice: 'Прежнее уведомление',
    }, { type: 'replacement-started', target: replacementTarget, requestId: 7 })
    expect(started.replacement).toEqual(replacementTarget)
    expect(started.replacementComment).toBe('')
    expect(started.correctionNotice).toBeUndefined()
    expect(started.siteIdInput).toBe(replacementTarget.siteId)
    expect(started.site).toEqual({ status: 'loading', requestedId: replacementTarget.siteId, requestId: 7 })
    expect(started.openedCase).toBeUndefined()
    expect(started.selected).toBeUndefined()
    expect(started.assessment).toBeUndefined()
    expect(started.version).toBe(opened.version + 1)

    const withComment = workflowReducer(started, { type: 'set-replacement-comment', value: '  Черновик  ' })
    expect(withComment.replacementComment).toBe('  Черновик  ')
    const cancelled = workflowReducer(
      { ...withComment, correctionNotice: 'Уведомление' },
      { type: 'cancel-replacement' },
    )
    expect(cancelled.replacement).toBeUndefined()
    expect(cancelled.replacementComment).toBe('')
    expect(cancelled.correctionNotice).toBeUndefined()
    expect(cancelled.version).toBe(withComment.version + 1)
  })

  it('после успешной замены убирает прежнюю пару и сохраняет новую', () => {
    const state = replacementState({
      savedPairs: [{ crmId: clientA.id, siteId: siteRecord.id }, { crmId: '9999', siteId: '3587' }],
      replacementComment: 'Ошибочная карточка',
    })
    const replaced = workflowReducer(state, {
      type: 'link-replaced', version: state.version,
      oldCrmId: clientA.id, oldSiteId: siteRecord.id, crmId: clientC.id, siteId: siteRecord.id,
    })
    expect(replaced.replacement).toBeUndefined()
    expect(replaced.replacementComment).toBe('')
    expect(replaced.savedPairs).toEqual([
      { crmId: '9999', siteId: '3587' },
      { crmId: clientC.id, siteId: siteRecord.id },
    ])
    expect(replaced.version).toBe(state.version)
  })

  it('поздняя замена не сбрасывает новую работу, но обновляет сохранённые пары', () => {
    const state = replacementState({ version: 5 })
    const stale = workflowReducer(state, {
      type: 'link-replaced', version: 4,
      oldCrmId: clientA.id, oldSiteId: siteRecord.id, crmId: clientC.id, siteId: siteRecord.id,
    })
    expect(stale.replacement).toEqual(state.replacement)
    expect(stale.savedPairs).toEqual([{ crmId: clientC.id, siteId: siteRecord.id }])
  })

  it('ошибка замены сохраняет выбранную пару и комментарий, а при устаревшей версии не меняет состояние', () => {
    const state = replacementState({ replacementComment: 'Ошибочная карточка' })
    const failed = workflowReducer(state, {
      type: 'replacement-failed', version: state.version, message: 'Данные временно недоступны.',
    })
    expect(failed).toEqual({ ...state, saveError: 'Данные временно недоступны.' })
    expect(workflowReducer(state, {
      type: 'replacement-failed', version: state.version - 1, message: 'Поздняя ошибка',
    })).toBe(state)

    const reassessing = workflowReducer(state, {
      type: 'replacement-failed', version: state.version, message: 'Срок проверки истёк.',
      reassessmentNotice: 'Срок проверки истёк. Проверяем пару ещё раз.',
    })
    expect(reassessing.assessment).toBeUndefined()
    expect(reassessing.saveError).toBe('Срок проверки истёк.')
    expect(reassessing.reassessmentNotice).toBe('Срок проверки истёк. Проверяем пару ещё раз.')
    expect(reassessing.replacement).toEqual(state.replacement)
    expect(reassessing.replacementComment).toBe('Ошибочная карточка')
    expect(reassessing.version).toBe(state.version + 1)
  })

  it('отмена связи переводит открытое связанное дело в ручную проверку и убирает пару', () => {
    const linked = workflowReducer(initialWorkflowState, {
      type: 'case-opened',
      detail: caseDetail({
        state: 'linked', allowed_actions: [], linked_crm_id: crmClientA.id,
        linked_link_id: 'link-old', manual_only: false,
      }),
    })
    const state: WorkflowState = {
      ...linked,
      savedPairs: [{ crmId: crmClientA.id, siteId: siteClientB.id }],
      savedConfirmation: { crmId: crmClientA.id, siteId: siteClientB.id },
    }
    const revoked = workflowReducer(state, { type: 'link-revoked', crmId: crmClientA.id, siteId: siteClientB.id })
    expect(revoked.openedCase).toMatchObject({
      state: 'needs_review', reasonCode: 'link_revoked', manualOnly: true,
      linkedCrmId: undefined, linkedLinkId: undefined,
    })
    expect(revoked.savedPairs).toEqual([])
    expect(revoked.savedConfirmation).toBeUndefined()

    const foreign = workflowReducer(state, { type: 'link-revoked', crmId: clientC.id, siteId: siteClientB.id })
    expect(foreign.openedCase).toEqual(state.openedCase)
    expect(foreign.savedPairs).toEqual(state.savedPairs)
  })

  it('переносит причину дела и сохраняет пару из существующей связи один раз', () => {
    const detail = caseDetail({
      state: 'needs_review', reason_code: 'link_revoked', manual_only: true, linked_crm_id: null,
    })
    expect(mapMatchingCaseDetail(detail)).toMatchObject({
      state: 'needs_review', reasonCode: 'link_revoked', manualOnly: true, linkedCrmId: undefined,
    })
    expect(mapMatchingCaseDetail(caseDetail()).reasonCode).toBeUndefined()

    const pair = { crmId: clientA.id, siteId: siteRecord.id }
    let state = workflowReducer(initialWorkflowState, {
      type: 'set-existing-link-notice', message: 'Эта пара уже сохранена.', pair,
    })
    expect(state.existingLinkNotice).toBe('Эта пара уже сохранена.')
    expect(state.savedPairs).toEqual([pair])
    state = workflowReducer(state, {
      type: 'set-existing-link-notice', message: 'Снова та же пара.', pair,
    })
    expect(state.savedPairs).toEqual([pair])

    const reset = workflowReducer(state, { type: 'select-crm', client: clientC })
    expect(reset.existingLinkNotice).toBeUndefined()
    expect(reset.savedPairs).toEqual([pair])

    const started = workflowReducer({
      ...state, saveError: 'Ошибка', correctionNotice: 'Уведомление',
    }, { type: 'link-save-started' })
    expect(started.existingLinkNotice).toBeUndefined()
    expect(started.correctionNotice).toBeUndefined()
    expect(started.saveError).toBeUndefined()
  })

  it('снимает устаревшее уведомление исправления действием clear-save-error', () => {
    const state = { ...replacementState(), saveError: 'Ошибка' }
    const cleared = workflowReducer(state, { type: 'clear-save-error' })
    expect(cleared.saveError).toBeUndefined()
    expect(cleared.replacement).toEqual(state.replacement)
  })
})
