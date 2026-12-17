<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { generalGrades, type DecisionRow } from './standard-reader'

const props = defineProps<{ rows: DecisionRow[] }>()
const impacts = computed(() => props.rows.filter(d => d.row.subgrade && !d.row.subgrade.minimum))
const minima = computed(() => props.rows.filter(d => d.row.subgrade?.minimum))
const panelId = useId()
const basisId = ref('')
const selected = ref<string[]>([])
const none = ref(false)
const basis = computed(() => impacts.value.find(row => row.key === basisId.value))
const result = computed(() => {
  const floors = minima.value.filter(row => selected.value.includes(row.key))
  return (none.value || floors.length) ? generalGrades(basis.value, floors) : []
})
function reset() {
  basisId.value = ''
  selected.value = []
  none.value = false
}
</script>

<template>
  <details v-if="impacts.length" class="general">
    <summary>一般数据如何细分 · 对照四级、三级与二级方案</summary>
    <p>仅适用于已排除核心和重要情形的一般数据。按 GB/T 43697—2024 资料性附录 H 核对。三套方案分别计算，不改变法定类别。</p>
    <label :for="panelId">按已核实的最高影响选择</label>
    <select :id="panelId" v-model="basisId" aria-label="一般数据的最高影响">
      <option value="">尚未确认属于一般数据或影响待核</option>
      <option v-for="item in impacts" :key="item.key" :value="item.key">{{ item.row.object }}</option>
    </select>
    <template v-if="basis">
      <p>{{ basis.row.condition }}{{ basis.row.exception }}</p>
      <fieldset>
        <legend>还符合哪些最低级别条件（可多选）</legend>
        <p>涉及员工、标签或去标识化信息时，请同时核对一般或敏感个人信息属性。</p>
        <div class="choices">
          <label v-for="item in minima" :key="item.key">
            <input type="checkbox" v-model="selected" :value="item.key" @change="none=false">
            {{ item.row.object }}
          </label>
          <label><input type="checkbox" v-model="none" @change="selected=[]">已核实均不适用</label>
        </div>
      </fieldset>
    </template>
    <div role="status">
      <div v-if="result.length" class="grades">
        <section v-for="item in result" :key="item.scheme">
          <b>{{ item.scheme }} 级制</b>
          <strong>参考 {{ item.grade }} 级</strong>
          <span>按影响为 {{ item.fromImpact }} 级</span>
          <span v-if="item.floor">{{ item.reasons.join('、') }}不低于 {{ item.floor }} 级</span>
          <span v-else>未命中单列下限</span>
        </section>
      </div>
      <p v-else-if="basis">请核实下限条件。证据不够时保留待评定。</p>
    </div>
    <p v-if="result.length">依据附录 H.1 至 H.3 的影响判断，在各方案内取不低于 H.4 适用下限的级别。多个下限同时适用时取最高。</p>
    <button type="button" v-if="basis" @click="reset">重新核对</button>
  </details>
</template>

<style scoped>
.general { color: var(--ink); font-size: 13px; line-height: 1.65; container: general / inline-size; margin: 10px 0; }
summary, legend, .general > label { font-weight: 650; }
summary { padding: 12px 0; cursor: pointer; }
p { color: var(--secondary); margin: 0 0 10px; }
select { width: 100%; min-width: 0; min-height: 42px; margin: 6px 0 10px; }
fieldset { border: 0; padding: 0; margin: 8px 0 12px; min-width: 0; }
legend { padding: 0 0 6px; }
.choices, .grades { display: grid; gap: 6px; grid-template-columns: repeat(auto-fit, minmax(min(100%, 184px), 1fr)); }
.choices label { cursor: pointer; display: flex; align-items: center; gap: 8px; min-height: 36px; }
.choices input { appearance: auto; accent-color: var(--accent); width: 16px; height: 16px; flex: none; margin: 0; }
.grades { grid-template-columns: repeat(3, minmax(0,1fr)); margin-bottom: 10px; }
.grades section { display: flex; flex-direction: column; align-items: flex-start; padding: 10px; background: var(--surface-subtle); border-radius: 8px; color: var(--secondary); }
.grades strong { color: var(--accent); font-size: 15px; margin-bottom: 5px; }
button { border: 1px solid var(--line); color: var(--accent); font: inherit; background: var(--surface-solid); padding: 7px 12px; border-radius: 8px; cursor: pointer; }
button:hover { border-color: currentColor; }
@container general (max-width: 490px) {
  .grades { grid-template-columns: 1fr; }
  .grades section { display: grid; grid-template-columns: auto 1fr; gap: 0 10px; }
  .grades span { grid-column: 1 / -1; }
  select { font-size: 16px; }
  .choices label, button { min-height: 44px; }
}
</style>
