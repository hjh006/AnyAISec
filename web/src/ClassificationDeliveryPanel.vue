<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { ApiError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import type { ClassificationPublication } from './classification-workbench'
import {
  beginAsyncResourceLoad,
  classifyRequestFailure,
  completeAsyncResourceLoad,
  createAsyncResourceState,
  deliveryStatusLabels,
  failAsyncResourceLoad,
  operationsSeverityLabels,
  reconcileSelectedRecordId,
  resourceCountTag,
  securityEventCategoryLabels,
  securityEventRuleLabel,
  type AsyncResourceState,
  type EvidenceDeliveryRecord,
  type EvidenceDeliveryTarget,
  type OperationsPage,
  type OperationsSecurityEvent,
} from './security-operations'
import { useAnimatedNumber } from './useVisualEffects'
import { showToast } from './toast'
import Icon from './Icon.vue'

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const wsBase = workspacePath(props.workspace.slug)
const base = wsBase + '/classification'
const owner = computed(() => props.workspace.role === 'owner')
const editor = computed(() => ['owner', 'operator'].includes(props.workspace.role))

const targetsState = ref<AsyncResourceState<EvidenceDeliveryTarget>>(createAsyncResourceState())
const publicationsState = ref<AsyncResourceState<ClassificationPublication>>(createAsyncResourceState())
const securityEventsState = ref<AsyncResourceState<OperationsSecurityEvent>>(createAsyncResourceState())
const deliveriesState = ref<AsyncResourceState<EvidenceDeliveryRecord>>(createAsyncResourceState())

const targets = computed(() => targetsState.value.items)
const publications = computed(() => publicationsState.value.items)
const securityEvents = computed(() => securityEventsState.value.items)
const deliveries = computed(() => deliveriesState.value.items)

const dispatchMode = ref<'publication' | 'security_event'>('publication')
const targetId = ref('')
const publicationId = ref('')
const securityEventId = ref('')
const receiptKindFilter = ref<'all' | 'classification_publication' | 'security_event'>('all')
const receiptStatusFilter = ref<'all' | 'accepted' | 'pending' | 'failed'>('all')

const editing = ref<EvidenceDeliveryTarget>()
const form = reactive({ name: '', endpoint: '', enabled: true, autoEvents: false, minSeverity: 'high' })
const showForm = ref(false)
const token = ref('')
const showToken = ref(false)
const busy = ref(false)
const loading = computed(() =>
  [targetsState.value, publicationsState.value, securityEventsState.value, deliveriesState.value].some(s => s.status === 'loading'),
)
const error = ref('')
const notice = ref('')
const active = new AbortController()
let targetsRequest: AbortController | undefined
let publicationsRequest: AbortController | undefined
let securityEventsRequest: AbortController | undefined
let deliveriesRequest: AbortController | undefined

const enabledTargets = computed(() => targets.value.filter(t => t.enabled))
const autoEventTargets = computed(() => enabledTargets.value.filter(t => t.autoEvents))
const acceptedCount = computed(() => deliveries.value.filter(d => d.status === 'accepted').length)
const activeOrFailedCount = computed(() => deliveries.value.filter(d => ['queued', 'delivering', 'failed'].includes(d.status)).length)
const animEnabledTargets = useAnimatedNumber(computed(() => enabledTargets.value.length))
const animAutoTargets = useAnimatedNumber(computed(() => autoEventTargets.value.length))
const animAccepted = useAnimatedNumber(acceptedCount)
const animPendingOrFailed = useAnimatedNumber(activeOrFailedCount)

const targetsUnavailable = computed(() => !targetsState.value.loaded && ['error', 'session_expired'].includes(targetsState.value.status))
const deliveriesUnavailable = computed(() => !deliveriesState.value.loaded && ['error', 'session_expired'].includes(deliveriesState.value.status))
const targetsCountTag = computed(() => resourceCountTag(targetsState.value))
const publicationsCountTag = computed(() => resourceCountTag(publicationsState.value))
const securityEventsCountTag = computed(() => resourceCountTag(securityEventsState.value))

const selectedTargetEnabled = computed(() => Boolean(targets.value.find(t => String(t.id) === targetId.value)?.enabled))
const canDispatch = computed(() => {
  if (!editor.value || busy.value || !selectedTargetEnabled.value) return false
  return dispatchMode.value === 'publication' ? Boolean(publicationId.value) : Boolean(securityEventId.value)
})

const filteredDeliveries = computed(() => deliveries.value.filter(d => {
  const kind = d.resourceKind === 'security_event' ? 'security_event' : 'classification_publication'
  if (receiptKindFilter.value !== 'all' && kind !== receiptKindFilter.value) return false
  if (receiptStatusFilter.value === 'accepted' && d.status !== 'accepted') return false
  if (receiptStatusFilter.value === 'pending' && !['queued', 'delivering'].includes(d.status)) return false
  if (receiptStatusFilter.value === 'failed' && d.status !== 'failed') return false
  return true
}))

function failed(e: unknown) {
  if (active.signal.aborted) return
  if (e instanceof ApiError && e.status === 401) emit('sessionExpired')
  else error.value = describeError(e)
}

async function loadTargets() {
  targetsRequest?.abort()
  const pending = new AbortController()
  targetsRequest = pending
  targetsState.value = beginAsyncResourceLoad(targetsState.value)
  const requestId = targetsState.value.requestId
  try {
    const r = await request<{ items: EvidenceDeliveryTarget[] }>(base + '/delivery-targets', {
      signal: AbortSignal.any([active.signal, pending.signal]),
    })
    if (active.signal.aborted || pending.signal.aborted) return
    const items = r.items || []
    const completed = completeAsyncResourceLoad(targetsState.value, requestId, items)
    targetsState.value = completed.state
    if (completed.applied) targetId.value = reconcileSelectedRecordId(targetId.value, items)
  } catch (e) {
    if (active.signal.aborted || pending.signal.aborted) return
    const result = failAsyncResourceLoad(targetsState.value, requestId, classifyRequestFailure(e))
    targetsState.value = result.state
    if (result.sessionExpired) emit('sessionExpired')
  }
}

async function loadPublications() {
  publicationsRequest?.abort()
  const pending = new AbortController()
  publicationsRequest = pending
  publicationsState.value = beginAsyncResourceLoad(publicationsState.value)
  const requestId = publicationsState.value.requestId
  try {
    const r = await request<{ items: ClassificationPublication[] }>(base + '/publications', {
      signal: AbortSignal.any([active.signal, pending.signal]),
    })
    if (active.signal.aborted || pending.signal.aborted) return
    const items = (r.items || []).filter(item => item.status === 'published')
    const completed = completeAsyncResourceLoad(publicationsState.value, requestId, items)
    publicationsState.value = completed.state
    if (completed.applied) publicationId.value = reconcileSelectedRecordId(publicationId.value, items)
  } catch (e) {
    if (active.signal.aborted || pending.signal.aborted) return
    const result = failAsyncResourceLoad(publicationsState.value, requestId, classifyRequestFailure(e))
    publicationsState.value = result.state
    if (result.sessionExpired) emit('sessionExpired')
  }
}

async function loadSecurityEvents() {
  securityEventsRequest?.abort()
  const pending = new AbortController()
  securityEventsRequest = pending
  securityEventsState.value = beginAsyncResourceLoad(securityEventsState.value)
  const requestId = securityEventsState.value.requestId
  try {
    const r = await request<OperationsPage<OperationsSecurityEvent>>(wsBase + '/operations/events?limit=50', {
      signal: AbortSignal.any([active.signal, pending.signal]),
    })
    if (active.signal.aborted || pending.signal.aborted) return
    const items = r.items || []
    const completed = completeAsyncResourceLoad(securityEventsState.value, requestId, items)
    securityEventsState.value = completed.state
    if (completed.applied) securityEventId.value = reconcileSelectedRecordId(securityEventId.value, items)
  } catch (e) {
    if (active.signal.aborted || pending.signal.aborted) return
    const result = failAsyncResourceLoad(securityEventsState.value, requestId, classifyRequestFailure(e))
    securityEventsState.value = result.state
    if (result.sessionExpired) emit('sessionExpired')
  }
}

async function loadDeliveries() {
  deliveriesRequest?.abort()
  const pending = new AbortController()
  deliveriesRequest = pending
  deliveriesState.value = beginAsyncResourceLoad(deliveriesState.value)
  const requestId = deliveriesState.value.requestId
  try {
    const q = new URLSearchParams()
    if (targetId.value) q.set('targetId', targetId.value)
    if (dispatchMode.value === 'publication' && publicationId.value) q.set('publicationId', publicationId.value)
    const r = await request<{ items: EvidenceDeliveryRecord[] }>(base + '/deliveries?' + q, {
      signal: AbortSignal.any([active.signal, pending.signal]),
    })
    if (active.signal.aborted || pending.signal.aborted) return
    const completed = completeAsyncResourceLoad(deliveriesState.value, requestId, r.items || [])
    deliveriesState.value = completed.state
  } catch (e) {
    if (active.signal.aborted || pending.signal.aborted) return
    const result = failAsyncResourceLoad(deliveriesState.value, requestId, classifyRequestFailure(e))
    deliveriesState.value = result.state
    if (result.sessionExpired) emit('sessionExpired')
  }
}

async function load() {
  error.value = ''
  await Promise.all([
    loadTargets(),
    loadPublications(),
    loadSecurityEvents(),
    loadDeliveries(),
  ])
}

function edit(target?: EvidenceDeliveryTarget) {
  editing.value = target
  Object.assign(
    form,
    target
      ? { name: target.name, endpoint: target.endpoint, enabled: target.enabled, autoEvents: !!target.autoEvents, minSeverity: target.minSeverity || 'high' }
      : { name: '', endpoint: '', enabled: true, autoEvents: false, minSeverity: 'high' },
  )
  showForm.value = true
  token.value = ''
  showToken.value = false
}

async function save() {
  if (!owner.value || busy.value) return
  busy.value = true
  error.value = ''
  token.value = ''
  showToken.value = false
  try {
    const r = await request<{ target?: EvidenceDeliveryTarget; token?: string } & Partial<EvidenceDeliveryTarget>>(
      base + '/delivery-targets' + (editing.value ? '/' + editing.value.id : ''),
      { method: editing.value ? 'PUT' : 'POST', body: JSON.stringify({ ...form, revision: editing.value?.revision || 0 }), signal: active.signal },
    )
    token.value = r.token || ''
    showForm.value = false
    await load()
    notice.value = '交付目标已保存。配置客户侧执行器后，才会连接明确登记的接收地址。'
    showToast({ title: '交付目标已保存', tone: 'success' })
  } catch (e) {
    failed(e)
  } finally {
    busy.value = false
  }
}

async function rotate(target: EvidenceDeliveryTarget) {
  if (!owner.value || busy.value) return
  busy.value = true
  error.value = ''
  token.value = ''
  showToken.value = false
  try {
    const r = await request<{ token: string }>(base + '/delivery-targets/' + target.id + '/rotate', {
      method: 'POST',
      body: JSON.stringify({ revision: target.revision }),
      signal: active.signal,
    })
    token.value = r.token
    await load()
    notice.value = '令牌已更换，原令牌不再可用。请更新客户侧执行器。'
    showToast({ title: '目标令牌已轮换', tone: 'info' })
  } catch (e) {
    failed(e)
  } finally {
    busy.value = false
  }
}

async function send() {
  if (!canDispatch.value) return
  const mode = dispatchMode.value
  const submittedTargetId = Number(targetId.value)
  const submittedPublicationId = publicationId.value
  const submittedEventId = securityEventId.value
  busy.value = true
  error.value = ''
  try {
    if (mode === 'publication') {
      const receipt = await request<EvidenceDeliveryRecord>(base + '/publications/' + submittedPublicationId + '/deliveries', {
        method: 'POST',
        body: JSON.stringify({ targetId: submittedTargetId }),
        signal: active.signal,
      })
      if (active.signal.aborted) return
      const refId = receipt.publicationId ?? receipt.resourceId ?? submittedPublicationId
      notice.value = `已登记分类快照 #${refId} 的交付任务。排队不代表接收方已接收，请核对后续回执。`
      showToast({ title: `已提交分类快照 #${refId} 的交付任务`, tone: 'success' })
    } else {
      const receipt = await request<EvidenceDeliveryRecord>(wsBase + '/operations/events/' + submittedEventId + '/deliveries', {
        method: 'POST',
        body: JSON.stringify({ targetId: submittedTargetId }),
        signal: active.signal,
      })
      if (active.signal.aborted) return
      const refId = receipt.resourceId ?? submittedEventId
      receiptKindFilter.value = 'all'
      notice.value = `已登记安全事件 #${refId} 的交付任务。排队不代表接收方已确认送达，请核对客户侧执行器回执。`
      showToast({ title: `已提交安全事件 #${refId} 的交付任务`, tone: 'success' })
    }
    await loadDeliveries()
  } catch (e) {
    failed(e)
  } finally {
    if (!active.signal.aborted) busy.value = false
  }
}

async function copy() {
  try {
    await navigator.clipboard.writeText(token.value)
    notice.value = '一次性令牌已复制，请仅配置于受控客户侧执行器。'
    showToast({ title: '一次性令牌已复制', tone: 'success' })
  } catch {
    notice.value = '复制不可用，可临时显示后手动保存。'
  }
}

function switchDispatchMode(mode: 'publication' | 'security_event') {
  dispatchMode.value = mode
  void loadDeliveries()
}

onMounted(load)
onBeforeUnmount(() => {
  active.abort()
  targetsRequest?.abort()
  publicationsRequest?.abort()
  securityEventsRequest?.abort()
  deliveriesRequest?.abort()
  token.value = ''
  showToken.value = false
})
</script>

<template>
  <section class="delivery-panel" :aria-busy="loading || busy">
    <div class="panel-heading">
      <div>
        <h2>事件与分类结果投递</h2>
        <p>统一管理客户侧接收目标、冻结分类快照交付与安全事件手动/自动投递，完整保留摘要与接收回执。</p>
      </div>
      <div class="actions">
        <button class="button button-secondary" type="button" :disabled="busy || loading" @click="load"><Icon name="automation" />刷新</button>
        <button v-if="owner" class="button button-primary" type="button" @click="edit()"><Icon name="plus" />新增交付目标</button>
      </div>
    </div>

    <dl class="delivery-kpi-strip" aria-label="交付通道汇总">
      <div class="delivery-kpi glass-spotlight" data-tone="blue">
        <dt>已启用接收目标</dt>
        <dd v-if="targetsUnavailable">—</dd>
        <dd v-else>{{ animEnabledTargets.toLocaleString('zh-CN') }} <small>/ {{ targets.length }}</small></dd>
      </div>
      <div class="delivery-kpi glass-spotlight" data-tone="teal">
        <dt>自动事件订阅目标</dt>
        <dd v-if="targetsUnavailable">—</dd>
        <dd v-else>{{ animAutoTargets.toLocaleString('zh-CN') }}</dd>
      </div>
      <div class="delivery-kpi glass-spotlight" data-tone="good">
        <dt>接收方已确认回执</dt>
        <dd v-if="deliveriesUnavailable">—</dd>
        <dd v-else>{{ animAccepted.toLocaleString('zh-CN') }}</dd>
      </div>
      <div class="delivery-kpi glass-spotlight" :data-tone="activeOrFailedCount ? 'warn' : 'violet'">
        <dt>排队中 / 需重试</dt>
        <dd v-if="deliveriesUnavailable">—</dd>
        <dd v-else>{{ animPendingOrFailed.toLocaleString('zh-CN') }}</dd>
      </div>
    </dl>

    <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
    <p v-if="notice" class="message message-success" role="status">{{ notice }}</p>

    <aside v-if="token" class="panel delivery-form delivery-token-card">
      <h3>客户侧目标令牌 · 仅本次提供</h3>
      <input class="mono" :type="showToken ? 'text' : 'password'" :value="token" readonly spellcheck="false" aria-label="客户侧交付目标令牌">
      <p>仅配置到 classification-delivery-agent，不放入浏览器扩展或第三方页面。离开本页后会清除。</p>
      <div class="actions">
        <button class="button button-primary" type="button" @click="copy">复制令牌</button>
        <button class="button button-secondary" type="button" @click="showToken = !showToken">{{ showToken ? '隐藏' : '临时显示' }}</button>
        <button class="button button-secondary" type="button" @click="token = ''; showToken = false">已安全保存</button>
      </div>
    </aside>

    <form v-if="showForm" class="panel delivery-form" @submit.prevent="save">
      <h3>{{ editing ? '修订交付目标' : '新增交付目标' }}</h3>
      <div class="delivery-scope">
        <label>目标名称<input v-model="form.name" maxlength="120" required placeholder="例如 SOC Webhook 接收端"></label>
        <label>接收地址<input v-model="form.endpoint" class="mono" type="url" maxlength="1000" spellcheck="false" placeholder="https://已授权接收方/分类接口" required></label>
      </div>
      <p>允许 HTTPS 或本地回环 HTTP。客户侧执行器仍须显式配置相同接收地址，平台不直接探测任意内网地址。</p>
      <div class="delivery-form-checks">
        <label class="check"><input v-model="form.enabled" type="checkbox">启用此目标</label>
        <label class="check"><input v-model="form.autoEvents" type="checkbox">按以下等级将新安全事件自动加入此目标交付队列</label>
      </div>
      <label class="delivery-severity-field">自动事件最低等级
        <select v-model="form.minSeverity">
          <option value="low">低</option>
          <option value="medium">中</option>
          <option value="high">高</option>
          <option value="critical">严重</option>
        </select>
      </label>
      <p>企业接收方可再接 SOC、工单或通知渠道；平台只记录实际交付回执，不把排队视为邮件或消息送达。</p>
      <div class="actions">
        <button class="button button-secondary" type="button" @click="showForm = false">取消</button>
        <button class="button button-primary" type="submit" :disabled="busy">保存目标</button>
      </div>
    </form>

    <section class="panel">
      <div class="panel-heading">
        <div>
          <h3>已登记接收目标 · {{ targetsCountTag }}</h3>
          <p>支持分别配置自动事件订阅最低等级与一次性轮换执行器令牌。</p>
        </div>
      </div>
      <div v-if="targetsState.status === 'error'" class="delivery-inline-alert" role="alert">
        <p class="message message-error">{{ targetsState.loaded ? '刷新交付目标失败：' : '交付目标加载失败：' }}{{ targetsState.error }}{{ targetsState.loaded ? ' 当前显示上次加载结果。' : '' }}</p>
        <button class="button button-secondary" type="button" :disabled="busy" @click="loadTargets">重试加载目标</button>
      </div>
      <p v-else-if="targetsState.status === 'session_expired'" class="message message-error" role="alert">登录已失效，请重新登录。</p>
      <p v-if="!targets.length && (targetsState.status === 'idle' || targetsState.status === 'loading')" class="empty-state" role="status">正在加载已登记交付目标…</p>
      <p v-else-if="!targets.length && targetsState.status === 'ready'" class="empty-state">尚未登记交付目标。需要由负责人配置接收地址和客户侧执行器。</p>
      <div v-else-if="targets.length" class="table-wrap table-scroll" role="region" tabindex="0" aria-label="已登记交付目标">
        <table class="data-table delivery-targets-table">
          <thead>
            <tr>
              <th scope="col">目标</th>
              <th scope="col">地址</th>
              <th scope="col">状态 / 自动事件订阅</th>
              <th scope="col" class="table-actions">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="target in targets" :key="target.id" :class="{ 'is-selected': showForm && editing?.id === target.id }">
              <th scope="row">{{ target.name }}<small class="mono">目标 #{{ target.id }}</small></th>
              <td class="mono">{{ target.endpoint }}</td>
              <td>
                <span class="badge" :class="target.enabled ? 'status-verified' : 'status-draft'">{{ target.enabled ? '已启用' : '已暂停' }} · v{{ target.revision }}</span>
                <small>{{ target.autoEvents ? '自动订阅安全事件 ≥ ' + (operationsSeverityLabels[target.minSeverity || ''] || target.minSeverity || '高') : '仅手动交付' }}</small>
              </td>
              <td class="table-actions">
                <template v-if="owner">
                  <button class="button button-secondary" type="button" :disabled="busy" @click="edit(target)">修订</button>
                  <button class="button button-secondary" type="button" :disabled="busy" @click="rotate(target)">更换令牌</button>
                </template>
                <span v-else class="table-secondary">只读</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <section class="panel delivery-form">
      <div class="delivery-dispatch-head">
        <div>
          <h3>提交交付与核对接收回执</h3>
          <p>支持手动投递冻结分类快照或将任意安全事件推送至已启用接收方，也可重试失败任务。</p>
        </div>
        <div class="delivery-segmented" role="group" aria-label="选择投递内容类型">
          <button type="button" :aria-pressed="dispatchMode === 'publication'" @click="switchDispatchMode('publication')">
            已发布分类快照（{{ publicationsCountTag }}）
          </button>
          <button type="button" :aria-pressed="dispatchMode === 'security_event'" @click="switchDispatchMode('security_event')">
            安全事件信号（{{ securityEventsCountTag }}）
          </button>
        </div>
      </div>

      <div v-if="securityEventsState.status === 'error'" class="delivery-inline-alert" role="alert">
        <p class="message message-error">{{ securityEventsState.loaded ? '刷新安全事件列表失败：' : '安全事件列表加载失败：' }}{{ securityEventsState.error }}{{ securityEventsState.loaded ? ' 当前显示上次加载结果。' : '' }}</p>
        <button class="button button-secondary" type="button" :disabled="busy" @click="loadSecurityEvents">重试加载安全事件</button>
      </div>
      <p v-else-if="securityEventsState.status === 'session_expired'" class="message message-error" role="alert">登录已失效，请重新登录。</p>

      <div v-if="publicationsState.status === 'error'" class="delivery-inline-alert" role="alert">
        <p class="message message-error">{{ publicationsState.loaded ? '刷新分类快照列表失败：' : '分类快照列表加载失败：' }}{{ publicationsState.error }}{{ publicationsState.loaded ? ' 当前显示上次加载结果。' : '' }}</p>
        <button class="button button-secondary" type="button" :disabled="busy" @click="loadPublications">重试加载分类快照</button>
      </div>
      <p v-else-if="publicationsState.status === 'session_expired'" class="message message-error" role="alert">登录已失效，请重新登录。</p>

      <div class="delivery-scope">
        <label v-if="dispatchMode === 'publication'">已发布分类快照
          <select v-model="publicationId" :disabled="!publications.length && publicationsState.status !== 'ready'" @change="loadDeliveries">
            <option value="">{{ !publications.length && publicationsState.status === 'error' ? '分类快照列表加载失败，请重试' : !publications.length && publicationsState.status === 'session_expired' ? '登录已失效，请重新登录' : !publications.length && (publicationsState.status === 'idle' || publicationsState.status === 'loading') ? '正在加载已发布快照…' : !publications.length ? '当前暂无已发布快照' : '请选择已发布快照' }}</option>
            <option v-for="p in publications" :key="p.id" :value="String(p.id)">{{ p.title }} · #{{ p.id }} · {{ p.itemCount }} 项</option>
          </select>
        </label>
        <label v-else>安全事件信号
          <select v-model="securityEventId" :disabled="!securityEvents.length && securityEventsState.status !== 'ready'">
            <option value="">{{ !securityEvents.length && securityEventsState.status === 'error' ? '安全事件列表加载失败，请重试' : !securityEvents.length && securityEventsState.status === 'session_expired' ? '登录已失效，请重新登录' : !securityEvents.length && (securityEventsState.status === 'idle' || securityEventsState.status === 'loading') ? '正在加载安全事件…' : !securityEvents.length ? '当前暂无可推送的安全事件' : '请选择要推送的安全事件' }}</option>
            <option v-for="ev in securityEvents" :key="ev.id" :value="String(ev.id)">
              #{{ ev.id }} · [{{ operationsSeverityLabels[ev.severity] || ev.severity }}] {{ securityEventRuleLabel(ev.rule) }} · {{ securityEventCategoryLabels[ev.category] || ev.category }} · {{ formatDate(ev.observedAt) }}
            </option>
          </select>
        </label>
        <label>已登记接收方
          <select v-model="targetId" :disabled="!targets.length && targetsState.status !== 'ready'" @change="loadDeliveries">
            <option value="">{{ !targets.length && targetsState.status === 'error' ? '接收方列表加载失败，请重试' : !targets.length && targetsState.status === 'session_expired' ? '登录已失效，请重新登录' : !targets.length && (targetsState.status === 'idle' || targetsState.status === 'loading') ? '正在加载接收方…' : !targets.length ? '尚未登记接收方' : '请选择接收方' }}</option>
            <option v-for="t in targets" :key="t.id" :value="String(t.id)">{{ t.name }}{{ t.enabled ? '' : '（已暂停）' }}</option>
          </select>
        </label>
      </div>

      <div class="delivery-dispatch-bar">
        <button class="button button-primary" type="button" :disabled="!canDispatch" @click="send">
          {{ dispatchMode === 'publication' ? '提交分类快照交付 / 重试' : '推送安全事件至接收方 / 重试' }}
        </button>
        <span class="delivery-dispatch-note">同一对象与接收方幂等。接收回执仅证明接收方确认了相同摘要，不代表下游系统已写入标签或完成处置。</span>
      </div>

      <div class="delivery-receipt-filters">
        <div class="delivery-segmented" role="group" aria-label="按对象类型筛选回执">
          <button type="button" :aria-pressed="receiptKindFilter === 'all'" @click="receiptKindFilter = 'all'">全部 {{ deliveriesUnavailable ? '—' : deliveries.length }}</button>
          <button type="button" :aria-pressed="receiptKindFilter === 'classification_publication'" @click="receiptKindFilter = 'classification_publication'">分类快照</button>
          <button type="button" :aria-pressed="receiptKindFilter === 'security_event'" @click="receiptKindFilter = 'security_event'">安全事件</button>
        </div>
        <div class="delivery-segmented" role="group" aria-label="按状态筛选回执">
          <button type="button" :aria-pressed="receiptStatusFilter === 'all'" @click="receiptStatusFilter = 'all'">全部状态</button>
          <button type="button" :aria-pressed="receiptStatusFilter === 'accepted'" @click="receiptStatusFilter = 'accepted'">已确认</button>
          <button type="button" :aria-pressed="receiptStatusFilter === 'pending'" @click="receiptStatusFilter = 'pending'">排队 / 交付中</button>
          <button type="button" :aria-pressed="receiptStatusFilter === 'failed'" @click="receiptStatusFilter = 'failed'">失败</button>
        </div>
      </div>

      <div v-if="deliveriesState.status === 'error'" class="delivery-inline-alert" role="alert">
        <p class="message message-error">{{ deliveriesState.loaded ? '刷新交付回执失败：' : '交付回执加载失败：' }}{{ deliveriesState.error }}{{ deliveriesState.loaded ? ' 当前显示上次加载结果。' : '' }}</p>
        <button class="button button-secondary" type="button" :disabled="busy" @click="loadDeliveries">重试加载回执</button>
      </div>
      <p v-else-if="deliveriesState.status === 'session_expired'" class="message message-error" role="alert">登录已失效，请重新登录。</p>

      <p v-if="!filteredDeliveries.length && (deliveriesState.status === 'idle' || deliveriesState.status === 'loading')" class="empty-state" role="status">正在加载交付任务与接收回执…</p>
      <p v-else-if="!filteredDeliveries.length && deliveriesState.status === 'ready'" class="empty-state">当前筛选范围没有交付任务。</p>
      <div v-else-if="filteredDeliveries.length" class="table-wrap table-scroll" role="region" tabindex="0" aria-label="交付任务与接收回执">
        <table class="data-table delivery-runs-table">
          <thead>
            <tr>
              <th scope="col">任务 / 对象</th>
              <th scope="col">接收方</th>
              <th scope="col">实际状态</th>
              <th scope="col">摘要 / 回执引用</th>
              <th scope="col" class="table-date">时间</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="d in filteredDeliveries" :key="d.id">
              <th scope="row">
                <span class="mono">#{{ d.id }}</span>
                <small>{{ d.resourceKind === 'security_event' ? '安全事件 #' + d.resourceId : '分类快照 #' + (d.publicationId || d.resourceId) }}</small>
              </th>
              <td>{{ d.targetName }}</td>
              <td>
                <span class="badge" :class="d.status === 'accepted' ? 'status-verified' : d.status === 'failed' ? 'status-critical' : d.status === 'cancelled' ? 'status-draft' : 'status-in_review'">
                  {{ deliveryStatusLabels[d.status] || d.status }}
                </span>
                <small>尝试 {{ (d.attempts ?? 0).toLocaleString('zh-CN') }} 次{{ d.errorCode ? ' · ' + d.errorCode : '' }}</small>
              </td>
              <td>
                <small class="mono">摘要 {{ d.payloadDigest }}</small>
                <span class="mono">{{ d.remoteRef || '尚无接收方引用' }}</span>
              </td>
              <td class="table-date">
                {{ formatDate(d.createdAt) }}
                <small v-if="d.deliveredAt">回执 {{ formatDate(d.deliveredAt) }}</small>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </section>
</template>

<style scoped>
.delivery-panel { display: grid; gap: 18px; min-width: 0; }
.delivery-panel > .panel-heading { padding: 0; }
.delivery-panel h2 { font-size: 19px; letter-spacing: -0.022em; }
.delivery-panel h3 { font-size: 15.5px; letter-spacing: -0.015em; margin: 0; }
.delivery-panel p:not(.message):not(.empty-state) { font-size: var(--type-caption); color: var(--secondary); line-height: 1.75; max-width: 78ch; margin: 0; }

.delivery-kpi-strip {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 14px;
  margin: 0;
}
.delivery-kpi {
  padding: 16px 18px;
  border-radius: 14px;
  border: 1px solid var(--card-border);
  background:
    linear-gradient(90deg, var(--accent), transparent) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    var(--surface-solid);
  box-shadow: var(--card-specular), var(--card-shadow);
  transition: transform 180ms var(--ease-apple), border-color 180ms var(--ease-apple), box-shadow 200ms var(--ease-apple);
}
.delivery-kpi[data-tone="teal"] {
  background:
    linear-gradient(90deg, var(--teal), transparent) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    radial-gradient(ellipse 80% 100% at 0% 0%, color-mix(in srgb, var(--teal) 9%, transparent), transparent 70%),
    var(--surface-solid);
}
.delivery-kpi[data-tone="good"] {
  background:
    linear-gradient(90deg, var(--state-good), transparent) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    radial-gradient(ellipse 80% 100% at 0% 0%, color-mix(in srgb, var(--state-good) 9%, transparent), transparent 70%),
    var(--surface-solid);
}
.delivery-kpi[data-tone="warn"] {
  background:
    linear-gradient(90deg, var(--state-warn), transparent) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    radial-gradient(ellipse 80% 100% at 0% 0%, color-mix(in srgb, var(--state-warn) 10%, transparent), transparent 70%),
    var(--surface-solid);
}
.delivery-kpi[data-tone="violet"] {
  background:
    linear-gradient(90deg, var(--violet), transparent) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    radial-gradient(ellipse 80% 100% at 0% 0%, color-mix(in srgb, var(--violet) 9%, transparent), transparent 70%),
    var(--surface-solid);
}
.delivery-kpi:hover { transform: translateY(-2px); border-color: var(--spot-border); box-shadow: var(--card-specular), var(--card-shadow-hover); }
.delivery-kpi dt { font-size: 12.5px; font-weight: 580; color: var(--secondary); }
.delivery-kpi dd { margin: 8px 0 0; font-size: 26px; font-weight: 710; letter-spacing: -0.028em; font-variant-numeric: tabular-nums; color: var(--ink); line-height: 1.15; }
.delivery-kpi dd small { display: inline; font-size: 14px; font-weight: 520; margin: 0; }

.delivery-form { padding: 20px 22px; display: grid; gap: 16px; }
.delivery-form > .empty-state { margin: 2px 0 0; }
.delivery-inline-alert { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 10px 14px; }
.delivery-inline-alert .message { flex: 1 1 280px; margin: 0; }
.delivery-panel > .panel:not(.delivery-form) > .delivery-inline-alert,
.delivery-panel > .panel:not(.delivery-form) > .message { margin: 0 20px 16px; }
.delivery-token-card {
  border-color: color-mix(in srgb, var(--state-warn) 38%, var(--card-border));
  background:
    linear-gradient(90deg, var(--state-warn), color-mix(in srgb, var(--accent) 40%, transparent)) top 0 left 18px / calc(100% - 36px) 2px no-repeat,
    radial-gradient(ellipse 65% 110% at 0% 0%, color-mix(in srgb, var(--state-warn) 10%, transparent), transparent 72%),
    var(--surface-solid);
  box-shadow: var(--card-specular), var(--card-shadow);
}
.delivery-token-card input { font-family: var(--mono); letter-spacing: 0.02em; }
.delivery-form label { display: grid; gap: 7px; font-size: var(--type-meta); font-weight: 600; min-width: 0; }
.delivery-form input:not([type=checkbox]), .delivery-form select { min-width: 0; max-width: 100%; }
.delivery-form-checks { display: flex; flex-wrap: wrap; gap: 12px 24px; }
.delivery-form .check { display: flex; align-items: center; gap: 8px; font-weight: 500; cursor: pointer; }
.delivery-severity-field { max-width: 240px; }
.delivery-scope { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 15px; }

.delivery-dispatch-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px 18px;
}
.delivery-dispatch-head p { margin-top: 4px; }

.delivery-segmented {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 3px;
  padding: 4px;
  border-radius: 12px;
  border: 1px solid var(--card-border);
  background: color-mix(in srgb, var(--surface-subtle) 70%, var(--surface-solid));
}
.delivery-segmented button {
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--secondary);
  padding: 6px 12px;
  min-height: 32px;
  font: inherit;
  font-size: 12.5px;
  font-weight: 590;
  cursor: pointer;
  transition: color 150ms var(--ease-apple), background-color 150ms var(--ease-apple), box-shadow 150ms var(--ease-apple);
}
.delivery-segmented button:hover { color: var(--ink); }
.delivery-segmented button[aria-pressed="true"] {
  background: var(--surface-elevated);
  color: var(--accent);
  font-weight: 650;
  box-shadow: 0 1px 4px rgba(15, 30, 52, 0.16), var(--card-specular);
}

.delivery-dispatch-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px 16px;
}
.delivery-dispatch-note { font-size: var(--type-caption); color: var(--secondary); line-height: 1.6; }

.delivery-receipt-filters {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding-top: 6px;
  border-top: 1px solid var(--line);
}

.delivery-panel .data-table { min-width: 720px; table-layout: fixed; }
.delivery-targets-table th:first-child { width: 20%; }
.delivery-targets-table th:nth-child(2) { width: 32%; }
.delivery-targets-table th:nth-child(3) { width: 24%; }
.delivery-targets-table th:last-child { width: 24%; }
.delivery-runs-table th:first-child { width: 17%; }
.delivery-runs-table th:nth-child(2) { width: 16%; }
.delivery-runs-table th:nth-child(3) { width: 20%; }
.delivery-runs-table th:nth-child(4) { width: 28%; }
.delivery-runs-table th:last-child { width: 19%; }
.delivery-panel .data-table :is(th, td) { font-size: var(--type-caption); vertical-align: top; overflow-wrap: anywhere; }
.delivery-panel small { display: block; font-size: var(--type-caption); font-weight: 400; color: var(--secondary); margin-top: 5px; }
.actions { display: flex; flex-wrap: wrap; gap: 8px; justify-content: flex-end; }
@media (max-width: 1000px) { .delivery-kpi-strip { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@media (max-width: 800px) { .delivery-scope { grid-template-columns: minmax(0, 1fr); } }
</style>
