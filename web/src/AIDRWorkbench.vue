<script setup lang="ts">
import { investigationModule } from './investigation-module.ts'
import { computed, ref, shallowRef, watch } from 'vue'
import { formatDate, workspacePath, type Workspace } from './api'
import {
  aidrTabs, allSourceLabels, eventIndex, eventLabels, filteredEvents, priorities, shortRef,
  sourceLabels, sourceSummary, validSnapshot, tracewingHref, timeline,
  type AIDRSource, type AIDRTab, type Finding,
} from './aidr'
import DefenseDialog from './DefenseDialog.vue'
import { useEvidenceWindow } from './useEvidenceWindow'
import AIDRSources from './AIDRSources.vue'
import AIDRResponse from './AIDRResponse.vue'
import Icon from './Icon.vue'
import './ai-defense.css'
import './defense-operations.css'
import './aidr.css'

const props = defineProps<{ workspace: Workspace; tab: string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const base = workspacePath(props.workspace.slug) + '/ai-security/aidr'
const tab = computed<AIDRTab>(() => Object.hasOwn(aidrTabs, props.tab) ? props.tab as AIDRTab : 'findings')
const showWindow = computed(() => tab.value === 'findings' || tab.value === 'events')
const priority = ref('')
const channel = ref<AIDRSource | ''>('')
const query = ref('')
const page = ref(1)
const ledger = ref<HTMLElement>()
const size = 12
const open = shallowRef<Finding>()
const { snapshot, hours, error, loading, auto, load, tick } = useEvidenceWindow(base,
  validSnapshot, () => !!open.value, () => page.value === 1 && showWindow.value, () => emit('sessionExpired'))
const eventMap = computed(() => eventIndex(snapshot.value?.events ?? []))
const evidenceSources = (f: Finding) => new Set(f.evidence.map(id => eventMap.value.get(id)!.source))
const coverage = computed(() => sourceSummary(snapshot.value?.events ?? []))
const high = computed(() => snapshot.value?.findings.filter(f => f.severity === 'P1').length ?? 0)
const events = computed(() => tab.value === 'events'
  ? filteredEvents(snapshot.value?.events ?? [], channel.value, priority.value, query.value) : [])
const findings = computed(() => (snapshot.value?.findings ?? []).filter(f =>
  matches(f) && (!channel.value || evidenceSources(f).has(channel.value))))
const total = computed(() => tab.value === 'events' ? events.value.length : findings.value.length)
const pageCount = computed(() => Math.max(1, Math.ceil(total.value / size)))
const filtered = computed(() => !!(priority.value || channel.value || query.value))
const frozen = computed(() => !!open.value || page.value > 1)
function matches(f: Finding) {
  const q = query.value.trim().toLowerCase()
  return (!priority.value || priority.value === f.severity) &&
    (!q || [f.entityRef, f.title, f.rule, ...f.evidence].some(s => s.toLowerCase().includes(q)))
}
function slice<T>(items: T[]) { return items.slice((page.value - 1) * size, page.value * size) }
function reset() { priority.value = ''; channel.value = ''; query.value = ''; page.value = 1 }
function href(to: AIDRTab) { return home + 'aidr' + (to === 'findings' ? '' : '?tab=' + to) }
watch(tab, () => {
  reset()
  open.value = undefined
  void load()
})
watch(pageCount, max => { page.value = Math.min(page.value, max) })
watch(hours, reset)
watch([priority, channel, query], () => { page.value = 1; ledger.value?.scrollTo(0,0) })
watch(page, () => ledger.value?.scrollTo(0,0))
</script>

<template>
  <div class="ad-center tw-desk">
    <header class="ad-heading">
      <div>
        <h1>AIDR</h1>
        <div class="ad-caption">
          <strong>AI 检测与响应</strong>
          <time v-if="snapshot" :datetime="snapshot.generatedAt">{{ formatDate(snapshot.generatedAt, true) }} 更新</time>
        </div>
      </div>
      <div class="ad-actions">
        <div v-if="showWindow" class="ad-group" role="group" aria-label="观测范围">
          <button :aria-pressed="hours === 24" @click="load(24)">近 24 小时</button>
          <button :aria-pressed="hours === 168" @click="load(168)">近 7 天</button>
        </div>
        <label v-if="showWindow" class="ad-auto">
          <input v-model="auto" type="checkbox" @change="tick" />{{ frozen && auto ? '已暂停刷新' : '30 秒刷新' }}
        </label>
        <button class="ad-button" :disabled="loading" @click="load()"><Icon name="automation"/>{{ loading ? '刷新中' : '刷新' }}</button>
      </div>
    </header>
    <nav class="ad-tabs" aria-label="AIDR 视图">
      <a v-for="(name,key) in aidrTabs" :key="key" :href="href(key)" :aria-current="tab === key ? 'page' : undefined">
        {{ name }}
      </a>
    </nav>
    <div v-if="error" class="ad-banner" role="alert">
      {{ error }}{{ snapshot ? ' 下方保留上次成功读取的记录。' : '' }}
      <button class="ad-link" :disabled="loading" @click="load()">重试</button>
    </div>
    <div v-if="!snapshot && !error" class="ad-empty" role="status">正在核对运行回执与多源事件…</div>
    <template v-if="snapshot">
      <template v-if="showWindow">
        <section class="ad-panel tw-stats" aria-label="当前观测范围">
          <a class="ad-stat" :href="href('events')" @click="reset">
            <span>已观测事件</span><strong>{{ snapshot.events.length.toLocaleString('zh-CN') }}</strong>
            <small>{{ coverage.filter(row => row.count).length }} 类来源有记录</small>
          </a>
          <a class="ad-stat" :href="href('findings')" @click="reset">
            <span>风险线索</span><strong>{{ snapshot.findings.length }}</strong>
            <small :class="{ 'ad-risk': high }">{{ high }} 条 P1 线索</small>
          </a>
          <a class="ad-stat" :href="home + 'ai-security/agent-behavior'">
            <span>已核对网关步骤</span>
            <strong>{{ snapshot.verifiedSteps }} <small>/ {{ snapshot.scannedSteps }}</small></strong>
            <small>{{ snapshot.scannedSteps ? '已扫描 ' + snapshot.scannedSteps + ' 步' : '未见任务步骤' }}</small>
          </a>
          <a class="ad-stat" :href="home + 'ai-security/continuous-verification'">
            <span>回执待核对</span><strong>{{ snapshot.scannedSteps - snapshot.verifiedSteps }}</strong>
            <small>持续验证 ↗</small>
          </a>
        </section>
        <div v-if="snapshot.truncated" class="ad-banner" role="status">受保留期限或数量上限影响，本次观测范围不完整。统计和筛选仅涵盖已返回的记录。请缩短时间范围或核对原始来源。</div>
      </template>

      <AIDRResponse v-if="tab === 'response'" :workspace="workspace" :snapshot="snapshot" :disabled="loading || !!error"
        @reload="load()" @session-expired="emit('sessionExpired')" />
      <AIDRSources v-else-if="tab === 'sources'" :workspace="workspace" :as-of="snapshot.generatedAt"
        :can-configure="snapshot.canConfigure && !error" @session-expired="emit('sessionExpired')" />
      <div v-else class="tw-columns">
        <section class="ad-panel tw-ledger" :aria-busy="loading">
          <div class="ad-panel-head">
            <div>
              <h2>{{ tab === 'findings' ? '关联风险线索' : '多源事件' }} · {{ total }}</h2>
              <p v-if="tab === 'findings'">按任务或设备关联事件，选择线索核对时间线和可能影响。</p>
              <p v-else>浏览器与终端事件只反映受管范围内的活动。选择引用可按相同标识筛选。</p>
            </div>
          </div>
          <div class="tw-filters">
            <input v-model.trim="query" type="search" maxlength="160" aria-label="搜索当前列表"
              :placeholder="tab === 'events' ? '事件、产品或引用' : '线索、规则或引用'" />
            <select v-model="priority" aria-label="优先级">
              <option value="">全部优先级</option>
              <option v-for="p in priorities" :key="p">{{ p }}</option>
              <option v-if="tab === 'events'" value="info">信息</option>
            </select>
            <select v-model="channel" aria-label="来源类别">
              <option value="">全部来源</option>
              <option v-for="(label,id) in sourceLabels" :key="id" :value="id">{{ label }}</option>
            </select>
            <button v-if="filtered" class="ad-link" @click="reset">清除</button>
          </div>
          <div v-if="!total" class="ad-empty" role="status">
            <Icon :name="filtered ? 'filter' : 'data-flows'"/>
            <template v-if="filtered">
              <strong>当前筛选没有匹配项</strong>
              <button class="ad-link" @click="reset">清除筛选</button>
            </template>
            <template v-else-if="!snapshot.events.length">
              <strong>所选时间内没有事件</strong>
              <p>请先接入终端、安全系统或 AI 网关。没有收到记录的范围仍需核实。</p>
              <a class="ad-button ad-primary" :href="href('sources')"><Icon name="integrations"/>接入来源</a>
            </template>
            <template v-else>
              <strong>已返回的事件未触发关联规则</strong>
              <a class="ad-link" :href="href('events')">核对事件和采集范围 <Icon name="arrow"/></a>
            </template>
          </div>
          <div v-else ref="ledger" class="tw-rows" role="region" tabindex="0" :aria-label="aidrTabs[tab] + '列表'">
            <template v-if="tab === 'findings'">
              <button v-for="f in slice(findings)" :key="f.key" class="tw-row" @click="open = f">
                <span class="ad-priority" :data-p="f.severity.slice(1)">{{ f.severity }}</span>
                <span class="tw-record">
                  <strong>{{ f.title }}</strong>
                  <small>{{ Array.from(evidenceSources(f), s => allSourceLabels[s]).join(' · ') }} · {{ f.evidence.length }} 条证据</small>
                  <small class="mono">{{ shortRef(f.entityRef) }}</small>
                </span>
                <span class="tw-side">
                  <span>查看线索 ›</span>
                  <small>{{ formatDate(f.at, true).slice(5) }}</small>
                </span>
              </button>
            </template>
            <template v-else>
              <article v-for="e in slice(events)" :key="e.id" class="tw-row">
                <span class="ad-priority" :data-p="e.severity.slice(1)">{{ e.severity === 'info' ? '信息' : e.severity }}</span>
                <div class="tw-record">
                  <strong>{{ eventLabels[e.kind] }}</strong>
                  <small>{{ allSourceLabels[e.source] }}{{ e.sourceId ? ' #' + e.sourceId : '' }}{{ e.product ? ' · ' + e.product : '' }}</small>
                  <button class="ad-link mono" :title="e.entityRef" :aria-label="'按引用筛选 ' + e.entityRef" @click="query = e.entityRef">{{ shortRef(e.entityRef) }}</button>
                </div>
                <div class="tw-side">
                  <time :datetime="e.observedAt">{{ formatDate(e.observedAt, true).slice(5) }}</time>
                  <small class="mono">{{ e.id }}</small>
                  <a v-if="e.defenseCaseId" class="ad-link" :href="home + 'ai-defense/' + e.defenseCaseId">预警 #{{ e.defenseCaseId }}</a>
                </div>
              </article>
            </template>
          </div>
          <div v-if="pageCount > 1" class="ad-pager">
            <small>{{ total }} 条 · 每页 {{ size }} 条</small>
            <div class="ad-actions">
              <button class="ad-button" :disabled="page === 1" @click="page--">上一页</button>
              <span aria-live="polite">第 {{ page }} / {{ pageCount }} 页</span>
              <button class="ad-button" :disabled="page === pageCount" @click="page++">下一页</button>
            </div>
          </div>
        </section>

        <aside v-if="showWindow" class="ad-panel ad-padded tw-coverage">
          <div class="ad-between"><h2>来源分布</h2><a class="ad-link" :href="href('sources')">管理接入</a></div>
          <div class="tw-bars" role="group" aria-label="按事件来源筛选">
            <button v-for="row in coverage" :key="row.source" :aria-pressed="channel === row.source"
              :title="row.latest ? '最近观测 ' + formatDate(row.latest, true) : '没有返回记录'"
              @click="channel = channel === row.source ? '' : row.source">
              <span>{{ row.label }}</span>
              <span class="tw-track"><i :style="{width: (row.count / Math.max(1, snapshot.events.length)) * 100 + '%'}"/></span>
              <b>{{ row.count }}</b>
            </button>
          </div>
          <small>按全部已返回事件计数。选择来源筛选列表，再次选择取消。</small>
          <div class="ad-block">
            <a class="ad-link" :href="home + 'ai-security/inventory?tab=endpoints'">核对端侧 AI 资产 <Icon name="arrow"/></a>
            <a class="ad-link" :href="home + 'ai-defense?tab=alerts'">配置 SIEM 告警订阅 <Icon name="arrow"/></a>
          </div>
        </aside>
      </div>
      <DefenseDialog v-if="open" side :title="open.title" :hint="'AIDR · ' + open.severity" @close="open = undefined">
        <p>{{ open.impact }}</p>
        <details>
          <summary class="tw-summary">完整对象引用及规则</summary>
          <code>{{ open.entityRef }}</code><small>{{ open.rule }}</small>
        </details>
        <section class="ad-block">
          <h3>关联事件 · {{ open.evidence.length }}</h3>
          <ol class="ad-timeline" aria-label="事件时间线">
            <li v-for="e in timeline(open, eventMap)" :key="e.id" :class="{ 'is-anchor': e.severity === 'P1' }">
              <div class="ad-between">
                <strong>{{ eventLabels[e.kind] }}</strong>
                <time :datetime="e.observedAt">{{ formatDate(e.observedAt, true) }}</time>
              </div>
              <small>{{ allSourceLabels[e.source] }} · {{ e.id }}</small>
              <a v-if="e.defenseCaseId" class="ad-link" :href="home + 'ai-defense/' + e.defenseCaseId">核对预警 #{{ e.defenseCaseId }} <Icon name="arrow"/></a>
            </li>
          </ol>
        </section>
        <div class="ad-note"><strong>处置建议</strong><p>{{ open.recommendation }}</p></div>
        <template #footer>
          <a class="ad-link" :href="href('response')">查看响应策略</a>
          <a class="ad-button ad-primary" :href="tracewingHref(home, open, hours)">在 {{ investigationModule.name }} 中调查 <Icon name="arrow"/></a>
        </template>
      </DefenseDialog>
    </template>
  </div>
</template>
