import type { DefenseCase, DefenseCaseView, DefenseObservation, DefenseExecution } from './ai-defense'

export type Intent = 'overview'|'sensitive'|'permissions'|'knowledge'|'benign'|'impact'|'quality'|'plan'
export interface DefenseQuestion { intent:Intent; credentialId?:number; caseId?:number }
export interface DefenseBrief {
  asOf: string
  intent: Intent
  counts: Record<string,number>
  digest: string
  apps?: Portrait[]
  documents?: {id:string; application:string; base:string; reason:string}[]
  decisions?: {signal:string; benign:number; reviewed:number; caseId:number}[]
  impacts?: {id:number; application:string; reservations:number; tasks:number; cases:number; held:boolean}[]
  cases?: DefenseCase[]
}

export interface Attribution {
  reference?:string
  key?:string
  kind:string
  name:string
  basis:string
  count:number
  at?:string
  matched?:string
  suggested?:string[]
  revision?:number
  signature?:string
}
export interface Portrait {
  id:string
  name:string
  published:boolean
  enabled:boolean
  gateway:boolean
  drift:boolean
  models:string[]
  tools:string[]
  documents:number
  mcp:string[]
  impact:string[]
  mismatch:string[]
  modelMismatch:string[]
  categories:string[]
  sources:Attribution[]
  owners:string[]
  principals:number
  credentialCount:number
  holds:number
  executions:number
  sensitive:number
  confidential:number
  lastAt?:string
  activeCases:number
}
export interface Landscape {
  asOf:string
  canReview:boolean
  applications:Portrait[]
  unmatchedExecutions:number
  unmatchedSensitive:number
  pending:Attribution[]
  limited:boolean
}
export interface QualityCounts {
  accepted:number
  duplicates:number
  invalid:number
  unsupported:number
  outsideWindow:number
  rejected:number
  checked:number
  limited:number
  unreadable:number
  batches:number
  failed:number
}
export interface Quality {
  since:string
  asOf:string
  trend:(QualityCounts & {start:string})[]
  sources:(QualityCounts & {id:number;name:string;status:string;lastBusiness?:string})[]
  recent:{id:number;sourceId:number;receivedAt:string;summary:QualityCounts & {reason:string}}[]
  discovery:{id:number;provider:string;enabled:boolean;runs:number;errors:number;sampled:number;latest?:string;latestStatus:string;lastError?:string;errorAt?:string;ruleRuns:number;metadata:number}[]
}

export function qualityTotals(rows:QualityCounts[]) {
  const out:QualityCounts = {accepted:0,duplicates:0,invalid:0,unsupported:0,outsideWindow:0,rejected:0,checked:0,limited:0,unreadable:0,batches:0,failed:0}
  for (const key of Object.keys(out) as (keyof QualityCounts)[]) for (const row of rows) out[key] += row[key]
  return out
}
export function rejectedEvents(q:QualityCounts) { return q.invalid + q.unsupported + q.outsideWindow + q.rejected }
export function submitted(q:QualityCounts) { return q.accepted + q.duplicates + rejectedEvents(q) }
export function ratio(value:number,total:number) {
  if (!total) return '—'
  if (value && value / total < 0.001) return '<0.1%'
  if (value < total && value / total > 0.999) return '>99.9%'
  return Number((value * 100 / total).toFixed(1)) + '%'
}
export function scopedTrace(view:DefenseCaseView, full:boolean) {
  const future = new Set(full ? [] : view.later)
  const trace = view.trace.filter(p => !future.has(p.id))
  const steps = new Map(trace.map((s,i)=>[s.id,i+1]))
  const links = (view.valueMatches || []).filter(l => steps.has(l.from) && steps.has(l.to))
  return {trace,steps,links}
}
export function traceState(node:DefenseObservation) {
  if (node.contextRisk || node.signal !== 'none') return 'risk'
  if (node.outcome === 'denied' || node.outcome === 'error') return 'attention'
  return 'seen'
}
export function executionPath(r:DefenseExecution, gateway:boolean) {
  const refused = r.decision === 'deny'
  const outcome = r.outcome === 'blocked_output'
  return [
    {title:'策略判断', label:refused ? '拒绝' : r.decision === 'allow' ? '允许' : '待核对', risk:refused},
    {title:'上游执行', label:r.cached ? '命中缓存' : r.attempted ? '已尝试' : r.stage === 'completed' || refused ? '未发起' : '缺少回执',risk:false},
    {title:'处理结果', label:outcome ? (gateway ? '输出被拦截' : '报告拒绝输出') :
      refused && !r.attempted ? (gateway ? '调用前阻断' : '报告拒绝') :
      r.outputReleased ? '已放行输出' : r.outcome === 'succeeded' ? '执行成功' : '未确认交付', risk:refused || outcome},
  ]
}
