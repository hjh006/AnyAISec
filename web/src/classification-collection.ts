export interface ClassificationCollection {
  kind: 'discovery' | 'inventory' | 'managed'
  sourceId?: number
  revision?: number
  jobId?: number
  state: string
  latestRun?: number
  latestStatus?: string
  latestMode?: string
}
export function canRecollect(role:string, binding?:ClassificationCollection) {
  return role === 'owner' && binding?.kind === 'discovery' && binding.state === 'ready' &&
    Number.isSafeInteger(binding.sourceId) && (binding.sourceId ?? 0) > 0 &&
    Number.isSafeInteger(binding.revision) && (binding.revision ?? 0) > 0
}
export function collectionInfo(c: ClassificationCollection) {
  const states:Record<string,string> = {
    revoked:'采集授权已撤销，请先核对来源。', paused:'任务已暂停。', running:'正在采集。', queued:'已排队，等待客户节点领取。',
    owner_lost:'原授权人已失去权限，请由当前负责人核对来源。', revision_changed:'节点配置已变化，请核对采集范围和授权后再发起采集。',
    ready:'由当前绑定的客户节点采集，结果保留在新的运行记录中。', managed:'旧版托管任务由自动采集页面管理。',
    migration_required:'当前服务未启用托管采集。请核对历史任务并迁移至客户节点，需要分类证据时请接入数据发现来源。',
    inventory_only:'已迁移至清单采集。清单上报不会重新验证字段权限和内容分类，需要新证据时请接入数据发现来源。',
  }
  return states[c.state] ?? '请核对当前来源与采集权限。'
}

export function collectionProgress(previous:ClassificationCollection, next?:ClassificationCollection) {
  if (!next || next.kind !== 'discovery' || next.sourceId !== previous.sourceId || next.revision !== previous.revision) return 'changed'
  if (next.state === 'queued' || next.state === 'running') return 'pending'
  if (next.state !== 'ready') return 'changed'
  if (!next.latestRun || next.latestRun === previous.latestRun) return 'pending'
  if (next.latestMode !== 'collect' || next.latestStatus !== 'success') return 'unconfirmed'
  return 'collected'
}
