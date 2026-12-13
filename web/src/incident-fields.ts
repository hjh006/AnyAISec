import type { GovernanceInput } from './governance-operations.ts'
import { validTimestamp } from './result-fields.ts'

export const incidentOwners: Record<string,string> = {
  privacy:'隐私', legal:'法务', security:'安全', operations:'运维', governance:'治理', compliance:'合规',
}
export const incidentReasons: Record<string,string> = {
  scope_verified:'已核实适用范围', scope_excluded:'范围已排除', pending_evidence:'待补充证据',
  statutory_trigger:'已核实法定触发条件', prior_decision:'依据既有判断',
}
export const incidentNotes: Record<string,string> = {
  evidence_reviewed:'已核对证据', scope_changed:'范围发生变化', missing_evidence:'缺少必要证据',
  conflict_declared:'已申明利益冲突', corrected:'已修正记录', withdrawn:'已撤回', cancelled:'已取消',
}
export const industryDecisions: Record<string,string> = {applicable:'适用', not_applicable:'不适用'}
export const channelLabels: Record<string,string> = {cac:'网信部门', industry:'行业主管部门', police:'公安机关', regulator:'其他监管机构'}
export const incidentRefPattern = 'ref:[a-f0-9]{32}'
const reference = new RegExp('^' + incidentRefPattern + '$')
export function incidentChannels(value: unknown): string[] {
  return typeof value === 'string' ? value.split(/\r?\n/).map(item=>item.trim()).filter(Boolean) : []
}
export function incidentCodeLabel(labels: Record<string,string>, value: string) {
  if (!value) return '未登记'
  return Object.hasOwn(labels, value) ? labels[value] : value
}

// The console shows dates in Beijing time. Only edits are converted back to
// RFC 3339. An unchanged signed or fractional-second instant stays intact.
export function incidentTime(value: unknown) {
  if (!validTimestamp(value)) return ''
  return new Date(Date.parse(value) + 8 * 3600000).toISOString().slice(0,19)
}
export function incidentInstant(value: string) {
  return value ? value + (value.length === 16 ? ':00' : '') + '+08:00' : ''
}

export function validateIncidentResult(input: GovernanceInput, now = Date.now()) {
  const {title,owner,applicability,applicabilityReason,receipts,details} = input
  if (input.kind !== 'incident' || (title !== 'incident' && !reference.test(title))) throw new Error('请选择自动编号，或填写客户侧事件代号。')
  if (!Object.hasOwn(incidentOwners,owner) && !reference.test(owner)) throw new Error('请选择责任团队或填写团队代号。')
  if (!['unknown','applicable','not_applicable'].includes(applicability) || !Object.hasOwn(incidentReasons,applicabilityReason))
    throw new Error('请核对适用性判断和依据。')
  if (input.regulationIds.length > 20 || new Set(input.regulationIds).size !== input.regulationIds.length)
    throw new Error('最多选择 20 项不重复的适用依据。')
  const {detectedAt,responseEndedAt,industryRule,channels = []} = details
  for (const instant of [detectedAt, ...(responseEndedAt ? [responseEndedAt] : [])]) {
    if (!validTimestamp(instant) || +instant.slice(0,4) < 2000 || +instant.slice(0,4) > 2200 || Date.parse(instant) > now + 300000)
      throw new Error('请核对发现和处置时间，填写已经发生的事实。')
  }
  if (responseEndedAt && Date.parse(String(responseEndedAt)) < Date.parse(String(detectedAt)))
    throw new Error('处置结束时间不能早于发现时间。')
  if (industryRule && (typeof industryRule !== 'string' || (!Object.hasOwn(industryDecisions,industryRule) && !reference.test(industryRule))))
    throw new Error('请核对并行行业报告义务。')
  if (!Array.isArray(channels) || channels.length > 20 || channels.some(value=>typeof value !== 'string' ||
      (!Object.hasOwn(channelLabels,value) && !reference.test(value)))) throw new Error('请选择报送渠道或使用客户侧渠道代号，最多 20 项。')
  const unique = new Set<string>()
  if (receipts.length > 50) throw new Error('最多关联 50 项回执。')
  for (const item of receipts) {
    if (!item.system || !channels.includes(item.system)) throw new Error('回执渠道必须与已选报送渠道一致。')
    const key = [item.purpose,item.evidenceId,item.system].join('/')
    if (unique.has(key)) throw new Error('同一渠道的相同用途和证据请勿重复登记。')
    unique.add(key)
  }
}
