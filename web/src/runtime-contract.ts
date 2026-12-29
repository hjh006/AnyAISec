import { hasOnly } from './catalog-results.ts'
import { parseResultJSON, validTimestamp } from './result-fields.ts'

export type Operation = {method: string; routeRef: string; deprecated: boolean}
export type ScanResult = {digest:string;auth:string;sensitive:number;rules:string[]}
export type Review = {engine:'openapi-review-v1';versionRef:string;digest:string;operations:Record<string,ScanResult>}
export type Contract = {review?:Review;keyRef: string; complete: true; operations: Operation[]}
export type ContractRevision = Contract & {sourceId: number; revision: number; active: boolean; updatedAt: string}

const ref = /^[a-f0-9]{32}$/
const methods = new Set(['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS', 'TRACE'])
const operationId = (item: Operation) => item.method + ':' + item.routeRef
export const maxContractBytes = 128 * 1024

function readContract(input: unknown): Contract | undefined {
  if (!hasOnly(input, ['keyRef', 'complete', 'operations', 'review']) || typeof input.keyRef !== 'string' ||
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
  const result:Contract = {keyRef:input.keyRef, complete:true, operations}
  if ('review' in input) {
    const review = readReview(input.review,operations)
    if (!review) return
    result.review = review
  }
  return result
}

export function contractFile(text: string) {
  if (new TextEncoder().encode(text).length > maxContractBytes) return
  try { return readContract(parseResultJSON(text)) } catch { return }
}

export function checkedRevision(value: unknown, id: number): ContractRevision {
  if (hasOnly(value, ['sourceId','revision','active','updatedAt','keyRef','complete','operations','review']) &&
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
      if (old.get(id) !== item.deprecated ||
          JSON.stringify(previous?.review?.operations[id]) !== JSON.stringify(next.review?.operations[id])) changed++
      old.delete(id)
    }
  }
  return {added, removed: old.size, changed, deprecated, changedKey}
}

const digest = /^[a-f0-9]{64}$/
export const contractRules:Record<string,string> = {
  authentication_review:'需复核匿名访问', credential_response:'响应可能包含凭据',
  sensitive_response_auth:'敏感响应鉴权待核对',invalid_security:'鉴权声明无效',
  object_authorization_review:'对象权限待核对',deprecated_operation:'已弃用',
}
export const authModes:Record<string,string> = {
  required:'要求鉴权',anonymous:'允许匿名',unspecified:'未声明鉴权',invalid:'无效鉴权',
}
function readReview(raw:unknown, operations:Operation[]):Review|undefined {
  if (!hasOnly(raw,['engine','digest','versionRef','operations']) || raw.engine!=='openapi-review-v1' ||
      typeof raw.versionRef!=='string' || !digest.test(raw.versionRef) || typeof raw.digest!=='string' || !digest.test(raw.digest) ||
      operations.length>200 || !hasOnly(raw.operations,operations.map(operationId))) return
  const checked:Record<string,ScanResult> = {}
  for (const op of operations) {
    const id = operationId(op)
    const row = raw.operations[id]
    if (!hasOnly(row,['auth','sensitive','digest','rules']) ||
        typeof row.digest!=='string' || !digest.test(row.digest) ||
        typeof row.auth!=='string' || !Object.hasOwn(authModes,row.auth) ||
        typeof row.sensitive!=='number' || !Number.isSafeInteger(row.sensitive) || row.sensitive<0 || row.sensitive>3000 ||
        !Array.isArray(row.rules) || row.rules.length>6 || row.rules.some((r,i,a)=>typeof r!=='string'||!Object.hasOwn(contractRules,r)||i>0&&r<=a[i-1])) return
    const has = (key:string) => (row.rules as string[]).includes(key)
    const sensitive = has('sensitive_response_auth')
    if (has('deprecated_operation')!==op.deprecated || has('invalid_security')!==(row.auth==='invalid') ||
        has('authentication_review')!==(!sensitive && (row.auth==='unspecified'||row.auth==='anonymous')) ||
        sensitive&&row.auth==='required' || (sensitive||has('credential_response'))&&row.sensitive===0) return
    checked[id]={digest:row.digest,auth:row.auth,sensitive:row.sensitive,rules:row.rules}
  }
  return {engine:raw.engine,digest:raw.digest,versionRef:raw.versionRef,operations:checked}
}
