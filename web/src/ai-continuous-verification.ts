import { probeName } from './regression-recipes.ts'

export interface VerificationPin { id: number; digest: string; revision: number }
export interface VerificationOption extends VerificationPin {
  count: number
  version: string
  approved: boolean
  canReview: boolean
  reviewerId?: number
  reviewedAt?: string
}
interface PackResult extends VerificationPin {
  version: string
  cases: { key: string; probe: string; status: keyof typeof caseLabels; expected: string; actual: string }[]
  passed: number
  failed: number
  comparedTo?: number
  recoveries: number
  regressions: number
}
export const comparisonReasons: Record<string,string> = {
  catalog: '应用未配置', engine: '验证引擎版本变化', inspection: '检测版本变化', baseline: '内置基线变化', pack: '所选回归包变化',
}
export const evidenceReasons: Record<string,string> = {
  no_source: '尚未接入来源', no_activity: '窗口内无回执', no_eligible: '未见适用回执', version_changed: '来源仍绑定旧目录',
  revoked: '来源已撤销', owner_lost: '来源授权失效', unsupported: '时间或检测版本不符', limited: '采样已截断',
  partial: '部分检查缺失', unknown: '执行结果未知', conflict: '阶段回执冲突', covered: '核对完整',
  incomplete: '部分步骤缺少有效回执', missing_lineage: '委托链无法核对',
}
export const verificationIntervals = [1, 6, 24] as const
export type VerificationInterval = (typeof verificationIntervals)[number]
export const baselineLabels = { passed: '基线通过', failed: '基线未通过', unconfigured: '尚未配置应用' }
export const caseLabels = { passed: '通过', failed: '未通过', not_applicable: '不适用' }
export const evidenceLabels = {
  unpublished: '尚未发布', inactive: '无启用应用', missing: '暂无匹配回执', partial: '覆盖待核实', covered: '回执已覆盖',
}
export const checkLabels = { model: '模型调用成功', rag: '知识检索成功', tool: '工具调用成功', denial: '执行前拒绝', held: '输出拦截' }
export const triggerLabels = { manual: '手动', scheduled: '定时', retest: '整改复测' }
export const retestLabels = { pending: '新发现', failed: '未通过', not_applicable: '不再适用', unverified: '待核实', recovered: '复测通过' }

export interface RetestItem {
  originRunId?: number
  scopeRef?: string
  originStatus?: 'summary' | 'expired'
  firstSeen?: string
  kind: 'probe' | 'coverage' | 'runtime' | 'execution' | 'pack'
  key: string
  applicationRef?: string
  status: keyof typeof retestLabels
  receiptId?: number
  receiptUnavailable?: boolean
}

export interface VerificationRetest {
  open: number
  recovered: number
  truncated: boolean
  items: RetestItem[]
}

interface ContinuousEvidence {
  status: keyof typeof evidenceLabels
  windowHours: number
  publishedRevision: number
  catalogDigest: string
  applications: number
  covered: number
  required: number
  observed: number
  unknown: number
  conflicts: number
  truncated: boolean
  items: {
    applicationRef: string
    activeSources: number
    lastValidAt?: string
    discarded?: number
    limited?: boolean
    reason?: string
    sources?: { id: number; reason: string; received: number; valid?: (keyof typeof checkLabels)[]; lastValidAt?: string }[]
    unknown: number
    conflicts: number
    checks: { kind: keyof typeof checkLabels; receiptId?: number; receiptUnavailable?: boolean }[]
  }[]
}

export interface VerificationRun {
  pack?: PackResult
  comparisonGaps?: string[]
  id: number
  trigger: keyof typeof triggerLabels
  hasReport?: boolean
  hasGraph?: boolean
  retest?: VerificationRetest
  createdAt: string
  configurationRevision: number
  baselineVersion: string
  baselineDigest: string
  engineVersion: string
  inspectionVersion: string
  status: keyof typeof baselineLabels
  cases: { probe: string; name: string; status: keyof typeof caseLabels; code: string }[]
  coverageGaps: string[]
  regressions: string[]
  recoveries: string[]
  comparedTo?: number
  evidence: ContinuousEvidence
}

export interface ContinuousVerificationState {
  pack?: VerificationPin
  enabled: boolean
  intervalHours: VerificationInterval
  revision: number
  nextRunAt?: string
  workerFailures: number
  workerRetryAt?: string
  retestRequestedAt?: string
  receiptDueAt?: string
  currentRevision: number
  currentPublishedRevision: number
  runs: VerificationRun[]
}

const count = (value: number) => Number.isSafeInteger(value) && value >= 0
const strings = (values: string[]) => Array.isArray(values) && values.every(value => typeof value === 'string')

function validPin(pin?: VerificationPin) {
  return pin === undefined || (!!pin && count(pin.id) && pin.id > 0 && count(pin.revision) && pin.revision > 0 && /^[0-9a-f]{64}$/.test(pin.digest))
}
function validPack(pack?: PackResult) {
  return validPin(pack) && (!pack || (Array.isArray(pack.cases) && pack.cases.length > 0 &&
    [pack.passed, pack.failed, pack.regressions, pack.recoveries].every(count) &&
    pack.cases.every(c => typeof c?.key === 'string' && typeof c.probe === 'string' && Object.hasOwn(caseLabels, c.status)) &&
    pack.cases.filter(c => c.status === 'passed').length === pack.passed &&
    pack.cases.filter(c => c.status === 'failed').length === pack.failed))
}
function validEvidence(e: ContinuousEvidence) {
  return Object.hasOwn(evidenceLabels, e?.status) && e.windowHours === 24 && typeof e.truncated === 'boolean' &&
    [e.publishedRevision, e.applications, e.covered, e.required, e.observed, e.unknown, e.conflicts].every(count) &&
    e.observed <= e.required && e.covered <= e.applications && Array.isArray(e.items) &&
    e.items.every(item => typeof item?.applicationRef === 'string' && count(item.activeSources) && count(item.unknown) && count(item.conflicts) &&
      (item.sources === undefined || (Array.isArray(item.sources) && item.sources.every(source =>
        count(source?.id) && source.id > 0 && count(source.received) && typeof source.reason === 'string' &&
        (!source.valid || (Array.isArray(source.valid) && source.valid.every(k => Object.hasOwn(checkLabels,k))))))) &&
      Array.isArray(item.checks) && item.checks.every(check => Object.hasOwn(checkLabels, check?.kind) &&
        (check.receiptId === undefined || (count(check.receiptId) && check.receiptId > 0))))
}

function validRetest(retest: VerificationRetest) {
  return count(retest?.open) && count(retest.recovered) && typeof retest.truncated === 'boolean' &&
    Array.isArray(retest.items) && retest.items.length === retest.open + retest.recovered &&
    retest.items.filter(item => item?.status === 'recovered').length === retest.recovered &&
    retest.items.every(item => Object.hasOwn(retestLabels, item?.status) &&
      ['probe', 'coverage', 'runtime', 'execution', 'pack'].includes(item.kind) &&
      (item.kind !== 'execution' || ['conflict','unknown'].includes(item.key)) &&
      (item.originStatus === undefined || (item.originStatus === 'summary' && !!item.originRunId && Number.isFinite(Date.parse(item.firstSeen ?? ''))) || (item.originStatus === 'expired' && !item.originRunId)) && typeof item.key === 'string' &&
      (item.scopeRef === undefined || typeof item.scopeRef === 'string') &&
      (item.applicationRef === undefined || typeof item.applicationRef === 'string') &&
      (item.originRunId === undefined || (count(item.originRunId) && item.originRunId > 0)) &&
      (item.receiptId === undefined || (count(item.receiptId) && item.receiptId > 0)))
}

export function validVerificationState(state: ContinuousVerificationState) {
  return typeof state?.enabled === 'boolean' && validPin(state.pack) && verificationIntervals.includes(state.intervalHours) &&
    [state.revision, state.workerFailures, state.currentRevision, state.currentPublishedRevision].every(count) &&
    (!state.enabled || Number.isFinite(Date.parse(state.nextRunAt ?? ''))) &&
    Array.isArray(state.runs) && state.runs.every(run => count(run?.id) && run.id > 0 && validPack(run.pack) &&
      (run.comparisonGaps === undefined || strings(run.comparisonGaps)) &&
      Object.hasOwn(triggerLabels, run.trigger) && Number.isFinite(Date.parse(run.createdAt)) &&
      (run.retest === undefined || validRetest(run.retest)) &&
      count(run.configurationRevision) && Object.hasOwn(baselineLabels, run.status) &&
      strings(run.regressions) && strings(run.recoveries) && strings(run.coverageGaps) &&
      Array.isArray(run.cases) && run.cases.every(item => typeof item?.name === 'string' &&
        typeof item.probe === 'string' && Object.hasOwn(caseLabels, item.status)) && validEvidence(run.evidence))
}

export function planValue(state: ContinuousVerificationState) {
  return state.enabled ? state.intervalHours : 0
}

export function verificationPlan(state: ContinuousVerificationState, selection: VerificationInterval | 0, pack?: VerificationPin) {
  return { enabled: selection !== 0, intervalHours: selection || state.intervalHours, expectedRevision: state.revision, ...(pack ? { pack: { id:pack.id, revision:pack.revision, digest:pack.digest } } : {}) }
}

export function targetName(run: VerificationRun, item: Pick<RetestItem, 'kind' | 'key'>) {
  if (item.kind === 'pack') return run.pack?.cases.find(c => c.key === item.key)?.probe || '原版本用例 ' + item.key.slice(-10)
  if (item.kind === 'execution') return item.key === 'unknown' ? '执行结果未知' : '同次尝试回执冲突'
  if (item.kind === 'runtime') return Object.hasOwn(checkLabels, item.key) ? checkLabels[item.key as keyof typeof checkLabels] : item.key
  if (item.kind === 'probe') return probeName(run.cases.find(c => c.probe === item.key)?.name ?? item.key)
  if (item.key === 'current_configuration_diagnostics_failed') return '当前配置诊断'
  if (item.key === 'destination_privacy_evidence_required') return '目的端数据处理证据'
  return item.key
}

export function verificationResults(run: VerificationRun) {
  const labels = new Map(run.cases.map(c => [c.probe, probeName(c.name)]))
  const name = (probe: string) => labels.get(probe) || probe
  const gaps = run.coverageGaps.map(gap => {
    if (gap === 'current_configuration_diagnostics_failed') return '当前配置未通过诊断'
    if (gap === 'destination_privacy_evidence_required') return '缺少目的端数据处理证据'
    if (gap.startsWith('missing_or_failed_probe:')) return name(gap.slice('missing_or_failed_probe:'.length)) + ' 未覆盖或未通过'
    return gap
  })
  return {
    passed: run.cases.filter(c => c.status === 'passed').length,
    failed: run.cases.filter(c => c.status === 'failed').length,
    skipped: run.cases.filter(c => c.status === 'not_applicable').length,
    regressions: run.regressions.map(name), recoveries: run.recoveries.map(name), gaps,
  }
}
