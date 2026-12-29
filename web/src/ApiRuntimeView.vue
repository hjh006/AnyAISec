<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { ApiError, describeError, formatDate, mutationNeedsReadback, request, workspacePath, type Workspace } from './api'
import Icon from './Icon.vue'
import ApiProtectionNav from './ApiProtectionNav.vue'
import RuntimeFindingsPanel from './RuntimeFindingsPanel.vue'
import RuntimeContract from './RuntimeContract.vue'
import ResultReference from './ResultReference.vue'
import { randomReference } from './result-fields'
import RuntimeMonitor from './RuntimeMonitor.vue'
import type { RuntimeFinding } from './runtime-findings'
import './api-security-view.css'
import './workbench-heading.css'

const kinds = { gateway: '独立采集 Agent / 网关日志', otlp: '应用探针（OTLP）' }
type SourceKind = keyof typeof kinds
const postures = {
  documented: '契约已记录',
  deprecated_active: '已弃用 · 仍有流量',
  observed_only: '契约未记录',
  no_baseline: '无匹配契约',
}
type RoutePosture = keyof typeof postures
const routeStatus: Record<RoutePosture,string> = { documented:'已登记', deprecated_active:'已弃用', observed_only:'未登记', no_baseline:'待匹配' }
const findingsWarnings = {
  scope_limited: '该批次达到发现处理上限',
  evaluation_failed: '该批次规则检查未完成',
}

interface RuntimeSource {
  id: number
  name: string
  service: string
  kind: SourceKind
  createdAt: string
  revokedAt?: string
  lastSeen?: string
  findingsWarning?: keyof typeof findingsWarnings
  findingsWarningAt?: string
}

interface RuntimeRoute {
  sourceId: number
  source: string
  service: string
  kind: SourceKind
  method: string
  route: string
  posture: RoutePosture
  baselineRevision?: number
  baselineBasis?: string
  requests: number
  responses4xx: number
  responses5xx: number
  lastSeen: string
  databaseSystems: string[] | null
}

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const home = `#/${encodeURIComponent(props.workspace.slug)}`
const runtimePath = workspacePath(props.workspace.slug) + '/api-security/runtime'
const owner = computed(() => props.workspace.role === 'owner')
const view = ref<'routes' | 'sources' | 'monitor' | 'findings' | 'contract'>('routes')
const views = computed(() => [
  {id:'routes', label:'路由观测'}, {id:'sources', label:'观测来源'},
  ...(owner.value ? [{id:'contract', label:'网关契约'} as const] : []),
  {id:'monitor', label:'流量监测'}, {id:'findings', label:'检测发现'},
] as const)
const contractSource = ref<number>()
function inspectContract(id?: number) {
  contractSource.value = id
  view.value = 'contract'
}
const selectedSourceId = ref<number | null>(null)
const selectedSource = computed(() => sources.value.find(source => source.id === selectedSourceId.value) ?? enabledSources.value[0] ?? sources.value[0])
const sources = ref<RuntimeSource[]>([])
const routes = ref<RuntimeRoute[]>([])
const findings = ref<RuntimeFinding[]>([])
const findingsLoaded = ref(false)
const findingsError = ref('')
const monitorRefresh = ref(0)
const loading = ref(false)
const loaded = ref(false)
const loadError = ref('')
const actionError = ref('')
const notice = ref('')
const pending = ref<'create' | 'revoke' | ''>('')
const formVisible = ref(false)
const name = ref('')
const service = ref('')
const kind = ref<SourceKind>('gateway')
const issued = ref<{ source: RuntimeSource; token: string } | null>(null)
const showToken = ref(false)
const unverifiedIssue = ref<{ name: string; service: string; kind: SourceKind } | null>(null)
const issueChecked = ref(false)
const revokeTarget = ref<RuntimeSource | null>(null)
const createButton = ref<HTMLButtonElement>()
const nameInput = ref<HTMLInputElement>()
const tokenHeading = ref<HTMLElement>()
const tokenInput = ref<HTMLInputElement>()
const revokeHeading = ref<HTMLElement>()
const copyNotice = ref('')
let revokeButton: HTMLButtonElement | undefined
const active = new AbortController()
const kindFilter = ref<SourceKind | ''>('')
const sourceFilter = ref('')
const postureFilter = ref<RoutePosture | ''>('')
const visibleCount = ref(50)
const enabledSources = computed(() => sources.value.filter(source => !source.revokedAt))
const reportingSources = computed(() => enabledSources.value.filter(source => source.lastSeen).length)
const openFindings = computed(() => findings.value.filter(finding => finding.checkStatus !== 'verified').length)
const filteredRoutes = computed(() => routes.value.filter(route =>
  (!kindFilter.value || route.kind === kindFilter.value) && (!sourceFilter.value || String(route.sourceId) === sourceFilter.value) && (!postureFilter.value || route.posture === postureFilter.value),
))

function errorText(error: unknown) {
  if (active.signal.aborted) return ''
  if (error instanceof ApiError && error.status === 401) {
    issued.value = null
    emit('sessionExpired')
    return ''
  }
  return describeError(error)
}

async function load() {
  if (loading.value) return
  loading.value = true
  loadError.value = ''
  findingsError.value = ''
  try {
    const [sourcePage, routePage, findingPage] = await Promise.all([
      request<{ items: RuntimeSource[] }>(runtimePath + '/sources', { signal: active.signal }),
      request<{ items: RuntimeRoute[] }>(runtimePath + '/routes', { signal: active.signal }),
      request<{ items: RuntimeFinding[] }>(runtimePath + '/findings', { signal: active.signal }).catch(error => {
        findingsError.value = errorText(error)
      }),
    ])
    sources.value = sourcePage.items ?? []
    routes.value = routePage.items ?? []
    if (findingPage) {
      findings.value = findingPage.items ?? []
      findingsLoaded.value = true
    }
    loaded.value = true
    monitorRefresh.value++
  } catch (error) {
    loadError.value = errorText(error)
  } finally {
    loading.value = false
  }
}

async function openForm() {
  actionError.value = ''
  notice.value = ''
  name.value = 'source-' + randomReference()
  service.value = 'service-' + randomReference()
  formVisible.value = true
  await nextTick()
  nameInput.value?.focus()
}

async function dismissForm() {
  formVisible.value = false
  actionError.value = ''
  name.value = ''
  service.value = ''
  await nextTick()
  if (unverifiedIssue.value) document.getElementById('runtime-issue-unknown-title')?.focus({ preventScroll: true })
  else createButton.value?.focus()
}

async function createSource() {
  if (!owner.value || loading.value || pending.value || unverifiedIssue.value) return
  const values = { name: name.value.trim(), service: service.value.trim(), kind: kind.value }
  actionError.value = ''
  if (!/^source-[a-f0-9]{32}$/.test(values.name) || !/^service-[a-f0-9]{32}$/.test(values.service)) {
    actionError.value = '请使用自动生成的服务代号，或输入 service- 后接 32 位小写十六进制字符的代号。'
    return
  }
  pending.value = 'create'
  try {
    const result = await request<{ source: RuntimeSource; token: string }>(runtimePath + '/sources', {
      method: 'POST', body: JSON.stringify(values), signal: active.signal,
    })
    if (active.signal.aborted) return
    sources.value = [result.source, ...sources.value]
    issued.value = result
    formVisible.value = false
    name.value = ''
    service.value = ''
    await nextTick()
    tokenHeading.value?.focus()
  } catch (error) {
    if (!active.signal.aborted && mutationNeedsReadback(error)) {
      unverifiedIssue.value = values
      issueChecked.value = false
    }
    actionError.value = errorText(error)
    if (unverifiedIssue.value) {
      await nextTick()
      document.getElementById('runtime-issue-unknown-title')?.focus({ preventScroll: true })
    }
  } finally {
    pending.value = ''
  }
}

async function checkIssue() {
  if (!unverifiedIssue.value || loading.value || pending.value) return
  loading.value = true
  issueChecked.value = false
  actionError.value = ''
  try {
    const result = await request<{ items: RuntimeSource[] }>(runtimePath + '/sources', { signal: active.signal })
    if (active.signal.aborted) return
    if (!result || !Array.isArray(result.items)) throw new Error('来源清单不完整，请重新读取后核对原签发。')
    sources.value = result.items
    issueChecked.value = true
    formVisible.value = false
    view.value = 'sources'
    await nextTick()
    document.getElementById('runtime-sources-title')?.focus({ preventScroll: true })
  } catch (error) {
    actionError.value = errorText(error)
  } finally {
    loading.value = false
    await nextTick()
    if (!active.signal.aborted && unverifiedIssue.value && document.activeElement === document.body) document.getElementById('runtime-issue-unknown-title')?.focus()
  }
}

async function startNewIssue() {
  if (!unverifiedIssue.value || !issueChecked.value || loading.value || pending.value) return
  unverifiedIssue.value = null
  issueChecked.value = false
  name.value = ''
  service.value = ''
  await openForm()
}

async function copyToken() {
  const token = issued.value?.token
  if (!token) return
  try {
    await navigator.clipboard.writeText(token)
    copyNotice.value = '已复制接入令牌。'
  } catch {
    tokenInput.value?.focus()
    tokenInput.value?.select()
    copyNotice.value = '已选中令牌，可使用系统快捷键复制。'
  }
}

async function dismissToken() {
  issued.value = null
  copyNotice.value = ''
  notice.value = '来源已创建，连接后可在列表查看最近上报时间。'
  await nextTick()
  createButton.value?.focus()
}

async function askRevoke(source: RuntimeSource, event: MouseEvent) {
  revokeButton = event.currentTarget as HTMLButtonElement
  revokeTarget.value = source
  actionError.value = ''
  notice.value = ''
  await nextTick()
  revokeHeading.value?.focus()
}

async function dismissRevoke() {
  revokeTarget.value = null
  actionError.value = ''
  await nextTick()
  revokeButton?.focus()
  revokeButton = undefined
}

async function revoke() {
  const source = revokeTarget.value
  if (!source || !owner.value || loading.value || pending.value) return
  pending.value = 'revoke'
  if (unverifiedIssue.value) issueChecked.value = false
  actionError.value = ''
  try {
    await request(runtimePath + '/sources/' + source.id, { method: 'DELETE', signal: active.signal })
    if (active.signal.aborted) return
    revokeTarget.value = null
    revokeButton = undefined
    notice.value = '接入令牌已撤销，历史观测仍可查看。'
    await load()
    await nextTick()
    createButton.value?.focus()
  } catch (error) {
    actionError.value = errorText(error)
  } finally {
    pending.value = ''
  }
}

onMounted(() => { void load() })
onBeforeUnmount(() => {
  issued.value = null
  active.abort()
})
</script>

<template>
  <div class="api-workbench api-runtime">
    <header class="workbench-masthead">
      <div class="api-masthead-copy">
        <h1>API 运行时观测</h1>
        <p class="api-scan-context">核对网关与应用探针上报的路由、请求统计和契约差异。</p>
      </div>
      <div class="page-actions api-runtime-actions">
        <button type="button" class="button button-secondary" :disabled="loading || Boolean(pending)" @click="load">刷新观测</button>
        <button v-if="owner" ref="createButton" type="button" class="button button-primary"
                :aria-expanded="formVisible" aria-controls="runtime-source-form"
                :disabled="!loaded || loading || !!unverifiedIssue || formVisible || Boolean(issued) || Boolean(revokeTarget) || Boolean(pending)" @click="openForm">
          <Icon name="plus" />新增观测来源
        </button>
      </div>
    </header>
    <ApiProtectionNav :slug="workspace.slug" current="runtime" />
    <p v-if="notice" class="message message-success" role="status">{{ notice }}</p>
    <p v-if="loadError" class="message message-error" role="alert">{{ loadError }}</p>
    <p v-else-if="loading && !loaded" class="message" role="status">正在读取运行时观测…</p>
    <section v-if="unverifiedIssue" class="message" aria-labelledby="runtime-issue-unknown-title">
      <h2 id="runtime-issue-unknown-title" tabindex="-1">来源签发结果尚未核实</h2>
      <p>原来源：{{ unverifiedIssue.name }} · 服务 {{ unverifiedIssue.service }} · {{ kinds[unverifiedIssue.kind] }}。</p>
      <p>令牌只返回一次，无法重新读取。请核对来源清单并撤销不再使用的来源；清单暂未显示原操作，也不能认定它未创建。开始新的签发会生成另一把令牌。</p>
      <p v-if="actionError && !formVisible && !revokeTarget" role="alert">{{ actionError }}</p>
      <div class="form-actions">
        <button type="button" class="button button-secondary" :disabled="loading || !!pending || !!revokeTarget" @click="checkIssue">{{ loading ? '正在核对来源…' : '重新读取来源清单' }}</button>
        <button type="button" class="button button-secondary" :disabled="!issueChecked || loading || !!pending || !!revokeTarget" @click="startNewIssue">已核对，开始新的签发</button>
      </div>
    </section>

    <nav class="runtime-view-tabs" aria-label="运行时操作视图">
      <button v-for="item in views" :key="item.id" type="button" :aria-pressed="view===item.id"
        @click="item.id === 'contract' ? inspectContract() : view=item.id">{{ item.label }}</button>
    </nav>
    <section v-if="formVisible" id="runtime-source-form" class="panel api-panel" aria-labelledby="runtime-source-form-title">
      <div class="api-panel-heading"><div><h2 id="runtime-source-form-title">新增观测来源</h2><p>为单个网关或应用签发专用接入令牌。</p></div></div>
      <form @submit.prevent="createSource">
        <fieldset class="runtime-source-fields" :disabled="Boolean(pending) || !!unverifiedIssue">
          <div class="field">
            <label for="runtime-source-kind">接入类型</label>
            <select id="runtime-source-kind" v-model="kind">
              <option v-for="(label, value) in kinds" :key="value" :value="value">{{ label }}</option>
            </select>
          </div>
          <div class="field">
            <label for="runtime-source-name">来源代号（自动生成）</label>
            <input id="runtime-source-name" class="mono" :value="name" readonly>
          </div>
          <div class="field">
            <label for="runtime-source-service">服务代号</label>
            <input id="runtime-source-service" ref="nameInput" v-model.trim="service" class="mono" spellcheck="false" autocomplete="off" maxlength="80" placeholder="service- 开头的代号" aria-describedby="runtime-service-hint" required>
          </div>
        </fieldset>
        <p id="runtime-service-hint" class="field-hint">同一服务的网关和应用探针可使用相同的服务代号。请在客户侧保存代号，勿填真实服务名或地址。</p>
        <p v-if="actionError" class="message message-error runtime-action-error" role="alert">{{ actionError }}</p>
        <div class="form-actions">
          <button type="button" class="button button-secondary" :disabled="Boolean(pending)" @click="dismissForm">取消</button>
          <button type="submit" class="button button-primary" :disabled="loading || Boolean(pending) || !!unverifiedIssue">{{ pending ? '正在创建…' : '创建并签发令牌' }}</button>
        </div>
      </form>
    </section>

    <section v-if="issued" class="panel api-panel runtime-token-panel" aria-labelledby="runtime-issued-title">
      <div class="api-panel-heading">
        <div><h2 id="runtime-issued-title" ref="tokenHeading" tabindex="-1">接入令牌已签发</h2><p>{{ issued.source.name }} · {{ kinds[issued.source.kind] }}</p></div>
      </div>
      <div class="field">
        <label for="runtime-issued-token">接入令牌</label>
        <input id="runtime-issued-token" ref="tokenInput" :type="showToken ? 'text' : 'password'" class="mono" :value="issued.token" aria-describedby="runtime-token-hint"
               autocomplete="off" autocapitalize="none" spellcheck="false" readonly>
        <p id="runtime-token-hint" class="field-hint">令牌仅展示一次。复制后存入接入端的凭据配置。</p>
      </div>
      <div class="form-actions">
        <button type="button" class="button button-secondary" @click="showToken = !showToken">{{ showToken ? '遮挡令牌' : '临时显示' }}</button>
        <button type="button" class="button button-secondary" @click="showToken = false; dismissToken()">完成并隐藏令牌</button>
        <button type="button" class="button button-primary" @click="copyToken">复制令牌</button>
      </div>
      <p v-if="copyNotice" class="field-hint" role="status">{{ copyNotice }}</p>
    </section>

    <section v-if="revokeTarget" class="panel api-panel" aria-labelledby="runtime-revoke-title">
      <div class="api-panel-heading">
        <div>
          <h2 id="runtime-revoke-title" ref="revokeHeading" tabindex="-1">撤销观测来源</h2>
          <p>撤销「{{ revokeTarget.name }}」的接入令牌后，该来源将停止上报。历史路由记录可继续查看。</p>
        </div>
      </div>
      <p v-if="actionError" class="message message-error runtime-action-error" role="alert">{{ actionError }}</p>
      <div class="form-actions">
        <button type="button" class="button button-secondary" :disabled="Boolean(pending)" @click="dismissRevoke">取消</button>
        <button type="button" class="button button-danger" :disabled="loading || Boolean(pending)" @click="revoke">{{ pending ? '正在撤销…' : '确认撤销' }}</button>
      </div>
    </section>

    <template v-if="loaded">
      <dl class="api-metrics" aria-label="运行时观测汇总">
        <div class="api-metric glass-spotlight"><dt><span class="api-metric-icon api-metric-icon--blue"><Icon name="integrations" /></span>启用来源</dt><dd>{{ enabledSources.length.toLocaleString('zh-CN') }}</dd></div>
        <div class="api-metric glass-spotlight"><dt><span class="api-metric-icon api-metric-icon--teal"><Icon name="automation" /></span>已上报来源</dt><dd>{{ reportingSources.toLocaleString('zh-CN') }}</dd></div>
        <div class="api-metric glass-spotlight"><dt><span class="api-metric-icon api-metric-icon--violet"><Icon name="api-security" /></span>观测路由</dt><dd>{{ routes.length.toLocaleString('zh-CN') }}</dd></div>
        <div class="api-metric glass-spotlight"><dt><span class="api-metric-icon api-metric-icon--coral"><Icon name="checks" /></span>未闭环发现</dt><dd>{{ findingsLoaded ? openFindings.toLocaleString('zh-CN') : '—' }}</dd></div>
      </dl>

      <RuntimeContract :home="home" v-if="owner && view === 'contract'" :base="runtimePath" :sources="sources" :initial-source="contractSource"
        @sources="view='sources'" @session-expired="emit('sessionExpired')" @saved="load" />
      <RuntimeMonitor v-show="view === 'monitor'" :api-path="runtimePath" :audit-href="home + '/audit'" :sources="sources" :refresh="monitorRefresh"
                      @session-expired="emit('sessionExpired')" />
      <RuntimeFindingsPanel v-show="view === 'findings'" :workspace="workspace" :findings="findings" :home="home" :loading="loading" :error="findingsError"
                            @session-expired="emit('sessionExpired')" />

      <div v-if="view === 'routes'" class="runtime-route-workbench"><section class="panel api-panel" aria-labelledby="runtime-routes-title" :aria-busy="loading">
        <div class="api-panel-heading">
          <div><h2 id="runtime-routes-title">观测路由</h2><p>展示最近的 {{ routes.length.toLocaleString('zh-CN') }} 项，按来源和路由分别统计。同一次请求可能由网关和应用分别观测。</p></div>
        </div>
        <div v-if="routes.length" class="runtime-route-filters"><div class="field"><label for="runtime-filter-source">观测来源</label><select id="runtime-filter-source" v-model="sourceFilter" @change="visibleCount=50; selectedSourceId=sourceFilter ? Number(sourceFilter) : null"><option value="">全部来源</option><option v-for="source in sources" :key="source.id" :value="String(source.id)">{{ source.name }}</option></select></div>
          <div class="field">
            <label for="runtime-filter-kind">来源类型</label>
            <select id="runtime-filter-kind" v-model="kindFilter" @change="visibleCount = 50">
              <option value="">全部类型</option>
              <option v-for="(label, value) in kinds" :key="value" :value="value">{{ label }}</option>
            </select>
          </div>
          <div class="field">
            <label for="runtime-filter-posture">契约对照</label>
            <select id="runtime-filter-posture" v-model="postureFilter" @change="visibleCount = 50">
              <option value="">全部结果</option>
              <option v-for="(label, value) in postures" :key="value" :value="value">{{ label }}</option>
            </select>
          </div>
        </div>
        <details class="runtime-help">
          <summary>如何理解契约对照结果</summary>
          <p>网关可按来源登记客户侧生成的契约。已登记表示方法和路由匹配，未登记表示观测到契约外的操作，已弃用表示仍有流量。没有有效对照依据时显示待匹配。历史契约按服务别名对照。</p>
          <p>统计包含各类 HTTP 响应，运行时发现以 HTTP 2xx 响应为触发条件。点击路由代号可查看完整引用。</p>
        </details>
        <div v-if="filteredRoutes.length" class="api-table-frame table-scroll" role="region" tabindex="0" aria-label="观测路由明细表">
          <table class="api-table runtime-routes-table" role="table">
            <thead role="rowgroup"><tr role="row">
              <th scope="col" role="columnheader">路由模板</th><th scope="col" role="columnheader">观测来源</th>
              <th scope="col" role="columnheader">契约对照</th><th scope="col" role="columnheader" class="table-number">观测请求</th>
              <th scope="col" role="columnheader">数据库系统</th><th scope="col" role="columnheader" class="table-date">最近观测</th>
            </tr></thead>
            <tbody role="rowgroup">
              <tr v-for="route in filteredRoutes.slice(0, visibleCount)" :key="JSON.stringify([route.sourceId, route.method, route.route])" role="row">
                <th scope="row" role="rowheader">
                  <span class="api-endpoint">
                    <span class="api-method mono" :data-method="route.method.toUpperCase()" :class="{ 'api-method--write': route.method !== 'GET' && route.method !== 'HEAD' }">{{ route.method.toUpperCase() }}</span>
                    <ResultReference :value="route.route" label="路由引用" />
                  </span>
                </th>
                <td role="cell"><span class="api-cell-label" aria-hidden="true">观测来源</span><button type="button" class="runtime-source-select" :aria-pressed="selectedSource?.id === route.sourceId" @click="selectedSourceId=route.sourceId">{{ route.source || sources.find(item => item.id === route.sourceId)?.name || '来源 #' + route.sourceId }}</button><span class="api-secondary">{{ route.kind === 'gateway' ? '网关采集' : '应用探针' }}</span></td>
                <td role="cell"><span class="api-cell-label" aria-hidden="true">契约对照</span><span class="badge" :class="route.posture === 'documented' ? 'status-verified' : route.posture === 'deprecated_active' ? 'status-needs_work' : route.posture === 'observed_only' ? 'status-in_review' : 'status-draft'" :data-posture="route.posture">{{ routeStatus[route.posture] || '待对照' }}</span>
                  <span v-if="route.baselineBasis === 'source_reported_contract' && route.baselineRevision" class="api-secondary">契约 v{{ route.baselineRevision }}</span></td>
                <td role="cell" class="table-number"><span class="api-cell-label" aria-hidden="true">观测请求</span>{{ (route.requests ?? 0).toLocaleString('zh-CN') }}<span class="api-secondary runtime-response-counts">
                    <span>4xx {{ (route.responses4xx ?? 0).toLocaleString('zh-CN') }}</span>
                    <span>5xx {{ (route.responses5xx ?? 0).toLocaleString('zh-CN') }}</span>
                  </span></td>
                <td role="cell"><span class="api-cell-label" aria-hidden="true">数据库系统</span>{{ route.databaseSystems?.join('、') || '—' }}</td>
                <td role="cell" class="table-date"><span class="api-cell-label" aria-hidden="true">最近观测</span><time :datetime="route.lastSeen">{{ formatDate(route.lastSeen) }}</time></td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-else class="empty-state">{{ routes.length ? '暂无符合筛选条件的路由。' : '暂无运行时观测。接入来源上报后，路由会在此显示。' }}</p>
        <button v-if="filteredRoutes.length > visibleCount" type="button" class="button button-secondary runtime-more"
                @click="visibleCount += 50">显示更多路由</button>
      </section>

      <aside class="context-rail runtime-source-rail"><section class="panel api-panel"><div class="api-panel-heading"><h2>观测来源</h2></div><div v-if="selectedSource" class="runtime-source-proof"><h3>{{ selectedSource.name }}</h3><span class="badge status-in_review">{{ kinds[selectedSource.kind] || selectedSource.kind || '观测来源' }}</span><dl><div><dt>来源标识</dt><dd class="mono">#{{ selectedSource.id }}</dd></div><div><dt>服务引用</dt><dd class="mono">{{ selectedSource.service }}</dd></div><div><dt>最近上报</dt><dd>{{ selectedSource.lastSeen ? formatDate(selectedSource.lastSeen) : '尚无记录' }}</dd></div><div><dt>状态</dt><dd><span class="badge" :class="!selectedSource.revokedAt && selectedSource.lastSeen ? 'status-verified' : 'status-draft'">{{ selectedSource.revokedAt ? '已撤销' : selectedSource.lastSeen ? '已收到观测' : '等待来源' }}</span></dd></div></dl><button class="button button-secondary" type="button" @click="view='sources'">管理来源与范围</button>
        <button v-if="owner && selectedSource.kind === 'gateway'" type="button" class="button button-secondary" @click="inspectContract(selectedSource.id)">管理本来源契约</button></div><p v-else class="empty-state">尚无已配置观测来源。</p></section><section class="panel api-panel"><div class="api-panel-heading"><h3>采集边界</h3></div><div class="runtime-source-proof"><p>来源内请求分别计数。网关与应用可能观察同一请求，不能相加为唯一访问量。</p><p>这里只保留受控路由、统计及关联引用。连接、检查范围与真实认证状态分开呈现。</p><a class="button button-secondary" :href="home + '/audit'">查看请求审计</a></div></section></aside></div>

      <section v-if="view === 'sources'" class="panel api-panel" aria-labelledby="runtime-sources-title" :aria-busy="loading">
        <div class="api-panel-heading">
          <div><h2 id="runtime-sources-title" tabindex="-1">观测来源</h2><p>根据最近上报时间追踪接入状态。</p></div>
        </div>
        <div v-if="sources.length" class="api-table-frame table-scroll" role="region" tabindex="0" aria-label="观测来源明细表">
          <table class="api-table runtime-sources-table" role="table">
            <thead role="rowgroup"><tr role="row">
              <th scope="col" role="columnheader">来源</th><th scope="col" role="columnheader">服务引用</th>
              <th scope="col" role="columnheader">状态</th><th scope="col" role="columnheader" class="table-date">最近上报</th>
              <th v-if="owner" scope="col" role="columnheader" class="table-actions">操作</th>
            </tr></thead>
            <tbody role="rowgroup">
              <tr v-for="source in sources" :key="source.id" role="row">
                <th scope="row" role="rowheader"><button type="button" class="runtime-source-select" @click="selectedSourceId=source.id; sourceFilter=String(source.id); view='routes'">{{ source.name }}</button><span class="api-secondary">{{ kinds[source.kind] || source.kind }} · #{{ source.id }}</span></th>
                <td role="cell" class="mono"><span class="api-cell-label" aria-hidden="true">服务引用</span><ResultReference :value="source.service" label="服务引用" /></td>
                <td role="cell">
                  <span class="api-cell-label" aria-hidden="true">状态</span>
                  <span class="badge" :class="!source.revokedAt && source.lastSeen ? 'status-verified' : 'status-draft'">
                    {{ source.revokedAt ? '已撤销' : source.lastSeen ? '已收到观测' : '等待上报' }}
                  </span>
                </td>
                <td role="cell" class="table-date">
                  <span class="api-cell-label" aria-hidden="true">最近上报</span>
                  <time v-if="source.lastSeen" :datetime="source.lastSeen">{{ formatDate(source.lastSeen) }}</time>
                  <span v-else>暂无</span>
                  <span v-if="source.findingsWarning" class="api-secondary runtime-source-warning">
                    {{ findingsWarnings[source.findingsWarning] }}
                    <time v-if="source.findingsWarningAt" :datetime="source.findingsWarningAt">{{ formatDate(source.findingsWarningAt) }}</time>
                  </span>
                </td>
                <td v-if="owner" role="cell" class="table-actions">
                  <button v-if="source.kind==='gateway'" type="button" class="button button-secondary" :aria-label="'管理 '+source.name+' 的契约'" @click="inspectContract(source.id)">契约</button>
                  <button v-if="!source.revokedAt" type="button" class="button button-secondary" :aria-label="`撤销 ${source.name}`"
                          :disabled="loading || formVisible || Boolean(issued) || Boolean(revokeTarget) || Boolean(pending)" @click="askRevoke(source, $event)">撤销</button>
                  <span v-else class="api-muted">—</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-else class="empty-state">暂无观测来源。{{ owner ? '新增来源后即可配置接入。' : '由工作区负责人配置接入。' }}</p>
        <details class="runtime-help runtime-setup">
          <summary>接入方式</summary>
          <p><strong>网关与日志</strong> · 在客户环境使用 <code>scarlet-runtime-agent</code> 或 <code>scarlet-gateway-log</code>，只向 <code>/api/v1/runtime/gateway/results</code> 投递处理后的路由引用和观测结果。</p>
          <p><strong>应用探针</strong> · 将 OTLP 追踪发送到客户节点上的 <code>scarlet-gateway-log -otlp-listen</code> 接收器。接收器仅将结果投递到 <code>/api/v1/runtime/otlp/results</code>，原始追踪留在客户环境。</p>
          <p>在客户节点注入来源令牌和独立标识密钥。管理网关契约时，请使用与网关采集相同的密钥。</p>
        </details>
      </section>
    </template>
  </div>
</template>

<style scoped src="./api-runtime-view.css"></style>
