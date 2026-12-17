import type { WorkbenchItem } from './classification-workbench'
import type { ClassificationStandard } from './classification-standards'

export interface RecognitionPolicy {
  key: string
  version: number
  name: string
  family: string
  target: 'metadata' | 'content'
  category: string
  dataCategory: string
  businessLevel: string
  automatic: boolean
  pairedField?: string
  aliases?: string[]
  criterion: string
}

export interface RecognitionExample {
  title: string
  field: string
  comment: string
  hint: string
  samples: string[]
  checks: {
    name: boolean
    comment: boolean
    rows: number
    matchedRows: boolean[]
    matches: { key: string; basis: string; matchCount: number; scannedCount: number; corroborated?: boolean; automatic?: boolean }[]
  }[]
}

export interface RecognitionCatalog {
  version: string
  items: RecognitionPolicy[]
  examples?: RecognitionExample[]
}

export interface AIProfile {
  id: number
  name: string
  baseUrl: string
  protocol: 'chat_completions' | 'responses'
  model: string
  enabled: boolean
  allowMetadata: boolean
  revision: number
  hasApiKey: boolean
}

export interface EngineState {
  local: { version: string; ruleKinds: string[]; formats: string[]; policyCount: number; automaticCount: number; familyCount: number; distributionCount: number; pairedCount: number }
  settings: { mode: 'local' | 'hybrid'; defaultProfileId: number | null; revision: number }
  profiles: AIProfile[]
  encryptionReady: boolean
}

export interface AIInput {
  assetId: number
  revision: number
  inputDigest: string
  metadata: {
    kind: string
    signals?: string[]
    topics?: string[]
    evidence?: { signal: string; source: string; frequency: string; corroborated?: boolean }[]
    fields?: { name: string; categories?: string[] }[]
  }
}

export interface AISuggestion {
  id: number
  assetId: number
  assetRevision: number
  profileId: number
  profileRevision: number
  inputDigest?: string
  category: string
  businessLevel: string
  createdAt: string
  knowledgeContext?: unknown[]
}

export type Recommendation = {
  digest: string
  category?: string
  businessLevel?: string
  blocked?: 'manual' | 'existing' | 'stale'
}
export const blockLabels = { manual: '已人工确认', existing: '已有分类或依据', stale: '需核对来源或版本' }

export function allowedProfiles(engine?: EngineState) {
  return engine?.profiles.filter(p => p.enabled && p.allowMetadata) ?? []
}

export function activeProfile(engine?: EngineState) {
  if (engine?.settings.mode === 'hybrid') {
    return allowedProfiles(engine).find(p => p.id === engine.settings.defaultProfileId)
  }
}

export function hasInput(input: AIInput) {
  const { signals, topics, fields } = input.metadata
  return Boolean(signals?.length || topics?.length || fields?.some(f => f.categories?.length))
}

const categories = ['business', 'personal', 'sensitive_personal']
const levels = ['internal', 'confidential']
export function hasGrade(r?: Pick<Recommendation, 'category' | 'businessLevel'>) {
  return !!r && categories.includes(r.category ?? '') && levels.includes(r.businessLevel ?? '') &&
    (r.category !== 'sensitive_personal' || r.businessLevel === 'confidential')
}

// The server repeats every check under lock. Keep stale or weaker alternatives
// visible for inspection, without presenting them as one-click decisions.
export function suggestionIssue(item: WorkbenchItem, suggestion: AISuggestion, engine?: EngineState, input?: AIInput) {
  const r = item.recommendation
  if (!r || r.blocked) return '请单独复核'
  if (Number(item.asset.id) !== suggestion.assetId || item.revision !== suggestion.assetRevision ||
      !input?.inputDigest || input.inputDigest !== suggestion.inputDigest || input.assetId !== suggestion.assetId || input.revision !== item.revision) return '输入已变化或无法核验'
  if (suggestion.knowledgeContext?.length) return '含知识库引用，请单独复核'
  if (engine?.settings.mode !== 'hybrid' || !allowedProfiles(engine).some(p => p.id === suggestion.profileId && p.revision === suggestion.profileRevision)) return '模型配置已变化或停用'
  if (!hasGrade(suggestion)) return '请单独复核属性与级别'
  if (categories.indexOf(suggestion.category) < categories.indexOf(r.category ?? '') ||
      levels.indexOf(suggestion.businessLevel) < levels.indexOf(r.businessLevel ?? '')) return '低于本地建议，请单独复核'
  return ''
}

export function applicableRules(standard?: ClassificationStandard) {
  return standard?.rules.filter(rule => !rule.levelCodes?.length) ?? []
}
export function preferredRule(standard?: ClassificationStandard) {
  const rules = applicableRules(standard)
  return rules.find(rule => rule.id === 'industry-business-classification') ?? (rules.length === 1 ? rules[0] : undefined)
}

function searchKey(s: string) {
  return s.normalize('NFKC').toLowerCase().replace(/[\s_.-]+/g, '')
}

export function policyMatches(p: RecognitionPolicy, text: string, target: string, family = '') {
  if (family && p.family !== family) return false
  const type = p.key.startsWith('builtin.profile.') ? 'distribution' : p.target
  if (target === 'automatic' ? !p.automatic && !p.pairedField : !!target && target !== type) return false
  const needle = searchKey(text)
  return !needle || [p.name, p.key, p.family, p.category, p.criterion, p.pairedField ?? '', ...(p.aliases ?? [])]
    .some(value => searchKey(value).includes(needle))
}
