import type { CrmClient, MatchingCase } from '@/api/client'
import type { OpenedCaseState } from '@/lib/workflow'

const stateTexts: Record<MatchingCase['state'], string> = {
  pending: 'Поиск ещё не выполнен',
  retry_wait: 'Поиск не завершён — повторите позже',
  needs_review: 'Нужно выбрать карточку',
  no_candidates: 'Карточки не найдены',
  insufficient_data: 'Недостаточно данных для сравнения',
  search_failed: 'Поиск не завершён — повторите позже',
  linked: 'Связь создана',
}

export function caseStateText(state: string, reasonCode?: string | null): string {
  if (state === 'needs_review' && reasonCode === 'link_revoked') {
    return 'Связь отменена. Проверьте и выберите карточку'
  }
  return Object.hasOwn(stateTexts, state)
    ? stateTexts[state as MatchingCase['state']]
    : 'Состояние дела не распознано'
}

export function caseCandidatesText(count: number): string | undefined {
  return count > 0 ? `Кандидатов: ${count}` : undefined
}

export function isCaseStale(state: MatchingCase['state']): boolean {
  return state === 'pending' || state === 'retry_wait' || state === 'search_failed'
}

export function canRetryCase(item: Pick<MatchingCase, 'allowed_actions'>): boolean {
  return Array.isArray(item.allowed_actions) && item.allowed_actions.includes('retry_search')
}

export function caseCandidateClients(openedCase: OpenedCaseState): CrmClient[] {
  return openedCase.candidates.flatMap(({ crm_id, crm }) => {
    if (!crm) {
      return []
    }
    return [{ ...crm, id: crm.id?.trim() || crm_id }]
  })
}
