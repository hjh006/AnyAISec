import type { DiscoverySource } from './discovery.ts'

export interface WindowRule {
  timeZone: string
  start: string
  end: string
}
export interface Schedule {
  window?: WindowRule
  retry: string
  ruleChanges: string
  fileScan: string
  fileBatches: string
}
export interface ScheduledSource extends DiscoverySource {
  schedule?: Schedule
  ownerActive: boolean
  lastSuccessAt?: string
  automation?: { state: string; attention: boolean; action: string; nextStart?: string; fresh: boolean; batchPending: boolean }
}
export interface Plan {
  schedule: Schedule
  intervalMinutes: number
  starts: string[]
  firstRetryAt: string
  freshnessMinutes: number
  windowMayExceedFreshness: boolean
}
export interface BatchResult {
  changed: number
  applied: boolean
  items: { id: number; revision: number; changed: boolean; enabled: boolean; restartsCycle: boolean; cancelsPending: boolean; plan: Plan }[]
}
export const scheduleStates: Record<string, string> = {
  paused: '已暂停', invalid_schedule: '计划无效', recovery_pending: '等待恢复', running: '运行中',
  awaiting_agent: '等待节点', queued: '排队中', rules_pending: '等待更新规则', scheduled: '已安排',
  waiting_window: '等待允许时段', next_batch: '等待续扫', stale: '结果过期', retrying: '自动重试', pending: '待采集',
}

export function scheduleForm() {
  return {
    enabled: '', intervalMinutes: '' as number | '', windowMode: 'keep', start: '00:00', end: '06:00',
    timeZone: 'Asia/Shanghai', retry: '', ruleChanges: '', fileScan: '', fileBatches: '',
  }
}

// Partial changes keep each source's approved windows and per-source defaults intact.
export function scheduleChanges(form: ReturnType<typeof scheduleForm>, files: boolean) {
  const { enabled, intervalMinutes, windowMode, start, end, timeZone, retry, ruleChanges, fileScan, fileBatches } = form
  return {
    ...(enabled ? { enabled: enabled === 'on' } : {}),
    ...(intervalMinutes !== '' ? { intervalMinutes } : {}),
    ...(windowMode === 'set' ? { window: { timeZone, start, end } } : {}),
    ...(windowMode === 'clear' ? { clearWindow: true } : {}),
    ...(retry ? { retry } : {}),
    ...(ruleChanges ? { ruleChanges } : {}),
    ...(files && fileScan ? { fileScan } : {}),
    ...(files && fileBatches ? { fileBatches } : {}),
  }
}

export function planSummary(plan?: Schedule) {
  if (!plan) return '计划数据缺失'
  return plan.window ? plan.window.start + ' – ' + plan.window.end + ' · ' + plan.window.timeZone : '全天'
}

export function batchMatches(batch: BatchResult, sources: ScheduledSource[]) {
  return batch.applied === false && sources.length > 0 && sources.length <= 50 &&
    new Set(sources.map(source => source.id)).size === sources.length &&
    Array.isArray(batch.items) && batch.items.length === sources.length &&
    sources.every(s => batch.items.some(i => i.id === s.id && i.revision === s.revision)) &&
    batch.changed === batch.items.filter(item => item.changed).length
}
