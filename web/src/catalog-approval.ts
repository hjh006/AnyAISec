import { buildAIRequest, validateAIToolRequest, type AIRecord, type AIRequestDraft } from './ai-security-editor.ts'
import { validTimestamp } from './result-fields.ts'
import type { AISecurityBundle } from './ai-security.ts'
import { hasOnly } from './catalog-results.ts'

export function catalogStrings(value: unknown): string[] {
  return Array.isArray(value) && value.every(item => typeof item === 'string') ? value : []
}

function catalogItem(config: AIRecord, collection: string, id: unknown): AIRecord | undefined {
  const items = config[collection]
  return typeof id === 'string' && id && Array.isArray(items) ? items.find(item => item?.id === id) : undefined
}

// Match Go's sorted map keys. Locale collation and JS UTF-16 order can both
// change argument indices. Keep the original order of each value list.
export function catalogArguments(tool?: AIRecord) {
  const dictionary = tool?.allowedArguments
  if (!dictionary || typeof dictionary !== 'object' || Array.isArray(dictionary)) return []
  const required = catalogStrings(tool?.requiredArguments)
  const utf8 = new TextEncoder()
  return Object.entries(dictionary).map(([key, list]) => ({
    key, bytes: utf8.encode(key), required: required.includes(key), values: catalogStrings(list),
  })).sort((a, b) => {
    for (let i = 0; i < Math.min(a.bytes.length, b.bytes.length); i++) {
      if (a.bytes[i] !== b.bytes[i]) return a.bytes[i] - b.bytes[i]
    }
    return a.bytes.length - b.bytes.length
  })
}

export function catalogApprovalRequest(draft: AIRequestDraft, config: AIRecord, now = Date.now()) {
  const tool = catalogItem(config, 'tools', draft.toolId)
  if (draft.kind !== 'tool' || !tool?.highImpact || draft.approvalId ||
      !catalogItem(config, 'applications', draft.applicationId) ||
      !catalogItem(config, 'principals', draft.principalId) ||
      !catalogStrings(tool.actions).includes(draft.action)) throw new Error('请选择已保存目录中的应用、主体和高影响工具动作。')
  const targetRef = catalogStrings(tool.targets).indexOf(draft.target) + 1
  if (!targetRef) throw new Error('请选择工具目录中的固定目标。')
  const end = Date.parse(draft.expiresAt)
  if (!/^[a-f0-9]{32}$/.test(draft.requestId) || !validTimestamp(draft.issuedAt) ||
      !validTimestamp(draft.expiresAt) || Date.parse(draft.issuedAt) >= end || end <= now || end > now + 900000) {
    throw new Error('请刷新请求编号和有效期，再发起审批。')
  }
  const request = buildAIRequest(draft)
  validateAIToolRequest(tool, request.arguments)
  const values = request.arguments as Record<string,string>
  const argumentRefs: {key: number; value: number}[] = []
  for (const [index, spec] of catalogArguments(tool).entries()) {
    if (!Object.hasOwn(values, spec.key)) {
      if (spec.required) throw new Error('请选择所有必填参数。')
      continue
    }
    const value = spec.values.indexOf(values[spec.key]) + 1
    if (!value) throw new Error('参数值超出目录范围，请重新选择。')
    argumentRefs.push({key: index + 1, value})
  }
  if (argumentRefs.length !== Object.keys(values).length || argumentRefs.length > 32) {
    throw new Error('请核对参数数量和目录范围。')
  }
  return {
    requestId: draft.requestId, ...(request.taskId ? {taskId: request.taskId} : {}),
    applicationId: draft.applicationId, principalId: draft.principalId, toolId: draft.toolId,
    action: draft.action, targetRef, ...(argumentRefs.length ? {argumentRefs} : {}),
    issuedAt: draft.issuedAt, expiresAt: draft.expiresAt,
  }
}

function atReference<T>(items: T[], ref: unknown) {
  if (typeof ref !== 'number' || !Number.isSafeInteger(ref) || ref < 1 || ref > items.length) return
  return items[ref - 1]
}

// Resolve for display or a local template only. Never join against another revision.
export function approvalSelection(record: AIRecord, bundle: Pick<AISecurityBundle, 'configuration' | 'revision'>) {
  if (record.configurationRevision !== bundle.revision || !bundle.revision) return
  const tool = catalogItem(bundle.configuration, 'tools', record.toolId)
  if (!tool?.highImpact || typeof record.action !== 'string' || !catalogStrings(tool.actions).includes(record.action)) return
  const target = atReference(catalogStrings(tool.targets), record.targetRef)
  const specs = catalogArguments(tool)
  const refs = record.argumentRefs ?? []
  if (!target || !Array.isArray(refs) || refs.length > 32) return
  const args = new Map<string, string>()
  for (const ref of refs) {
    if (!hasOnly(ref, ['key', 'value'])) return
    const spec = atReference(specs, ref.key)
    if (!spec || args.has(spec.key)) return
    const value = atReference(spec.values, ref.value)
    if (value === undefined) return
    args.set(spec.key, value)
  }
  if (specs.some(spec => spec.required && !args.has(spec.key))) return
  return {target, arguments: Object.fromEntries(args)}
}
