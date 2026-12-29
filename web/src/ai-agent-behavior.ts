export const behaviorRules = {
  sensitive_then_tool: {
    label: '读取资料后调用工具',
    detail: '同一任务树中，资料读取和随后 30 分钟内的工具尝试涉及同一受管资料来源。两份回执均含敏感类别，请核对工具输入和接收方。现有证据无法证明数据已外发。',
  },
  repeated_denials: {
    label: '短时间内多次拒绝',
    detail: '同一任务树在 10 分钟内发起的请求中，至少 3 次在执行前被拒绝。时间按步骤准入计算，请核对任务授权和重试设置。'
  },
  blocked_tool_output: {
    label: '工具输出被拦截',
    detail: '网关已尝试调用工具并拦截输出。请到目标系统核实是否已完成写入或发送。',
  },
}
export const behaviorOutcomes = {
  succeeded: '执行成功', denied: '执行前拒绝', blocked_output: '输出被拦截', failed: '执行失败',
}
export const behaviorOperations = { rag: '资料检索', model: '模型调用', tool: '工具调用' }

export type BehaviorWindow = 24 | 168
export type BehaviorRule = keyof typeof behaviorRules
interface BehaviorStep {
  taskId: string
  parentTaskId?: string
  stepId: number
  receiptId: number
  settlementPending?: boolean
  kind: keyof typeof behaviorOperations
  outcome: keyof typeof behaviorOutcomes
  at: string
}
export interface AgentBehaviorFinding {
  rule: BehaviorRule
  severity: 'high' | 'medium'
  rootTaskId: string
  applicationRef: string
  principalRef: string
  occurredAt: string
  timeline: BehaviorStep[]
}
export interface AgentBehaviorReport {
  observation?: import('./behavior-evaluation').Observation
  evaluation?: import('./behavior-evaluation').Evaluation
  hours: BehaviorWindow
  generatedAt: string
  scannedSteps: number
  verifiedSteps: number
  rootCount: number
  findingCount: number
  truncated: boolean
  findings: AgentBehaviorFinding[]
}

const isTask = (id: string) => typeof id === 'string' && /^[A-Za-z0-9][A-Za-z0-9_.:-]{0,79}$/.test(id)
const isRow = (value: number) => Number.isSafeInteger(value) && value > 0

export function validBehaviorReport(report: AgentBehaviorReport, hours: BehaviorWindow) {
  return report?.hours === hours && Number.isFinite(Date.parse(report.generatedAt)) &&
    [report.scannedSteps, report.verifiedSteps, report.rootCount, report.findingCount]
      .every(n => Number.isSafeInteger(n) && n >= 0) &&
    report.verifiedSteps <= report.scannedSteps && typeof report.truncated === 'boolean' &&
    Array.isArray(report.findings) && report.findingCount >= report.findings.length &&
    (report.truncated || report.findingCount === report.findings.length) &&
    report.findings.every(finding => isTask(finding?.rootTaskId) && Object.hasOwn(behaviorRules, finding.rule) &&
      ['high', 'medium'].includes(finding.severity) && Number.isFinite(Date.parse(finding.occurredAt)) &&
      typeof finding.applicationRef === 'string' && typeof finding.principalRef === 'string' &&
      Array.isArray(finding.timeline) && finding.timeline.length > 0 && finding.timeline.every(step =>
        isTask(step?.taskId) && (!step.parentTaskId || isTask(step.parentTaskId)) &&
        isRow(step.stepId) && isRow(step.receiptId) && Number.isFinite(Date.parse(step.at)) &&
        Object.hasOwn(behaviorOperations, step.kind) && Object.hasOwn(behaviorOutcomes, step.outcome)))
}
