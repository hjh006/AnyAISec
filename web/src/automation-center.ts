export interface Channel {
  kind: string
  label: string
  guidance: string
  total: number
  healthy: number
  listening: number
  listeningTargetIds?: number[]
  attention: number
  limited: number
  failed: number
  stale: number
  pending: number
  paused: number
  authorizationRequired: number
  lastObservedAt?: string
}
export interface Action {
  kind: string
  reason: string
  role: string
  count: number
  state: string
  guidance: string
  targetIds?: number[]
  nextAttemptAt?: string
}
export interface Control {
  code: string
  status: 'observed' | 'gap' | 'not_applicable'
  required: number
  observed: number
}
export interface Advice {
  code: string
  priority: 'urgent' | 'review' | 'renew'
  role: string
  affected: number
  guidance: string
}
export interface Renewal {
  kind: string
  missingOrInvalid: number
  expired: number
  dueSoon: number
  current: number
  earliestExpiry?: string
}
export interface Monitor {
  revision: number
  mode: 'automatic' | 'manual' | 'interval'
  intervalMinutes: number
  renewalDays: number
  serviceMarkets?: string[]
  state: string
  healthyGatewayNow: boolean
  nextCheckAt?: string
  workerRetryAt?: string
  workerFailures?: number
  actions: Advice[]
  lastCheck?: {
    asOf: string
    publishedRevision: number
    gatewayRevision: number
    controls: Control[]
    renewals: Renewal[]
    marketReview?: {
      selected: number
      missingLocalSources?: number
      developments?: number
      unresolvedModelRegions: number
      manualReviewRequired: boolean
      reviewTaskGroups: number
      catalogVersion?: string
      reviewDue?: string
      refreshRequired?: boolean
    }
  }
}
export interface AutomationStatus {
  asOf: string
  channels: Channel[]
  actions: Action[]
  aiMonitor: Monitor
  attention: number
  manualAttention: number
  automaticRecovery: number
}
export const monitorStates: Record<string, string> = {
  observed: '已覆盖', gaps: '有控制缺口', renewal_due: '临近到期', changed: '配置已变更', overdue: '巡检逾期',
  awaiting_publication: '待发布', pending: '待巡检', retrying: '重试中', stale: '需重新巡检',
  manual: '手动巡检', invalid_snapshot: '快照不可用',
}
export const reasonLabels: Record<string, string> = {
  authorization_required: '需恢复授权', worker_retry: '后台任务重试', worker_failed: '后台任务失败', worker_overdue: '计划逾期',
  collection_retry: '采集重试', collection_failed: '采集失败', agent_offline: '客户节点离线', test_failed: '连接测试失败',
  rules_unavailable: '规则版本不可用', upstream_stale: '上游快照过期', result_limit: '结果超出上限',
  configuration_required: '需要本地配置', scope_denied: '超出授权范围', discovery_expired: '发现结果过期',
  coverage_limited: '采集范围受限', inventory_failed: '清单采集失败', inventory_expired: '清单过期',
  cmdb_conflict: '目录属性冲突', application_failed: '应用采集失败', application_expired: '应用快照过期',
  runtime_idle: '缺少运行观测', delivery_blocked: '结果投递受阻', listener_offline: '监听已离线',
  operations_idle: '缺少近期事件', artifact_failed: '制品检查失败', artifact_expired: '制品报告过期',
  artifact_findings: '制品发现风险', inventory_agents_expired: '代理清单过期', gateway_expired: '网关心跳过期',
  gateway_failed: '节点异常', receipts_expired: '执行回执过期', reassessment_draft: '复评草稿待补充',
  reassessment_review: '复评待独立复核', reassessment_required: '需要复评', assessment_expired: '评估事实过期',
}

export const controlNames: Record<string, string> = {
  published_catalog: '目录已发布', publication_review: '发布独立复核', enabled_application: '启用授权应用',
  gateway_catalog_binding: '网关绑定发布目录', recent_healthy_node: '网关节点健康', intake_capacity: '回执接收容量',
  recent_execution_receipt: '近期执行回执', gateway_application_identity: '应用与调用身份绑定',
  strict_destination_policy: '严格目的地策略', zero_retention_no_training: '零留存与禁止训练',
  model_region_allowlist: '模型处理地区白名单', signed_model_scan: '模型扫描签名',
  tool_application_task_scope: '工具与任务授权范围', enabled_principal: '启用调用主体',
  current_principal_lease: '主体授权有效期', pinned_document_with_lease: '文档摘要与授权有效期',
  enabled_resource: '启用受控资源',
}
export const renewalNames: Record<string, string> = {
  model_scan: '模型扫描', model_handling: '模型处理条款', tool_handling: '工具处理条款',
  principal: '主体授权', document: '文档授权',
}

export function channelPath(kind: string, id?: number, reason = '') {
  const target = id && Number.isSafeInteger(id) && id > 0 ? id : undefined
  if (kind === 'assessment' && target) return 'automation-center/assessment/' + target
  if (kind === 'operations' && reason.startsWith('artifact_')) return 'automation-center?tab=artifacts'
  if (kind === 'operations') return 'operations?tab=sources' + (target ? '&sourceId=' + target : '')
  const routes: Record<string, string> = {
    discovery: 'discovery', inventory: 'automation', application: 'activities',
    runtime: 'api-security/runtime', agents: 'ai-security/inventory?tab=endpoints', gateway: 'ai-gateway?tab=nodes',
    ai_receipts: 'ai-security?tab=deploy', assessment: 'assessments?kind=ai', reports: 'capabilities?tab=reports',
  }
  return routes[kind] || 'automation-center'
}

export function controlPath(code: string, owner: boolean) {
  const setup = 'automation-center?tab=setup&section='
  switch (code) {
    case 'gateway_catalog_binding':
    case 'gateway_application_identity': return owner ? setup + 'gateway' : 'ai-gateway?tab=applications'
    case 'recent_healthy_node': return 'ai-gateway?tab=nodes'
    case 'intake_capacity': return owner ? setup + 'intake' : 'ai-security?tab=deploy'
    case 'recent_execution_receipt': return 'ai-security?tab=evidence'
    case 'publication_review':
    case 'published_catalog': return 'ai-security?tab=evaluations'
    case 'model_region_allowlist': return 'ai-security?section=models'
    case 'tool_application_task_scope': return 'ai-security?section=tools'
    case 'enabled_principal': return 'ai-security?section=principals'
    case 'enabled_application': return 'ai-security?section=applications'
    case 'enabled_resource': return 'ai-security/inventory'
    default: return owner ? setup + 'prepare' : 'ai-security/inventory'
  }
}

export function distribution(channels: Channel[]) {
  const sum = (field: 'healthy' | 'listening' | 'attention' | 'pending' | 'paused' | 'total') =>
    channels.reduce((count, row) => count + row[field], 0)
  const total = sum('total')
  const parts = ([
    ['healthy', '正常'], ['listening', '静默监听'], ['attention', '待处理'], ['pending', '等待中'], ['paused', '已暂停'],
  ] as const).map(([kind, label]) => ({ kind, label, count: sum(kind) }))
  return { total, parts }
}


export type ListenerChannel = 'otlp' | 'gateway' | 'security_events'
export type ListenerPolicyMode = 'required' | 'optional'

export interface ListenerSource {
  id: number
  name: string
  kind: string
  lastSeen?: string
  revokedAt?: string
  requireActivity?: boolean
}

export interface ListenerPolicy {
  channel: ListenerChannel
  sourceId: number
  requireActivity: boolean
}

export interface ListenerRow {
  key: string
  id: number
  channel: ListenerChannel
  name: string
  lastSeen?: string
  listening: boolean
  reason?: string
  requireActivity?: boolean
}

export const listenerNames: Record<ListenerChannel, string> = { otlp: 'OTLP 探针', gateway: '网关观测', security_events: '安全事件' }

export function listenerPolicyPath(channel: ListenerChannel, sourceId: number) {
  return '/automation/listeners/policy?channel=' + encodeURIComponent(channel) + '&sourceId=' + encodeURIComponent(String(sourceId))
}

export function listenerPolicyMode(requireActivity?: boolean): ListenerPolicyMode | '' {
  if (requireActivity === true) return 'required'
  if (requireActivity === false) return 'optional'
  return ''
}

export function listenerPolicyLabel(requireActivity?: boolean) {
  if (requireActivity === true) return '每天需有业务活动'
  if (requireActivity === false) return '允许静默监听'
  return '暂未读取'
}

export function listenerPolicyHint(requireActivity?: boolean) {
  if (requireActivity === true) return '超过 24 小时未收到业务结果时提醒'
  if (requireActivity === false) return '仅核对监听心跳，低频或静默不提醒'
  return '列表未返回该配置，可单独从服务端回读'
}

export function parseListenerPolicy(data: unknown, channel: ListenerChannel, sourceId: number): boolean | undefined {
  if (!data || typeof data !== 'object') return undefined
  const record = data as Record<string, unknown>
  if (record.channel !== channel || record.sourceId !== sourceId || typeof record.requireActivity !== 'boolean') return undefined
  return record.requireActivity
}

export function applyListenerPolicy(rows: ListenerRow[], channel: ListenerChannel, sourceId: number, requireActivity: boolean): ListenerRow[] {
  return rows.map(row => row.channel === channel && row.id === sourceId ? { ...row, requireActivity } : row)
}

export function listenerSummary(rows: ListenerRow[]) {
  let required = 0
  let optional = 0
  let unknown = 0
  let listening = 0
  let attention = 0
  for (const row of rows) {
    if (row.requireActivity === true) required += 1
    else if (row.requireActivity === false) optional += 1
    else unknown += 1
    if (row.reason) attention += 1
    else if (row.listening) listening += 1
  }
  return { total: rows.length, required, optional, unknown, listening, attention }
}

export function listenerRows(status: AutomationStatus, runtime: ListenerSource[], operations: ListenerSource[]): ListenerRow[] {
  function rows(group: 'runtime' | 'operations', sources: ListenerSource[]): ListenerRow[] {
    const silent = new Set(status.channels.find(c => c.kind === group)?.listeningTargetIds)
    return sources.filter(item => !item.revokedAt && Number.isSafeInteger(item.id) && item.id > 0 &&
      (group === 'runtime' ? item.kind === 'gateway' || item.kind === 'otlp' : item.kind === 'security_events'))
      .map(item => ({
        key: item.kind + '/' + item.id,
        id: item.id,
        channel: item.kind as ListenerChannel,
        name: item.name,
        lastSeen: item.lastSeen,
        listening: silent.has(item.id),
        reason: status.actions?.find(a => a.kind === group && a.targetIds?.includes(item.id))?.reason,
        requireActivity: typeof item.requireActivity === 'boolean' ? item.requireActivity : undefined,
      }))
  }
  return [...rows('runtime', runtime), ...rows('operations', operations)]
}
