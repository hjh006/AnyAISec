<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import { fetchDiscoverySources } from './discovery-sources'
import { discoveryProviders, type DiscoverySource } from './discovery'
import ClassificationDialog from './ClassificationDialog.vue'

const props = defineProps<{ visible: boolean; workspace: Workspace; sourceUrl: string; runsUrl: string }>()
const emit = defineEmits<{ close: []; sessionExpired: []; refresh: []; pending: [boolean]; interrupted: [string] }>()
const abort = new AbortController()
const base = workspacePath(props.workspace.slug) + '/discovery/sources'
const sources = ref<DiscoverySource[]>([])
const sourceId = ref(0)
const source = computed(() => sources.value.find(s => s.id === sourceId.value))
const loaded = ref(false)
const reading = ref(false)
const queueing = ref(false)
const error = ref('')
const submitted = ref<{ id: number; revision: number; run?: number }>()
const owner = computed(() => props.workspace.role === 'owner')
const busy = computed(() => !!source.value?.running || !!source.value?.queued || !!submitted.value)
const historyHref = computed(() => props.runsUrl + '&sourceId=' + sourceId.value)
watch([busy, error], ([pending, problem]) => {
  if (problem && !props.visible) emit('interrupted', problem)
  emit('pending', pending && !problem)
})
const canQueue = computed(() => owner.value && loaded.value && !error.value && !reading.value && !queueing.value &&
  source.value?.enabled && !busy.value)
let timer: ReturnType<typeof setTimeout> | undefined

const provider = (s: DiscoverySource) => s.system === 'tidb' ? 'TiDB' : discoveryProviders[s.provider] || s.provider
function scope(s: DiscoverySource) {
  if (s.provider === 'openmetadata') return '读取已授权的表名、字段与注释。此连接不读取原始记录。'
  if (s.provider === 'local_files') return '每批最多 100 个文件，每个文件最多检查 200 个内容单元。结合文件名、表头或键名识别正文。'
  if (s.provider === 'mongodb') return '最多检查 10 个集合，每个集合最多抽取 200 个文档。按文档路径判断值的格式和分布。'
  return '每批最多抽查 10 张表。每张表的原值抽样最多检查 16 列、200 行，长文本在采集端截取前 256 个字符判断。'
}
function state(s: DiscoverySource) {
  if (s.running) return '采集中'
  if (s.queued || submitted.value?.id === s.id) return '等待采集器'
  if (!s.enabled) return '已停用'
  if (!s.latestRun || s.latestRun.revision !== s.revision) return '等待首次采集'
  return s.latestRun.status === 'success' ? (s.latestRun.mode === 'test' ? '连接测试成功' : '上次采集成功') : '上次运行失败'
}
function fail(cause: unknown) {
  if (abort.signal.aborted) return
  if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
  else error.value = describeError(cause)
}

async function refresh() {
  if (abort.signal.aborted || reading.value) return
  window.clearTimeout(timer)
  reading.value = true
  error.value = ''
  try {
    const list = await fetchDiscoverySources(base, abort.signal)
    const previous = source.value
    sources.value = list
    if (!source.value) sourceId.value = list.find(s => s.enabled)?.id ?? list[0]?.id ?? 0
    loaded.value = true
    const pending = submitted.value
    if (pending) {
      const observed = list.find(s => s.id === pending.id)
      if (!observed || observed.revision !== pending.revision) {
        submitted.value = undefined
        error.value = '来源设置已变化，请重新核对范围和运行记录。'
      } else if (!observed.queued && !observed.running) {
        submitted.value = undefined
        if (observed.latestRun?.id !== pending.run && observed.latestRun?.status === 'success' && observed.latestRun.mode === 'collect') emit('refresh')
        else error.value = '未收到本次采集的成功结果，请核对运行记录。'
      }
    } else if (previous && (previous.queued || previous.running) && !busy.value) {
      emit('refresh')
    }
  } catch (cause) { fail(cause) }
  finally {
    reading.value = false
    if (busy.value && !abort.signal.aborted && !error.value) timer = setTimeout(refresh, 5000)
  }
}
async function queue() {
  const s = source.value
  if (!s || !canQueue.value) return
  queueing.value = true
  error.value = ''
  try {
    await request(base + '/' + s.id + '/run', { method: 'POST', signal: abort.signal, body: JSON.stringify({revision:s.revision,mode:'collect'}) })
    submitted.value = { id:s.id, revision:s.revision, run:s.latestRun?.id }
    await refresh()
  } catch (cause) { fail(cause) }
  finally { queueing.value = false }
}
onMounted(refresh)
onBeforeUnmount(() => { abort.abort(); window.clearTimeout(timer) })
</script>

<template>
  <ClassificationDialog v-if="visible" title="抽样识别" subtitle="利用已授权的数据来源立即采集，平时按来源计划自动运行。" :busy="queueing" @close="emit('close')">
    <div class="cl-fields cl-sampling">
      <p v-if="error" role="alert" class="cl-error cl-full">{{ error }} <button class="cl-link" :disabled="reading" @click="refresh">刷新状态</button></p>
      <p v-if="!loaded && !error" class="cl-full empty-state">正在读取已授权来源…</p>
      <div v-else-if="loaded && !source" class="cl-full">
        <h3>先接入数据来源</h3>
        <p>在数据发现中配置数据库或受控文件目录，再连接客户侧采集器。系统将按授权范围定期识别。</p>
      </div>
      <template v-if="source">
        <label class="cl-full">数据来源
          <select v-model.number="sourceId" :disabled="!!submitted || queueing" @change="refresh">
            <option v-for="s in sources" :key="s.id" :value="s.id">{{ s.source }} · {{ provider(s) }}{{ s.enabled ? '' : ' · 已停用' }}</option>
          </select>
        </label>
        <dl class="cl-full">
          <dt>授权范围</dt><dd>{{ source.database }} · {{ source.scopes?.join('、') || '所选数据库' }}</dd>
          <dt>采集计划</dt><dd>{{ source.enabled ? '下次 ' + formatDate(source.nextRunAt) : '已暂停' }}</dd>
          <dt>运行状态</dt><dd role="status">{{ state(source) }}<template v-if="source.latestRun && !busy"> · {{ formatDate(source.latestRun.observedAt) }}</template></dd>
        </dl>
        <section class="cl-ai-intro cl-full">
          <strong>{{ source.provider === 'openmetadata' ? '元数据识别' : '本地抽样与交叉验证' }}</strong>
          <p>{{ scope(source) }}</p>
          <p>采集器仅回传识别标签、统计和范围信息。自动分类保留人工结论，不向 AI 模型发送样本。</p>
        </section>
        <p v-if="busy" class="cl-full cl-feedback" role="status">保持采集器在线。可关闭此窗口，完成后在台账查看最新结果。</p>
        <p v-else-if="!owner" class="cl-full cl-muted">工作区负责人可立即发起采集。</p>
        <div class="cl-full cl-actions"><a :href="historyHref">运行记录</a><button type="button" class="cl-link" :disabled="reading || queueing" @click="refresh">刷新状态</button></div>
      </template>
    </div>
    <template #footer>
      <a class="cl-link cl-jump" :href="sourceUrl" v-if="!queueing">{{ source ? '管理来源' : '接入来源' }}</a>
      <button class="button button-secondary" :disabled="queueing" @click="emit('close')">关闭</button>
      <button v-if="source && owner" type="button" class="button button-primary" :disabled="!canQueue" @click="queue">{{ queueing ? '提交中…' : busy ? '已提交' : '立即采集' }}</button>
    </template>
  </ClassificationDialog>
</template>
