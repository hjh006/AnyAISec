<script setup lang="ts">
import { computed, ref } from 'vue'
import { checkPath, type DecisionRow } from './standard-reader'

const props = defineProps<{ rows: DecisionRow[] }>()
const answers = ref<string[]>([])
const check = computed(() => checkPath(props.rows, answers.value))
const decision = computed(() => check.value.result?.row)
function choose(i: number, answer: string) {
  const previous = answers.value.slice(0, i)
  if (answers.value[i] !== answer) previous.push(answer)
  answers.value = previous
}
</script>

<template>
  <div v-if="check.questions.length" class="case-check">
    <div class="case-heading">
      <b>{{ rows[0].row.object }} · 条件核对</b>
      <button v-if="answers.length" type="button" class="clear" @click="answers=[]">重新选择</button>
    </div>
    <fieldset v-for="({ label, options }, i) in check.questions" :key="label">
      <legend>{{ label }}</legend>
      <div class="options">
        <button v-for="option in options" :key="option" type="button"
                :aria-pressed="answers[i] === option" @click="choose(i,option)">{{ option }}</button>
      </div>
    </fieldset>
    <div role="status">
      <div class="outcome" v-if="decision">
        <span>{{ decision.clause }} · {{ decision.ruleId ? '对应条目' : '仅供参考' }}</span>
        <p>{{ decision.condition }}</p>
        <strong>{{ decision.result }}</strong>
        <p v-if="decision.exception">{{ decision.exception }}</p>
      </div>
      <small v-else>逐项选择已核实的条件。证据不足时请留空，保留待评定状态。</small>
    </div>
  </div>
</template>

<style scoped>
.case-check { margin-top: 12px; padding: 12px 14px; color: var(--ink); background: var(--surface-subtle); border: 1px solid var(--line); border-radius: 10px; font-size: 13px; line-height: 1.65; }
.case-heading, .options { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 10px; }
.case-heading { justify-content: space-between; min-height: 30px; }
.case-check fieldset { border: 0; padding: 0; margin: 8px 0 14px; min-width: 0; }
.case-check legend { padding: 0 0 6px; font-weight: 500; }
.case-check button { background: var(--surface-solid); border: 1px solid var(--line); padding: 6px 10px; border-radius: 8px; color: inherit; font: inherit; cursor: pointer; text-align: left; }
.case-check .clear { border: 0; color: var(--accent); background: transparent; padding: 3px 0; }
.options button:hover, .options button[aria-pressed=true] { border-color: var(--accent); color: var(--accent); }
.options button[aria-pressed=true] { background: var(--accent-soft); font-weight: 650; }
.outcome { border-left: 3px solid var(--accent); padding-left: 12px; }
.outcome p { margin: 3px 0; }
small, .outcome span { font-size: 12px; color: var(--secondary); }
@media (max-width: 640px) { .case-check button { min-height: 44px; } }
@media (forced-colors: active) { .options button[aria-pressed=true] { border: 2px solid Highlight; } }
</style>
