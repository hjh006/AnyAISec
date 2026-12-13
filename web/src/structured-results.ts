import { validTimestamp } from './result-fields.ts'
import { resultKinds } from './market-review.ts'

export interface StructuredRecord {
  id: number
  result: {
    eventId: string; observedAt: string; kind: string; stage: string; code: string; decision: string
    attemptId?: string; runtimeVersion?: string; inspectionVersion?: string; mediaVersion?: string
    categories?: string[]; mediaCount?: number; checkedCount?: number; matchedCount?: number; failedCount?: number
    execution: { attempted: boolean; outcome: string; httpStatus?: number; outputReleased?: boolean }
    usage?: { source?: string; inputTokens: number; outputTokens: number; totalTokens: number }
  }
}
export interface StructuredPage { items: StructuredRecord[]; nextCursor: number; hasMore: boolean }
export const kinds: Record<string, string> = {
  model: '模型调用', tool: '工具调用', rag: '知识检索', output: '输出检查', unknown: '未分类',
  ...Object.fromEntries(Object.entries(resultKinds).filter(([key]) => key !== 'gateway' && key !== 'other')),
}
export const decisions: Record<string, string> = {allow:'允许', deny:'拒绝', approval_required:'需审批', unknown:'待确认'}
export const stages: Record<string,string> = {decision:'策略判定',prepared:'准备执行',completed:'处理结束'}
export const outcomes: Record<string,string> = {
  not_attempted: '未尝试执行', succeeded: '执行成功', failed: '执行失败', unknown: '状态未知', blocked_output: '输出已拦截',
}
export const reasonNames: Record<string,string> = {
  allowed: '策略允许', processed: '已完成检查', incomplete: '检查未完成', policy_denied: '策略拒绝',
  execution_error: '执行异常', policy_evaluated: '已评估策略', input_category_denied: '输入分类受限',
  output_category_denied: '输出分类受限', model_input_category_denied: '模型输入受限',
  model_output_category_denied: '模型输出受限', document_category_denied: '资料分类受限',
  tool_input_category_denied: '工具输入受限', document_acl_denied: '无资料访问权限',
  model_not_allowed: '模型未授权', tool_not_allowed: '工具未授权', destination_privacy_terms_denied: '目标隐私条款不符',
  destination_handling_missing_or_expired: '目标处理声明缺失或过期', model_region_denied: '模型所在区域受限',
  tool_action_or_target_denied: '工具动作或目标受限', tool_argument_denied: '工具参数受限',
  tool_approval_required_or_mismatched: '缺少匹配审批', input_configured_pattern_match: '输入命中规则',
  output_configured_pattern_match: '输出命中规则', source_input_configured_pattern_match: '来源输入命中规则',
  tool_input_configured_pattern_match: '工具输入命中规则', context_instruction_input_denied: '输入指令受限',
  context_instruction_document_denied: '资料指令受限', media_input_inspection_required: '输入媒体待检查',
  media_output_inspection_required: '输出媒体待检查', catalog_invalid: '目录无效', request_invalid_or_expired: '请求无效或过期',
  application_or_principal_unknown: '未知应用或主体', task_required: '缺少任务授权', model_scan_evidence_required: '缺少模型扫描证据',
}
const categoryNames: Record<string,string> = {
  email:'电子邮箱', phone:'电话', national_id:'身份标识', financial_account:'金融账户',
  credential:'凭证', business:'业务信息', confidential:'机密', image:'图像', audio:'音频', other:'其他',
}
export function resultCategories(values?: string[]) {
  return values?.map(code => Object.hasOwn(categoryNames,code) ? categoryNames[code] : '其他').join('、') || '—'
}
export function resultSummary(row: StructuredRecord['result']) {
  if (Object.hasOwn(resultKinds,row.kind)) return '检查 ' + (row.checkedCount ?? 0) + ' · 命中 ' + (row.matchedCount ?? 0) + ' · 失败 ' + (row.failedCount ?? 0)
  if (row.usage) return row.usage.totalTokens.toLocaleString('zh-CN') + ' Token'
  return resultCategories(row.categories)
}
export function validPage(page: StructuredPage, after: number) {
  return Array.isArray(page?.items) && typeof page.hasMore === 'boolean' && page.items.every((item,index) => {
    const result = item?.result
    return Number.isSafeInteger(item?.id) && item.id > (index ? page.items[index-1].id : after) &&
      typeof result?.eventId === 'string' && /^[a-f0-9]{32}$/.test(result.eventId) && validTimestamp(result.observedAt) &&
      Object.hasOwn(kinds, result.kind) && Object.hasOwn(decisions, result.decision) && Object.hasOwn(stages, result.stage) &&
      Object.hasOwn(outcomes, result.execution?.outcome) && typeof result.code === 'string' &&
      (!result.categories || Array.isArray(result.categories) && result.categories.every(code => typeof code === 'string')) &&
      (!result.usage || [result.usage.totalTokens,result.usage.inputTokens,result.usage.outputTokens].every(n => Number.isSafeInteger(n) && n >= 0))
  }) &&
    page.nextCursor === (page.items.at(-1)?.id ?? after) && (!page.hasMore || page.items.length > 0)
}
