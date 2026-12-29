<script setup lang="ts">
import { investigationModule } from './investigation-module.ts'
import { computed, ref, shallowRef, watch } from 'vue'
import { formatDate, workspacePath, type Workspace } from './api'
import {
  allSourceLabels, caseStates, caseStatusLabel, controlNames, eventIndex, eventLabels, followUpLabels, priorities, shortRef, tracewingTabs,
  resolveInvestigation, validTracewing, verificationResults, type Finding, type InvestigationCase,
} from './aidr'
import { useEvidenceWindow } from './useEvidenceWindow'
import TracewingAutomation from './TracewingAutomation.vue'
import TracewingInvestigation from './TracewingInvestigation.vue'
import Icon from './Icon.vue'
import './ai-defense.css'
import './aidr.css'

const props = defineProps<{ workspace: Workspace; tab: string; findingKey: string; initialHours: number }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const base = workspacePath(props.workspace.slug) + '/ai-security/tracewing'
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/' + investigationModule.path
type Tab = keyof typeof tracewingTabs
const tab = computed<Tab>(() => Object.hasOwn(tracewingTabs, props.tab) ? props.tab as Tab : 'cases')
const open = shallowRef<{ finding: Finding; record?: InvestigationCase }>()
const page = ref(1)
const size = 12
const query = ref('')
const priority = ref('')
const status = ref('')
const ledger = ref<HTMLElement>()
const requested = ref(props.findingKey)
const unavailable = ref(false)
const { snapshot, hours, error, loading, load, auto, tick } = useEvidenceWindow(base, validTracewing,
  () => !!open.value, () => tab.value !== 'automation' && page.value === 1,
  () => emit('sessionExpired'), props.initialHours === 168 ? 168 : 24)
const events = computed(() => eventIndex(snapshot.value?.events ?? []))
const linked = computed(() => new Map(snapshot.value?.cases.map(c => [c.finding.key, c])))
const checks = computed(() => (snapshot.value?.events ?? []).filter(e => e.source === 'control'))
const verified = computed(() => checks.value.filter(e => e.kind === 'control_verified'))
const controls = computed(() => (snapshot.value?.findings ?? []).filter(f => source(f) === 'control'))
const signals = computed(() => (snapshot.value?.findings ?? []).filter(f => source(f) !== 'control'))
const pending = computed(() => (snapshot.value?.cases ?? []).filter(c => c.status !== 'closed'))
const active = computed(() => tab.value === 'checks' ? controls.value : signals.value)
const rows = computed(() => active.value.filter(f => match(f)))
const cases = computed(() => (snapshot.value?.cases ?? []).filter(c =>
  (!status.value || c.status === status.value) && match(c.finding, '#' + c.id + ' ' + (c.automatic ? '自动' : '手动') + ' ' + caseStatusLabel(c))))
const total = computed(() => tab.value === 'cases' ? cases.value.length : rows.value.length)
const pageCount = computed(() => Math.max(1, Math.ceil(total.value / size)))
const filtered = computed(() => !!(query.value || priority.value || status.value))

function href(to: Tab) { return home + (to === 'cases' ? '' : '?tab=' + to) }
function source(f: Finding) { return events.value.get(f.evidence[0])!.source }
function visible<T>(items: T[]) { return items.slice((page.value - 1) * size, page.value * size) }
function match(f: Finding, extra = '') {
  const q = query.value.trim().toLowerCase()
  return (!priority.value || priority.value === f.severity) &&
    (!q || [extra, f.title, f.rule, f.entityRef, events.value.get(f.evidence[0])?.applicationRef || '', ...f.evidence].some(s => s.toLowerCase().includes(q)))
}
function reset() { query.value = priority.value = status.value = ''; page.value = 1 }
function syncCase(record: InvestigationCase) {
  const current = snapshot.value
  if (!current) return
  const items = [record, ...current.cases.filter(c => c.id !== record.id)]
  snapshot.value = { ...current, cases: items.slice(0,100), casesLimited: current.casesLimited || items.length > 100 }
}
function dismiss() {
  open.value = undefined
  void load()
}
watch(snapshot, next => {
  if (!next || !requested.value) return
  open.value = resolveInvestigation(next, requested.value)
  unavailable.value = !open.value
  requested.value = ''
})
watch(tab, () => {
  reset()
  open.value = undefined
  unavailable.value = false
  void load()
})
watch(hours, reset)
watch([priority, query, status], () => { page.value = 1; ledger.value?.scrollTo(0,0) })
watch(pageCount, max => { page.value = Math.min(max, page.value) })
watch(page, () => ledger.value?.scrollTo(0,0))
</script>

<template>
  <div class="ad-center tw-desk">
    <header class="ad-heading">
      <div>
        <h1>{{ investigationModule.name }}</h1>
        <div class="ad-caption">
          <strong>防护核验与安全调查</strong>
          <time v-if="snapshot" :datetime="snapshot.generatedAt">{{ formatDate(snapshot.generatedAt, true) }} 更新</time>
        </div>
      </div>
      <div class="ad-actions">
        <div v-if="tab === 'findings'" class="ad-group" role="group" aria-label="线索时间范围">
          <button :aria-pressed="hours === 24" @click="load(24)">近 24 小时</button>
          <button :aria-pressed="hours === 168" @click="load(168)">近 7 天</button>
        </div>
        <label v-if="tab !== 'automation'" class="ad-auto"><input v-model="auto" type="checkbox" @change="tick" />{{ page > 1 && auto ? '已暂停刷新' : '30 秒刷新' }}</label>
        <button class="ad-button" :disabled="loading" @click="load()">
          <Icon name="automation"/>{{ loading ? '读取中' : tab === 'checks' ? '重新核验' : '刷新' }}
        </button>
        <a v-if="tab !== 'checks'" class="ad-button ad-primary" :href="href('checks')"><Icon name="checks"/>防护核验</a>
      </div>
    </header>
    <nav class="ad-tabs" :aria-label="investigationModule.name + ' 视图'">
      <a v-for="(label,key) in tracewingTabs" :key="key" :href="href(key)" :aria-current="tab === key ? 'page' : undefined">
        {{ label }}<span v-if="key === 'cases' && pending.length" class="ad-badge" :aria-label="pending.length + ' 项未结案'">{{ pending.length }}</span>
      </a>
    </nav>
    <div v-if="error" class="ad-banner" role="alert">
      {{ error }}{{ snapshot ? ' 下方保留上次成功读取的记录。' : '' }}
      <button class="ad-link" :disabled="loading" @click="load()">重试</button>
    </div>
    <div v-else-if="unavailable" class="ad-banner" role="status">
      原线索已更新、超出范围或不在当前列表内，请重新核对证据。
      <button class="ad-link" @click="unavailable = false">知道了</button>
    </div>
    <div v-if="!snapshot && !error" class="ad-empty" role="status">正在核验配置与调查证据…</div>
    <template v-if="snapshot">
      <TracewingAutomation v-if="tab === 'automation'" :workspace="workspace" :snapshot="snapshot"
        :disabled="loading || !!error" @reload="load()" @session-expired="emit('sessionExpired')" />
      <template v-else>
        <section v-if="tab === 'cases'" class="ad-panel tw-stats" :aria-label="investigationModule.name + ' 调查摘要'">
          <a class="ad-stat" :href="href('checks')">
            <span>防护核验</span><strong>{{ checks.length }}</strong><small>{{ controls.length }} 条需调查的线索</small>
          </a>
          <a class="ad-stat" :href="href('findings')">
            <span>运行线索</span><strong>{{ signals.length }}</strong><small>近 {{ hours === 168 ? '7 天' : '24 小时' }}</small>
          </a>
          <button class="ad-stat" @click="reset(); status = 'review'">
            <span>待复核</span><strong>{{ pending.filter(c => c.status === 'review').length }}</strong><small>筛选调查记录</small>
          </button>
          <a class="ad-stat" :href="href('automation')">
            <span>自动调查</span><strong>{{ snapshot.automation.enabled ? '开启' : '关闭' }}</strong><small>{{ snapshot.automation.workerFailures ? '执行待核实' : 'P1 线索' }}</small>
          </a>
        </section>
        <div v-if="snapshot.truncated" class="ad-banner" role="status">受保留期限或数量上限影响，部分证据未纳入本轮分析。筛选与指标以返回的记录为准。</div>
        <section class="ad-panel tw-ledger tw-ledger-only" :aria-busy="loading">
          <div class="ad-panel-head">
            <div v-if="tab === 'cases'">
              <h2>调查记录 · {{ total }}</h2>
              <p>{{ snapshot.casesLimited ? '仅展示最近更新的 100 项。' : '每项调查保留建档时的证据。' }}打开调查可查看研判结果、复测或导出脱敏报告。</p>
            </div>
            <div v-else-if="tab === 'checks'">
              <h2>当前防护核验</h2>
              <p>直接检查工作区配置及已有回执，无需接入终端或外部模型。每次读取都会重新核验。</p>
              <p>本次核验 {{ checks.length }} 项，其中 {{ verified.length }} 项通过，产生 {{ controls.length }} 条线索。</p>
            </div>
            <div v-else>
              <h2>可调查线索 · {{ total }}</h2>
              <p>从运行记录中选一条线索，先查看事件时间线和影响范围，再保存调查。</p>
            </div>
            <a v-if="tab === 'cases'" class="ad-button" :href="href('findings')"><Icon name="plus"/>从线索发起调查</a>
          </div>
          <div v-if="tab === 'cases' ? snapshot.cases.length : active.length" class="tw-filters">
            <input v-model.trim="query" type="search" maxlength="160" aria-label="搜索当前列表" :placeholder="tab === 'cases' ? '编号、线索、引用或结论' : '线索、规则或引用'"/>
            <select v-model="priority" aria-label="调查优先级">
              <option value="">全部优先级</option>
              <option v-for="p in priorities" :key="p">{{ p }}</option>
            </select>
            <select v-if="tab === 'cases'" v-model="status" aria-label="调查状态">
              <option value="">全部状态</option>
              <option v-for="(label,key) in caseStates" :key="key" :value="key">{{ label }}</option>
            </select>
            <button v-if="filtered" class="ad-link" @click="reset">清除筛选</button>
          </div>
          <div v-if="!total" class="ad-empty" role="status">
            <Icon :name="filtered ? 'filter' : 'audit'"/>
            <template v-if="filtered">
              <strong>当前筛选没有匹配项</strong>
              <button class="ad-link" @click="reset">清除筛选</button>
            </template>
            <template v-else-if="tab === 'checks'">
              <strong>{{ checks.length ? '当前核验未返回可调查线索' : '尚无可核对的控制项' }}</strong>
              <p>核验结果仅对应已覆盖的配置及记录。</p>
            </template>
            <template v-else>
              <strong>{{ tab === 'cases' ? '暂无调查记录' : '此时间段暂无可调查的运行线索' }}</strong>
              <p>可以直接核验工作区防护配置，核对未发布的策略、授权缺口或回执异常。</p>
              <a class="ad-link" :href="href('checks')">查看防护核验结果 <Icon name="arrow"/></a>
            </template>
          </div>
          <div v-else ref="ledger" class="tw-rows" role="region" tabindex="0" :aria-label="tracewingTabs[tab] + '列表'">
            <template v-if="tab === 'cases'">
              <button v-for="c in visible(cases)" :key="c.id" class="tw-row" @click="open = { finding: c.finding, record: c }">
                <span class="ad-priority" :data-p="c.finding.severity.slice(1)">{{ c.finding.severity }}</span>
                <span class="tw-record">
                  <strong>#{{ c.id }} · {{ c.finding.title }}</strong>
                  <small>{{ c.automatic ? '自动调查' : '手动调查' }} · {{ c.events.length }} 条证据 · {{ c.verification ? '草稿策略回归' + verificationResults[c.verification.result] : '未关联草稿策略回归' }}</small>
                  <small v-if="c.verification">{{ followUpLabels[c.verification.followUp] }}</small>
                </span>
                <span class="tw-side"><span>{{ caseStatusLabel(c) }} ›</span><small>{{ formatDate(c.updatedAt, true) }}</small></span>
              </button>
            </template>
            <template v-else>
              <button v-for="f in visible(rows)" :key="f.key" class="tw-row" @click="open = { finding: f, record: linked.get(f.key) }">
                <span class="ad-priority" :data-p="f.severity.slice(1)">{{ f.severity }}</span>
                <span class="tw-record">
                  <strong>{{ f.title }}</strong>
                  <small>{{ allSourceLabels[source(f)] }} · {{ f.evidence.length }} 条证据 · {{ shortRef(events.get(f.evidence[0])?.applicationRef || f.entityRef) }}</small>
                </span>
                <span class="tw-side">
                  <span>{{ linked.has(f.key) ? '查看调查' : '核对线索' }} ›</span>
                  <small>{{ formatDate(f.at, true) }}</small>
                </span>
              </button>
            </template>
          </div>
          <div v-if="pageCount > 1" class="ad-pager">
            <small>{{ total }} 项 · 第 2 页起暂停自动刷新</small>
            <div class="ad-actions">
              <button class="ad-button" :disabled="page === 1" @click="page--">上一页</button>
              <span aria-live="polite">第 {{ page }} / {{ pageCount }} 页</span>
              <button class="ad-button" :disabled="page === pageCount" @click="page++">下一页</button>
            </div>
          </div>
          <details v-if="tab === 'checks' && verified.length" class="ad-help">
            <summary>查看已通过项的证据引用（{{ verified.length }}）</summary>
            <div class="tw-rows" role="region" tabindex="0" aria-label="通过项的依据">
              <div v-for="e in verified" :key="e.id" class="tw-source">
                <strong>{{ e.control ? controlNames[e.control] : '核验' }} · {{ eventLabels[e.kind] }} · {{ shortRef(e.applicationRef || e.entityRef) }}</strong><small>{{ formatDate(e.observedAt,true) }} · {{ e.id }}</small>
              </div>
            </div>
          </details>
        </section>
      </template>
      <TracewingInvestigation v-if="open" :workspace="workspace" :record="open.record" :finding="open.finding"
        :events="snapshot.events" :hours="hours" :can-operate="snapshot.canOperate && !error"
        @session-expired="emit('sessionExpired')" @saved="syncCase" @close="dismiss" />
    </template>
  </div>
</template>
