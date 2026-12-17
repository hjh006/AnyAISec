<script setup lang="ts">
import { computed, ref } from 'vue'
import type { DecisionRow } from './standard-reader'
import { checkThreshold, thresholdText } from './standard-threshold'

const props = defineProps<{ rows: DecisionRow[] }>()
const measure = ref('')
const input = ref('')
const options = computed(() => props.rows.flatMap(({ row, key }) => {
  const t = row.threshold
  return t ? [{ key, row, t, name: t.metric + (t.unit.startsWith('（') ? t.unit : '（' + t.unit + '）') }] : []
}))
const metrics = computed(() => [...new Set(options.value.map(o => o.name))])
const selected = computed(() => measure.value || metrics.value[0])
const tests = computed(() => options.value.filter(o => o.name === selected.value)
  .map(o => ({ ...o, result: checkThreshold(o.t, input.value) })))
const error = computed(() => tests.value[0]?.result.error)
</script>

<template>
  <div v-if="tests.length" class="numeric-check">
    <div class="test-controls">
      <strong>核对数值</strong>
      <select v-if="metrics.length > 1" :value="selected" aria-label="选择核对指标"
              @change="measure = ($event.target as HTMLSelectElement).value; input = ''">
        <option v-for="name in metrics" :key="name">{{ name }}</option>
      </select>
      <span v-else>{{ selected }}</span>
      <input v-model="input" :aria-label="'核对' + selected" inputmode="decimal" autocomplete="off"
             type="text" maxlength="30" placeholder="输入汇总值" :aria-invalid="!!error">
    </div>
    <div class="checks" role="status" aria-live="polite">
      <span v-if="error" class="invalid">{{ error }}</span>
      <template v-else>
        <div v-for="{ key, t, row, result } in tests" :key="key" class="test-row">
          <span v-if="result.hit !== undefined" class="test-status" :class="{ hit: result.hit }">{{ result.hit ? '数值符合' : '数值不符' }}</span>
          <span>{{ thresholdText(t) }} <span v-if="tests.length > 1">· {{ row.object }}</span></span>
          <div v-if="result.hit" class="requirements">
            <p>{{ row.condition }}</p>
            <p v-if="row.exception">{{ row.exception }}</p>
            <b>{{ row.ruleId ? '满足完整条件时' : '仅供对照，满足完整条件时' }}，{{ row.result }}</b>
          </div>
        </div>
      </template>
    </div>
    <small>仅在本页比较数值。还需核实适用范围、其他条件和例外。请勿输入个人资料。</small>
  </div>
</template>

<style scoped>
.numeric-check { margin-top: 12px; background: var(--surface-subtle); border: 1px solid var(--line); border-radius: 10px; padding: 12px 14px; color: var(--ink); font-size: 13px; line-height: 1.6; }
.test-controls, .test-row { display: flex; gap: 6px 12px; align-items: center; flex-wrap: wrap; }
.test-controls strong { font-weight: 650; }
.test-controls select, .test-controls input[type=text] { min-width: 0; flex: 1 1 130px; max-width: 100%; font-size: 14px; }
.test-controls input[type=text] { font-variant-numeric: tabular-nums; padding-inline: 10px; }
.checks { display: grid; gap: 6px; margin: 9px 0 4px; font-variant-numeric: tabular-nums; }
.test-row b, .test-status { font-weight: 600; }
.requirements { flex-basis: 100%; border-left: 2px solid var(--accent); padding-left: 10px; }
.requirements p { margin: 0 0 4px; }
.test-status, small, .test-controls span { color: var(--secondary); }
.hit { color: var(--accent); }
.invalid { color: light-dark(#aa3b17,#ffa783); }
small { font-size: 12px; }
@media (max-width: 640px) {
  .test-controls :is(input[type=text],select) { min-height: 44px; font-size: 16px; }
}
</style>
