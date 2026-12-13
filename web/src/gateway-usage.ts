import { InputError } from './api.ts'
export function isRequestReference(value: string) {
  return value === '' || /^(?:(?:call-|group-)?[0-9a-f]{32}|[0-9a-f]{64})$/.test(value)
}

export type Reservation = {
  id: string; applicationId: string; requestId: string; modelId: string
  reservedTokens: number; chargedBoundTokens: number | null; createdAt: string; settledAt: string | null
  state: 'reserved' | 'settled' | 'unknown'
}

export const reservationCount = 25

// The cursor on the server always returns the last id, even for a partial page.
// Use one look-ahead record and keep its id available for the next query.
export function reservationPage(items: Reservation[], after: string) {
  let previous = after
  if (!Array.isArray(items) || items.length > reservationCount + 1) throw new InputError('预留页长度无效')
  for (const item of items) {
    if (!item || typeof item.id !== 'string' || !/^[0-9a-f]{32}$/.test(item.id) ||
        item.id <= previous || item.requestId !== 'call-' + item.id ||
        !['reserved','settled','unknown'].includes(item.state) ||
        !Number.isSafeInteger(item.reservedTokens) || item.reservedTokens < 0 ||
        item.chargedBoundTokens !== null && (!Number.isSafeInteger(item.chargedBoundTokens) || item.chargedBoundTokens < 0)) {
      throw new InputError('预留记录与当前页不符')
    }
    previous = item.id
  }
  const rows = items.slice(0, reservationCount)
  return { rows, next: items.length > reservationCount ? rows.at(-1)!.id : '' }
}
