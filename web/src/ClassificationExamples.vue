<script setup lang="ts">
import { computed, ref } from 'vue'
import { assetBusinessLevelLabels, assetCategoryLabels } from './api'
import { evidenceLabel, sampleRatio } from './classification-workbench'
import type { RecognitionExample, RecognitionPolicy } from './classification-recognition'
import ClassificationDialog from './ClassificationDialog.vue'
import Icon from './Icon.vue'

const props = defineProps<{ examples: RecognitionExample[]; policies: RecognitionPolicy[] }>()
const emit = defineEmits<{ close: []; inspect: [key: string] }>()
const choice = ref(0)
const name = ref(true)
const comment = ref(true)
const rows = ref(4)
const example = computed(() => props.examples[choice.value])
const definitions = computed(() => new Map(props.policies.map(p => [p.key, p])))
const check = computed(() => example.value.checks.find(c => c.name === name.value && c.comment === comment.value && c.rows === rows.value))
const matches = computed(() => {
  return (check.value?.matches ?? []).flatMap(m => {
    const policy = definitions.value.get(m.key)
    if (!policy) return []
    return [{ ...m, policy, label: evidenceLabel({ basis: m.basis, ruleKey: m.key }),
      ratio: policy.target === 'content' ? sampleRatio({ ...m, method: 'bounded_customer_sample' }) : '' }]
  }).sort((a, b) => Number(!!b.automatic) - Number(!!a.automatic) || Number(!!b.ratio) - Number(!!a.ratio))
})
const automatic = computed(() => matches.value.some(m => m.automatic))
const verdict = computed(() => automatic.value ? '可自动写入' : matches.value.length ? '仅供复核' : '未命中')
function reset() { name.value = true; comment.value = true; rows.value = example.value.samples.length }
</script>

<template>
  <ClassificationDialog wide title="多源识别演示" subtitle="切换线索，查看内置策略如何判断同一列。示例均为合成数据，不调用模型，不写入台账。" @close="emit('close')">
    <div class="cl-demo">
      <label class="cl-demo-choice">示例场景
        <select v-model.number="choice" @change="reset">
          <option v-for="(item,i) in examples" :key="item.title" :value="i">{{ item.title }}</option>
        </select>
      </label>
      <div class="cl-demo-grid">
        <section class="cl-demo-inputs" aria-label="示例识别线索">
          <label><input v-model="name" type="checkbox" aria-label="使用字段名"/><span>字段名</span><code>{{ example.field }}</code></label>
          <label><input v-model="comment" type="checkbox" aria-label="使用字段注释"/><span>字段注释</span><strong>{{ example.comment }}</strong></label>
          <div class="cl-demo-pick">
            <span>原值抽样</span>
            <div role="group" aria-label="示例抽样数量" class="cl-status-tabs">
              <button v-for="n in [0,2,example.samples.length]" :key="n" type="button" :aria-pressed="rows === n" @click="rows = n">
                {{ n === 0 ? '不抽样' : (n === 2 ? '前 ' : '全部 ') + n + ' 条' }}
              </button>
            </div>
          </div>
          <ol>
            <li v-for="(value,i) in example.samples" :key="i" :class="{ unused: i >= rows }">
              <span>{{ i + 1 }}</span><span>{{ value }}</span><small :class="{ 'cl-auto': check?.matchedRows[i] }">{{ i >= rows ? '未抽样' : check?.matchedRows[i] ? '命中' : '未命中' }}</small>
            </li>
          </ol>
        </section>
        <svg class="cl-demo-path" width="68" height="150" viewBox="0 0 68 150" fill="none" aria-hidden="true">
          <path :class="{ lit: name }" d="M1 24H12C35 24 17 74 43 74"/>
          <path :class="{ lit: comment }" d="M1 74H43"/>
          <path :class="{ lit: rows }" d="M1 124H12C35 124 17 74 43 74"/>
          <path :class="{ lit: name || comment || rows }" d="M43 74H63M57 68L63 74L57 80"/>
        </svg>
        <section class="cl-demo-result" aria-live="polite" aria-atomic="true">
          <div class="cl-demo-verdict">
            <strong :class="{ 'cl-auto': automatic, 'cl-proposal': !automatic && matches.length }">{{ verdict }}</strong>
            <span>{{ matches.length }} 项策略命中</span>
          </div>
          <ul v-if="matches.length" class="cl-sources">
            <li v-for="m in matches" :key="m.key">
              <button class="cl-link" type="button" @click="emit('inspect',m.key)">{{ m.policy.name }}<Icon name="chevron"/></button>
              <span>{{ m.label }}</span>
              <small>{{ assetCategoryLabels[m.policy.dataCategory] }} · {{ assetBusinessLevelLabels[m.policy.businessLevel] }}</small>
              <div v-if="m.ratio" class="cl-ratio">
                <meter :value="m.matchCount" :max="m.scannedCount" aria-label="样本命中占比"/>{{ m.ratio }}
                <b v-if="m.corroborated" class="cl-auto">同列印证</b>
              </div>
            </li>
          </ul>
          <p v-else class="cl-muted">{{ !name && !comment && !rows ? '请至少选择一种线索。' : '当前线索未达到识别条件，暂不提供分级建议。' }}</p>
        </section>
      </div>
      <p class="cl-demo-note"><Icon name="info"/>{{ example.hint }}</p>
    </div>
    <template #footer>
      <button class="cl-link cl-jump" type="button" @click="reset">恢复默认线索</button>
      <button type="button" class="button button-secondary" @click="emit('close')">关闭</button>
    </template>
  </ClassificationDialog>
</template>

<style scoped>
.cl-demo { padding: 18px 22px; font-size: 14px; }
.cl-demo-choice, .cl-demo-inputs > label, .cl-demo-pick, .cl-demo-verdict, .cl-demo-note { display: flex; align-items: center; gap: 12px; }
.cl-demo-choice { color: var(--secondary); margin-bottom: 18px; }
#main-content .cl-demo-choice select { width: 300px; max-width: 100%; }
.cl-demo-grid { display: grid; grid-template-columns: minmax(0,1fr) 68px minmax(0,1fr); }
.cl-demo-inputs > label, .cl-demo-pick { min-height: 50px; justify-content: space-between; border-bottom: 1px solid var(--line); }
.cl-demo-inputs > label { cursor: pointer; }
.cl-demo-inputs > label span { margin-right: auto; }
.cl-demo-inputs > label :is(code,strong) { font-weight: 570; font-size: 14px; overflow-wrap: anywhere; }
.cl-demo-inputs > label:has(input:not(:checked)) :is(code,strong), .unused > span { color: var(--secondary); text-decoration: line-through; }
.cl-demo-path { stroke-width: 1.6; stroke: var(--line); stroke-linecap: round; stroke-linejoin: round; }
.cl-demo-path .lit { stroke: var(--accent); }
.cl-demo-inputs ol { margin: 10px 0 0; padding: 0; list-style: none; font-variant-numeric: tabular-nums; }
.cl-demo-inputs li { display: grid; grid-template-columns: 22px minmax(0,1fr) 48px; align-items: center; padding: 7px 0; gap: 5px; overflow-wrap: anywhere; }
.cl-demo-inputs li small { justify-self: end; }
.cl-demo-inputs li span:first-child { color: var(--secondary); font-size: 12px; }
.cl-demo-result { min-width: 0; padding: 0 0 0 12px; }
.cl-demo-verdict { justify-content: space-between; min-height: 50px; border-bottom: 1px solid var(--line); }
.cl-demo-verdict strong { font-size: 18px; }
.cl-demo-verdict span, .cl-demo-result li > span { color: var(--secondary); font-size: 12px; }
.cl-demo-result .cl-sources { margin: 10px 0 0; }
.cl-demo-result .cl-sources .cl-link { grid-column: 1; text-align: left; overflow-wrap: anywhere; }
.cl-demo-result li > span { align-self: center; }
.cl-demo-note { margin: 18px 0 0; padding: 14px 0 0; border-top: 1px solid var(--line); color: var(--secondary); line-height: 1.7; font-size: 13px; }
@media (prefers-reduced-motion: no-preference) {
  .cl-demo-path path { transition: stroke .18s ease; }
}
@media (max-width: 850px) {
  .cl-demo-grid { grid-template-columns: minmax(0,1fr); }
  .cl-demo-path { display: none; }
  .cl-demo-result { padding: 10px 0 0; }
  .cl-demo-choice, .cl-demo-pick { flex-wrap: wrap; gap: 6px; }
  .cl-demo-pick { padding-block: 7px; }
  .cl-demo { padding: 12px 15px; }
  .cl-demo-inputs > label, .cl-demo-verdict { min-height: 42px; }
}
</style>
