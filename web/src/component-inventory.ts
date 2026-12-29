import { hasOnly } from './catalog-results.ts'
import { parseResultJSON, validTimestamp } from './result-fields.ts'
export type Subject = { kind:'model'|'tool'|'skill'; catalogDigest:string; expectedDigest:string; targetRef:string }
export type ComponentTarget = {
  subject:Subject; assetId:string; publisher:string; applications:string[]; trusted:boolean; status:string; lastObserved?:string
}
type Component = {
  kind:string; ref:string; family:string; severity:string; integrity?:string; findings:number; dependencies:string[]
}
export type Inventory = {
  version:string; subject:Subject; observedAt:string; observedDigest:string; coverage:string; keyRef:string; components:Component[]; signature:string
}
export type ComponentPage = {
  targets:ComponentTarget[]; selected?:string; more:boolean
  versions:{
    id:number; actorId:number; digest:string; receivedAt:string; result:Inventory; status:string
    summary:{components:number; edges:number; unpinned:number; unassessed:number; high:number; critical:number; findings:number; matched:boolean}
    comparison:{status:string; previous?:number; changedVersions:number; changes:{ref:string; family:string; change:string}[]}
  }[]
}
export const supplyStatus:Record<string,string> = {
  missing:'缺少清单', historical:'其他目录版本', expired:'已过期', untrusted:'登记或签名待核实', received:'已接收，待核对',
  mismatch:'实测摘要不符', unassessed:'风险评估不完整', attention:'存在高危风险', reviewed:'有风险评估记录',
}
export const changeLabels:Record<string,string> = {
  integrity:'完整性引用变化', assessment:'风险评估变化', added:'新增版本', removed:'移除版本', dependencies:'依赖变化',
}
export const severityLabels:Record<string,string> = {
  none:'未报告风险', unknown:'未确定', info:'提示', low:'低', medium:'中', high:'高', critical:'严重',
}
const kinds=['application','framework','library','container','platform','operating-system','device','device-driver',
  'firmware','file','machine-learning-model','data','cryptographic-asset','other']
function hash(v:unknown):v is string { return typeof v==='string' && /^[a-f0-9]{64}$/.test(v) }

export function inventoryFile(text:string, expected:Subject): Inventory|undefined {
  if (new TextEncoder().encode(text).length > 524288) return
  try {
    const data=parseResultJSON(text)
    if (!hasOnly(data,['version','subject','observedAt','observedDigest','keyRef','coverage','components','signature']) ||
        data.version !== 'scarlet-components-v1' || !validTimestamp(data.observedAt) || !data.observedAt.endsWith('Z') ||
        !hash(data.observedDigest) || !hash(data.keyRef) || typeof data.signature !== 'string' || !/^[0-9a-f]{128}$/.test(data.signature) ||
        (data.coverage !== 'inventory_only' && data.coverage !== 'reviewed') || !Array.isArray(data.components) ||
        !data.components.length || data.components.length > 512) return
    const s=data.subject
    if (!hasOnly(s,['kind','catalogDigest','expectedDigest','targetRef']) || s.kind !== expected.kind || s.targetRef !== expected.targetRef ||
        s.catalogDigest !== expected.catalogDigest || s.expectedDigest !== expected.expectedDigest) return
    let size=0, last=''
    const ids=new Set<string>()
    for (const c of data.components) {
      if (!hasOnly(c,['kind','ref','family','severity','integrity','findings','dependencies']) || !hash(c.ref) || c.ref<=last ||
          !hash(c.family) || (c.integrity !== undefined && !hash(c.integrity)) || typeof c.severity !== 'string' ||
          !Object.hasOwn(severityLabels,c.severity) || typeof c.kind !== 'string' || !kinds.includes(c.kind) ||
          !Array.isArray(c.dependencies) || typeof c.findings !== 'number' || !Number.isInteger(c.findings) || c.findings<0 || c.findings>10000) return
      if (data.coverage === 'inventory_only' ? c.severity!=='unknown' || c.findings!==0 : (c.severity==='none')!==(c.findings===0)) return
      size+=c.dependencies.length
      if (size>2048) return
      last=c.ref
      ids.add(c.ref)
    }
    for (const c of data.components) {
      let prev=''
      for (const ref of c.dependencies) {
        if (!hash(ref) || prev>=ref || ref===c.ref || !ids.has(ref)) return
        prev=ref
      }
    }
    return data as Inventory
  } catch { return }
}
