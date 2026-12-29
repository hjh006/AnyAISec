import { investigationModule } from './investigation-module.ts'

export const productNavigation = [
  { path: 'overview', label: '工作区概览', icon: 'overview', group: '概览', keywords: '首页 工作台 知识库问答' },
  { path: 'ai-security/workflows', label: 'AI 安全工作台', icon: 'shield', group: 'AI 安全', keywords: 'AI 运行时安全 模型防护 策略回归 Agent MCP' },
  { path: 'ai-data-security', label: 'AI 数据安全工作台', icon: 'classification', group: 'AI 数据安全', keywords: '知识库 RAG 授权 ACL 撤权 敏感数据 输入 输出 数据防护' },
  { path: 'ai-gateway', label: '接入概览', icon: 'integrations', group: 'AI 网关', keywords: '网关概览 应用与接入 中转 渠道 供应商 Base URL API Key 企业身份 模型 拦截 策略' },
  { path: 'aidr', label: '风险线索', icon: 'warning', group: 'AIDR', keywords: 'AI 检测与响应 终端行为 实时事件 风险线索 证据 关联 隔离 恢复 EDR XDR SIEM' },
  { path: investigationModule.path, label: '调查记录', icon: 'audit', group: investigationModule.name, keywords: '奥西里斯 tracewing 安全调查 自动调查 防护核验 复测 研判 整改 证据 报告' },
  { path: 'spear', label: '隔离值守', icon: 'shield', group: 'Spear of Judgment', keywords: '审判之矛 凭据隔离 十项条件 严重攻击 自动判断 工作负载身份 紧急解除 五级处置 跨凭据 终端联动 EDR 自动恢复' },
] as const

export const auditNavigation = { path: 'ai-gateway?tab=audit', label: '调用审计', icon: 'audit', group: 'AI 网关', keywords: '调用记录 审计证据 导出' } as const

export const aiWorkflowPaths = { security: 'ai-security/workflows', data: 'ai-data-security' } as const

export const toolGroups = [
  { label: '工作区概况', items: [
    { id: 'ai-defense', label: '防护中心', icon: 'shield', description: '跟踪 AI 与数据风险，接入采集来源，配置预警、临时隔离和文本脱敏。' },
    { id: 'overview', label: '工作区概览', icon: 'overview', description: '查看 AI 安全和 AI 数据安全的工作区概况。' },
  ] },
  { label: '数据与 AI 安全', items: [
    { id: 'security-platform', label: '数据风险与证据', icon: 'shield', description: '核对来源风险、业务关联和证据快照。' },
    { id: 'ai-security', label: 'AI 运行时安全', icon: 'shield', description: '配置知识检索授权、模型数据外发和 Agent 工具动作，查看策略评估与回归证据。' },
    { id: 'tenant', label: '组织与节点', icon: 'workspace', description: '管理组织与工作区，核对配额、节点凭据和采集存储。' },
    { id: 'aidr', label: 'AIDR', icon: 'api-security', description: '关联 AI 运行风险和多源事件，管理来源，核对响应与恢复。' },
    { id: 'spear', label: 'Spear of Judgment', icon: 'shield', description: '交叉核验签名阻断与身份绑定，十项条件全部通过后分级处置并自动恢复。' },
    { id: investigationModule.path, label: investigationModule.name, icon: 'search', description: '核验防护配置，调查线索，复测并导出调查记录。' },
    { id: 'ai-gateway', label: 'AI 网关', icon: 'integrations', description: '管理网关接入、模型应用授权、预算限流、节点健康、企业身份与调用审计。' },
  ] },
  { label: 'AI 数据安全', items: [
    { id: 'assets', label: '数据资产', icon: 'assets', description: '查看资产台账、来源引用和数据库字段与权限。' },
    { id: 'asset-catalog', label: '业务资产目录', icon: 'assets', description: '核对业务目录、责任信息与来源确认记录。' },
    { id: 'classification', label: '分类分级', icon: 'classification', description: '查看分类结果、采用标准、认定依据和历史。' },
    { id: 'data-flows', label: '数据流转', icon: 'data-flows', description: '调查有来源依据的节点、关系和历史快照。' },
    { id: 'activities', label: '处理活动', icon: 'activities', description: '登记业务用途、处理范围及相关变更。' },
  ] },
  { label: '安全运营与核验', items: [
    { id: 'operations', label: '运营与处置', icon: 'shield', description: '核实事件、申请处置并检查执行与复测回执。' },
    { id: 'api-security', label: 'API 安全', icon: 'api-security', description: '核对接口契约、运行时观测与检测发现。' },
    { id: 'runtime-policies', label: '运行时检测策略', icon: 'templates', description: '维护检测策略参数、修订与采用版本。' },
  ] },
  { label: '安全取证与复核', items: [
    { id: 'governance-ops', label: 'AI 事件报告', icon: 'activities', description: '从处理活动或安全检查追溯 AI 事件的报告、处置与执行证据。' },
    { id: 'checks', label: '安全检查', icon: 'checks', description: '开展取证、整改、复测和独立复核。' },
    { id: 'assessments', label: 'AI 使用评估', icon: 'checks', description: '对登记的 AI 使用场景采集实际证据并开展评估。' },
    { id: 'reports', label: 'AI 活动报告', icon: 'reports', description: '核对当前 AI 处理活动的风险、检查、处置和运行证据。' },
    { id: 'audit', label: '平台操作审计', icon: 'audit', description: '查看平台配置、授权和处置操作。' },
  ] },
  { label: '技术接入与配置', items: [
    { id: 'automation-center', label: '自动化中心', icon: 'automation', description: '查看运行待办、巡检与监听状态，配置自动采集和 AI 接入。' },
    { id: 'capabilities', label: '接入与调查工具', icon: 'classification', description: '授权文件识别、指纹溯源、外发调查、事件投递和调查报告。' },
    { id: 'discovery', label: '多源自动发现', icon: 'integrations', description: '配置发现来源与任务，核对运行和识别规则。' },
    { id: 'automation', label: '自动采集', icon: 'automation', description: '配置采集来源与周期，查看运行及归档。' },
  ] },
] as const

export type ToolPage = (typeof toolGroups)[number]['items'][number]
export const toolPages = toolGroups.flatMap<ToolPage>(group => group.items)
import type { AIWorkflowKind } from './ai-workflows.ts'
import { productScenarios } from './scenario-navigation.ts'


export interface NavigationEntry {
  path: string
  destination?: string
  label: string
  group: string
  icon: string
  keywords: string
  workflow?: AIWorkflowKind
  roles?: readonly string[]
}
export interface WorkspaceNavBranch {
  id: string
  label: string
  icon: string
  children: NavigationEntry[]
}
type MenuItem = Omit<NavigationEntry, 'group' | 'workflow'>
type MenuBranch = Omit<WorkspaceNavBranch, 'children'> & { children: MenuItem[] }
export interface WorkspaceNavGroup {
  id: string
  label: string
  icon: string
  items: (NavigationEntry | WorkspaceNavBranch)[]
}

function nav(path: string, label: string, icon: string, keywords = '', roles?: readonly string[]): MenuItem {
  return { path, label, icon, keywords, roles }
}
function navBranch(label: string, icon: string, landing: MenuItem, children: MenuItem[]): MenuBranch {
  return { id: landing.path, label, icon, children: [{ ...landing, keywords: `${label} ${landing.keywords}` }, ...children] }
}

function navGroup(id: string, label: string, icon: string, items: (MenuItem | MenuBranch)[], workflow?: AIWorkflowKind): WorkspaceNavGroup {
  return { id, label, icon, items: items.map(item => 'children' in item
    ? { ...item, children: item.children.map(child => ({ ...child, group: `${label} · ${item.label}`, workflow })) }
    : { ...item, group: label, workflow }) }
}

const scenarioMenu = productScenarios.map(scene => nav(
  `scenarios/${scene.id}`,
  scene.id === 'ai' ? 'AI 数据安全检查' : scene.label,
  scene.icon,
  [
    scene.id === 'ai' ? 'AI 检查概览' : '风险处置概览 风险工作台 执行回执 独立复核',
    '场景综合技术检查',
    ...scene.tasks.map(task => task.label),
    scene.description,
  ].join(' '),
))

export const workspaceNavigationGroups: WorkspaceNavGroup[] = [
  navGroup('workspace', '概览', 'overview', [
    productNavigation[0],
    nav('automation-center', '自动化中心', 'automation', '运行待办 AI 巡检 技术控制 市场复核 监听策略 接入准备 采集计划 证据 复评 制品核验'),
    nav('ai-defense', '防护中心', 'shield', '预警 告警 响应 阻断 自动化处置 修复 证据值班 隔离'),
  ]),
  navGroup('security', 'AI 安全', 'shield', [
    productNavigation[1],
    nav('ai-security/continuous-verification', '持续安全验证', 'checks', '定时验证 策略回归 基线 探针 发布 运行回执覆盖'),
    nav('ai-security/agent-behavior', 'Agent 行为分析', 'data-flows', '智能体 行为风险分析 父子任务 委托 风险链 工具拦截'),
    nav('ai-security/risk-graph', 'AI 风险图谱', 'data-flows', '知识图谱 风险关联 影响分析 应用 主体 模型 工具 敏感资料'),
    navBranch('AI 资产盘点', 'ai',
      nav('ai-security/inventory', 'AI 资产目录', 'ai', 'AI 应用资产 运行覆盖 AI 模型资产 工具与 MCP 资产'), [
        nav('ai-security/inventory?section=agents', 'Agent 资产与授权', 'shield', '主体 权限 数据 模型 MCP 委托 执行回执', ['owner', 'operator', 'reviewer']),
      ]),
    nav('ai-security/inventory?tab=endpoints', '端侧 AI 发现', 'search', '端侧影子 AI 发现 影子 AI 识别 Skills 自动发现 终端 客户端 进程 技能 Agent 扩展 本地模型 默认模型配置'),
    nav('ai-security?section=applications', '运行时应用配置', 'integrations', '安全目录 应用授权'),
    nav('ai-security?tab=evidence', '运行回执', 'audit', '客户侧执行 请求证据核对'),
    nav('ai-security?tab=deploy', '安全执行点部署', 'integrations', '运行来源 接入 凭证'),
    nav('ai-security/host-protection', 'Linux 主机防护', 'host-protection', 'Linux eBPF TPM SBOM 临时防护 漏洞暴露'),
    nav('assessments?kind=ai', 'AI 使用评估', 'checks', 'AI 场景评估 事实采集 风险'),
  ], 'security'),
  navGroup('data', 'AI 数据安全', 'classification', [
    productNavigation[2],
    nav('ai-security?section=documents', '知识资料与 ACL', 'classification', '知识库 资料授权 来源撤权'),
    nav('ai-security?section=principals', '调用主体与租约', 'user', '用户 工作负载 授权租约'),
    nav('ai-security?tab=rag', '知识检索授权评估', 'checks', 'RAG 正反验证'),
    navBranch('数据资产与分类', 'assets',
      nav('assets', '数据资产', 'assets', '字段 数据库权限'), [
        nav('asset-catalog', '业务资产目录', 'assets', '业务归属 责任 来源'),
        nav('classification', '分类分级', 'classification', '数据标准 分类候选 分级结果 文件分类结果 内容识别'),
        nav('classification/standards', '分类分级标准库', 'templates', '标准版本 分类规则'),
        nav('classification/tools', '分类辅助工具', 'classification', '字段映射 标注 知识引用 分类训练 模型评估'),
      ]),
    navBranch('数据来源与采集', 'automation',
      nav('discovery', '多源自动发现', 'integrations', '数据库 来源 任务 识别规则'), [
        nav('automation', '自动采集', 'automation', '采集周期 运行结果'),
        nav('capabilities?tab=files', '文件接入', 'integrations', '授权文件 识别证据 文件内容'),
      ]),
    nav('data-flows', '数据流转', 'data-flows', '数据流向 变更对比 任务调查'),
    nav('activities', '处理活动', 'activities', '处理活动登记 AI 数据范围'),
    nav('security-platform?tab=risks', '数据风险与证据', 'warning', 'DSPM 态势 权限暴露 网络关联 变更 证据快照'),
    ...scenarioMenu.filter(item => item.path === 'scenarios/ai'),
  ], 'data'),
  navGroup('aidr', 'AIDR', 'api-security', [
    productNavigation[4],
    nav('aidr?tab=events', '事件', 'activities', 'AI 多源事件 网关 浏览器 AI 编程 桌面助手 EDR XDR SIEM 身份'),
    nav('aidr?tab=response', '响应', 'shield', '网关响应策略 凭据隔离 恢复 脱敏 复检'),
    nav('aidr?tab=sources', '接入来源', 'integrations', '信号 来源令牌 采集器 下载 撤销'),
  ]),
  navGroup(investigationModule.path, investigationModule.name, 'search', [
    productNavigation[5],
    nav(investigationModule.path + '?tab=checks', '防护核验', 'checks', '配置 权限 授权 策略基线 回执覆盖'),
    nav(investigationModule.path + '?tab=findings', '可调查线索', 'search', '运行线索 事件 证据 时间线'),
    nav(investigationModule.path + '?tab=automation', '自动调查', 'automation', 'P1 自动建档 计划 调度'),
  ]),
  navGroup('spear', 'Spear of Judgment', 'shield', [productNavigation[6]]),
  navGroup('gateway', 'AI 网关', 'integrations', [
    productNavigation[3],
    nav('ai-gateway?tab=providers', '渠道管理', 'ai', '模型与提供方 供应商 Bifrost 上游 Base URL'),
    nav('ai-security?section=models', '模型目录', 'ai', '固定模型目标 上游映射 处理地域'),
    nav('ai-gateway?tab=applications', '应用授权与额度', 'integrations', '应用预算 限流 RPM TPM 模型范围 工作负载身份 mTLS 持有证明'),
    nav('ai-gateway?tab=credentials', 'API 密钥', 'shield', '应用凭证 API Key Token 工作负载'),
    nav('ai-gateway?tab=connect', '接入与验证', 'external', '网关地址 Base URL 测试 调用示例'),
    navBranch('网关拦截策略', 'shield',
      nav('ai-security?section=policy', '拦截策略配置', 'templates', '模型输入输出保护 DLP 敏感内容 脱敏 阻断'), [
        nav('ai-security?tab=runtime', '模型请求评估', 'checks', '模型安全 本地策略仿真'),
        nav('ai-security?section=tools', 'Agent/MCP 工具权限', 'shield', '工具动作 参数 目标'),
        nav('ai-security?tab=agent', 'Agent 请求评估', 'checks', '工具调用 请求评估'),
        nav('ai-security?tab=approvals', '高影响动作审批', 'checks', '独立审批 高风险工具'),
        nav('ai-security?tab=evaluations', '回归评测与发布', 'templates', '策略试验 版本 发布门禁'),
      ]),
    nav('ai-gateway?tab=nodes', '节点与健康', 'api-security', '运行健康 节点版本'),
    nav('ai-gateway?tab=audit', '调用审计', 'audit', '网关调用 导出 运行证据'),
    nav('ai-gateway?tab=results', '统一结果', 'reports', '客户侧上报 结果留存 扫描 规则校准 分类 统计'),
    nav('ai-gateway?tab=usage', '用量与预留', 'data-flows', '模型用量 令牌预留 上游回执 Token 限流'),
    nav('ai-gateway?tab=tasks', 'Agent 任务与委托', 'activities', '租约 授权 停止 子任务'),
    nav('tenant', '组织与节点', 'workspace', '租户 工作区 配额 模型并发 凭据 轮换 吊销 采集存储', ['owner']),
    nav('ai-gateway?tab=identity', '企业身份', 'user', 'OIDC SCIM SSO 单点登录', ['owner']),
  ]),
  navGroup('operations', '安全运营', 'audit', [
    nav('operations', '事件与处置', 'shield', '事件与处置概览 告警与安全事件 受控处置与执行回执 事件和执行来源 隔离 回滚 审批 复测'),
    navBranch('调查与交付', 'search',
      nav('capabilities?tab=data-security', '数据外发与调查', 'shield', '处置 证据调查 DLP'), [
        nav('capabilities?tab=value-search', '数据指纹溯源', 'data-flows', '敏感值 来源路径'),
        nav('capabilities?tab=delivery', '事件与结果投递', 'integrations', 'Webhook 事件订阅 分类结果 回执'),
        nav('capabilities?tab=reports', '运营报告', 'reports', '调查报告 周期报告'),
      ]),
    navBranch('应用 API 防护', 'api-security',
      nav('api-security', 'API 契约扫描', 'api-security', 'API 安全 OpenAPI 扫描结果'), [
        nav('api-security/runtime', 'API 运行时观测', 'api-security', '检测发现 行为异常'),
        nav('runtime-policies', '运行时检测策略', 'templates', '策略修订 检测规则'),
      ]),
    nav('checks', '安全检查', 'checks', '取证 整改 复测 审核'),
    nav('audit/actions', '平台操作审计', 'audit', '审计中心 操作审计'),
    ...scenarioMenu.filter(item => item.path === 'scenarios/incident'),
  ], 'security'),
]

// Shortcuts lead directly to a nested tab without adding another sidebar level.
export const workspaceSearchShortcuts: NavigationEntry[] = [
  ...[
    nav('ai-defense?tab=work', '值班事项', 'checks', '事件 认领 分派 超期 SLA 复核 回执 核查'),
    nav('ai-defense?tab=collection', '采集接入', 'integrations', 'OTLP gRPC OpenTelemetry OpenInference LangChain Dify MCP 模型调用 观测 知识库抽检 Qdrant Weaviate Milvus Chroma OpenSearch Elasticsearch'),
    nav('ai-defense?tab=quality', '采集质量', 'checks', '来源 采样覆盖 错误 重复 拒收 批次 采集健康'),
    nav('ai-defense?tab=landscape', '应用归集', 'assets', 'AI 应用画像 多源归集 冲突 待确认 影子 AI MCP 工具 归属', ['owner','operator','reviewer']),
    nav('ai-defense?tab=policy', '自动处置', 'automation', '预演 隔离 凭据 自动修复 脱敏'),
    nav('ai-defense?tab=history', '响应记录', 'history', '处置记录 临时隔离 解除 回滚 自动修复 处置验证 生效凭证 恢复回执'),
    nav('ai-defense?tab=alerts', '告警订阅', 'warning', 'SIEM CloudEvents 告警同步 通知 预警 企业微信 飞书 钉钉 Slack'),
  ].map(item => ({ ...item, group: '防护中心' })),
  ...[
    nav('automation-center?tab=monitor', 'AI 巡检', 'shield', '自动检查 技术控制 缺口 巡检计划 AI巡检'),
    nav('automation-center?tab=markets', '市场复核', 'checks', '国家 地区 适用范围 市场覆盖'),
    nav('automation-center?tab=setup', 'AI 接入', 'integrations', '目录与证据 租约 版本 AI接入'),
    nav('automation-center?tab=setup&section=intake', '回执登记', 'audit', '接收来源 运行回执 AI 接入', ['owner']),
    nav('automation-center?tab=setup&section=gateway', '网关接入', 'ai', 'AI 网关准备 访问主体 用量上限', ['owner']),
    nav('automation-center?tab=listeners', '监听策略', 'api-security', '业务活动 静默监听 心跳 来源'),
    nav('automation-center?tab=schedules', '采集计划', 'automation', '定时采集 批量调度 执行时间'),
    nav('automation-center?tab=artifacts', '制品检查', 'checks', '采集器版本 签名 制品核验'),
    nav('automation-center?tab=integrations', '接入目录', 'integrations', '集成 来源 CMDB 连接器'),
  ].map(item => ({ ...item, group: '自动化中心' })),
  ...[
    nav('classification/tools?tab=knowledge', '标准引用', 'classification', '分类知识库 参考标准 依据'),
    nav('classification/tools?tab=models', '模型与评估', 'ai', '分类训练 模型评估'),
  ].map(item => ({ ...item, group: '分类辅助工具' })),
  ...[
    nav('security-platform?tab=network', '网络与业务关联', 'data-flows', '网络关联 CIDR 区域'),
    nav('security-platform?tab=changes', '变更影响与复核', 'checks', '网络变更 独立复核'),
    nav('security-platform?tab=snapshots', '冻结与导出', 'reports', '证据快照 版本'),
  ].map(item => ({ ...item, group: '数据风险与证据' })),
  { ...nav('ai-security/inventory?tab=endpoints&section=skills', '端侧技能与基线', 'shield', 'Skill Skills 基线 端侧', ['owner']), group: '端侧 AI 发现' },
]

export function workspaceNavigationEntries(group: WorkspaceNavGroup) {
  return group.items.flatMap(item => 'children' in item ? item.children : [item])
}

export function canOpenNavigationEntry(item: NavigationEntry, role: string): boolean {
  return !item.roles || item.roles.includes(role)
}

export function highlightSearchTerms(text: string, words: readonly string[]): { text: string; hit: boolean }[] {
  if (!words.length || !text) return [{ text, hit: false }]
  const lower = text.toLowerCase()
  const ranges: [number, number][] = []
  for (const word of new Set(words)) {
    if (!word) continue
    let pos = 0
    while (pos < lower.length) {
      const idx = lower.indexOf(word, pos)
      if (idx < 0) break
      ranges.push([idx, idx + word.length])
      pos = idx + word.length
    }
  }
  if (!ranges.length) return [{ text, hit: false }]
  ranges.sort((a, b) => a[0] - b[0] || b[1] - a[1])
  const merged: [number, number][] = []
  for (const [start, end] of ranges) {
    const prev = merged.at(-1)
    if (prev && start <= prev[1]) prev[1] = Math.max(prev[1], end)
    else merged.push([start, end])
  }
  const parts: { text: string; hit: boolean }[] = []
  let cursor = 0
  for (const [start, end] of merged) {
    if (start > cursor) parts.push({ text: text.slice(cursor, start), hit: false })
    parts.push({ text: text.slice(start, end), hit: true })
    cursor = end
  }
  if (cursor < text.length) parts.push({ text: text.slice(cursor), hit: false })
  return parts
}


export function navigationRank(entry: NavigationEntry, query: string, extra = '') {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)
  const label = entry.label.toLowerCase()
  const phrase = words.join(' ')
  if (label === phrase) return 0
  const module = productNavigation.find(root => root.path === entry.path)?.group.toLowerCase()
  if (module && (module.replace(/\s/g, '') === words.join('') || module.replace(/^ai\s+/, '') === phrase)) return 0
  const text = [label, entry.group, entry.path, entry.keywords, extra].join(' ').toLowerCase()
  if (!words.every(word => text.includes(word))) return -1
  if (label.startsWith(phrase)) return 1
  return words.every(word => label.includes(word)) ? 2 : 3
}

export function mergeNavigationEntries(entries: NavigationEntry[]): NavigationEntry[] {
  const merged = new Map<string, NavigationEntry>()
  for (const item of entries) {
    const destination = item.destination ?? item.path
    if (workspaceProductPath(destination) !== destination) continue
    const { path, modes } = menuRoute(destination, false)
    for (const key of ['scene', 'workflow', 'navScenario']) modes.delete(key)
    modes.sort()
    const key = `${path}?${modes}`
    const existing = merged.get(key)
    merged.set(key, existing ? { ...existing, keywords: `${existing.keywords} ${item.label} ${item.keywords}` } : item)
  }
  return [...merged.values()]
}

export function workspaceProductPath(value: string) {
  const [path = '', query = ''] = value.split('?')
  // Old bookmarks may include a time window and an investigation key.
  if (path === 'ai-security/aidr') return value.slice('ai-security/'.length)
  if (path === 'tracewing' || path === 'ai-security/tracewing' || path === 'spear-of-judgment') return investigationModule.path + value.slice(path.length)
  if (path === 'ai-security/shirudo') return 'ai-security/host-protection' + (query ? '?' + query : '')
  const [page, record, task] = path.split('/')
  const parameters = new URLSearchParams(query)
  const activity = parameters.get('activityId') || ''
  const kind = parameters.get('kind')
  const tab = parameters.get('tab') || ''
  if (path === 'ai-security' && tab === 'agents') {
    parameters.delete('tab')
    parameters.set('section', 'agents')
    return `ai-security/inventory?${parameters}`
  }
  const concreteID = /^[1-9]\d*$/
  if (page === 'overview' && record === 'governance') return 'overview'
  if (page === 'templates') return 'checks'
  if (page === 'integrations') return 'discovery'
  if (page === 'api-lifecycle') return 'api-security/runtime'
  if (page === 'validation') return 'ai-security?tab=evaluations'
  if (page === 'audit' && record !== 'actions' && parameters.get('scene') !== 'incident') return 'ai-gateway?tab=audit'
  if (page === 'security-platform' && !['risks','network','changes','snapshots'].includes(tab)) {
    parameters.set('tab', 'risks')
    return `security-platform?${parameters}`
  }
  if (page === 'capabilities') {
    if (tab === 'knowledge' || tab === 'training') return 'classification'
    if (!['files','value-search','data-security','reports','delivery'].includes(tab) &&
        !(tab === 'browser' && parameters.get('annotation'))) {
      parameters.delete('annotation')
      parameters.set('tab', 'files')
      return `capabilities?${parameters}`
    }
  }
  if (page === 'governance-ops' && (kind !== 'incident' || !concreteID.test(activity))) return 'operations?tab=events'
  if (page === 'reports') {
    if (record === 'archives' || parameters.get('reportScope') === 'workspace') return 'activities'
    const scope = record || activity
    if (!concreteID.test(scope)) return 'activities'
    parameters.set('activityId', scope)
    parameters.delete('reportScope')
    return `reports/${scope}?${parameters}`
  }
  if (page === 'assessments') {
    if (kind && kind !== 'ai') return 'assessments?kind=ai'
    if (!kind) {
      parameters.set('kind', 'ai')
      return `${path}?${parameters}`
    }
  }
  if (page === 'scenarios') {
    const scene = productScenarios.find(item => item.id === record)
    if (!scene) return 'scenarios/ai'
    if (task && !scene.tasks.some(item => item.id === task)) return `scenarios/${record}`
  }
  return value
}

function menuRoute(value: string, forSidebar = true) {
  const [path = '', query = ''] = value.split('?')
  const modes = new URLSearchParams(query)
  if (path === 'ai-security') {
    const tab = modes.get('tab') || 'configuration'
    modes.set('tab', tab === 'evaluate' ? 'rag' : tab)
    if (tab === 'configuration' && !modes.has('section')) modes.set('section', 'applications')
  } else if (path === 'ai-gateway') {
    const tab = modes.get('tab') || 'overview'
    modes.set('tab', tab === 'models' ? 'providers' : tab === 'finops' ? 'usage' : tab)
  } else if (path === 'security-platform' && forSidebar) {
    modes.set('tab', 'risks')
  }
  return { path: path === 'tools' ? 'ai-data-security' : path, modes }
}

export function activeWorkspaceNavigation(path: string, role: string) {
  const current = menuRoute(workspaceProductPath(path))
  let best: { group: WorkspaceNavGroup; item: NavigationEntry; parent?: WorkspaceNavBranch; exact: boolean } | undefined
  let bestScore = -1
  for (const group of workspaceNavigationGroups) {
    for (const item of workspaceNavigationEntries(group)) {
      if (!canOpenNavigationEntry(item, role)) continue
      for (const candidate of item.destination ? [item.path, item.destination] : [item.path]) {
        const target = menuRoute(candidate)
        const exact = current.path === target.path
        if (!exact && !current.path.startsWith(target.path + '/')) continue
        const modes = [...target.modes].filter(([key]) => ['tab', 'kind', 'section', 'navScenario'].includes(key))
        if (modes.some(([key, value]) => current.modes.get(key) !== value)) continue
        const score = (exact ? 100 : 0) + target.path.split('/').length * 10 + modes.length
        if (score > bestScore) {
          const parent = group.items.find((entry): entry is WorkspaceNavBranch => 'children' in entry && entry.children.includes(item))
          best = { group, item, parent, exact }
          bestScore = score
        }
      }
    }
  }
  return best
}
