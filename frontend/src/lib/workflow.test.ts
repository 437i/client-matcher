import { describe, expect, it } from 'vitest'

import {
  saveRequest,
  siteRecordMatches,
  currentSiteRecord,
  initialWorkflowState,
  isPairAlreadySaved,
  isPairCurrent,
  savedPairMessage,
  staleNotice,
  workflowReducer,
  type WorkflowState,
} from './workflow'

const clientA = { id: '1352', fullName: 'Иванов Иван', birthday: '1982-04-15', clinic: 'Организация' }
const clientC = { id: '1354', fullName: 'Королёв Пётр', birthday: '2001-09-09', clinic: 'НИИ' }
const siteRecord = { id: '3586', shortName: 'Ваня', lastName: 'Иванов', birthday: '1982-04-15' }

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
    type: 'assessment-finished', version: state.version,
    assessment: { status: 'ready', result: { status: 'ready', token } },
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

  it('изменение номера сохраняет CRM и делает прежнюю запись сайта и оценку недействительными', () => {
    const state = workflowReducer(stateWithLoadedPair(), { type: 'change-site-id', value: '3587' })

    expect(state.selected).toEqual(clientA)
    expect(currentSiteRecord(state)).toBeUndefined()
    expect(state.assessment).toBeUndefined()
    expect(isPairCurrent(state)).toBe(false)
    expect(canSave(state)).toBe(false)
    expect(staleNotice(state)).toContain('Номер изменился')
  })

  it('введение того же номера не сбрасывает запись', () => {
    const state = workflowReducer(stateWithLoadedPair(), { type: 'change-site-id', value: ' 3586 ' })

    expect(isPairCurrent(state)).toBe(true)
    expect(state.assessment?.status).toBe('ready')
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
      type: 'assessment-finished', version: first.version,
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
    state = workflowReducer(state, { type: 'crm-search-started' })
    expect(savedPairMessage(state)).toBeUndefined()

    state = workflowReducer(state, { type: 'select-crm', client: clientA })
    expect(isPairCurrent(state)).toBe(true)
    expect(savedPairMessage(state)).toBeUndefined()
    expect(isPairAlreadySaved(state)).toBe(true)
    expect(canSave(state)).toBe(false)
  })

  it('после сохранения ту же пару сохранить повторно нельзя', () => {
    let state = stateWithLoadedPair()
    state = workflowReducer(state, { type: 'link-saved', version: state.version, crmId: '1352', siteId: '3586' })

    expect(isPairAlreadySaved(state)).toBe(true)
    expect(canSave(state)).toBe(false)
  })

  it('подтверждение показывается только для сохранённой пары', () => {
    let state = stateWithLoadedPair()
    state = workflowReducer(state, { type: 'link-saved', version: state.version, crmId: '1352', siteId: '3586' })

    expect(savedPairMessage(state)).toBe(
      'Готово. Связь сохранена: клиент основной базы № 1352 и запись на сайте № 3586.',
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
    expect(saveRequest(withReadyAssessment(state), 0)).toBeUndefined()
    expect(saveRequest(withReadyAssessment(state, 'token'), 0)).toEqual({
      crm_id: clientC.id, site_id: '3587', assessment_token: 'token',
    })
  })
})


describe('токен и причина подтверждения', () => {
  it('отклоняет просроченный или отсутствующий токен и некорректную причину', () => {
    const expiry = 300_000
    const state: WorkflowState = {
      ...stateWithLoadedPair(),
      assessment: {
        status: 'requires_confirmation',
        result: { token: 'token', expires_at: new Date(expiry).toISOString() },
      },
      confirmed: true,
      reason: 'Сверено',
    }
    expect(saveRequest(state, expiry - 1)).toMatchObject({ assessment_token: 'token' })
    expect(saveRequest(state, expiry)).toBeUndefined()
    expect(saveRequest({ ...state, assessment: { status: 'requires_confirmation', result: {} } }, 0)).toBeUndefined()
    expect(saveRequest({ ...state, reason: ' ' }, 0)).toBeUndefined()
    expect(saveRequest({ ...state, reason: 'я'.repeat(1001) }, 0)).toBeUndefined()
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
    const previous = withReadyAssessment(siteFirstPair)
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
    }
  })
})
