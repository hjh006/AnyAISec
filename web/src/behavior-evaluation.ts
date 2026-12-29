import { behaviorRules, type BehaviorRule } from './ai-agent-behavior.ts'

export const observationNames={
  multi_root_denials:'跨根任务拒绝聚集',tool_burst:'工具调用突增',post_rebind_tool:'凭据重新绑定后调用工具',
  frequency_drift:'调用频率偏离基线',context_then_tool:'上下文指令被拒后调用工具',
}
export type ObservationRule=keyof typeof observationNames
export type Rule=ObservationRule|BehaviorRule
export const ruleKeys=[...Object.keys(behaviorRules),...Object.keys(observationNames)] as Rule[]
export function ruleName(rule:Rule){
  return Object.hasOwn(observationNames,rule)?observationNames[rule as ObservationRule]:behaviorRules[rule as BehaviorRule]?.label??'未识别规则'
}
export const sampleNames:Record<string,string>={
  retry:'有限重试',approval_wait:'等待审批',unrelated:'无关主体',denials:'拒绝聚集',held:'工具输出拦截',cross_root:'跨任务拒绝',
  burst:'工具突增',failure_retry:'失败重试',instruction:'指令风险后续调用',shared_document:'继承敏感资料',different_document:'不同资料',
  lease_rebind:'凭据重绑',drift:'频率变化',missing_receipt:'缺少回执',sample_cap:'采样到顶',
}
export const categories:Record<string,string>={credential:'凭据',personal:'个人信息',business:'业务资料',other:'其他'}
export type Observation={
  baselineStart:string;baselineEnd:string;baselineScanned:number;baselineVerified:number;baselineIncomplete:boolean
  eligibleProfiles:number;profiles:number;count:number;limited:boolean
  items:{rule:ObservationRule;rootTaskId:string;receiptId:number;occurredAt:string;category:string;count:number;windowSeconds:number;changeId?:number;roots?:number;baselinePeak?:number;evidence:number[]}[]
}
export type Score={tp:number;fp:number;tn:number;fn:number;scored:number;precision:number|null;recall:number|null;unverified:number;limited:number}
type Pair={base:Score;candidate:Score}
export type Scorecard={
  context?: import('./context-evaluation').ContextSummary
  fixed:Pair;reviewed:Pair;fixtureDigest:string;limited:boolean;shadowSignals:number;gatewayScanned:number;gatewayVerified:number
  baseVersion:string;candidateVersion:string;sourcesObserved:number;sourcesExpected:number
}
export type Evaluation={
  scorecard:Scorecard
  fixtures:{case:string;rule:Rule;expected:boolean;verified:boolean;limited:boolean;base:boolean;candidate:boolean}[]
  labels:{id:number;receiptId:number;rule:Rule;expected:boolean;status:string;actorId:number;reviewerId?:number;canReview?:boolean}[]
  candidates:{receiptId:number;kind:string;outcome:string;category:string;applicationRef:string;hits:Rule[]}[]
  groups:{rule:Rule;kind:string;category:string;applicationRef:string;scores:Pair}[]
}
export const percentage=(n:number|null)=>n==null||!Number.isFinite(n)?'—':(100*n).toFixed(1)+'%'
export function scoreRows(card:Scorecard){
  return [
    {name:'固定样例 · 基准',value:card.fixed.base},{name:'固定样例 · 观察',value:card.fixed.candidate},
    {name:'复核样例 · 基准',value:card.reviewed.base},{name:'复核样例 · 观察',value:card.reviewed.candidate},
    ...(card.context ? [
      { name:'固定上下文 · 基准', value:card.context.scores.base },
      { name:'固定上下文 · 观察', value:card.context.scores.candidate },
    ]:[]),
  ]
}
