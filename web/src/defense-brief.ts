import { count, origins, signals, stageLabels, stamp, type DefenseCase } from './ai-defense.ts'
import { ratio, type DefenseQuestion, type DefenseBrief, type Intent } from './defense-operations.ts'

export const examples:Record<Intent,string> = {
  overview:'有哪些预警要优先处理？',
  sensitive:'近 24 小时哪些应用接触了敏感数据？',
  permissions:'哪些 Agent 的工具权限需要复核？',
  knowledge:'知识库有哪些风险？',
  benign:'近 7 天哪些预警被标为误报？',
  quality:'采集是否有丢失或重复？',
  impact:'隔离凭据会影响哪些应用和任务？',
  plan:'生成整改和复测计划',
}
export const metricNames:Record<string,string> = {
  activeCases:'未结预警',criticalCases:'未结 P1',activeHolds:'隔离中',unverifiedHolds:'未见隔离拒绝回执',
  applications:'应用',attempted:'执行回执',classified:'含敏感类别',confidential:'含机密类别',flaggedApplications:'涉及应用',
  observerSignals:'独立观测信号',versionConflicts:'版本差异',modelConflicts:'模型声明差异',toolConflicts:'工具声明差异',unmatchedExecutions:'未归集回执',unmatchedSensitive:'未归集敏感回执',highImpactTools:'高影响工具关联',
  scans:'知识库抽检信号',storageSignals:'敏感存储信号',documents:'应用与资料关联',documentGaps:'授权缺口',
  reviewedCases:'人工结案',benign:'误报',signalTypes:'误报类型',credentials:'凭据',reservations:'调用预留',activeTasks:'活跃任务',
  batches:'接收批次',failed:'失败批次',accepted:'新增',checked:'内容采样',duplicates:'重复',limited:'采样受限',unhealthy:'异常来源',
  priority:'优先级',hits:'累计命中',verifiedDenials:'网关阻断',reportedDenials:'报告拒绝',
}
export function questionText(q:DefenseQuestion) {
  if (q.caseId) return '为预警 #' + q.caseId + ' 生成整改与复测计划'
  if (q.credentialId) return '隔离凭据 #' + q.credentialId + ' 会影响什么？'
  return examples[q.intent]
}

// Parsing stays in the browser. A question can only select a published
// read-only query and an optional numeric identifier in the active workspace.
export function interpret(question:string,context?:DefenseQuestion):DefenseQuestion|string {
  const text = question.normalize('NFKC').toLowerCase().replace(/\s+/g,'')
  if (/^(?:请|请你|帮我)?(?:隔离|解除隔离|阻断|结案|修改)(?:凭据|凭证|预警|告警|事件|策略)?(?:编号)?#?\d*[。!！]?$/.test(text) ||
      /(?:直接|马上|现在|帮我|立即|执行|请你|自动)(?:执行|帮我|将|把)?(?:删除|隔离|封禁|阻断|放行|重置|修改|解除|关停|撤销|结案|关闭|禁用|启用)/.test(text) ||
      /^(?:删除|放行|撤销|封禁|重置|关停|关闭|启用|禁用)/.test(text) || /(?:导出|显示|提供|获取).{0,6}(?:密钥|原文|明文|密码)/.test(text)) {
    return '助手只读，无法执行处置或读取密钥。可以先评估隔离影响，核实后在预警中操作。'
  }
  let intent:Intent
  if (/整改|复测|修复|处置建议|怎么处理|如何处理|下一步|解决方案|处置计划/.test(text)) intent='plan'
  else if (/误报|误判|falsepositive|噪声/.test(text)) intent='benign'
  else if (/隔离|影响范围|影响面|凭据|凭证|credential|哪些任务/.test(text)) intent='impact'
  else if (/知识库|知识资料|文档|向量库|rag|acl|检索权限/.test(text)) intent='knowledge'
  else if (/工具|权限|越权|过权|高影响|mcp|授权过大/.test(text)) intent='permissions'
  else if (/敏感|机密|confidential|泄露|泄漏|分级|分类数据|隐私|个人信息|外传/.test(text)) intent='sensitive'
  else if (/采集|采样|接收|遗漏|丢失|质量|重复|心跳|覆盖率|丢包/.test(text)) intent='quality'
  else if (/告警|预警|风险|待办|阻断|概览|优先|态势|值班|安全状况|现在怎么样|概况|待处理/.test(text)) intent='overview'
  else return '我没有找到对应的只读查询。可以问应用接触了哪些敏感数据、采集质量、工具权限、知识库、误报、隔离影响或整改复测。'
  const normalized = text.replace(/(?:最近|过去|近)一周/g,'7天').replace(/(?:最近|过去|近)一天/g,'24小时')
  const periods = normalized.match(/\d+(?:小时|天|日|周|月|分钟|h|d)/g) || []
  const validPeriod = (v:string) => intent==='benign' ? /^(7天|7日|7d|1周)$/.test(v)
    : ['quality','sensitive','knowledge','impact'].includes(intent) && /^(24小时|24h|1天|1日|1d)$/.test(v)
  if (/昨天|昨日|今天|今日|上周|本周|上月|本月|最近一月|过去一个月|前天/.test(normalized) || periods.some(v=>!validPeriod(v))) {
    return '这个时段暂不支持。执行回执、采集和抽检按近 24 小时统计，误报按近 7 天统计。可在采集质量中另选时段。'
  }
  const subject = normalized.replace(/\d+(?:小时|天|日|周|月|分钟|h|d)/g,'')
  const caseID = subject.match(/(?:预警|告警|事件)(?:编号)?#?(\d+)/)?.[1]
  const credential = subject.match(/(?:凭据|凭证|credential)(?:编号)?#?(\d+)/)?.[1]
  if ((caseID || credential) && (subject.match(/\d+/g)?.length !== 1 || /[-.]\d|#(?!\d)/.test(subject)) ||
      caseID && intent!=='plan' || credential && intent!=='impact') return '可指定预警编号生成整改计划，或指定凭据编号评估隔离影响。请一次查询一个对象。'
  if (caseID || credential) {
    const id = Number(caseID || credential)
    if (!Number.isSafeInteger(id) || id<1) return '请使用有效的正整数编号。'
    return caseID ? {intent,caseId:id} : {intent,credentialId:id}
  }
  if (/#|(?:凭据|凭证|预警|事件|告警)(?:编号)?[-+]\d/.test(text)) return '请标明编号类型，例如“预警 #12 如何整改”或“隔离凭据 #5 有什么影响”。'
  if (intent==='plan' && context?.caseId && !/全部|整体|所有/.test(text)) return {intent,caseId:context.caseId}
  if (intent==='impact' && context?.credentialId && !/全部|整体|所有/.test(text)) return {intent,credentialId:context.credentialId}
  return {intent}
}

export interface Finding {
  title:string
  detail:string
  application?:string
  caseId?:number
  credentialId?:number
}
export interface BriefAnswer {
  summary:string
  scope:string
  rows:Finding[]
  steps:string[]
  link?:[string,string]
}
const gaps:Record<string,string> = {missing:'资料未在发布目录中找到',disabled:'引用了停用资料',lease:'授权期限缺失或已过期',unpinned:'需要固定内容版本',empty_acl:'未指定可访问主体',no_principal:'未找到双向授权且有效的主体',no_purpose:'缺少允许用途'}
function planFor(c:DefenseCase) {
  if (c.lane==='coverage') return [
    '核对来源授权、最后心跳和最近成功采集时间，先恢复中断的采集链路。',
    '在客户侧发送不含业务数据的测试事件，核对来源、接收计数与首次恢复时间。心跳正常后仍需验证业务事件。',
  ]
  if (c.operation==='knowledge_scan' || c.signal==='acl') return [
    '核对文档版本、来源与实际可见主体，检查授权是否过期。可疑内容由知识库负责人复核。',
    '用允许和禁止的测试身份各检索一次，核对返回范围、拒绝回执和文档版本。',
  ]
  if (c.operation==='tool' || /tool|approval/.test(c.signal)) return [
    '逐项核对应用、主体与工具允许的动作和目标。将高影响操作纳入人工审批，移除多余授权。',
    '在演练环境分别验证允许操作与范围外操作，核对审批结果及工具端执行日志。',
  ]
  if (c.lane==='data') return [
    '定位敏感类别首次出现的环节，核对资料授权、外发范围和脱敏策略。只在客户侧复核原文。',
    '用合成样本和无敏感信息的对照样本复测，分别核对命中类别、脱敏复检和实际输出。',
  ]
  return [
    '核对触发规则、接入主体和输入输出边界，确认受影响范围后再调整最小必要权限。',
    '在隔离的演练环境复现触发条件，并用正常请求验证可用性。保留两组回执及对应策略版本。',
  ]
}
export function answer(b:DefenseBrief,question = ''):BriefAnswer {
  const n = (key:string) => count(b.counts[key] || 0)
  const c = b.counts
  switch (b.intent) {
    case 'sensitive': {
      const onlyConfidential = /机密|confidential/i.test(question) && !/敏感/.test(question)
      const apps = (b.apps||[]).filter(a=>!onlyConfidential || a.confidential>0)
        .sort((a,b)=>b.confidential-a.confidential || b.sensitive-a.sensitive)
      return {
        summary:!c.attempted ? '近 24 小时缺少能归入当前应用的执行回执，暂时无法判断敏感数据接触情况。' : onlyConfidential
          ? `近 24 小时，${count(apps.length)} 个应用的 ${n('confidential')} 条执行回执含机密类别。`
          : `近 24 小时，${n('flaggedApplications')} 个应用的 ${n('classified')} 条执行回执含敏感类别，其中 ${n('confidential')} 条含机密类别。`,
        scope:`${c.attempted ? `当前应用版本关联 ${n('attempted')} 条执行回执。` : ''}${c.unmatchedExecutions ? `另有 ${n('unmatchedExecutions')} 条无法匹配当前应用或版本，其中 ${n('unmatchedSensitive')} 条含敏感类别。` : ''}含分类标签的独立观测 ${n('observerSignals')} 条，未合并计数。命中不代表数据已外泄。`,
        rows:apps.map(a=>({title:a.name,application:a.id,detail:`${a.sensitive} / ${a.executions} 条含敏感类别，机密 ${a.confidential} 条 · 最近执行 ${stamp(a.lastAt)}`})),
        steps:[c.attempted?(apps.length?'按应用核对调用目的、目标和实际授权，优先复查含机密类别的回执。':'检查内容采样覆盖和未归集回执，确认是否存在观察盲区。'):'先核对网关与应用回执是否接入。当前证据不足以排除敏感数据接触。'],
        link:['应用归集','ai-defense?tab=landscape'],
      }
    }
    case 'permissions':return {
      summary:!c.applications ? '当前没有可核对授权的应用。' : !c.flaggedApplications ? `已检查 ${n('applications')} 个应用，暂未发现声明差异或高影响工具关联。` : `${n('applications')} 个应用中，${n('flaggedApplications')} 个需要复核。发现 ${n('highImpactTools')} 组高影响工具关联，${n('toolConflicts')} 处工具和 ${n('modelConflicts')} 处模型声明差异。`,
      scope:'按当前发布目录和网关配置核对。声明范围与实际可执行权限可能不同，高影响工具不等于已越权。',
      rows:(b.apps||[]).map(a=>({title:a.name,application:a.id,detail:[a.drift?'版本不一致':'',a.modelMismatch.length?'模型声明不一致 · '+a.modelMismatch.join('、'):'',a.mismatch.length?'工具声明不一致 · '+a.mismatch.join('、'):'',a.impact.length?'高影响 · '+a.impact.join('、'):''].filter(Boolean).join('。')})),
      steps:['在 Agent 授权里逐个选择调用主体，确认有效期、工具目标、动作及高影响审批。'],
      link:['Agent 资产与授权','ai-security/inventory?section=agents'],
    }
    case 'knowledge':return {
      summary:`${c.documents ? `核对了 ${n('documents')} 组应用与资料的引用关系，${n('documentGaps')} 组存在授权或版本缺口。` : '当前没有启用中的应用引用知识资料。'}${c.scans ? `近 24 小时抽检发现 ${n('storageSignals')} 条敏感存储信号。` : '近 24 小时没有抽检记录。'}`,
      scope:`按已发布的应用与资料逐项核对。${c.scans ? `另有 ${n('scans')} 条独立抽检观测。` : ''}配置缺口不能证明发生了未授权读取。`,
      rows:(b.documents||[]).map(d=>({title:(d.base || '未标记知识库')+' · '+d.id,application:d.application,detail:'应用 '+d.application+' · '+gaps[d.reason]})),
      steps:[c.scans?'在来源侧核对样本文档的访问范围，并使用两类测试身份验证检索结果。':'本时段未见抽检证据。先在采集接入中配置知识库只读抽检。'],
      link:['资料与 ACL','ai-security?section=documents'],
    }
    case 'benign':return {
      summary:!c.reviewedCases ? '近 7 天没有人工结案记录，暂时无法计算误报比例。' : `近 7 天人工结案 ${n('reviewedCases')} 条，其中 ${n('benign')} 条标为误报。`,
      scope:'每条预警仅取时段内最后一次人工结论。下方按信号列出误报数与人工结案数，未结案记录不参与计算。',
      rows:(b.decisions||[]).map(d=>({title:signals[d.signal]||d.signal,caseId:d.caseId,detail:`${d.benign} / ${d.reviewed} · ${ratio(d.benign,d.reviewed)} · 示例 #${d.caseId}`})),
      steps:['优先复核重复出现的误报，保留已核实风险作为对照，调低灵敏度前先在演练环境回放。'],
      link:['响应记录','ai-defense?tab=history'],
    }
    case 'impact':return {
      summary:`涉及 ${n('credentials')} 个有效凭据，关联 ${n('activeTasks')} 个活跃任务。近 24 小时有 ${n('reservations')} 次网关预留。`,
      scope:'隔离会拒绝共享该凭据的新请求。在途任务可能继续执行。预留次数不等同于已执行请求数，无法据此计算受影响人数。',
      rows:(b.impacts||[]).map(i=>({title:`凭据 #${i.id} · ${i.application}${i.held?' · 隔离中':''}`,credentialId:i.id,detail:`${i.tasks} 个活跃任务 · ${i.reservations} 次预留 · ${i.cases} 条未结预警`})),
      steps:['先与应用负责人确认共用客户端和任务，评估可接受的中断时长。必要时在对应预警中进行限时隔离。','解除后核对新发起的成功执行回执。单独检查已撤权或过期的凭据。'],
      link:['处置验证','ai-defense?tab=history'],
    }
    case 'quality':return {
      summary:`近 24 小时收到 ${n('batches')} 批观测，其中 ${n('failed')} 批失败。新增 ${n('accepted')} 条，重复 ${n('duplicates')} 条。`,
      scope:`${c.unhealthy ? `当前 ${n('unhealthy')} 个来源异常。` : ''}${c.accepted ? `内容采样覆盖 ${ratio(c.checked,c.accepted)}，其中 ${n('limited')} 条采样受限。` : '暂无新增事件，无法计算采样覆盖。'}只统计已到达的批次，无法判断发送前的丢失情况。`,
      rows:[],steps:['对照发送端队列和确认编号排查漏传。批次失败时先在采集质量中查看拒收原因。'],
      link:['采集质量','ai-defense?tab=quality'],
    }
    default: {
      const list = b.cases || []
      const target = list[0]
      const one = c.priority !== undefined
      const steps = target ? planFor(target) : ['先验证采集来源确实在上报。用合成样本做一次允许与拒绝对照，保留回执。']
      if (target?.hold) steps.push('该凭据正在隔离。检查实际请求拒绝记录，解除后以新的成功调用验证恢复。')
      const holds = c.activeHolds ? `${n('activeHolds')} 个凭据正在隔离。${c.unverifiedHolds ? `其中 ${n('unverifiedHolds')} 个尚未见实际拒绝回执。` : '均已收到实际拒绝回执。'}` : '当前没有凭据被隔离。'
      const pending = c.activeCases ? `有 ${n('activeCases')} 条未结预警，${n('criticalCases')} 条为 P1。` : '当前没有未结预警。'
      return {
        summary:one && target ? `预警 #${target.id} 累计命中 ${n('hits')} 次。${target.origin==='gateway' ? `已验证网关阻断 ${n('verifiedDenials')} 次。` : `来源报告拒绝 ${n('reportedDenials')} 次。`}` : pending + holds,
        scope:one?'所选预警的累计证据。整改与复测需人工确认。':target ? `按优先级列出近 90 天有变化的未结预警，最多 8 条。以下建议针对预警 #${target.id}。` : '统计近 90 天有变化的预警。请结合采集覆盖情况判断风险。',
        rows:list.map(a=>({title:`P${a.priority} · ${signals[a.signal]||a.signal}`,detail:`#${a.id} · ${origins[a.origin]} · ${stageLabels[a.state]} · ${stamp(a.lastSeen)}`,caseId:a.id,credentialId:a.credentialId||undefined})),
        steps,link:['风险预警','ai-defense'],
      }
    }
  }
}
