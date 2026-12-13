import { parseResultJSON } from './result-fields.ts'
import { isTeamReference } from './team-reference.ts'
import type { AssetDraft, ImportManifest } from './api'

export const catalogAttributes = ['business', 'application', 'ownerTeam', 'businessOrganization', 'region', 'retention', 'cmdbId']
const kinds = ['business', 'application', 'database', 'table', 'field']

export function hasOnly(value: unknown, keys: readonly string[]): value is Record<string, unknown> {
  return !!value && typeof value === 'object' && !Array.isArray(value)
    && Object.keys(value).every(key => keys.includes(key))
}
export function isSource(value: unknown): value is string {
  return typeof value === 'string' && /^source-[a-f0-9]{32}$/.test(value)
}
export function isAsset(value: unknown): value is string {
  return typeof value === 'string' && /^asset-[a-f0-9]{32}$/.test(value)
}
// Keep the full reference for matching, copying and audit. The table only needs a locator.
export function assetSourceSummary(reference: string) {
  if (reference.length <= 4096 && reference.startsWith('[')) {
    try {
      const parts = parseResultJSON(reference)
      if (Array.isArray(parts) && parts.every(part => typeof part === 'string')) {
        const trail = parts.filter(Boolean).slice(-2).join(' / ')
        if (trail) return trail
      }
    } catch { /* Older sources can use non-JSON references. */ }
  }
  return reference.length > 24 ? reference.slice(0, 10) + '…' + reference.slice(-8) : reference
}

export const assetSystems: Record<string,string> = {
  postgresql: 'PostgreSQL', mysql: 'MySQL', mariadb: 'MariaDB', sqlserver: 'SQL Server',
  oracle: 'Oracle', sqlite: 'SQLite', mongodb: 'MongoDB', redis: 'Redis', elasticsearch: 'Elasticsearch',
  clickhouse: 'ClickHouse', kubernetes: 'Kubernetes', openapi: 'OpenAPI',
  object_storage: '对象存储', file_server: '文件服务', data_warehouse: '数据仓库',
  knowledge: '知识库', vector_database: '向量数据库', model_service: '模型服务', application: '业务应用',
}

export function assetDeclaration(draft: AssetDraft): AssetDraft | undefined {
  const {name, system, ownerTeam} = draft
  if (!isAsset(name) || (ownerTeam !== '' && !isTeamReference(ownerTeam)) ||
      !(Object.hasOwn(assetSystems, system) || /^system-[0-9a-f]{32}$/.test(system))) return
  return {name, system, ownerTeam}
}

function isBatch(value: unknown): value is string {
  return typeof value === 'string' && /^[a-f0-9]{32}$/.test(value)
}

// Rebuild each outgoing object. The browser must never post the uploaded bytes,
// arbitrary labels, old version 1 manifests, or unknown nested properties.
export function parseManifest(value: unknown): ImportManifest | undefined {
  if (!hasOnly(value, ['version','provider','source','batchId','assets']) || value.version !== 2 ||
      !isSource(value.source) || !isBatch(value.batchId) ||
      (value.provider !== 'postgresql' && value.provider !== 'openmetadata') ||
      !Array.isArray(value.assets) || value.assets.length > 1000) return
  const assets = []
  const seen = new Set<string>()
  for (const item of value.assets) {
    if (!hasOnly(item, ['name','sourceRef']) || !isAsset(item.sourceRef) || seen.has(item.sourceRef) ||
        item.name !== item.sourceRef) return
    seen.add(item.sourceRef)
    assets.push({ sourceRef: item.sourceRef, name: item.sourceRef })
  }
  return { version: 2, provider: value.provider, source: value.source, batchId: value.batchId, assets }
}

export function catalogAttribute(key: string, value: unknown): value is string {
  return catalogAttributes.includes(key) && typeof value === 'string'
    && (/^ref-[a-f0-9]{32}$/.test(value) || (key === 'region' && /^[A-Z]{2}$/.test(value)))
}

export function parseCMDB(value: unknown) {
  if (!hasOnly(value, ['version','source','batchId','records']) || value.version !== 2 ||
      !isSource(value.source) || !isBatch(value.batchId) || !Array.isArray(value.records) ||
      !value.records.length || value.records.length > 1000) return
  const records = []
  const seen = new Set<string>()
  for (const row of value.records) {
    if (!hasOnly(row, ['sourceRef','name','kind','parentRef','assetId','system','metadata']) ||
        !isAsset(row.sourceRef) || row.name !== row.sourceRef || seen.has(row.sourceRef) ||
        (row.parentRef !== '' && !isAsset(row.parentRef)) || typeof row.kind !== 'string' ||
        !kinds.includes(row.kind) || row.system !== 'cmdb' || !hasOnly(row.metadata, catalogAttributes)) return
    const assetId = row.assetId
    if (assetId !== undefined && (typeof assetId !== 'number' || !Number.isSafeInteger(assetId) || assetId < 0)) return
    const metadata: Record<string, string> = {}
    for (const [key, item] of Object.entries(row.metadata)) {
      if (!catalogAttribute(key, item)) return
      metadata[key] = item
    }
    seen.add(row.sourceRef)
    records.push({
      sourceRef: row.sourceRef, name: row.sourceRef, system: 'cmdb', kind: row.kind,
      parentRef: row.parentRef, ...(assetId ? { assetId } : {}), metadata,
    })
  }
  return { version: 2, source: value.source, batchId: value.batchId, records }
}

export function cmdbRegistration(text: string) {
  if (text.length > 256) return
  if (isSource(text.trim())) return text.trim()
  try {
    const parsed: unknown = parseResultJSON(text)
    if (hasOnly(parsed, ['source', 'provider']) && parsed.provider === 'cmdb' && isSource(parsed.source)) return parsed.source
  } catch { return }
}
