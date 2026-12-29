export type DefenseMode = 'monitor' | 'simulate' | 'protect'
export type DefenseTab = 'cases' | 'work' | 'collection' | 'quality' | 'landscape' | 'policy' | 'history' | 'alerts'
export const defenseTabs: ReadonlyArray<[DefenseTab, string]> = [
  ['cases', '风险预警'], ['work', '值班事项'], ['collection', '采集接入'], ['quality', '采集质量'], ['landscape', '应用归集'], ['policy', '自动处置'], ['history', '响应记录'], ['alerts', '告警订阅'],
]

export interface DefenseSettings {
  mode: DefenseMode
  credentials: number[]
  isolate: boolean
  repairText: boolean
  threshold: number
  windowMinutes: number
  holdMinutes: number
  hourlyLimit: number
}
export interface DefensePolicy {
  settings: DefenseSettings
  revision: number
  gatewayRevision: number
  updatedAt?: string
  current: boolean
}
export interface DefensePreview {
  boundDenials: number
  wouldHold: number
  eligibleCalls: number
  existingHolds: number
  gatewayRevision: number
  confirmation: string
  validUntil: string
}
export interface DefenseCredential {
  id: number
  name: string
  application: string
  repairable: boolean
}
export interface AIObserverInput {
  name: string
  mode: 'listen' | 'import'
  requireActivity: boolean
}
export interface AIObserver extends AIObserverInput {
  id: number
  createdAt: string
  listenerAt?: string
  lastReceivedAt?: string
  lastObservedAt?: string
  count: number
  status: string
}
export interface AlertReader {
  id: number
  name: string
  maxPriority: number
  createdAt: string
  lastReadAt?: string
  lastAckAt?: string
  authorized: boolean
}
export interface DefenseCase {
  workId?: number
  id: number
  lane: string
  origin: string
  sourceId: number
  credentialId: number
  operation: string
  signal: string
  priority: number
  state: string
  hits: number
  denied: number
  reportedDenied: number
  firstSeen: string
  lastSeen: string
  changedAt: string
  revision: number
  hold?: DefenseHold
  categories: string[]
}
export interface DefenseHold {
  id: number
  caseId: number
  credentialId: number
  actorId: number
  until: string
}
export interface DefenseAction {
  id: number
  caseId?: number
  credentialId?: number
  actorId: number
  policyRevision?: number
  action: string
  occurredAt: string
  until?: string
}
export interface DefenseObservation {
  caseId?: number
  chainCaseId?: number
  id: number
  sourceId: number
  observedAt: string
  linked: boolean
  contextRisk?: boolean
  format: string
  framework: string
  provider: string
  operation: string
  outcome: string
  signal: string
  inspection: string
  categories: string[]
  inputTokens: number
  outputTokens: number
  durationMs: number
}
export interface DefenseEvidence {
  receivedAt: string
  id: number
  refId: number
  observedAt: string
  outcome: string
  categories: string[]
  gatewayRevision?: number
  policyRevision?: number
}
export interface DefenseExecution {
  stage: string
  kind: string
  decision: string
  code: string
  attempted: boolean
  outcome: string
  outputReleased: boolean
  cached: boolean
  repair?: string
}
export interface DefenseProof extends DefenseHold {
  triggerRef?: number
  revision: number
  startedAt: string
  releasedAt?: string
  enforcedAt?: string
  restoredAt?: string
  receiptId?: number
  reviewAt?: string
  reviewResult?: 'held' | 'clear' | 'unavailable'
  active: boolean
  latest: boolean
  policy?: Omit<DefenseSettings,'credentials'>
}
export interface DefenseCaseView {
  later?: number[]
  proofs?: DefenseProof[]
  receipt?: DefenseExecution
  snapshotAt?: string
  snapshotPolicy?: Omit<DefenseSettings,'credentials'>
  item: DefenseCase
  evidence: DefenseEvidence[]
  actions: DefenseAction[]
  trace: DefenseObservation[]
  traceAnchor?: number
  traceLimited: boolean
  valueMatches?: { from:number; to:number; category:string }[]
}
export interface DefenseCases {
  items: DefenseCase[]
  total: number
}
export interface DefenseMetrics {
  open: number
  acknowledged: number
  critical: number
  ai: number
  data: number
  coverage: number
  blocked: number
  reportedDenied: number
  alerts: number
  repairs: number
  observations: number
}
export interface DefenseHour {
  at: string
  hits: number
  blocked: number
}
export interface DefenseOverview {
  readers: AlertReader[]
  asOf: string
  metrics: DefenseMetrics
  policy: DefensePolicy
  observers: AIObserver[]
  credentials: DefenseCredential[]
  actions: DefenseAction[]
  holds: DefenseHold[]
  trend: DefenseHour[]
}
export const lanes: Record<string, string> = { ai: 'AI 安全', data: 'AI 数据安全', coverage: '采集与防护缺口' }
export const origins: Record<string, string> = {
  verification: '持续验证', operations: '安全运营',
  gateway: '赤翎网关', observer: 'AI 观测', observer_chain: '链路关联', observer_context: '本地指令检查', observer_health: '采集监测', runtime: '应用回执',
  discovery: '数据发现', endpoint: '终端与事件桥', inventory: '端侧盘点',
}
export const modes: Record<DefenseMode, string> = { monitor: '仅监测', simulate: '模拟处置', protect: '自动处置' }
export const stageLabels: Record<string, string> = {
  open: '待处理', acknowledged: '处理中', resolved: '已结案',
  received: '已接收', online: '在线', revoked: '已撤销', waiting: '等待接入', feed_stale: '缺少业务事件',
  feed_blocked: '投递受阻', feed_silent: '心跳中断', source_owner: '授权失效',
  correlated: '链路关联', observed: '已观测', denied: '来源报告拒绝', reported_denied: '来源报告拒绝', masked: '来源报告脱敏',
  succeeded: '已完成', error: '执行异常', blocked: '网关阻断',
  metadata: '仅元数据', absent: '未发现可采样文本', limited: '采样受限', sampled: '本地采样',
}
export const operationNames: Record<string, string> = {
  policy: '策略验证', execution: '执行核查', behavior: '行为风险', event: '安全事件', data_case: '数据调查', finding: '运行发现', supply: '供应链', transfer: '外发风险', contract: '接口契约',
  model: '模型调用', output: '结果输出', rag: '知识检索', chat: '对话', completion: '补全',
  knowledge_scan: '知识库抽检', generation: '生成', embedding: '向量化', rerank: '重排', retrieval: '知识检索', tool: '工具调用',
  workflow: '工作流', memory: '记忆', evaluation: '评测', guardrail: '安全检查', agent: '智能体',
  discovery: '数据发现', collection: '采集', ai_prompt: 'AI 输入', web_upload: '网页上传', mail: '邮件',
  im: '即时通信', usb: '移动存储', print: '打印', clipboard: '剪贴板', database: '数据库',
  file_copy: '文件复制', file_change: '文件变更', unknown: '其他调用',
}
const categories: Record<string, string> = {
  email: '邮箱', phone: '电话', credential: '凭证', national_id: '身份证号', financial_account: '金融账号',
  personal: '个人信息', personal_name: '姓名', sensitive_personal: '敏感个人信息', location: '位置',
  network: '网络标识', address: '地址', ip_address: 'IP 地址', health: '医疗健康', business: '业务数据',
  confidential: '机密数据', image: '图片', audio: '音频', other: '其他类别',
}
export const signals: Record<string, string> = {
  cross_channel_risk: '同一次传输在多个通道出现风险报告',
  component_digest_mismatch: '制品实测摘要偏离发布声明', component_risk: '组件存在高危或严重风险',
  component_unassessed: '组件风险评估不完整', component_key_change: '组件引用密钥变更，前后无法比较',
  component_drift: '组件版本、完整性或依赖关系变化', component_expired: '组件清单已过期',
  data_category_gap: '资料声明与已确认的资产分类不一致',
  verification_failed: '草稿策略验证未通过', execution_unknown: '执行结果未知', gateway_execution_unknown: '网关工具执行结果未知', execution_conflict: '执行回执冲突', task_risk: '高风险任务线索', security_event: '关联安全事件', data_investigation: '数据调查', runtime_finding: '运行发现', defense_case: '防护预警',
  injection_then_tool: '注入信号后出现工具调用', retrieval_then_tool: '检索与工具命中同类数据', retrieval_then_model: '检索与模型命中同类数据',
  retrieval_value_tool: '检索与工具入参出现同一敏感值', retrieval_value_model: '检索与模型输入出现同一敏感值',
  injection: '疑似提示注入', tool_abuse: '工具调用越权', acl: '知识库访问越权', unapproved_model: '模型超出授权',
  sensitive_input: '输入含敏感数据', sensitive_output: '输出含敏感数据', sensitive_tool: '工具调用涉及敏感数据',
  sensitive_storage: '知识库存有敏感内容', sensitive_retrieval: '检索涉及敏感数据', data_exposure: '敏感数据暴露风险', secret: '疑似凭证泄露',
  security_finding: '外部安全发现', policy_denied: '访问策略拒绝', token_spike: '单次用量达 10 万 Token',
  request_error: '调用异常', privacy: '目标方数据条款缺失', residency: '模型处理区域不符',
  media_unchecked: '多媒体检查未通过', scan_required: '缺少模型扫描证据', approval: '需人工审批',
  collector_error: '数据源采集失败', incomplete: '检查未完成', feed_blocked: '观测投递受阻',
  feed_silent: '采集器心跳中断', feed_stale: '24 小时无业务事件', source_owner: '来源授权失效',
  skill_changed: '端侧技能文件变更', repair_failed: '文本脱敏复检未通过', none: '未标记风险',
}
export const actionNames: Record<string, string> = {
  work_claim: '认领事项', work_assign: '分派事项', work_submit: '提交复核', work_approve: '独立复核通过', work_return: '退回处理',
  policy_monitor: '切换为仅监测', policy_simulate: '启动模拟处置', policy_protect: '启用自动处置',
  acknowledge: '开始处理', benign: '标记误报并结案', mitigated: '确认已处理并结案',
  spear_restrict: 'Spear of Judgment 临时限流', spear_hold: 'Spear of Judgment 限时隔离', manual_hold: '手动隔离', automatic_hold: '自动隔离', release: '手动解除隔离', expired: '隔离到期',
  would_hold: '达到模拟隔离阈值', hourly_limit: '达到每小时隔离上限', inactive: '凭据已不可用',
  repair_input: '输入已脱敏并复检', repair_output: '输出已脱敏并复检', repair_both: '输入和输出已脱敏并复检',
  collection_restored: '实际采集恢复', feed_restored: '来源恢复', feed_changed: '来源异常变化', source_revoked: '来源已撤销',
}
export const techLabels: Record<string, string> = {
  qdrant: 'Qdrant', milvus: 'Milvus', weaviate: 'Weaviate', chroma: 'Chroma', elasticsearch: 'Elasticsearch', opensearch: 'OpenSearch',
  otlp_trace: 'OTLP Trace', otlp_log: 'OTLP Log', cloudevents: 'CloudEvents', ocsf: 'OCSF', normalized: '标准事件',
  openai_chat_sse: 'Chat 兼容流', openai_responses_sse: 'Responses 流', anthropic_sse: 'Anthropic 流',
  gemini_sse: 'Gemini 流', dify_sse: 'Dify 流',
  openai: 'OpenAI', anthropic: 'Anthropic', gemini: 'Gemini', google: 'Google', deepseek: 'DeepSeek',
  azure_openai: 'Azure OpenAI', vertex_ai: 'Vertex AI', bedrock: 'Bedrock', dashscope: '百炼', zhipu: '智谱',
  moonshot: '月之暗面', baidu: '千帆', doubao: '豆包', hunyuan: '混元', ollama: 'Ollama', vllm: 'vLLM',
  huggingface: 'Hugging Face', otel: 'OpenTelemetry', llamaindex: 'LlamaIndex', openinference: 'OpenInference',
  langchain: 'LangChain', langgraph: 'LangGraph', litellm: 'LiteLLM', dify: 'Dify', openai_agents: 'OpenAI Agents',
  autogen: 'AutoGen', crewai: 'CrewAI', pydantic_ai: 'Pydantic AI', semantic_kernel: 'Semantic Kernel',
  traceloop: 'Traceloop', langfuse: 'Langfuse', haystack: 'Haystack', dspy: 'DSPy', smolagents: 'smolagents',
  strands: 'Strands', google_adk: 'Google ADK', mcp: 'MCP', a2a: 'A2A', other: '未标明',
}
export function defenseScope(item: DefenseCase, sources: AIObserver[]) {
  if (item.credentialId) return '凭据 #' + item.credentialId
  if (item.origin === 'gateway') return '未绑定凭据'
  if (item.origin === 'verification' || item.origin === 'operations') return '值班事项 #' + item.sourceId
  const id = item.sourceId
  if (!id) return origins[item.origin]
  if (item.origin.startsWith('observer')) return sources.find(s => s.id === id)?.name || '已撤销来源 #' + id
  return '来源 #' + id
}
export function defenseOutcome(item: DefenseCase): string {
  if (item.state === 'resolved') return stageLabels.resolved
  if (item.hold) return '隔离中'
  if (item.denied === item.hits && item.hits) return '网关已阻断'
  if (item.denied) return '部分已阻断'
  if (item.reportedDenied) return '来源报告拒绝'
  if (item.lane === 'coverage') return '需核查'
  if (item.origin === 'observer_chain' && ['retrieval_value_tool','retrieval_value_model'].includes(item.signal)) return '本地同值命中'
  if (item.origin === 'observer_chain') return '需核对链路'
  if (item.signal === 'approval') return '等待审批'
  return '待核实'
}
const isolationLimits = [
  ['threshold', 2, 20, 3], ['windowMinutes', 1, 60, 5],
  ['holdMinutes', 1, 120, 15], ['hourlyLimit', 1, 10, 2],
] as const
function inRange(value: number, min: number, max: number) {
  return Number.isInteger(value) && value >= min && value <= max
}
export function scopeDraft(draft: DefenseSettings): DefenseSettings {
  const enabled = draft.mode !== 'monitor'
  const settings = { ...draft, credentials: enabled ? [...new Set(draft.credentials)].sort((a,b) => a-b) : [],
    repairText: enabled && draft.repairText, isolate: enabled && draft.isolate }
  // A cleared numeric input must never prevent a switch back to monitoring
  // after the isolation controls disappear. Leave the editable draft intact.
  if (!settings.isolate) {
    for (const [field,min,max,fallback] of isolationLimits) {
      if (!inRange(settings[field],min,max)) settings[field] = fallback
    }
  }
  return settings
}
export function validateScope(draft: DefenseSettings, available: DefenseCredential[]) {
  const settings = scopeDraft(draft)
  if (!isolationLimits.every(([field,min,max]) => inRange(settings[field],min,max))) return '请按提示填写范围内的整数。'
  if (settings.mode === 'monitor') return ''
  if (!settings.isolate && !settings.repairText) return '请选择一项处置动作。'
  if (!settings.credentials.length || settings.credentials.length > 50) return '请选择 1 至 50 个有效凭据。'
  const selected = available.filter(c => settings.credentials.includes(c.id))
  if (selected.length !== settings.credentials.length) return '范围内有不可用的凭据，请移除后重新选择。'
  if (settings.repairText && selected.some(c => !c.repairable)) return '自动脱敏要求所选凭据的全部模型路由支持 OpenAI Chat。'
  return ''
}
const timestamp = new Intl.DateTimeFormat('zh-CN', { month:'2-digit', day:'2-digit', hour:'2-digit', minute:'2-digit', second:'2-digit', hourCycle:'h23' })
export function stamp(v?: string) { return v ? timestamp.format(new Date(v)) : '暂无' }
export function count(v: number) { return v.toLocaleString('zh-CN') }
export function labels(items: string[]) { return items.map(k => categories[k] || k).join('、') }
export type ObserverMethod = 'listen' | 'import' | 'vector'
export const observerFiles = {
  jsonl: ['JSONL 事件','events.jsonl'], events: ['JSON 事件','events.json'], sse: ['SSE 完整回复','response.sse'],
  'traces-json': ['OTLP 链路 · JSON','traces.json'], traces: ['OTLP 链路 · Protobuf','traces.pb'],
  'logs-json': ['OTLP 日志 · JSON','logs.json'], logs: ['OTLP 日志 · Protobuf','logs.pb'],
} as const
export const vectorSources = ['qdrant','milvus','elasticsearch','opensearch','weaviate','chroma'] as const
export type VectorSource = (typeof vectorSources)[number]
export function observerCommand(base: string, method: ObserverMethod, source: VectorSource, inspect: boolean, matchValues = false, file: keyof typeof observerFiles = 'jsonl') {
  const link = matchValues && (method === 'listen' || file !== 'sse')
  const sampling = inspect ? ' -inspect-content' + (link ? ' -match-values' : '') : ''
  if (method === 'listen') return base + ' -listen 127.0.0.1:4318 -grpc-listen 127.0.0.1:4317' + sampling
  if (method === 'import') return base + ' -file ' + observerFiles[file][1] + ' -format ' + file + sampling
  const fields = source === 'chroma' ? '00000000-0000-0000-0000-000000000000 -text-fields documents' :
    (source === 'weaviate' ? 'Documents' : 'documents') + ' -text-fields text'
  return base + ' -inspect-content -vector-source ' + source + ' -vector-url https://vector.example.org -collection ' + fields + ' -vector-limit 20'
}

export function observationTitle(o: DefenseObservation) {
  return o.operation === 'knowledge_scan' || o.framework === 'other' ? techLabels[o.format] : techLabels[o.framework] || o.framework
}
export function observationDetails(o: DefenseObservation) {
  const protocol = techLabels[o.format]
  return [observationTitle(o) !== protocol && protocol, o.provider !== 'other' && (techLabels[o.provider] || o.provider),
    stageLabels[o.outcome], stageLabels[o.inspection]].filter(Boolean).join(' · ')
}
export function observationUsage(o: DefenseObservation) {
  const tokens = o.inputTokens || o.outputTokens ? count(o.inputTokens) + ' 输入 / ' + count(o.outputTokens) + ' 输出 Token' : ''
  return [tokens, o.durationMs && count(o.durationMs) + ' ms'].filter(Boolean).join(' · ')
}
