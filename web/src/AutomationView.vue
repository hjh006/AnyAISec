<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import {
  automationProviders, automationRunClass, automationRunDetail, automationRunStatuses,
  type AutomationJob, type AutomationProvider, type AutomationRun, type IssuedAutomationJob,
} from './automation'
import Icon from './Icon.vue'
import EvidencePath from './EvidencePath.vue'
import ManagedPostgresForm from './ManagedPostgresForm.vue'
import InventoryTransfer from './InventoryTransfer.vue'
import { canTransfer, agentOptions } from './inventory-transfer'
import { randomReference } from './result-fields'
import { cmdbRegistration, isSource } from './catalog-results'

const props = defineProps<{ workspace: Workspace; checkContext?: string; kind?: string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const home = `#/${encodeURIComponent(props.workspace.slug)}`
const automationPath = workspacePath(props.workspace.slug) + '/automation'
const jobsPath = automationPath + '/jobs'
const managedPath = automationPath + '/managed'
const owner = computed(() => props.workspace.role === 'owner')
const pageOrigin = window.location.origin
const lifecycle = new AbortController()
const jobs = ref<AutomationJob[]>([])
const loaded = ref(false)
const loading = ref(false)
const loadError = ref('')
const notice = ref('')
const formError = ref('')
const preferred = props.kind && Object.hasOwn(automationProviders, props.kind) ? props.kind as AutomationProvider : undefined
const showForm = ref(owner.value && Boolean(props.checkContext || preferred))
const transfer = ref<number>()
const targetButton = ref<HTMLButtonElement>()
function startTransfer(job: AutomationJob, event: MouseEvent) {
  if (!owner.value || !canTransfer(job) || transfer.value || saving.value || issued.value || managedDraft.value) return
  targetButton.value = event.currentTarget as HTMLButtonElement
  transfer.value = job.id
}
async function closeTransfer() {
  transfer.value = undefined
  await nextTick()
  if (targetButton.value?.isConnected) targetButton.value.focus()
  else document.getElementById('automation-jobs-heading')?.focus()
}
function transferSaved() {
  if (selectedJob.value?.id === transfer.value) {
    selectedJob.value = null
    historyRequest?.abort()
    runs.value = []
  }
  void loadJobs()
}
const managedAvailable = ref(false)
const managedHosts = ref<string[]>([])
const managedDraft = ref<{ job?: AutomationJob } | null>(null)
const queueing = ref<number | null>(null)
const runError = ref('')
const awaitingRun = ref<{ jobId: number; previousRunId?: number; startedAt: number } | null>(null)
const provider = ref<AutomationProvider>(props.checkContext ? 'feishu' : preferred ?? 'postgresql')
const source = ref('')
const registration = ref('')
function prepareSource() {
  source.value = 'source-' + randomReference()
  registration.value = ''
  formError.value = ''
}
watch(provider, prepareSource, { immediate: true })
const checkId = ref(props.checkContext || '')
const saving = ref(false)
const issued = ref<IssuedAutomationJob | null>(null)
const tokenHeading = ref<HTMLElement | null>(null)
const tokenInput = ref<HTMLInputElement | null>(null)
const providerInput = ref<HTMLSelectElement | null>(null)
const copyNotice = ref('')
const historyHeading = ref<HTMLElement | null>(null)
const selectedJob = ref<AutomationJob | null>(null)
const runs = ref<AutomationRun[]>([])
const focusedJob = computed(() => selectedJob.value ?? jobs.value[0])
const executionStages=computed(()=>{const j=focusedJob.value,r=j?.latestRun;return [
 {label:'任务配置',value:j?jobLabel(j):'尚无任务',note:j?.managed?'配置修订 v'+j.managed.revision:j?'外部采集器任务 #'+j.id:'按授权范围创建任务',tone:j?'known':'pending'},
 {label:'任务排队',value:j?.managed?.queued?'已排队':awaitingRun.value?.jobId===j?.id?'等待本次运行':'未处于排队状态',tone:j?.managed?.queued?'known':'pending'},
 {label:'来源执行',value:j?.managed?.running?'采集器运行中':r?'已有运行记录':'尚无运行回执',tone:j?.managed?.running||r?'known':'pending'},
 {label:'采集结果',value:r?(automationRunStatuses[r.status]||'已回执'):'尚未取得',note:r?formatDate(r.observedAt):undefined,tone:r?.status==='error'?'error':r?'known':'pending'},
 {label:'采用证据',value:r?.evidenceId?'证据 #'+r.evidenceId:r?'核对本次登记结果':'尚未形成',note:'归档与独立复核分别核对',tone:r?.evidenceId?'known':'pending'},
] as {label:string;value:string;note?:string;tone:'known'|'pending'|'error'}[]})
const selectedRunId = ref<number>()
const focusedRun = computed(() => runs.value.find(run => run.id === selectedRunId.value) ?? runs.value[0])
const showIssuedToken = ref(false)
const historyLoading = ref(false)
const historyError = ref('')
const revokeTarget = ref<AutomationJob | null>(null)
const revokeHeading = ref<HTMLElement | null>(null)
const revoking = ref(false)
const revokeError = ref('')
let refreshTimer: number
let runRefreshTimer: number | undefined
let listRequest: AbortController | undefined
let historyRequest: AbortController | undefined

const sourceSettings: Record<AutomationProvider, string> = {
  postgresql: 'SCARLET_CATALOG_KEY_HEX、SCARLET_PG_DSN',
  cmdb: 'SCARLET_CATALOG_KEY_HEX、SCARLET_CMDB_API_URL、SCARLET_CMDB_API_TOKEN',
  openmetadata: 'SCARLET_CATALOG_KEY_HEX、SCARLET_OPENMETADATA_URL、SCARLET_OPENMETADATA_TOKEN',
  feishu: 'SCARLET_FEISHU_APP_ID、SCARLET_FEISHU_APP_SECRET、SCARLET_FEISHU_DOC_TOKEN、SCARLET_FEISHU_MEMBER_OPEN_ID',
}
const setupCommand = computed(() => {
  if (!issued.value) return ''
  const connector = issued.value.job.provider
  const loopback = /^http:\/\/(127\.0\.0\.1|\[::1\])(?::[0-9]+)?$/.test(pageOrigin)
  return [
    'scarlet-agent', '-provider ' + connector, '-interval 15m', agentOptions(connector, issued.value.job.source || ''),
    loopback ? '-allow-insecure-loopback' : '',
  ].filter(Boolean).join(' ')
})

function errorText(error: unknown) {
  if (lifecycle.signal.aborted) return ''
  if (error instanceof ApiError && error.status === 401) {
    emit('sessionExpired')
    return ''
  }
  return describeError(error)
}

function jobLabel(job: AutomationJob) {
  return job.source || (job.checkId != null ? `检查 #${job.checkId}` : `采集任务 #${job.id}`)
}

function jobState(job: AutomationJob) {
  if (job.revokedAt) return '已撤销'
  if (job.managed?.running) return '采集中'
  if (job.managed?.queued) return '已排队'
  if (job.managed && !job.managed.enabled) return '已暂停'
  return '已启用'
}

async function loadManagedAvailability() {
  try {
    const result = await request<{ enabled: boolean; allowedHosts: string[] }>(managedPath, { signal: lifecycle.signal })
    managedAvailable.value = result.enabled
    managedHosts.value = result.allowedHosts ?? []
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) emit('sessionExpired')
  }
}

async function loadJobs(background = false) {
  if (background && loading.value) return
  listRequest?.abort()
  const pending = new AbortController()
  listRequest = pending
  loading.value = true
  if (!background) loadError.value = ''
  try {
    const result = await request<{ items: AutomationJob[] }>(jobsPath, { signal: pending.signal })
    if (pending.signal.aborted) return
    jobs.value = result.items
    loaded.value = true
    loadError.value = ''
  } catch (error) {
    if (!pending.signal.aborted) loadError.value = errorText(error)
  } finally {
    if (!pending.signal.aborted) loading.value = false
  }
}

function openManagedForm(job?: AutomationJob) {
  showForm.value = false
  managedDraft.value = { job }
  notice.value = ''
  runError.value = ''
}

async function managedSaved(job: AutomationJob) {
  managedDraft.value = null
  notice.value = job.managed?.enabled
    ? '任务已保存，定期采集已启用。'
    : '任务已保存，定期采集已暂停。仍可立即采集。'
  await loadJobs()
}

function trackRun() {
  window.clearTimeout(runRefreshTimer)
  runRefreshTimer = window.setTimeout(async () => {
    const active = awaitingRun.value
    if (!active || lifecycle.signal.aborted) return
    await loadJobs(true)
    if (awaitingRun.value !== active || lifecycle.signal.aborted) return
    const job = jobs.value.find(item => item.id === active.jobId)
    if (job?.latestRun && job.latestRun.id !== active.previousRunId && !job.managed?.queued && !job.managed?.running) {
      awaitingRun.value = null
      const detail = automationRunDetail(job.latestRun, true)
      if (job.latestRun.status === 'error') {
        notice.value = ''
        runError.value = detail
      } else {
        notice.value = '本次采集已完成。' + detail
      }
      if (selectedJob.value?.id === job.id) await loadRuns(job)
      return
    }
    if (Date.now() - active.startedAt < 45_000) trackRun()
    else {
      awaitingRun.value = null
      notice.value = '采集任务仍在处理，可刷新任务查看进度。'
    }
  }, 1_000)
}

async function runNow(job: AutomationJob) {
  if (queueing.value !== null || !job.managed) return
  queueing.value = job.id
  runError.value = ''
  notice.value = ''
  try {
    await request(`${managedPath}/jobs/${job.id}/run`, { method: 'POST', signal: lifecycle.signal })
    if (lifecycle.signal.aborted) return
    awaitingRun.value = { jobId: job.id, previousRunId: job.latestRun?.id, startedAt: Date.now() }
    notice.value = '采集任务已排队，运行结果将自动刷新。'
    trackRun()
  } catch (error) {
    runError.value = errorText(error)
  } finally {
    queueing.value = null
  }
}

async function openForm() {
  prepareSource()
  managedDraft.value = null
  showForm.value = true
  await nextTick()
  providerInput.value?.focus()
}

async function createJob() {
  if (!owner.value || saving.value || issued.value) return
  const body = provider.value === 'feishu'
    ? { provider: provider.value, checkId: Number(checkId.value) }
    : { provider: provider.value, source: provider.value === 'cmdb' ? cmdbRegistration(registration.value) : source.value }
  if (('checkId' in body && (!Number.isSafeInteger(body.checkId) || Number(body.checkId) < 1)) ||
      ('source' in body && !isSource(body.source))) {
    formError.value = provider.value === 'cmdb' ? '请使用客户节点生成的 CMDB 来源引用或登记结果。' : '请填写有效的来源代号或检查编号。'
    return
  }

  formError.value = ''
  notice.value = ''
  saving.value = true
  try {
    const result = await request<IssuedAutomationJob>(jobsPath, {
      method: 'POST', body: JSON.stringify(body), signal: lifecycle.signal,
    })
    if (lifecycle.signal.aborted) return
    showIssuedToken.value = false
    issued.value = result
    copyNotice.value = ''
    showForm.value = false
    source.value = ''
    registration.value = ''
    await nextTick()
    tokenHeading.value?.focus()
    await loadJobs()
  } catch (error) {
    formError.value = errorText(error)
  } finally {
    saving.value = false
  }
}

async function copyToken() {
  if (!issued.value) return
  try {
    await navigator.clipboard.writeText(issued.value.token)
    copyNotice.value = '已复制接入令牌。'
  } catch {
    tokenInput.value?.focus()
    tokenInput.value?.select()
    copyNotice.value = '已选中接入令牌，可使用系统快捷键复制。'
  }
}

function dismissToken() {
  showIssuedToken.value = false
  issued.value = null
  copyNotice.value = ''
  notice.value = '采集任务已创建。连接采集端后，可在列表查看运行结果。'
}

async function loadRuns(job: AutomationJob, focus = false) {
  historyRequest?.abort()
  const pending = new AbortController()
  historyRequest = pending
  if (selectedJob.value?.id !== job.id) runs.value = []
  selectedJob.value = job
  historyLoading.value = true
  historyError.value = ''
  if (focus) {
    await nextTick()
    historyHeading.value?.focus()
  }
  try {
    const result = await request<{ items: AutomationRun[] }>(`${jobsPath}/${job.id}/runs`, { signal: pending.signal })
    if (!pending.signal.aborted) runs.value = result.items
  } catch (error) {
    if (!pending.signal.aborted) historyError.value = errorText(error)
  } finally {
    if (!pending.signal.aborted) historyLoading.value = false
  }
}

function closeHistory() {
  historyRequest?.abort()
  selectedJob.value = null
  runs.value = []
}

async function askRevoke(job: AutomationJob) {
  revokeTarget.value = job
  revokeError.value = ''
  await nextTick()
  revokeHeading.value?.focus()
}

async function revokeJob() {
  const job = revokeTarget.value
  if (!job || !owner.value || revoking.value) return
  revoking.value = true
  revokeError.value = ''
  try {
    await request(`${jobsPath}/${job.id}`, { method: 'DELETE', signal: lifecycle.signal })
    if (lifecycle.signal.aborted) return
    if (issued.value?.job.id === job.id) issued.value = null
    revokeTarget.value = null
    if (awaitingRun.value?.jobId === job.id) awaitingRun.value = null
    notice.value = '采集任务已撤销，运行记录仍可查看。'
    await loadJobs()
  } catch (error) {
    revokeError.value = errorText(error)
  } finally {
    revoking.value = false
  }
}

onMounted(() => {
  void loadJobs()
  void loadManagedAvailability()
  refreshTimer = window.setInterval(() => {
    if (document.visibilityState !== 'visible' || saving.value || revoking.value) return
    void loadJobs(true)
  }, 20_000)
})

onBeforeUnmount(() => {
  lifecycle.abort()
  listRequest?.abort()
  historyRequest?.abort()
  window.clearInterval(refreshTimer)
  window.clearTimeout(runRefreshTimer)
  issued.value = null
})
</script>

<template>
  <a v-if="checkContext" class="back-link" :href="home + '/checks/' + encodeURIComponent(checkContext)">
    <Icon name="back" />返回检查 #{{ checkContext }}
  </a>

  <header class="page-header">
    <div>
      <p class="eyebrow">AI 数据安全 / 数据接入</p>
      <h1>自动采集与运行记录</h1>
      <p>定期读取已授权的数据来源，自动登记资产目录或检查证据，并保留每次运行结果。</p>
    </div>
    <div v-if="!showForm && !issued && !managedDraft && !transfer" class="automation-actions">
      <a class="button button-secondary" :href="home + '/automation-center'">自动化中心</a>
      <a class="button button-secondary" :href="home + '/automation-center?tab=integrations'">接入目录</a>
      <button v-if="owner && managedAvailable && !checkContext" type="button" class="button button-primary" @click="openManagedForm()">
        <Icon name="plus" />新建 PostgreSQL 采集
      </button>
      <button v-if="owner" type="button" class="button" :class="managedAvailable && !checkContext ? 'button-secondary' : 'button-primary'" @click="openForm">
        <Icon v-if="!managedAvailable || checkContext" name="plus" />{{ managedAvailable && !checkContext ? '接入外部采集器' : '新建采集任务' }}
      </button>
    </div>
  </header>

  <p v-if="notice" class="message message-success page-feedback" role="status">{{ notice }}</p>
  <p v-if="runError" class="message message-error page-feedback" role="alert">{{ runError }}</p>

  <InventoryTransfer v-if="transfer && owner" :workspace="workspace" :job-id="transfer"
    @session-expired="emit('sessionExpired')" @close="closeTransfer" @transferred="transferSaved" />
  <ManagedPostgresForm v-if="owner && managedDraft" :key="managedDraft.job?.id ?? 'new'"
    :managed-path="managedPath" :allowed-hosts="managedHosts" :job="managedDraft.job"
    @cancel="managedDraft = null" @saved="managedSaved" @session-expired="emit('sessionExpired')" />

  <section v-if="owner && showForm" class="panel form-panel automation-form" aria-labelledby="automation-form-heading">
    <h2 id="automation-form-heading">新建采集任务</h2>
    <form @submit.prevent="createJob">
      <div class="field">
        <label for="automation-provider">采集来源</label>
        <select id="automation-provider" ref="providerInput" v-model="provider" :disabled="saving || Boolean(checkContext)">
          <option v-for="(label, key) in automationProviders" :key="key" :value="key">{{ label }}</option>
        </select>
      </div>
      <div v-if="provider === 'feishu'" class="field">
        <label for="automation-check">关联检查编号</label>
        <input id="automation-check" v-model="checkId" class="mono" inputmode="numeric" pattern="[1-9][0-9]*" required spellcheck="false" autocomplete="off"
               :readonly="Boolean(checkContext)" aria-describedby="automation-check-hint" :disabled="saving">
        <p id="automation-check-hint" class="field-hint">绑定已配置飞书核验目标的检查，采集指定协作者的直接授权。</p>
      </div>
      <div v-else-if="provider === 'cmdb'" class="field">
        <label for="automation-registration">客户侧登记结果</label>
        <p id="cmdb-registration-hint" class="field-hint">在客户节点设置 SCARLET_CATALOG_KEY_HEX。将 site-a 换成本地来源代号，执行下方命令后粘贴输出。真实来源、接口地址和凭据留在客户侧。</p>
        <pre><code>scarlet-agent -provider cmdb -source site-a -registration</code></pre>
        <input id="automation-registration" v-model.trim="registration" maxlength="256" required autocomplete="off"
          placeholder="source- 开头的引用或登记 JSON" :spellcheck="false"
          aria-describedby="cmdb-registration-hint" :disabled="saving" />
      </div>
      <div v-else class="field">
        <label for="automation-source">自动生成的来源代号</label>
        <input id="automation-source" :value="source" class="mono" readonly aria-describedby="automation-source-hint" />
        <p id="automation-source-hint" class="field-hint">客户节点使用相同的代号关联资产。数据库名称和凭据只在客户节点配置。</p>
      </div>
      <p class="field-hint">默认每 15 分钟采集一次，可在客户节点调整间隔。</p>
      <p v-if="formError" class="message message-error page-feedback" role="alert">{{ formError }}</p>
      <div class="form-actions">
        <button type="button" class="button button-secondary" :disabled="saving" @click="showForm = false">取消</button>
        <button type="submit" class="button button-primary" :disabled="saving">{{ saving ? '正在创建…' : '创建并生成令牌' }}</button>
      </div>
    </form>
  </section>

  <section v-if="issued" class="panel automation-form automation-token" aria-labelledby="automation-token-heading">
    <div class="panel-heading">
      <div>
        <h2 id="automation-token-heading" ref="tokenHeading" tabindex="-1">采集任务已创建</h2>
        <p>{{ automationProviders[issued.job.provider] }} · {{ jobLabel(issued.job) }}</p>
      </div>
    </div>
    <div class="automation-panel-body">
      <div class="field">
        <label for="automation-issued-token">接入令牌（仅显示一次）</label>
        <input id="automation-issued-token" ref="tokenInput" :type="showIssuedToken ? 'text' : 'password'" :value="issued.token" class="mono" readonly
               autocomplete="off" spellcheck="false" aria-describedby="automation-token-hint">
        <p id="automation-token-hint" class="field-hint">将令牌保存到采集端。关闭此面板后需要新建任务才能生成新令牌。</p>
      </div>
      <dl class="automation-connect">
        <div><dt>采集端平台地址</dt><dd><code>SCARLET_AGENT_URL={{ pageOrigin }}</code></dd></div>
        <div><dt>采集端令牌变量</dt><dd><code>SCARLET_AGENT_TOKEN</code></dd></div>
        <div v-if="issued.job.source"><dt>任务来源引用</dt><dd>{{ issued.job.source }}</dd></div>
      </dl>
      <details class="automation-setup">
        <summary>采集端运行方式</summary>
        <p>在可访问来源系统的环境中配置平台地址、接入令牌和 <code>{{ sourceSettings[issued.job.provider] }}</code>。按照客户节点的实际授权范围调整示例参数，分别追加 <code>-check-config</code> 和 <code>-check-ready</code> 完成核验后启动。</p>
        <p v-if="issued.job.provider === 'cmdb'">将 site-a 换成离线登记时的本地来源代号。来源引用只用于平台登记。</p>
        <pre data-copy-enhanced="true">{{ setupCommand }}</pre>
      </details>
      <div class="form-actions">
        <button type="button" class="button button-primary" @click="copyToken">复制令牌</button><button type="button" class="button button-secondary" @click="showIssuedToken = !showIssuedToken">{{ showIssuedToken ? '隐藏令牌' : '临时显示' }}</button>
        <button type="button" class="button button-secondary" @click="dismissToken">完成</button>
      </div>
      <p v-if="copyNotice" class="field-hint" role="status">{{ copyNotice }}</p>
    </div>
  </section>

  <section v-if="revokeTarget" class="panel automation-form" aria-labelledby="automation-revoke-heading">
    <div class="panel-heading"><h2 id="automation-revoke-heading" ref="revokeHeading" tabindex="-1">撤销采集任务</h2></div>
    <div class="automation-panel-body">
      <p>撤销「{{ jobLabel(revokeTarget) }}」后，{{ revokeTarget.managed ? '定期采集将停止。' : '采集端的接入令牌立即失效。' }}</p>
      <p v-if="revokeError" class="message message-error page-feedback" role="alert">{{ revokeError }}</p>
      <div class="form-actions">
        <button type="button" class="button button-secondary" :disabled="revoking" @click="revokeTarget = null; revokeError = ''">取消</button>
        <button type="button" class="button button-danger" :disabled="revoking" @click="revokeJob">{{ revoking ? '正在撤销…' : '确认撤销' }}</button>
      </div>
    </div>
  </section>

  <EvidencePath v-if="!managedDraft && !showForm" :items="executionStages" label="所选任务的配置、运行与采用证据" />
  <div class="automation-workbench"><section class="panel" aria-labelledby="automation-jobs-heading" :aria-busy="loading">
    <div class="panel-heading">
      <div><h2 id="automation-jobs-heading" tabindex="-1">采集任务</h2><p>查看任务授权和最近一次运行。</p></div>
      <div class="automation-actions">
        <a class="button button-secondary" :href="home + '/assets'">查看资产台账</a>
        <button type="button" class="button button-secondary" :disabled="loading" @click="loadJobs()">刷新任务</button>
      </div>
    </div>
    <p v-if="loadError" class="message message-error automation-feedback" role="alert">{{ loadError }}</p>
    <p v-if="!loaded && loading" class="empty-state" role="status">正在读取采集任务…</p>
    <div v-else-if="loaded && jobs.length" class="table-scroll" role="region" aria-label="采集任务明细表" tabindex="0">
      <table class="data-table automation-table automation-jobs-table">
        <thead><tr><th scope="col">来源</th><th scope="col">接入状态</th><th scope="col">最近运行</th><th scope="col" class="table-actions">操作</th></tr></thead>
        <tbody>
          <tr v-for="job in jobs" :key="job.id" :class="{selected:focusedJob?.id === job.id}">
            <th scope="row">
              <a v-if="job.checkId" class="table-link" :href="home + '/checks/' + job.checkId">{{ jobLabel(job) }}</a>
              <button v-else class="automation-record-link" @click="loadRuns(job, true)">{{ jobLabel(job) }}</button>
              <span class="table-secondary"><template v-if="automationProviders[job.provider]">{{ automationProviders[job.provider] }} · </template>任务 <span class="mono">#{{ job.id }}</span></span>
              <template v-if="job.managed">
                <span class="table-secondary">平台采集 · 每 {{ job.managed.intervalMinutes }} 分钟</span>
                <span class="table-secondary">字段识别 · 自动执行</span>
                <span class="table-secondary">自动检查 · {{ job.managed.autoChecks ? '开启' : '关闭' }}</span>
                <span class="table-secondary">报告归档 · {{ job.managed.autoReports ? '开启' : '关闭' }}</span>
              </template>
            </th>
            <td>
              <span class="badge" :class="job.revokedAt || job.managed?.enabled === false ? 'status-draft' : 'status-verified'">{{ jobState(job) }}</span>
              <span v-if="!job.revokedAt && job.managed?.enabled && job.managed.nextRunAt && !job.managed.queued && !job.managed.running" class="table-secondary">
                下次 <time :datetime="job.managed.nextRunAt">{{ formatDate(job.managed.nextRunAt) }}</time>
              </span>
            </td>
            <td v-if="job.latestRun">
              <span class="badge" :class="automationRunClass(job.latestRun.status)">{{ automationRunStatuses[job.latestRun.status] || '已回执' }}</span>
              <span class="table-secondary">{{ automationRunDetail(job.latestRun, Boolean(job.managed)) }}</span>
              <time class="table-secondary" :datetime="job.latestRun.observedAt">{{ formatDate(job.latestRun.observedAt) }}</time>
            </td>
            <td v-else class="table-secondary">等待首次运行</td>
            <td class="table-actions">
              <div class="automation-actions">
                <button type="button" class="button button-secondary" @click="loadRuns(job, true)">运行记录</button>
                <template v-if="owner && !job.revokedAt && !transfer">
                  <button v-if="canTransfer(job)" class="button button-secondary" type="button"
                    :disabled="showForm || !!issued || !!managedDraft || !!revokeTarget || !!awaitingRun || queueing !== null"
                    @click="startTransfer(job,$event)">迁移预览</button>
                  <template v-if="job.managed && managedAvailable">
                    <button type="button" class="button button-secondary" :disabled="Boolean(issued) || Boolean(managedDraft)" @click="openManagedForm(job)">任务配置</button>
                    <button type="button" class="button button-secondary"
                            :disabled="queueing !== null || Boolean(awaitingRun) || Boolean(managedDraft) || job.managed.running || job.managed.queued"
                            @click="runNow(job)">{{ queueing === job.id ? '正在排队…' : '立即采集' }}</button>
                  </template>
                  <button type="button" class="button button-secondary" :disabled="revoking || Boolean(managedDraft)" @click="askRevoke(job)">撤销</button>
                </template>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <div v-else-if="loaded" class="empty-state">
      <strong>暂无采集任务</strong>
      <p v-if="owner && managedAvailable">新建 PostgreSQL 任务后可测试连接、设置定期采集，或立即采集一次。</p>
      <p v-else>{{ owner ? '新建任务后，在连接源系统的采集端配置接入令牌和运行频率。' : '工作区负责人创建任务后，可在这里查看采集状态。' }}</p>
    </div>
  </section><aside class="automation-context-rail"><section v-if="focusedJob" class="panel"><p class="eyebrow">当前采集任务</p><h2>{{ jobLabel(focusedJob) }}</h2><span class="badge" :class="focusedJob.revokedAt || focusedJob.managed?.enabled === false ? 'status-draft' : 'status-verified'">{{ jobState(focusedJob) }}</span><dl><div><dt>任务来源</dt><dd>{{ automationProviders[focusedJob.provider] || focusedJob.provider || '外部采集器' }}</dd></div><div><dt>任务编号</dt><dd class="mono">#{{ focusedJob.id }}</dd></div><template v-if="focusedJob.managed"><div><dt>采集频率</dt><dd>每 {{ focusedJob.managed.intervalMinutes }} 分钟</dd></div><div><dt>自动检查</dt><dd>{{ focusedJob.managed.autoChecks ? '已开启' : '未开启' }}</dd></div><div><dt>报告归档</dt><dd>{{ focusedJob.managed.autoReports ? '已开启' : '未开启' }}</dd></div></template><div><dt>最近运行</dt><dd>{{ focusedJob.latestRun ? (automationRunStatuses[focusedJob.latestRun.status] || '已回执') : '等待首次运行' }}</dd></div></dl><button class="button button-secondary" @click="loadRuns(focusedJob, true)">查看运行依据</button></section><section v-if="focusedJob?.latestRun" class="panel latest-run-inspector"><h2>最近来源运行</h2><span class="badge" :class="automationRunClass(focusedJob.latestRun.status)">{{automationRunStatuses[focusedJob.latestRun.status] || '已回执'}}</span><dl><div><dt>批次引用</dt><dd class="mono">{{focusedJob.latestRun.runId}}</dd></div><div><dt>实际观察</dt><dd>{{formatDate(focusedJob.latestRun.observedAt)}}</dd></div><div><dt>登记时间</dt><dd>{{formatDate(focusedJob.latestRun.createdAt)}}</dd></div><div><dt>来源结果</dt><dd>{{automationRunDetail(focusedJob.latestRun,Boolean(focusedJob.managed))}}</dd></div><div v-if="focusedJob.latestRun.evidenceId"><dt>证据记录</dt><dd class="mono">#{{focusedJob.latestRun.evidenceId}}</dd></div></dl><p>核对本次授权采集范围，按来源确认覆盖范围、复测情况和证据留存。</p></section><section class="panel"><h2>自动化处理链</h2><ol><li>按授权范围采集来源事实</li><li>识别目录、字段与权限</li><li>将可验证结果关联检查</li><li>保留复测与报告快照</li></ol><p>来源状态和运行成功不能代替检查的独立复核结论。</p></section></aside></div>

  <div v-if="selectedJob" class="automation-workbench"><section class="panel automation-history" aria-labelledby="automation-history-heading" :aria-busy="historyLoading">
    <div class="panel-heading">
      <div>
        <h2 id="automation-history-heading" ref="historyHeading" tabindex="-1">运行记录</h2>
        <p>{{ automationProviders[selectedJob.provider] }} · {{ jobLabel(selectedJob) }}</p>
      </div>
      <div class="automation-actions">
        <button type="button" class="button button-secondary" :disabled="historyLoading" @click="loadRuns(selectedJob)">刷新记录</button>
        <button type="button" class="button button-secondary" @click="closeHistory">关闭记录</button>
      </div>
    </div>
    <p v-if="historyError" class="message message-error automation-feedback" role="alert">{{ historyError }}</p>
    <p v-if="historyLoading && !runs.length" class="empty-state" role="status">正在读取运行记录…</p>
    <div v-else-if="runs.length" class="table-scroll" role="region" aria-label="采集历史明细表" tabindex="0">
      <table class="data-table automation-table automation-runs-table">
        <thead><tr><th scope="col">批次</th><th scope="col">采集结果</th><th scope="col" class="table-date">观察时间</th><th scope="col" class="table-date">登记时间</th></tr></thead>
        <tbody>
          <tr v-for="run in runs" :key="run.id" :class="{selected: focusedRun?.id === run.id}">
            <th scope="row" class="mono"><button class="automation-record-link" @click="selectedRunId = run.id">{{ run.runId }}</button></th>
            <td>
              <span class="badge" :class="automationRunClass(run.status)">{{ automationRunStatuses[run.status] || '已回执' }}</span>
              <span class="table-secondary">{{ automationRunDetail(run, Boolean(selectedJob.managed)) }}</span>
            </td>
            <td class="table-date"><time :datetime="run.observedAt">{{ formatDate(run.observedAt) }}</time></td>
            <td class="table-date"><time :datetime="run.createdAt">{{ formatDate(run.createdAt) }}</time></td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-else-if="!historyError" class="empty-state">{{ selectedJob.managed ? '等待任务首次运行。' : '等待采集端首次运行。' }}</p>
  </section><aside class="automation-context-rail"><section v-if="focusedRun" class="panel"><p class="eyebrow">运行记录</p><h2 class="mono">{{ focusedRun.runId }}</h2><span class="badge" :class="automationRunClass(focusedRun.status)">{{ automationRunStatuses[focusedRun.status] || '已回执' }}</span><dl><div><dt>运行编号</dt><dd>#{{ focusedRun.id }}</dd></div><div><dt>观察时间</dt><dd>{{ formatDate(focusedRun.observedAt) }}</dd></div><div><dt>登记时间</dt><dd>{{ formatDate(focusedRun.createdAt) }}</dd></div></dl><p>{{ automationRunDetail(focusedRun, Boolean(selectedJob.managed)) }}</p></section></aside></div>
</template>

<style scoped>
.automation-workbench { display: grid; grid-template-columns: minmax(0, 1fr) 330px; gap: 16px; align-items: start; margin-bottom: 18px; }
.automation-workbench > * { min-width: 0; }
.automation-context-rail { display: grid; gap: 16px; min-width: 0; position: sticky; top: var(--sticky-offset, 76px); max-height: calc(100dvh - var(--sticky-offset, 76px) - 16px); overflow-y: auto; }
.automation-context-rail > .panel { padding: 20px; }
.automation-context-rail > .latest-run-inspector {
  order: -1;
  background:
    linear-gradient(90deg, var(--teal), color-mix(in srgb, var(--accent) 36%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    radial-gradient(ellipse 68% 90% at 0% 0%, color-mix(in srgb, var(--teal) 10%, transparent), transparent 72%),
    var(--surface-solid);
}
.automation-context-rail h2 { font-size: var(--type-card-title); line-height: 1.5; margin: 0 0 12px; overflow-wrap: anywhere; }
.automation-context-rail p, .automation-context-rail li { font-size: var(--type-meta); line-height: 1.75; color: var(--secondary); max-width: 65ch; }
.automation-context-rail ol { padding-left: 20px; }
.automation-context-rail dl { display: grid; gap: 10px; margin: 16px 0; }
.automation-context-rail dl > div { display: grid; grid-template-columns: 76px minmax(0, 1fr); gap: 8px; font-size: var(--type-meta); line-height: 1.65; padding-bottom: 8px; border-bottom: 1px solid var(--line); }
.automation-context-rail dt { color: var(--secondary); }
.automation-context-rail dd { margin: 0; overflow-wrap: anywhere; }
.automation-record-link { border: 0; background: none; color: var(--accent); padding: 0; font: inherit; font-weight: 600; cursor: pointer; text-align: left; overflow-wrap: anywhere; }
.automation-record-link:hover { text-decoration: underline; }
.automation-table { min-width: 680px; table-layout: fixed; }
.automation-jobs-table thead th:nth-child(1) { width: 28%; }
.automation-jobs-table thead th:nth-child(2) { width: 18%; }
.automation-jobs-table thead th:nth-child(3) { width: 26%; }
.automation-jobs-table thead th:nth-child(4) { width: 28%; }
.automation-runs-table thead th:nth-child(1) { width: 24%; }
.automation-runs-table thead th:nth-child(2) { width: 36%; }
.automation-runs-table thead th:nth-child(3) { width: 20%; }
.automation-runs-table thead th:nth-child(4) { width: 20%; }
.automation-table .table-actions .automation-actions { justify-content: flex-end; gap: 6px; }
.automation-table .automation-actions .button { font-size: var(--type-caption); min-height: 32px; padding: 6px 10px; }
.automation-table tr.selected { background: var(--accent-soft); }
.automation-table tr.selected > th { box-shadow: inset 3px 0 var(--accent); }
.automation-history { margin-top: 0; }
.automation-table td, .automation-table th { vertical-align: top; overflow-wrap: anywhere; }
.automation-form { width: 100%; min-width: 0; max-width: 780px; }
.automation-form :is(form, .field, pre) { min-width: 0; max-width: 100%; overflow-wrap: anywhere; }
.automation-form pre, .automation-form pre code { white-space: pre-wrap; }
.automation-form > form, .automation-panel-body { padding: 22px; }
.automation-token {
  margin-bottom: 18px;
  border-color: color-mix(in srgb, var(--warning) 36%, var(--card-border));
  background:
    linear-gradient(90deg, var(--warning), color-mix(in srgb, var(--accent) 40%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    radial-gradient(ellipse 65% 110% at 0% 0%, color-mix(in srgb, var(--warning) 10%, transparent), transparent 72%),
    var(--surface-solid);
}
.automation-connect { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; }
.automation-connect dd { overflow-wrap: anywhere; }
.automation-setup { margin: 14px 0; padding: 12px 14px; border: 1px solid var(--line); border-radius: 12px; background: color-mix(in srgb, var(--surface-subtle) 52%, var(--surface-solid)); }
.automation-setup > summary { cursor: pointer; font-size: 13px; font-weight: 620; color: var(--accent); }
.automation-setup[open] > summary { margin-bottom: 10px; padding-bottom: 8px; border-bottom: 1px solid var(--line); }
.automation-form pre { padding: 14px; border: 1px solid var(--line); border-radius: 12px; background: var(--surface-subtle); white-space: pre-wrap; font-size: var(--type-caption); }

@media (max-width: 1320px) {
  .automation-workbench { grid-template-columns: minmax(0, 1fr) 280px; }
}
@media (max-width: 1099px) {
  .automation-workbench { grid-template-columns: minmax(0, 1fr); }
  .automation-context-rail { position: static; max-height: none; overflow: visible; grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 640px) {
  .automation-context-rail, .automation-connect { grid-template-columns: minmax(0, 1fr); }
}
</style>
