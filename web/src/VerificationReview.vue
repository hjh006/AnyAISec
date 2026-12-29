<script setup lang="ts">
import VerificationGraph from './VerificationGraph.vue'
import BehaviorScores from './BehaviorScores.vue'
import { evidenceReasons } from './ai-continuous-verification'
import { computed, onMounted, onUnmounted, ref, shallowRef } from 'vue'
import { ApiError, InputError, describeError, downloadFile, formatDate, request, workspacePath, type Workspace } from './api'
import type { VerificationRun } from './ai-continuous-verification'
import { agentStatuses, matchesReport, priorityLabels, recommendationLinks, type VerificationReport } from './ai-verification-report'
import Icon from './Icon.vue'

const props = defineProps<{ workspace: Workspace; run: VerificationRun; runs: VerificationRun[] }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const controller = new AbortController()
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const receiptBase = workspacePath(props.workspace.slug) + '/ai-security/runtime-evidence/'
const base = workspacePath(props.workspace.slug) + '/ai-security/continuous-verification/' + props.run.id + '/report'
const report = shallowRef<VerificationReport>()
const error = ref('')
const working = ref(false)
const limit = ref(3)
const downloaded = ref(0)
const recommendations = computed(() => report.value?.recommendations.slice(0, limit.value) ?? [])
const roles = computed(() => new Map<string, string>(report.value?.agents.map(a => [a.role, a.label])))

async function read(exportFile = false) {
  if (!props.run.hasReport || working.value) return
  working.value = true
  error.value = ''
  try {
    if (exportFile) {
      await downloadFile(base + '/export', '赤翎-安全验证报告-' + props.run.id + '.md', controller.signal)
      downloaded.value++
    } else {
      const result = await request<VerificationReport>(base, { signal: controller.signal })
      if (controller.signal.aborted) return
      if (!matchesReport(result, props.run)) throw new InputError('报告内容不完整或与所选验证记录不匹配，请重新读取。')
      report.value = result
    }
  } catch (cause) {
    if (controller.signal.aborted) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    error.value = describeError(cause)
  } finally {
    working.value = false
  }
}
onMounted(() => read())
onUnmounted(() => controller.abort())
</script>

<template>
  <section class="panel" :aria-busy="working" aria-labelledby="verification-report">
    <div class="panel-heading">
      <div>
        <h2 id="verification-report">协同研判与报告
          <span v-if="report" class="badge" :class="report.priority === 'high' ? 'status-critical' : report.priority === 'clear' ? 'status-draft' : 'status-needs_work'">{{ priorityLabels[report.priority] }}</span>
        </h2>
        <p>验证 #{{ run.id }} · 按本地规则综合研判，不调用外部模型，不自动执行处置。</p>
      </div>
      <button v-if="report" type="button" class="button button-secondary" :disabled="working" @click="read(true)">
        <Icon name="download" />{{ working ? '正在下载…' : '下载 Markdown 报告' }}
      </button>
    </div>
    <p v-if="!run.hasReport" class="assurance-body">该验证记录未保存协同研判报告，可以查看下方基线和回执详情。</p>
    <div v-else-if="error" class="message message-error" role="alert">
      {{ error }} <button v-if="!report" type="button" class="table-link" @click="read()">重新读取</button>
    </div>
    <p v-else-if="working && !report" class="assurance-body" role="status">正在读取所选报告…</p>
    <template v-if="report">
      <div class="assurance-body">
        <strong>{{ report.summary }}</strong>
        <p class="field-hint">{{ formatDate(report.generatedAt, true) }} · 图谱 {{ report.graphNodes }} 个节点、{{ report.graphEdges }} 条关系 · 已核对 {{ report.verifiedSteps }} / {{ report.scannedSteps }} 个步骤 · {{ report.behaviorFindings }} 条行为线索</p>
        <p v-if="recommendations.length" class="field-hint">建议依据验证前 24 小时的运行证据和当时的配置生成，链接打开当前数据。</p>
      </div>
      <VerificationGraph :base="base" :report="report" :runs="runs" :downloaded="downloaded" @session-expired="emit('sessionExpired')" />
      <details class="assurance-details">
        <summary><strong>网关任务证据 · 已核对 {{ report.verifiedSteps }}/{{ report.scannedSteps }} 步</strong></summary>
        <p class="assurance-body field-hint">按网关任务准入时间取样，仅核对同一委托链和回执。下方独立接入点按应用和必需检查项计数，两组证据不能互相替代。</p>
        <div v-for="(row,i) in report.gatewayCoverage" :key="i" class="assurance-body">
          <strong>{{ row.applicationRef || '未能确认应用' }} · {{ row.verified }}/{{ row.scanned }} 步 · {{ evidenceReasons[row.reason] || row.reason }}</strong>
          <span class="table-secondary">{{ row.catalogDigest ? (row.catalogDigest === run.evidence.catalogDigest ? '当前发布版 v' + run.evidence.publishedRevision : '其他目录 …' + row.catalogDigest.slice(-12)) : '目录待核对' }} · {{ row.lastValidAt ? '最后有效 ' + formatDate(row.lastValidAt,true) : '未见有效步骤' }}</span>
          <span v-if="row.taskId && report.links && !report.links.tasks.includes(row.taskId)" class="field-hint">历史任务已不可查</span>
          <a v-else-if="row.taskId" class="table-link" :href="home + 'ai-gateway?tab=tasks&task=' + encodeURIComponent(row.taskId)">核对任务</a>
        </div>
        <p v-if="!report.gatewayCoverage?.length" class="assurance-body field-hint">{{ report.scannedSteps ? '此历史版本未记录应用明细。' : '本轮未见受管任务步骤。' }}</p>
      </details>
      <details v-if="report.effectiveness" class="assurance-details">
        <summary><strong>验证时的行为规则有效性</strong></summary>
        <BehaviorScores :card="report.effectiveness" />
      </details>
      <p v-if="report.truncated" class="message message-warning" role="status">此报告的分析或展示范围受限，请结合对应明细核实遗漏项。</p>
      <article v-for="(item, i) in recommendations" :key="i" class="assurance-body vr-item">
        <div class="vr-title">
          <span class="badge" :class="item.priority === 'high' ? 'status-critical' : 'status-needs_work'">{{ priorityLabels[item.priority] }}</span>
          <h3>{{ item.title }}</h3>
          <span class="field-hint">{{ roles.get(item.role) }}</span>
        </div>
        <p>{{ item.detail }}</p>
        <p class="vr-action">{{ item.action }}</p>
        <div class="page-actions">
          <a v-for="link in recommendationLinks(item, report.links)" :key="link.path" class="table-link" :href="home + link.path">{{ link.label }}</a>
          <span v-if="item.taskId && report.links && !report.links.tasks.includes(item.taskId)" class="field-hint">历史任务已不可查</span>
          <span v-if="item.gatewayReceiptId" class="field-hint">网关回执 #{{ item.gatewayReceiptId }}{{ report.links && !report.links.gatewayReceipts.includes(item.gatewayReceiptId) ? ' 已不可查' : '' }}</span>
          <span v-if="item.receiptId && report.links && !report.links.receipts.includes(item.receiptId)" class="field-hint">运行回执 #{{ item.receiptId }} 已不可查</span>
          <a v-else-if="item.receiptId" class="table-link" :href="receiptBase + item.receiptId" target="_blank" rel="noopener">运行回执 #{{ item.receiptId }} · JSON</a>
        </div>
      </article>
      <div v-if="report.recommendations.length > limit" class="assurance-body">
        <button type="button" class="table-link" @click="limit += 5">更多建议（剩余 {{ report.recommendations.length - limit }} 项）</button>
      </div>
      <details class="assurance-details">
        <summary>研判分工与依据（{{ report.agents.length }}）</summary>
        <div v-for="agent in report.agents" :key="agent.role" class="assurance-body vr-item">
          <div class="vr-title">
            <strong>{{ agent.label }}</strong>
            <span class="badge" :class="agent.status === 'clear' ? 'status-draft' : 'status-needs_work'">{{ agentStatuses[agent.status] }}</span>
            <span class="field-hint">核对 {{ agent.checked }} 项 · 提示 {{ agent.raised }} 项</span>
          </div>
          <p>{{ agent.summary }}</p>
        </div>
        <p class="assurance-body field-hint">报告摘要 {{ report.digest }}</p>
      </details>
    </template>
  </section>
</template>

<style scoped>
.vr-title { display: flex; flex-wrap: wrap; gap: 8px 12px; align-items: center; }
.vr-title h3 { font-size: var(--type-body); }
.vr-action { color: var(--ink); font-weight: 600; border-inline-start: 3px solid var(--accent); padding-inline-start: 10px; }
.vr-item { border-top: 1px solid var(--line); font-size: var(--type-meta); }
.vr-item .page-actions { gap: 8px 20px; }
#verification-report .badge { vertical-align: middle; margin-inline-start: 6px; }
</style>
