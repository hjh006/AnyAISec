import { isReferencePublication, type ClassificationRecord, type ClassificationStandards } from './classification-standards.ts'

export interface ClassificationTaxonomy {
  id: number | string
  parentId?: number | string | null
  name: string
  path: string
  revision: number
  enabled: boolean
  description: string
}

export interface ClassificationCandidate {
  name: string; category: string; source: string; location?: string; observedAt: string
  runId?: string; scanId?: number; sourceId?: number; ruleKey?: string; ruleVersion?: number
  policyName?: string; family?: string; basis?: string; corroborated?: boolean
  current?: boolean; method?: string; matchCount?: number; scannedCount?: number
}

export function classificationCandidateMethodLabel(method: string) {
  return ({ asset_name: '登记名称', bounded_local_file: '本地文件限量检查', metadata: '元数据规则', source_aggregate: '源内格式聚合', bounded_customer_sample: '受限内容样本' } as Record<string, string>)[method] || method
}

const basisLabels: Record<string, string> = {
  name: '字段名', comment: '字段注释', name_comment: '字段名与注释',
  table_name: '表名', table_comment: '表注释', table_name_comment: '表名与注释',
  file_name: '文件名', header: 'CSV 表头', json_key: 'JSON 键名',
  cell: '原值格式', fragment: '正文片段', mixed: '原值及片段', distribution: '样本分布',
}
export function evidenceLabel(c: Pick<ClassificationCandidate, 'method' | 'basis' | 'ruleKey'>) {
  if (c.ruleKey?.startsWith('builtin.format.inline_')) return '正文标签与值'
  return basisLabels[c.basis ?? ''] ?? classificationCandidateMethodLabel(c.method ?? '')
}

export function sampleRatio(c?: Pick<ClassificationCandidate, 'method' | 'matchCount' | 'scannedCount' | 'current'>) {
  if (!c || c.current === false || !['source_aggregate', 'bounded_customer_sample', 'bounded_local_file'].includes(c.method || '')) return ''
  if (c.matchCount == null || !c.scannedCount || c.matchCount < 0 || c.matchCount > c.scannedCount) return ''
  const rate = Number((100 * c.matchCount / c.scannedCount).toFixed(1))
  return c.matchCount + ' / ' + c.scannedCount + ' · ' + rate + '%'
}

// Collector aliases have no business meaning. A stable asset number and
// both ends of the alias are more useful than a row of clipped hashes.
export function assetDisplayName(item: WorkbenchItem) {
  const name = item.asset.name
  if (!item.catalog?.sourceId) return name
  const match = /^(field|table|file)[_-]([a-f0-9]{12,64})(\.[a-z0-9]{2,5})?$/.exec(name)
  if (match && item.catalog.kind === match[1]) {
    const kind = match[1] === 'field' ? '字段' : match[1] === 'table' ? '表' : '文件'
    return kind + ' #' + item.asset.id + ' · ' + match[2].slice(0, 5) + '…' + match[2].slice(-4) + (match[3] ?? '')
  }
  return name
}

export function sampleScope(item: WorkbenchItem) {
  const catalog = item.catalog
  if (!catalog || !catalog.current || !catalog.sourceId || !['field', 'table', 'file'].includes(catalog.kind)) return ''
  if (catalog.sampleStatus === 'metadata_only') return '此来源仅检查目录信息，不抽取原始内容'
  if (catalog.sampleStatus === 'unknown') return '本次未取得可检查的文件内容'
  if (catalog.sampled == null) return '本次没有可核验的内容抽样统计'
  const limit = catalog.sampleStatus === 'partial' ? '，仅覆盖部分内容' : ''
  if (catalog.kind === 'file') return '文件已检查 ' + catalog.sampled + ' 个内容单元' + limit
  if (catalog.kind === 'field') return '本列已检查 ' + catalog.sampled + ' 个非空样本'
  if (!catalog.sampled) return '本次未取得可检查的数据行'
  return '本表已抽查 ' + catalog.sampled + ' 行' + limit
}

export interface WorkbenchItem extends ClassificationRecord {
  candidates: ClassificationCandidate[]
  candidateCount: number
  recommendation?: import('./classification-recognition').Recommendation
  suggestedCategory?: string
  suggestedBusinessLevel?: string
  standardDefinition?: import('./classification-standards').ClassificationStandard
  catalog?: {
    kind: string; source: string; sourceRef: string; system: string; database: string; schema: string
    table: string; field: string; current: boolean; observedAt: string; sourceId?: number; runId?: number; sampled?: number; sampleStatus?: string
  }
  taxonomy?: { id: number | string; name: string; path: string; revision: number; signature?: string }
  taxonomyStale: boolean
  needsReview?: boolean
  publicationState: 'unpublished' | 'published' | 'changed'
}

export type WorkbenchFacet = { key: string; count: number }
export interface ClassificationWorkbenchPage {
  items: WorkbenchItem[]
  total: number
  page: number
  pageSize: number
  counts: { total: number; needsReview: number; pending: number; reviewed: number; automatic: number; importantOrCore: number; changed: number; unpublished: number }
  facets: Record<'category' | 'businessLevel' | 'statutoryCategory' | 'source' | 'system' | 'kind', WorkbenchFacet[]>
  taxonomy: ClassificationTaxonomy[]
}

export interface ClassificationPublication {
  id: number | string
  title: string
  note: string
  status: 'submitted' | 'published' | 'rejected'
  creator: string
  createdBy: number
  createdAt: string
  reviewer?: string
  reviewedBy?: number
  reviewedAt?: string
  reviewNote?: string
  snapshotDigest: string
  itemCount: number
  items?: WorkbenchItem[]
}

export type ClassificationFilters = Record<'q' | 'source' | 'system' | 'kind' | 'category' | 'businessLevel' | 'statutoryCategory' | 'status' | 'taxonomyId', string>
export const emptyClassificationFilters = (): ClassificationFilters => ({ q: '', source: '', system: '', kind: '', category: '', businessLevel: '', statutoryCategory: '', status: '', taxonomyId: '' })
export const taxonomyPath = (item?: { path: string; name: string }) => item ? item.path || item.name : '未指定业务分类'
export const publicationStateLabels = { unpublished: '尚未发布', published: '与已发布版本一致', changed: '发布后已变化' }
export const publicationStatusLabels = { submitted: '待独立复核', published: '已发布', rejected: '已退回' }

// A move changes the depth of the entire subtree. Match the five levels enforced by the API.
export function taxonomyParents(nodes: ClassificationTaxonomy[], editing?: ClassificationTaxonomy) {
  const byId = new Map(nodes.map(item => [String(item.id), item]))
  function lineage(node: ClassificationTaxonomy) {
    const ids: string[] = []
    let current: ClassificationTaxonomy | undefined = node
    while (current && ids.length < 5) {
      const key = String(current.id)
      if (ids.includes(key)) return []
      ids.push(key)
      if (current.parentId == null) return ids
      current = byId.get(String(current.parentId))
    }
    return []
  }
  const paths = nodes.map(lineage)
  const branch = editing ? String(editing.id) : ''
  const height = Math.max(1, ...paths.map(path => path.indexOf(branch) + 1))
  return nodes.filter((_, i) => paths[i].length && !paths[i].includes(branch) && paths[i].length + height <= 5)
}

export function availableClassificationStandards(catalog?: ClassificationStandards) {
  return catalog?.items.filter(item => item.status === 'effective' || isReferencePublication(item)) ?? []
}
