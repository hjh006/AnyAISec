<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, shallowRef } from 'vue'
import { ApiError, InputError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import { behaviorOperations, behaviorOutcomes, behaviorRules, validBehaviorReport,
  type AgentBehaviorReport, type BehaviorRule, type BehaviorWindow } from './ai-agent-behavior'
import BehaviorEvaluation from './BehaviorEvaluation.vue'
import Icon from './Icon.vue'
import './ai-assurance.css'

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const base = workspacePath(props.workspace.slug) + '/ai-security/agent-behavior'
const tasks = '#/' + encodeURIComponent(props.workspace.slug) + '/ai-gateway?tab=tasks'
const report = shallowRef<AgentBehaviorReport>()
const hours = ref<BehaviorWindow>(24)
const loading = ref(false)
const error = ref('')
const rule = ref<BehaviorRule | ''>('')
const filters = computed(() => Object.entries(behaviorRules).map(([id, item]) => ({
  id: id as BehaviorRule, label: item.label, count: report.value?.findings.filter(f => f.rule === id).length ?? 0,
})))
const findings = computed(() => report.value?.findings.filter(item => !rule.value || item.rule === rule.value) ?? [])
const controller = new AbortController()

async function load(windowHours: BehaviorWindow) {
  if (loading.value) return
  if (hours.value !== windowHours) {
    report.value = undefined
    rule.value = ''
    hours.value = windowHours
  }
  loading.value = true
  error.value = ''
  try {
    const next = await request<AgentBehaviorReport>(base + '?hours=' + windowHours, { signal: controller.signal })
    if (controller.signal.aborted) return
    if (!validBehaviorReport(next, windowHours)) throw new InputError('返回的时间范围或步骤证据不完整，请重新读取。')
    report.value = next
  } catch (cause) {
    if (controller.signal.aborted) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    error.value = describeError(cause)
  } finally {
    loading.value = false
  }
}

onMounted(() => load(hours.value))
onUnmounted(() => controller.abort())
</script>

<template>
  <div class="section-stack ai-assurance" :aria-busy="loading">
    <header class="page-header">
      <div>
        <h1>Agent 行为分析</h1>
        <p>关联工作区内同一根任务下的网关步骤，查看父子任务的风险线索。分析只供调查，不会自动停止任务。</p>
      </div>
      <div class="page-actions">
        <div class="assurance-selector" role="group" aria-label="分析时间范围">
          <button type="button" :aria-pressed="hours === 24" :disabled="loading" @click="load(24)">近 24 小时</button>
          <button type="button" :aria-pressed="hours === 168" :disabled="loading" @click="load(168)">近 7 天</button>
        </div>
        <button type="button" class="button button-secondary" :disabled="loading" @click="load(hours)">
          <Icon name="automation" />{{ loading ? '正在分析…' : '刷新分析' }}
        </button>
      </div>
    </header>
    <p v-if="error" role="alert" class="message message-error">{{ error }}<span v-if="report"> 下方保留上次分析结果。</span></p>
    <p v-if="loading && !report" role="status" class="message">正在核对任务与终态回执…</p>

    <template v-if="report">
      <section class="panel" aria-labelledby="behavior-coverage">
        <div class="panel-heading">
          <div><h2 id="behavior-coverage">分析范围</h2><p>截至 {{ formatDate(report.generatedAt, true) }}，仅分析有匹配回执的任务步骤。</p></div>
          <a class="table-link" :href="tasks">查看任务与委托</a>
        </div>
        <dl class="assurance-stats">
          <div><dt>已扫描步骤</dt><dd>{{ report.scannedSteps }}</dd></div>
          <div><dt>已核对回执的步骤</dt><dd>{{ report.verifiedSteps }}</dd></div>
          <div><dt>根任务</dt><dd>{{ report.rootCount }}</dd></div>
          <div><dt>风险线索</dt><dd :class="{ 'has-risk': report.findingCount }">{{ report.findingCount }}</dd></div>
        </dl>
        <p v-if="report.truncated" class="message message-warning" role="status">
          扫描或返回数量已达上限，当前列出 {{ report.findings.length }} 条线索。超过 50 条时优先保留高风险线索和命中多条规则的任务。筛选仅作用于已返回的记录。
        </p>
      </section>

      <section id="behavior-findings" class="panel" aria-labelledby="behavior-results">
        <div class="panel-heading">
          <div><h2 id="behavior-results">任务风险线索</h2><p>每棵任务树按规则保留最近一组命中步骤。时间以平台记录为准。</p></div>
        </div>
        <div class="behavior-filter" role="group" aria-label="按行为规则筛选">
          <button type="button" :aria-pressed="rule === ''" @click="rule = ''">全部 <b>{{ report.findings.length }}</b></button>
          <button v-for="item in filters" :key="item.id" type="button" :aria-pressed="rule === item.id" @click="rule = item.id">
            {{ item.label }} <b>{{ item.count }}</b>
          </button>
        </div>
        <div v-if="!findings.length" class="empty-state" role="status">
          <template v-if="!report.scannedSteps">该时段没有已准入的任务步骤。请核对应用是否通过网关绑定任务。</template>
          <template v-else-if="!report.verifiedSteps">尚无可核对的执行回执，请检查任务步骤和网关回执上报情况。</template>
          <template v-else-if="!report.findings.length">在已核对的步骤中未发现匹配规则的行为。未经核对的步骤仍需另行检查。</template>
          <template v-else>当前规则没有匹配的线索。<button class="table-link" type="button" @click="rule = ''">查看全部线索</button></template>
        </div>
        <details v-for="(item, index) in findings" :key="item.rootTaskId + ':' + item.rule + ':' + item.occurredAt"
                 class="assurance-details behavior-item" :open="index === 0">
          <summary>
            <span class="badge" :class="item.severity === 'high' ? 'status-critical' : 'status-needs_work'">{{ item.severity === 'high' ? '高风险' : '中风险' }}</span>
            <strong>{{ behaviorRules[item.rule].label }}</strong>
            <span class="table-secondary mono">根任务 {{ item.rootTaskId }}</span>
            <time :datetime="item.occurredAt">{{ formatDate(item.occurredAt, true) }}</time>
          </summary>
          <div class="assurance-body behavior-detail">
            <p>{{ behaviorRules[item.rule].detail }}</p>
            <div class="behavior-refs">
              <a class="table-link" :href="tasks + '&task=' + encodeURIComponent(item.rootTaskId)">核对根任务</a>
              <span>应用引用 <code>{{ item.applicationRef }}</code></span>
              <span>主体引用 <code>{{ item.principalRef }}</code></span>
            </div>
            <ol class="behavior-timeline" aria-label="关联步骤时间线">
              <li v-for="step in item.timeline" :key="step.stepId">
                <time :datetime="step.at">{{ formatDate(step.at, true) }}</time>
                <div>
                  <strong>{{ behaviorOperations[step.kind] }}</strong>
                  <span class="badge" :class="step.outcome === 'succeeded' ? 'status-draft' : 'status-needs_work'">{{ behaviorOutcomes[step.outcome] }}</span>
                </div>
                <div>
                  <a class="table-link" :href="tasks + '&task=' + encodeURIComponent(step.taskId)">{{ step.parentTaskId ? '子任务' : '根任务' }} {{ step.taskId }}</a>
                  <span v-if="step.parentTaskId" class="table-secondary">父任务 {{ step.parentTaskId }}</span>
                </div>
                <span class="table-secondary">步骤 #{{ step.stepId }} · 网关回执 #{{ step.receiptId }}<b v-if="step.settlementPending"> · 结算未定</b></span>
              </li>
            </ol>
          </div>
        </details>
      </section>
      <BehaviorEvaluation v-if="report.observation && report.evaluation" :workspace="workspace" :evaluation="report.evaluation"
        :observation="report.observation" :disabled="loading" @reload="load(hours)" @session-expired="emit('sessionExpired')"/>
    </template>
  </div>
</template>

<style scoped>
.has-risk { color: var(--state-warn); }
.behavior-filter, .behavior-refs {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 16px;
}
.behavior-filter { padding: var(--card-block) var(--card-inline); gap: 6px; }
.behavior-filter b { margin-inline-start: 6px; font-variant-numeric: tabular-nums; }
.behavior-refs, .behavior-item time { font-size: var(--type-meta); color: var(--secondary); }
#behavior-findings .behavior-item summary {
  display: grid;
  grid-template-columns: max-content minmax(13em, 1fr) minmax(9em, 1.6fr) max-content auto;
}
.behavior-detail { background-color: var(--surface-subtle); }
.behavior-timeline {
  margin: 0;
  padding: 0;
  list-style: none;
}
.behavior-timeline li {
  position: relative;
  display: grid;
  align-items: center;
  gap: 8px 16px;
  grid-template-columns: max-content minmax(12rem, auto) 1fr auto;
  padding: 12px 0 12px 24px;
}
.behavior-timeline li::before, .behavior-timeline li::after {
  content: '';
  position: absolute;
  left: 5px;
  top: 50%;
}
.behavior-timeline li:not(:last-child)::before {
  width: 2px;
  height: 100%;
  background: var(--input-line);
}
.behavior-timeline li::after {
  transform: translate(-4px, -5px);
  width: 10px;
  height: 10px;
  border-radius: 50%;
  background: var(--accent);
}
.behavior-timeline .badge { margin-inline-start: 8px; }
@media (max-width: 80rem) {
  .behavior-timeline li { grid-template-columns: 1fr 1fr; }
}
@media (max-width: 72rem) {
  #behavior-findings .behavior-item summary { grid-template-columns: max-content minmax(0, 1fr) auto; }
  .behavior-item summary .table-secondary, .behavior-item summary time { grid-column: 1 / -1; }
  .behavior-item summary::after { grid-area: 1 / 3; }
}
@media (max-width: 44rem) {
  .behavior-timeline li { grid-template-columns: 1fr; }
  .behavior-filter button { text-align: left; flex: 1 1 100%; }
  .behavior-filter b { float: right; }
}
</style>
