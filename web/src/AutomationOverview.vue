<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import { formatDate, roleLabels, type Workspace } from './api'
import { channelPath, distribution, monitorStates, reasonLabels, type Action, type AutomationStatus, type Channel } from './automation-center'
import { useWorkspaceTask } from './useWorkspaceTask'
import { useAnimatedNumber } from './useVisualEffects'
import RadialGauge from './RadialGauge.vue'
import Icon from './Icon.vue'

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const { busy, error, read, run } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const status = shallowRef<AutomationStatus>()
const filter = ref<'all' | 'attention' | 'connected'>('all')
const queue = ref<'manual' | 'automatic'>('manual')
const channels = computed(() => status.value?.channels || [])
const visible = computed(() => channels.value.filter(item =>
  filter.value === 'all' || (filter.value === 'attention' ? item.attention : item.total)))
const tasks = computed(() => status.value?.actions?.filter(item => (item.role === 'system') === (queue.value === 'automatic')) || [])
const stats = computed(() => distribution(channels.value))
const activeOnline = computed(() =>
  stats.value.parts.filter(p => p.kind === 'healthy' || p.kind === 'listening').reduce((sum, p) => sum + p.count, 0),
)
const monitor = computed(() => status.value?.aiMonitor)
const gaps = computed(() => monitor.value?.lastCheck?.controls.filter(item => item.status === 'gap').length)
const outdated = computed(() => ['changed', 'stale', 'invalid_snapshot', 'overdue', 'retrying'].includes(monitor.value?.state || ''))
const animTotal = useAnimatedNumber(computed(() => stats.value.total))
const animManual = useAnimatedNumber(computed(() => status.value?.manualAttention ?? 0))
const animAuto = useAnimatedNumber(computed(() => status.value?.automaticRecovery ?? 0))
const animGaps = useAnimatedNumber(computed(() => gaps.value ?? 0))
function load() {
  return run(async () => {
    status.value = await read<AutomationStatus>('/automation/status')
  })
}
function help(action: Action) {
  if (action.reason === 'reassessment_draft') return '核对适用范围和缺失证据，补齐草稿后提交独立复核。'
  if (action.reason === 'operations_idle') return '过去 24 小时未收到事件或执行记录。请核对来源授权和客户侧投递。'
  if (action.reason === 'receipts_expired') return '近 7 天缺少执行回执。请核实应用是否使用，并检查客户侧上报。'
  return action.guidance
}
function summary(row: Channel) {
  return [[row.failed, '失败'], [row.stale, '过期'], [row.limited, '受限'], [row.authorizationRequired, '待授权'],
    [row.pending, '等待中'], [row.paused, '暂停']].filter(([num]) => num).map(([num, text]) => text + ' ' + num).join(' · ')
}
function taskTarget(item: Action, id: number) {
  if (item.kind === 'assessment') return '复评 #' + id
  if (item.kind === 'ai_receipts') return '应用 #' + id
  return '来源 #' + id
}
onMounted(load)
</script>
<template>
  <section class="ac-stack" aria-label="运行总览" :aria-busy="busy">
    <div v-if="!status" class="ac-sheet ac-pad ac-row" role="status">
      <span>{{ busy ? '正在读取各通道状态…' : '尚未获取运行状态' }}</span>
      <button type="button" class="button button-secondary" :disabled="busy" @click="load">重新读取</button>
    </div>
    <p v-if="error" class="message message-error" role="alert">{{ error }}{{ status ? ' 当前显示上次读取的结果。' : '' }}</p>
    <template v-if="status">
      <div class="ac-sheet ac-board">
        <div class="ac-mix">
          <div class="ac-mix-head">
            <RadialGauge
              v-if="stats.total > 0"
              :value="activeOnline"
              :total="stats.total"
              :size="56"
              :stroke="5"
              :tone="status.manualAttention > 0 ? 'blue' : 'good'"
            />
            <div class="ac-mix-copy">
              <div class="ac-mix-title">
                <span>运行对象</span><strong>{{ animTotal.toLocaleString('zh-CN') }}</strong>
                <div class="ac-row ac-freshness">
                  <time :datetime="status.asOf" :title="formatDate(status.asOf,true)">更新于 {{ formatDate(status.asOf,true).split(' ').at(-1) }}</time>
                  <button type="button" class="ac-link" :disabled="busy" @click="load">{{ busy ? '刷新中…' : '刷新' }}</button>
                </div>
              </div>
              <div class="ac-strip" aria-hidden="true">
                <i v-for="item in stats.parts.filter(item => item.count)" :key="item.kind" :data-state="item.kind" :style="{flex: item.count}" :title="item.label + ' ' + item.count"></i>
              </div>
              <ul class="ac-legend">
                <li v-for="item in stats.parts" :key="item.kind"><i :data-state="item.kind"></i>{{ item.label }} <b>{{ item.count.toLocaleString('zh-CN') }}</b></li>
              </ul>
            </div>
          </div>
        </div>
        <div class="ac-metric glass-spotlight" :data-tone="status.manualAttention ? 'warn' : 'good'">
          <span>人工待办</span><strong :class="{ 'ac-warn': status.manualAttention }">{{ animManual.toLocaleString('zh-CN') }}</strong>
          <small>{{ status.manualAttention ? '需人工核对处理' : '暂无人工待办' }}</small>
        </div>
        <div class="ac-metric glass-spotlight" data-tone="blue">
          <span>自动恢复</span><strong>{{ animAuto.toLocaleString('zh-CN') }}</strong>
          <small>{{ status.automaticRecovery ? '后台自动退避重试' : '暂无排队重试' }}</small>
        </div>
        <a class="ac-metric ac-metric-jump glass-spotlight" :data-tone="gaps ? 'warn' : 'violet'" :href="home + 'automation-center?tab=monitor'">
          <span>AI 控制缺口 <Icon name="arrow" /></span><strong :class="{ 'ac-warn': Boolean(gaps) }">{{ gaps != null ? animGaps.toLocaleString('zh-CN') : '—' }}</strong>
          <small>{{ outdated ? '待重新巡检' : monitorStates[monitor?.state || ''] || '待巡检' }}</small>
        </a>
      </div>
      <div class="ac-split">
        <section class="ac-sheet ac-channels">
          <header class="ac-bar">
            <div><h2>通道状态</h2><p>静默监听表示在线，近期暂无业务结果。</p></div>
            <div class="ac-options" role="group" aria-label="筛选通道">
              <button type="button" :aria-pressed="filter === 'all'" @click="filter = 'all'">全部</button>
              <button type="button" :aria-pressed="filter === 'connected'" @click="filter = 'connected'">已接入</button>
              <button type="button" :aria-pressed="filter === 'attention'" @click="filter = 'attention'">待处理</button>
            </div>
          </header>
          <div v-if="visible.length" class="ac-scroll" tabindex="0" role="region" aria-label="通道状态明细">
            <table class="ac-table ac-channel-table">
              <thead><tr><th scope="col">通道</th><th scope="col">正常 / 总数</th><th scope="col">运行状态</th><th scope="col">最近观测</th></tr></thead>
              <tbody>
                <tr v-for="row in visible" :key="row.kind">
                  <th scope="row"><a :href="home + channelPath(row.kind)" :title="row.guidance">{{ row.label }} <Icon name="arrow" /></a></th>
                  <td class="ac-number">{{ row.healthy }} <span>/ {{ row.total }}</span></td>
                  <td>
                    <span v-if="row.attention" class="ac-chip is-warm">{{ row.attention }} 待处理</span>
                    <span v-else-if="row.listening" class="ac-chip is-blue">{{ row.listening }} 监听中</span>
                    <span v-else-if="row.healthy" class="ac-chip is-good">正常</span>
                    <span v-else class="ac-faint">{{ !row.total ? '未接入' : row.paused === row.total ? '已暂停' : '等待结果' }}</span>
                    <small v-if="row.attention && row.listening">{{ row.listening }} 监听中</small>
                    <small v-if="row.total && summary(row) && (row.healthy || row.attention || row.listening)">{{ summary(row) }}</small>
                  </td>
                  <td class="ac-time">{{ row.lastObservedAt ? formatDate(row.lastObservedAt) : '—' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <p v-else class="ac-empty">{{ filter === 'attention' ? '各通道均无待处理事项。' : '暂无已接入的通道。' }}</p>
        </section>
        <section class="ac-sheet ac-queue">
          <header class="ac-bar">
            <h2>处理队列</h2>
            <div class="ac-options" role="group" aria-label="切换队列">
              <button type="button" :aria-pressed="queue === 'manual'" @click="queue = 'manual'">人工 {{ status.manualAttention }}</button>
              <button type="button" :aria-pressed="queue === 'automatic'" @click="queue = 'automatic'">自动 {{ status.automaticRecovery }}</button>
            </div>
          </header>
          <ol v-if="tasks.length" class="ac-queue-list">
            <li v-for="item in tasks" :key="item.kind + item.reason" class="glass-spotlight">
              <div class="ac-row"><h3>{{ reasonLabels[item.reason] || '核对运行状态' }}</h3><span class="ac-chip" :class="item.role === 'system' ? 'is-blue' : 'is-warm'">{{ item.count }} 项</span></div>
              <span class="ac-meta">{{ channels.find(c => c.kind === item.kind)?.label }} · {{ roleLabels[item.role] || '系统' }}</span>
              <p>{{ help(item) }}</p>
              <time v-if="item.nextAttemptAt">预计重试 {{ formatDate(item.nextAttemptAt) }}</time>
              <div class="ac-actions">
                <a v-if="!item.targetIds?.length || item.targetIds.length < item.count" class="ac-link" :href="home + channelPath(item.kind, undefined, item.reason)">查看通道 <Icon name="arrow" /></a>
                <a v-for="id in item.targetIds" :key="id" class="ac-link" :href="home + channelPath(item.kind, id, item.reason)">{{ taskTarget(item, id) }} <Icon name="arrow" /></a>
              </div>
            </li>
          </ol>
          <p v-else class="ac-empty">{{ queue === 'manual' ? '当前无需人工处理。' : '当前没有等待重试的任务。' }}</p>
        </section>
      </div>
    </template>
  </section>
</template>
