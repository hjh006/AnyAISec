export const workKinds = {
  policy: '策略验证', execution: '执行核查', behavior: '行为分析', defense: '防护预警', event: '安全事件',
  data_case: '数据调查', finding: '运行发现', supply: '供应链', transfer: '数据外发', contract: '接口契约', data_link: '资产与资料',
}
export const workStates = { open: '待认领', assigned: '处理中', submitted: '待复核', closed: '已关闭' }
export const resolutions = {
  remediated: '已整改', verified_effect: '确认发生实际操作', no_effect: '确认未生效', corrected: '已取得更正依据',
  false_positive: '已确认误报', accepted_change: '已确认授权变更',
}
export const workActions: Record<string, string> = {
  opened: '登记', claim: '认领', assign: '分派', submit: '提交复核', approve: '复核通过',
  return: '退回处理', escalate: '超期升级', retested: '原范围复测通过', regressed: '新增风险，重新处理',
}
export type WorkKind = keyof typeof workKinds
export type Resolution = keyof typeof resolutions
export interface SecurityWork {
  id: number
  state: keyof typeof workStates
  priority: number
  revision: number
  kind: WorkKind
  signal: string
  caseId: number
  sourceId?: number
  sourceRef?: string
  ownerId?: number
  submittedBy?: number
  reviewedBy?: number
  resolution?: Resolution
  evidenceDigest?: string
  originRunId?: number
  latestRunId?: number
  recoveryRunId?: number
  openedAt: string
  lastSeen: string
  dueAt: string
  overdue: boolean
  escalatedAt?: string
  closedAt?: string
}
interface WorkEvent {
  revision: number
  actorId?: number
  assignedTo?: number
  action: string
  resolution?: Resolution
  evidenceDigest?: string
  at: string
}
export interface WorkDetail {
  item: SecurityWork
  events: WorkEvent[]
  earlier: boolean
  canReview: boolean
  receiptAvailable?: boolean
  gatewayEvidence?: { attemptRef: string; observedAt: string; receivedAt: string; subsequentlySettled: boolean }
}

export function independentReceipt(detail: WorkDetail) {
  const { kind, signal, sourceId } = detail.item
  return kind === 'execution' && ['execution_unknown','execution_conflict'].includes(signal) && detail.receiptAvailable && sourceId
    ? sourceId : undefined
}
export interface WorkQueue {
  items: SecurityWork[]
  total: number
  overdue: number
  actorId: number
  assignees: { id: number; name: string }[]
}

export function validResolutions(item: Pick<SecurityWork,'kind'|'recoveryRunId'>): Resolution[] {
  if (item.kind === 'execution') return ['verified_effect','no_effect','corrected']
  if (item.kind === 'policy') return item.recoveryRunId ? ['remediated'] : []
  return ['remediated','false_positive','accepted_change']
}

export function isDigest(value: string) { return /^[a-f0-9]{64}$/.test(value) }

export async function localEvidenceDigest(file: Blob) {
  if (file.size < 1 || file.size > 16 * 1024 * 1024) throw new Error('请选择非空且不超过 16 MB 的文件，或直接输入 SHA-256 摘要。')
  if (!globalThis.crypto?.subtle) throw new Error('当前环境不支持本地计算，请使用安全连接或输入 SHA-256 摘要。')
  const bytes = await crypto.subtle.digest('SHA-256', await file.arrayBuffer())
  return Array.from(new Uint8Array(bytes), n => n.toString(16).padStart(2,'0')).join('')
}
