<script setup lang="ts">
import TransferReview from './TransferReview.vue'
import { computed, onMounted, ref, shallowRef, watch } from 'vue'
import { workspacePath, type Workspace } from './api'
import { signals, stamp } from './ai-defense'
import { useWorkspaceTask } from './useWorkspaceTask'
import { showToast } from './toast'
import { workActions, workKinds, workStates, resolutions, validResolutions, independentReceipt, isDigest, localEvidenceDigest,
  type Resolution, type WorkQueue, type WorkDetail } from './security-work'

const props = defineProps<{ workspace: Workspace; context: string; scopeId: number; asOf: string }>()
const emit = defineEmits<{ reload: []; inspect: [id:number]; sessionExpired: [] }>()
const { read, send, run, error, busy, conflict } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const path = '/ai-defense/work'
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const api = workspacePath(props.workspace.slug)
const owner = props.workspace.role === 'owner'
const editor = owner || props.workspace.role === 'operator'
const scope = props.scopeId && ['case','run'].includes(props.context) ? props.context : ''
const kind = ref('')
const state = ref(scope ? '' : 'active')
const priority = ref('')
const mine = ref(false)
const page = ref(1)
const pageSize = 12
const queue = shallowRef<WorkQueue>()
const detail = shallowRef<WorkDetail>()
const item = computed(() => detail.value?.item)
const assignTo = ref(0)
const resolution = ref<Resolution | ''>('')
const digest = ref('')
const fileError = ref('')
const hashing = ref(false)
const confirm = ref(false)
const locked = computed(() => busy.value || hashing.value)
const choices = computed(() => item.value ? validResolutions(item.value) : [])
const canSubmit = computed(() => editor && item.value?.state === 'assigned' && item.value.ownerId === queue.value?.actorId)
const canAssign = computed(() => owner && item.value && item.value.state !== 'closed' &&
  (item.value.state !== 'submitted' || !queue.value?.assignees.some(a => a.id === item.value?.submittedBy)))
function member(id?: number) {
  if (!id) return '未分派'
  if (id === queue.value?.actorId) return '我'
  return queue.value?.assignees.find(m => m.id === id)?.name ?? '成员 #' + id
}
function reset() {
  detail.value = undefined
  assignTo.value = 0
  resolution.value = ''
  digest.value = ''
  confirm.value = false
  fileError.value = ''
}
async function select(id:number) {
  reset()
  detail.value = await read<WorkDetail>(path + '/' + id)
}
async function query(): Promise<WorkQueue> {
  const params = new URLSearchParams({ page: String(page.value), limit: String(pageSize) })
  if (state.value) params.set('state', state.value)
  if (kind.value) params.set('kind', kind.value)
  if (priority.value) params.set('priority', priority.value)
  if (mine.value) params.set('mine', 'true')
  if (scope) params.set(scope + 'Id', String(props.scopeId))
  queue.value = await read<WorkQueue>(path + '?' + params)
  if (page.value > 1 && queue.value.items.length === 0) {
    page.value = Math.max(1, Math.ceil(queue.value.total / pageSize))
    return query()
  }
  return queue.value
}
function load(to = 1) {
  if (locked.value) return
  void run(async () => {
    reset()
    page.value = to
    queue.value = undefined
    const result = await query()
    if (result.items[0]) await select(result.items[0].id)
  })
}
function act(action: 'assign'|'claim'|'submit'|'approve'|'return') {
  const current = item.value
  if (!current || locked.value || conflict.value) return
  if (action === 'approve' && !confirm.value) { confirm.value = true; return }
  const data = action === 'submit' ? { resolution: resolution.value, evidenceDigest: digest.value }
    : action === 'assign' ? { assignTo: assignTo.value } : {}
  void run(async () => {
    await send(path + '/' + current.id + '/actions', { action, revision: current.revision, ...data })
    showToast('事项 #' + current.id + ' · ' + workActions[action] + '已记录')
    reset()
    emit('reload')
    await query()
    await select(current.id)
  })
}
async function chooseFile(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file || locked.value) return
  input.value = ''
  fileError.value = digest.value = ''
  hashing.value = true
  try { digest.value = await localEvidenceDigest(file) }
  catch (e) { fileError.value = e instanceof Error ? e.message : '无法计算摘要，请检查文件。' }
  finally { hashing.value = false }
}
onMounted(() => load())
// Keep an in-progress disposition intact during background updates. The
// revision on submit protects against a changed decision or a new receipt.
watch(() => props.asOf, () => {
  if (locked.value || conflict.value || assignTo.value || resolution.value || digest.value || confirm.value) return
  void run(async () => {
    await query()
    const id = item.value?.id
    const current = queue.value?.items.find(w => w.id === id)
    if (id && (!current || current.revision !== item.value?.revision)) await select(id)
  })
})
</script>

<template>
  <section class="ad-panel work-area" :aria-busy="locked" aria-labelledby="work-title">
    <header class="ad-panel-head">
      <div>
        <h2 id="work-title">值班事项</h2>
        <p v-if="queue">当前范围 {{ queue.total }} 项 · <span :class="{ 'ad-risk':queue.overdue }">{{ queue.overdue }} 项超期</span> · 关闭需要独立复核</p>
        <p v-if="scope">{{ scope === 'case' ? '防护预警' : '关联验证' }} #{{ scopeId }}
          <a class="ad-link" :href="home + 'ai-defense?tab=work'">取消范围</a>
        </p>
      </div>
      <div class="ad-actions">
        <select v-model="kind" aria-label="事项类别" :disabled="locked" @change="load()">
          <option value="">全部类别</option>
          <option v-for="(label,k) in workKinds" :key="k" :value="k">{{ label }}</option>
        </select>
        <select v-model="priority" aria-label="事项优先级" :disabled="locked" @change="load()">
          <option value="">全部优先级</option>
          <option v-for="n in [1, 2, 3]" :key="n" :value="String(n)">P{{ n }}</option>
        </select>
        <select v-model="state" aria-label="处理状态" :disabled="locked" @change="load()">
          <option value="">全部状态</option><option value="active">所有未结</option><option value="overdue">超期</option>
          <option v-for="(label,k) in workStates" :key="k" :value="k">{{ label }}</option>
        </select>
        <label class="ad-check"><input v-model="mine" type="checkbox" :disabled="locked" @change="load()" /> 由我负责</label>
        <button class="ad-button" :disabled="locked" @click="load(page)">刷新</button>
      </div>
    </header>
    <div v-if="error" class="ad-banner" role="alert">{{ error }}</div>
    <div v-if="queue" class="work-grid">
      <div class="work-list">
        <button v-for="row in queue.items" :key="row.id" class="work-row" :aria-current="row.id === item?.id || undefined"
                :disabled="locked" @click="run(() => select(row.id))">
          <span class="work-meta"><small>{{ workKinds[row.kind] }} #{{ row.id }}</small><small :class="{'ad-risk':row.overdue}">{{ workStates[row.state] }}</small></span>
          <strong><span :class="row.priority === 1 ? 'ad-risk' : 'ad-warn'">P{{ row.priority }}</span> {{ signals[row.signal] || row.signal }}</strong>
          <small>{{ member(row.ownerId) }} · {{ row.closedAt ? '已于 ' + stamp(row.closedAt) + ' 关闭' : (row.overdue ? '已超期 · ' : '截止 ') + stamp(row.dueAt) }}</small>
        </button>
        <p v-if="!queue.items.length" class="work-empty">当前筛选范围暂无事项。</p>
        <div v-if="queue.total > pageSize" class="ad-pager">
          <button class="ad-button" :disabled="locked || page <= 1" @click="load(page - 1)">上一页</button>
          <small>{{ page }} / {{ Math.ceil(queue.total / pageSize) }}</small>
          <button class="ad-button" :disabled="locked || page * pageSize >= queue.total" @click="load(page + 1)">下一页</button>
        </div>
      </div>
      <article v-if="item && detail" class="work-detail">
        <div class="work-meta">
          <h3>#{{ item.id }} · {{ signals[item.signal] || item.signal }}</h3>
          <button class="ad-link" @click="emit('inspect',item.caseId)">预警 #{{ item.caseId }} ↗</button>
        </div>
        <dl class="work-facts">
          <div><dt>当前状态</dt><dd>{{ workStates[item.state] }} · {{ member(item.ownerId) }}</dd></div>
          <div><dt>{{ item.closedAt ? '关闭时间' : '处理期限' }}</dt><dd :class="{'ad-risk': item.overdue}">{{ stamp(item.closedAt || item.dueAt) }}{{ item.escalatedAt ? ' · 已升级' : '' }}</dd></div>
          <div><dt>首次登记</dt><dd>{{ stamp(item.openedAt) }}</dd></div>
          <div><dt>最近观测</dt><dd>{{ stamp(item.lastSeen) }}</dd></div>
          <div v-if="item.originRunId"><dt>首次验证 / 最近验证</dt><dd>#{{ item.originRunId }} / #{{ item.latestRunId }}</dd></div>
          <div v-if="item.recoveryRunId"><dt>复测通过</dt><dd>#{{ item.recoveryRunId }}</dd></div>
        </dl>
        <p v-if="item.sourceId || item.sourceRef">关联依据 <code>{{ item.sourceRef }}</code> <span v-if="item.sourceId"> #{{ item.sourceId }}</span></p>
        <div class="ad-actions">
          <a v-if="item.originRunId" class="ad-link" :href="home + 'ai-security/continuous-verification'">查看验证历史</a>
          <a v-if="independentReceipt(detail)" class="ad-link" :href="api + '/ai-security/runtime-evidence/' + independentReceipt(detail)" target="_blank" rel="noopener">核对原回执 ↗</a>
        </div>
        <div v-if="detail.gatewayEvidence" class="work-evidence">
          <strong>网关工具回执 · 执行结果未知</strong>
          <span>尝试引用 <code>{{ detail.gatewayEvidence.attemptRef }}</code></span>
          <span>观察 {{ stamp(detail.gatewayEvidence.observedAt) }} · 接收 {{ stamp(detail.gatewayEvidence.receivedAt) }}</span>
          <span v-if="detail.gatewayEvidence.subsequentlySettled">同一笔预留已有后续结算，请结合下游记录独立核实。</span>
        </div>
        <TransferReview v-if="item.kind==='transfer' && detail.receiptAvailable && item.sourceId" :key="item.id" :workspace="workspace" :event="item.sourceId" @session-expired="emit('sessionExpired')" />
        <p v-if="['execution','transfer'].includes(item.kind) && item.sourceId && !detail.receiptAvailable" class="field-hint">来源证据已不可查，保留原核查记录。</p>
        <p v-if="item.kind === 'execution'">请在执行系统核实同一次尝试的最终结果。这里的操作只记录核查结论，不会重试工具。</p>
        <div v-if="item.resolution" class="work-evidence">
          <strong>{{ resolutions[item.resolution] }} · {{ member(item.submittedBy) }} 提交</strong>
          <code>{{ item.evidenceDigest }}</code>
          <span v-if="item.reviewedBy">{{ member(item.reviewedBy) }} 已独立复核</span>
        </div>
        <template v-if="!conflict">
          <div v-if="editor && (item.state === 'open' || canAssign)" class="ad-actions">
            <button v-if="item.state === 'open'" class="ad-button ad-primary" :disabled="locked" @click="act('claim')">我来处理</button>
            <template v-if="canAssign">
              <select v-model="assignTo" aria-label="值班负责人" :disabled="locked">
                <option :value="0">选择负责人</option>
                <option v-for="person in queue.assignees" :key="person.id" :value="person.id" :disabled="item.ownerId === person.id">{{ person.name }}</option>
              </select>
              <button class="ad-button" :disabled="!assignTo || locked" @click="act('assign')">确认分派</button>
            </template>
          </div>
          <form v-if="canSubmit && choices.length" class="work-submit" @submit.prevent="act('submit')">
            <label>核查结论
              <select v-model="resolution" required :disabled="locked">
                <option value="" disabled>请选择结论</option>
                <option v-for="option in choices" :key="option" :value="option">{{ resolutions[option] }}</option>
              </select>
            </label>
            <label>证据 SHA-256
              <input v-model.trim="digest" type="text" maxlength="64" required pattern="[a-f0-9]{64}" placeholder="64 位小写十六进制摘要" autocomplete="off" :disabled="locked" />
            </label>
            <label>或从本地文件计算摘要 <input type="file" :disabled="locked" @change="chooseFile" /></label>
            <small>文件留在本机。请将原始依据保留在组织授权的存储中，供复核人比对。</small>
            <p v-if="fileError" class="ad-risk" role="alert">{{ fileError }}</p>
            <button class="ad-button ad-primary" :disabled="locked || !resolution || !isDigest(digest)">提交独立复核</button>
          </form>
          <p v-else-if="canSubmit">需在原范围完成发布和复测，确认通过后才能提交整改结论。</p>
          <div v-if="detail.canReview" class="ad-actions">
            <p v-if="confirm">请确认已核验原始证据和摘要。通过后将同步关闭关联预警。</p>
            <button class="ad-button" :disabled="locked" @click="confirm ? confirm = false : act('return')">{{ confirm ? '取消' : '退回处理' }}</button>
            <button class="ad-button ad-primary" :disabled="locked" @click="act('approve')">{{ confirm ? '确认关闭' : '复核通过' }}</button>
          </div>
          <p v-else-if="item.state === 'submitted'">等待未参与处理的所有者或复核人核对证据。</p>
        </template>
        <section class="work-history">
          <h3>处理记录</h3>
          <p v-if="detail.earlier">显示最近 100 条记录</p>
          <div v-for="event in detail.events" :key="event.revision" class="work-log">
            <span>{{ event.actorId ? member(event.actorId) : '系统' }} · {{ workActions[event.action] || event.action }} {{ event.assignedTo ? member(event.assignedTo) : '' }}</span>
            <small>{{ stamp(event.at) }}</small>
            <details v-if="event.evidenceDigest && event.resolution"><summary>{{ resolutions[event.resolution] }}</summary><code>{{ event.evidenceDigest }}</code></details>
          </div>
        </section>
      </article>
      <p v-else-if="!error" class="work-empty" role="status">{{ busy ? '读取中…' : '可切换类别或状态查看历史处理记录。' }}</p>
    </div>
    <p v-else-if="busy" class="work-empty" role="status">正在读取事项…</p>
  </section>
</template>

<style scoped>
.work-grid { display: grid; grid-template-columns: minmax(260px, 35%) minmax(0, 1fr); border-top: 1px solid var(--ad-edge); }
.work-list { border-right: 1px solid var(--ad-edge); }
.work-row { display: grid; width: 100%; gap: 5px; text-align: left; padding: 14px var(--ad-pad); color: inherit; background: none; border: 0; border-bottom: 1px solid var(--line); font: inherit; cursor: pointer; }
.work-row:hover { background: var(--ad-quiet); }
.work-row[aria-current] { background: var(--ad-lift); box-shadow: inset 3px 0 var(--accent); }
.work-meta,.work-log { display: flex; align-items: baseline; gap: 6px 14px; justify-content: space-between; flex-wrap: wrap; }
.work-detail,.work-empty { padding: var(--ad-pad) !important; }
.work-detail,.work-evidence,.work-submit { display: grid; align-content: start; gap: 15px; }
.work-facts { display: grid; grid-template-columns: repeat(auto-fit,minmax(170px,1fr)); gap: 14px; }
.work-facts dt { color: var(--secondary); font-size: 13px; }
.work-facts dd { font-weight: 550; }
.work-submit,.work-evidence { gap: 9px; background: var(--ad-quiet); border-radius: 9px; padding: 14px; }
.work-submit label { display: grid; gap: 5px; }
.work-submit :is(input,select) { min-width: 0; max-width: 100%; }
.work-submit input[type=text] { background: var(--surface-solid); border: 1px solid var(--ad-edge); padding: 9px; font: inherit; color: inherit; border-radius: 7px; }
.work-submit button { justify-self: start; }
.work-history { border-top: 1px solid var(--ad-edge); padding-top: 16px; }
.work-log { border-bottom: 1px solid var(--line); padding: 9px 0; }
.work-log details { min-width: 0; width: 100%; }
.work-log summary { cursor: pointer; color: var(--secondary); }
.work-area code { overflow-wrap: anywhere; }
@container defense (max-width: 750px) {
  .work-grid { grid-template-columns: minmax(0,1fr); }
  .work-list { max-height: 38vh; overflow-y: auto; border-right: 0; border-bottom: 1px solid var(--ad-edge); }
  .work-area :is(button,select) { min-height: 44px; }
}
</style>
