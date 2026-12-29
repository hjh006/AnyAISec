import { investigationModule } from './investigation-module.ts'
import { formatDate } from './api.ts'
import type { DefensePolicy, DefenseProof } from './ai-defense'
import { validTimestamp } from './result-fields.ts'

export const aidrTabs = {
  findings: '风险线索', events: '事件', response: '响应', sources: '接入来源',
}
export const tracewingTabs = {
  cases: '调查记录', checks: '防护核验', findings: '可调查线索', automation: '自动调查',
}
export const sourceLabels = {
  gateway: 'AI 网关', browser: '受管浏览器', coding: 'AI 编程', desktop: '桌面助手',
  edr: 'EDR', xdr: 'XDR', siem: 'SIEM', identity: '身份系统',
}
export const allSourceLabels = { ...sourceLabels, control: '防护核验' }
export const channelLabels = {
  endpoint: '终端（受管浏览器、AI 编程及桌面助手）',
  edr: 'EDR', xdr: 'XDR', siem: 'SIEM', identity: '身份系统',
}
export const controlLabels = {
  control_verified: '单项通过', catalog_unpublished: '目录未发布', draft_pending: '草稿待发布',
  policy_failed: '已发布策略复测异常', identity_gap: '身份授权缺口', tool_gap: '工具绑定缺口',
  knowledge_gap: '知识库授权缺口', model_gap: '模型绑定缺口', receipt_gap: '回执覆盖不足',
  receipt_conflict: '执行结果存疑', gateway_drift: '网关目录版本不一致',
}
export const controlNames = {
  catalog_unpublished: '目录发布', draft_pending: '草稿一致性', policy_failed: '策略基线',
  identity_gap: '身份授权', tool_gap: '工具绑定', knowledge_gap: '知识库授权', model_gap: '模型授权',
  receipt_gap: '执行回执覆盖', gateway_drift: '网关目录一致性',
}
export const eventLabels = {
  ...controlLabels,
  sensitive_read: '读取敏感资料', model: '模型调用', tool: '工具调用', tool_blocked: '工具调用被拒',
  denied: '请求被拒', injection: '注入信号', credential_rebind: '凭据重绑', tool_unknown: '工具执行结果未知',
  allowed: '准入', sensitive_egress: '敏感数据外发信号', output_blocked: '输出被拦截',
  ai_usage: 'AI 使用', process_start: '发现进程', process_stop: '进程消失', policy_block: '来源报告阻断',
  endpoint_alert: '终端告警', correlated_alert: '关联告警', identity_risk: '身份风险',
}
export const investigationModes = { rules: '规则研判', fallback: '模型不可用，已用规则研判', local_model: '本地模型辅助' }
export const caseStates = { open: '调查中', review: '待复核', closed: '已结案' }
export const caseResolutions = { verified: '已核验修复', accepted_risk: '接受风险', false_positive: '误报' }
export const verificationResults = { passed: '通过', failed: '未通过', incomplete: '证据不全' }
export const regressionScope = '草稿策略回归只检查策略草稿，不能证明线上策略已生效或本次事件已修复。'
export const followUpLabels = {
  still_present: '本次核验仍未通过', no_longer_detected: '本次核验未再命中',
  recurring: '再次出现同类线索', observed: '有后续活动，未见同类线索', insufficient: '后续证据不足',
}
export const priorities = ['P1', 'P2', 'P3'] as const
export type AIDRWindow = 24 | 168
export type AIDRTab = keyof typeof aidrTabs
export type AIDRChannel = keyof typeof channelLabels
export type AIDRSource = keyof typeof sourceLabels
export type CaseAction = 'retest' | 'close' | 'reopen'
export type CaseResolution = keyof typeof caseResolutions
type Priority = typeof priorities[number]
export interface AIDREvent {
  id: string
  source: AIDRSource | 'control'
  kind: keyof typeof eventLabels
  severity: Priority | 'info'
  entityRef: string
  observedAt: string
  product?: string
  sourceId?: number
  defenseCaseId?: number
  applicationRef?: string
  control?: keyof typeof controlNames
}
export interface Finding {
  key: string
  rule: string
  severity: Priority
  entityRef: string
  title: string
  impact: string
  recommendation: string
  retest: string
  at: string
  evidence: string[]
}
export interface InvestigationCase {
  id: number
  revision: number
  status: keyof typeof caseStates
  resolution?: CaseResolution
  createdAt: string
  updatedAt: string
  automatic: boolean
  finding: Finding
  investigation: {
    mode: keyof typeof investigationModes
    steps: { role: string; summary: string; evidence: string[] | null }[]
    gaps: string[] | null
    focus: string
  }
  events: AIDREvent[]
  verification?: {runId: number; at: string; result: keyof typeof verificationResults; sampled: number; followUp: keyof typeof followUpLabels}
}
export interface AIDRAutomation {
  revision: number
  enabled: boolean
  lastRunAt?: string
  nextRunAt?: string
  workerFailures?: number
  workerRetryAt?: string
}
export interface EvidenceWindow {
  generatedAt: string
  hours: AIDRWindow
  truncated: boolean
  scannedSteps: number
  verifiedSteps: number
  events: AIDREvent[]
  findings: Finding[]
  canOperate: boolean
  canConfigure: boolean
}
export interface TracewingSnapshot extends EvidenceWindow {
  cases: InvestigationCase[]
  casesLimited: boolean
  automation: AIDRAutomation
}
export interface AIDRSnapshot extends EvidenceWindow {
  policy: DefensePolicy
  proofs: DefenseProof[]
}
const counts = (v: number) => Number.isSafeInteger(v) && v >= 0
const row = (v: number) => counts(v) && v > 0
const text = (v: string) => typeof v === 'string' && v.trim().length > 0
const list = (v: string[] | null) => v == null || (Array.isArray(v) && v.every(text))

function validEvents(events: AIDREvent[]) {
  return Array.isArray(events) && events.every(e =>
    text(e?.id) && text(e.entityRef) && validTimestamp(e.observedAt) && (e.severity === 'info' || priorities.includes(e.severity)) &&
    Object.hasOwn(allSourceLabels, e.source) && Object.hasOwn(eventLabels, e.kind) &&
    (e.source === 'control') === Object.hasOwn(controlLabels, e.kind) &&
    (e.source === 'control' ? !!e.control && Object.hasOwn(controlNames, e.control) : !e.control) &&
    (e.applicationRef == null || (e.source === 'control' && text(e.applicationRef))) &&
    (e.sourceId == null || row(e.sourceId)) && (e.defenseCaseId == null || (e.source === 'gateway' && row(e.defenseCaseId))) && (e.product == null || typeof e.product === 'string')
  ) && new Set(events.map(e => e.id)).size === events.length
}
function validFinding(f: Finding, events: Map<string, AIDREvent>) {
  const anchor = events.get(f?.evidence?.[0])
  return !!anchor && text(f?.key) && /^[a-f0-9]{64}$/.test(f.key) && [f.rule, f.title, f.entityRef, f.impact, f.recommendation, f.retest].every(text) &&
    validTimestamp(f.at) && priorities.includes(f.severity) && Array.isArray(f.evidence) && f.evidence.length > 0 &&
    new Set(f.evidence).size === f.evidence.length && f.evidence.every(id => events.get(id)?.entityRef === f.entityRef && evidenceDomain(events.get(id)!) === evidenceDomain(anchor))
}

function evidenceDomain(e: AIDREvent) {
  return e.source === 'gateway' || e.source === 'control' ? e.source : 'device'
}
export function validCase(c: InvestigationCase) {
  if (!row(c?.id) || !row(c.revision) || !validEvents(c.events)) return false
  const { investigation: report, verification: check } = c
  if (c.status === 'closed' ? !c.resolution || !closureOptions(check).includes(c.resolution) : c.resolution != null) return false
  const events = eventIndex(c.events)
  return validTimestamp(c.createdAt) && validTimestamp(c.updatedAt) &&
    typeof c.automatic === 'boolean' && Object.hasOwn(caseStates, c.status) && validFinding(c.finding, events) &&
    c.events.every(e => e.entityRef === c.finding.entityRef && evidenceDomain(e) === evidenceDomain(c.events[0])) &&
    !!report && Object.hasOwn(investigationModes, report.mode) && typeof report.focus === 'string' &&
    list(report.gaps) && Array.isArray(report.steps) && report.steps.length > 0 &&
    report.steps.every(s => text(s?.role) && text(s.summary) && list(s.evidence) &&
      (s.evidence ?? []).every(id => events.has(id))) &&
    (!check || (row(check.runId) && validTimestamp(check.at) && Object.hasOwn(verificationResults, check.result) &&
      counts(check.sampled) && Object.hasOwn(followUpLabels, check.followUp)))
}

export function validAutomation(a: AIDRAutomation) {
  return counts(a?.revision) && typeof a.enabled === 'boolean' && [a.nextRunAt, a.workerRetryAt, a.lastRunAt].every(at => !at || validTimestamp(at))
}

function validWindow(s: EvidenceWindow, hours: AIDRWindow) {
  if (s?.hours !== hours || !validTimestamp(s.generatedAt) || !validEvents(s.events)) return false
  const events = eventIndex(s.events)
  return [s.truncated, s.canOperate, s.canConfigure].every(v => typeof v === 'boolean') &&
    counts(s.scannedSteps) && counts(s.verifiedSteps) && s.verifiedSteps <= s.scannedSteps &&
    Array.isArray(s.findings) && s.findings.every(f => validFinding(f, events)) &&
    new Set(s.findings.map(f => f.key)).size === s.findings.length
}
export function validTracewing(s: TracewingSnapshot, hours: AIDRWindow) {
  return validWindow(s, hours) && validAutomation(s.automation) && typeof s.casesLimited === 'boolean' &&
    Array.isArray(s.cases) && s.cases.every(validCase) && new Set(s.cases.map(c => c.id)).size === s.cases.length
}
export function validSnapshot(s: AIDRSnapshot, hours: AIDRWindow) {
  return validWindow(s, hours) && s.events.every(e => e.source !== 'control') &&
    typeof s.policy?.current === 'boolean' && ['monitor', 'simulate', 'protect'].includes(s.policy?.settings?.mode) &&
    Array.isArray(s.proofs) && s.proofs.every(p => row(p?.id) && row(p.caseId) && row(p.credentialId) &&
      validTimestamp(p.startedAt) && validTimestamp(p.until) && typeof p.active === 'boolean' && typeof p.latest === 'boolean')
}
export function tracewingHref(home: string, f: Finding, hours: AIDRWindow) {
  return home + investigationModule.path + '?tab=findings&key=' + encodeURIComponent(f.key) + '&hours=' + hours
}

export function eventIndex(events: AIDREvent[]) {
  return new Map(events.map(e => [e.id, e]))
}
export function timeline(finding: Finding, events: Map<string, AIDREvent>) {
  return finding.evidence.map(id => events.get(id)!).sort((a,b) => Date.parse(a.observedAt) - Date.parse(b.observedAt))
}
export function caseTimeline(c: InvestigationCase) {
  return [...c.events].sort((a,b) => Date.parse(a.observedAt) - Date.parse(b.observedAt))
}
export function shortRef(ref: string) {
  return ref.length <= 20 ? ref : ref.slice(0, 8) + '…' + ref.slice(-8)
}

export function filteredEvents(events: AIDREvent[], source: string, priority: string, query: string) {
  const text = query.trim().toLowerCase()
  return events.filter(e => (!source || e.source === source) && (!priority || e.severity === priority) &&
    (!text || [e.entityRef, e.id, e.product, eventLabels[e.kind], e.kind, e.sourceId ? '#' + e.sourceId : '']
      .some(field => field?.toLowerCase().includes(text))))
    .sort((a,b) => Date.parse(b.observedAt) - Date.parse(a.observedAt))
}

export function sourceSummary(events: AIDREvent[]) {
  return (Object.keys(sourceLabels) as AIDRSource[]).map(source => {
    const records = events.filter(e => e.source === source)
    const latest = records.reduce((at, e) => !at || Date.parse(e.observedAt) > Date.parse(at) ? e.observedAt : at, '')
    return { source, label: sourceLabels[source], latest, count: records.length }
  })
}

export function caseActionAllowed(record: InvestigationCase, action: CaseAction, canOperate: boolean) {
  if (!canOperate) return false
  switch (action) {
    case 'retest': return record.status !== 'closed'
    case 'close': return record.status === 'review' && !!record.verification
    case 'reopen': return record.status === 'closed'
    default: return false
  }
}

export function closureOptions(check: InvestigationCase['verification']): CaseResolution[] {
  if (!check) return []
  const choices: CaseResolution[] = ['accepted_risk', 'false_positive']
  if (check.result === 'passed' && check.followUp === 'no_longer_detected') choices.unshift('verified')
  return choices
}

export function closureHint(check: NonNullable<InvestigationCase['verification']>) {
  if (closureOptions(check).includes('verified')) return '草稿策略回归通过，核验未再命中。请核实线上整改效果后选择结论。'
  return '草稿策略回归' + verificationResults[check.result] + '，' + followUpLabels[check.followUp] +
    '。尚不能确认修复，仅可选择接受风险或误报。'
}

export function caseStatusLabel(c: InvestigationCase) {
  return c.status === 'closed' && c.resolution ? '已结案 · ' + caseResolutions[c.resolution] : caseStates[c.status]
}

// Restrict exports to visible case fields. Never serialize raw payloads, newly
// introduced server fields, device names or full actor references by default.
export function caseReport(c: InvestigationCase) {
  const { finding: f, investigation: i, verification: v } = c
  const control = c.events[0].source === 'control'
  const lines = [
    investigationModule.name + '  ·  安全调查记录 #' + c.id + '  ·  v' + c.revision,
    [c.automatic ? '自动调查' : '手动调查', caseStatusLabel(c), investigationModes[i.mode]].join('  /  '),
    '创建于 ' + formatDate(c.createdAt, true) + '    更新于 ' + formatDate(c.updatedAt, true) + '（北京时间）',
    '', f.severity + '  ' + f.title, '对象引用 ' + shortRef(f.entityRef), f.impact,
    '', '证据时间线', ...caseTimeline(c).map(e =>
      [formatDate(e.observedAt, true), e.id, e.control ? controlNames[e.control] : allSourceLabels[e.source], eventLabels[e.kind], e.severity].join('  ')),
    '', '调查结果', i.focus,
    ...i.steps.map(s => s.role + '  ' + s.summary + (s.evidence?.length ? '  [' + s.evidence.join('、') + ']' : '')),
    ...(i.gaps?.length ? ['', '待核实', ...i.gaps] : []),
    '', '整改建议', f.recommendation, '', '复测建议', f.retest, '',
    v ? '草稿策略回归 #' + v.runId + '  ' + verificationResults[v.result] + '  ' + formatDate(v.at, true) : '尚未关联草稿策略回归记录',
    ...(v ? [(control ? '复核项目 ' : '后续活动 ') + v.sampled + ' 条 · ' + followUpLabels[v.followUp]] : []),
    '调查相关性不代表因果。' + regressionScope, '',
  ]
  return lines.join('\n')
}

export function controlTarget(kind: AIDREvent['kind']) {
  switch (kind) {
    case 'identity_gap': return 'ai-security?section=principals'
    case 'tool_gap': return 'ai-security?section=tools'
    case 'model_gap': return 'ai-security?section=models'
    case 'knowledge_gap': return 'ai-security?section=documents'
    case 'catalog_unpublished': case 'draft_pending': return 'ai-security?tab=evaluations'
    case 'gateway_drift': return 'ai-gateway'
    default: return 'ai-security/continuous-verification'
  }
}

export function resolveInvestigation(s: TracewingSnapshot, key: string) {
  const record = s.cases.find(c => c.finding.key === key)
  const finding = record?.finding ?? s.findings.find(f => f.key === key)
  return finding ? { finding, record } : undefined
}
