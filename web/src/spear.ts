import { validTimestamp } from './result-fields.ts'
import { spearScopes, type SpearScope } from './ai-gateway-workloads.ts'

// These labels describe server decisions only. The console cannot submit
// a target, pass a gate, arm a case or initiate isolation.
export const singleCredentialRules = [
  { key: 'scope', name: '工作区与时效', detail: '租户可用，版本与检测时一致，观察期仍有效。' },
  { key: 'identity', name: '工作负载身份', detail: '短期凭据绑定唯一有效的工作负载身份，同一绑定没有其他有效凭据。' },
  { key: 'gateway', name: '网关授权', detail: '网关已启用，版本与目录摘要一致，调用主体的授权仍有效。' },
  { key: 'credential', name: '凭据状态', detail: '同一凭据和所属应用均已启用，凭据未过期、未被撤销。' },
  { key: 'incident', name: '签名阻断', detail: '未结案的 P1 网关预警有签名拒绝回执，凭据和网关版本均匹配。' },
  { key: 'fresh', name: '最新证据', detail: '同一预警近 30 秒内有新阻断。只计未重放且传输延迟不超过 10 秒的回执。' },
  { key: 'volume', name: '持续强度', detail: '近 2 分钟至少 6 个不同请求 ID 被阻断，发生时间和接收时间各自跨度均不少于 15 秒。' },
  { key: 'diversity', name: '交叉验证', detail: '提示注入和工具滥用各至少 2 次，至少 2 个独立注册的网关节点各自检测到两类信号。' },
  { key: 'quiet', name: '业务影响', detail: '没有在途调用或活跃任务，近 2 分钟内没有正常调用、任务活动或凭据换绑。' },
  { key: 'budget', name: '隔离限额', detail: '同一凭据近 5 分钟未隔离，自动策略无冲突。工作区每小时最多隔离一次。' },
] as const

export const spearRules = [
  { key: 'scope', name: '租户与时效', detail: '租户正常，租户与访问版本未变化，观察窗口仍有效。' },
  { key: 'identity', name: '工作负载身份', detail: '核对绑定、修订、网关及目录授权。若要求持有证明，须绑定客户端证书。' },
  { key: 'lineage', name: '凭据关联', detail: '目标凭据未过期或撤销，应用启用。跨凭据只认同一绑定与修订。' },
  { key: 'proof', name: '证据真实性', detail: '首条拒绝有签名与请求引用，节点及密钥版本有效。传输延迟不超过 10 秒。' },
  { key: 'severity', name: '事件严重性', detail: '近 2 分钟内，未结案的 P1 网关预警至少有 6 个去重后的有效阻断请求。' },
  { key: 'sustained', name: '持续强度', detail: '发生和接收跨度均不少于 15 秒。目标凭据近 30 秒仍有新阻断。' },
  { key: 'diversity', name: '交叉验证', detail: '注入、工具滥用各至少 2 次，至少 2 个登记网关节点各自检测到两类信号。' },
  { key: 'quiet', name: '正常业务排除', detail: '无在途调用或活跃任务，近 2 分钟无正常调用、任务活动或任务租约换绑。' },
  { key: 'impact', name: '影响范围', detail: '排除共享、关键和演练用途。专用绑定还须逐枚核验双信号和证书一致性。' },
  { key: 'budget', name: '处置安全', detail: '策略无冲突，冷却期与限额允许。仅 L1、L2 处置及其恢复期允许升级。' },
] as const

// Level descriptions are policy scope, not receipts. The server alone
// selects the level. A high hit count must never make the UI infer execution.
export const spearLevels = [
  { id: 1, name: '流量限制', label: 'Restriction', duration: 1, recovery: 30, threshold: '6 次阻断', detail: '仅允许受限的普通模型请求，暂停工具、任务和知识检索。' },
  { id: 2, name: '凭据隔离', label: 'Containment', duration: 2, recovery: 30, threshold: '8 次阻断', detail: '隔离涉事凭据。专用绑定下的其他凭据保留 L1 限制。' },
  { id: 3, name: '身份冻结', label: 'Lockdown', duration: 5, recovery: 60, threshold: '10 次阻断或至少 2 枚凭据各有双信号', detail: '冻结专用绑定的新准入、凭据签发和任务续租。' },
  { id: 4, name: '联动隔离', label: 'Quarantine', duration: 10, recovery: 60, threshold: '12 次阻断或 1 次历史处置', detail: '冻结身份，暂停 Agent、MCP 和外发，按授权联动受管终端。' },
  { id: 5, name: '紧急保护', label: 'Emergency Shield', duration: 15, recovery: 120, threshold: '16 次阻断或 2 次历史处置', detail: '延长绑定冻结与联动保护，保留审计和回执，分阶段恢复。' },
] as const

export const spearCapabilities = [
  { name: '跨凭据风险关联', scope: '专用绑定', detail: '同一绑定及修订下的有效证据可跨短期凭据累计。换凭据本身不计为攻击。' },
  { name: '身份限时冻结', scope: 'L3–L5', detail: '暂时拒绝原绑定同一修订的新准入。换发短期凭据仍受限。' },
  { name: '暂停签发', scope: 'L3–L5', detail: '冻结期间，暂停签发原绑定同一修订的短期凭据。' },
  { name: '会话与任务隔离', scope: '受限凭据', detail: '暂停新的任务调用和续租。已派发的操作无法追溯撤回。' },
  { name: '临时权限降级', scope: '专用绑定', detail: '限流期间暂停工具和知识检索，减少敏感读取和业务写入。' },
  { name: '外发控制', scope: '身份冻结期间', detail: '在网关准入时拦截该绑定新的模型和工具外发。' },
  { name: 'Agent 隔离', scope: '身份冻结期间', detail: '停止经该身份提交的新 Agent 调用。已运行的本地进程不受此操作控制。' },
  { name: 'MCP 工具限制', scope: '专用绑定', detail: '暂停经该绑定和网关路由的工具调用，包括 MCP 工具。' },
  { name: '资源消耗限制', scope: '限流与恢复期', detail: '每个专用绑定 30 秒内最多 2 次请求，同时最多 1 次。输入字节数与最大输出 Token 数之和每次不得超过 1024。' },
  { name: '受管终端联动', scope: 'L4–L5', detail: '仅限专用授权映射，须强制 mTLS、匹配登记的证书指纹并核实终端心跳。租约最长 15 秒，实际隔离与解除以回执为准。' },
  { name: '凭据持有证明', scope: 'mTLS', detail: '采用证书绑定时，兑换、调用和续租都须使用同一张受信任的客户端证书。' },
  { name: '自动恢复与复发检测', scope: '专用绑定', detail: '主处置结束后限流恢复。复发只计同一绑定与修订在近 1 小时启动且已自然恢复的 L2 及以上处置。再次处置须重验十项条件。' },
] as const

export const spearEndpointLabels = {
  none: '暂无终端回执',
  pending: '等待终端确认',
  isolated: '终端已确认隔离',
  released: '终端已确认解除',
  expired: '租约已过期，解除未获确认',
  unconfirmed: '执行结果未确认',
}

export const spearStates = {
  watching: '观察中', active: '隔离中', recovering: '恢复中', expired: '已到期', cancelled: '已终止', released: '已解除',
}

export interface SpearRecord {
  id: number
  caseId: number
  credentialId: number
  gatewayRevision: number
  state: keyof typeof spearStates
  automatic: boolean
  createdAt: string
  expiresAt: string
  until?: string
  releasedAt?: string
  enforcedAt?: string
  canStop: boolean
  hits: number
  injections: number
  toolAbuses: number
  nodes: number
  gates: { key: typeof spearRules[number]['key'] | typeof singleCredentialRules[number]['key']; passed: boolean }[]
  level?: typeof spearLevels[number]['id']
  scopeType?: SpearScope
  bindingId?: number
  credentialCount?: number
  previousIncidents?: number
  mtlsBound?: boolean
  recoveryUntil?: string
  endpointStatus?: keyof typeof spearEndpointLabels
  endpointUntil?: string
}
export interface SpearSnapshot { records: SpearRecord[] }

function positive(n: number) { return Number.isSafeInteger(n) && n > 0 }
function count(n: number) { return Number.isSafeInteger(n) && n >= 0 }
function matchRules(gates: SpearRecord['gates'], rules: readonly { key: string }[]) {
  return gates.length === rules.length && rules.every(({ key }, i) => gates[i]?.key === key && typeof gates[i].passed === 'boolean')
}
export function singleCredentialSnapshot(r: SpearRecord) {
  return r.automatic && matchRules(r.gates, singleCredentialRules)
}

function validRecord(r: SpearRecord) {
  if (!positive(r?.id) || !positive(r.caseId) || !positive(r.credentialId) || !positive(r.gatewayRevision) ||
    typeof r.state !== 'string' || !Object.hasOwn(spearStates, r.state) ||
    typeof r.automatic !== 'boolean' || typeof r.canStop !== 'boolean' ||
    !validTimestamp(r.createdAt) || !validTimestamp(r.expiresAt) ||
    ![r.until, r.releasedAt, r.enforcedAt, r.recoveryUntil, r.endpointUntil].every(t => t === undefined || validTimestamp(t))) return false
  if ((r.state === 'active' || r.state === 'recovering') && (!r.until || r.releasedAt) ||
      r.state === 'recovering' && !r.recoveryUntil ||
      r.state === 'released' && (!r.until || !r.releasedAt) ||
      r.state === 'watching' && (!r.automatic || r.until) ||
      r.state === 'cancelled' && r.until ||
      r.canStop && r.state !== 'active' && r.state !== 'recovering') return false
  if (r.level !== undefined && !spearLevels.some(level => level.id === r.level) ||
      r.scopeType !== undefined && (typeof r.scopeType !== 'string' || !Object.hasOwn(spearScopes, r.scopeType)) ||
      r.bindingId !== undefined && !positive(r.bindingId) ||
      r.credentialCount !== undefined && !count(r.credentialCount) ||
      r.previousIncidents !== undefined && !count(r.previousIncidents) ||
      r.mtlsBound !== undefined && typeof r.mtlsBound !== 'boolean' ||
      r.endpointStatus !== undefined && (typeof r.endpointStatus !== 'string' || !Object.hasOwn(spearEndpointLabels, r.endpointStatus))) return false

  // Manual holds and old automatic decisions retain their original labels.
  const endpointReceipt = r.endpointStatus && r.endpointStatus !== 'none'
  if (!r.automatic) return !r.level && !r.recoveryUntil && !endpointReceipt
  if (![r.hits, r.injections, r.toolAbuses, r.nodes].every(count) || !Array.isArray(r.gates)) return false
  if (r.until && !r.gates.every(gate => gate?.passed === true)) return false
  if (singleCredentialSnapshot(r)) return !r.level && !r.recoveryUntil && !endpointReceipt
  if (!matchRules(r.gates, spearRules)) return false
  if (r.until && !r.level) return false
  if (r.until && r.scopeType !== 'dedicated' && (r.scopeType || r.level !== 2)) return false
  if (r.recoveryUntil && (!r.until || r.scopeType !== 'dedicated' || Date.parse(r.recoveryUntil) < Date.parse(r.until))) return false
  if (endpointReceipt && (!r.until || !r.level || r.level < 4 || r.scopeType !== 'dedicated')) return false
  return true
}

export function validSpearSnapshot(s: SpearSnapshot) {
  return Array.isArray(s?.records) && s.records.every(validRecord) &&
    new Set(s.records.map(r => r.id)).size === s.records.length
}

export function selectedSpearRecord(records: SpearRecord[], choice?: number) {
  return records.find(r => r.id === choice) ?? records.find(r => r.state === 'active') ??
    records.find(r => r.state === 'recovering') ?? records.find(r => r.state === 'watching') ?? records[0]
}

export function spearStateLabel(r: SpearRecord) {
  if (r.state === 'active' && r.level) return ['限流中', '隔离中', '冻结中', '联动处置中', '紧急保护中'][r.level - 1]
  if (r.state === 'cancelled') return '未执行'
  return spearStates[r.state]
}

export function spearDecisionNote(r: SpearRecord) {
  if (!r.automatic || singleCredentialSnapshot(r)) return '历史记录沿用当时的凭据范围和截止时间。'
  if (r.state === 'recovering') return '主处置已结束，专用绑定仍受恢复期限流。到期后网关继续核验原有授权。'
  if (r.state === 'expired') return r.until ? '本次处置已到期。已失效的凭据不会恢复有效。' : '观察已到期，未执行处置。'
  if (r.state === 'released') return r.scopeType === 'dedicated'
    ? '本条限制已结束。同一绑定如有升级处置，请核对新记录。'
    : '已提前解除本次限制。原有网关策略仍然有效。'
  if (r.scopeType && r.scopeType !== 'dedicated') return spearScopes[r.scopeType] + '不参与自动处置。'
  if (r.gates.some(g => !g.passed && g.key === 'quiet')) return '正常业务排除未通过，本次未执行处置。'
  if (r.state === 'cancelled') return '本次观察已终止，未执行处置。'
  if (r.state === 'watching') return r.gates.every(g => g.passed)
    ? '等待后台重新核验并提交，目前尚未执行。'
    : '条件未全部通过，尚未执行处置。'
  if (!r.scopeType) return '仅隔离这枚短期凭据，其他凭据不受本次隔离影响。'
  return spearLevels.find(level => level.id === r.level)?.detail
}

// Emergency release is the only mutation. Require the same record object
// throughout confirmation, so polling cannot silently swap the target.
export function spearRelease(s: SpearSnapshot, role: string, record: SpearRecord) {
  if (!['owner', 'reviewer'].includes(role) || !s.records.includes(record) || !record.canStop ||
    !['active', 'recovering'].includes(record.state) || !record.until || record.releasedAt || !validRecord(record)) return
  return { action: 'stop', id: record.id }
}
