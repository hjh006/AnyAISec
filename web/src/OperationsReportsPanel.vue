<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ApiError, describeError, downloadFile, formatDate, request, workspacePath, type Workspace } from './api'
import RuntimeEvidenceScope from './RuntimeEvidenceScope.vue'
import type { RuntimeEvidenceScope as Scope } from './runtime-evidence-scope'
import type { OperationsReport, OperationsReportSchedule } from './operations-reports'
import { scenarioCheckOutcomeLabels } from './scenario-checks'
import { readScenarioContext, scenarioContextHref } from './scenario-context'
import { runtimeRuleLabels } from './runtime-findings'
const props=defineProps<{workspace:Workspace}>();const emit=defineEmits<{sessionExpired:[]}>();const base=workspacePath(props.workspace.slug),editor=computed(()=>['owner','operator'].includes(props.workspace.role)),owner=computed(()=>props.workspace.role==='owner')
const context=readScenarioContext(props.workspace.slug)
const scope=ref<Scope>(),valid=ref(false),title=ref(''),reports=ref<OperationsReport[]>([]),schedules=ref<OperationsReportSchedule[]>([]),selected=ref<OperationsReport>(),error=ref(''),notice=ref(''),busy=ref(false),exporting=ref(false),view=ref('analysis'),period=ref<'daily'|'weekly'|'monthly'>('weekly'),scheduleTitle=ref(''),editingSchedule=ref<OperationsReportSchedule>();const active=new AbortController();let detailSequence=0
const periodLabels={daily:'每日',weekly:'每周',monthly:'每月'}
function failed(e:unknown){if(active.signal.aborted)return;if(e instanceof ApiError&&e.status===401)emit('sessionExpired');else error.value=e instanceof Error&&!(e instanceof ApiError)&&!(e instanceof TypeError)?e.message:describeError(e)}
function scopeChanged(value:Scope|undefined,isValid:boolean){scope.value=value;valid.value=isValid}
const listLoading = ref(true), listLoaded = ref(false), listError = ref('')
let listSequence = 0
async function load() {
  const generation = ++listSequence
  listLoading.value = true
  listError.value = ''
  try {
    const [reportList, scheduleList] = await Promise.all([
      request<{items: OperationsReport[]}>(base+'/operations-reports', {signal:active.signal}),
      request<{items: OperationsReportSchedule[]}>(base+'/operations-report-schedules', {signal:active.signal}),
    ])
    if (active.signal.aborted || generation !== listSequence) return
    if (!Array.isArray(reportList?.items) || !Array.isArray(scheduleList?.items)) {
      listError.value = '报告或周期任务响应缺少有效记录。'
      return
    }
    reports.value = reportList.items
    schedules.value = scheduleList.items
    listLoaded.value = true
  } catch (cause) {
    if (active.signal.aborted || generation !== listSequence) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    else listError.value = describeError(cause)
  } finally {
    if (generation === listSequence) listLoading.value = false
  }
}
async function choose(id:number){const seq=++detailSequence;error.value='';try{const r=await request<OperationsReport>(base+'/operations-reports/'+id,{signal:active.signal});if(seq===detailSequence){selected.value=r;view.value='analysis'}}catch(e){if(seq===detailSequence)failed(e)}}
async function create(){if(!scope.value||!valid.value||!editor.value||busy.value)return;busy.value=true;error.value='';try{const r=await request<OperationsReport>(base+'/operations-reports',{method:'POST',body:JSON.stringify({title:title.value,scope:scope.value}),signal:active.signal});detailSequence++;selected.value=r;view.value='analysis';await load();notice.value='指定范围的运营调查报告已冻结，原始观察、缺口与摘要一并保留。'}catch(e){failed(e)}finally{busy.value=false}}
async function saveSchedule(){if(!scope.value||!valid.value||!owner.value||busy.value)return;busy.value=true;error.value='';try{const {from:_from,to:_to,...dimensions}=scope.value;await request(base+'/operations-report-schedules'+(editingSchedule.value?'/'+editingSchedule.value.id:''),{method:editingSchedule.value?'PUT':'POST',body:JSON.stringify({title:scheduleTitle.value,period:period.value,timezone:'Asia/Shanghai',scope:dimensions,enabled:true,revision:editingSchedule.value?.revision||0}),signal:active.signal});editingSchedule.value=undefined;await load();notice.value='周期报告任务已保存。按上海时区自然日、周或月的窗口生成，实际内容仍受来源与保留范围限制。'}catch(e){failed(e)}finally{busy.value=false}}
async function toggle(schedule:OperationsReportSchedule){if(!owner.value||busy.value)return;busy.value=true;error.value='';try{await request(base+'/operations-report-schedules/'+schedule.id,{method:'PUT',body:JSON.stringify({title:schedule.title,period:schedule.period,timezone:schedule.timezone,scope:schedule.scope,enabled:!schedule.enabled,revision:schedule.revision}),signal:active.signal});await load()}catch(e){failed(e)}finally{busy.value=false}}
async function runSchedule(schedule:OperationsReportSchedule){if(!owner.value||busy.value)return;busy.value=true;error.value='';try{const r=await request<OperationsReport>(base+'/operations-report-schedules/'+schedule.id+'/run',{method:'POST',body:JSON.stringify({revision:schedule.revision}),signal:active.signal});detailSequence++;selected.value=r;view.value='analysis';await load();notice.value='已生成上一完整自然周期的报告，保留窗口不足的部分仍列为证据缺口。'}catch(e){failed(e)}finally{busy.value=false}}
async function exportReport(format:'html'|'json'|'csv'){if(!selected.value||exporting.value)return;exporting.value=true;error.value='';try{await downloadFile(base+'/operations-reports/'+selected.value.id+'/export?format='+format,'operations-report-'+selected.value.id+'.'+format,active.signal)}catch(e){failed(e)}finally{exporting.value=false}}
function outcomeBadgeClass(outcome: string) {
  if (outcome === 'pass' || outcome === 'observed_compliant' || outcome === 'met') return 'status-verified'
  if (outcome === 'fail' || outcome === 'non_compliant' || outcome === 'violation') return 'status-danger'
  if (outcome === 'partial' || outcome === 'needs_work' || outcome === 'gap' || outcome === 'unverified') return 'status-needs_work'
  return 'status-in_review'
}
onMounted(load);onBeforeUnmount(()=>active.abort())
</script>
<template><section class="operations-reports"><div><h2>指定对象与周期运营报告</h2><p>按真实服务、接口、来源内用户引用、IP 和时间窗口冻结调查报告。明确已记录观察、技术发现、证据、处置及覆盖缺口，不把无告警当作整体合规通过。</p></div><p v-if="context.assetId||context.activityId">导航范围保留资产 {{context.assetId||'未选'}} / 活动 {{context.activityId||'未选'}}。本报告按下方明确选择的运行时来源与时间生成；已冻结列表另按每份报告范围核对。</p><p v-if="error" class="message message-error" role="alert">{{error}}</p><p v-if="notice" class="message message-success" role="status">{{notice}}</p><RuntimeEvidenceScope :workspace="workspace" required @change="scopeChanged" @session-expired="emit('sessionExpired')"/>
<form class="panel operations-report-form" @submit.prevent="create"><label>本次报告名称<input v-model="title" maxlength="120" required autocomplete="off" placeholder="例如：订单服务本周用户访问调查"></label><button class="button button-primary" :disabled="!editor||!scope||!valid||busy">{{busy?'正在生成…':'生成指定范围报告'}}</button></form>
<details class="panel operations-report-form operations-schedule-disclosure"><summary>周期任务配置与记录<template v-if="listLoaded"> · {{ schedules.length.toLocaleString('zh-CN') }} 项</template></summary><form v-if="owner" @submit.prevent="saveSchedule"><label>周期任务名称<input v-model="scheduleTitle" maxlength="120" required autocomplete="off" placeholder="例如：每周订单接口巡检"></label><label>报告周期<select v-model="period"><option v-for="(label,key) in periodLabels" :key="key" :value="key">{{label}}（Asia/Shanghai）</option></select></label><p>继承上方的来源、服务、接口、用户引用与IP；开始和结束时间由每次日历周期计算，当前手填日期不用于周期任务。只分析平台已收到的事实。</p><button class="button button-secondary" :disabled="!scope||!valid||busy">保存周期报告任务</button></form><div v-if="schedules.length" class="table-wrap table-scroll" role="region" tabindex="0" aria-label="周期任务配置与记录"><table class="data-table operations-schedules-table"><thead><tr><th scope="col">任务 / 范围</th><th scope="col" class="table-date">周期 / 计划</th><th scope="col">状态 / 修订</th><th scope="col" class="table-actions">操作</th></tr></thead><tbody><tr v-for="schedule in schedules" :key="schedule.id"><th scope="row">{{schedule.title}}<small class="mono">{{schedule.scope.service}} · 来源 #{{schedule.scope.sourceId}}<template v-if="schedule.scope.subjectRef"> · {{schedule.scope.subjectRef}}</template><template v-if="schedule.scope.clientIp"> · {{schedule.scope.clientIp}}</template></small></th><td class="table-date">{{periodLabels[schedule.period]}} · {{schedule.timezone}}<small>下次 {{formatDate(schedule.nextRunAt)}}</small></td><td><span class="badge" :class="schedule.enabled ? 'status-verified' : 'status-draft'">{{schedule.enabled?'已启用':'已暂停'}}</span><small class="mono">v{{schedule.revision}}</small></td><td class="table-actions"><div class="actions"><button v-if="owner" class="button button-secondary" :disabled="busy" @click="toggle(schedule)">{{schedule.enabled?'暂停':'启用'}}</button><button v-if="owner" class="button button-secondary" :disabled="busy||!schedule.enabled" @click="runSchedule(schedule)">生成上一完整周期</button><button v-if="schedule.lastReportId" class="button button-secondary" @click="choose(schedule.lastReportId)">最近报告</button></div></td></tr></tbody></table></div><p v-else>尚无周期报告任务。</p></details>
<section class="panel" :aria-busy="listLoading"><div class="panel-heading"><div><h3>已冻结运营报告</h3><p>工作区最近记录，范围以每份报告保存的来源与窗口为准。</p></div><button type="button" class="button button-secondary" :disabled="busy || listLoading" @click="load">刷新报告和周期任务</button></div><p v-if="listLoading" class="message" role="status">正在读取报告和周期任务…</p><p v-if="listError" class="message message-error" role="alert">{{ listError }}{{ listLoaded ? ' 已保留上次成功读取的记录。' : '' }}</p><p v-if="listLoaded && !listLoading && !listError && !reports.length" class="message">尚无运营调查报告。选择实际范围后生成。</p><div v-if="reports.length" class="table-wrap table-scroll" role="region" tabindex="0" aria-label="已冻结运营报告"><table class="data-table operations-reports-table"><thead><tr><th scope="col">报告</th><th scope="col">实际范围</th><th scope="col" class="table-date">生成</th><th scope="col" class="table-actions">操作</th></tr></thead><tbody><tr v-for="report in reports" :key="report.id" :class="{ 'is-selected': selected?.id === report.id }"><th scope="row">{{report.title}}<small class="mono">#{{report.id}}</small></th><td>{{report.scope.service}} · 来源 <span class="mono">#{{report.scope.sourceId}}</span><small class="table-date">{{formatDate(report.scope.from)}} 至 {{formatDate(report.scope.to)}}</small><small class="mono">{{[report.scope.subjectRef,report.scope.clientIp,report.scope.method,report.scope.route].filter(Boolean).join(' · ')}}</small></td><td class="table-date">{{report.actor}}<small>{{formatDate(report.createdAt)}}</small></td><td class="table-actions"><button class="button button-secondary" :aria-pressed="selected?.id === report.id" @click="choose(report.id)">查看冻结报告</button></td></tr></tbody></table></div></section>
<section v-if="selected" class="panel"><div class="panel-heading"><div><h3>{{selected.title}} · <span class="mono">#{{selected.id}}</span></h3><p>{{selected.scope.service}} · 来源 <span class="mono">#{{selected.scope.sourceId}}</span> · {{formatDate(selected.scope.from)}} 至 {{formatDate(selected.scope.to)}}</p></div><div class="actions"><button v-for="format in (['html','json','csv'] as const)" :key="format" class="button button-secondary" :disabled="exporting" @click="exportReport(format)">导出 {{format.toUpperCase()}}</button></div></div><div class="operations-report-body"><dl class="report-counts"><div class="glass-spotlight"><dt>窗口内已记录观察</dt><dd>{{selected.window.total.toLocaleString('zh-CN')}}</dd></div><div class="glass-spotlight"><dt>本报告纳入观察</dt><dd>{{selected.window.items.length.toLocaleString('zh-CN')}}</dd></div><div class="glass-spotlight"><dt>技术判定</dt><dd>{{(selected.analysis?.length||0).toLocaleString('zh-CN')}}</dd></div><div class="glass-spotlight"><dt>关联处置</dt><dd>{{selected.actions.length.toLocaleString('zh-CN')}}</dd></div></dl><p>来源日志保留 {{selected.window.retentionDays.toLocaleString('zh-CN')}} 天，每来源最多 {{selected.window.retentionLimitPerSource.toLocaleString('zh-CN')}} 条；单份报告最多 {{selected.window.limit.toLocaleString('zh-CN')}} 条。{{selected.window.truncated?'本次已截断，超出部分未纳入分析。':'本次未达到报告条数上限。'}}保留窗口外及从未接入的行为未知。</p><ul v-if="selected.missingConditions.length"><li v-for="missing in selected.missingConditions" :key="missing">{{missing}}</li></ul><details v-if="selected.coverage.length||selected.window.warnings.length"><summary>来源覆盖与警告</summary><ul><li v-for="warning in [...selected.coverage,...selected.window.warnings]" :key="warning">{{warning}}</li></ul></details><nav class="report-tabs" aria-label="运营报告内容"><button v-for="item in [{id:'analysis',label:'技术分析'},{id:'observations',label:'实际观察'},{id:'evidence',label:'证据与处置'}]" :key="item.id" class="button" :aria-pressed="view===item.id" @click="view=item.id">{{item.label}}</button></nav>
<template v-if="view==='analysis'"><article v-for="finding in selected.analysis||[]" :key="finding.id" class="report-analysis"><div class="report-analysis-head"><h4>{{finding.title}}</h4><span class="badge" :class="outcomeBadgeClass(finding.outcome)">{{scenarioCheckOutcomeLabels[finding.outcome]||finding.outcome}}</span></div><p>{{finding.observed}}</p><p>预期：{{finding.expected}}</p><p>依据：{{finding.basis.title}} · {{finding.basis.clause}} · {{finding.basis.version}} · {{finding.ruleVersion}}</p><p>整改建议：{{finding.remediation.advice}}</p><ul v-if="finding.missingConditions.length"><li v-for="missing in finding.missingConditions" :key="missing">{{missing}}</li></ul></article><p v-if="!selected.analysis?.length">这份冻结报告没有技术判定，实际观察和证据仍可核对。</p><h4>已登记风险与检查</h4><ul><li v-for="finding in selected.findings" :key="finding.id"><a :href="scenarioContextHref(workspace.slug,'checks/'+finding.checkId)">{{runtimeRuleLabels[finding.rule]||finding.rule}} · {{finding.method}} {{finding.route}} · 检查 #{{finding.checkId}}</a></li></ul></template>
<div v-else-if="view==='observations'" class="table-wrap table-scroll" role="region" tabindex="0" aria-label="报告实际观察"><table class="data-table operations-observations-table"><thead><tr><th scope="col" class="table-date">时间 / 来源</th><th scope="col">方法 / 路由</th><th scope="col">主体 / IP</th><th scope="col">已观察字段统计</th><th scope="col">覆盖</th></tr></thead><tbody><tr v-for="entry in selected.window.items" :key="entry.id"><th scope="row" class="table-date">{{formatDate(entry.observation.observedAt)}}<small>{{entry.source}} · {{entry.service}}</small></th><td><code>{{entry.observation.method}}</code> <span class="mono">{{entry.observation.route}}</span><small class="mono">HTTP {{entry.observation.status}}</small></td><td><span :class="{ mono: Boolean(entry.observation.subjectRef) }">{{entry.observation.subjectRef||'未记录主体'}}</span><small :class="{ mono: Boolean(entry.observation.clientIp) }">{{entry.observation.clientIp||'未记录IP'}}</small></td><td><span v-for="(field,index) in entry.observation.dataFields||[]" :key="index" class="report-field">{{field.location}} / {{field.name}} · {{field.category}} · {{field.count}}/{{field.observed}}</span></td><td><span class="badge" :class="entry.sourceCurrent ? 'status-verified' : 'status-needs_work'">{{entry.sourceCurrent?'当前来源授权':'来源已变化，历史观察'}}</span><small>{{entry.observation.captureWarnings?.join('；')}}</small><details v-if="entry.observation.context"><summary>结构化上下文</summary><pre data-copy-enhanced="true">{{JSON.stringify(entry.observation.context,null,2)}}</pre></details></td></tr></tbody></table></div>
<template v-else><article v-for="evidence in selected.evidence" :key="evidence.id" class="report-analysis"><h4>{{evidence.source}} · {{evidence.record}}</h4><p>{{evidence.scope}} · {{evidence.observedAt?formatDate(evidence.observedAt):'时间未记录'}}</p><small class="mono">证据摘要 {{evidence.digest}}</small><details><summary>冻结证据快照</summary><pre data-copy-enhanced="true">{{JSON.stringify(evidence.snapshot,null,2)}}</pre></details></article><ul><li v-for="action in selected.actions" :key="action.id"><a :href="scenarioContextHref(workspace.slug,'operations/'+action.id)">处置申请 #{{action.id}}</a> <span class="badge status-in_review">{{action.status}}</span></li></ul></template><small class="report-digest">冻结报告摘要 {{selected.snapshotDigest}}</small><p>本报告用于技术调查与交付辅助，不代表完成正式报送或第三方认证。</p></div></section></section></template>
<style scoped>
.operations-reports { display: grid; gap: 18px; min-width: 0; }
.operations-reports h2 { font-size: 18px; letter-spacing: -0.02em; }
.operations-reports h3 { font-size: var(--type-card-title); letter-spacing: -0.015em; }
.operations-reports h4 { font-size: var(--type-meta); }
.operations-reports p:not(.message):not(.empty-state), .operations-reports li { font-size: var(--type-caption); color: var(--secondary); line-height: 1.8; max-width: 68ch; }
.operations-report-form { display: grid; gap: 14px; padding: 18px 22px; }
.operations-schedule-disclosure[open] > summary { padding-bottom: 12px; margin-bottom: 4px; border-bottom: 1px solid var(--line); }
.operations-report-form form { display: grid; gap: 14px; padding-block: 14px; }
.operations-report-form label { display: grid; gap: 7px; font-size: var(--type-meta); font-weight: 600; }
.operations-report-form input, .operations-report-form select { min-width: 0; max-width: 100%; }
.operations-report-form > .button, .operations-report-form form > .button { justify-self: start; }
.operations-reports table { width: 100%; min-width: 760px; table-layout: fixed; }
.operations-schedules-table thead th:nth-child(1) { width: 32%; }
.operations-schedules-table thead th:nth-child(2) { width: 22%; }
.operations-schedules-table thead th:nth-child(3) { width: 14%; }
.operations-schedules-table thead th:nth-child(4) { width: 32%; }
.operations-reports-table thead th:nth-child(1) { width: 24%; }
.operations-reports-table thead th:nth-child(2) { width: 38%; }
.operations-reports-table thead th:nth-child(3) { width: 20%; }
.operations-reports-table thead th:nth-child(4) { width: 18%; }
.operations-observations-table thead th:nth-child(1) { width: 18%; }
.operations-observations-table thead th:nth-child(2) { width: 22%; }
.operations-observations-table thead th:nth-child(3) { width: 18%; }
.operations-observations-table thead th:nth-child(4) { width: 24%; }
.operations-observations-table thead th:nth-child(5) { width: 18%; }
.operations-reports .table-actions .actions { justify-content: flex-end; }
.operations-reports th, .operations-reports td { font-size: var(--type-caption); vertical-align: top; overflow-wrap: anywhere; }
.operations-reports .is-selected { background: color-mix(in srgb, var(--accent-soft) 72%, transparent); }
.operations-reports .is-selected > th { box-shadow: inset 3px 0 0 var(--accent); }
.operations-reports small { font-size: var(--type-caption); font-weight: 400; color: var(--secondary); display: block; margin-top: 5px; overflow-wrap: anywhere; }
.operations-reports summary { font-size: var(--type-caption); color: var(--accent); cursor: pointer; min-height: 28px; font-weight: 600; transition: color 160ms var(--ease-apple); }
.operations-reports summary:hover { color: var(--ink); }
.operations-reports pre { white-space: pre-wrap; overflow-wrap: anywhere; max-height: 360px; overflow: auto; font-size: var(--type-caption); }
.operations-reports a { color: var(--accent); }
.operations-report-body { padding: 20px 22px; display: grid; gap: 14px; }
.report-counts { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 14px; margin: 0; }
.report-counts > div {
  padding: 15px 17px;
  border: 1px solid var(--card-border);
  border-radius: 14px;
  box-shadow: var(--card-specular);
  background:
    linear-gradient(90deg, var(--accent), transparent) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    var(--surface-solid);
  transition: transform 180ms var(--ease-apple), border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}
.report-counts > div:nth-child(2) {
  background:
    linear-gradient(90deg, var(--teal), transparent) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    var(--surface-solid);
}
.report-counts > div:nth-child(3) {
  background:
    linear-gradient(90deg, var(--violet), transparent) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    var(--surface-solid);
}
.report-counts > div:nth-child(4) {
  background:
    linear-gradient(90deg, var(--warning), transparent) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    var(--surface-solid);
}
.report-counts > div:hover { transform: translateY(-1px); border-color: var(--spot-border); box-shadow: var(--card-specular), var(--card-shadow-hover); }
.report-counts dt { font-size: var(--type-caption); color: var(--secondary); font-weight: 560; }
.report-counts dd { font-size: var(--type-metric); margin: 6px 0 0; font-weight: 700; letter-spacing: -0.025em; font-variant-numeric: tabular-nums; color: var(--ink); }
.report-analysis {
  padding: 16px 18px;
  border: 1px solid var(--card-border);
  border-radius: 12px;
  background: color-mix(in srgb, var(--surface-subtle) 68%, var(--surface-solid));
  box-shadow: var(--card-specular);
  display: grid;
  gap: 6px;
  transition: border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}
.report-analysis:hover {
  border-color: var(--spot-border);
  box-shadow: var(--card-specular), var(--card-shadow);
}
.report-analysis-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.report-field {
  display: inline-flex;
  margin: 0 6px 6px 0;
  padding: 2px 9px;
  border-radius: 999px;
  background: var(--surface-subtle);
  border: 1px solid var(--line);
  font-size: 12px;
  font-family: var(--mono);
}
.report-tabs, .actions { display: flex; flex-wrap: wrap; gap: 8px; }
.report-tabs {
  margin-block: 8px;
  padding: 4px;
  border-radius: 999px;
  background: color-mix(in srgb, var(--surface-subtle) 85%, transparent);
  border: 1px solid var(--line);
  width: fit-content;
}
.report-tabs .button { border-radius: 999px; border-color: transparent; background: transparent; min-height: 32px; }
.report-tabs [aria-pressed=true] {
  color: var(--accent);
  background: var(--surface-solid);
  border-color: var(--spot-border);
  box-shadow: var(--card-shadow);
}
.report-digest { margin-top: 8px; font-family: var(--mono); }
@media (max-width: 800px) { .report-counts { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
</style>
