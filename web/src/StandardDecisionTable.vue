<script setup lang="ts">
import { ref } from 'vue'
import type { ClassificationStandard } from './classification-standards'
import type { DecisionRow } from './standard-reader'
import StandardThresholdCheck from './StandardThresholdCheck.vue'

defineProps<{ rows: DecisionRow[]; aggregate?: boolean; hideThreshold?: boolean; linkFields?: boolean }>()
defineEmits<{
  open: [standard: ClassificationStandard, event: MouseEvent, object: string]
  fields: [decision: DecisionRow, event: MouseEvent]
}>()
const expanded = ref(new Set<string>())
function toggle(key: string) {
  if (expanded.value.has(key)) expanded.value.delete(key)
  else expanded.value.add(key)
}
</script>

<template>
  <table class="decisions-grid" :aria-label="aggregate ? '跨标准规则汇总表' : '分类分级判定表'">
    <thead>
      <tr><th scope="col">数据对象 / 字段</th><th scope="col">判定条件与例外</th><th scope="col">分类或分级结果</th><th scope="col">{{ aggregate ? '标准与依据' : '依据' }}</th></tr>
    </thead>
    <tbody v-for="({ row, key, label, standard, rule, example, reference, limitation, material, fieldCount }, i) in rows" :key="key">
      <tr>
        <th scope="row">
          <button type="button" class="expand" :aria-expanded="expanded.has(key)" @click="toggle(key)">
            <span class="caret" aria-hidden="true"></span>{{ row.object }}
          </button>
          <span v-if="row.terms?.length" class="terms">{{ row.terms.join('、') }}</span>
          <button v-if="(aggregate || linkFields) && fieldCount" class="jump related-field" type="button"
                  :aria-label="row.object + ' · 查看 ' + fieldCount + ' 个关联数据项'" :aria-haspopup="aggregate ? 'dialog' : undefined"
                  @click="$emit('fields', rows[i], $event)">关联数据项（{{ fieldCount }}）</button>
          <button v-if="row.threshold && !hideThreshold" class="jump numeric" type="button" :aria-expanded="expanded.has(key)" @click="toggle(key)">{{ expanded.has(key) ? '收起数值核对' : '核对数值' }}</button>
        </th>
        <td class="condition">{{ row.condition }}
          <span v-if="row.exception" class="boundary"><b>注意</b>{{ row.exception }}</span>
        </td>
        <td class="outcome">
          <span class="type" :class="{grading: row.kind === '分级', review: row.kind === '复核'}">{{ row.kind }}</span>
          <span v-if="reference" class="ref-tag">{{ standard.status === 'superseded' ? '历史' : '参考' }}</span>
          <strong>{{ row.result }}</strong>
          <span v-if="label && !row.result.includes(label)" class="note">关联等级 · {{ label }}</span>
        </td>
        <td class="source">
          <template v-if="aggregate">
            <span>{{ standard.industry }}</span>
            <button type="button" class="jump" :title="standard.title" aria-haspopup="dialog" @click="$emit('open',standard,$event,row.object)">{{ standard.code }}</button>
          </template>
          <span>{{ row.clause }}</span>
          <span v-if="aggregate && reference && material" class="note">{{ material }}</span>
        </td>
      </tr>
      <tr v-if="expanded.has(key)" class="extra">
        <td colspan="4">
          <dl>
            <div v-if="aggregate"><dt>适用标准</dt><dd>{{ standard.title }} · {{ standard.code }}</dd></div>
            <div v-if="limitation"><dt>适用限制</dt><dd>{{ limitation }}</dd></div>
            <div v-if="rule"><dt>判定依据</dt><dd>{{ rule.criterion }}</dd></div>
            <div v-if="rule"><dt>取证材料</dt><dd>{{ rule.evidence }}</dd></div>
            <div v-if="example"><dt>条款示例</dt><dd>{{ example }}</dd></div>
            <div v-if="reference"><dt>资料范围</dt><dd>{{ row.clause }}，仅供对照，不用于资产定级。</dd></div>
          </dl>
          <StandardThresholdCheck v-if="row.threshold && !hideThreshold" :rows="[rows[i]]"/>
        </td>
      </tr>
    </tbody>
  </table>
</template>

<style scoped>
.decisions-grid { border-collapse: separate; border-spacing: 0; width: 100%; table-layout: fixed; text-align: left; color: var(--ink); font-size: 13px; line-height: 1.65; }
.decisions-grid :is(td, th) { box-sizing: border-box; padding: 15px 14px; vertical-align: top; text-align: left; white-space: normal; overflow-wrap: anywhere; border-bottom: 1px solid var(--line); font-weight: 400; }
.decisions-grid :is(th, td):first-child { padding-left: 20px; }
.decisions-grid thead th { position: sticky; background: var(--surface-subtle); top: 0; z-index: 1; padding-block: 10px; color: var(--secondary); font-weight: 600; }
.decisions-grid thead th:first-child { width: 24%; }
.decisions-grid thead th:nth-child(2) { width: 34%; }
.decisions-grid thead th:nth-child(3) { width: 22%; }
.decisions-grid tbody:hover { background: color-mix(in srgb,var(--accent) 3%,transparent); }
.decisions-grid button { display: block; padding: 0; border: 0; background: none; text-align: left; color: inherit; font: inherit; cursor: pointer; overflow-wrap: anywhere; }
.decisions-grid .expand { font-weight: 650; position: relative; padding-left: 15px; }
.caret { position: absolute; left: 0; top: .54em; width: 6px; height: 6px; border: solid var(--accent); border-width: 0 1.5px 1.5px 0; transform: rotate(-45deg); }
[aria-expanded=true] .caret { transform: rotate(45deg); }
.decisions-grid .jump, .decisions-grid button:hover { color: var(--accent); }
.decisions-grid .jump { margin: 2px 0; font-weight: 600; }
.decisions-grid .jump:hover { text-decoration: underline; }
.decisions-grid .jump:is(.numeric, .related-field) { margin: 4px 0 0 15px; font-size: 12px; min-height: 24px; }
.terms, .boundary, .note, .source { display: block; font-size: 12px; color: var(--secondary); margin-top: 5px; }
.terms { padding-left: 15px; font-weight: 400; }
.decisions-grid .source { display: table-cell; }
.boundary b { font-weight: 600; margin-right: 5px; }
.type, .ref-tag { display: inline-block; font-size: 12px; line-height: 1.6; padding: 0 6px; margin: 0 6px 5px 0; color: var(--accent); background: var(--accent-soft); border-radius: 5px; font-weight: 600; }
.type.grading { color: light-dark(#00745d,#68dfc5); background: color-mix(in srgb,#10b397 11%,transparent); }
.type.review { color: var(--secondary); background: var(--surface-subtle); }
.ref-tag { color: light-dark(#98530a,#ffc372); background: color-mix(in srgb,#dd8917 12%,transparent); }
.outcome strong { display: block; font-weight: 600; }
.decisions-grid .extra td { background: color-mix(in srgb,var(--accent) 4%,var(--surface-solid)); padding: 14px 22px; }
dl { display: grid; gap: 8px; margin: 0; }
dl > div { display: grid; grid-template-columns: 70px minmax(0,1fr); gap: 10px; }
dt { color: var(--secondary); }
dd { margin: 0; }
@container decision-area (max-width: 675px) {
  .decisions-grid .jump:is(.numeric, .related-field) { min-height: 44px; margin-top: 0; }
  .decisions-grid, .decisions-grid tbody, .decisions-grid tbody tr, .decisions-grid tbody tr :is(th,td) { display: block; width: auto; }
  .decisions-grid thead { display: none; }
  .decisions-grid tbody { border-bottom: 1px solid var(--line); padding: 12px 16px; }
  .decisions-grid tbody tr :is(th,td) { padding: 5px 0 !important; border: none; }
  .decisions-grid .condition::before { content: '条件'; color: var(--secondary); margin-right: 8px; }
  .outcome strong { display: inline; }
  .decisions-grid tbody .source { display: flex; gap: 2px 8px; align-items: baseline; flex-wrap: wrap; }
  .decisions-grid .extra dl { padding: 10px; }
  dl > div { grid-template-columns: 1fr; gap: 3px; }
}
</style>
