import type { VerificationRun } from './ai-continuous-verification.ts'

export const priorityLabels = { high: '优先处理', review: '建议复核', insufficient: '证据不足', clear: '未发现待处理项' }
export const agentStatuses = { clear: '未发现异常', attention: '需关注', insufficient: '证据不足' }

const roles = ['policy', 'evidence', 'behavior', 'impact', 'review'] as const

interface AgentResult {
  role: (typeof roles)[number]
  label: string
  status: keyof typeof agentStatuses
  summary: string
  checked: number
  raised: number
}
export interface Recommendation {
  priority: 'high' | 'review'
  role: string
  title: string
  detail: string
  action: string
  taskId?: string
  probe?: string
  receiptId?: number
  gatewayReceiptId?: number
  applicationRef?: string
  assetRef?: string
}
export interface VerificationReport {
  graphDigest?: string
  links?: { receipts: number[]; tasks: string[]; gatewayReceipts: number[] }
  effectiveness?: import('./behavior-evaluation').Scorecard
  pack?: { id: number; revision: number; digest: string }
  gatewayCoverage?: { applicationRef?: string; catalogDigest?: string; scanned: number; verified: number; taskId?: string; lastValidAt?: string; reason: string }[]
  runId: number
  configurationRevision: number
  publishedRevision: number
  baselineDigest: string
  trigger: VerificationRun['trigger']
  generatedAt: string
  digest: string
  priority: keyof typeof priorityLabels
  summary: string
  agents: AgentResult[]
  recommendations: Recommendation[]
  truncated: boolean
  graphNodes: number
  graphEdges: number
  behaviorFindings: number
  verifiedSteps: number
  scannedSteps: number
  open: number
  recovered: number
}

const count = (n: number) => Number.isSafeInteger(n) && n >= 0

export function matchesReport(report: VerificationReport, run: VerificationRun) {
  return report?.runId === run.id && (!run.hasGraph || (!!report.graphDigest && /^[a-f0-9]{64}$/.test(report.graphDigest))) &&
    (report.links === undefined || (Array.isArray(report.links?.tasks) && report.links.tasks.every(id => typeof id === 'string') &&
      [report.links.receipts, report.links.gatewayReceipts].every(ids => Array.isArray(ids) && ids.every(n => count(n) && n > 0)))) && report.pack?.digest === run.pack?.digest && report.pack?.id === run.pack?.id && report.pack?.revision === run.pack?.revision &&
    (report.gatewayCoverage === undefined || (Array.isArray(report.gatewayCoverage) && report.gatewayCoverage.every(c =>
      count(c?.scanned) && count(c.verified) && c.verified <= c.scanned && typeof c.reason === 'string'))) && report.configurationRevision === run.configurationRevision &&
    report.publishedRevision === run.evidence.publishedRevision && report.baselineDigest === run.baselineDigest &&
    report.trigger === run.trigger && report.generatedAt === run.createdAt &&
    report.open === (run.retest?.open ?? 0) && report.recovered === (run.retest?.recovered ?? 0) &&
    typeof report.digest === 'string' && /^[a-f0-9]{64}$/.test(report.digest) && typeof report.summary === 'string' &&
    Object.hasOwn(priorityLabels, report.priority) && typeof report.truncated === 'boolean' &&
    [report.graphNodes, report.graphEdges, report.behaviorFindings, report.verifiedSteps, report.scannedSteps].every(count) &&
    report.verifiedSteps <= report.scannedSteps && Array.isArray(report.agents) && report.agents.length === roles.length &&
    roles.every(role => report.agents.some(a => a?.role === role)) && report.agents.every(a => typeof a?.label === 'string' &&
      typeof a.summary === 'string' && Object.hasOwn(agentStatuses, a.status) && count(a.checked) && count(a.raised)) &&
    Array.isArray(report.recommendations) && report.recommendations.every(r =>
      ['high', 'review'].includes(r?.priority) && roles.some(role => role === r.role) &&
      [r.title, r.detail, r.action].every(s => typeof s === 'string') &&
      [r.applicationRef, r.assetRef, r.probe, r.taskId].every(id => id === undefined || (typeof id === 'string' && id.length > 0)) &&
      (r.receiptId === undefined || (r.role === 'evidence' && count(r.receiptId) && r.receiptId > 0)) &&
      (r.gatewayReceiptId === undefined || (['impact', 'behavior'].includes(r.role) &&
        count(r.gatewayReceiptId) && r.gatewayReceiptId > 0 && !!r.taskId)))
}

export function recommendationLinks(item: Recommendation, available?: VerificationReport['links']) {
  const links: { path: string; label: string }[] = []
  if (item.taskId && (!available || available.tasks.includes(item.taskId))) links.push({ path: 'ai-gateway?tab=tasks&task=' + encodeURIComponent(item.taskId), label: '核对任务' })
  if (item.assetRef) links.push({ path: 'ai-security/risk-graph?node=' + encodeURIComponent(item.assetRef), label: '查看资产关联' })
  if (item.applicationRef && item.applicationRef !== item.assetRef) {
    links.push({ path: 'ai-security/risk-graph?node=' + encodeURIComponent(item.applicationRef), label: '查看应用关联' })
  }
  if (item.role === 'behavior') links.push({ path: 'ai-security/agent-behavior', label: '行为分析' })
  if (item.role === 'policy' || item.probe) links.push({ path: 'ai-security?tab=evaluations', label: '核对策略回归' })
  if (item.role === 'evidence') links.push({ path: 'ai-security?tab=evidence&evidenceScope=workspace', label: '核对运行回执' })
  if (item.role === 'review') {
    links.push({ path: 'ai-security?tab=evaluations', label: '复核发布版本' }, { path: 'ai-gateway?tab=tasks', label: '核对任务步骤' })
  }
  if (!links.length) links.push({ path: 'ai-security/risk-graph', label: '风险图谱' })
  return links
}
