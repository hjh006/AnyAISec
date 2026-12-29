<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, shallowRef } from 'vue'
import { ApiError, InputError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import { baselineLabels, evidenceLabels, planValue, triggerLabels, validVerificationState, verificationIntervals, verificationPlan,
  type ContinuousVerificationState, type VerificationInterval } from './ai-continuous-verification'
import VerificationResults from './VerificationResults.vue'
import type { VerificationPin } from './ai-continuous-verification'
import VerificationPacks from './VerificationPacks.vue'
import VerificationReview from './VerificationReview.vue'
import VerificationRetest from './VerificationRetest.vue'
import Icon from './Icon.vue'
import './ai-assurance.css'

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const canManage = computed(() => props.workspace.role === 'owner')
const canRun = computed(() => canManage.value || props.workspace.role === 'operator')
const base = workspacePath(props.workspace.slug) + '/ai-security/continuous-verification'
const home = '#/' + encodeURIComponent(props.workspace.slug)
const controller = new AbortController()
const state = shallowRef<ContinuousVerificationState>()
const selected = ref(0)
const resultHeading = ref<HTMLElement>()
const run = computed(() => state.value?.runs.find(r => r.id === selected.value) ?? state.value?.runs[0])
const schedule = ref<VerificationInterval | 0>(0)
const selection = ref<VerificationPin>()
const dirty = computed(() => state.value && (schedule.value !== planValue(state.value) ||
  (selection.value && (selection.value.id !== (state.value.pack?.id ?? 0) || selection.value.revision !== (state.value.pack?.revision ?? 0)))))
const busy = ref<'load' | 'save' | 'run' | ''>('')
const error = ref('')
const notice = ref('')
const readAt = ref('')
let timer: number | undefined

function intervalLabel(hours: number) {
  return hours === 0 ? '关闭' : hours === 1 ? '每小时' : '每 ' + hours + ' 小时'
}

async function openOrigin(id: number) {
  selected.value = id
  await nextTick()
  resultHeading.value?.focus()
}

async function update(action: 'load' | 'save' | 'run', background = false) {
  if (busy.value || (action !== 'load' && (!state.value || error.value))) return
  if (action === 'run' && !canRun.value) return
  if (action === 'save' && (!canManage.value || !dirty.value)) return
  busy.value = action
  error.value = ''
  if (!background) notice.value = ''
  const preserveDraft = dirty.value && action !== 'save'
  const plan = action === 'save' ? verificationPlan(state.value!, schedule.value, selection.value) : undefined
  try {
    const next = await request<ContinuousVerificationState>(base + (action === 'run' ? '/run' : ''), {
      signal: controller.signal,
      method: action === 'load' ? 'GET' : action === 'save' ? 'PUT' : 'POST',
      body: action === 'load' ? undefined : JSON.stringify(plan ?? {}),
    })
    if (controller.signal.aborted) return
    if (!validVerificationState(next) || (plan && (next.enabled !== plan.enabled ||
        next.intervalHours !== plan.intervalHours || next.revision <= plan.expectedRevision)) ||
        (action === 'run' && !next.runs.length)) {
      throw new InputError('未能核对服务端返回的验证记录。')
    }
    if (!preserveDraft || state.value?.revision !== next.revision) {
      if (preserveDraft) notice.value = '验证计划已被修改，已重新读取当前版本。'
      selection.value = undefined
      schedule.value = planValue(next)
    }
    if (action === 'run') {
      selected.value = 0
      notice.value = '已完成手动验证，定时计划保持不变。'
    } else if (action === 'save') {
      notice.value = next.enabled ? '已保存计划，等待后台执行。' : '已关闭定时验证。'
    } else if (preserveDraft && schedule.value !== planValue(next)) {
      notice.value = '保留了未保存的计划，请核对当前设置后再提交。'
    }
    if (selected.value && !next.runs.some(item => item.id === selected.value)) {
      selected.value = 0
      notice.value += '所选记录已不在返回范围内，已切换至最新结果。'
    }
    state.value = next
    readAt.value = new Date().toISOString()
  } catch (cause) {
    if (controller.signal.aborted) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    error.value = describeError(cause) + (action === 'load' ? '' : ' 请刷新核对后再操作。')
  } finally {
    busy.value = ''
  }
}

onMounted(() => {
  void update('load')
  timer = window.setInterval(() => {
    if (!document.hidden && state.value?.enabled && !error.value && !dirty.value) void update('load', true)
  }, 60000)
})
onUnmounted(() => {
  controller.abort()
  window.clearInterval(timer)
})
</script>

<template>
  <div class="section-stack ai-assurance" :aria-busy="!!busy">
    <header class="page-header">
      <div>
        <h1>持续安全验证</h1>
        <p>对工作区已保存的配置运行合成探针，单独核对已发布应用的运行回执。验证不会调用客户模型、工具或知识库。</p>
      </div>
      <div class="page-actions">
        <button class="button button-secondary" type="button" :disabled="!!busy" @click="update('load')">
          <Icon name="history" />{{ busy === 'load' ? '正在读取…' : '刷新结果' }}
        </button>
        <button v-if="canRun" class="button button-primary" type="button" :disabled="!!busy || !state || !!error || !!dirty" @click="update('run')">
          <Icon name="checks" />{{ busy === 'run' ? '正在验证…' : '立即验证' }}
        </button>
      </div>
    </header>
    <p v-if="error" class="message message-error" role="alert">{{ error }}<span v-if="state"> 下方保留上次读取的结果。</span></p>
    <p v-else-if="notice" class="message" role="status">{{ notice }}</p>
    <p v-if="!state && busy" class="message" role="status">正在读取验证计划和历史记录…</p>
    <template v-if="state">
      <section class="panel" aria-labelledby="verification-plan">
        <div class="panel-heading">
          <div>
            <h2 id="verification-plan">定时验证 <span class="badge" :class="state.enabled ? 'status-in_progress' : 'status-draft'">{{ state.enabled ? intervalLabel(state.intervalHours) : '已关闭' }}</span></h2>
            <p v-if="state.enabled && state.nextRunAt">计划到期 {{ formatDate(state.nextRunAt, true) }}，由后台任务执行。页面每分钟刷新。</p>
            <p v-else-if="canManage">开启后由后台安排首次验证，手动验证不改变计划。</p>
            <p v-else>仅工作区负责人可设置定时验证。</p>
            <p v-if="state.receiptDueAt" role="status">新回执已合并排队，预计 {{ formatDate(state.receiptDueAt, true) }} 起重新核对，不会再次调用工具。</p>
            <p v-if="state.retestRequestedAt" role="status">整改复测已于 {{ formatDate(state.retestRequestedAt, true) }} 排队，等待后台执行。</p>
          </div>
          <form v-if="canManage" class="page-actions" @submit.prevent="update('save')">
            <div class="assurance-selector" role="group" aria-label="定时验证频率">
              <button type="button" :aria-pressed="schedule === 0" :disabled="!!busy" @click="schedule = 0">关闭</button>
              <button v-for="interval in verificationIntervals" :key="interval" type="button" :aria-pressed="schedule === interval" :disabled="!!busy" @click="schedule = interval">
                {{ intervalLabel(interval) }}
              </button>
            </div>
            <button class="button button-secondary" type="submit" :disabled="!!busy || !!error || !dirty">{{ busy === 'save' ? '正在保存…' : '保存计划' }}</button>
          </form>
        </div>
        <VerificationPacks :workspace="workspace" :active="state.pack" :selection="selection" :disabled="!!busy" @choose="selection = $event"
          @reload="update('load')" @session-expired="emit('sessionExpired')" />
        <p v-if="state.workerFailures" class="message message-warning" role="status">
          后台执行连续失败 {{ state.workerFailures }} 次。<span v-if="state.workerRetryAt">预计 {{ formatDate(state.workerRetryAt, true) }} 重试。</span>
        </p>
        <div class="assurance-body version-row">
          <span>当前配置 <b>{{ state.currentRevision ? '#' + state.currentRevision : '尚未保存' }}</b></span>
          <span>发布版本 <b>{{ state.currentPublishedRevision ? '#' + state.currentPublishedRevision : '尚未发布' }}</b></span>
          <span v-if="!canRun">当前角色仅可查看</span>
          <span v-if="dirty" role="status">计划尚未保存</span>
          <time :datetime="readAt">读取于 {{ formatDate(readAt, true) }}</time>
        </div>
      </section>

      <template v-if="run">
        <div class="history-selector">
          <h2 ref="resultHeading" tabindex="-1">{{ selected ? '历史验证' : '最新验证' }}</h2>
          <label class="field">
            <span>验证记录</span>
            <select v-model.number="selected" :disabled="!!busy" aria-label="选择验证记录">
              <option v-for="(r, index) in state.runs" :key="r.id" :value="index ? r.id : 0">
                {{ index ? '' : '最新 · ' }}#{{ r.id }} · {{ formatDate(r.createdAt, true) }} · {{ triggerLabels[r.trigger] }} · {{ baselineLabels[r.status] }} · {{ evidenceLabels[r.evidence.status] }}
              </option>
            </select>
          </label>
          <button v-if="selected" type="button" class="table-link" @click="selected = 0">返回最新</button>
        </div>
        <p v-if="run.configurationRevision !== state.currentRevision || run.evidence.publishedRevision !== state.currentPublishedRevision"
           class="message message-warning" role="status">本次验证的配置或发布版本已变化。请以对应版本的结果为准。</p>
        <VerificationReview :key="'review-' + run.id" :runs="state.runs" :run="run" :workspace="workspace" @session-expired="emit('sessionExpired')" />
        <VerificationRetest :key="'retest-' + run.id" :run="run" :runs="state.runs" :workspace="workspace" :can-run="canRun"
                            :busy="!!busy || !!error" @open="openOrigin" @verify="update('run')" />
        <VerificationResults :key="run.id" :run="run" :workspace="workspace" />
      </template>
      <section v-else class="panel empty-state">
        <h2>暂无验证记录</h2>
        <p v-if="state.enabled">计划已启用。后台完成验证后，这里将显示基线结果和运行回执覆盖情况。</p>
        <p v-else-if="canRun">点击「立即验证」，查看合成探针结果和已发布应用的回执覆盖情况。</p>
        <p v-else>请联系负责人或经办人运行首次验证。</p>
        <a v-if="!state.currentRevision" class="table-link" :href="home + '/ai-security?section=applications'">查看运行时应用配置</a>
      </section>
    </template>
  </div>
</template>

<style scoped>
#verification-plan .badge { margin-left: 6px; vertical-align: middle; }
.version-row, .history-selector, .history-selector .field {
  display: flex;
  align-items: center;
  gap: 8px 18px;
  flex-wrap: wrap;
}
.version-row { color: var(--secondary); font-size: var(--type-meta); }
.version-row b { color: var(--ink); }
.version-row time { margin-inline-start: auto; }
.history-selector h2 { margin-inline-end: auto; }
.history-selector .field { min-width: 0; margin: 0; gap: 8px; }
.history-selector .field > :not(span:first-child) { flex: 1; min-width: 0; max-width: 100%; }
.history-selector select { max-width: 100%; min-width: 0; }
@media (max-width: 50rem) {
  .version-row time { margin-inline-start: 0; }
  .history-selector .field { width: 100%; display: grid; grid-template-columns: minmax(0,1fr); }
}
</style>
