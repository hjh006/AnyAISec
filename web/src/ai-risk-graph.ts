import { behaviorRules, behaviorOutcomes, type BehaviorRule, type BehaviorWindow } from './ai-agent-behavior.ts'

export const nodeKinds = {
  application: '应用', principal: '调用主体', model: '模型', provider: '供应商', tool: '工具',
  component: '依赖组件', skill: '技能制品', data_asset: '数据资产', document: '资料', knowledge_base: '知识库', task: '任务', finding: '风险线索',
}
export const nodeStatuses = {
  active: '有效', disabled: '已停用', expired: '已到期', cancelled: '已终止', completed: '已完成',
  historical: '历史记录', observed: '已观察',
}
export const relationLabels = {
  principal_application: '主体与应用', application_model: '应用与模型', application_tool: '应用与工具',
  application_document: '应用与资料', principal_document: '主体与资料', principal_tool: '主体与工具',
  application_skill: '应用技能', artifact_component: '制品组件', component_dependency: '组件依赖',
  asset_document: '已复核资料来源', asset_application: '处理活动绑定',
  document_base: '资料所属知识库', model_provider: '模型供应商', application_task: '应用绑定任务',
  principal_task: '主体绑定任务', task_delegation: '父子任务委托', task_finding: '任务风险线索',
  task_tool: '工具调用', task_model: '模型调用', task_document: '资料读取',
}
export const basisLabels = { inventory: '签名清单', reviewed: '独立复核', catalog: '目录声明', task: '任务绑定', observed: '回执关联' }

export type NodeKind = keyof typeof nodeKinds
export type GraphBasis = keyof typeof basisLabels
export interface RiskNode {
  policyRef?: string
  id: string
  kind: NodeKind
  status: keyof typeof nodeStatuses
  highImpact?: boolean
  sensitive?: boolean
  rule?: BehaviorRule
  severity?: 'medium' | 'high'
  occurredAt?: string
}
export interface RiskEdge {
  from: string
  to: string
  relation: keyof typeof relationLabels
  basis: GraphBasis
  receiptId?: number
  outcome?: keyof typeof behaviorOutcomes
}
export interface DataPath { principal: string; target: string; kind: 'model' | 'tool'; reason: string }
export interface DataScope {
  ref: string; asset: string; document: string; application: string
  categoryGap: boolean; paths?: DataPath[]; truncated: boolean
}
export interface ComponentCoverage {
  targets: number; missing: number; historical: number; untrusted: number; expired: number; evaluated: number;
  unassessed: number; mismatched: number; highRisk: number; sampled: number; resultLimit: number; nodeLimit: number
}
export interface RiskGraph {
  components?: ComponentCoverage
  dataScopes?: DataScope[]
  generatedAt: string
  catalogSource: 'draft' | 'published' | 'none'
  revision: number
  hours: BehaviorWindow
  scannedSteps: number
  verifiedSteps: number
  truncated: boolean
  nodes: RiskNode[]
  edges: RiskEdge[]
}

export function validRiskGraph(g: RiskGraph, hours: BehaviorWindow) {
  if (!g || g.hours !== hours || !Number.isFinite(Date.parse(g.generatedAt)) ||
      !['published', 'draft', 'none'].includes(g.catalogSource) || typeof g.truncated !== 'boolean' ||
      ![g.revision, g.scannedSteps, g.verifiedSteps].every(value => Number.isSafeInteger(value) && value >= 0) ||
      !Array.isArray(g.nodes) || !Array.isArray(g.edges)) return false
  const ids = new Set<string>()
  for (const node of g.nodes) {
    if (!node || !Object.hasOwn(nodeKinds, node.kind) || !Object.hasOwn(nodeStatuses, node.status) ||
        (node.policyRef !== undefined && !/^~[\w-]{38}$/.test(node.policyRef)) || typeof node.id !== 'string' || !node.id || ids.has(node.id) ||
        (node.rule && !Object.hasOwn(behaviorRules, node.rule))) return false
    ids.add(node.id)
  }
  if (g.dataScopes !== undefined) {
    const kinds = new Map(g.nodes.map(n => [n.id,n.kind]))
    const reviewed = new Set(g.edges.filter(e => e?.basis === 'reviewed').map(e => [e.from,e.to,e.relation].join('/')))
    if (!Array.isArray(g.dataScopes) || !g.dataScopes.every(s => s && typeof s.ref === 'string' &&
        kinds.get(s.asset) === 'data_asset' && kinds.get(s.document) === 'document' && kinds.get(s.application) === 'application' &&
        reviewed.has([s.asset,s.document,'asset_document'].join('/')) && reviewed.has([s.asset,s.application,'asset_application'].join('/')) &&
        typeof s.truncated === 'boolean' && typeof s.categoryGap === 'boolean' &&
        (s.paths === undefined || Array.isArray(s.paths) && s.paths.every(p => p && kinds.get(p.principal) === 'principal' &&
          (p.kind === 'model' || p.kind === 'tool') && kinds.get(p.target) === p.kind && typeof p.reason === 'string')))) return false
  }
  return g.edges.every(e => ids.has(e?.from) && ids.has(e.to) && e.from !== e.to &&
    Object.hasOwn(basisLabels, e.basis) && Object.hasOwn(relationLabels, e.relation) &&
    (!e.outcome || Object.hasOwn(behaviorOutcomes, e.outcome)))
}

export function nodeName(node: RiskNode) {
  return node.rule ? behaviorRules[node.rule].label : nodeKinds[node.kind]
}

export function matchRiskNode(node: RiskNode, kind: NodeKind | '', keyword: string) {
  if (kind && node.kind !== kind) return false
  const text = [node.id, nodeKinds[node.kind], nodeName(node), nodeStatuses[node.status],
    node.sensitive ? '敏感' : '', node.highImpact ? '高影响' : '', node.severity === 'high' ? '高风险' : ''].join(' ')
  return text.toLowerCase().includes(keyword.trim().toLowerCase())
}

export interface RiskLink { edge: RiskEdge; neighbor: RiskNode }
export interface RiskImpact { application: RiskNode; via?: RiskNode; basis: GraphBasis[] }

function priority(link: RiskLink) {
  if (link.neighbor.kind === 'finding') return link.neighbor.severity === 'high' ? 0 : 1
  if (link.neighbor.highImpact || link.neighbor.sensitive) return 2
  return link.edge.basis === 'observed' ? 3 : link.edge.basis === 'task' ? 4 : 5
}

export function riskIndex(g: RiskGraph, basis: GraphBasis | '') {
  const nodes = new Map(g.nodes.map(node => [node.id, node]))
  const adjacency = new Map(g.nodes.map(node => [node.id, [] as RiskLink[]]))
  for (const edge of g.edges) {
    if (basis && edge.basis !== basis) continue
    adjacency.get(edge.from)!.push({ edge, neighbor: nodes.get(edge.to)! })
    adjacency.get(edge.to)!.push({ edge, neighbor: nodes.get(edge.from)! })
  }
  for (const links of adjacency.values()) links.sort((a, b) => priority(a) - priority(b))
  return adjacency
}

// These are investigation candidates. Traversal is undirected, bounded to two
// edges, and never interprets a relation as a grant or successful execution.
export function affectedApplications(adjacency: Map<string, RiskLink[]>, id: string) {
  const applications = new Map<string, RiskImpact>()
  const direct = adjacency.get(id) ?? []
  for (const link of direct) {
    if (link.neighbor.kind === 'application') {
      applications.set(link.neighbor.id, { application: link.neighbor, basis: [link.edge.basis] })
    }
  }
  const visited = new Set<string>()
  for (const { edge, neighbor } of direct) {
    if (edge.basis === 'reviewed' || visited.has(neighbor.id)) continue
    visited.add(neighbor.id)
    for (const next of adjacency.get(neighbor.id) ?? []) {
      const app = next.neighbor
      if (next.edge.basis !== 'reviewed' && app.kind === 'application' && app.id !== id && !applications.has(app.id)) {
        applications.set(app.id, { application: app, via: neighbor, basis: [edge.basis, next.edge.basis] })
      }
    }
  }
  return [...applications.values()]
}

export function startNode(nodes: RiskNode[], index: Map<string, RiskLink[]>) {
  const linked = (n: RiskNode) => index.get(n.id) ?? []
  return nodes.find(n => n.kind === 'task' && linked(n).some(l => l.neighbor.kind === 'finding')) ??
    nodes.find(n => n.kind === 'application' && linked(n).length) ??
    nodes.find(n => linked(n).length) ?? nodes[0]
}

export function riskLayout(focus: RiskNode, links: RiskLink[], width: number) {
  const compact = width < 620
  const neighbors = new Map<string, RiskLink>()
  for (const link of links) if (!neighbors.has(link.neighbor.id)) neighbors.set(link.neighbor.id, link)
  const ordered = [...neighbors.values()]
  const left = ordered.filter(l => l.edge.to === focus.id)
  const right = ordered.filter(l => l.edge.from === focus.id)
  const cap = compact ? 5 : 4
  const columns = compact ? [[], ordered.slice(0, cap)] : [left.slice(0, cap), right.slice(0, cap)]
  const both = columns.every(column => column.length)
  const step = compact ? 108 : 96
  const height = Math.max(226, Math.max(...columns.map(column => column.length)) * step + 16)
  const card = Math.min(198, Math.floor(width * (both ? .255 : compact ? .416 : .33)))
  const centerX = both || !links.length ? width / 2 : width * (columns[0].length ? .76 : .24)
  const centerY = height / 2
  const others = columns.flatMap((column, side) => column.map(({ edge, neighbor }, i) => {
    const x = side ? width - card / 2 - 8 : card / 2 + 8
    const y = centerY + step * (i - (column.length - 1) / 2)
    const dir = side ? 1 : -1
    const start = centerX + dir * card / 2
    const end = x - dir * card / 2
    const bend = (start + end) / 2
    const path = edge.from === focus.id
      ? 'M' + start + ' ' + centerY + ' C' + bend + ' ' + centerY + ' ' + bend + ' ' + y + ' ' + end + ' ' + y
      : 'M' + end + ' ' + y + ' C' + bend + ' ' + y + ' ' + bend + ' ' + centerY + ' ' + start + ' ' + centerY
    return { x, y, path, edge, neighbor }
  }))
  return { centerX, centerY, card, height, others, total: neighbors.size }
}
