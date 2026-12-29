import { parseResultJSON } from './result-fields.ts'
import { hasOnly } from './catalog-results.ts'

export interface Projection {
  algorithm:string;familyRef:string;versionRef:string;modelDigest:string;evaluationDigest:string;trainCount:number;confusion:number[][]
}
export type Metric = {category:string;tp:number;fp:number;fn:number;abstained:number}
export type ModelRelease = {
  id:number;publicationId:number;projection:Projection;own:boolean;creator:number;status:string;revision:number;createdAt:string
  metrics:Metric[];reviews:{decision:string;reviewer:number;at:string}[]
}
export type Rollout = {
  id:number;releaseId:number;targetId:number;generation:number;targetRevision:number;nodeRef:string;action:string;deliveryId:number
  latest:boolean;authorized:boolean;confirmed:boolean;status:string;lastOutcome?:string;lastCheckAt?:string;receivedAt?:string;receiptDigest?:string
}
export type Registry = {releases:ModelRelease[];rollouts:Rollout[];truncated:boolean;rolloutsTruncated:boolean}
export const modelStatus:Record<string,string>={pending:'待独立复核',approved:'已批准',rejected:'已退回',revoked:'已撤销',adopted:'采用成功',requested:'等待节点',failed:'采用失败',unknown:'结果未知'}
export function isModelRef(v:unknown):v is string {return typeof v==='string' && /^[a-f0-9]{64}$/.test(v)}
export function projectionFile(text:string):Projection|undefined {
  if(new TextEncoder().encode(text).length>4096)return
  try {
    const obj=parseResultJSON(text)
    if(!hasOnly(obj,['algorithm','familyRef','versionRef','modelDigest','evaluationDigest','trainCount','confusion'])||
      obj.algorithm!=='multinomial-naive-bayes-v1'||!isModelRef(obj.modelDigest)||!isModelRef(obj.evaluationDigest)||
      !isModelRef(obj.familyRef)||!isModelRef(obj.versionRef)||typeof obj.trainCount!=='number'||!Number.isSafeInteger(obj.trainCount)||
      obj.trainCount<6||obj.trainCount>498||!Array.isArray(obj.confusion)||obj.confusion.length!==3)return
    let total=0
    for(const row of obj.confusion) {
      if(!Array.isArray(row)||row.length!==4||row.some(v=>!Number.isSafeInteger(v)||v<0||v>500))return
      total+=row.reduce((a:number,b:number)=>a+b,0)
    }
    if(total<2 || total+obj.trainCount>500)return
    return {algorithm:obj.algorithm,familyRef:obj.familyRef,versionRef:obj.versionRef,modelDigest:obj.modelDigest,
      evaluationDigest:obj.evaluationDigest,trainCount:obj.trainCount,confusion:obj.confusion}
  } catch {return}
}
export function sameEvaluation(a:Projection,b:Projection) {
  return a.familyRef===b.familyRef && a.evaluationDigest===b.evaluationDigest &&
    a.confusion.every((row,i)=>row.reduce((n,k)=>n+k,0)===b.confusion[i]?.reduce((n,k)=>n+k,0))
}
