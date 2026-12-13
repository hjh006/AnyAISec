import { parseResultJSON } from './result-fields.ts'
import type { AutomationJob, AutomationProvider } from './automation'
import { hasOnly } from './catalog-results.ts'

export interface TransferPlan {
  jobId: number
  revision: number
  source: string
  intervalMinutes: number
  enabled: boolean
  running: boolean
  pendingControls: boolean
  controlSources: number
  legacyAutoChecks: boolean
  legacyAutoReports: boolean
  applied: boolean
}
export function canTransfer(job: AutomationJob) {
  return job.provider === 'postgresql' && !job.revokedAt && job.checkId == null && !!job.managed
}

export function currentPlan(plan: TransferPlan, jobId: number) {
  return plan.jobId === jobId && plan.source === 'pg-inventory-' + jobId && !plan.applied &&
    Number.isSafeInteger(plan.revision) && plan.revision > 0 && Number.isSafeInteger(plan.intervalMinutes) &&
    plan.intervalMinutes > 0 && Number.isSafeInteger(plan.controlSources) && plan.controlSources >= 0 &&
    [plan.enabled, plan.running, plan.pendingControls, plan.applied, plan.legacyAutoChecks, plan.legacyAutoReports]
      .every(value => typeof value === 'boolean')
}
export function transferBlockers(plan: TransferPlan) {
  const reasons = []
  if (!plan.enabled) reasons.push('旧任务已暂停，需先核实启用状态。')
  if (plan.running) reasons.push('采集任务在运行或排队，请等待完成。')
  if (plan.pendingControls) reasons.push('仍有关联的审批、执行或回退操作，请先处理。')
  return reasons
}

export function transferApproval(raw: string, plan: TransferPlan) {
  if (raw.length > 512 || !currentPlan(plan, plan.jobId) || transferBlockers(plan).length) return
  try {
    const record: unknown = parseResultJSON(raw)
    if (hasOnly(record, ['apply', 'revision', 'tokenDigest']) && record.apply === true &&
        record.revision === plan.revision && typeof record.tokenDigest === 'string' &&
        /^[a-f0-9]{64}$/.test(record.tokenDigest)) {
      return { apply: true, revision: plan.revision, tokenDigest: record.tokenDigest }
    }
  } catch { return }
}

export function agentOptions(provider: AutomationProvider, alias: string) {
  if (provider === 'feishu') return ''
  if (provider === 'cmdb') return '-source site-a'
  // Shell examples use only a generated non-sensitive code.
  const bound = /^source-[a-f0-9]{32}$/.test(alias) ? alias : 'site-a'
  return '-source ' + bound + (provider === 'postgresql' ? ' -schema inventory' : ' -service sample')
}
