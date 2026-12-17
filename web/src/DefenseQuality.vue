<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { ApiError, describeError, request, workspacePath, type Workspace } from './api'
import { count, stageLabels, stamp } from './ai-defense'
import { qualityTotals, ratio, rejectedEvents, submitted, type Quality } from './defense-operations'
import Icon from './Icon.vue'

const props = defineProps<{ workspace:Workspace; asOf:string }>()
const emit = defineEmits<{ sessionExpired:[] }>()
const root = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const hours = ref(24)
const source = ref(0)
const mode = ref<'observer'|'discovery'>()
const data = shallowRef<Quality>()
const options = shallowRef<Pick<Quality['sources'][number],'id'|'name'>[]>([])
const error = ref('')
const loading = ref(false)
const failedOnly = ref(false)
const filter = ref<'all'|'problem'|'duplicate'|'limited'>('all')
const focus = ref(-1)
const expanded = ref(0)
const recentLimit = ref(10)
const discovery = computed(() => mode.value==='discovery')
const sources = computed(() => (data.value?.sources || []).filter(s => !source.value || s.id === source.value))
const totals = computed(() => qualityTotals(sources.value))
const trend = computed(() => data.value?.trend || [])
const peak = computed(() => Math.max(1,...trend.value.map(b => b.batches)))
const bin = computed(() => trend.value[focus.value])
const anomalies = computed(() => sources.value.filter(s => s.failed || ['source_owner','feed_silent','feed_blocked','feed_stale'].includes(s.status)))
const runs = computed(() => data.value?.discovery || [])
const visibleRuns = computed(() => runs.value.filter(r => !failedOnly.value || r.errors))
function sum(key:'runs'|'errors'|'sampled'|'metadata'|'ruleRuns') { return runs.value.reduce((n,r) => n + r[key],0) }
const recent = computed(() => (data.value?.recent || []).filter(({summary:b}) =>
  filter.value==='all' || (filter.value==='problem' ? b.failed : filter.value==='duplicate' ? b.duplicates : b.limited)))
const hints:Record<string,[string,string]> = {
  accepted:['已接收','批次已写入。通过采集接入页查看观测明细。'],
  duplicate:['包含重复','相同事件只写入一次。请检查发送端是否重试、是否已收到确认。'],
  unsupported:['格式不支持','核对采集器协议版本和事件格式，再用兼容的转发器重新提交。'],
  invalid:['事件无效','检查字段类型、枚举和标识。批次中其他事件需一起重发。'],
  window:['时间超窗','请校准采集器时钟。事件需在近 24 小时内，最多允许快 2 分钟。'],
  conflict:['标识冲突','同一标识对应不同内容，请核实来源是否重复使用事件编号。'],
  quota:['超过额度','按服务端重试提示降低发送速率，保留待发队列。'],
  envelope:['批次无效','请检查版本、批次编号和事件数量。'],
  unreadable:['批次不可读','检查 JSON 格式、请求大小与事件数量，无法推算这一批的事件数。'],
}
const discoveryErrors:Record<string,string> = { collection_failed:'采集失败', collection_timeout:'采集超时', rules_unavailable:'规则不可用', upstream_stale:'上游数据过期', other:'其他错误' }
function sourceName(id:number) { return data.value?.sources.find(s=>s.id===id)?.name || '来源 #' + id }
function binText(i:number) {
  const b = trend.value[i]
  if (!b) return ''
  return stamp(b.start).slice(0,-3) + ' – ' + stamp(trend.value[i+1]?.start ?? data.value?.asOf).slice(0,-3) + ' · ' + count(b.batches) + ' 批，失败 ' + count(b.failed) + ' 批'
}
function chooseSource(id:number) {
  source.value = id
  mode.value = 'observer'
}
let controller:AbortController|undefined
async function load(reset=false) {
  if (!reset && loading.value) return
  controller?.abort()
  const ctrl = new AbortController()
  controller = ctrl
  loading.value = true
  error.value = ''
  if (reset) {
    focus.value = -1
    expanded.value = 0
    recentLimit.value = 10
    data.value = undefined
  }
  const params = new URLSearchParams({hours:String(hours.value)})
  if (source.value) params.set('sourceId',String(source.value))
  try {
    const result = await request<Quality>(workspacePath(props.workspace.slug) + '/ai-defense/quality?' + params, {signal:ctrl.signal})
    if (ctrl.signal.aborted) return
    if (source.value && !result.sources.some(s=>s.id===source.value)) {source.value=0; return}
    if (!mode.value) mode.value = !result.sources.length && result.discovery.length ? 'discovery' : 'observer'
    options.value = result.sources.map(({id,name})=>({id,name}))
    data.value = result
  } catch (cause) {
    if (ctrl.signal.aborted) return
    if (cause instanceof ApiError && cause.status===401) emit('sessionExpired')
    else error.value = describeError(cause)
  } finally { if (controller===ctrl) loading.value = false }
}
watch([source,hours],() => load(true),{immediate:true})
watch(() => props.asOf,() => load())
onBeforeUnmount(() => controller?.abort())
</script>

<template>
  <div v-if="error" class="ad-banner" role="alert">{{ error }} <button class="ad-link" @click="load()">重试</button></div>
  <section class="ad-panel ops-quality" :aria-busy="loading">
    <div class="ad-panel-head">
      <div class="ops-switch">
        <button :aria-pressed="!discovery" @click="mode='observer'">AI 观测</button>
        <button :aria-pressed="discovery" @click="mode='discovery'">数据发现</button>
      </div>
      <div class="ad-actions">
        <select v-if="!discovery" v-model.number="source" aria-label="按观测来源筛选" :disabled="!options.length">
          <option :value="0">全部观测来源</option>
          <option v-for="s in options" :key="s.id" :value="s.id">{{ s.name }} · #{{ s.id }}</option>
        </select>
        <select v-model.number="hours" aria-label="采集统计时段">
          <option :value="1">近 1 小时</option><option :value="24">近 24 小时</option><option :value="168">近 7 天</option>
        </select>
      </div>
    </div>
    <div v-if="!data && loading" class="ad-empty" role="status">正在核对接收与采集记录…</div>
    <template v-else-if="data && !discovery">
      <div class="ops-quality-grid">
        <div>
          <div class="ad-between"><h2>观测接收质量</h2><span class="ad-dot" :data-tone="anomalies.length ? 'warn' : totals.batches ? 'good' : ''">{{ anomalies.length ? anomalies.length + ' 个来源需关注' : totals.batches ? '未见接收异常' : '暂无批次' }}</span></div>
          <div class="ops-total"><strong>{{ count(submitted(totals)) }}</strong> 条可计数事件 <small>来自 {{ count(totals.batches) }} 批</small></div>
          <div class="ops-meter" aria-hidden="true">
            <i :style="{flex:totals.accepted}"/><i :style="{flex:totals.duplicates}"/><i :style="{flex:rejectedEvents(totals)}"/>
          </div>
          <dl class="ops-key">
            <div><dt>新增入库</dt><dd>{{ count(totals.accepted) }}</dd></div>
            <div><dt>重复</dt><dd>{{ count(totals.duplicates) }}</dd></div>
            <div><dt>未入库</dt><dd>{{ count(rejectedEvents(totals)) }}</dd></div>
          </dl>
          <p v-if="totals.unreadable" class="ad-warn">另有 {{ count(totals.unreadable) }} 批不可读，未计入事件数。</p>
          <p v-if="rejectedEvents(totals)">格式不支持 {{ count(totals.unsupported) }} · 无效 {{ count(totals.invalid) }} · 超窗 {{ count(totals.outsideWindow) }} · 其他拒收 {{ count(totals.rejected) }}</p>
        </div>
        <figure class="ops-chart">
          <figcaption class="ad-between"><strong>批次趋势</strong><small>接收 {{ count(totals.batches-totals.failed) }} · <span class="ad-risk">失败 {{ count(totals.failed) }}</span></small></figcaption>
          <div class="ops-histogram" @mouseleave="focus=-1">
            <button v-for="(point,i) in trend" :key="point.start" :aria-label="binText(i)" :class="{active:i===focus}" @focus="focus=i" @blur="focus=-1" @mouseenter="focus=i" @click="focus=i">
              <i :style="{ height:(point.failed/peak*100)+'%' }"/><i :style="{ height:((point.batches-point.failed)/peak*100)+'%' }"/>
            </button>
          </div>
          <small v-if="bin" class="ops-time-label">{{ binText(focus) }}</small>
          <small v-else class="ad-between ops-time-label"><span>{{ stamp(data.since).slice(0,-3) }}</span><span>{{ stamp(data.asOf).slice(0,-3) }}</span></small>
        </figure>
      </div>
      <div class="ops-footline">
        <span>内容采样覆盖 <strong>{{ ratio(totals.checked,totals.accepted) }}</strong></span>
        <span>新增中采样 {{ count(totals.checked) }} 条，含受限 {{ count(totals.limited) }} 条</span>
        <a class="ad-link ad-push" :href="root+'ai-defense?tab=collection'">查看接入与观测 ↗</a>
      </div>
      <p v-if="!totals.batches" class="ops-note">该时段未收到可统计的批次。质量计数从本次升级开始，历史观测仍可在采集接入中查看。</p>
    </template>
    <template v-else-if="data">
      <div class="ops-kpis">
        <div><small>发现任务</small><strong>{{ count(sum('runs')) }}</strong></div>
        <div><small>采集失败</small><strong :class="{'ad-risk':sum('errors')}">{{ count(sum('errors')) }}</strong></div>
        <div><small>内容抽样成功</small><strong>{{ count(sum('sampled')) }}</strong></div>
        <div><small>未采集内容</small><strong>{{ count(sum('metadata')) }}</strong></div>
        <div><small>留有规则快照</small><strong>{{ count(sum('ruleRuns')) }}</strong></div>
      </div>
      <div class="ops-footline"><span>按运行次数统计。抽样与规则快照可来自同一次成功采集。</span><a class="ad-link ad-push" :href="root+'discovery'">查看采集任务 ↗</a></div>
    </template>
  </section>
  <template v-if="data && !discovery">
    <section v-if="data.sources.length" class="ad-panel">
      <div class="ad-panel-head"><h2>来源状态</h2><button v-if="source" class="ad-link" @click="source=0">显示全部来源</button></div>
      <div class="ad-grid-scroll" tabindex="0" role="region" aria-label="观测来源质量">
        <table class="ad-table ops-table">
          <thead><tr><th>来源 / 当前状态</th><th>最近业务事件</th><th>新增 / 重复</th><th>内容采样</th><th>失败批次</th><th>操作</th></tr></thead>
          <tbody><tr v-for="s in sources" :key="s.id">
            <td><strong>{{ s.name }}</strong><small :class="{'ad-warn': anomalies.includes(s)}">#{{ s.id }} · {{ stageLabels[s.status] || s.status }}</small></td>
            <td>{{ stamp(s.lastBusiness) }}</td><td>{{ count(s.accepted) }} / {{ count(s.duplicates) }}</td>
            <td>{{ ratio(s.checked,s.accepted) }}<small v-if="s.limited">{{ s.limited }} 条受限</small></td>
            <td :class="{'ad-risk':s.failed}">{{ count(s.failed) }} / {{ count(s.batches) }}</td>
            <td><button class="ad-link" @click="chooseSource(source ? 0 : s.id)">{{ source ? '清除筛选' : '仅看此源' }}</button></td>
          </tr></tbody>
        </table>
      </div>
    </section>
    <section class="ad-panel">
      <div class="ad-panel-head">
        <div><h2>接收批次</h2><p>展示所选范围最近 64 批，展开查看诊断。只保留计数和原因。</p></div>
        <select v-model="filter" aria-label="按批次结果筛选"><option value="all">全部批次</option><option value="problem">接收失败</option><option value="duplicate">包含重复</option><option value="limited">采样受限</option></select>
      </div>
      <div v-if="!recent.length" class="ad-empty">该范围暂无符合条件的批次。</div>
      <article class="ops-batch" v-for="b in recent.slice(0,recentLimit)" :key="b.id">
        <button :aria-expanded="expanded===b.id" @click="expanded=expanded===b.id?0:b.id">
          <span><strong>{{ sourceName(b.sourceId) }}</strong><small>批次 #{{ b.id }} · {{ stamp(b.receivedAt) }}</small></span>
          <span class="ad-dot" :data-tone="b.summary.failed?'warn':'good'">{{ hints[b.summary.reason]?.[0] || '需要检查' }}</span>
          <span>新增 {{ count(b.summary.accepted) }} · 重复 {{ count(b.summary.duplicates) }} · 拒收 {{ count(rejectedEvents(b.summary)) }}</span>
          <Icon name="chevron"/>
        </button>
        <div v-if="expanded===b.id" class="ops-expand">
          <p>{{ hints[b.summary.reason]?.[1] }}</p>
          <small v-if="b.summary.failed && !b.summary.unreadable">不支持 {{ b.summary.unsupported }} · 无效 {{ b.summary.invalid }} · 超窗 {{ b.summary.outsideWindow }} · 连带或其他拒收 {{ b.summary.rejected }}</small>
          <small v-else-if="!b.summary.failed">内容采样 {{ b.summary.checked }} · 其中受限 {{ b.summary.limited }}</small>
        </div>
      </article>
      <div v-if="recent.length > recentLimit" class="ops-footline"><button class="ad-link" @click="recentLimit+=10">显示更多批次</button></div>
    </section>
  </template>
  <section v-if="data && discovery" class="ad-panel">
    <div class="ad-panel-head"><h2>采集任务质量</h2><label class="ad-check"><input type="checkbox" v-model="failedOnly" />只看有失败的来源</label></div>
    <div v-if="visibleRuns.length" class="ad-grid-scroll" role="region" aria-label="数据发现运行质量" tabindex="0">
      <table class="ad-table ops-table">
        <thead><tr><th>来源</th><th>最近运行</th><th>失败 / 总次数</th><th>内容抽样</th><th>规则快照</th><th>最近失败</th></tr></thead>
        <tbody><tr v-for="run in visibleRuns" :key="run.id">
          <td><strong>{{ run.provider }}</strong><small>#{{ run.id }} · {{ run.enabled?'已启用':'已停用' }}</small></td>
          <td>{{ stamp(run.latest) }}<small v-if="run.latest" :class="{'ad-warn':run.latestStatus==='error'}">{{ run.latestStatus==='success'?'成功':'失败' }}</small></td>
          <td :class="{'ad-risk':run.errors}">{{ count(run.errors) }} / {{ count(run.runs) }}</td><td>{{ count(run.sampled) }}</td><td>{{ count(run.ruleRuns) }}</td>
          <td>{{ run.lastError?discoveryErrors[run.lastError]:'—' }}<small v-if="run.errorAt">{{ stamp(run.errorAt) }}</small></td>
        </tr></tbody>
      </table>
    </div>
    <div v-else class="ad-empty">{{ failedOnly?'所选时段没有失败记录。':'暂无数据发现来源。' }}</div>
  </section>
</template>
