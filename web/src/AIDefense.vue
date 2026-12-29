<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { ApiError, describeError, request, workspacePath, type Workspace } from './api'
import { count, defenseTabs, modes, stamp, type DefenseCases, type DefenseOverview, type DefenseTab } from './ai-defense'
import { showToast } from './toast'
import SecurityWorkQueue from './SecurityWorkQueue.vue'
import DefenseQueue from './DefenseQueue.vue'
import DefenseAccess from './DefenseAccess.vue'
import DefenseCasePanel from './DefenseCasePanel.vue'
import DefensePolicyPanel from './DefensePolicyPanel.vue'
import DefenseHistory from './DefenseHistory.vue'
import DefenseQuality from './DefenseQuality.vue'
import DefenseLandscape from './DefenseLandscape.vue'
import DefenseAssistant from './DefenseAssistant.vue'
import type { DefenseQuestion } from './defense-operations'
import DefenseTrend from './DefenseTrend.vue'
import Icon from './Icon.vue'
import './ai-defense.css'
import './defense-operations.css'

const props = defineProps<{ workspace: Workspace; tab: string; recordId: string; contextId: string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const shortTabs: Record<DefenseTab,string> = { cases:'预警', work:'值班', collection:'采集', quality:'质量', landscape:'归集', policy:'处置', history:'记录', alerts:'订阅' }
const root = '#/' + encodeURIComponent(props.workspace.slug) + '/ai-defense'
const base = workspacePath(props.workspace.slug) + '/ai-defense'
const canInspectApps = computed(() => ['owner','operator','reviewer'].includes(props.workspace.role))
const visibleTabs = computed(() => defenseTabs.filter(([id]) => id !== 'landscape' || canInspectApps.value))
const tab = computed<DefenseTab>(() => visibleTabs.value.find(([id]) => props.tab === id)?.[0] ?? 'cases')
const overview = shallowRef<DefenseOverview>()
const cases = shallowRef<DefenseCases>()
const busy = ref(false)
const error = ref('')
const auto = ref(true)
const selected = ref(0)
const anchor = ref(0)
const assistant = ref<DefenseQuestion>()
const portrait = ref('')
function consult(question:DefenseQuestion = {intent:'overview'}) {
  assistant.value = question
}
function showApp(id:string) {
  portrait.value = id
  assistant.value = undefined
  closeCase()
  location.hash = href('landscape')
}
function inspect(id:number,refId=0) {
  assistant.value = undefined
  anchor.value = refId
  selected.value = id
}
const filters = ref({ state: 'active', lane: '', priority: '', origin: '', page: 1, limit: 15 })
const access = ref<InstanceType<typeof DefenseAccess>>()
const owner = computed(() => props.workspace.role === 'owner')
const policy = computed(() => overview.value?.policy)
const summary = computed(() => overview.value?.metrics)
const canEnroll = computed(() => owner.value && (tab.value === 'collection' || tab.value === 'alerts'))
function href(to: DefenseTab) { return root + (to === 'cases' ? '' : '?tab=' + to) }
let inFlight: AbortController | undefined
let timer = 0
let disposed = false
function closeCase() {
  selected.value = 0
  if (props.recordId) location.hash = href(tab.value)
}
function safeId(id:string) {
  return /^[1-9]\d*$/.test(id) && Number.isSafeInteger(Number(id)) ? Number(id) : 0
}
watch([() => props.recordId,() => props.contextId], ([id,context]) => {
  anchor.value = safeId(context)
  selected.value = safeId(id)
}, { immediate: true })

function filter(value: Partial<typeof filters.value>) {
  filters.value = { ...filters.value, ...value, page: value.page ?? 1 }
  cases.value = undefined
  void load()
}
async function load(quiet = false) {
  if (disposed) return
  if (quiet && (document.hidden || !auto.value || busy.value || selected.value || document.querySelector('.ad-center dialog[open]'))) return
  inFlight?.abort()
  const ctrl = new AbortController()
  inFlight = ctrl
  busy.value = true
  const q = new URLSearchParams()
  for (const [k,v] of Object.entries(filters.value)) if (v) q.set(k, String(v))
  try {
    const [next, list] = await Promise.all([
      request<DefenseOverview>(base, { signal: ctrl.signal }),
      tab.value === 'cases' ? request<DefenseCases>(base + '/cases?' + q, { signal: ctrl.signal }) : undefined,
    ])
    if (ctrl.signal.aborted) return
    const previous = overview.value?.metrics.critical
    if (previous != null && next.metrics.critical > previous) {
      showToast({ tone: 'warning', title: '高优先级预警增加', detail: '当前有 ' + count(next.metrics.critical) + ' 条 P1 预警待跟进。' })
    }
    overview.value = next
    cases.value = list
    error.value = ''
    if (list && !list.items.length && filters.value.page > 1) {
      filter({ page: Math.max(1, Math.ceil(list.total / filters.value.limit)) })
    }
  } catch (e) {
    if (!ctrl.signal.aborted) {
      if (e instanceof ApiError && e.status === 401) emit('sessionExpired')
      else error.value = describeError(e)
    }
  } finally {
    if (inFlight === ctrl) busy.value = false
  }
}
function resume() { if (!document.hidden) void load(true) }
function enterTab() {
  assistant.value = undefined
  if (tab.value !== 'landscape') portrait.value = ''
  if (!props.recordId) selected.value = 0
  void load()
}
watch(tab, enterTab)
onMounted(() => {
  void load()
  timer = window.setInterval(() => void load(true), 30000)
  document.addEventListener('visibilitychange', resume)
})
onBeforeUnmount(() => {
  disposed = true
  inFlight?.abort()
  window.clearInterval(timer)
  document.removeEventListener('visibilitychange', resume)
})
</script>

<template>
  <div class="ad-center">
    <header class="ad-heading">
      <div class="ad-brand">
        <svg class="ad-radar" viewBox="0 0 56 56" fill="none" aria-hidden="true">
          <circle cx="28" cy="28" r="25" fill="var(--accent-soft)" stroke="currentColor" stroke-opacity=".2"/>
          <circle cx="28" cy="28" r="20.4" stroke="currentColor" stroke-dasharray="1 3.94" stroke-width="2"/>
          <path d="M28 2a26 26 0 0 1 26 26M28 54A26 26 0 0 1 2 28" stroke="currentColor" stroke-linecap="round" stroke-width="1.5"/>
          <g class="ad-sweep"><path d="M28 28V4a24 24 0 0 1 23 17Z" fill="currentColor" opacity=".13"/><path d="m28 28 23-7" stroke="currentColor"/></g>
          <path d="M28 12.6c4.2 3.3 8.8 5.2 13 6v9.7C41 36 33.4 41 28 43.6 22.6 41 15 36 15 28.3v-9.7c4.2-.8 8.8-2.7 13-6Z" fill="var(--surface-solid)" stroke="currentColor" stroke-width="2" />
          <path d="m22 28 4 4 8.5-9" stroke="var(--state-good)" stroke-width="2.8" stroke-linecap="round" stroke-linejoin="round"/>
        </svg>
        <div>
          <h1>防护中心</h1>
          <div class="ad-caption">
            <a v-if="policy" :href="href('policy')" class="ad-mode" :data-tone="!policy.current ? 'warn' : policy.settings.mode">
              <i/>{{ policy.current ? modes[policy.settings.mode] : '策略待复核' }}
            </a>
            <span v-if="overview" :title="stamp(overview.asOf)">{{ stamp(overview.asOf).slice(-8) }} 更新</span>
          </div>
        </div>
      </div>
      <div class="ad-actions">
        <button v-if="canInspectApps" class="ad-button ops-assist" aria-label="运营助手" @click="consult()"><Icon name="ai"/><span>运营助手</span></button>
        <label class="ad-auto" title="每 30 秒自动刷新"><input v-model="auto" aria-label="每 30 秒自动刷新" type="checkbox" @change="resume" />自动<span>刷新</span></label>
        <button class="ad-button ad-refresh" :disabled="busy" title="刷新数据" aria-label="刷新数据" @click="load()">
          <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" aria-hidden="true">
            <path d="M20 11a8 8 0 1 0-2 6m2-13v7h-7"/>
          </svg>
        </button>
        <button v-if="canEnroll && overview" class="ad-button ad-primary" :disabled="!access || access.busy" @click="access?.create()"><Icon name="plus"/>{{ tab === 'alerts' ? '创建订阅' : '新增来源' }}</button>
        <a v-else-if="tab !== 'collection'" class="ad-button ad-primary" :href="href('collection')"><Icon name="integrations"/>接入数据</a>
      </div>
    </header>
    <nav class="ad-tabs" aria-label="防护中心视图">
      <a v-for="[key,title] in visibleTabs" :key="key" :aria-label="title" :href="href(key)" :aria-current="tab === key ? 'page' : undefined">
        <span class="ad-long">{{ title }}</span><span class="ad-short">{{ shortTabs[key] }}</span><span v-if="key === 'cases' && summary?.open" class="ad-badge">{{ count(summary.open) }}</span>
      </a>
    </nav>
    <div v-if="error" class="ad-banner" role="alert">
      <span>{{ error }}{{ overview ? ' 当前显示上次成功读取的结果。' : '' }}</span>
      <button class="ad-link" @click="load()">重试</button>
    </div>
    <div v-if="!overview && !error" role="status" class="ad-empty">正在同步工作区防护记录…</div>
    <template v-if="overview && summary">
      <div v-if="policy && !policy.current" class="ad-banner" role="alert">
        <span>策略与当前网关或负责人授权不一致，自动隔离已暂停。{{ policy.settings.mode === 'protect' && policy.settings.repairText ? '已选脱敏凭据在重新核对之前拒绝新调用。' : '' }}</span>
        <a :href="href('policy')" class="ad-link">核对策略</a>
      </div>
      <template v-if="tab === 'cases'">
        <section class="ad-snapshot" aria-label="防护摘要">
          <button class="ad-stat" @click="filter({ state: 'active', priority: '1', origin: '', lane: '' })">
            <span>高优先级预警</span><strong :class="{ 'ad-risk': summary.critical }">{{ count(summary.critical) }}</strong>
            <small>未结案 P1</small>
          </button>
          <div class="ad-stat"><span>网关阻断</span><strong>{{ count(summary.blocked) }}</strong><small>近 24 小时 · 次</small></div>
          <button class="ad-stat" @click="filter({ state: 'held', priority: '', origin: '', lane: '' })">
            <span>隔离中</span><strong>{{ count(overview.holds.length) }}</strong><small>当前凭据 · 个</small>
          </button>
          <a class="ad-stat" :href="href('history')"><span>自动脱敏复检</span><strong>{{ count(summary.repairs) }}</strong><small>近 24 小时 · 次</small></a>
          <DefenseTrend :trend="overview.trend" :total="summary.alerts" />
        </section>
        <DefenseQueue :overview="overview" :filters="filters" :rows="cases" :root="root" :loading="busy"
          @filter="filter" @inspect="inspect" />
      </template>
      <SecurityWorkQueue v-else-if="tab === 'work'" :key="recordId + '/' + contextId" :workspace="workspace"
        :context="recordId" :scope-id="safeId(contextId)" :as-of="overview.asOf"
        @inspect="inspect" @reload="load()" @session-expired="emit('sessionExpired')" />
      <DefenseAccess v-else-if="tab === 'collection' || tab === 'alerts'" :key="tab" ref="access" @inspect="inspect"
        :alerts="tab === 'alerts'" :workspace="workspace" :overview="overview" @reload="load()" @session-expired="emit('sessionExpired')" />
      <DefenseQuality v-else-if="tab === 'quality'" :workspace="workspace" :as-of="overview.asOf" @session-expired="emit('sessionExpired')" />
      <DefenseLandscape v-else-if="tab === 'landscape'" :workspace="workspace" :as-of="overview.asOf" :application="portrait" @chosen="portrait = ''" @session-expired="emit('sessionExpired')" />
      <DefensePolicyPanel v-else-if="tab === 'policy'" :workspace="workspace" :overview="overview" @reload="load()" @session-expired="emit('sessionExpired')" />
      <DefenseHistory v-else :workspace="workspace" @consult="consult" :overview="overview" @session-expired="emit('sessionExpired')" @inspect="inspect" />
      <DefenseCasePanel v-if="selected" :key="selected + '/' + anchor" @consult="consult" :id="selected" :anchor="anchor" :workspace="workspace" :overview="overview"
        @inspect="inspect" @close="closeCase" @reload="load()" @session-expired="emit('sessionExpired')" />
      <DefenseAssistant v-if="assistant && canInspectApps" :workspace="workspace" :initial="assistant"
        @inspect="inspect" @close="assistant = undefined" @app="showApp" @session-expired="emit('sessionExpired')" />
    </template>
  </div>
</template>
