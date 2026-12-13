<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import { formatDate, type Workspace } from './api'
import { useWorkspaceTask } from './useWorkspaceTask'
import Icon from './Icon.vue'

interface Artifact {
  id: number
  assetId: number
  sourceId: number
  artifactKind: string
  method: string
  status: string
  checkedAt: string
  lastScanAt?: string
  lastFindings?: number
  intervalSeconds: number
  stale: boolean
  authorizationRequired: boolean
}
const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const { busy, error, run, read } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const states: Record<string, string> = { matched: '摘要一致', mismatch: '摘要不一致', no_findings: '未发现风险', findings: '发现风险', error: '检查失败' }
const rows = shallowRef<Artifact[]>([])
const after = ref<number>()
const attention = ref(false)
const flagged = (item: Artifact) => item.stale || item.authorizationRequired || !['matched', 'no_findings'].includes(item.status)
const visible = computed(() => attention.value ? rows.value.filter(flagged) : rows.value)
function load(append = false) {
  return run(async () => {
    const data = await read<{ items: Artifact[]; hasMore: boolean; nextAfter?: number }>('/automation/artifacts?limit=50' + (append && after.value ? '&after=' + after.value : ''))
    rows.value = [...(append ? rows.value : []), ...(data.items || [])]
    after.value = data.hasMore ? data.nextAfter : undefined
  })
}
onMounted(() => load())
</script>
<template>
  <section class="ac-sheet" :aria-busy="busy">
    <header class="ac-bar">
      <div><h2>模型与数据集检查</h2><p>客户节点核对本地摘要或扫描报告，平台只接收检查结果。</p></div>
      <div class="ac-actions">
        <label class="ac-check"><input type="checkbox" v-model="attention" />仅看待核对</label>
        <button class="button button-secondary" type="button" :disabled="busy" @click="load()">刷新</button>
      </div>
    </header>
    <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
    <div v-if="visible.length" class="ac-scroll" tabindex="0" role="region" aria-label="客户侧制品检查结果">
      <table class="ac-table">
        <thead><tr><th>制品 / 来源</th><th>检查方式</th><th>最近检查</th><th>最近扫描</th><th>上次发现</th><th>状态</th></tr></thead>
        <tbody><tr v-for="row in visible" :key="row.id">
          <th scope="row">{{ row.artifactKind === 'model_weights' ? '模型权重' : '数据集' }} {{ row.assetId ? '#' + row.assetId : '' }}<small>来源 #{{ row.sourceId }}</small></th>
          <td>{{ row.method === 'local_sha256' ? '本地摘要' : '扫描报告' }}<small>间隔 {{ row.intervalSeconds }} 秒</small></td>
          <td class="ac-time">{{ formatDate(row.checkedAt) }}</td><td class="ac-time">{{ row.lastScanAt ? formatDate(row.lastScanAt) : '暂无' }}</td>
          <td>{{ row.lastFindings ?? '—' }}</td>
          <td><span class="ac-chip" :class="flagged(row) ? 'is-warm' : 'is-good'">{{ states[row.status] || '待核对' }}</span>
            <small v-if="row.authorizationRequired">需更新授权</small><small v-if="row.stale">扫描结果已过期</small>
          </td>
        </tr></tbody>
      </table>
    </div>
    <div v-else-if="!error" class="ac-empty" role="status">
      <Icon name="checks" /><h3>{{ busy ? '正在读取检查结果…' : rows.length ? '已加载的记录中没有待核对项' : '尚未收到制品检查结果' }}</h3>
      <p v-if="!busy && !rows.length">请在客户侧配置制品检查，并通过已授权的安全事件来源上报结果。</p>
    </div>
    <footer class="ac-foot">
      <div class="ac-actions"><span>已读取 {{ rows.length }} 条</span><button v-if="after" type="button" class="ac-link" :disabled="busy" @click="load(true)">加载更多</button></div>
      <div class="ac-actions"><a class="ac-link" :href="home + 'operations?tab=sources'">管理来源</a><a class="ac-link" :href="home + 'operations?tab=events'">查看安全事件</a></div>
    </footer>
  </section>
</template>
