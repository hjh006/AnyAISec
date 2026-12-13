<script setup lang="ts">
import { computed } from 'vue'
import { formatDate } from './api'
import Icon from './Icon.vue'
import { useScenarioContext } from './scenario-context'
import { scenarioCheckOutcomeLabels, scenarioCheckRetestLabels, type ScenarioCheckFinding, type ScenarioCheckRun } from './scenario-checks'
import { controlResultLabel, controlStatusLabels } from './security-operations'

const props = defineProps<{ slug: string; view: 'response' | 'retest'; run: ScenarioCheckRun; editor: boolean; canRun: boolean; busy: boolean }>()
const emit = defineEmits<{ finding: [id: string]; remediate: [finding: ScenarioCheckFinding]; rerun: [] }>()
const { href } = useScenarioContext(props.slug)
const actions = computed(() => props.run.actions ?? [])
const findings = computed(() => props.run.findings ?? [])
const candidates = computed(() => findings.value.filter(finding =>
  finding.outcome !== 'compliant' && !actions.value.some(action => action.findingId === finding.id)
))
const checks = computed(() => [...new Map(findings.value.flatMap(finding =>
  finding.checkId ? [[finding.checkId, finding.title] as const] : []
)).entries()])
</script>

<template>
  <section v-if="view === 'response'" class="incident-stage" aria-labelledby="incident-response-title">
    <div class="incident-stage-heading">
      <div><h2 id="incident-response-title">整改与执行回执</h2><p>核对处置申请的审批、实际执行及回滚记录。</p></div>
      <a class="table-link" :href="href('operations?tab=controls')">打开处置记录<Icon name="external"/></a>
    </div>
    <div v-if="actions.length" class="table-scroll" role="region" aria-label="本次检查关联处置" tabindex="0">
      <table class="data-table incident-receipts">
        <thead><tr><th scope="col">关联发现</th><th scope="col">处置记录</th><th scope="col">当前状态</th><th scope="col">来源回执</th></tr></thead>
        <tbody>
          <tr v-for="action in actions" :key="action.actionId">
            <th scope="row">{{ findings.find(finding => finding.id === action.findingId)?.title || action.findingId }}</th>
            <td><a class="table-link" :href="href('operations/' + action.actionId)">#{{ action.actionId }} · v{{ action.revision }}</a></td>
            <td><span class="badge" :class="['applied','approved','verified','completed'].includes(action.status) ? 'status-verified' : ['rejected','failed','revoked'].includes(action.status) ? 'status-danger' : ['pending','submitted','in_review'].includes(action.status) ? 'status-in_review' : 'status-draft'">{{ controlStatusLabels[action.status] || action.status }}</span></td>
            <td>{{ action.result ? controlResultLabel(action.result.code) : '尚未收到回执' }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-else class="incident-stage-note">本次检查暂无关联处置记录。</p>

    <div v-if="candidates.length" class="incident-stage-list">
      <h3>整改线索</h3>
      <ul>
        <li v-for="finding in candidates" :key="finding.id">
          <div>
            <button class="table-link" type="button" @click="emit('finding', finding.id)">{{ finding.title }}</button>
            <span class="badge" :class="finding.outcome === 'non_compliant' ? 'status-critical' : 'status-draft'">{{ scenarioCheckOutcomeLabels[finding.outcome] || finding.outcome }}</span>
            <p>{{ finding.remediation.advice || finding.remediation.reason }}</p>
          </div>
          <a v-if="finding.actionId" class="table-link" :href="href('operations/' + finding.actionId)">查看处置 #{{ finding.actionId }}</a>
          <button v-else-if="editor && finding.remediation.executable" class="button button-secondary" type="button" :disabled="busy" @click="emit('remediate', finding)">申请受控整改</button>
        </li>
      </ul>
    </div>
  </section>

  <section v-else class="incident-stage" aria-labelledby="incident-retest-title">
    <div class="incident-stage-heading">
      <div><h2 id="incident-retest-title">复测证据对照</h2><p>按原检查范围复查。取得同来源、同目标的新观察后，核对独立复核记录。</p></div>
      <button v-if="editor" class="button button-secondary" type="button" :disabled="!canRun" @click="emit('rerun')">按本次范围复查</button>
    </div>
    <dl class="incident-retest-comparison">
      <div class="glass-spotlight"><dt>前次检查</dt><dd>{{ run.previousRunId ? '#' + run.previousRunId : '尚未关联前次检查' }}</dd></div>
      <div class="glass-spotlight"><dt>当前检查</dt><dd>#{{ run.id }}<span>{{ formatDate(run.createdAt) }}</span></dd></div>
      <div class="glass-spotlight">
        <dt>来源复测</dt>
        <dd :class="{ 'has-new-observation': run.retestState === 'new_source_observation' }">{{ scenarioCheckRetestLabels[run.retestState] || run.retestState || '尚未取得复测证据' }}</dd>
      </div>
    </dl>
    <div class="incident-stage-list">
      <h3>独立复核</h3>
      <ul v-if="checks.length">
        <li v-for="[id, title] in checks" :key="id"><span>{{ title }}</span><a class="table-link" :href="href('checks/' + id)">查看检查 #{{ id }}<Icon name="chevron"/></a></li>
      </ul>
      <p v-else class="incident-stage-note">本次运行尚无关联检查记录。</p>
      <a v-if="!checks.length" class="table-link" :href="href('checks')">打开检查与复核<Icon name="external"/></a>
    </div>
  </section>
</template>

<style scoped>
.incident-stage { display: grid; gap: 16px; min-width: 0; }
.incident-stage-heading { display: flex; align-items: center; justify-content: space-between; gap: 10px 20px; flex-wrap: wrap; }
.incident-stage-heading h2 { font-size: var(--type-section-title); margin: 0 0 4px; }
.incident-stage p { margin: 0; color: var(--secondary); font-size: var(--type-meta); line-height: 1.65; }
.incident-stage .button { min-height: var(--control-height, 38px); }
.incident-stage .table-link { display: inline-flex; align-items: center; gap: 4px; min-height: 36px; overflow-wrap: anywhere; }
.incident-receipts { min-width: 520px; table-layout: fixed; }
.incident-receipts thead th:nth-child(1) { width: 36%; }
.incident-receipts thead th:nth-child(2) { width: 18%; }
.incident-receipts thead th:nth-child(3) { width: 18%; }
.incident-receipts thead th:nth-child(4) { width: 28%; }
.incident-receipts :is(th, td) { text-align: start; font-size: var(--type-meta); }
.incident-stage-list { border-top: 1px solid var(--line); padding-top: 14px; }
.incident-stage-list h3 { margin: 0 0 6px; font-size: var(--type-card-title); }
.incident-stage-list ul { margin: 0; padding: 0; list-style: none; }
.incident-stage-list li { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 6px 16px; padding: 8px 0; }
.incident-stage-list li + li { border-top: 1px solid var(--line); }
.incident-stage-list li > div { flex: 1 1 260px; min-width: 0; }
.incident-stage-list li .badge { margin-inline-start: 8px; }
.incident-retest-comparison { display: grid; grid-template-columns: 1fr 1fr 1.5fr; gap: 12px; margin: 0; }
.incident-retest-comparison > div {
  min-width: 0;
  padding: 15px 17px;
  border: 1px solid var(--card-border);
  border-radius: 14px;
  box-shadow: var(--card-specular);
  background:
    linear-gradient(90deg, var(--accent), transparent) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    var(--surface-solid);
  transition: transform 180ms var(--ease-apple), border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}
.incident-retest-comparison > div:nth-child(2) {
  background:
    linear-gradient(90deg, var(--violet), transparent) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    var(--surface-solid);
}
.incident-retest-comparison > div:nth-child(3) {
  background:
    linear-gradient(90deg, var(--teal), transparent) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    var(--surface-solid);
}
.incident-retest-comparison > div:hover { transform: translateY(-1px); border-color: var(--spot-border); box-shadow: var(--card-specular), var(--card-shadow); }
.incident-retest-comparison dt, .incident-retest-comparison dd span { color: var(--secondary); font-size: var(--type-meta); }
.incident-retest-comparison dd { display: grid; gap: 4px; margin: 6px 0 0; font-weight: 680; overflow-wrap: anywhere; font-variant-numeric: tabular-nums; }
.incident-retest-comparison dd.has-new-observation { color: var(--teal); }
.incident-retest-comparison dd span { font-weight: 400; }
@media (max-width: 580px) {
  .incident-retest-comparison { grid-template-columns: 1fr 1fr; }
  .incident-retest-comparison > div:last-child { grid-column: 1 / -1; }
}
</style>
