<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError, describeError, formatDate, request, roleLabels, workspacePath, type Workspace } from './api'
import { showToast } from './toast'
import DefenseDialog from './DefenseDialog.vue'
import Icon from './Icon.vue'
import './ai-defense.css'

interface Organization {
  name: string; home: boolean; paused: boolean; suspended: boolean; revision: number
  plan: 'standard' | 'enterprise' | 'custom'; region: string
  workspaceLimit: number; nodeLimit: number; modelLimit: number; observationLimit: number; gatewayLimit: number
  usage?: { workspaces: number; nodes: number; models: number; observations: number; gatewayCalls: number; resetsAt: string }
  workspaces: Workspace[]
  storage: { receipts: number; inline: number; bodies: number; shared: number }
}
interface Registration {
  id: number; revision: number; name: string; purpose: 'gateway' | 'audit'
  createdAt: string; expiresAt: string; lastUsedAt?: string; currentUsedAt?: string
  heartbeatAt?: string; graceUntil?: string; revokedAt?: string; status: string
  version?: string; failures?: number; expiresSoon?: boolean
}
interface Directory {
  items: Registration[]; legacyAllowed: boolean; legacyConfigured: boolean; revision: number; nextCursor?: number
}
interface Issued { node: Pick<Registration, 'id' | 'revision' | 'expiresAt' | 'graceUntil'>; token: string }
type Action = 'register' | 'rotate' | 'revoke' | 'legacy' | 'create' | 'rename' | 'pause'

const props = defineProps<{ workspace: Workspace; tab: string }>()
const emit = defineEmits<{ 'session-expired': []; created: [workspace: Workspace] }>()
const slug = encodeURIComponent(props.workspace.slug)
const base = workspacePath(props.workspace.slug) + '/tenant'
const href = `#/${slug}/tenant`
const org = ref<Organization>()
const directory = ref<Directory>()
const history = ref<number[]>([])
const filter = ref({ q: '', state: '' })
const applied = ref({ ...filter.value })
const filtered = computed(() => !!(applied.value.q || applied.value.state))
const checkedAt = ref('')
const loading = ref(false)
const error = ref('')
const busy = ref(false)
const action = ref<Action>()
const selected = ref<Registration>()
const draft = ref({ name: '', slug: '', purpose: 'gateway', days: 90, grace: 10 })
const warning = ref('')
const issued = ref<Issued>()
const showKey = ref(false)
const copyMessage = ref('')
const secretHeading = ref<HTMLElement>()
const tabs = [['', '节点管理'], ['workspaces', '工作区与配额'], ['storage', '采集存储']] as const
const page = computed(() => tabs.find(([key]) => key === props.tab)?.[0] || '')
const status: Record<string, string> = { healthy: '正常', open: '熔断', degraded: '降级', stale: '心跳超时', pending: '待接入', active: '已接入', expired: '已过期', revoked: '已吊销' }
const plan = { standard: '标准版', enterprise: '企业版', custom: '定制版' }
const titles = computed(() => ({
  register: '注册节点', rotate: '轮换凭据', revoke: '吊销节点', legacy: directory.value?.legacyAllowed ? '停用旧凭据' : '重新启用旧凭据',
  create: '新建工作区', rename: '修改组织名称', pause: org.value?.paused ? '恢复新任务' : '暂停新任务',
}))
const full = computed(() => !!org.value?.usage && org.value.usage.nodes >= org.value.nodeLimit)
const limits = computed(() => {
  const o = org.value
  if (!o) return []
  return [
    { label: '工作区', value: o.usage?.workspaces, cap: o.workspaceLimit },
    { label: '有效节点', value: o.usage?.nodes, cap: o.nodeLimit },
    { label: '分类模型并发', value: o.usage?.models, cap: o.modelLimit },
    { label: '本小时观测', value: o.usage?.observations, cap: o.observationLimit },
    { label: '本小时网关请求', value: o.usage?.gatewayCalls, cap: o.gatewayLimit },
  ]
})
const storage = computed(() => {
  const s = org.value?.storage
  return s ? [
    { label: '历史内联记录', value: s.inline, color: 'var(--secondary)' },
    { label: '独立正文', value: s.bodies, color: 'var(--accent)' },
    { label: '复用次数', value: s.shared, color: 'var(--state-good)' },
  ] : []
})
const number = (n: number) => n.toLocaleString('zh-CN')
const lifetime = new AbortController()
function message(cause: unknown) {
  if (cause instanceof ApiError && cause.status === 401) emit('session-expired')
  return describeError(cause)
}
async function load(cursors = history.value, query = applied.value, nodesOnly = false) {
  if (loading.value || props.workspace.role !== 'owner') return
  loading.value = true
  error.value = ''
  const before = cursors.at(-1)
  const params = new URLSearchParams()
  if (before) params.set('before', String(before))
  if (query.q) params.set('q', query.q)
  if (query.state) params.set('state', query.state)
  const options = { signal: lifetime.signal, cache: 'no-store' } as const
  try {
    const [account, list] = await Promise.all([
      nodesOnly && org.value ? org.value : request<Organization>(base, options),
      request<Directory>(base + '/nodes' + (params.size ? '?' + params : ''), options),
    ])
    if (lifetime.signal.aborted) return
    org.value = account
    directory.value = list
    history.value = cursors
    filter.value = { ...query }
    applied.value = { ...query }
    checkedAt.value = formatDate(new Date().toISOString(), true).slice(11)
  } catch (cause) {
    if (lifetime.signal.aborted) return
    error.value = message(cause)
    if (cause instanceof ApiError && [401, 403, 404].includes(cause.status)) {
      org.value = undefined
      directory.value = undefined
      dismiss()
    }
  } finally { loading.value = false }
}

function open(kind: Action, node?: Registration) {
  if (!org.value || !directory.value || busy.value || loading.value || error.value) return
  selected.value = node
  draft.value = { name: node?.name ?? (kind === 'rename' ? org.value.name : ''), slug: '', purpose: node?.purpose || 'gateway', days: 90, grace: node?.status === 'expired' ? 0 : 10 }
  action.value = kind
  warning.value = ''
}

function dismiss() {
  issued.value = undefined
  showKey.value = false
  copyMessage.value = ''
  selected.value = undefined
  action.value = undefined
}
async function copy() {
  if (!issued.value) return
  try {
    await navigator.clipboard.writeText(issued.value.token)
    copyMessage.value = '已复制。写入私密文件后请清空剪贴板。'
  } catch { copyMessage.value = '浏览器无法自动复制。请点「显示凭据」手动复制。' }
}

async function submit() {
  const o = org.value, list = directory.value, op = action.value, row = selected.value
  if (!o || !list || !op || issued.value || busy.value) return
  const { name, slug, purpose, days, grace } = draft.value
  const write = <T,>(path: string, payload: object, method = 'POST') =>
    request<T>(base + path, { method, body: JSON.stringify(payload), signal: lifetime.signal })
  busy.value = true
  warning.value = ''
  try {
    if (op === 'register' || op === 'rotate') {
      const result = row ? await write<Issued>(`/nodes/${row.id}/rotate`, { expectedRevision: row.revision, days, graceMinutes: grace })
        : await write<Issued>('/nodes', { name, purpose, days })
      if (lifetime.signal.aborted) return
      issued.value = result
      await nextTick()
      secretHeading.value?.focus()
    } else {
      if (op === 'create') {
        const created = await write<Workspace>('/workspaces', { expectedRevision: o.revision, slug, name })
        if (!lifetime.signal.aborted) emit('created', created)
      } else if (op === 'revoke' && row) {
        await write(`/nodes/${row.id}/revoke`, { expectedRevision: row.revision })
      } else if (op === 'legacy') {
        await write('/legacy-access', { expectedRevision: list.revision, enabled: !list.legacyAllowed }, 'PUT')
      } else if (op === 'pause' || op === 'rename') {
        await write('', { expectedRevision: o.revision, name: op === 'rename' ? name : o.name, paused: op === 'pause' ? !o.paused : o.paused }, 'PUT')
      }
      if (lifetime.signal.aborted) return
      showToast({ title: op === 'create' ? '工作区已创建' : '设置已更新', tone: 'success' })
      dismiss()
    }
    if (op === 'register') void load([], { q: '', state: '' })
    else void load()
  } catch (cause) {
    if (lifetime.signal.aborted) return
    warning.value = message(cause)
    if (!(cause instanceof ApiError)) warning.value += ' 请先刷新核对结果。如果未能保存新凭据，请轮换后再接入。'
  } finally { busy.value = false }
}

function forgetKey() { if (issued.value) dismiss() }
watch(page, forgetKey)
onMounted(() => {
  void load()
  window.addEventListener('pagehide', forgetKey)
})
onBeforeUnmount(() => {
  lifetime.abort()
  window.removeEventListener('pagehide', forgetKey)
  dismiss()
})
</script>

<template>
  <div class="ad-center tc">
    <p v-if="workspace.role !== 'owner'" class="ad-note">仅工作区负责人可以管理组织与节点。</p>
    <template v-else>
      <header class="ad-heading">
        <div class="ad-brand">
          <svg class="tc-symbol" viewBox="0 0 60 60" fill="none" aria-hidden="true">
            <rect x="1" y="1" width="58" height="58" rx="16" fill="currentColor" opacity=".08"/>
            <path d="M30 22v9m-14 6v-6h28v6" stroke="currentColor" stroke-width="2.5" stroke-linejoin="round"/>
            <rect x="20" y="10" width="20" height="14" rx="4" fill="currentColor"/>
            <path d="M25 17h10" stroke="white" stroke-width="2.6" stroke-linecap="round"/>
            <rect x="9" y="36" width="14" height="12" rx="4" fill="#0fa999"/>
            <rect x="37" y="36" width="14" height="12" rx="4" fill="currentColor"/>
          </svg>
          <div><h1>组织与节点</h1>
            <div class="ad-caption" v-if="org">
              <strong>{{ org.name }}</strong><span>{{ plan[org.plan] }}</span>
              <span v-if="org.region">区域标记 {{ org.region }}</span>
              <span class="ad-dot" :data-tone="org.paused ? 'warn' : 'good'">{{ org.paused ? '新任务已暂停' : '正常接入' }}</span>
            </div>
          </div>
        </div>
        <div class="ad-actions">
          <button class="ad-button" v-if="org?.home && !org.suspended" :disabled="busy || loading || !!error" @click="open('rename')">修改组织名称</button>
          <button class="ad-button" :disabled="busy || loading" @click="load()">{{ loading ? '刷新中…' : '刷新' }}</button>
        </div>
      </header>
      <p v-if="error" role="alert" class="ad-banner">{{ error }}{{ org ? ' 当前显示上次的数据，请刷新后再操作。' : '' }}</p>
      <p v-if="!org && loading" role="status">正在读取组织与节点…</p>
      <template v-if="org && directory">
        <div v-if="org.paused" class="ad-banner" role="status">
          <span>{{ org.suspended ? '平台已暂停组织接入，请联系平台管理员。' : '全组织暂停新增网关授权、模型识别和发现任务领取。' }}已有回执与告警仍可处理。</span>
          <button v-if="org.home && !org.suspended" class="ad-link" :disabled="!!error || loading" @click="open('pause')">恢复新任务</button>
        </div>
        <dl v-if="org.usage" class="ad-panel tc-meters">
          <div v-for="item in limits" :key="item.label" :class="{ 'tc-capped': !!item.cap && item.value! >= item.cap }">
            <dt>{{ item.label }}</dt>
            <dd><b>{{ number(item.value!) }}</b><span v-if="item.cap">/ {{ number(item.cap) }}</span><span v-else>按业务限额</span></dd>
            <i v-if="item.cap" aria-hidden="true"><span :style="{ width: Math.min(100, item.value! / item.cap * 100) + '%' }"></span></i>
          </div>
        </dl>
        <nav class="ad-tabs" aria-label="组织管理">
          <a v-for="[id, title] in tabs" :key="id" :aria-current="page === id ? 'page' : undefined" :href="href + (id ? '?tab=' + id : '')">{{ title }}</a>
        </nav>

        <template v-if="page === ''">
          <section class="ad-panel">
            <div class="ad-panel-head">
              <div><h2>节点凭据</h2><p>仅管理「{{ workspace.name }}」的网关和审计导出节点。{{ checkedAt }} 更新 · 北京时间</p></div>
              <div class="ad-actions">
                <a class="ad-link" :href="`#/${slug}/ai-gateway?tab=nodes`">查看网关心跳 <Icon name="arrow"/></a>
                <button class="ad-button ad-primary" :disabled="loading || !!error || org.paused || full" @click="open('register')"><Icon name="plus"/>注册节点</button>
              </div>
            </div>
            <p v-if="full" class="ad-banner">组织的有效节点已达上限。请先吊销闲置的凭据或联系平台管理员调整配额。</p>
            <form v-if="directory.items.length || filtered || history.length" class="tc-filters" role="search" aria-label="查找节点"
                  @submit.prevent="load([], { ...filter }, true)">
              <input aria-label="搜索节点名称" type="search" placeholder="搜索节点名称" v-model.trim="filter.q" maxlength="64" :disabled="loading"/>
              <select aria-label="节点状态" v-model="filter.state" :disabled="loading" @change="load([], { ...filter }, true)">
                <option value="">全部状态</option><option value="valid">凭据有效</option><option value="pending">待接入</option>
                <option value="attention">异常或已过期</option><option value="expiring">7 天内到期</option><option value="revoked">已吊销</option>
              </select>
              <button class="ad-button" :disabled="loading">查询</button>
              <button v-if="filtered" class="ad-link" type="button" :disabled="loading" @click="load([], { q: '', state: '' }, true)">清除筛选</button>
            </form>
            <div v-if="!directory.items.length" class="ad-empty">
              <template v-if="filtered || history.length"><Icon name="search"/><strong>当前没有匹配的节点</strong><p>可以清除筛选条件，或刷新后查看最新状态。</p></template>
              <template v-else>
                <Icon name="api-security"/><strong>当前工作区还没有注册节点</strong>
                <p>为每个节点单独签发凭据，方便核对连接状态、轮换和吊销。使用旧凭据的网关可在「网关心跳」查看。</p>
              </template>
            </div>
            <div v-else class="tc-list" role="table" aria-label="节点凭据">
              <div class="tc-row tc-head" role="row">
                <div role="columnheader">节点与用途</div><div role="columnheader">连接状态</div>
                <div role="columnheader">凭据使用</div><div role="columnheader">到期时间</div><div role="columnheader">操作</div>
              </div>
              <div v-for="node in directory.items" :key="node.id" class="tc-row" role="row">
                <div role="rowheader"><strong>{{ node.name }}</strong>
                  <small>{{ node.purpose === 'gateway' ? 'AI 网关' : '审计导出' }} · 凭据 v{{ node.revision }}</small>
                  <small v-if="node.version">{{ node.version }}</small>
                </div>
                <div role="cell">
                  <span class="ad-dot" :data-tone="['active','healthy'].includes(node.status) ? 'good' : node.status === 'revoked' ? 'off' : 'warn'">
                    {{ status[node.status] || node.status }}
                  </span>
                  <small v-if="node.heartbeatAt">心跳 {{ formatDate(node.heartbeatAt) }}</small>
                  <small v-else-if="!node.revokedAt">{{ node.purpose === 'gateway' ? '未收到心跳' : '按导出请求更新' }}</small>
                  <small v-if="node.failures && !node.revokedAt" class="tc-warning">失败 {{ node.failures }} 次</small>
                </div>
                <div role="cell"><span>{{ node.revokedAt || node.status === 'expired' ? '凭据已失效' : node.currentUsedAt ? '当前凭据已使用' : '当前凭据未使用' }}</span>
                  <small>{{ node.lastUsedAt ? '最近 ' + formatDate(node.lastUsedAt) : '暂无请求' }}</small>
                </div>
                <div role="cell"><time :datetime="node.expiresAt" class="tc-expiry">{{ formatDate(node.expiresAt) }}</time>
                  <small v-if="node.expiresSoon" class="tc-warning">7 天内到期</small>
                  <small v-if="node.graceUntil" class="tc-warning">旧凭据至 {{ formatDate(node.graceUntil, true) }}</small>
                  <small v-else-if="node.revokedAt">吊销于 {{ formatDate(node.revokedAt) }}</small>
                </div>
                <div role="cell" class="ad-actions">
                  <template v-if="!node.revokedAt">
                    <button class="ad-link" :aria-label="'轮换 ' + node.name" :disabled="loading || !!error || (node.status === 'expired' && (org.paused || full))" @click="open('rotate',node)">轮换</button>
                    <button class="ad-link ad-destructive" :aria-label="'吊销 ' + node.name" :disabled="loading || !!error" @click="open('revoke',node)">吊销</button>
                  </template>
                  <small v-else>只读</small>
                </div>
              </div>
            </div>
            <div v-if="history.length || directory.nextCursor" class="ad-pager">
              <span>第 {{ history.length + 1 }} 页 · 本页 {{ directory.items.length }} 个节点</span>
              <div class="ad-actions">
                <button class="ad-button" :disabled="!history.length || loading" @click="load(history.slice(0,-1), applied, true)">上一页</button>
                <button class="ad-button" :disabled="!directory.nextCursor || loading" @click="load([...history, directory.nextCursor!], applied, true)">下一页</button>
              </div>
            </div>
          </section>
          <section class="ad-panel ad-panel-head">
            <div><h2>旧版网关接入</h2>
              <p v-if="!directory.legacyConfigured">当前工作区没有配置旧版共享凭据。新节点可直接使用独立凭据。</p>
              <p v-else-if="directory.legacyAllowed">旧版共享凭据仍然有效。请先更换每个网关和审计导出端的凭据，确认新凭据已使用，再停用旧版接入。</p>
              <p v-else>已停用旧版共享凭据，原配置仍保留。</p>
            </div>
            <button class="ad-button" v-if="directory.legacyConfigured" :disabled="loading || !!error" @click="open('legacy')">{{ titles.legacy }}</button>
          </section>
        </template>

        <template v-else-if="page === 'workspaces'">
          <section v-if="org.home && org.usage" class="ad-panel">
            <div class="ad-panel-head">
              <div><h2>我加入的工作区</h2><p>组织内共 {{ org.usage.workspaces }} 个工作区。每个工作区单独授权，成员列表和业务数据相互独立。</p></div>
              <button class="ad-button ad-primary" :disabled="!!error || loading || org.paused || org.usage.workspaces >= org.workspaceLimit" @click="open('create')"><Icon name="plus"/>新建工作区</button>
            </div>
            <p v-if="org.usage.workspaces >= org.workspaceLimit" class="ad-banner">已达工作区上限，请联系平台管理员调整配额。</p>
            <div v-for="ws in org.workspaces" :key="ws.slug" class="ad-between tc-workspace">
              <div><strong>{{ ws.name }}</strong><small>{{ ws.slug }} · {{ roleLabels[ws.role] || ws.role }}</small></div>
              <span v-if="ws.slug === workspace.slug" class="ad-dot" data-tone="good">当前 · 主工作区</span>
              <a v-else class="ad-link" :href="`#/${encodeURIComponent(ws.slug)}/ai-defense`">进入工作区 <Icon name="arrow"/></a>
            </div>
          </section>
          <section class="ad-panel">
            <div class="ad-panel-head"><div><h2>组织配额</h2>
              <p v-if="org.usage">观测和网关用量按整点重置，下一次为北京时间 {{ formatDate(org.usage.resetsAt) }}。</p>
              <p v-else>这里显示整个组织共享的配额。只有主工作区负责人可以查看总用量和管理工作区。</p>
              <p>配额由平台管理员配置。未设组织上限的项目仍受各业务限额约束。</p>
            </div><small>配置版本 v{{ org.revision }}</small></div>
            <div v-for="item in limits" :key="item.label" class="ad-between tc-workspace">
              <span>{{ item.label }}</span><strong>{{ item.cap ? number(item.cap) : '未设组织上限' }}</strong>
            </div>
          </section>
          <section v-if="org.home && !org.suspended" class="ad-panel ad-panel-head">
            <div><h2>组织接入控制</h2><p>控制全组织的网关授权、分类模型调用、发现任务领取和新增资源。告警处置、运行回执和观测上报仍然可用。</p></div>
            <button class="ad-button" :disabled="!!error || loading" @click="open('pause')">{{ titles.pause }}</button>
          </section>
        </template>

        <section v-else class="ad-panel">
          <div class="ad-panel-head"><div><h2>分类评估存储</h2>
            <p>「{{ workspace.name }}」每次采集都有独立回执。同一资产、来源和规则版本下，内容完全相同的评估可以共用正文。</p></div>
            <a class="ad-link" :href="`#/${slug}/classification`">查看分类分级 <Icon name="arrow"/></a>
          </div>
          <div class="tc-storage">
            <p>可追溯回执 <b>{{ number(org.storage.receipts) }}</b> 条</p>
            <div v-if="org.storage.receipts" class="tc-bar" aria-hidden="true">
              <i v-for="item in storage" :key="item.label" :style="{ flex: item.value, background: item.color }"></i>
            </div>
            <dl class="tc-parts">
              <div v-for="item in storage" :key="item.label"><dt><i :style="{ background: item.color }"></i>{{ item.label }}</dt><dd>{{ number(item.value) }}</dd></div>
            </dl>
            <p v-if="!org.storage.receipts">尚无分类评估回执。执行采集后可在此查看复用情况。</p>
            <p v-else>每复用一次正文，就少写入一份重复内容。此处统计记录数，实际磁盘占用取决于每份正文的大小。</p>
            <p v-if="org.storage.inline">升级前的记录保持原样。管理员可以先预览历史整理范围，再分批执行并校验每条回执。</p>
          </div>
        </section>
      </template>
    </template>

    <DefenseDialog v-if="action && org && directory" :busy="busy" @close="dismiss"
                   :title="issued ? '保存节点凭据' : titles[action]" :hint="action === 'pause' || action === 'create' || action === 'rename' ? org.name : workspace.name">
      <template v-if="issued">
        <div class="ad-section">
          <strong ref="secretHeading" tabindex="-1">凭据仅显示一次，关闭后无法找回</strong>
          <p>{{ draft.name }} · v{{ issued.node.revision }} · {{ formatDate(issued.node.expiresAt) }} 到期</p>
          <p v-if="issued.node.graceUntil">旧凭据可用至北京时间 {{ formatDate(issued.node.graceUntil, true) }}。</p>
          <code class="tc-key" :class="{ hiddenKey: !showKey }">{{ showKey ? issued.token : '•••• •••• •••• ••••' }}</code>
          <div class="ad-actions">
            <button class="ad-button ad-primary" @click="copy">复制凭据</button>
            <button class="ad-button" @click="showKey = !showKey">{{ showKey ? '隐藏凭据' : '显示凭据' }}</button>
          </div>
          <p v-if="copyMessage" role="status">{{ copyMessage }}</p>
          <p v-if="draft.purpose === 'gateway'">将凭据写入仅网关进程可读的文件，使用新版网关的 <code>-control-token-file</code> 指定路径。保持 <code>-node-id</code> 与 <code>-privacy-key-file</code> 不变，接入后回来核对心跳。</p>
          <p v-else>将凭据交给审计导出进程，通过 <code>-token-env</code> 指向的私密环境变量读取。首次导出后核对使用状态。</p>
        </div>
      </template>
      <form v-else id="tenant-action" class="ad-form" autocomplete="off" @submit.prevent="submit">
        <label v-if="['register','create','rename'].includes(action)">
          {{ action === 'register' ? '节点名称' : action === 'create' ? '工作区名称' : '组织名称' }}
          <input v-model.trim="draft.name" required :maxlength="action === 'register' ? 64 : 120" :disabled="busy"/>
        </label>
        <template v-if="action === 'create'">
          <label>工作区标识<input v-model.trim="draft.slug" required maxlength="60" pattern="[a-z0-9][a-z0-9\-]{0,59}" title="以小写字母或数字开头，仅允许小写字母、数字和短横线" :disabled="busy"/></label>
          <p>标识会用于访问地址，请使用小写字母、数字和短横线。新工作区只为你授予负责人权限，不复制其他成员、数据或凭据。</p>
        </template>
        <template v-if="action === 'register'">
          <label>节点用途<select v-model="draft.purpose" :disabled="busy"><option value="gateway">AI 网关</option><option value="audit">审计导出</option></select></label>
          <p>{{ draft.purpose === 'gateway' ? '用于网关授权、心跳和结果上报。首次接入后绑定单个网关标识。' : '只能读取当前工作区的网关审计导出，无法授权模型调用。' }}</p>
        </template>
        <p v-if="selected">节点 <strong>{{ selected.name }}</strong> · v{{ selected.revision }}</p>
        <label v-if="action === 'register' || action === 'rotate'">有效期（1–365 天）<input type="number" min="1" max="365" required v-model.number="draft.days" :disabled="busy"/></label>
        <template v-if="action === 'rotate' && selected?.status !== 'expired'">
          <label>旧凭据保留时间（0–15 分钟）<input type="number" min="0" max="15" required v-model.number="draft.grace" :disabled="busy"/></label>
          <p>设为 0 会立即停用旧凭据。交接期不超过原到期时间，再次轮换会停用更早的凭据。</p>
        </template>
        <p v-if="action === 'revoke'">此节点的新旧凭据将立即失效，无法恢复。其他节点不受影响。</p>
        <p v-if="action === 'pause'">{{ org.paused ? '所有工作区将可以重新申请网关授权、使用分类模型、领取发现任务和新增资源。' : '所有工作区将停止新增网关授权、分类模型调用、发现任务领取和新资源创建。已在运行的请求不会强制终止，观测、回执、告警仍可处理。' }}</p>
        <p v-if="action === 'legacy'">{{ directory.legacyAllowed ? '仍使用旧版共享凭据的网关和审计导出端会断开。请确认它们都已切换并验证独立凭据。' : '持有原共享凭据的进程将重新获得工作区网关访问权限。' }}</p>
        <p v-if="warning" role="alert" class="ad-banner">{{ warning }}</p>
      </form>
      <template #footer>
        <button v-if="issued" class="ad-button ad-primary" @click="dismiss">完成并关闭</button>
        <template v-else>
          <button class="ad-button" :disabled="busy" @click="dismiss">取消</button>
          <button form="tenant-action" type="submit" class="ad-button" :disabled="busy"
                  :class="action === 'revoke' || action === 'legacy' || (action === 'pause' && !org.paused) ? 'ad-danger' : 'ad-primary'">
            {{ busy ? '提交中…' : action === 'rename' ? '保存' : '确认' + titles[action] }}
          </button>
        </template>
      </template>
    </DefenseDialog>
  </div>
</template>

<style scoped>
.tc-symbol { height:54px; width:54px; color:var(--accent); flex:none; }
#main-content .tc .tc-meters { display:grid; grid-template-columns:repeat(5,minmax(0,1fr)); padding:18px 0; row-gap:18px; }
.tc-meters > div { display:grid; align-content:start; gap:6px; padding-inline:var(--ad-pad); border-left:1px solid var(--line); }
.tc-meters > div:first-child { border:0; }
.tc-meters :is(dt,dd span),.tc-parts dt { font-size:13px; color:var(--secondary); }
.tc-meters dd,.tc-parts dt { display:flex; align-items:baseline; flex-wrap:wrap; gap:6px; }
.tc b,.tc-parts dd { color:var(--ink); font-size:clamp(21px,2.45cqw,28px); font-weight:660; line-height:1.25; }
.tc-meters i { display:block; border-radius:5px; height:4px; overflow:hidden; background:var(--line); margin-top:3px; }
.tc-meters i span { display:block; height:100%; background:var(--accent); }
.tc-meters .tc-capped i span { background:var(--state-warn); }
#main-content .tc :is(.tc-capped b,.tc-warning) { color:var(--state-warn); }
.tc .ad-panel-head.ad-panel { gap:16px; }
.tc-filters { display:flex; flex-wrap:wrap; align-items:center; gap:10px; padding:0 var(--ad-pad) 16px; }
#main-content .tc .tc-filters input { flex:0 1 280px; padding-inline-start:36px; }
#main-content .tc .tc-filters select { width:auto; max-width:100%; padding-right:32px; }
.tc-row,.tc-workspace,.tc-storage { padding:16px var(--ad-pad); border-top:1px solid var(--line); }
.tc-row { display:grid; grid-template-columns:minmax(0,1.1fr) 1.1fr 1.08fr 1fr 88px; align-items:center; gap:14px; }
.tc-row:not(.tc-head):hover { background:var(--ad-quiet); }
.tc-row > div:last-child { justify-content:flex-end; text-align:right; }
.tc-row small,.tc-workspace small { display:block; margin-top:4px; overflow-wrap:anywhere; }
.tc-row .ad-dot[data-tone=off]::before { background:var(--secondary); }
.tc-head { padding-block:10px; font-size:13px; font-weight:570; background:var(--ad-quiet); color:var(--secondary); }
.tc-workspace > div { flex:1 1 130px; }
.tc-storage { display:grid; gap:16px; padding-block:24px; }
.tc-storage b { margin:0 6px; }
.tc-bar { display:flex; height:12px; border-radius:6px; overflow:hidden; }
.tc-parts { display:flex; flex-wrap:wrap; gap:18px 6cqw; }
.tc-parts i { display:inline-block; width:9px; height:9px; border-radius:3px; }
#main-content .tc .tc-parts dd { margin-top:6px; font-size:21px; }
.tc .ad-form label { display:grid; gap:7px; font-weight:570; }
.tc .ad-form label :is(select,input) { width:100%; font-weight:450; }
.tc-key { padding:15px; border:1px solid var(--line); background:var(--ad-quiet); border-radius:8px; user-select:all; white-space:normal; word-break:break-all; }
.tc-key.hiddenKey { user-select:none; color:var(--secondary); }
@container defense (max-width:900px) {
  #main-content .tc .tc-meters { grid-template-columns:repeat(6,minmax(0,1fr)); }
  .tc-meters > div { grid-column:span 2; }
  .tc-meters > div:nth-child(n+4) { grid-column:span 3; }
  .tc-meters > div:nth-child(4) { border:0; }
  .tc-head { display:block; position:absolute; width:70%; height:1px; clip-path:inset(50%); overflow:hidden; padding:0; }
  .tc-expiry::before { content:'到期 '; color:var(--secondary); }
  .tc-row:not(.tc-head) { grid-template-columns:1fr 1fr; gap:12px; }
  .tc-row > div:first-child { grid-column:1; }
  .tc-row > div:last-child { grid-column:2; grid-row:1; }
  .tc-row > div:nth-child(4) { grid-column:1 / -1; display:flex; align-items:baseline; gap:8px; flex-wrap:wrap; }
}
@container defense (max-width:530px) {
  .tc-symbol { display:none; }
  #main-content .tc .tc-filters input { flex-basis:100%; }
  #main-content .tc .tc-filters select { flex:1 1 auto; }
  .tc-filters { gap:8px; }
  .tc-meters > div { padding-inline:10px; }
  .tc-meters dd { gap:3px; }
  .tc-meters dt { font-size:12px; }
  .tc-row:not(.tc-head) { gap:10px; }
  .tc-row :is(small, time) { font-size:12px; }
  .tc-row > div:nth-child(4) { gap:0 6px; }
  #main-content .tc .ad-tabs { gap:16px; }
  #main-content .tc .ad-tabs a { font-size:14px; }
  .tc-parts { gap:14px; }
}
</style>
