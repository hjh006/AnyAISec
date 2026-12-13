<script setup lang="ts">
import { computed } from 'vue'
import { formatDate } from './api'
import type { CatalogClassificationAssessment } from './discovery'
import { classificationComparisonLabels } from './classification-standards'
import ClassificationEvaluation from './ClassificationEvaluation.vue'
const props=defineProps<{assessment:CatalogClassificationAssessment}>()
const automatic=computed(()=>props.assessment.evaluation?{jobId:props.assessment.sourceId,runId:String(props.assessment.runId),observedAt:props.assessment.observedAt,classificationRevision:props.assessment.classificationRevision,comparison:props.assessment.comparison,comparisonReasons:props.assessment.reasons,evaluation:props.assessment.evaluation}:undefined)
const candidates=computed(()=>(props.assessment.fields ?? []).filter(f=>f.sensitivity||f.hits?.length))
const labels:Record<string,string>={fresh_source_after_manual_confirmation_required:'人工确认后需重新领取任务并采集正向来源事实',manual_classification_confirmation_required:'需要人工确认分类，并取得确认后的新来源统计',current_positive_content_scope_required:'需要当前授权范围内可用的正向内容统计',adopted_standard_unavailable:'采用标准的自动规则不可用'}
</script>
<template>
  <details class="catalog-assessment"><summary><span class="evidence-proof-mark">目录取证</span> #{{assessment.id}} · {{classificationComparisonLabels[assessment.comparison]}} · 来源配置 v{{assessment.sourceRevision}}</summary>
    <div class="catalog-proof-body"><div class="catalog-proof-heading"><strong>{{assessment.system}}</strong><span>{{[assessment.database,assessment.schema,assessment.table].filter(Boolean).join(' / ')}}</span></div>
      <dl class="catalog-proof-metadata"><div><dt>来源与运行</dt><dd>{{assessment.source}} #{{assessment.sourceId}} · 运行 #{{assessment.runId}}</dd></div><div><dt>分类版本</dt><dd>{{assessment.classificationRevision}}</dd></div><div><dt>观察时间</dt><dd>{{formatDate(assessment.observedAt)}}</dd></div></dl>
      <p class="catalog-snapshot-note">采集时冻结的证据。当前复核还需核验来源状态、人工分类、规则版本与整改周期。</p>
      <ClassificationEvaluation v-if="automatic" :automatic="automatic" compact/>
      <div v-if="assessment.missingConditions?.length" class="catalog-proof-gaps"><h4>尚缺条件</h4><ul><li v-for="condition in assessment.missingConditions" :key="condition">{{labels[condition]||condition}}</li></ul></div>
      <details class="catalog-proof-section"><summary>客户规则与受限命中 <span>{{candidates.length.toLocaleString('zh-CN')}} 个候选字段</span></summary><ul class="catalog-rule-list"><li v-for="rule in assessment.appliedRules" :key="rule.key"><strong>{{rule.name}}</strong><span class="mono">{{rule.key}} v{{rule.version}} · {{rule.target}}</span></li></ul><div class="catalog-field-proof" v-for="field in candidates" :key="field.name"><h4 class="mono">{{field.name}} <small>{{field.type}}</small></h4><dl v-for="hit in field.hits" :key="hit.ruleKey+hit.ruleVersion+hit.method"><dt class="mono">{{hit.ruleKey}} v{{hit.ruleVersion}} · {{hit.category}}</dt><dd>{{hit.method}} · 命中 {{hit.matchCount.toLocaleString('zh-CN')}} / 已观察 {{hit.scannedCount.toLocaleString('zh-CN')}}</dd></dl></div></details>
      <details class="catalog-proof-section"><summary>采集覆盖与限制</summary><pre data-copy-enhanced="true">{{JSON.stringify(assessment.coverage,null,2)}}</pre></details>
    </div>
  </details>
</template>
<style scoped>
.catalog-assessment {
  margin: 14px 0;
  border: 1px solid var(--card-border);
  border-radius: 14px;
  background: var(--surface-solid);
  box-shadow: var(--card-specular);
  overflow: hidden;
}
.catalog-assessment > summary { font-size: var(--type-meta); font-weight: 600; padding: 14px 16px; cursor: pointer; color: var(--ink); line-height: 1.7; transition: background-color 160ms var(--ease-apple); }
.catalog-assessment > summary:hover { background: color-mix(in srgb, var(--surface-subtle) 52%, transparent); }
.evidence-proof-mark {
  display: inline-flex;
  align-items: center;
  color: color-mix(in srgb, var(--teal) 62%, var(--ink));
  font-size: 12px;
  font-weight: 650;
  padding: 2px 9px;
  background: var(--teal-soft);
  border-radius: 999px;
  margin-right: 8px;
}
.catalog-proof-body { padding: 0 18px 18px; border-top: 1px solid var(--line); }
.catalog-proof-heading { display: flex; flex-wrap: wrap; gap: 10px; margin: 16px 0; font-size: var(--type-meta); }
.catalog-proof-heading span { color: var(--secondary); }
.catalog-proof-metadata { display: grid; gap: 10px; }
.catalog-proof-metadata > div { display: grid; grid-template-columns: 88px minmax(0, 1fr); gap: 10px; font-size: var(--type-caption); }
.catalog-proof-metadata dt { color: var(--secondary); font-weight: 560; }
.catalog-proof-metadata dd { margin: 0; overflow-wrap: anywhere; }
.catalog-snapshot-note { font-size: var(--type-caption); color: var(--secondary); line-height: 1.85; padding: 12px 14px; background: var(--surface-subtle); border: 1px solid var(--line); border-radius: 10px; }
.catalog-proof-gaps { border: 1px solid color-mix(in srgb, var(--state-bad) 40%, var(--line)); border-radius: 12px; padding: 8px 14px; margin: 15px 0; background: var(--state-bad-bg); }
.catalog-proof-gaps h4 { font-size: var(--type-meta); margin: 6px 0; }
.catalog-proof-gaps ul { margin: 6px 0; padding-left: 18px; font-size: var(--type-caption); line-height: 1.8; }
.catalog-proof-section { padding-top: 12px; border-top: 1px solid var(--line); margin-top: 12px; }
.catalog-proof-section > summary { font-size: var(--type-caption); font-weight: 600; color: var(--accent); cursor: pointer; min-height: 28px; }
.catalog-proof-section > summary span { font-size: var(--type-caption); font-weight: 400; color: var(--secondary); margin-left: 8px; }
.catalog-rule-list { list-style: none; padding: 0; display: grid; gap: 10px; }
.catalog-rule-list li { font-size: var(--type-caption); display: grid; gap: 4px; }
.catalog-rule-list span { color: var(--secondary); }
.catalog-field-proof { padding: 12px 14px; background: var(--surface-subtle); border: 1px solid var(--line); margin-top: 10px; border-radius: 10px; }
.catalog-field-proof h4 { font-size: var(--type-meta); margin: 0 0 8px; }
.catalog-field-proof small { color: var(--secondary); font-weight: 400; }
.catalog-field-proof dl { display: grid; gap: 6px; font-size: var(--type-caption); margin: 0; }
.catalog-field-proof dd { margin: 0; color: var(--secondary); }
pre { max-height: 22rem; overflow: auto; white-space: pre-wrap; font-size: var(--type-caption); overflow-wrap: anywhere; }
</style>
