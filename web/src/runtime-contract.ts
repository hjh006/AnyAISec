import { hasOnly } from './catalog-results.ts'
import { parseResultJSON, validTimestamp } from './result-fields.ts'

export type Operation = {method: string; routeRef: string; deprecated: boolean}
export type Contract = {keyRef: string; complete: true; operations: Operation[]}
export type ContractRevision = Contract & {sourceId: number; revision: number; active: boolean; updatedAt: string}

const ref = /^[a-f0-9]{32}$/
const methods = new Set(['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS', 'TRACE'])
const operationId = (item: Operation) => item.method + ':' + item.routeRef
export const maxContractBytes = 128 * 1024

function readContract(input: unknown): Contract | undefined {
  if (!hasOnly(input, ['keyRef', 'complete', 'operations']) || typeof input.keyRef !== 'string' ||
      !ref.test(input.keyRef) || input.complete !== true || !Array.isArray(input.operations) ||
      !input.operations.length || input.operations.length > 1000) return
  const seen = new Set<string>()
  const operations: Operation[] = []
  for (const item of input.operations) {
    if (!hasOnly(item, ['method', 'routeRef', 'deprecated']) || typeof item.method !== 'string' ||
        !methods.has(item.method) || typeof item.routeRef !== 'string' || !ref.test(item.routeRef) ||
        typeof item.deprecated !== 'boolean') return
    const row = {method: item.method, routeRef: item.routeRef, deprecated: item.deprecated}
    const id = operationId(row)
    if (seen.has(id)) return
    operations.push(row)
    seen.add(id)
  }
  return {keyRef: input.keyRef, complete: true, operations}
}

export function contractFile(text: string) {
  if (new TextEncoder().encode(text).length > maxContractBytes) return
  try { return readContract(parseResultJSON(text)) } catch { return }
}

export function checkedRevision(value: unknown, id: number): ContractRevision {
  if (hasOnly(value, ['sourceId','revision','active','updatedAt','keyRef','complete','operations']) &&
      value.sourceId === id && typeof value.revision === 'number' && Number.isSafeInteger(value.revision) &&
      value.revision > 0 && typeof value.active === 'boolean' && validTimestamp(value.updatedAt)) {
    const {sourceId, revision, active, updatedAt, ...projection} = value
    const contract = readContract(projection)
    if (contract) return {...contract, sourceId, revision, active, updatedAt}
  }
  throw new Error('返回的契约版本或来源与当前选择不一致。请重新读取。')
}

export function compareContracts(previous: Contract | undefined, next: Contract) {
  const changedKey = !!previous && previous.keyRef !== next.keyRef
  const old = new Map(previous?.operations.map(item => [operationId(item), item.deprecated]))
  let added = 0, changed = 0, deprecated = 0
  for (const item of next.operations) {
    const id = operationId(item)
    if (item.deprecated) deprecated++
    if (changedKey || !old.has(id)) added++
    else {
      if (old.get(id) !== item.deprecated) changed++
      old.delete(id)
    }
  }
  return {added, removed: old.size, changed, deprecated, changedKey}
}
