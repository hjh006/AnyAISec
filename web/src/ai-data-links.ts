import type { DataPath } from './ai-risk-graph.ts'
export const pathReasons: Record<string,string> = {
  candidate: '静态条件相符，执行时仍需授权', purpose_required: '执行时需核对用途', approval_required: '需要独立操作审批',
  principal_expired: '主体停用或授权失效', document_expired: '资料授权失效', document_categories: '资料输出类别受限',
  destination_scope: '目标或主体范围不符', model_region: '模型区域受限', model_evidence: '模型准入证据不足',
  tool_evidence: '工具制品证据不足', destination_categories: '目标数据类别受限', source_purpose_denied: '资料用途不相容',
  source_retention_denied: '留存期限超出资料限制', source_training_use_denied: '资料限制训练使用',
  destination_handling_missing_or_expired: '处理约定缺失或到期', destination_privacy_terms_denied: '处理约定不满足要求',
}
export const dataStatuses = {
  pending:'待独立复核', approved:'已复核', stale:'关联范围变化', expired:'已到期', rejected:'已驳回', revoked:'已撤销',
}
export interface DataLink {
  id: number; activityId: number; assetId: number; documentRef: string; evidenceDigest: string; state: string
  status: keyof typeof dataStatuses; actorId: number; reviewerId?: number; revokedBy?: number; expiresAt: string
  classificationRevision: number; activityRevision: number; bindingRevision: number; catalogDigest: string
  categoryGap?: boolean; paths?: DataPath[]; truncated?: boolean
}
export interface LinkPage {
  actorId: number; activityId: number; assetId: number; assetRef: string; classificationRevision: number
  activityRevision: number; bindingRevision: number; catalogDigest: string; current: boolean; verified: boolean
  documents: { ref: string; documentId: string; version: string; aclVersion: string; knowledgeBase: string }[]
  links: DataLink[]
}
export function linkedPage(page: LinkPage, activity: { id:number; assetId:number; revision:number }) {
  return page?.activityId === activity.id && page.assetId === activity.assetId && page.activityRevision === activity.revision &&
    typeof page.current === 'boolean' && typeof page.verified === 'boolean' && Number.isSafeInteger(page.actorId) && page.actorId > 0 &&
    Array.isArray(page.documents) && page.documents.every(d => d?.ref && d.version && d.aclVersion) && Array.isArray(page.links) &&
    page.links.every(l => l?.activityId === page.activityId && l.assetId === page.assetId && Object.hasOwn(dataStatuses,l.status) &&
      /^[a-f0-9]{64}$/.test(l.evidenceDigest) && (l.paths === undefined || Array.isArray(l.paths) &&
        l.paths.every(p => p && ['model','tool'].includes(p.kind) && Object.hasOwn(pathReasons,p.reason))))
}
export function linkActions(role: string, actor: number, row: DataLink) {
  if (!['owner','reviewer'].includes(role) || !['pending','approved'].includes(row.state)) return []
  if (row.status === 'pending' && actor !== row.actorId) return ['approve','reject','revoke'] as const
  return ['revoke'] as const
}
