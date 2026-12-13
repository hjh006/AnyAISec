<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { ApiError, describeError, documentationUrl, downloadFile, formatDate, request, workspacePath, type Workspace } from './api'
import { assessmentFactSourceLabel } from './assessments'
import { useScenarioContext } from './scenario-context'
import { productScenarios, scenarios } from './scenario-navigation'
import { scenarioCheckOutcomeLabels, scenarioCheckRetestLabels, type ScenarioCheckFinding, type ScenarioCheckRun } from './scenario-checks'
import { controlKindLabels, controlResultLabel, controlStatusLabels, type ControlAction } from './security-operations'
import Icon from './Icon.vue'
import RuntimeEvidenceScope from './RuntimeEvidenceScope.vue'
import type { RuntimeEvidenceScope as RuntimeScope } from './runtime-evidence-scope'
import type { ScenarioTaskData } from './scenario-context'
import type { Asset } from './api'
import type { Activity } from './activity'
import ScenarioWorkspaceVisual from './ScenarioWorkspaceVisual.vue'
import IncidentRunStages from './IncidentRunStages.vue'
import AIDataCheckViews from './AIDataCheckViews.vue'

const props = defineProps<{ workspace: Workspace; scenarioId: string; taskId?: string; assetId: string; activityId: string; scopeReady: boolean; taskData?: ScenarioTaskData | null; selectedAsset?: Asset; selectedActivity?: Activity }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const { href } = useScenarioContext(props.workspace.slug)
const base = workspacePath(props.workspace.slug) + '/scenario-check-runs'
const lifetime = new AbortController()
const editor = computed(() => ['owner', 'operator'].includes(props.workspace.role))
const selected = ref<ScenarioCheckRun>()
const history = ref<ScenarioCheckRun[]>([])
const historyLimit = ref(50)
const historyTask = ref('')
const historyLoading = ref(false)
const detailLoading = ref(false)
const running = ref(false)
const exporting = ref(false)
const error = ref('')
const notice = ref('')
const ai = computed(() => props.scenarioId === 'ai')
const incident = computed(() => props.scenarioId === 'incident')
const workbench = computed(() => ai.value || incident.value)
const workbenchTitle = computed(() => ai.value ? 'AI 数据安全检查' : '风险监测与处置')
const workbenchTasks = computed(() => productScenarios.find(item => item.id === props.scenarioId)?.tasks ?? [])
const incidentViews = [
  { key: 'findings', label: '风险调查' },
  { key: 'response', label: '整改处置' },
  { key: 'retest', label: '复测与复核' },
] as const
const aiViews = [
  { key: 'findings', label: '检查发现' },
  { key: 'assessment', label: '使用范围' },
  { key: 'data', label: '输入与知识库' },
  { key: 'suppliers-tools', label: '模型与工具' },
] as const
const workbenchViews = computed(() => ai.value ? aiViews : incidentViews)
const workbenchStage = ref(workbenchViews.value.find(item => item.key === props.taskId)?.key ?? 'findings')
const view = ref<string>(workbenchStage.value)
const aiTopic = computed(() => {
  const key = view.value
  return ai.value && (key === 'assessment' || key === 'data' || key === 'suppliers-tools') ? key : undefined
})
const ledgerOpen = ref(false)
const ledgerAnchor = ref<HTMLElement>()
const runtimeOptions = ref<HTMLDetailsElement>()
async function openRuntimeOptions() { if (runtimeOptions.value) runtimeOptions.value.open = true; await nextTick(); runtimeOptions.value?.scrollIntoView({ block: 'nearest' }) }
async function openLedger(nextView: string, id?: string) {
  if (workbench.value && nextView === 'findings') workbenchStage.value = 'findings'
  view.value = nextView; ledgerOpen.value = true
  if (id) { selectedFindingId.value = id; outcomeFilter.value = '' }
  await nextTick(); ledgerAnchor.value?.scrollIntoView({ block: 'start', behavior: 'auto' })
}

function switchStage(stage: typeof workbenchStage.value) {
  workbenchStage.value = stage
  view.value = stage
}

const views = [{ key: 'findings', label: '检查发现' }, { key: 'evidence', label: '证据清单' }, { key: 'history', label: '历史结果' }]
const outcomeFilter = ref('')
const selectedFindingId = ref('')
const findings = computed(() => selected.value?.findings?.filter(item => !outcomeFilter.value || item.outcome === outcomeFilter.value) ?? [])
const finding = computed(() => findings.value.find(item => item.id === selectedFindingId.value) ?? findings.value[0])
const runtimeScope = ref<RuntimeScope>(); const runtimeScopeValid=ref(true); const runtimeEnabled=ref(false)
function runtimeChanged(scope: RuntimeScope | undefined, valid: boolean, enabled: boolean) {
  const wasEnabled = runtimeEnabled.value
  runtimeScope.value = scope
  runtimeScopeValid.value = valid
  runtimeEnabled.value = enabled
  if (wasEnabled || enabled) resetScope()
}
const canRun = computed(() => editor.value && (runtimeEnabled.value ? runtimeScopeValid.value && !!runtimeScope.value : props.scopeReady && !!props.assetId) && !running.value && !detailLoading.value && !actionBusy.value)
const selectedEvidence = computed(() => selected.value?.evidence?.filter(item => finding.value?.evidenceRefs.includes(item.id)) ?? [])
const runEvidence = computed(() => {
  const records = selected.value?.evidence ?? []
  return workbench.value ? [...records].sort((a, b) => (b.observedAt || '').localeCompare(a.observedAt || '')) : records
})
const findingActions = computed(() => selected.value?.actions?.filter(item => item.findingId === finding.value?.id) ?? [])
const actionFinding = ref<ScenarioCheckFinding>()
const actionDraft = reactive({ confirmed: false, durationMinutes: 60 })
watch(() => actionDraft.durationMinutes, () => { actionDraft.confirmed = false }, { flush: 'sync' })
watch([() => finding.value?.id, view], () => {
  actionFinding.value = undefined
  actionDraft.confirmed = false
}, { flush: 'sync' })
const actionBusy = ref(false)
const actionHeading = ref<HTMLElement>()
let historyController: AbortController | undefined
let detailController: AbortController | undefined
let runController: AbortController | undefined
let actionController: AbortController | undefined

function failure(cause: unknown) {
  if (lifetime.signal.aborted) return
  if (cause instanceof ApiError && cause.status === 401) { emit('sessionExpired'); return }
  error.value = describeError(cause)
}
function outcomeClass(outcome: string) { return outcome === 'compliant' ? 'status-verified' : outcome === 'non_compliant' ? 'status-critical' : 'status-draft' }
function outcomeLabel(outcome: string) { return scenarioCheckOutcomeLabels[outcome] || outcome }
function runTitle(value: ScenarioCheckRun) { return value.task ? scenarios.find(scene => scene.id === value.scenario)?.tasks.find(task => task.id === value.task)?.label || value.task : '场景综合检查' }
function selectResult(value: ScenarioCheckRun) { selected.value = value; selectedFindingId.value = ''; outcomeFilter.value = ''; actionFinding.value = undefined }
function openHistoryRun(id: number) {
  switchStage(incident.value ? workbenchStage.value : 'findings')
  void loadDetail(id)
}
async function loadHistory() {
  historyController?.abort()
  history.value = []
  if (!runtimeEnabled.value && !props.assetId && !props.activityId) { historyLoading.value = false; return }
  const operation = new AbortController(); historyController = operation; historyLoading.value = true
  const query = new URLSearchParams({ scenario: props.scenarioId, task: workbench.value ? historyTask.value : props.taskId ?? '' })
  if (runtimeEnabled.value) {if(!runtimeScope.value){historyLoading.value=false;return};for(const [key,value] of Object.entries(runtimeScope.value))query.set(key,String(value))}
  else {if (props.assetId) query.set('assetId', props.assetId);if (props.activityId) query.set('activityId', props.activityId)}
  try {
    const value = await request<{ items: ScenarioCheckRun[]; limit: number }>(base + '?' + query, { signal: operation.signal })
    if (!operation.signal.aborted) {
      history.value = value.items; historyLimit.value = value.limit ?? 50
      const legacyTask = workbench.value && !historyTask.value && props.taskId
      let preferred = legacyTask ? value.items.find(item => item.task === legacyTask) : undefined
      if (legacyTask && !selected.value && !preferred && value.items.length >= historyLimit.value) {
        query.set('task', legacyTask)
        const legacy = await request<{ items: ScenarioCheckRun[] }>(base + '?' + query, { signal: operation.signal })
        if (operation.signal.aborted) return
        preferred = legacy.items[0]
      }
      const latest = preferred ?? value.items[0]
      if (!selected.value && latest) await loadDetail(latest.id)
    }
  } catch (cause) { if (!operation.signal.aborted) failure(cause) }
  finally { if (!operation.signal.aborted) historyLoading.value = false }
}
async function loadDetail(id: number) {
  detailController?.abort()
  const operation = new AbortController(); detailController = operation; detailLoading.value = true; error.value = ''
  try {
    const value = await request<ScenarioCheckRun>(base + '/' + id, { signal: operation.signal })
    if (!operation.signal.aborted) selectResult(value)
  } catch (cause) { if (!operation.signal.aborted) failure(cause) }
  finally { if (!operation.signal.aborted) detailLoading.value = false }
}
async function run(previous?: ScenarioCheckRun) {
  if (!canRun.value) return
  const chosenScope=previous?previous.scope:runtimeScope.value
  const operation = new AbortController(); runController = operation
  running.value = true; error.value = ''; notice.value = ''
  try {
    const value = await request<ScenarioCheckRun>(base, { method: 'POST', signal: operation.signal, body: JSON.stringify({ scenario: previous?.scenario ?? props.scenarioId, task: previous?.task ?? (workbench.value ? '' : props.taskId ?? ''), assetId: previous?.assetId ?? (runtimeEnabled.value ? 0 : Number(props.assetId) || 0), activityId: previous ? previous.activityId ?? 0 : runtimeEnabled.value ? 0 : Number(props.activityId) || 0, ...(chosenScope ? {scope:chosenScope}:{}), ...(previous ? { previousRunId: previous.id } : {}) }) })
    if (!operation.signal.aborted) {
      selectResult(value)
      switchStage(incident.value && previous ? 'retest' : 'findings')
      await loadHistory()
      if (operation.signal.aborted) return
      notice.value = previous ? '已保存本次复查结果，是否取得新来源观察请核对复测状态。' : '检查结果已保存，判定基于本次可用来源事实。'
    }
  } catch (cause) { if (!operation.signal.aborted) failure(cause) }
  finally { if (!operation.signal.aborted) running.value = false }
}
async function exportRun(format: 'html' | 'json' | 'csv' | 'zip') {
  if (!selected.value || exporting.value) return
  exporting.value = true; error.value = ''
  try { await downloadFile(base + '/' + selected.value.id + '/export?' + new URLSearchParams({ format }), `scenario-check-${selected.value.id}.${format}`, lifetime.signal) }
  catch (cause) { failure(cause) }
  finally { exporting.value = false }
}
async function proposeRemediation(value: ScenarioCheckFinding) {
  if (!editor.value || actionBusy.value || detailLoading.value || running.value) return
  const target = selected.value?.findings?.find(item => item.id === value.id)
  if (!target?.remediation.executable || target.actionId || selected.value?.actions?.some(item => item.findingId === target.id)) return
  // The response list can start a request for a different finding than the detail panel.
  if (outcomeFilter.value && target.outcome !== outcomeFilter.value) outcomeFilter.value = ''
  selectedFindingId.value = target.id
  actionFinding.value = target
  actionDraft.confirmed = false
  actionDraft.durationMinutes = 60
  await nextTick()
  actionHeading.value?.focus({ preventScroll: true })
  actionHeading.value?.scrollIntoView({ block: 'nearest' })
}
async function submitRemediation() {
  if (!selected.value || !actionFinding.value || !editor.value || actionBusy.value) return
  if (!actionDraft.confirmed || actionFinding.value.id !== finding.value?.id || detailLoading.value || running.value) return
  actionDraft.confirmed = false
  if (!Number.isInteger(actionDraft.durationMinutes) || actionDraft.durationMinutes < 1 || actionDraft.durationMinutes > 1440) { error.value = '授权有效期应为 1 至 1440 分钟的整数。'; return }
  const operation = new AbortController(); actionController = operation; actionBusy.value = true; error.value = ''; notice.value = ''
  try {
    const value = await request<ControlAction>(base + '/' + selected.value.id + '/findings/' + encodeURIComponent(actionFinding.value.id) + '/remediation', { method: 'POST', signal: operation.signal, body: JSON.stringify({ reason: 'scenario_finding', durationMinutes: actionDraft.durationMinutes }) })
    if (!operation.signal.aborted) { actionFinding.value = undefined; await loadDetail(selected.value.id); notice.value = `受控整改申请 #${value.id} 已创建，等待独立审批及来源执行。执行回执与新来源复测分别核对。` }
  } catch (cause) { if (!operation.signal.aborted) failure(cause) }
  finally { if (!operation.signal.aborted) actionBusy.value = false }
}
function resetScope() {
  historyController?.abort(); detailController?.abort(); runController?.abort(); actionController?.abort()
  running.value = false; detailLoading.value = false; actionBusy.value = false
  selected.value = undefined; selectedFindingId.value = ''; actionFinding.value = undefined; error.value = ''; notice.value = ''; outcomeFilter.value = ''; historyTask.value = ''
  void loadHistory()
}
watch(() => [props.scenarioId, props.taskId, props.assetId, props.activityId], resetScope)
onMounted(() => { void loadHistory() })
onBeforeUnmount(() => { lifetime.abort(); historyController?.abort(); detailController?.abort(); runController?.abort(); actionController?.abort() })
defineExpose({ run, canRun, running, runtimeEnabled })
</script>

<template>
  <section class="scenario-checks" :class="{ 'is-workbench': workbench }" aria-label="技术检查与场景证据" :aria-busy="running || detailLoading || actionBusy">

    <p v-if="error" class="message message-error" role="alert">{{ error }}</p><p v-if="notice" class="message message-success" role="status">{{ notice }}</p>
    <ScenarioWorkspaceVisual v-if="!workbench" :slug="workspace.slug" :scenario-id="scenarioId" :task-id="taskId" :data="taskData" :asset="selectedAsset" :activity="selectedActivity" :run="selected" :runtime="runtimeEnabled" :runtime-input="runtimeScope" :editor="editor" :busy="running || detailLoading || actionBusy || exporting" @finding="id => openLedger('findings',id)" @ledger="openLedger" @runtime="openRuntimeOptions" @remediate="proposeRemediation" @export="exportRun('zip')" />
    <details ref="runtimeOptions" class="scenario-runtime-options">
      <summary>
        {{ workbench ? '按独立运行时来源检查' : '独立运行时来源范围（可选）' }}
        <span v-if="workbench && runtimeEnabled" class="workbench-runtime-selected">{{ runtimeScope ? '来源 #' + runtimeScope.sourceId + ' · ' + runtimeScope.service : '待选择来源与时间窗' }}</span>
      </summary>
      <RuntimeEvidenceScope :workspace="workspace" @change="runtimeChanged" @session-expired="emit('sessionExpired')"/>
      <p v-if="workbench && runtimeEnabled" class="scenario-check-message">独立来源按所选时间窗检查，资产和处理活动范围暂停使用。</p>
    </details>
    <p v-if="!workbench && runtimeEnabled" class="scenario-check-message">本次按独立运行时来源范围检查，不将该来源伪关联到上方数据库或业务资产。来源观察不完整的项目保持待核实。</p>
    <component :is="workbench ? 'section' : 'details'" ref="ledgerAnchor" class="scenario-result-ledger"
               :aria-label="workbench ? workbenchTitle + '工作台' : undefined" :open="workbench ? undefined : ledgerOpen" @toggle="ledgerOpen = ($event.target as HTMLDetailsElement).open">
    <template v-if="workbench">
      <div class="workbench-toolbar">
        <nav class="scenario-check-tabs workbench-view-nav" :aria-label="workbenchTitle + '视图'">
          <button v-for="item in workbenchViews" :key="item.key" type="button" :aria-pressed="view === item.key" :class="{ active: view === item.key }" @click="switchStage(item.key)">{{ item.label }}</button>
        </nav>
        <div class="workbench-tools" role="group" aria-label="检查记录">
          <button class="table-link" type="button" :aria-pressed="view === 'evidence'" :disabled="!selected || detailLoading" @click="view = 'evidence'"><Icon name="reports"/>证据清单</button>
          <button class="table-link" type="button" :aria-pressed="view === 'history'" @click="view = 'history'; loadHistory()"><Icon name="audit"/>检查历史</button>
        </div>
      </div>
    </template>
    <template v-else>
      <summary>技术发现工作表、证据清单与历史记录</summary>
      <div class="scenario-check-runbar"><div><h2 id="scenario-check-results-title">技术检查与发现</h2><p>分析当前已采集事实，保存规则、证据和范围；新来源采集与结果复查分别记录。</p></div><div class="scenario-check-actions"><button class="button button-secondary" type="button" :disabled="historyLoading || running" @click="view = 'history'; loadHistory()">查看历史结果</button><button v-if="editor" class="button button-primary" type="button" :disabled="!canRun" @click="run()"><Icon name="checks"/>{{ running ? '正在运行检查…' : '运行检查' }}</button></div></div>
      <nav class="scenario-check-tabs" aria-label="技术检查结果视图"><button v-for="item in views" :key="item.key" type="button" :aria-pressed="view === item.key" :class="{active:view === item.key}" @click="view = item.key">{{ item.label }}</button></nav>
    </template>
    <div class="scenario-workspace-body" :class="{ 'workbench-body': workbench }">
    <template v-if="selected && view !== 'history' && (!workbench || !detailLoading)">
      <div class="scenario-check-result-head">
        <div>
          <span class="badge" :class="outcomeClass(selected.outcome)">{{ outcomeLabel(selected.outcome) }}</span>
          <strong>{{ workbench ? '检查' : runTitle(selected) }} #{{ selected.id }} · {{ selected.scope?.service || selected.assetName || '运行时来源' }}</strong>
          <span>{{ formatDate(selected.createdAt) }} · {{ selected.actor }}<template v-if="ai && selected.previousRunId"> · {{ scenarioCheckRetestLabels[selected.retestState] || selected.retestState }}</template></span>
        </div>
        <div class="scenario-check-actions">
          <button class="button button-secondary" type="button" :disabled="detailLoading || running || actionBusy" @click="loadDetail(selected.id)">刷新结果</button>
          <button v-if="!incident && editor" class="button button-secondary" type="button" :disabled="!canRun" @click="run(selected)">按本次范围复查</button>
        </div>
      </div>
      <dl v-if="!workbench || view === 'findings'" class="scenario-check-counts"><div class="glass-spotlight"><dt>符合</dt><dd>{{ selected.counts.compliant.toLocaleString('zh-CN') }}</dd></div><div class="glass-spotlight"><dt>不符合</dt><dd>{{ selected.counts.nonCompliant.toLocaleString('zh-CN') }}</dd></div><div class="glass-spotlight"><dt>待核实</dt><dd>{{ selected.counts.needsVerification.toLocaleString('zh-CN') }}</dd></div><div v-if="!workbench" class="glass-spotlight"><dt>复测状态</dt><dd class="scenario-check-retest">{{ scenarioCheckRetestLabels[selected.retestState] || selected.retestState }}</dd></div></dl>
      <component :is="workbench ? 'details' : 'div'" class="scenario-run-notes">
        <summary v-if="workbench">采用范围、检查说明与导出</summary>
        <p class="scenario-check-projection">{{ selected.engineVersion }}<template v-if="selected.assetId"> · 资产分类 v{{ selected.assetRevision }}</template><template v-if="selected.scope"> · 来源 #{{selected.scope.sourceId}} / {{selected.scope.service}} · {{formatDate(selected.scope.from)}} 至 {{formatDate(selected.scope.to)}}<template v-if="selected.scope.method || selected.scope.route"> · 接口 {{ selected.scope.method }} {{ selected.scope.route }}</template><template v-if="selected.scope.subjectRef"> · 主体 {{selected.scope.subjectRef}}</template><template v-if="selected.scope.clientIp"> · IP {{selected.scope.clientIp}}</template></template><template v-if="selected.activityId"> · 活动 #{{ selected.activityId }} / v{{ selected.activityRevision }}</template><template v-if="selected.previousRunId"> · 关联前次检查 #{{ selected.previousRunId }}</template>。本次依据已存来源事实完成检查；无新来源观察时不会标记源端复测完成。</p>
        <ul v-if="selected.warnings?.length" class="scenario-check-warnings"><li v-for="warning in selected.warnings" :key="warning">{{ warning }}</li></ul>
        <div class="scenario-check-exportbar"><span>本次检查报告与证据</span><button class="table-link" type="button" :disabled="exporting" @click="exportRun('html')">导出 HTML 报告</button><button class="table-link" type="button" :disabled="exporting" @click="exportRun('json')">导出 JSON 快照</button><button class="table-link" type="button" :disabled="exporting" @click="exportRun('csv')">导出发现 CSV</button><button class="table-link" type="button" :disabled="exporting" @click="exportRun('zip')">下载证据包 ZIP</button></div>
      </component>

      <h2 v-if="workbench && view === 'findings'" class="workbench-findings-heading">检查发现</h2>
      <div v-if="view === 'findings'" class="scenario-findings-layout"><div class="scenario-findings-main"><div class="scenario-findings-filter"><label>检查结果<select v-model="outcomeFilter"><option value="">全部结果</option><option v-for="(label,key) in scenarioCheckOutcomeLabels" :key="key" :value="key">{{ label }}</option></select></label><span class="table-number">本次 {{ findings.length.toLocaleString('zh-CN') }} 项</span></div><div class="table-scroll" role="region" tabindex="0" aria-label="本次技术检查发现"><table class="data-table scenario-findings-table"><thead><tr><th scope="col">检查项与要求</th><th scope="col">结果</th><th scope="col">观察与范围</th><th scope="col" class="table-number">证据</th></tr></thead><tbody><tr v-for="item in findings" :key="item.id" :class="{selected:finding?.id === item.id}" :aria-selected="finding?.id === item.id"><th scope="row"><button class="scenario-finding-select" type="button" :aria-pressed="finding?.id === item.id" @click="selectedFindingId = item.id">{{ item.title }}</button><span class="table-secondary">{{ item.requirementCode }} · {{ item.ruleVersion }}</span></th><td><span class="badge" :class="outcomeClass(item.outcome)">{{ outcomeLabel(item.outcome) }}</span></td><td>{{ item.observed }}<span class="table-secondary">{{ item.coverage }}</span></td><td class="table-number">{{ item.evidenceRefs.length.toLocaleString('zh-CN') }} 项<span v-if="item.missingConditions.length" class="table-secondary">{{ item.missingConditions.length.toLocaleString('zh-CN') }} 项待核实条件</span></td></tr></tbody></table><p v-if="!findings.length" class="empty-state">当前筛选下没有检查项。</p></div></div>
        <section v-if="finding" class="scenario-finding-detail" aria-labelledby="scenario-finding-title"><h3 id="scenario-finding-title">{{ finding.title }}</h3><span class="badge" :class="outcomeClass(finding.outcome)">{{ outcomeLabel(finding.outcome) }}</span><dl><div><dt>核查要求</dt><dd>{{ finding.expected }}</dd></div><div><dt>本次观察</dt><dd>{{ finding.observed }}</dd></div><div><dt>采用依据</dt><dd><a v-if="documentationUrl(finding.basis.url)" class="table-link" :href="documentationUrl(finding.basis.url)" target="_blank" rel="noopener noreferrer">{{ finding.basis.title }}</a><span v-else>{{ finding.basis.title }}</span><span class="table-secondary">{{ finding.basis.clause }} · {{ finding.basis.version }}</span></dd></div><div><dt>观察覆盖</dt><dd>{{ finding.coverage }}</dd></div><div><dt>整改建议</dt><dd>{{ finding.remediation.advice }}</dd></div></dl><section v-if="finding.missingConditions.length" class="scenario-finding-gaps"><h4>尚待核实</h4><ul><li v-for="condition in finding.missingConditions" :key="condition">{{ condition }}</li></ul></section><details v-if="selectedEvidence.length" class="scenario-finding-evidence"><summary>采用证据（{{ selectedEvidence.length.toLocaleString('zh-CN') }}）</summary><ul><li v-for="evidence in selectedEvidence" :key="evidence.id"><strong>{{ assessmentFactSourceLabel(evidence.source) }}</strong><span>{{ evidence.record }}</span><time v-if="evidence.observedAt">{{ formatDate(evidence.observedAt) }}</time><span>{{ evidence.scope }}</span></li></ul></details><div class="scenario-finding-next"><a v-if="finding.checkId" class="button button-secondary" :href="href('checks/' + finding.checkId)">查看关联检查与复测</a><template v-for="action in findingActions" :key="action.actionId"><a class="button button-secondary" :href="href('operations/' + action.actionId)">处置 #{{ action.actionId }} · {{ action.status === 'applied' ? '来源回执已执行，待复测/复核' : controlStatusLabels[action.status] || action.status }}</a><p v-if="action.result">{{ controlResultLabel(action.result.code) }}；来源执行回执与新来源复测分别核对。</p></template><a v-if="finding.actionId && !findingActions.some(action => action.actionId === finding?.actionId)" class="button button-secondary" :href="href('operations/' + finding.actionId)">查看处置 #{{ finding.actionId }}</a><button v-if="editor && finding.remediation.executable && !findingActions.length && !finding.actionId" class="button button-primary" type="button" :disabled="actionBusy || detailLoading || running" @click="proposeRemediation(finding)">申请受控整改</button><p v-if="finding.outcome === 'compliant'" class="field-hint">本项技术检查符合，无需发起修复。</p><p v-else-if="!finding.remediation.executable" class="field-hint">{{ finding.remediation.reason || '此项暂无可执行的自动处置，按建议整改后取得同范围新来源事实再复查。' }}</p></div></section>
      </div>

      <section v-else-if="view === 'evidence'" class="scenario-check-evidence"><div class="scenario-check-section-title"><component :is="workbench ? 'h2' : 'h3'">本次采用的技术证据</component><span>{{ (selected.evidence?.length ?? 0).toLocaleString('zh-CN') }} 项 · 按本次范围冻结</span></div><article v-for="evidence in runEvidence" :key="evidence.id"><div><strong>{{ assessmentFactSourceLabel(evidence.source) }}</strong><span class="mono">{{ evidence.id }}</span></div><dl><div><dt>来源记录</dt><dd>{{ evidence.record }}</dd></div><div><dt>观察时点</dt><dd>{{ evidence.observedAt ? formatDate(evidence.observedAt) : '未提供' }}</dd></div><div><dt>实际范围</dt><dd>{{ evidence.scope }}</dd></div><div><dt>证据摘要</dt><dd class="mono">{{ evidence.digest }}</dd></div></dl><details><summary>查看冻结证据内容</summary><pre data-copy-enhanced="true">{{ JSON.stringify(evidence.snapshot,null,2) }}</pre></details></article><p v-if="!selected.evidence?.length" class="empty-state">本次没有可采用的来源证据，检查项保持待核实并列出缺口。</p></section>

      <IncidentRunStages v-else-if="incident && (view === 'response' || view === 'retest')"
        :slug="workspace.slug" :view="view" :run="selected" :editor="editor" :can-run="canRun"
        :busy="running || detailLoading || actionBusy" @finding="id => openLedger('findings', id)" @remediate="proposeRemediation" @rerun="run(selected)"/>
    </template>

    <AIDataCheckViews v-if="aiTopic" :slug="workspace.slug" :topic="aiTopic" :facts="taskData?.facts"
      :runtime="runtimeEnabled || !!selected?.scope" :has-scope="!!(assetId || activityId)"/>
    <section v-else-if="view === 'history'" class="scenario-check-history"><div class="scenario-check-section-title"><component :is="workbench ? 'h2' : 'h3'">当前范围历史检查</component>
      <label v-if="workbench" class="workbench-history-filter">检查类型
        <select v-model="historyTask" @change="loadHistory">
          <option value="">全部检查</option>
          <option v-for="item in workbenchTasks" :key="item.id" :value="item.id">{{ item.label }}</option>
        </select>
      </label>
      <span class="table-number">当前筛选最近 {{ historyLimit }} 次 · {{ history.length.toLocaleString('zh-CN') }} 条</span></div><p v-if="historyLoading" class="empty-state" role="status">正在读取历史结果…</p><div v-else-if="history.length" class="table-scroll" role="region" tabindex="0" aria-label="历史检查结果"><table class="data-table"><thead><tr><th scope="col">检查与资产</th><th scope="col">本次判定</th><th scope="col">观察与复查</th><th scope="col" class="table-date">执行人 / 时间</th><th scope="col" class="table-actions">操作</th></tr></thead><tbody><tr v-for="item in history" :key="item.id" :class="{ 'is-selected': selected?.id === item.id }"><th scope="row">#{{ item.id }} · {{ item.assetName }}<span class="table-secondary">{{ runTitle(item) }} · {{ item.engineVersion }}</span></th><td><span class="badge" :class="outcomeClass(item.outcome)">{{ outcomeLabel(item.outcome) }}</span><span class="table-secondary">符合 {{ item.counts.compliant.toLocaleString('zh-CN') }} / 不符合 {{ item.counts.nonCompliant.toLocaleString('zh-CN') }} / 待核实 {{ item.counts.needsVerification.toLocaleString('zh-CN') }}</span></td><td>{{ scenarioCheckRetestLabels[item.retestState] || item.retestState }}<span v-if="item.previousRunId" class="table-secondary">前次 #{{ item.previousRunId }}</span></td><td class="table-date">{{ item.actor }}<span class="table-secondary">{{ formatDate(item.createdAt) }}</span></td><td class="table-actions"><button class="table-link" type="button" :disabled="detailLoading" @click="openHistoryRun(item.id)">查看结果与证据</button></td></tr></tbody></table></div><p v-else class="empty-state">{{ workbench && (runtimeEnabled ? !runtimeScope : !assetId && !activityId) ? '选择检查范围后，可以查看该范围的历史结果。' : '当前范围暂无历史检查。运行检查后，将保留逐项发现、依据与证据快照。' }}</p></section>
    <div v-else-if="workbench && !selected" class="workbench-empty">
      <p v-if="historyLoading || detailLoading || running" class="scenario-check-message" role="status">正在读取检查结果…</p>
      <template v-else>
        <h2>{{ view === 'response' ? '暂无整改记录' : view === 'retest' ? '暂无复测记录' : '暂无检查发现' }}</h2>
        <p v-if="runtimeEnabled ? !runtimeScope : !assetId && !activityId">先选择资产、处理活动或独立运行时来源。</p>
        <p v-else>{{ editor ? '运行检查后，即可查看发现、关联处置和复测记录。' : '当前范围尚无已保存的检查结果。' }}</p>
      </template>
    </div>
    <p v-else-if="!selected && !historyLoading && !detailLoading" class="empty-state">暂无检查结果。选择范围并运行检查，或打开已有历史结果。</p>
    <p v-if="detailLoading && (!workbench || selected)" class="scenario-check-message" role="status">正在读取本次结果与证据…</p>
    </div>
    </component>

    <details class="scenario-check-help">
      <summary>本次检查能力与采用边界</summary>
      <p v-if="!workbench && !runtimeEnabled && !assetId && !activityId" class="scenario-check-message">先选择已授权资产或处理活动，再运行检查或查看该范围的历史结果。</p>
      <p v-else-if="!workbench && !taskId" class="scenario-check-message">当前为场景综合技术检查，使用本页列明的技术规则；选择专项项可进一步核对采用范围和技术证据。</p>
      <p v-else-if="!editor" class="scenario-check-message">当前角色可查看检查结果、证据与报告；负责人或经办人可运行检查及申请受控整改。</p>
      <p class="scenario-check-message">资产范围核对分类一致性、数据库直接授权与保护配置覆盖；运行时范围核对实际用户/IP、敏感数据、共享及目的地观察与已配置策略。未提供事实或许可基线时保持待核实。</p>
    </details>
    <section v-if="actionFinding" class="scenario-check-remediation" aria-labelledby="scenario-action-title"><h3 ref="actionHeading" id="scenario-action-title" tabindex="-1">申请受控整改 · {{ actionFinding.title }}</h3><p>{{ controlKindLabels[actionFinding.remediation.kind as keyof typeof controlKindLabels] || actionFinding.remediation.kind }} · {{ actionFinding.remediation.reason }}</p><dl v-if="actionFinding.remediation.target" class="scenario-remediation-target"><div v-if="actionFinding.remediation.target.assetId"><dt>拟操作资产</dt><dd class="mono">#{{ actionFinding.remediation.target.assetId }}</dd></div><div v-if="actionFinding.remediation.target.operationsSourceId"><dt>来源执行器</dt><dd class="mono">#{{ actionFinding.remediation.target.operationsSourceId }}</dd></div><div v-if="actionFinding.remediation.target.role"><dt>账号 / 角色</dt><dd class="mono">{{ actionFinding.remediation.target.role }}</dd></div><div v-if="actionFinding.remediation.target.method || actionFinding.remediation.target.route"><dt>请求范围</dt><dd class="mono">{{ actionFinding.remediation.target.method }} {{ actionFinding.remediation.target.route }}</dd></div></dl><form @submit.prevent="submitRemediation"><p>{{ actionFinding.remediation.advice }}</p><label>授权有效期（分钟）<input v-model.number="actionDraft.durationMinutes" type="number" min="1" max="1440" required :disabled="actionBusy"></label><p class="field-hint">申请关联当前检查发现。独立审批通过后，由已登记来源执行并返回回执。</p>
        <label class="decision-confirm">
          <input type="checkbox" v-model="actionDraft.confirmed" :disabled="actionBusy" required>
          我已核对整改目标、操作范围和授权有效期，确认提交审批。
        </label><div class="scenario-check-actions"><button class="button button-secondary" type="button" :disabled="actionBusy" @click="actionFinding = undefined">取消</button><button class="button button-primary" :disabled="actionBusy || detailLoading || running || !actionDraft.confirmed">{{ actionBusy ? '提交中…' : '提交独立审批' }}</button></div></form></section>
  </section>
</template>

<style scoped>
.scenario-checks {
  min-width: 0;
  background: transparent;
  padding: 0 0 16px;
  border: 0;
  display: grid;
  gap: 14px;
}
.scenario-checks.is-workbench { gap: 14px; padding-top: 4px; }
.scenario-checks > .message { --notice-padding-block: 10px; --notice-padding-inline: 14px; font-size: var(--type-meta); margin: 0; }
.scenario-workspace-body:not(.workbench-body), div.scenario-run-notes { display: contents; }
.scenario-check-runbar { display: flex; justify-content: space-between; gap: 16px; align-items: center; margin: 10px 0 14px; }
.scenario-check-runbar h2 { font-size: 16px; margin: 0 0 6px; }
.scenario-check-runbar p { font-size: var(--type-caption); color: var(--secondary); line-height: 1.75; max-width: 65ch; margin: 0; }
.scenario-check-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; }
.scenario-check-actions .button { white-space: nowrap; }
.scenario-check-message { font-size: var(--type-caption); color: var(--secondary); line-height: 1.75; max-width: 65ch; margin: 0; }
.scenario-runtime-options { border-bottom: 1px solid var(--line); margin-top: 0; }
.scenario-runtime-options > summary,
.scenario-result-ledger > summary { cursor: pointer; font-size: var(--type-meta); font-weight: 600; color: var(--accent); padding: 10px 0; min-height: 40px; }
.is-workbench .scenario-runtime-options { padding: 0 4px; border-bottom: 0; }
.is-workbench .scenario-runtime-options > summary { min-height: 40px; padding: 8px 4px; }
.is-workbench .scenario-runtime-options > p { margin: 8px 0 0; }
.workbench-runtime-selected { color: var(--secondary); margin-inline-start: 8px; overflow-wrap: anywhere; }
.scenario-result-ledger { background: var(--surface-solid); border: 1px solid var(--card-border); border-radius: 16px; box-shadow: var(--card-specular), var(--card-shadow); padding: 0 18px; min-width: 0; }
.scenario-result-ledger[open] { padding-bottom: 18px; }
.is-workbench .scenario-result-ledger { padding: 0; }
.workbench-toolbar { display: flex; align-items: center; justify-content: space-between; gap: 12px 16px; flex-wrap: wrap; padding: 14px 18px; border-bottom: 1px solid var(--line); }
.workbench-tools { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 16px; }
.is-workbench .workbench-tools button { display: inline-flex; align-items: center; gap: 5px; min-height: var(--control-height, 38px); color: var(--secondary); }
.is-workbench .workbench-tools button:hover { color: var(--accent); }
.is-workbench .workbench-tools [aria-pressed="true"] { color: var(--accent); text-decoration: underline; text-underline-offset: 4px; }
.is-workbench .workbench-tools button:disabled { cursor: default; opacity: 0.55; }
.workbench-body { display: grid; gap: 18px; padding: 18px; min-width: 0; }
.scenario-check-result-head { display: flex; justify-content: space-between; align-items: center; gap: 12px; }
.is-workbench .scenario-check-result-head { padding-bottom: 12px; border-bottom: 1px solid var(--line); }
.scenario-check-result-head > div:first-child { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; min-width: 0; font-size: var(--type-caption); }
.scenario-check-result-head strong { overflow-wrap: anywhere; }
.scenario-check-result-head > div > span:last-child { color: var(--secondary); }
.scenario-check-counts {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr)) minmax(200px, 1.8fr);
  gap: 10px;
  margin: 0;
}
.is-workbench .scenario-check-counts { grid-template-columns: repeat(3, minmax(0, 1fr)); }
.scenario-check-counts > div {
  position: relative;
  overflow: hidden;
  padding: 14px 16px;
  border: 1px solid var(--card-border);
  border-radius: 13px;
  background:
    linear-gradient(90deg, var(--accent), color-mix(in srgb, var(--accent) 24%, transparent)) top 0 left 14px / calc(100% - 28px) 2px no-repeat,
    color-mix(in srgb, var(--surface-subtle) 50%, var(--surface-solid));
  box-shadow: var(--card-specular), var(--card-shadow);
  transition: transform 180ms var(--ease-apple), border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}
.scenario-check-counts > div:hover { transform: translateY(-2px); border-color: var(--spot-border); box-shadow: var(--card-specular), var(--card-shadow-hover); }
.scenario-check-counts > div:first-child {
  background:
    linear-gradient(90deg, var(--teal), color-mix(in srgb, var(--teal) 24%, transparent)) top 0 left 14px / calc(100% - 28px) 2px no-repeat,
    color-mix(in srgb, var(--surface-subtle) 50%, var(--surface-solid));
}
.scenario-check-counts > div:nth-child(2) {
  background:
    linear-gradient(90deg, var(--state-bad), color-mix(in srgb, var(--state-bad) 24%, transparent)) top 0 left 14px / calc(100% - 28px) 2px no-repeat,
    color-mix(in srgb, var(--surface-subtle) 50%, var(--surface-solid));
}
.scenario-check-counts > div:nth-child(3) {
  background:
    linear-gradient(90deg, var(--state-warn), color-mix(in srgb, var(--state-warn) 24%, transparent)) top 0 left 14px / calc(100% - 28px) 2px no-repeat,
    color-mix(in srgb, var(--surface-subtle) 50%, var(--surface-solid));
}
.is-workbench .scenario-check-counts > div:last-child { grid-column: auto; }
.scenario-check-counts dt { font-size: var(--type-caption); font-weight: 560; color: var(--secondary); }
.scenario-check-counts dd { margin: 5px 0 0; font-size: var(--type-metric); font-weight: 700; letter-spacing: -0.02em; line-height: 1.25; font-variant-numeric: tabular-nums; }
.scenario-check-counts > div:first-child dd { color: var(--teal); }
.scenario-check-counts > div:nth-child(2) dd { color: var(--state-bad); }
.scenario-check-counts > div:nth-child(3) dd { color: var(--state-warn); }
.scenario-check-counts dd.scenario-check-retest { font-size: 14px; line-height: 1.55; font-weight: 620; color: var(--ink); }
.scenario-check-projection { font-size: var(--type-caption); color: var(--secondary); line-height: 1.75; max-width: 72ch; margin: 0; }
.scenario-check-warnings { margin: 0; padding: 12px 14px 12px 30px; border: 1px solid var(--state-warn-line); border-radius: 12px; background: var(--state-warn-bg); color: var(--state-warn); font-size: var(--type-caption); line-height: 1.75; }
.scenario-check-exportbar { display: flex; align-items: center; gap: 10px 16px; flex-wrap: wrap; font-size: var(--type-caption); padding: 12px 0; border-block: 1px solid var(--line); }
.scenario-check-exportbar > span { font-weight: 600; color: var(--secondary); }
.is-workbench .scenario-run-notes { color: var(--secondary); font-size: var(--type-meta); }
.is-workbench .scenario-run-notes > summary { color: var(--accent); min-height: 36px; padding: 6px 0; cursor: pointer; }
.is-workbench .scenario-run-notes[open] > * + * { margin-top: 10px; }
.scenario-findings-layout { display: grid; grid-template-columns: minmax(0, 1fr) 340px; gap: 20px; align-items: start; }
.scenario-findings-main { min-width: 0; }
.scenario-findings-filter { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 12px; font-size: var(--type-caption); color: var(--secondary); padding: 0 0 12px; }
.scenario-findings-filter label { display: flex; align-items: center; gap: 8px; }
.scenario-checks select,
.scenario-checks input,
.scenario-checks textarea { min-width: 0; max-width: 100%; }
.scenario-findings-table { min-width: 590px; table-layout: fixed; }
.scenario-findings-table thead th:nth-child(1) { width: 33%; }
.scenario-findings-table thead th:nth-child(2) { width: 16%; }
.scenario-findings-table thead th:nth-child(3) { width: 37%; }
.scenario-findings-table thead th:nth-child(4) { width: 14%; }
.scenario-findings-table :is(th, td) { overflow-wrap: anywhere; vertical-align: top; font-size: var(--type-caption); }
.scenario-findings-table .selected { background: var(--accent-soft); }
.scenario-findings-table tr.selected > th { box-shadow: inset 3px 0 var(--accent); }
.scenario-finding-select {
  display: inline-flex;
  align-items: center;
  min-height: 28px;
  padding: 0;
  border: 0;
  background: none;
  text-align: left;
  color: var(--ink);
  font: inherit;
  font-weight: 650;
  cursor: pointer;
  overflow-wrap: anywhere;
  transition: color 150ms var(--ease-apple);
}
.scenario-finding-select:hover { color: var(--accent); }
.scenario-finding-detail {
  position: sticky;
  top: var(--sticky-offset, 76px);
  max-height: calc(100dvh - var(--sticky-offset, 76px) - 24px);
  overflow-y: auto;
  padding: 18px 20px;
  background:
    linear-gradient(90deg, var(--accent), color-mix(in srgb, var(--accent) 26%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    var(--surface-solid);
  border: 1px solid var(--card-border);
  border-radius: 14px;
  box-shadow: var(--card-specular), var(--card-shadow);
  min-width: 0;
  font-size: var(--type-caption);
  line-height: 1.75;
}
.scenario-finding-detail h3 { font-size: 14px; margin: 0 0 10px; overflow-wrap: anywhere; }
.scenario-finding-detail dl { display: grid; margin: 12px 0; }
.scenario-finding-detail dl > div { display: grid; grid-template-columns: 64px minmax(0, 1fr); gap: 10px; padding: 10px 0; border-bottom: 1px solid var(--line); }
.scenario-finding-detail dt { color: var(--secondary); }
.scenario-finding-detail dd { margin: 0; overflow-wrap: anywhere; }
.scenario-finding-gaps { color: var(--state-warn); line-height: 1.75; }
.scenario-finding-gaps h4 { font-size: var(--type-caption); margin: 12px 0 6px; }
.scenario-finding-gaps ul { padding-left: 18px; margin: 6px 0; }
.scenario-finding-evidence { margin-top: 14px; }
.scenario-finding-evidence summary { color: var(--accent); cursor: pointer; min-height: 32px; transition: color 150ms var(--ease-apple); }
.scenario-finding-evidence summary:hover { color: var(--primary); }
.scenario-finding-evidence ul { list-style: none; padding: 0; margin: 10px 0; display: grid; gap: 12px; }
.scenario-finding-evidence li { display: grid; gap: 4px; overflow-wrap: anywhere; }
.scenario-finding-evidence li span, .scenario-finding-evidence time { color: var(--secondary); }
.scenario-finding-next { display: grid; gap: 10px; margin-top: 16px; }
.scenario-finding-next .button { white-space: normal; }
.scenario-finding-next p { font-size: var(--type-caption); color: var(--secondary); line-height: 1.75; margin: 0; }
.scenario-check-section-title { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 10px; margin-bottom: 16px; }
.scenario-check-section-title h3 { font-size: 15px; margin: 0; }
.scenario-check-section-title > span, .scenario-check-section-title > p { font-size: var(--type-caption); color: var(--secondary); line-height: 1.75; margin: 0; }
.scenario-check-evidence > article { padding: 18px 0; border-top: 1px solid var(--line); font-size: var(--type-caption); line-height: 1.75; min-width: 0; }
.scenario-check-evidence > article > div:first-child { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 10px; }
.scenario-check-evidence dl { display: grid; margin: 12px 0; }
.scenario-check-evidence dl > div { display: grid; grid-template-columns: 78px minmax(0, 1fr); gap: 12px; padding: 8px 0; }
.scenario-check-evidence dt { color: var(--secondary); }
.scenario-check-evidence dd { margin: 0; overflow-wrap: anywhere; }
.scenario-check-evidence summary { cursor: pointer; color: var(--accent); min-height: 32px; }
.scenario-check-evidence pre,
.scenario-check-remediation pre {
  max-height: 340px;
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  font-size: var(--type-caption);
  padding: 12px 14px;
  background: var(--surface-subtle);
  border: 1px solid var(--line);
  border-radius: 12px;
}
.scenario-check-history table { min-width: 720px; font-size: var(--type-caption); table-layout: fixed; }
.scenario-check-history :is(th, td) { overflow-wrap: anywhere; vertical-align: top; }
.scenario-check-history thead th:nth-child(1) { width: 24%; }
.scenario-check-history thead th:nth-child(2) { width: 24%; }
.scenario-check-history thead th:nth-child(3) { width: 20%; }
.scenario-check-history thead th:nth-child(4) { width: 19%; }
.scenario-check-history thead th:nth-child(5) { width: 13%; }
.workbench-history-filter { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; margin-inline-start: auto; color: var(--secondary); font-size: var(--type-meta); }
.workbench-findings-heading, .workbench-empty h2, .is-workbench .scenario-check-section-title :is(h2, h3) { margin: 0; font-size: var(--type-section-title); }
.workbench-empty { padding: 16px 0 20px; }
.workbench-empty p { margin: 6px 0 0; color: var(--secondary); font-size: var(--type-meta); max-width: 65ch; }
.scenario-check-help > summary { cursor: pointer; color: var(--secondary); font-size: var(--type-caption); min-height: 32px; line-height: 1.75; }
.scenario-check-help .scenario-check-message { margin: 8px 0; }
.scenario-check-remediation {
  padding: 18px 20px;
  border: 1px solid var(--card-border);
  border-radius: 14px;
  background:
    linear-gradient(90deg, var(--accent), color-mix(in srgb, var(--accent) 28%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    var(--surface-solid);
  box-shadow: var(--card-specular), var(--card-shadow);
  font-size: var(--type-caption);
  max-width: 780px;
}
.scenario-check-remediation h3 { font-size: 14px; margin: 0 0 8px; }
.scenario-check-remediation form { display: grid; gap: 14px; margin-top: 16px; }
.scenario-check-remediation label { display: grid; gap: 6px; color: var(--secondary); font-weight: 600; }
.scenario-check-remediation input { max-width: 200px; }
.scenario-check-remediation .field-hint { font-size: var(--type-caption); line-height: 1.75; max-width: 65ch; }
.scenario-remediation-target { display: flex; flex-wrap: wrap; gap: 14px 24px; margin: 16px 0; }
.scenario-remediation-target > div { display: grid; gap: 5px; }
.scenario-remediation-target dt { color: var(--secondary); }
.scenario-remediation-target dd { margin: 0; overflow-wrap: anywhere; }
.scenario-checks button.table-link { border: 0; background: none; color: var(--accent); padding: 0; font: inherit; font-size: var(--type-caption); cursor: pointer; text-align: left; }
.scenario-checks .table-secondary { font-size: var(--type-caption); }

@media (max-width: 1399px) {
  .scenario-findings-layout { grid-template-columns: minmax(0, 1fr) 290px; }
  .scenario-check-runbar { align-items: flex-start; }
  .scenario-check-runbar > .scenario-check-actions { justify-content: flex-end; }
}
@media (max-width: 1099px) {
  .scenario-findings-layout { grid-template-columns: minmax(0, 1fr); }
  .scenario-finding-detail { position: static; max-height: none; overflow: visible; }
  .scenario-finding-detail dl { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 0 16px; }
  .scenario-check-result-head { align-items: flex-start; }
}
@media (max-width: 767px) {
  .scenario-check-runbar, .scenario-check-result-head { flex-direction: column; }
  .scenario-check-runbar > .scenario-check-actions { justify-content: flex-start; }
  .scenario-check-counts { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .scenario-check-counts > div:last-child:nth-child(4) { grid-column: 1 / -1; }
  .scenario-finding-detail dl { grid-template-columns: minmax(0, 1fr); }
}
@media (max-width: 640px) {
  .workbench-toolbar { padding: 12px 14px; }
  .workbench-tools { flex-basis: 100%; border-top: 1px solid var(--line); padding-top: 6px; }
  .workbench-body { padding: 14px; }
  .is-workbench .scenario-check-result-head { flex-flow: row wrap; align-items: flex-start; }
  .is-workbench .scenario-check-result-head > div:first-child { flex: 1 1 210px; }
  .is-workbench .scenario-check-result-head > .scenario-check-actions { flex: none; }
  .is-workbench .scenario-check-result-head > .scenario-check-actions .button { min-height: 44px; }
}
@media (prefers-reduced-motion: reduce) {
  .scenario-check-counts > div:hover { transform: none; }
}
</style>
