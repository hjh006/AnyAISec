export const transferStates = {
  correlated:'跨通道关联', single_channel:'单通道', incomplete:'采集不全', historical:'来源或登记已失效',
  time_conflict:'超过 30 分钟', content_conflict:'内容引用冲突', truncated:'超过核对上限',
}
export type TransferDomain = {
  id:number; keyRef:string; sources:number[]; actorId:number; createdAt:string; expiresAt:string
  revokedAt?:string; revokedBy?:number; current:boolean
}
export type TransferStep = {
  id:number; sourceId:number; channel:string; operation:string; capture:string; enforcement:string
  stage?:string; categories:string[]; at:string; current:boolean; risk:boolean
}
export interface TransferTrail {
  domainId:number; anchor:number; steps:TransferStep[]; channels:string[]; status:keyof typeof transferStates
  truncated:boolean; blocked:number; unknown:number; risk:number; reportedCompleted:number
}
export interface TransferPage { domains:TransferDomain[]; sources:number[]; trails:TransferTrail[]; truncated:boolean }
export function validTransfers(p:TransferPage,event?:number) {
  return Array.isArray(p?.domains) && Array.isArray(p.sources) && Array.isArray(p.trails) && typeof p.truncated==='boolean' &&
    p.domains.every(d=>d && typeof d.keyRef==='string' && /^td1_[a-f0-9]{64}$/.test(d.keyRef) &&
      Array.isArray(d.sources) && d.sources.length>=1 && d.sources.length<=32 && new Set(d.sources).size===d.sources.length) &&
    (!event || (p.trails.length===1 && (p.trails[0]?.truncated || p.trails[0]?.steps?.some(s=>s.id===event)))) &&
    p.trails.every(t=>t && Object.hasOwn(transferStates,t.status) && Array.isArray(t.steps) && t.steps.length>0 &&
      t.steps.length<=64 && Array.isArray(t.channels) && t.steps.every(s=>s && t.channels.includes(s.channel) && Array.isArray(s.categories)) &&
      t.risk===t.steps.filter(s=>s.risk).length && new Set(t.steps.map(s=>s.id)).size===t.steps.length &&
      t.blocked===t.steps.filter(s=>s.enforcement==='blocked').length &&
      t.reportedCompleted===t.steps.filter(s=>s.stage==='completed' && s.enforcement==='allowed').length &&
      t.unknown===t.steps.filter(s=>['failed','unknown'].includes(s.enforcement)).length &&
      (t.status!=='correlated' || !t.truncated && !t.unknown && new Set(t.steps.map(s=>s.channel)).size>1 &&
        t.steps.every(s=>s.current && s.capture==='complete') &&
        Math.max(...t.steps.map(s=>Date.parse(s.at)))-Math.min(...t.steps.map(s=>Date.parse(s.at)))<=1800000))
}
