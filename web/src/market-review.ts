export interface MarketSource {
  kind?: string
  title: string
  sourceUrl: string
  review: string
}
export interface Market {
  code: string
  name: string
  m49?: string
  sourceLevel?: 'scoped_instrument' | 'local_reference' | 'regional_guidance' | 'local_sources_required' | string
  privacyTracker?: 'listed' | 'draft' | 'not_listed' | 'no_data' | 'outside_tracker' | string
  cybercrimeTracker?: 'listed' | 'draft' | 'not_listed' | 'no_data' | 'outside_tracker' | string
  documentIndexCovered?: boolean
  privacyDocuments: number
  cybercrimeDocuments: number
  readinessReportUrl?: string
  privacyAuthorityDirectory?: string
  policyNavigatorUrl?: string
  sources: MarketSource[]
  regionalGuidance?: MarketSource[]
  developments?: MarketSource[]
}
export interface MarketCatalog {
  version: string
  reviewDue: string
  refreshRequired: boolean
  trackerUrl?: string
  trackerSha256?: string
  documentIndexUrl?: string
  documentIndexSha256?: string
  namesUrl?: string
  policyNavigatorUrl?: string
  markets: Market[]
  globalGuidance: MarketSource[]
}
export interface MarketControlCoverage {
  code: string
  status: 'observed' | 'gap' | 'not_applicable'
  observed: number
  required: number
}
export interface MarketRenewalBucket {
  kind: string
  missingOrInvalid: number
  expired: number
  dueSoon: number
  current: number
  earliestExpiry?: string
}
export interface MarketReviewEntry {
  code: string
  otherMarketModels: number
  unresolvedModelRegions: number
  reviewTopics: string[]
}
export interface Readiness {
  asOf?: string
  publishedRevision?: number
  gatewayRevision?: number
  technicalStatus?: 'observed' | 'gaps' | string
  publicationReviewSource?: 'recorded' | 'legacy_verified' | 'missing' | string
  manualReviewRequired?: boolean
  renewalDays?: number
  controls?: MarketControlCoverage[]
  renewals?: MarketRenewalBucket[]
  reviews?: MarketReviewEntry[]
  catalog: MarketCatalog
  selection: {
    mode: 'auto' | 'explicit' | 'all'
    processingMarkets: string[]
    serviceMarkets: string[]
    additionalMarkets: string[]
    unresolvedModelRegions: number
    guidance?: string
  }
  reviewTasks: { role: string; topic: string; markets: string[]; guidance: string }[]
  coverage: {
    publishedApps: number
    authorizedApps?: number
    reportingApps: number
    executionApps: number
    outputHeldApps?: number
    intakeReadyApps: number
    windowDays: number
  }
  intake: {
    windowDays: number
    retentionDays: number
    expiredPending: boolean
    truncated: boolean
    groups: { kind: string; received: number; incomplete: number }[]
  }
}

export const sourceLevelLabels: Record<string, string> = {
  scoped_instrument: '当地法规 / 指令',
  local_reference: '当地指南 / 政策',
  regional_guidance: '仅有区域参考',
  local_sources_required: '缺当地专项资料',
}

export const sourceKindLabels: Record<string, string> = {
  law: '法规',
  directive: '指令',
  guidance: '指南',
  policy: '政策',
  proposal: '提案 / 咨询',
}

export const trackerStatusLabels: Record<string, string> = {
  listed: '已收录立法',
  draft: '立法草案',
  not_listed: '未收录立法',
  no_data: '暂无数据',
  outside_tracker: '未在追踪名单',
}

export const publicationReviewLabels: Record<string, string> = {
  recorded: '已记录独立复核',
  legacy_verified: '历史发布已核验',
  missing: '缺少独立复核',
}

export function marketSummaryCounts(markets: readonly Market[]) {
  let scopedInstrument = 0
  let localReference = 0
  let regionalOnly = 0
  let missingLocal = 0
  let withDevelopments = 0
  for (const m of markets) {
    if (m.sourceLevel === 'scoped_instrument') scopedInstrument += 1
    else if (m.sourceLevel === 'local_reference') localReference += 1
    else if (m.sourceLevel === 'regional_guidance') regionalOnly += 1
    else if (m.sourceLevel === 'local_sources_required' || !m.sources?.length) missingLocal += 1
    if (m.developments?.length) withDevelopments += 1
  }
  return { total: markets.length, scopedInstrument, localReference, regionalOnly, missingLocal, withDevelopments }
}
export const topics: Record<string, string> = {
  resolve_processing_jurisdiction: '处理地与管辖范围', verify_sector_scope: '行业适用性',
  role_sector_and_effective_dates: '业务角色与生效日期', verify_service_locations_and_subprocessors: '处理地点与分包商',
  health_data_cloud_scope: '医疗数据与云服务', significant_decision_disclosure: '重大决定披露',
  financial_sector_recordkeeping: '金融业务记录', employment_decision_evidence: '用工决定依据',
  protect_private_communications: '私人通信保护', protect_outsourced_data: '外包数据保护',
  insurance_tool_usage: '保险行业工具使用', incident_reporting_and_retention: '事件报告与留存',
  content_provenance: '内容来源与标识', post_market_monitoring: '投放后监测', refresh_sources: '更新公开资料',
  local_sources_required: '补充当地资料', confirm_binding_local_rules: '核实当地约束性规则',
  verify_local_privacy_text: '核实个人数据规则', verify_local_cybercrime_text: '核实网络犯罪法规',
  automated_profiling_safeguards: '自动画像保护', local_storage_and_transfers: '本地存储与传输',
  classified_data_transfers: '数据分类与传输', lawful_use_and_impact: '使用依据与影响评估',
  notice_and_human_review: '告知与人工复核', assess_international_transfers: '跨境传输评估',
  model_data_protection: '模型数据保护', territorial_applicability: '属地适用范围',
  review_country_readiness: '地区能力评估', track_pending_policy: '政策动态跟踪',
}
export const resultKinds: Record<string, string> = {
  gateway: 'AI 网关', classification_training: '分类训练', classification_evaluation: '分类评估',
  api_validation: 'API 验证', rule_calibration: '规则校准', discovery: '自动发现', openapi_scan: '契约扫描', other: '其他',
}

const regions = new Intl.DisplayNames(['zh-CN'], { type: 'region' })
export function marketName(code: string) {
  return /^[A-Z]{2}$/.test(code) ? regions.of(code) || code : code
}
export function selectedMarkets(selection: string[], catalog: Market[]) {
  const allowed = new Set(catalog.map(m => m.code))
  return [...new Set(selection)].filter(code => allowed.has(code) && /^[A-Z]{2}$/.test(code)).sort()
}
export function publicReference(value: string) {
  try {
    const url = new URL(value)
    return url.protocol === 'https:' && !url.username && !url.password ? url.href : undefined
  } catch {
    return undefined
  }
}
