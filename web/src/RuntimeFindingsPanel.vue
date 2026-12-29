<script setup lang="ts">
import ReferWork from './ReferWork.vue'
import { computed, ref } from 'vue'
import { formatDate, type Workspace } from './api'
import { runtimeRuleLabels, runtimeRiskSeverityLabels, type RuntimeFinding, type RuntimeRisk } from './runtime-findings'
import { checkStatusLabels } from './workflow'
import Icon from './Icon.vue'
import ResultReference from './ResultReference.vue'
import RuntimeRiskEditor from './RuntimeRiskEditor.vue'
import RuntimeDetectionFacts from './RuntimeDetectionFacts.vue'

const props = defineProps<{ findings: RuntimeFinding[]; home: string; loading: boolean; error: string; workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const localRisk = ref<Record<number, RuntimeRisk>>({})
const selectedId = ref<number | null>(null)
const selectedFinding = computed(() => filtered.value.find(finding => finding.id === selectedId.value) ?? filtered.value[0])
const severity = ref<RuntimeRisk['severity'] | 'pending' | ''>('')
const overdueOnly = ref(false)
const today = new Intl.DateTimeFormat('sv-SE').format(new Date())
function riskFor(finding: RuntimeFinding) {
  const saved = localRisk.value[finding.id]
  return saved && saved.revision > (finding.risk?.revision ?? 0) ? saved : finding.risk
}
function isOverdue(finding: RuntimeFinding) {
  const due = riskFor(finding)?.dueDate
  return Boolean(due && due < today && finding.checkStatus !== 'verified')
}
const rule = ref<RuntimeFinding['rule'] | ''>('')
const status = ref<RuntimeFinding['checkStatus'] | 'open' | ''>('')
const limit = ref(25)
const filtered = computed(() => props.findings.filter(finding =>
  (!rule.value || finding.rule === rule.value) &&
  (!status.value || (status.value === 'open' ? finding.checkStatus !== 'verified' : finding.checkStatus === status.value)) &&
  (!severity.value || (severity.value === 'pending' ? !riskFor(finding) : riskFor(finding)?.severity === severity.value)) &&
  (!overdueOnly.value || isOverdue(finding)),
))
</script>

<template>
  <section class="panel api-panel runtime-findings" aria-labelledby="runtime-findings-title" :aria-busy="loading">
    <div class="api-panel-heading">
      <div>
        <h2 id="runtime-findings-title">运行时发现与风险管理</h2>
        <p>根据契约差异、明确的源端信号和配置阈值登记 G03 检查，保留自动证据和独立复核。</p>
      </div>
      <span v-if="findings.length" class="api-secondary table-number">已登记 {{ findings.length.toLocaleString('zh-CN') }} 项</span>
    </div>
    <div v-if="findings.length" class="filter-bar runtime-findings-filters">
      <div class="field">
        <label for="runtime-finding-rule">触发规则</label>
        <select id="runtime-finding-rule" v-model="rule" @change="limit = 25">
          <option value="">全部规则</option>
          <option v-for="(label, value) in runtimeRuleLabels" :key="value" :value="value">{{ label }}</option>
        </select>
      </div>
      <div class="field">
        <label for="runtime-finding-status">检查状态</label>
        <select id="runtime-finding-status" v-model="status" @change="limit = 25">
          <option value="">全部状态</option>
          <option value="open">未闭环</option>
          <option v-for="(label, value) in checkStatusLabels" :key="value" :value="value">{{ label }}</option>
        </select>
      </div>
      <div class="field">
        <label for="runtime-risk-filter">风险等级</label>
        <select id="runtime-risk-filter" v-model="severity" @change="limit = 25">
          <option value="">全部等级</option>
          <option value="pending">待研判</option>
          <option v-for="(label, value) in runtimeRiskSeverityLabels" :key="value" :value="value">{{ label }}</option>
        </select>
      </div>
      <label class="filter-check"><input v-model="overdueOnly" type="checkbox" @change="limit = 25">仅逾期</label>
    </div>
    <details class="runtime-findings-help">
      <summary>触发规则与取证范围</summary>
      <p>平台先按服务别名匹配最新 OpenAPI 契约。契约缺少对应接口，或接口已标记弃用时，实际观测到 HTTP 2xx 才触发发现。自动证据记录路由模板、状态码、来源和契约扫描编号，用于核对发布范围与访问控制。</p>
      <p>敏感响应、凭据字段、明确匿名成功和疑似攻击模式按授权来源的脱敏投影检查；主体频次、错误比例和非工作时段按工作区策略窗口计算。字段提示、未知认证状态和没有流量不会被当作已证明泄露、匿名访问或复测通过。</p>
      <p>同一服务、方法、路由和规则的重复触发并入当前检查。独立复核通过后再出现新的触发记录时，平台新建检查并保留上轮链接。</p>
    </details>
    <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
    <p v-else-if="loading && !findings.length" class="empty-state" role="status">正在读取运行时发现…</p>
    <div class="runtime-risk-workbench"><div class="runtime-risk-ledger">    <div v-if="filtered.length" class="api-table-frame table-scroll" role="region" tabindex="0" aria-label="运行时发现明细表">
      <table class="api-table runtime-findings-table" role="table">
        <thead role="rowgroup"><tr role="row">
          <th scope="col" role="columnheader">接口与服务</th><th scope="col" role="columnheader">触发与依据</th>
          <th scope="col" role="columnheader" class="table-date">触发时间</th><th scope="col" role="columnheader">风险研判</th><th scope="col" role="columnheader">复测与复核</th>
          <th scope="col" role="columnheader" class="table-actions">关联检查</th>
        </tr></thead>
        <tbody role="rowgroup">
          <tr v-for="finding in filtered.slice(0, limit)" :key="finding.id" role="row" :class="{'runtime-risk-selected':selectedFinding?.id===finding.id}">
            <th scope="row" role="rowheader">
              <span class="api-endpoint">
                <span class="api-method mono" :data-method="finding.method.toUpperCase()" :class="{ 'api-method--write': !['GET', 'HEAD'].includes(finding.method) }">{{ finding.method.toUpperCase() }}</span>
                <button type="button" class="runtime-risk-select mono" :aria-pressed="selectedFinding?.id === finding.id" @click="selectedId=finding.id">{{ finding.route }}</button>
              </span>
              <span class="api-secondary"><ResultReference plain :value="finding.service || '—'" label="服务引用" /></span>
            </th>
            <td role="cell">
              <span class="api-cell-label" aria-hidden="true">触发与依据</span>
              <strong>{{ runtimeRuleLabels[finding.rule] || finding.rule }}</strong>
              <span class="api-secondary">首次观测来源 {{ finding.source }} · #{{ finding.sourceId }}</span>
              <a v-if="finding.baselineScanId" class="table-link runtime-findings-link" :href="home + '/api-security/' + finding.baselineScanId">契约扫描 #{{ finding.baselineScanId }}</a>
              <span v-else class="api-secondary">依据来源观测及策略，不依赖契约</span>
              <span v-if="finding.detection" class="api-secondary">命中时策略 {{ finding.detection.policy.revision ? 'v' + finding.detection.policy.revision : '系统默认' }} · {{ finding.detection.matched.toLocaleString('zh-CN') }} / {{ finding.detection.observed.toLocaleString('zh-CN') }}</span>
            </td>
            <td role="cell" class="table-date">
              <span class="api-cell-label" aria-hidden="true">触发时间</span>
              最近 <time :datetime="finding.lastSeen">{{ formatDate(finding.lastSeen) }}</time>
              <span class="api-secondary">首次 <time :datetime="finding.firstSeen">{{ formatDate(finding.firstSeen) }}</time></span>
            </td>
            <td role="cell">
              <span class="api-cell-label" aria-hidden="true">风险研判</span>
              <span class="badge" :class="riskFor(finding)?.severity === 'critical' || riskFor(finding)?.severity === 'high' ? 'status-critical' : riskFor(finding)?.severity === 'medium' ? 'status-needs_work' : riskFor(finding) ? 'status-in_review' : 'status-draft'">{{ riskFor(finding) ? (runtimeRiskSeverityLabels[riskFor(finding)!.severity] || riskFor(finding)!.severity) + '风险' : '待研判' }}</span><span v-if="riskFor(finding)" class="api-secondary">{{ riskFor(finding)!.ownerTeam }}</span><span v-if="riskFor(finding)" class="api-secondary runtime-risk-due">{{ riskFor(finding)!.dueDate || '未设期限' }}</span><span v-if="isOverdue(finding)" class="badge status-critical runtime-overdue-badge">已逾期</span>
            </td>
            <td role="cell">
              <span class="api-cell-label" aria-hidden="true">复测与复核</span>
              <span class="badge status" :class="'status-' + finding.checkStatus">{{ checkStatusLabels[finding.checkStatus] || finding.checkStatus || '待核验' }}</span>
              <span v-if="finding.retestAt" class="api-secondary">
                自动复测 <time :datetime="finding.retestAt">{{ formatDate(finding.retestAt) }}</time>
              </span>
              <span v-else-if="finding.checkStatus === 'needs_work'" class="api-secondary">等待自动复测</span>
            </td>
            <td role="cell" class="table-actions">
              <span class="api-cell-label" aria-hidden="true">关联检查</span>
              <a class="api-check-link table-link" :href="home + '/checks/' + finding.checkId"><span>G03 · #{{ finding.checkId }}</span><Icon name="arrow" /></a>
              <span v-if="finding.previousCheckId" class="api-secondary">
                复发 · <a class="table-link" :href="home + '/checks/' + finding.previousCheckId">上轮检查 #{{ finding.previousCheckId }}</a>
              </span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-else-if="!error && !loading" class="empty-state">
      {{ findings.length ? '暂无符合筛选条件的发现。' : '尚未登记运行时发现。接入授权来源并观测到满足已启用规则的信号后，结果会在此显示。' }}
    </p>
    <button v-if="filtered.length > limit" type="button" class="button button-secondary runtime-findings-more" @click="limit += 25">显示更多发现</button>
</div><aside v-if="selectedFinding" class="context-rail runtime-risk-rail"><section class="runtime-risk-selected-proof">
<ReferWork :key="selectedFinding.id" :workspace="workspace" kind="finding" :id="selectedFinding.id" @session-expired="emit('sessionExpired')" />
<h3>{{ runtimeRuleLabels[selectedFinding.rule] || selectedFinding.rule }}</h3><p class="mono">{{ selectedFinding.method }} {{ selectedFinding.route }}</p><p>{{ selectedFinding.source }} · 来源 #{{ selectedFinding.sourceId }}</p><span class="badge status" :class="'status-' + selectedFinding.checkStatus">{{ checkStatusLabels[selectedFinding.checkStatus] || selectedFinding.checkStatus || '待核验' }}</span><p class="runtime-risk-caution">来源信号与模式命中，不等于已发生泄露或已验证漏洞。</p><RuntimeDetectionFacts v-if="selectedFinding.detection" :detection="selectedFinding.detection" /><a class="button button-secondary" :href="home + '/checks/' + selectedFinding.checkId">查看检查 #{{ selectedFinding.checkId }}</a></section><section class="runtime-risk-selected-proof"><h3>风险研判与分派</h3><RuntimeRiskEditor :key="selectedFinding.id" :workspace="workspace" :finding="selectedFinding" :risk="riskFor(selectedFinding)" :overdue="isOverdue(selectedFinding)" @updated="localRisk[selectedFinding.id]=$event" @session-expired="emit('sessionExpired')" /></section></aside></div>
  </section>
</template>

<style scoped>
.runtime-findings-filters { display: flex; flex-wrap: wrap; align-items: end; gap: 12px 14px; padding: 14px 18px; }
.runtime-findings-filters .field { flex: 1 1 180px; min-width: 0; margin: 0; }
.runtime-findings-filters .filter-check { display: inline-flex; align-items: center; gap: 8px; min-height: var(--control-height, 38px); font-size: var(--type-meta); font-weight: 560; cursor: pointer; }
.runtime-overdue-badge { display: inline-flex; margin-top: 6px; }
.runtime-risk-workbench { display: grid; grid-template-columns: minmax(0, 1fr) 310px; align-items: start; border-top: 1px solid var(--line); }
.runtime-risk-ledger { min-width: 0; }
.runtime-risk-rail {
  border-left: 1px solid var(--line);
  background: color-mix(in srgb, var(--surface-subtle) 36%, transparent);
  display: grid;
  gap: 0;
  min-width: 0;
  position: sticky;
  top: var(--sticky-offset, 76px);
  max-height: calc(100dvh - var(--sticky-offset, 76px) - 16px);
  overflow-y: auto;
}
.runtime-risk-selected-proof { padding: 18px 20px; border-bottom: 1px solid color-mix(in srgb, var(--line) 76%, transparent); font-size: var(--type-caption); line-height: 1.72; overflow-wrap: anywhere; }
.runtime-risk-selected-proof h3 { font-size: var(--type-card-title); letter-spacing: -0.015em; margin-bottom: 10px; }
.runtime-risk-selected-proof .button { margin-top: 14px; }
.runtime-risk-caution { margin-top: 12px; background: var(--warning-soft); border: 1px solid var(--state-warn-line); color: var(--warning); padding: 10px 13px; border-radius: 12px; max-width: 65ch; }
.runtime-risk-select { background: none; border: 0; padding: 0; color: var(--ink); font-size: var(--type-meta); font-weight: 620; text-align: left; cursor: pointer; transition: color 150ms var(--ease-apple); }
.runtime-risk-select:hover { color: var(--accent); text-decoration: underline; }
.runtime-risk-selected { background: var(--accent-soft); }
.runtime-risk-selected > th { box-shadow: inset 3px 0 var(--accent); }
.runtime-findings-table { min-width: 920px; table-layout: fixed; }
.runtime-findings-table thead th:nth-child(3) { width: 196px; }
.runtime-findings-table thead th:nth-child(4) { width: 124px; }
.runtime-findings-table thead th:nth-child(5) { width: 124px; }
.runtime-findings-table thead th:nth-child(6) { width: 158px; }
.runtime-findings-table .api-check-link {
  min-height: 32px;
  max-width: 100%;
  white-space: normal;
  font-variant-numeric: tabular-nums;
}
.runtime-findings-table .api-check-link span { min-width: 0; overflow-wrap: anywhere; }
.runtime-findings-table .api-check-link .icon { flex-shrink: 0; }
.runtime-risk-due { font-variant-numeric: tabular-nums; white-space: nowrap; }
.runtime-findings-help {
  margin: 0;
  border-radius: 0;
  padding: 12px 18px;
  border-bottom: 1px solid color-mix(in srgb, var(--line) 76%, transparent);
  background: color-mix(in srgb, var(--surface-subtle) 50%, transparent);
  font-size: var(--type-caption);
}
.runtime-findings-help summary { color: var(--accent); cursor: pointer; font-weight: 700; transition: color 160ms var(--ease-apple); }
.runtime-findings-help summary:hover { color: var(--ink); }
.runtime-findings-help[open] > summary { padding-bottom: 8px; margin-bottom: 8px; border-bottom: 1px solid var(--line); }
.runtime-findings-help p { margin-top: 6px; color: var(--secondary); font-size: var(--type-caption); max-width: 65ch; }
.runtime-findings .api-table-frame { border-radius: 0; }
.runtime-risk-selected-proof :deep(.detection-facts) { font-size: var(--type-caption); max-width: none; }
.runtime-risk-selected-proof :deep(.runtime-risk-form label) { font-size: var(--type-caption); }
.runtime-findings-link { display: inline-block; padding-block: 3px; font-size: var(--type-caption); }
.runtime-findings-more { margin: 12px 18px; }

@media (max-width: 1520px) {
  .runtime-risk-workbench { grid-template-columns: minmax(0, 1fr); }
  .runtime-risk-rail {
    position: static;
    max-height: none;
    overflow: visible;
    border-left: 0;
    border-top: 1px solid var(--line);
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .runtime-risk-selected-proof + .runtime-risk-selected-proof {
    border-left: 1px solid color-mix(in srgb, var(--line) 76%, transparent);
  }
}
@media (max-width: 960px) {
  .runtime-risk-rail { grid-template-columns: minmax(0, 1fr); }
  .runtime-risk-selected-proof + .runtime-risk-selected-proof { border-left: 0; }
}
@media (max-width: 58rem) {
  .runtime-findings-table { min-width: 0; }
  .runtime-findings-table tbody th:first-child { width: auto; }
  .runtime-findings-table tbody td:last-child { grid-column: 1 / -1; }
}
</style>
