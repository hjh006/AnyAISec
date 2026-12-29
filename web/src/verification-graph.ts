import {
  basisLabels, nodeName, nodeStatuses, relationLabels, validRiskGraph,
  type RiskGraph, type RiskNode, type RiskEdge,
} from './ai-risk-graph.ts'
import type { VerificationReport } from './ai-verification-report.ts'

export interface GraphReview {
  digest: string
  reportDigest: string
  snapshot: {
    runId: number
    version: string
    inspection: string
    engine: string
    behavior: string
    observation: string
    stepLimit: number
    taskLimit: number
    receiptLimit: number
    nodeLimit: number
    edgeLimit: number
    graph: RiskGraph
  }
  diff?: {
    against: number
    asOf: string
    revision: number
    catalog: RiskGraph['catalogSource']
    truncated: boolean
    rulesChanged: boolean
    scopesChanged?: boolean
    onlyOriginal: string[]
    onlyCompared: RiskNode[]
    changed: RiskNode[]
    originalEdges: RiskEdge[]
    comparedEdges: RiskEdge[]
  }
}
export interface PreparedExport {
  id: number
  actorId: number
  preparedAt: string
  format: 'markdown' | 'graph_json'
  graphDigest?: string
  reportDigest: string
  fileDigest: string
  bytes: number
}
export const catalogs = { none: '无目录', published: '发布版', draft: '草稿' }

export function matchesGraph(value: GraphReview, report: VerificationReport, against: number) {
  const s = value?.snapshot
  if (!report.graphDigest || s?.runId !== report.runId || value.digest !== report.graphDigest || report.digest !== value.reportDigest ||
      !validRiskGraph(s.graph, 24) || s.graph.nodes.length !== report.graphNodes || s.graph.edges.length !== report.graphEdges ||
      ![s.version, s.engine, s.inspection, s.behavior, s.observation].every(v => typeof v === 'string' && v.length > 0) ||
      ![s.taskLimit, s.receiptLimit, s.stepLimit, s.nodeLimit, s.edgeLimit].every(v => Number.isSafeInteger(v) && v > 0)) return false
  const d = value.diff
  if (against === -1) return d === undefined
  if (!d || d.against !== against || against === report.runId || !Number.isFinite(Date.parse(d.asOf)) ||
      !Object.hasOwn(catalogs,d.catalog) || !Number.isSafeInteger(d.revision) || d.revision < 0 ||
      typeof d.truncated !== 'boolean' || typeof d.rulesChanged !== 'boolean' ||
      ![d.onlyOriginal, d.onlyCompared, d.changed, d.originalEdges, d.comparedEdges].every(Array.isArray)) return false
  const orig = new Map(s.graph.nodes.map(n => [n.id, n]))
  for (const id of d.onlyOriginal) if (!orig.delete(id)) return false
  for (const n of d.changed) {
    if (!orig.has(n?.id)) return false
    orig.set(n.id,n)
  }
  const edgeKey = (e: RiskEdge) => JSON.stringify([e?.from, e?.to, e?.relation, e?.basis, e?.receiptId, e?.outcome])
  const remaining = new Map(s.graph.edges.map(e => [edgeKey(e),e]))
  for (const e of d.originalEdges) if (!remaining.delete(edgeKey(e))) return false
  return validRiskGraph({ ...s.graph, dataScopes: undefined, nodes: [...orig.values(), ...d.onlyCompared], edges: [...remaining.values(), ...d.comparedEdges] }, 24)
}

export function graphRows(review: GraphReview, changes: boolean) {
  const g = review.snapshot.graph
  const d = review.diff
  const nodes = new Map(g.nodes.map(n => [n.id, n]))
  const all = new Map(nodes)
  for (const n of d?.onlyCompared ?? []) all.set(n.id, n)
  const describe = (n: RiskNode) => nodeName(n) + ' · ' + nodeStatuses[n.status] + (n.sensitive ? ' · 敏感' : '') + (n.highImpact ? ' · 高影响' : '')
  const node = (n: RiskNode, label: string) => ({ label, title: describe(n), detail: n.id })
  const edge = (e: RiskEdge, label: string) => ({
    label,
    title: nodeName(all.get(e.from)!) + ' → ' + nodeName(all.get(e.to)!) + ' · ' + relationLabels[e.relation],
    detail: e.from + ' → ' + e.to + ' · ' + basisLabels[e.basis] + (e.receiptId ? ' #' + e.receiptId + ' · ' + e.outcome : ''),
  })
  if (!d || !changes) return [...g.nodes.map(n => node(n, '原节点')), ...g.edges.map(e => edge(e, '原关系'))]
  return [
    ...d.changed.map(n => {
      const before = nodes.get(n.id)!
      return { label: '节点变化', title: describe(before) + ' → ' + describe(n), detail: n.id + (before.policyRef !== n.policyRef ? ' · 配置引用变化' : '') }
    }),
    ...d.onlyOriginal.map(id => node(nodes.get(id)!, '仅原样本')),
    ...d.onlyCompared.map(n => node(n, '仅对比样本')),
    ...d.originalEdges.map(e => edge(e, '仅原样本')),
    ...d.comparedEdges.map(e => edge(e, '仅对比样本')),
  ]
}
