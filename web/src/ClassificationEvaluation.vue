<script setup lang="ts">
import { computed, ref } from 'vue'
import Icon from './Icon.vue'
import { assetBusinessLevelLabels, assetCategoryLabels, documentationUrl, formatDate } from './api'
import {
  classificationComparisonLabels, classificationEvaluationLabels, type AutomaticClassification, type ClassificationFact,
} from './classification-standards'
import { postgresProfileStatusLabels, postgresProfileWarning, postgresSensitivityLabel } from './postgresql'

const props = defineProps<{ automatic: AutomaticClassification; compact?: boolean }>()
const evaluation = computed(() => props.automatic.evaluation)
const evidenceTab = ref('rules')
const factLabels: Record<string, string> = {
  column_count: '字段数量',
  constraint_count: '约束数量',
  estimated_row_count: '优化器估计行数',
  row_security: '行级安全',
  metadata_candidate: '元数据识别线索',
  content_scope: '内容聚合范围',
  sampled_row_count: '已观察样本行数',
  format_match: '格式匹配样本行数',
}
const sourceLabels: Record<string, string> = {
  customer_collector_aggregate: '客户侧采集汇总', catalog: '数据库系统目录', source_aggregate: '源库聚合', column_name: '字段名称', column_comment: '字段注释',
}
const statutoryLabels: Record<string, string> = { unknown: '待认定', general: '一般数据', important: '重要数据', core: '核心数据' }

function describeCondition(condition: string) {
  if (condition === 'additional_evidence_required') return '尚需补充业务范围与判定依据。'
  const prefix = ['元数据范围缺口：', '内容范围缺口：'].find(value => condition.startsWith(value))
  if (!prefix) return condition
  const warnings = condition.slice(prefix.length).split(',').filter(Boolean).map(postgresProfileWarning)
  return prefix.slice(0, -1) + ' · ' + warnings.join('、')
}

function describeFact(fact: ClassificationFact) {
  const note = fact.note
  if (fact.kind === 'content_scope') {
    const [status = '', method = '', warnings = ''] = fact.note?.split(';') ?? []
    return [
      postgresProfileStatusLabels[status] || status,
      method === 'bounded_prefix_aggregate' ? '有界前缀样本聚合' : method,
      ...warnings.split(',').filter(Boolean).map(postgresProfileWarning),
    ].filter(Boolean).join(' · ')
  }
  if (fact.kind === 'row_security' && note && /^enabled=(true|false);forced=(true|false);active=(true|false)$/.test(note)) {
    const states = note.split(';').map(part => part.endsWith('=true'))
    return [states[0] ? '已启用行级安全' : '行级安全关闭', states[1] ? '强制执行' : '由表级配置控制', states[2] ? '当前采集角色受行级策略限制' : '当前采集角色无行级策略过滤'].join(' · ')
  }
  return fact.note
}
</script>

<template>
  <div class="classification-evaluation" :class="{compact}">
    <div class="classification-evaluation-heading">
      <span class="classification-evaluation-mark"><Icon name="automation" /></span><strong>本次自动判定</strong>
      <span class="badge" :class="evaluation.status === 'detected' ? 'status-in_review' : 'status-draft'">{{ classificationEvaluationLabels[evaluation.status] || evaluation.status || '待核验' }}</span>
      <span v-if="automatic.stale" class="badge status-needs_work">快照需更新</span>
    </div>
    <div class="classification-evaluation-version"><span>{{evaluation.standard.code}} · {{evaluation.version}}</span><time :datetime="automatic.observedAt">{{formatDate(automatic.observedAt)}}</time></div>
    <details class="classification-snapshot-meta"><summary>标准、观察范围与批次详情</summary><dl class="classification-evaluation-summary">
      <div><dt>观察时间</dt><dd><time :datetime="automatic.observedAt">{{ formatDate(automatic.observedAt) }}</time></dd></div>
      <div><dt>来源批次</dt><dd><template v-if="automatic.jobId > 0">任务 #{{ automatic.jobId }} · </template><span class="mono">{{ automatic.runId }}</span></dd></div>
      <div class="classification-adopted-standard"><dt>采用标准</dt><dd>
        <a v-if="documentationUrl(evaluation.standard.url)" class="table-link" :href="documentationUrl(evaluation.standard.url)" target="_blank" rel="noopener noreferrer">
          {{ evaluation.standard.code }} · {{ evaluation.standard.title }}
        </a>
        <span v-else>{{ evaluation.standard.code }} · {{ evaluation.standard.title }}</span>
      </dd></div>
      <div><dt>数据属性</dt><dd>{{ assetCategoryLabels[evaluation.category] || '待判定' }} · {{ assetBusinessLevelLabels[evaluation.businessLevel] || '敏感级别待判定' }}</dd></div>
      <div><dt>标准等级</dt><dd>{{ evaluation.standard.levels?.find(level => level.code === evaluation.levelCode)?.label || '待判定' }}</dd></div>
      <div><dt>法定类别</dt><dd>{{ statutoryLabels[evaluation.statutoryCategory || 'unknown'] || evaluation.statutoryCategory }}</dd></div>
      <div><dt>结果比对</dt><dd>{{ classificationComparisonLabels[automatic.comparison] }} · 对照分类版本 {{ automatic.classificationRevision }}</dd></div>
      <div><dt>规则版本</dt><dd class="mono">{{ evaluation.version }}</dd></div>
    </dl></details>
    <p class="classification-evaluation-scope" :class="{ applicable: evaluation.autoApplicable }">{{ automatic.stale ? '此快照已过期，请核对最新采集范围。' : evaluation.autoApplicable ? '本次事实支持自动判定数据属性，已确认的人工结论保持不变。' : '本次结果需结合待补条件复核。' }}</p>
    <ul v-if="automatic.comparisonReasons?.length" class="classification-evaluation-reasons">
      <li v-for="reason in automatic.comparisonReasons" :key="reason">{{ reason }}</li>
    </ul>
    <nav class="classification-evidence-tabs" aria-label="自动判定依据"><button type="button" :class="{active:evidenceTab==='rules'}" :aria-pressed="evidenceTab==='rules'" @click="evidenceTab='rules'">条款判定 <span>{{evaluation.rules?.length??0}}</span></button><button type="button" :class="{active:evidenceTab==='facts'}" :aria-pressed="evidenceTab==='facts'" @click="evidenceTab='facts'">采集事实 <span>{{evaluation.facts?.length??0}}</span></button><button type="button" :class="{active:evidenceTab==='batch'}" :aria-pressed="evidenceTab==='batch'" @click="evidenceTab='batch'">证据批次</button><button type="button" :class="{active:evidenceTab==='missing'}" :aria-pressed="evidenceTab==='missing'" @click="evidenceTab='missing'">缺失条件 <span>{{evaluation.missingConditions?.length??0}}</span></button></nav>
    <dl v-if="evidenceTab==='batch'" class="classification-evaluation-summary"><div v-if="automatic.jobId > 0"><dt>采集任务</dt><dd>#{{automatic.jobId}}</dd></div><div><dt>观察时间</dt><dd>{{formatDate(automatic.observedAt)}}</dd></div><div class="classification-adopted-standard"><dt>来源运行批次</dt><dd class="mono">{{automatic.runId}}</dd></div><div><dt>规则版本</dt><dd class="mono">{{evaluation.version}}</dd></div><div><dt>对照分类版本</dt><dd>v{{automatic.classificationRevision}}</dd></div><div><dt>快照状态</dt><dd><span class="badge" :class="automatic.stale ? 'status-needs_work' : 'status-verified'">{{automatic.stale?'需更新':'按本次观察范围展示'}}</span></dd></div></dl>
    <details v-show="evidenceTab==='facts'" class="classification-evaluation-details" open>
      <summary>采集事实 · {{ evaluation.facts?.length ?? 0 }} 项</summary>
      <div v-if="evaluation.facts?.length" class="table-scroll" role="region" tabindex="0" aria-label="自动判定所用采集事实">
        <table class="data-table classification-facts-table">
          <thead><tr><th scope="col">事实</th><th scope="col">字段与识别类型</th><th scope="col" class="table-number">计数</th><th scope="col">来源与范围</th></tr></thead>
          <tbody>
            <tr v-for="(fact, index) in evaluation.facts" :key="index">
              <th scope="row">{{ factLabels[fact.kind] || fact.kind }}</th>
              <td><span v-if="fact.column" class="mono">{{ fact.column }}</span><span v-if="fact.category" class="table-secondary">{{ postgresSensitivityLabel(fact.category) }}</span><span v-if="!fact.column && !fact.category">—</span></td>
              <td class="table-number">{{ fact.count != null ? fact.count.toLocaleString('zh-CN') : '—' }}</td>
              <td>{{ sourceLabels[fact.source] || fact.source }}<span v-if="fact.note" class="table-secondary">{{ describeFact(fact) }}</span></td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-else class="field-hint">此快照暂无可用采集事实。</p>
    </details>
    <details v-show="evidenceTab==='rules'" class="classification-evaluation-details" open>
      <summary>条款判定 · {{ evaluation.rules?.length ?? 0 }} 条</summary>
      <ol v-if="evaluation.rules?.length" class="classification-evaluation-rules">
        <li v-for="entry in evaluation.rules" :key="entry.rule.id">
          <div class="classification-evaluation-heading">
            <strong>{{ entry.rule.clause }} · {{ entry.rule.title }}</strong>
            <span class="badge" :class="entry.status === 'detected' ? 'status-in_review' : 'status-draft'">{{ classificationEvaluationLabels[entry.status] || entry.status || '待核验' }}</span>
          </div>
          <p>{{ entry.rule.criterion }}</p>
          <p v-if="entry.rule.evidence" class="field-hint">取证要求 {{ entry.rule.evidence }}</p>
          <ul v-if="entry.facts?.length">
            <li v-for="(fact, index) in entry.facts" :key="index">
              {{ factLabels[fact.kind] || fact.kind }}<span v-if="fact.column"> · <span class="mono">{{ fact.column }}</span></span><span v-if="fact.category"> · {{ postgresSensitivityLabel(fact.category) }}</span><span v-if="fact.count !== undefined"> · {{ fact.count.toLocaleString('zh-CN') }} 行</span>
            </li>
          </ul>
          <ul v-if="entry.missingConditions?.length" class="classification-evaluation-missing">
            <li v-for="condition in entry.missingConditions" :key="condition">{{ describeCondition(condition) }}</li>
          </ul>
        </li>
      </ol>
      <p v-else class="field-hint">所选标准暂无已配置的自动判定条款。</p>
    </details>
    <div v-if="evidenceTab==='missing' && evaluation.missingConditions?.length" class="classification-evaluation-limitations">
      <strong>仍需补充的条件</strong>
      <ul><li v-for="condition in evaluation.missingConditions" :key="condition">{{ describeCondition(condition) }}</li></ul>
    </div>
    <p v-else-if="evidenceTab==='missing'" class="field-hint classification-no-missing">本次规则结果未列出缺失条件；适用范围仍以采集快照为准。</p>
  </div>
</template>

<style scoped>
.classification-evaluation { min-width: 0; container-type: inline-size; }
.classification-evidence-tabs { margin: 14px 0 8px; }
.classification-evidence-tabs > button > span { padding: 1px 7px; border-radius: 999px; background: var(--surface-subtle); font-size: var(--type-caption); font-weight: 600; font-variant-numeric: tabular-nums; }
.classification-no-missing { padding: 16px 0; }
.classification-evaluation-mark { display: grid; place-items: center; width: 30px; height: 30px; background: linear-gradient(145deg, color-mix(in srgb, var(--accent-soft) 95%, #fff), var(--accent-soft)); border: 1px solid color-mix(in srgb, var(--accent) 26%, transparent); border-radius: 10px; color: var(--accent); font-size: 16px; box-shadow: var(--card-specular); }
.classification-adopted-standard { grid-column: 1 / -1; }
.classification-evaluation-summary > div { min-width: 0; padding: 12px 14px; border: 1px solid var(--card-border); border-radius: 12px; background: var(--surface-solid); box-shadow: var(--card-specular), var(--card-shadow); transition: border-color 160ms var(--ease-apple); }
.classification-evaluation-summary > div:hover { border-color: var(--spot-border); }
.classification-evaluation-summary > div.classification-adopted-standard { border-left: 3px solid var(--accent); background: color-mix(in srgb, var(--surface-subtle) 72%, var(--surface-solid)); }
.classification-evaluation-heading { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 10px; }
.classification-evaluation-summary { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; margin: 16px 0; }
.classification-evaluation-summary dt { color: var(--secondary); font-size: var(--type-caption); font-weight: 700; }
.classification-evaluation-summary dd { margin-top: 3px; overflow-wrap: anywhere; }
.classification-evaluation-scope { color: var(--secondary); font-size: var(--type-caption); padding: 11px 14px; background: color-mix(in srgb, var(--surface-subtle) 75%, var(--surface-solid)); border: 1px solid var(--line); border-left: 3px solid var(--violet); border-radius: 12px; }
.classification-evaluation-scope.applicable { border-left-color: var(--success); }
.classification-evaluation-reasons { margin: 8px 0; padding-left: 18px; color: var(--state-warn); font-size: var(--type-meta); }
.classification-evaluation-details { margin-top: 12px; padding-top: 8px; border-top: 1px solid var(--line); }
.classification-evaluation-details > summary { color: var(--accent); font-weight: 700; cursor: pointer; transition: color 150ms var(--ease-apple); }
.classification-evaluation-details > summary:hover { color: var(--primary); }
.classification-facts-table { min-width: 580px; table-layout: fixed; }
.classification-facts-table th:first-child { width: 22%; }
.classification-facts-table th:nth-child(2) { width: 26%; }
.classification-facts-table th:nth-child(3) { width: 14%; }
.classification-facts-table th:last-child { width: 38%; }
.classification-facts-table :is(th, td) { overflow-wrap: anywhere; vertical-align: top; }
.classification-evaluation-rules { margin: 10px 0 0; padding: 0; list-style: none; display: grid; gap: 10px; }
.classification-evaluation-rules > li { padding: 14px 16px; border: 1px solid var(--card-border); border-radius: 13px; background: color-mix(in srgb, var(--surface-subtle) 42%, var(--surface-solid)); box-shadow: var(--card-specular); transition: border-color 160ms var(--ease-apple); }
.classification-evaluation-rules > li:hover { border-color: var(--spot-border); }
.classification-evaluation-rules > li + li { margin-top: 0; }
.classification-evaluation-rules p { margin-top: 6px; max-width: 65ch; }
.classification-evaluation-rules ul { margin: 6px 0 0; padding-left: 18px; font-size: var(--type-meta); }
.classification-evaluation-missing { color: var(--secondary); }
.classification-evaluation-limitations { margin-top: 12px; padding: 13px 15px; border: 1px solid var(--state-warn-line); border-radius: 12px; background: var(--state-warn-bg); color: var(--state-warn); font-size: var(--type-meta); }
.classification-evaluation-limitations ul { margin: 6px 0 0; padding-left: 18px; }
.classification-evaluation-version { display: flex; justify-content: space-between; gap: 12px; flex-wrap: wrap; margin: 12px 0 8px; padding: 10px 14px; border: 1px solid var(--card-border); border-left: 3px solid var(--accent); border-radius: 12px; font-size: var(--type-caption); color: var(--secondary); background: color-mix(in srgb, var(--surface-subtle) 65%, var(--surface-solid)); }
.classification-snapshot-meta { margin-bottom: 12px; padding: 10px 14px; border: 1px solid var(--line); border-radius: 11px; background: color-mix(in srgb, var(--surface-subtle) 48%, var(--surface-solid)); }
.classification-snapshot-meta > summary { font-size: var(--type-caption); font-weight: 600; color: var(--accent); cursor: pointer; transition: color 150ms var(--ease-apple); }
.classification-snapshot-meta > summary:hover { color: var(--primary); }
.classification-snapshot-meta[open] > summary { padding-bottom: 8px; border-bottom: 1px solid var(--line); }

@container (min-width: 650px) {
  .classification-evaluation-summary { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .classification-adopted-standard { grid-column: 1 / -1; }
}
@media (max-width: 43.99rem) {
  .classification-evaluation-summary { grid-template-columns: minmax(0, 1fr); }
}
</style>
