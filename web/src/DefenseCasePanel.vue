<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import type { Workspace } from './api'
import { actionNames, count, defenseScope, labels, lanes, operationNames, origins, signals, stageLabels, stamp, type DefenseCaseView, type DefenseOverview } from './ai-defense'
import { useWorkspaceTask } from './useWorkspaceTask'
import { showToast } from './toast'
import DefenseInvestigation from './DefenseInvestigation.vue'
import { scopedTrace, type DefenseQuestion } from './defense-operations'
import DefenseDialog from './DefenseDialog.vue'

const props = defineProps<{ workspace: Workspace; overview: DefenseOverview; id: number; anchor?: number }>()
const emit = defineEmits<{ close: []; sessionExpired: []; reload: []; inspect: [number,number?]; consult:[DefenseQuestion] }>()
const { read, send, busy, error, run, conflict } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const path = '/ai-defense/cases/' + props.id
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const data = shallowRef<DefenseCaseView>()
const item = computed(() => data.value?.item)
function refer() {
  void run(async () => {
    await send('/ai-defense/work', { kind: 'defense', id: props.id })
    emit('close')
    location.hash = home + 'ai-defense/case/' + props.id + '?tab=work'
  })
}
const currentLink = computed(() => {
  const view = data.value
  if (!view?.traceAnchor) return
  const { trace, links:visible } = scopedTrace(view,false)
  const links = visible.filter(l => l.to === view.traceAnchor)
  if (!links?.length) return
  const from = trace.findIndex(v => v.id === links[0].from)
  const to = trace.findIndex(v => v.id === view.traceAnchor)
  if (from < 0 || to < 0) return
  const found = links.filter(l => l.from === links[0].from)
  return { start:from + 1, end:to + 1, target:trace[to].operation === 'tool' ? '工具入参' : '模型输入',
    classes:labels(found.map(l => l.category)), more:found.length < links.length }
})
const owner = computed(() => props.workspace.role === 'owner')
const editor = computed(() => owner.value || props.workspace.role === 'operator')
const choice = ref<'hold'|'release'|'close'|''>('')
const minutes = ref(15)
const outcome = ref<'mitigated'|'benign'>('mitigated')
const actions = computed(() => item.value?.origin === 'gateway' && item.value.credentialId && owner.value)
const canHold = computed(() => !!actions.value && props.overview.credentials.some(v => v.id === item.value?.credentialId))
const contextLink = computed(() => {
  const c = item.value
  if (!c) return
  if (c.origin.startsWith('observer')) return ['查看采集状态', 'ai-defense?tab=collection']
  if (c.origin === 'discovery') return ['检查采集任务', 'discovery']
  if (c.origin === 'inventory') return ['核对端侧变更', 'ai-security/inventory?tab=endpoints']
  if (c.origin === 'endpoint') return ['调查来源事件', 'operations?tab=events&sourceId=' + c.sourceId]
  if (c.signal === 'approval') return ['查看审批', 'ai-security?tab=approvals']
  if (c.signal === 'acl' || c.operation === 'rag') return ['检查资料授权', 'ai-security?section=documents']
  if (c.operation === 'tool') return ['检查工具权限', 'ai-security?section=tools']
  return ['查看防护策略', 'ai-security?section=policy']
})
function detail(anchor = 0) {
  return read<DefenseCaseView>(path + (anchor ? '?anchor=' + anchor : ''))
}
function refresh(anchor = data.value?.traceAnchor) {
  choice.value = ''
  return run(async () => { data.value = await detail(anchor) })
}
function act(action: 'acknowledge'|'hold'|'release'|'mitigated'|'benign') {
  const c = item.value
  if (!c || busy.value || conflict.value) return
  const body = { revision: c.revision, action,
    ...(action === 'hold' ? { credentialId: c.credentialId, minutes: minutes.value } : {}),
    ...(action === 'release' ? { credentialId: c.credentialId, holdId: c.hold?.id } : {}) }
  run(async () => {
    await send<void>(path + '/actions', body)
    emit('reload')
    showToast({title: action === 'hold' ? '网关临时隔离已生效' : actionNames[action], tone: 'success'})
    choice.value = ''
    const refId = data.value?.traceAnchor
    data.value = undefined
    data.value = await detail(refId)
  })
}
async function copyLink() {
  try {
    await navigator.clipboard.writeText(location.origin + location.pathname + home + 'ai-defense/' + props.id + (data.value?.traceAnchor ? '/' + data.value.traceAnchor : ''))
    showToast('已复制调查链接')
  } catch { error.value = '无法复制链接，请检查剪贴板权限。' }
}
onMounted(() => refresh(props.anchor))
</script>

<template>
  <DefenseDialog :title="item ? signals[item.signal] || item.signal : '预警调查'" :hint="'预警 #' + id" side :busy="busy && !!choice" @close="emit('close')">
    <div v-if="!data && busy" class="ad-empty">正在核对事件回执…</div>
    <div v-if="!data && error" class="ad-banner" role="alert">{{ error }}<button class="ad-link" @click="refresh(0)">查看最新证据</button></div>
    <template v-if="data && item">
      <div class="ad-flow">
        <span class="ad-priority" :data-p="item.priority">P{{ item.priority }}</span>
        <span>{{ lanes[item.lane] }}</span><span class="ad-dot">{{ stageLabels[item.state] }}</span>
        <button v-if="workspace.role !== 'viewer'" class="ad-link ad-push" @click="emit('consult',{intent:'plan',caseId:id})">整改与复测</button>
        <button class="ad-link" @click="copyLink">复制链接</button>
      </div>
      <dl class="ad-facts">
        <div><dt>来源</dt><dd>{{ origins[item.origin] }} · {{ defenseScope(item,overview.observers) }}</dd></div>
        <div><dt>环节</dt><dd>{{ operationNames[item.operation] || item.operation }}</dd></div>
        <div><dt>首次命中</dt><dd>{{ stamp(item.firstSeen) }}</dd></div>
        <div><dt>最近命中</dt><dd>{{ stamp(item.lastSeen) }}</dd></div>
        <div><dt>累计命中</dt><dd>{{ count(item.hits) }} 次</dd></div>
        <div><dt>{{ item.origin === 'gateway' ? '网关阻断' : '来源报告拒绝' }}</dt><dd>{{ count(item.origin === 'gateway' ? item.denied : item.reportedDenied) }} 次</dd></div>
      </dl>
      <div v-if="item.hold" class="ad-banner">
        <span>凭据 #{{ item.credentialId }} 正在隔离，预计 {{ stamp(item.hold.until) }} 解除。</span>
        <button v-if="id !== item.hold.caseId" class="ad-link" @click="emit('inspect',item.hold.caseId)">查看隔离预警</button>
      </div>
      <div class="ad-note">
        <p v-if="item.origin === 'verification'">验证结果需要人工核实。关联事项不执行网关操作，关闭需要另一名成员复核。</p>
        <p v-else-if="item.origin === 'operations'">请核对关联来源和处置依据，再由独立复核人确认。</p>
        <p v-else-if="item.origin === 'observer_health'">核对监听进程、网络和来源授权。采集状态恢复后，系统自动更新此预警。</p>
        <p v-else-if="item.origin === 'discovery'">检查采集节点和读取权限，下一次实际采集成功后系统会记录恢复。</p>
        <p v-else-if="item.signal === 'injection_then_tool'">同一调用链在注入信号后 10 分钟内出现工具调用。请核对工具权限和审批记录，确认调用是否符合原意。</p>
        <template v-else-if="currentLink">
          <strong class="ad-match-title">本地原值比对 · {{ currentLink.classes }}相同</strong>
          <div class="ad-match-path">
            <span>第 {{ currentLink.start }} 步 · 检索结果</span>
            <span aria-hidden="true">→</span>
            <span>第 {{ currentLink.end }} 步 · {{ currentLink.target }}</span>
          </div>
          <p>{{ currentLink.more ? '其他匹配见下方链路。' : '' }}请核对接收方和授权范围。原值相同无法证明数据已外泄。</p>
        </template>
        <p v-else-if="['retrieval_value_tool','retrieval_value_model'].includes(item.signal)">来源曾报告原值相同。当前可见链路缺少完整的两端记录，请在客户侧核对。</p>
        <p v-else-if="item.origin === 'observer_chain'">同一调用链的检索和后续调用在 10 分钟内命中了相同数据类别。请在客户侧核对授权和实际内容，类别相同无法证明原文相同。</p>
        <p v-else-if="item.signal === 'injection' && item.operation === 'knowledge_scan'">知识库样本含可疑指令。请核对文档来源和入库审批，必要时暂停该文档的检索授权。</p>
        <p v-else-if="item.operation === 'knowledge_scan'">本次只读抽检在知识库中发现敏感内容。请在客户侧核对文档可见范围及检索权限，抽检无法证明发生了对外传输。</p>
        <p v-else-if="item.origin !== 'gateway'">此记录来自独立来源。先核对来源证据和实际影响，外部报告无法直接触发凭据隔离。</p>
        <p v-else-if="!item.credentialId">本次没有可核验的网关凭据，无法隔离。请检查执行节点版本和授权记录。</p>
        <p v-else>已核验网关凭据。阻断只针对已记录的调用，隔离会限制该凭据的其他调用。</p>
        <a v-if="contextLink" :href="home + contextLink[1]" class="ad-link">{{ contextLink[0] }} ↗</a>
      </div>
      <DefenseInvestigation :view="data" @inspect="(caseId,refId) => emit('inspect',caseId,refId)" />
      <section class="ad-section">
        <div class="ad-between"><h3>命中证据</h3><small>近 7 天 · 最多 30 条</small></div>
        <div class="ad-evidence">
          <div v-for="ev in data.evidence" :key="ev.id" class="ad-between">
            <div>
              <strong>{{ stageLabels[ev.outcome] || ev.outcome }} {{ labels(ev.categories) }}</strong>
              <small>{{ stamp(ev.observedAt) }}<span v-if="ev.refId"> · 回执 #{{ ev.refId }}</span><span v-if="ev.policyRevision"> · 响应策略 v{{ ev.policyRevision }}</span></small>
            </div>
            <button v-if="ev.refId && ['gateway','runtime','observer','observer_chain','observer_context'].includes(item.origin)" :disabled="busy || ev.refId === data.traceAnchor" class="ad-link" @click="refresh(ev.refId)">{{ ev.refId === data.traceAnchor ? '当前事件' : item.origin.startsWith('observer') ? '查看链路' : '查看回执' }}</button>
          </div>
          <p v-if="!data.evidence.length">当前留存期内没有明细。</p>
        </div>
      </section>
      <section v-if="data.actions.length" class="ad-section">
        <div class="ad-between"><h3>处置时间线</h3><small>整条预警 · 含其他命中的处置</small></div>
        <ol class="ad-timeline">
          <li v-for="event in data.actions" :key="event.id">
            <div class="ad-between"><strong>{{ actionNames[event.action] }}</strong><time>{{ stamp(event.occurredAt) }}</time></div>
            <small>{{ event.actorId ? '成员 #' + event.actorId : '系统' }}<span v-if="event.policyRevision"> · 策略 v{{ event.policyRevision }}</span></small>
          </li>
        </ol>
      </section>
    </template>
    <template v-if="item" #footer>
      <div v-if="error" class="ad-banner" role="alert">{{ error }}<button class="ad-link" @click="refresh()">重新核对</button></div>
      <a v-if="item.workId" class="ad-link" :href="home + 'ai-defense/case/' + id + '?tab=work'" @click="emit('close')">值班事项 #{{ item.workId }} ↗</a>
      <div v-if="choice === 'hold'" class="ad-confirm">
        <p>隔离凭据 #{{ item.credentialId }} 将拒绝新的网关请求。所有共用此凭据的客户端都会受到影响，可提前解除。</p>
        <button class="ad-link" :disabled="busy" @click="emit('consult',{intent:'impact',credentialId:item.credentialId})">先评估影响范围</button>
        <label>隔离时长 <select v-model.number="minutes"><option v-for="m in [5,15,30,60,120]" :key="m" :value="m">{{ m }} 分钟</option></select></label>
      </div>
      <p v-else-if="choice === 'release'">解除凭据 #{{ item.credentialId }} 的临时隔离。原有授权、撤权和到期限制继续有效，预警保留。</p>
      <label v-else-if="choice === 'close'" class="ad-confirm">结案原因
        <select v-model="outcome"><option value="mitigated">已核实并完成处理</option><option value="benign">确认为误报</option></select>
      </label>
      <div v-if="!conflict && choice" class="ad-actions">
        <button class="ad-button" :disabled="busy" @click="choice = ''">取消</button>
        <button class="ad-button" :class="choice === 'hold' ? 'ad-danger' : 'ad-primary'" :disabled="busy" @click="act(choice === 'close' ? outcome : choice)">
          {{ choice === 'hold' ? '确认隔离' : choice === 'release' ? '确认解除' : '确认结案' }}
        </button>
      </div>
      <div v-else-if="!conflict && editor && item.state !== 'resolved'" class="ad-actions">
        <button v-if="actions && item.hold?.caseId === id" class="ad-button" :disabled="busy" @click="choice='release'">提前解除</button>
        <button v-else-if="canHold && !item.hold" class="ad-button ad-destructive" :disabled="busy" @click="choice='hold'">临时隔离</button>
        <button v-if="!item.workId && item.lane !== 'coverage'" class="ad-button" :disabled="busy" @click="refer">转入值班</button>
        <button v-if="!item.workId && !item.hold && item.origin !== 'observer_health'" class="ad-button" :disabled="busy" @click="choice='close'">结案</button>
        <button v-if="!item.workId && item.state === 'open'" class="ad-button ad-primary" :disabled="busy" @click="act('acknowledge')">开始处理</button>
        <span v-if="item.state !== 'open' && item.origin === 'observer_health'">等待来源恢复</span>
      </div>
      <button v-else-if="!conflict" class="ad-button" @click="emit('close')">关闭</button>
    </template>
  </DefenseDialog>
</template>
