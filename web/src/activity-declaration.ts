import { activityKindLabels, type ActivityInput } from './activity.ts'

export const activityFacts = {
  purpose: {
    service: '提供业务服务', analysis: '分析与统计', operations: '内部运营',
    retrieval: '知识检索与问答', inference: '模型推理', testing: '测试与评估', security: '安全与合规',
  },
  recipient: {
    internal: '内部团队', processor: '受托处理方', partner: '业务合作方',
    hosted_model: '托管模型服务', local_model: '本地模型服务', authority: '主管机构',
  },
  region: {},
  retentionPolicy: {
    ephemeral: '仅在处理期间使用', no_retention_training: '零留存且禁止训练',
    fixed_term: '约定期限后删除', statutory: '按法定期限保留', archival: '到期归档',
  },
  transferPath: {
    contract: '合同安排', review: '数据出境安全评估', certification: '认证机制',
    adequacy: '充分性决定', rules: '约束性企业规则', exception: '已核实的例外情形',
  },
  safeguards: {
    access: '限定访问权限', pseudonym: '去标识化', masking: '脱敏处理',
    encryption: '加密保护', isolation: '环境隔离', multiple: '多项措施组合',
  },
}
export type ActivityFact = keyof typeof activityFacts
export const factKeys = Object.keys(activityFacts) as ActivityFact[]
export function isIssuedReference(value: string) {
  return /^~[A-Za-z0-9_-]{37}[AQgw]$/.test(value)
}

// Keep the server-issued value only on the same field of the same edit.
// Never synthesize a positive assessment fact to finish a registration.
export function activityDeclaration(input: ActivityInput, previous?: ActivityInput): ActivityInput | undefined {
  if (!Number.isSafeInteger(input.assetId) || input.assetId <= 0 ||
      (previous && previous.assetId !== input.assetId) || !Object.hasOwn(activityKindLabels, input.kind)) return
  const {assetId, kind, name} = input
  if (!/^activity-[a-f0-9]{32}$/.test(name) && !(isIssuedReference(name) && name === previous?.name)) return
  const result: ActivityInput = {assetId,kind,name,purpose:'',recipient:'',region:'',retentionPolicy:'',transferPath:'',safeguards:''}
  for (const key of factKeys) {
    if (!previous && ((key === 'transferPath' && kind !== 'cross_border') || (key === 'safeguards' && kind === 'internal'))) continue
    const value = input[key]
    if (typeof value !== 'string') return
    if (!value && (key === 'purpose' || (kind === 'cross_border' && (key === 'recipient' || key === 'region')))) return
    if (value && value !== 'unknown' && !Object.hasOwn(activityFacts[key], value) &&
      !(key === 'region' && /^[A-Z]{2}$/.test(value)) && !/^ref-[a-f0-9]{32}$/.test(value) &&
      !(isIssuedReference(value) && value === previous?.[key])) return
    result[key] = value
  }
  return result
}
