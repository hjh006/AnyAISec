import { activityFacts, isIssuedReference } from './activity-declaration.ts'

export type NetworkHistoryKind = 'network-bindings' | 'network-changes' | 'snapshots'
export interface NetworkBinding { id:number; revision:number; site:string; circuit:string; vrf:string; applicationRef:string; assetIds:number[]; activityIds:number[]; region:string; receiver:string; purpose:string; evidenceRef:string; updatedAt:string; evidenceType:string }
export interface NetworkChange { id:number; bindingId:number; bindingRevision:number; binding:NetworkBinding; proposedRegion:string; proposedApplicationRef:string; reason:string; affectedAssetIds:number[]; affectedActivityIds:number[]; warnings:string[]; status:string; createdBy:number; submittedByCurrentUser:boolean; createdAt:string; reviewer?:number; reviewedAt?:string; reviewNote?:string }
export interface NetworkSnapshot { id:number; digest:string; createdAt:string; findingsCount:number }
export interface NetworkHistoryPage<T> { items:T[]; limit:number; hasMore:boolean; nextCursor?:string; generatedAt:string; coverage:string }
export interface NetworkHistoryFilters { q:string; status:string; bindingId:string; createdFrom?:string; createdTo?:string }
export function networkRecordId(value:string):number {
  if (!/^[1-9]\d*$/.test(value) || !Number.isSafeInteger(Number(value))) throw new Error('记录编号应为正整数。')
  return Number(value)
}
export function networkScopeIds(value:string):number[] {
  const ids = [...new Set(value.split(/[\s,，]+/).filter(Boolean).map(networkRecordId))]
  if (ids.length > 100) throw new Error('每类最多关联 100 项，请核对范围。')
  return ids
}
export function networkHistoryQuery(kind:NetworkHistoryKind, filters:NetworkHistoryFilters, cursor=''):string {
  const query = new URLSearchParams({limit:'50'})
  if (cursor) query.set('cursor',cursor)
  if (kind==='network-bindings' && filters.q.trim()) query.set('q',filters.q.trim())
  if (kind==='network-changes') {
    if (filters.status) {
      if (!['pending_review','accepted','rejected'].includes(filters.status)) throw new Error('请选择有效的复核状态。')
      query.set('status',filters.status)
    }
    if (filters.bindingId.trim()) query.set('bindingId',String(networkRecordId(filters.bindingId.trim())))
  }
  if (kind==='snapshots') {
    for (const key of ['createdFrom','createdTo'] as const) {
      if (!filters[key]) continue
      const time = Date.parse(filters[key])
      if (!Number.isFinite(time)) throw new Error('请填写有效的冻结时间。')
      query.set(key,new Date(time).toISOString())
    }
    if (filters.createdFrom && filters.createdTo && Date.parse(filters.createdFrom)>=Date.parse(filters.createdTo)) throw new Error('结束时间应晚于开始时间。')
  }
  return '/'+kind+'?'+query
}

export type BindingDraft = {
  id:number; revision:number; site:string; circuit:string; vrf:string; applicationRef:string
  assetIds:string; activityIds:string; region:string; receiver:string; purpose:string; evidenceRef:string
}

export function validNetworkSearch(value: string) {
  return value === '' || /^[A-Za-z]{2}$/.test(value) || /^~[A-Za-z0-9_-]{5,38}$/.test(value)
}

function validReference(value: string, original?: string) {
  return /^ref-[0-9a-f]{32}$/.test(value) || (value === original && isIssuedReference(value))
}
function validRegion(value: string, original?: string) {
  return /^[A-Z]{2}$/.test(value) || validReference(value,original)
}

export function networkBindingResult(input: BindingDraft, previous?: NetworkBinding) {
  if (input.id !== (previous?.id ?? 0) || input.revision !== (previous?.revision ?? 0) ||
      !validReference(input.site,previous?.site) || !validReference(input.circuit,previous?.circuit) ||
      (input.applicationRef && !validReference(input.applicationRef,previous?.applicationRef)) ||
      (input.vrf && !validReference(input.vrf,previous?.vrf)) ||
      (input.region && !validRegion(input.region,previous?.region)) ||
      (input.receiver && !Object.hasOwn(activityFacts.recipient,input.receiver) && !validReference(input.receiver,previous?.receiver)) ||
      (!Object.hasOwn(activityFacts.purpose,input.purpose) && !validReference(input.purpose,previous?.purpose)) ||
      !(validReference(input.evidenceRef,previous?.evidenceRef) || /^[a-f0-9]{64}$/.test(input.evidenceRef))) return
  return {
    ...(previous && {id:previous.id,expectedRevision:previous.revision}),
    site:input.site,circuit:input.circuit,vrf:input.vrf,applicationRef:input.applicationRef,
    assetIds:networkScopeIds(input.assetIds),activityIds:networkScopeIds(input.activityIds),
    region:input.region,receiver:input.receiver,purpose:input.purpose,evidenceRef:input.evidenceRef,
  }
}

export function networkChangeResult(source: NetworkBinding, change: {proposedRegion:string; proposedApplicationRef:string}) {
  if (!validRegion(change.proposedRegion,source.region) ||
      !validReference(change.proposedApplicationRef,source.applicationRef)) return
  return {
    bindingId:source.id, expectedRevision:source.revision, reason:'network_binding_change',
    proposedRegion:change.proposedRegion, proposedApplicationRef:change.proposedApplicationRef,
  }
}
