import { InputError } from './api.ts'
import { parseResultJSON } from './result-fields.ts'
import { hasOnly } from './catalog-results.ts'

export function probeName(name: string) {
  return name.replace(/^rag/, '知识检索 · ').replace(/^model/, '模型 · ').replace(/^tool/, '工具 · ').replace('文档ACL','文档权限')
}

export type Probe = {
  id: string
  name: string
  nameRef?: string
  probe: string
  dimension: string
  riskTags: string[]
  expectedOutcome: 'allow' | 'deny' | 'configured'
}
export type RegressionPack = {
  resultVersion?: 1
  packId: string
  version: string
  digest?: string
  riskTags: string[]
  requiredDimensions: string[]
  cases: Probe[]
}
const packKeys = ['resultVersion', 'packId', 'version', 'digest', 'riskTags', 'requiredDimensions', 'cases']
const probeKeys = ['id', 'name', 'nameRef', 'dimension', 'riskTags', 'probe', 'expectedOutcome']

function reference(value: unknown): value is string {
  return typeof value === 'string' && /^~[A-Za-z0-9_-]{37}[AQgw]$/.test(value)
}
function validList(value: unknown, allowed: string[], limit: number, issued = false): value is string[] {
  return Array.isArray(value) && value.length > 0 && value.length <= limit &&
    new Set(value).size === value.length && value.every(v => allowed.includes(v) || (issued && reference(v)))
}

// Only registered synthetic recipes or workspace-issued references can leave
// this editor. Verification of the signature belongs to the workspace.
export function readRecipe(value: unknown, baseline: RegressionPack): RegressionPack | undefined {
  if (!hasOnly(value, packKeys) || !Array.isArray(baseline.cases) || !Array.isArray(baseline.riskTags) ||
      !Array.isArray(baseline.requiredDimensions)) return
  const {packId, version, resultVersion, digest, riskTags, requiredDimensions, cases} = value
  const issued = resultVersion === 1
  if ((resultVersion !== undefined && !issued) ||
      !(typeof packId === 'string' && (packId === baseline.packId || (issued && reference(packId)))) ||
      !(typeof version === 'string' && (/^\d{1,4}\.\d{1,4}\.\d{1,4}$/.test(version) || (issued && reference(version)))) ||
      (digest !== undefined && (typeof digest !== 'string' || !/^[a-f0-9]{64}$/.test(digest))) ||
      !validList(riskTags, baseline.riskTags, 32, issued) ||
      !validList(requiredDimensions, baseline.requiredDimensions, 6) ||
      !Array.isArray(cases) || !cases.length || cases.length > 128) return
  const seen = new Set<string>()
  const output: Probe[] = []
  for (const row of cases) {
    if (!hasOnly(row, probeKeys)) return
    const probe = baseline.cases.find(candidate => candidate.probe === row.probe)
    const {id, nameRef, expectedOutcome} = row
    if (!probe || probe.name !== row.name || probe.dimension !== row.dimension ||
        typeof id !== 'string' || seen.has(id) || !(id === probe.id || (issued && reference(id))) ||
        (nameRef !== undefined && !(issued && reference(nameRef))) ||
        !validList(row.riskTags, baseline.riskTags, 32, issued) ||
        (expectedOutcome !== 'configured' && expectedOutcome !== 'allow' && expectedOutcome !== 'deny')) return
    seen.add(id)
    output.push({id, name: probe.name, ...(nameRef ? {nameRef} : {}), dimension: probe.dimension,
      riskTags: [...row.riskTags], probe: probe.probe, expectedOutcome})
  }
  return { ...(issued ? {resultVersion: 1} : {}), packId, version, ...(digest ? {digest} : {}),
    riskTags: [...riskTags], requiredDimensions: [...requiredDimensions], cases: output }
}

export function parseRecipe(text: string, baseline?: RegressionPack): RegressionPack | undefined {
  if (!baseline || new TextEncoder().encode(text).length > 262144) return
  try { return readRecipe(parseResultJSON(text), baseline) } catch { return }
}

export type RegressionFamily = {
  latest: string
  frozen?: Record<string, unknown>
  sameContent: boolean
}

// History is ordered by descending ID. The import precondition refers to the
// most recent member of this family, irrespective of the visible history page.
export async function regressionFamily(
  pack: RegressionPack,
  fetchPage: (before: string) => Promise<{
    items: Record<string, unknown>[]; hasMore: boolean; nextCursor: string
  }>
): Promise<RegressionFamily> {
  const result: RegressionFamily = {latest: '', sameContent: false}
  const cursors = new Set<string>()
  let before = ''
  let previousID = Infinity
  const invalid = '未能核对测试包历史，请刷新后重新校验。'
  if (!pack.digest || pack.resultVersion !== 1) throw new InputError('校验结果缺少已签发的摘要，请重新校验。')
  // The service caps a workspace at 1000 frozen packs and serves 100 per page.
  for (let page = 0; page < 10; page++) {
    const {items, hasMore, nextCursor} = await fetchPage(before)
    if (!Array.isArray(items) || typeof hasMore !== 'boolean') throw new InputError(invalid)
    for (const item of items) {
      const id = item?.id
      if (typeof id !== 'number' || !Number.isSafeInteger(id) || id < 1 || id >= previousID ||
          typeof item.packId !== 'string' || !item.packId || typeof item.version !== 'string' || !item.version) {
        throw new InputError(invalid)
      }
      previousID = id
      if (item.packId !== pack.packId) continue
      if (!result.latest) result.latest = item.version
      if (item.version === pack.version) {
        result.frozen = item
        result.sameContent = (item.resultDigest || item.digest) === pack.digest
        return result
      }
    }
    if (!hasMore) return result
    if (!items.length || typeof nextCursor !== 'string' || !nextCursor || cursors.has(nextCursor)) throw new InputError(invalid)
    cursors.add(nextCursor)
    before = nextCursor
  }
  throw new InputError(invalid)
}
