import { ApiError, describeError } from './api.ts'
import type { Check } from './workflow'

export const generalSourceKinds = { security_events: '安全事件集成', postgres_control: 'PostgreSQL 权限执行器' }
export const operationsSourceKinds = { ...generalSourceKinds, aidr: 'AIDR 信号' }
export type OperationsSourceKind = keyof typeof operationsSourceKinds
export interface OperationsSource {
  id: number; name: string; kind: OperationsSourceKind; ownerTeam: string
  scope: { jobId?: number; source?: string; host?: string; port?: number; database?: string; schemas?: string[] }
  createdAt: string; lastSeen?: string; revokedAt?: string
}
export interface OperationsOverview {
  generatedAt: string; windowDays: number
  counts: { sources: number; events: number; openEvents: number; controls: number; pendingApprovals: number; appliedControls: number; overdueRisks: number }
  teams: { name: string; assets: number; checks: number; openChecks: number; overdue: number }[]
  trend: { day: string; events: number; verified: number }[]
}
export const securityEventCategoryLabels: Record<string, string> = {
  api: 'API 安全', data_leak: '数据泄露信号', access: '访问控制', config: '配置风险', malware: '恶意活动信号', backup: '备份安全', key: '密钥安全', custom: '自定义信号',
}
export const securityEventOutcomeLabels: Record<string, string> = { observed: '来源报告发现', cleared: '来源报告消除', activity: '来源活动审计' }
const hostProtectionRuleLabels = new Map([
  ['status:tampered', '主机防护状态疑似篡改'],
  ['status:lsm-off', '内核安全模块未启用'],
  ['status:degraded', '主机防护降级'],
  ['kernel-obs.priv', '内核凭据异常'],
  ['kernel-obs.file', '监测到文件以写入模式打开'],
])

export function securityEventRuleLabel(rule?: string) {
  if (!rule) return '安全信号'
  if (!rule.startsWith('shirudo:')) return rule
  return hostProtectionRuleLabels.get(rule.slice('shirudo:'.length)) ?? '主机防护信号'
}

export function securityEventReferenceLabel(reference?: string) {
  if (!reference) return '—'
  return /^shirudo:(?:status|kernel-obs):([a-f0-9]{64})$/.exec(reference)?.[1] ?? reference
}

export function securityEventCheckNote(note: string) {
  return note.replace(
    /^(外部安全信号：)(shirudo:[\w.:-]+)(。该结果为已授权来源的声明，需结合范围和证据复核。)$/,
    (_, intro: string, rule: string, end: string) => intro + securityEventRuleLabel(rule) + end,
  )
}

export function securityEventEvidenceSummary(evidence: { sourceRecord: string; summary: string }) {
  if (!/^operations-event:[1-9]\d*$/.test(evidence.sourceRecord)) return evidence.summary
  return evidence.summary.replace(
    /^(来源声明 .* · 规则 )(shirudo:[\w.:-]+)( · 类别 )/,
    (_, intro: string, rule: string, next: string) => intro + securityEventRuleLabel(rule) + next,
  )
}

export const operationsSeverityLabels: Record<string, string> = { low: '低', medium: '中', high: '高', critical: '严重' }
export interface OperationsSecurityEvent {
  id: number; sourceId: number; source: string; eventId: string; observedAt: string
  category: string; rule: string; severity: string; outcome: string
  assetId?: number; checkId: number; checkStatus: Check['status'] | ''
  service?: string; method?: string; route?: string; count: number; windowSeconds: number
}
export const controlKindLabels = { block_api: '临时阻断 API', revoke_select: '撤销表级 SELECT' }
export const controlStatusLabels: Record<string, string> = {
  proposed: '待独立审批', approved: '已审批 · 待来源执行', applied: '来源回执执行成功', failed: '来源回执执行失败', rollback_requested: '已申请回滚 · 待回执', rolled_back: '来源回执已回滚',
}
export const controlEventLabels: Record<string, string> = {
  proposed: '创建处置申请', created: '创建处置申请', approved: '独立审批', applied: '来源执行回执', failed: '失败回执', rollback_requested: '申请回滚', rolled_back: '回滚回执', expired: '有效期到期',
}
export interface ControlActionInput {
  kind: keyof typeof controlKindLabels; runtimeSourceId?: number; operationsSourceId?: number; assetId?: number; checkId?: number
  method?: string; route?: string; role?: string; reason: string; durationMinutes: number
}
export interface ControlResult {
  phase: string; success: boolean; code: string; hadSelect?: boolean; hasSelect?: boolean; observedAt: string
}
export interface ControlAction {
  id: number; kind: keyof typeof controlKindLabels; actor: string; approvedBy?: string
  runtimeSourceId?: number; operationsSourceId?: number; assetId?: number; checkId?: number
  spec: { service?: string; method?: string; route?: string; host?: string; port?: number; database?: string; schema?: string; table?: string; role?: string; expectedSelect: boolean }
  reason: string; status: string; revision: number; result?: ControlResult; expiresAt: string; createdAt: string; updatedAt: string
  receipts?: { revision: number; result: ControlResult; digest: string; receivedAt: string }[]
  events?: { action: string; actor: string; note: string; automated: boolean; createdAt: string }[]
}
export interface OperationsRuntimeSource { id: number; name: string; service: string; kind: 'gateway' | 'otlp'; revokedAt?: string }
export interface OperationsRuntimeRoute { sourceId: number; source: string; service: string; method: string; route: string }
const controlResultLabels: Record<string, string> = {
  route_blocked: '阻断规则已加载', route_released: '阻断规则已移除', select_revoked: 'SELECT 授权已撤销', select_restored: '原始授权已恢复',
  scope_changed: '来源范围已变化', database_unavailable: '来源数据库当前不可用', configuration_mismatch: '执行器配置与绑定范围不一致',
  applied: '已执行', blocked: '阻断规则已加载', revoked: 'SELECT 授权已撤销', rolled_back: '已回滚', restored: '原始授权已恢复',
  expired: '动作已到期', already_absent: '原先未有该授权', already_applied: '目标状态已符合', source_unavailable: '来源不可用',
  scope_mismatch: '来源范围与申请不一致', stale_scope: '来源范围已变化', permission_denied: '执行账号权限不足', execution_failed: '来源执行失败', rollback_failed: '来源回滚失败',
}
export function controlResultLabel(code: string) { return controlResultLabels[code] || '查看来源回执与执行记录（' + code + '）' }
export function controlEventNote(note: string, automated: boolean) { return automated ? controlResultLabels[note] || note : note }

export interface OperationsPage<T> {
  items: T[]
  limit?: number
  hasMore?: boolean
  nextCursor?: string
}

export interface OperationsEventsFilter {
  sourceId?: number
  category?: string
  severity?: string
  openOnly?: boolean
  before?: string
  limit?: number
}

export function operationsEventsQuery(filter: OperationsEventsFilter) {
  const params = new URLSearchParams()
  const limit = Number.isInteger(filter.limit) && (filter.limit as number) >= 1 && (filter.limit as number) <= 100 ? filter.limit! : 25
  params.set('limit', String(limit))
  if (filter.before) params.set('before', filter.before)
  if (filter.sourceId && Number.isSafeInteger(filter.sourceId) && filter.sourceId > 0) params.set('sourceId', String(filter.sourceId))
  if (filter.category) params.set('category', filter.category)
  if (filter.severity) params.set('severity', filter.severity)
  if (filter.openOnly) params.set('openOnly', 'true')
  return params.toString()
}

export function operationsControlsQuery(filter: { status?: string; before?: string; limit?: number }) {
  const params = new URLSearchParams()
  const limit = Number.isInteger(filter.limit) && (filter.limit as number) >= 1 && (filter.limit as number) <= 100 ? filter.limit! : 25
  params.set('limit', String(limit))
  if (filter.before) params.set('before', filter.before)
  if (filter.status) params.set('status', filter.status)
  return params.toString()
}

export interface EvidenceDeliveryTarget {
  id: number
  name: string
  endpoint: string
  enabled: boolean
  revision: number
  createdAt: string
  hasToken: boolean
  autoEvents?: boolean
  minSeverity?: string
}

export interface EvidenceDeliveryRecord {
  id: number
  publicationId?: number
  resourceKind?: string
  resourceId?: number
  targetId: number
  targetName: string
  status: string
  attempts: number
  payloadDigest: string
  remoteRef: string
  errorCode: string
  createdAt: string
  deliveredAt?: string
}

export const deliveryStatusLabels: Record<string, string> = {
  queued: '已排队 · 等待客户侧执行器',
  delivering: '客户侧交付中',
  accepted: '接收方已确认接收',
  failed: '交付失败 · 可重试',
  cancelled: '已取消',
}

export type AsyncResourceStatus = 'idle' | 'loading' | 'ready' | 'error' | 'session_expired'

export interface AsyncResourceState<T> {
  status: AsyncResourceStatus
  items: T[]
  loaded: boolean
  error: string
  requestId: number
}

export interface RequestFailure {
  sessionExpired: boolean
  message: string
}

export function classifyRequestFailure(caught: unknown): RequestFailure {
  const sessionExpired = caught instanceof ApiError && caught.status === 401
  return { sessionExpired, message: describeError(caught) }
}

export function createAsyncResourceState<T>(): AsyncResourceState<T> {
  return { status: 'idle', items: [], loaded: false, error: '', requestId: 0 }
}

export function beginAsyncResourceLoad<T>(state: AsyncResourceState<T>): AsyncResourceState<T> {
  return {
    ...state,
    status: 'loading',
    error: '',
    requestId: state.requestId + 1,
  }
}

export function completeAsyncResourceLoad<T>(
  state: AsyncResourceState<T>,
  requestId: number,
  items: T[],
): { state: AsyncResourceState<T>; applied: boolean } {
  if (requestId !== state.requestId) return { state, applied: false }
  return {
    state: {
      status: 'ready',
      items,
      loaded: true,
      error: '',
      requestId,
    },
    applied: true,
  }
}

export function failAsyncResourceLoad<T>(
  state: AsyncResourceState<T>,
  requestId: number,
  failure: RequestFailure,
): { state: AsyncResourceState<T>; applied: boolean; sessionExpired: boolean } {
  if (requestId !== state.requestId) return { state, applied: false, sessionExpired: false }
  if (failure.sessionExpired) {
    return {
      state: {
        ...state,
        status: 'session_expired',
        error: failure.message || '登录已失效，请重新登录。',
      },
      applied: true,
      sessionExpired: true,
    }
  }
  return {
    state: {
      ...state,
      status: 'error',
      error: failure.message || '服务暂时无法完成请求，请稍后重试。',
    },
    applied: true,
    sessionExpired: false,
  }
}

export interface DeliveryTargetPanelView {
  kind: 'loading' | 'ready' | 'empty' | 'error' | 'session_expired'
  enabledTargets: EvidenceDeliveryTarget[]
  staleError: string
}

export function deliveryTargetPanelView(state: AsyncResourceState<EvidenceDeliveryTarget>): DeliveryTargetPanelView {
  const enabledTargets = state.items.filter(target => target.enabled)
  if (state.status === 'session_expired') return { kind: 'session_expired', enabledTargets: [], staleError: '' }
  if (state.status === 'error') {
    if (state.loaded && enabledTargets.length > 0) return { kind: 'ready', enabledTargets, staleError: state.error }
    return { kind: 'error', enabledTargets: [], staleError: '' }
  }
  if (state.status === 'idle' || (state.status === 'loading' && (!state.loaded || enabledTargets.length === 0))) {
    return { kind: 'loading', enabledTargets: [], staleError: '' }
  }
  if (enabledTargets.length > 0) return { kind: 'ready', enabledTargets, staleError: '' }
  return { kind: 'empty', enabledTargets: [], staleError: '' }
}

export function resourceCountTag(state: AsyncResourceState<unknown>): string {
  if (state.status === 'session_expired') return '登录已失效'
  if (state.status === 'error') return '加载失败'
  if (state.status === 'idle' || (state.status === 'loading' && !state.loaded)) return '加载中…'
  return state.items.length.toLocaleString('zh-CN')
}

export function reconcileEnabledDeliveryTargetId(currentId: string, targets: EvidenceDeliveryTarget[]): string {
  const enabled = targets.filter(target => target.enabled)
  if (!enabled.length) return ''
  if (currentId && enabled.some(target => String(target.id) === currentId)) return currentId
  return String(enabled[0].id)
}

export function reconcileSelectedRecordId<T extends { id: number | string }>(currentId: string, items: T[]): string {
  if (!currentId) return ''
  return items.some(item => String(item.id) === currentId) ? currentId : ''
}

export interface EventDeliveryScope {
  eventId: number
  targetId: number
}

export interface ScopedEventDeliveryReceipt {
  eventId: number
  targetId: number
  targetName: string
  receipt: EvidenceDeliveryRecord
}

export interface EventDeliveryState {
  inFlight: Record<string, number>
  latestSeq: Record<string, number>
  receipts: Record<string, ScopedEventDeliveryReceipt>
  errors: Record<string, string>
  nextSeq: number
}

export interface EventDeliverySelectionView {
  busy: boolean
  receipt: ScopedEventDeliveryReceipt | null
  error: string
}

function positiveSafeInt(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value > 0
}

export function eventDeliveryKey(eventId: number, targetId: number): string {
  return `${eventId}:${targetId}`
}

export function createEventDeliveryState(): EventDeliveryState {
  return { inFlight: {}, latestSeq: {}, receipts: {}, errors: {}, nextSeq: 0 }
}

export function receiptMatchesEventDeliveryScope(
  entry: ScopedEventDeliveryReceipt | null | undefined,
  selection: { eventId?: number | null; targetId?: number | null },
): boolean {
  if (!entry || !positiveSafeInt(selection.eventId) || !positiveSafeInt(selection.targetId)) return false
  if (entry.eventId !== selection.eventId || entry.targetId !== selection.targetId) return false
  if (entry.receipt.resourceKind && entry.receipt.resourceKind !== 'security_event') return false
  if (entry.receipt.resourceId !== undefined && entry.receipt.resourceId !== selection.eventId) return false
  return entry.receipt.targetId === selection.targetId
}

export function beginEventDelivery(
  state: EventDeliveryState,
  scope: EventDeliveryScope,
): { state: EventDeliveryState; requestSeq: number; started: boolean } {
  if (!positiveSafeInt(scope.eventId) || !positiveSafeInt(scope.targetId)) {
    return { state, requestSeq: 0, started: false }
  }
  const key = eventDeliveryKey(scope.eventId, scope.targetId)
  if (state.inFlight[key] !== undefined) return { state, requestSeq: 0, started: false }
  const requestSeq = state.nextSeq + 1
  const errors = { ...state.errors }
  delete errors[key]
  return {
    state: {
      ...state,
      inFlight: { ...state.inFlight, [key]: requestSeq },
      latestSeq: { ...state.latestSeq, [key]: requestSeq },
      errors,
      nextSeq: requestSeq,
    },
    requestSeq,
    started: true,
  }
}

export function completeEventDelivery(
  state: EventDeliveryState,
  params: { scope: EventDeliveryScope; targetName: string; requestSeq: number; receipt: EvidenceDeliveryRecord },
): { state: EventDeliveryState; applied: boolean; mismatched: boolean; toastTitle: string } {
  const key = eventDeliveryKey(params.scope.eventId, params.scope.targetId)
  const inFlight = { ...state.inFlight }
  if (inFlight[key] === params.requestSeq) delete inFlight[key]

  if (state.latestSeq[key] !== params.requestSeq) {
    return { state: { ...state, inFlight }, applied: false, mismatched: false, toastTitle: '' }
  }

  const kindOk = !params.receipt.resourceKind || params.receipt.resourceKind === 'security_event'
  const receiptEventId = params.receipt.resourceId ?? params.scope.eventId
  const matchesScope = kindOk && receiptEventId === params.scope.eventId && params.receipt.targetId === params.scope.targetId

  if (!matchesScope) {
    return {
      state: {
        ...state,
        inFlight,
        errors: {
          ...state.errors,
          [key]: '返回的交付回执与所选事件或接收方不一致，请前往全部回执核对。',
        },
      },
      applied: false,
      mismatched: true,
      toastTitle: '',
    }
  }

  const resolvedTargetName = params.receipt.targetName || params.targetName
  const errors = { ...state.errors }
  delete errors[key]
  const toastTitle = resolvedTargetName
    ? `已提交事件 #${receiptEventId} 至「${resolvedTargetName}」的交付任务`
    : `已提交事件 #${receiptEventId} 的交付任务`

  return {
    state: {
      ...state,
      inFlight,
      errors,
      receipts: {
        ...state.receipts,
        [key]: {
          eventId: receiptEventId,
          targetId: params.receipt.targetId,
          targetName: resolvedTargetName,
          receipt: params.receipt,
        },
      },
    },
    applied: true,
    mismatched: false,
    toastTitle,
  }
}

export function failEventDelivery(
  state: EventDeliveryState,
  params: { scope: EventDeliveryScope; targetName: string; requestSeq: number; failure: RequestFailure },
): { state: EventDeliveryState; applied: boolean; sessionExpired: boolean; toastTitle: string; errorMessage: string } {
  const key = eventDeliveryKey(params.scope.eventId, params.scope.targetId)
  const inFlight = { ...state.inFlight }
  if (inFlight[key] === params.requestSeq) delete inFlight[key]

  if (state.latestSeq[key] !== params.requestSeq) {
    return { state: { ...state, inFlight }, applied: false, sessionExpired: false, toastTitle: '', errorMessage: '' }
  }

  if (params.failure.sessionExpired) {
    return {
      state: { ...state, inFlight },
      applied: true,
      sessionExpired: true,
      toastTitle: '',
      errorMessage: params.failure.message,
    }
  }

  const errorMessage = params.failure.message || '无法完成交付请求，请稍后重试。'
  const toastTitle = params.targetName
    ? `事件 #${params.scope.eventId} 至「${params.targetName}」交付提交失败`
    : `事件 #${params.scope.eventId} 交付提交失败`

  return {
    state: {
      ...state,
      inFlight,
      errors: { ...state.errors, [key]: errorMessage },
    },
    applied: true,
    sessionExpired: false,
    toastTitle,
    errorMessage,
  }
}

export function selectEventDeliveryView(
  state: EventDeliveryState,
  selection: { eventId?: number | null; targetId?: number | null },
): EventDeliverySelectionView {
  if (!positiveSafeInt(selection.eventId) || !positiveSafeInt(selection.targetId)) {
    return { busy: false, receipt: null, error: '' }
  }
  const key = eventDeliveryKey(selection.eventId, selection.targetId)
  const entry = state.receipts[key]
  return {
    busy: state.inFlight[key] !== undefined,
    receipt: receiptMatchesEventDeliveryScope(entry, selection) ? entry : null,
    error: state.errors[key] || '',
  }
}
