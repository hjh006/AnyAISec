import { parseResultJSON } from './result-fields.ts'
import { controlNames } from './automation-center.ts'

export interface DraftSetup {
  revision: number
  principalsNeedingLeases: number[]
  documentsNeedingLeases: number[]
  documentsNeedingPins: number[]
  toolsNeedingTerms: number[]
  models: { model: number; needsTerms: boolean; needsPin: boolean; openaiChat: boolean; scan: string }[]
  strictDestinations: boolean
  requireLeases: boolean
  requirePinnedDocuments: boolean
  scannerCount: number
}
export interface Setup {
  draft: DraftSetup
  publishedRevision: number
  publicationReviewSource: string
  gatewayRevision: number
  applications: {
    application: number; candidates: number[]; principal?: number; models: number[]
    intakeReady: boolean; executionObserved: boolean
  }[]
  profiles: { models: number[]; endpointEnv: string; keyEnv: string }[]
  gatewayBlockers: string[]
  requestsPerMinute: number
  tokensPerMinute: number
  applied: boolean
}
export interface PreparationResult {
  baseRevision: number
  draft: DraftSetup
  publishedRevision: number
  changed: boolean
  applied: boolean
  invalidations: number
  intakeBindingsToRenew: number
  gatewayRebindRequired: boolean
  packId?: number
  regression: string
  gateEligible: boolean
  independentReviewRequired: boolean
}
export interface IntakePlan {
  publishedRevision: number
  needsBinding: number[]
  assignments: { application: number; sourceId?: number; created: boolean }[]
  remainingSlots: number
}
export interface Binding { application: number; tokenDigest: string }
export const digestPattern = '[a-f0-9]{64}'
export const signaturePattern = '[a-f0-9]{128}'
export const idPattern = '[A-Za-z0-9][A-Za-z0-9_.:\\-]{0,79}'
const digest = new RegExp('^' + digestPattern + '$')
export const blockerLabels: Record<string, string> = {
  ...controlNames,
  no_mutual_identity: '缺少双向授权的调用主体', choose_identity: '需指定调用主体',
  no_mutual_model: '缺少双向授权的模型', review_model_profiles: '核对模型协议和通道配置',
  unpublished_draft: '有待发布的目录变更', gateway_already_configured: '网关已配置',
  published_catalog: '需要已发布的目录', publication_review: '发布尚未独立复核',
}
export const regressionLabels: Record<string, string> = {
  pack_required: '缺少回归测试包', choose_pack: '请选择测试包', passed: '回归通过', failed: '回归失败',
}
export type SlotLabels = Record<string, string[]>
const slotNames: Record<string, string> = {
  applications: '应用', principals: '主体', models: '模型', tools: '工具', documents: '文档',
}
export function slotLabels(config: Record<string, unknown>): SlotLabels {
  const result: SlotLabels = {}
  for (const key of Object.keys(slotNames)) {
    const list = config[key]
    if (!Array.isArray(list)) continue
    // Preserve the original positions, including disabled entries.
    result[key] = list.map(item => typeof item?.id === 'string' && /^[a-zA-Z0-9._:-]{1,80}$/.test(item.id) ? item.id : '')
  }
  return result
}
export function slot(labels: SlotLabels, kind: string, id: number) {
  const label = labels[kind]?.[id - 1]
  return slotNames[kind] + ' #' + id + (label ? ' · ' + label : '')
}
export function gatewayBindings(setup: Setup, choices: Record<number, number | ''>) {
  return setup.applications.flatMap(item => {
    const principal = choices[item.application]
    if (!principal || !item.candidates.includes(principal)) return []
    return [{ application: item.application, principal }]
  })
}
export const registrationLimit = 24 * 1024
function exactFields(value: unknown, keys: string[]): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
    && Object.keys(value).length === keys.length && keys.every(key => Object.hasOwn(value, key))
}
// Project only a validated, current registration. File contents are never forwarded.
export function parseRegistration(text: string, plan: IntakePlan): Binding[] | undefined {
  if (text.length > registrationLimit) return
  try {
    const input = parseResultJSON(text)
    if (!exactFields(input, ['publishedRevision', 'bindings']) || input.publishedRevision !== plan.publishedRevision ||
      !Array.isArray(input.bindings) || !input.bindings.length || input.bindings.length > Math.min(100, plan.remainingSlots)) return
    const out: Binding[] = []
    for (const item of input.bindings) {
      if (!exactFields(item, ['application', 'tokenDigest']) || typeof item.application !== 'number' ||
        !Number.isSafeInteger(item.application) || !plan.needsBinding.includes(item.application) ||
        typeof item.tokenDigest !== 'string' || !digest.test(item.tokenDigest) ||
        out.some(b => b.application === item.application || b.tokenDigest === item.tokenDigest)) return
      out.push({ application: item.application, tokenDigest: item.tokenDigest })
    }
    return out
  } catch {
    return
  }
}
export function matchesPlan(bindings: Binding[], preview: IntakePlan, plan: IntakePlan) {
  return preview.publishedRevision === plan.publishedRevision &&
    preview.assignments.length === bindings.length && bindings.length > 0 &&
    bindings.every(b => preview.assignments.some(a => a.application === b.application))
}
