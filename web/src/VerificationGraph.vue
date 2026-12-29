<script setup lang="ts">
import DataScopePaths from './DataScopePaths.vue'
import { computed, onUnmounted, ref, shallowRef, watch } from 'vue'
import { ApiError, InputError, describeError, downloadFile, formatDate, request } from './api'
import { catalogs, graphRows, matchesGraph, type GraphReview, type PreparedExport } from './verification-graph'
import type { VerificationRun } from './ai-continuous-verification'
import type { VerificationReport } from './ai-verification-report'

const props = defineProps<{ base: string; report: VerificationReport; runs: VerificationRun[]; downloaded: number }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const review = shallowRef<GraphReview>()
const scope = ref(-1)
const query = ref('')
const changes = ref(false)
const limit = ref(8)
const history = shallowRef<PreparedExport[]>([])
const more = ref(false)
const graphError = ref('')
const auditError = ref('')
const busy = ref(false)
const auditOpen = ref(false)
const auditLoading = ref(false)
const signal = new AbortController()
let auditRequest = 0
const choices = computed(() => props.runs.filter(r => r.id !== props.report.runId && r.hasGraph))
const rows = computed(() => {
  const filter = query.value.trim().toLowerCase()
  return review.value ? graphRows(review.value, changes.value).filter(r =>
    [r.title, r.label, r.detail].some(s => s.toLowerCase().includes(filter))) : []
})
watch([changes,query], () => { limit.value = 8 })
function failure(cause: unknown) {
  if (signal.signal.aborted) return ''
  if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
  return describeError(cause)
}
async function readGraph() {
  if (busy.value || !props.report.graphDigest) return
  review.value = undefined
  busy.value = true
  graphError.value = ''
  query.value = ''
  limit.value = 8
  try {
    const path = props.base + '/graph' + (scope.value === -1 ? '?snapshot=1' : scope.value ? '?against=' + scope.value : '')
    const data = await request<GraphReview>(path, { signal: signal.signal })
    if (!matchesGraph(data, props.report, scope.value)) throw new InputError('图谱与验证记录不匹配，请重新读取。')
    review.value = data
    changes.value = !!data.diff
  } catch (cause) { graphError.value = failure(cause) }
  finally { busy.value = false }
}
async function readAudit(append = false) {
  if (!auditOpen.value) return
  const turn = ++auditRequest
  auditLoading.value = true
  auditError.value = ''
  try {
    const before = append ? history.value.at(-1)?.id : 0
    const items = await request<PreparedExport[]>(props.base + '/exports' + (before ? '?before=' + before : ''), { signal: signal.signal })
    if (turn !== auditRequest) return
    if (!Array.isArray(items) || !items.every(e => e?.reportDigest === props.report.digest && e.graphDigest === props.report.graphDigest &&
        /^[a-f0-9]{64}$/.test(e.fileDigest) && ['graph_json', 'markdown'].includes(e.format))) throw new InputError('导出记录与报告不匹配。')
    history.value = append ? [...history.value,...items] : items
    more.value = items.length === 30
  } catch (cause) { if (turn === auditRequest) auditError.value = failure(cause) }
  finally { if (turn === auditRequest) auditLoading.value = false }
}
async function exportGraph() {
  if (busy.value) return
  busy.value = true
  graphError.value = ''
  try {
    await downloadFile(props.base + '/graph/export', '赤翎-历史图谱-' + props.report.runId + '.json', signal.signal)
  } catch (cause) { graphError.value = failure(cause) }
  finally { busy.value = false; void readAudit() }
}
function toggleAudit(event: Event) {
  auditOpen.value = (event.target as HTMLDetailsElement).open
  if (auditOpen.value) void readAudit()
}
function toggleGraph(event: Event) {
  if ((event.target as HTMLDetailsElement).open && !review.value) void readGraph()
}
watch(() => props.downloaded, () => void readAudit())
onUnmounted(() => signal.abort())
</script>

<template>
  <details v-if="report.graphDigest" class="assurance-details historical" @toggle="toggleGraph">
    <summary><strong>验证时的风险图谱 · {{ report.graphNodes }} 个节点，{{ report.graphEdges }} 条关系</strong></summary>
    <div class="assurance-body" :aria-busy="busy">
      <div class="page-actions">
        <select v-model.number="scope" aria-label="比较图谱" :disabled="busy" @change="readGraph">
          <option :value="-1">查看原始快照</option>
          <option :value="0">与当前状态对比</option>
          <option v-for="run in choices" :key="run.id" :value="run.id">与 #{{ run.id }} 对比 · {{ formatDate(run.createdAt) }}</option>
        </select>
        <button type="button" class="table-link" :disabled="busy" @click="readGraph">重新核对</button>
        <button type="button" class="table-link" :disabled="busy" @click="exportGraph">下载原始快照 JSON</button>
      </div>
      <p v-if="graphError" role="alert" class="message message-error">{{ graphError }}</p>
      <p v-if="busy" role="status" class="field-hint">正在核对图谱…</p>
      <template v-if="review">
        <p>原始样本 · {{ catalogs[review.snapshot.graph.catalogSource] }} v{{ review.snapshot.graph.revision }} · {{ formatDate(review.snapshot.graph.generatedAt,true) }} · 近 {{ review.snapshot.graph.hours }} 小时</p>
        <p class="field-hint">规则 {{ review.snapshot.version }} · {{ review.snapshot.engine }} · {{ review.snapshot.inspection }} · {{ review.snapshot.behavior }} · {{ review.snapshot.observation }}</p>
        <p class="field-hint">采样上限为 {{ review.snapshot.stepLimit }} 步、{{ review.snapshot.taskLimit }} 个任务、{{ review.snapshot.receiptLimit }} 条回执。结构摘要 {{ review.digest }}</p>
        <DataScopePaths v-if="review.snapshot.graph.dataScopes?.length" :scopes="review.snapshot.graph.dataScopes" />
        <template v-if="review.diff">
          <p v-if="review.diff.scopesChanged" class="message message-warning">资产关联或数据路径已变化，展开原始样本中的来源范围核对。</p>
          <p>对比样本 · {{ catalogs[review.diff.catalog] }} v{{ review.diff.revision }} · {{ formatDate(review.diff.asOf,true) }}</p>
          <p><strong>{{ review.diff.changed.length }} 个节点有变化</strong> · 仅原样本 {{ review.diff.onlyOriginal.length }} 个节点、{{ review.diff.originalEdges.length }} 条关系 · 仅对比样本 {{ review.diff.onlyCompared.length }} 个节点、{{ review.diff.comparedEdges.length }} 条关系</p>
          <p class="field-hint">两次采样时间不同。未再观察到某条关系，仍需核实权限是否撤销、问题是否解决。</p>
          <p v-if="review.diff.rulesChanged" class="message message-warning">规则版本不同，请单独核对版本变化。</p>
        </template>
        <p v-if="review.snapshot.graph.truncated || review.diff?.truncated" class="message message-warning">图谱有截断，仅展示已纳入采样的关系。</p>
        <div class="page-actions">
          <input v-model.trim="query" type="search" aria-label="筛选快照" placeholder="查找节点、关系或引用" />
          <button v-if="review.diff" type="button" class="table-link" @click="changes = !changes">{{ changes ? '看原始快照' : '只看差异' }}</button>
          <span class="field-hint">{{ changes ? '差异' : '原始样本' }} · {{ rows.length }} 条</span>
        </div>
        <div v-for="(row,i) in rows.slice(0,limit)" :key="i" class="snapshot-row">
          <span class="badge status-draft">{{ row.label }}</span> {{ row.title }}
          <span class="table-secondary">{{ row.detail }}</span>
        </div>
        <button v-if="rows.length > limit" type="button" class="table-link" @click="limit += 24">查看更多（剩余 {{ rows.length - limit }} 条）</button>
      </template>
    </div>
  </details>
  <p v-else class="assurance-body field-hint">该轮未保存图谱快照，无法还原历史关系。</p>
  <details class="assurance-details historical" @toggle="toggleAudit">
    <summary><strong>导出记录与文件校验</strong></summary>
    <div class="assurance-body">
      <p class="field-hint">以下记录表示服务器已准备文件，无法确认下载是否完成。文件 SHA-256 可核对字节内容，不提供数字签名。</p>
      <button type="button" class="table-link" :disabled="auditLoading" @click="readAudit()">刷新记录</button>
      <p v-if="auditError" role="alert" class="message message-error">{{ auditError }}</p>
      <p v-else-if="!history.length && !auditLoading" class="field-hint">尚无导出记录。</p>
      <div v-for="entry in history" :key="entry.id" class="snapshot-row">
        <strong>{{ entry.format === 'markdown' ? 'Markdown 报告' : 'JSON 图谱' }} #{{ entry.id }}</strong>
        · 操作者 #{{ entry.actorId }} · {{ formatDate(entry.preparedAt,true) }} · {{ entry.bytes }} 字节
        <span class="table-secondary">文件 SHA-256 {{ entry.fileDigest }}</span>
      </div>
      <button v-if="more" type="button" class="table-link" :disabled="auditLoading" @click="readAudit(true)">更早记录</button>
    </div>
  </details>
</template>

<style scoped>
.historical { overflow-wrap: anywhere; }
.historical :is(input,select) { width: min(21rem,100%); min-width: 0; }
.snapshot-row { padding-block: 9px; border-top: 1px solid var(--line); font-size: var(--type-meta); }
.snapshot-row .table-secondary { white-space: normal; overflow-wrap: anywhere; }
.historical .page-actions { margin-block: 8px; flex-wrap: wrap; }
</style>
