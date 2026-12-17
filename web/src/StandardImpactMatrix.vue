<script setup lang="ts">
import { computed, ref } from 'vue'
import type { ImpactMatrix } from './standard-reader'

const props = defineProps<{ matrix: ImpactMatrix }>()
const target = ref('')
const degree = ref('')
const active = computed(() => props.matrix.find(row => row.target === target.value))
const decision = computed(() => active.value?.cells.find(cell => cell.degree === degree.value)?.decision)
const sample = computed(() => props.matrix[0]?.cells.find(cell => cell.decision)?.decision)
function choose(object: string, condition: string) {
  target.value = object
  degree.value = condition
}
</script>

<template>
  <details v-if="matrix.length" class="matrix">
    <summary>按影响对象和程度查级别<span v-if="sample?.reference">仅供参考</span></summary>
    <p class="matrix-help">点选对应情形查看依据。多个对象受影响时须分别核对，并检查其他下限与例外。</p>
    <label class="compact-select">影响对象
      <select :value="active?.target || matrix[0].target" @change="choose(($event.target as HTMLSelectElement).value, '')">
        <option v-for="line in matrix" :key="line.target">{{ line.target }}</option>
      </select>
    </label>
    <table aria-label="影响对象与程度对照表">
      <thead><tr>
        <th scope="col">影响对象</th>
        <th scope="col" v-for="cell in matrix[0].cells" :key="cell.degree">{{ cell.degree }}</th>
      </tr></thead>
      <tbody>
        <tr v-for="line in matrix" :key="line.target" :class="{ current: (active?.target || matrix[0].target) === line.target }">
          <th scope="row">{{ line.target }}</th>
          <td v-for="{ degree: band, decision: d } in line.cells" :key="band">
            <button v-if="d" type="button" :class="{ review: !!d.row.impact?.review }"
                    :aria-pressed="line.target === target && band === degree"
                    :aria-label="[line.target, band, d.row.impact?.review || d.label].join('，')"
                    @click="choose(line.target,band)">
              <span>{{ band }}</span>{{ d.row.impact?.review || d.label }}
            </button>
            <span v-else class="missing">{{ band }}未单列</span>
          </td>
        </tr>
      </tbody>
    </table>
    <div role="status">
      <div class="matrix-result" v-if="decision">
        <b>{{ target }} · {{ degree }} · {{ decision.row.clause }}</b>
        <p>{{ decision.row.condition }}<template v-if="!decision.row.condition.endsWith('。')">。</template>{{ decision.row.result }}</p>
        <p v-if="decision.row.exception" class="note">{{ decision.row.exception }}</p>
      </div>
    </div>
  </details>
</template>

<style scoped>
.matrix { margin: 12px 0; font-size: 13px; line-height: 1.6; color: var(--ink); container: matrix / inline-size; }
summary { font-weight: 650; cursor: pointer; padding: 12px 0; }
summary span { color: var(--secondary); margin-left: 10px; font-weight: 500; }
.matrix-help { color: var(--secondary); margin: 0 0 9px; }
table { border-collapse: separate; border-spacing: 0; width: 100%; table-layout: fixed; font-size: 13px; line-height: 1.45; border-radius: 10px; border: 1px solid var(--line); overflow: hidden; }
th, td { overflow-wrap: anywhere; border-bottom: 1px solid var(--line); padding: 4px; text-align: center; }
tr:last-child td, tbody tr:last-child th { border: 0; }
th { padding: 9px; font-weight: 600; }
th[scope=row] { text-align: left; }
thead { background: var(--surface-subtle); color: var(--secondary); }
button { width: 100%; padding: 6px; border-radius: 6px; font: inherit; font-weight: 550; color: var(--accent); background: transparent; border: 1px solid transparent; cursor: pointer; }
button.review { color: light-dark(#8b4c00, #ffc779); }
button:hover { background: var(--surface-subtle); }
button[aria-pressed=true] { background: var(--accent-soft); border-color: currentColor; }
button span, .compact-select { display: none; }
.missing { font-size: 12px; color: var(--secondary); }
.matrix-result { background: var(--surface-subtle); padding: 12px 14px; margin-top: 9px; border-radius: 8px; }
.matrix-result p { margin: 4px 0 0; }
.note { color: var(--secondary); }
@container matrix (max-width: 525px) {
  .compact-select { display: grid; gap: 6px; margin-bottom: 8px; }
  .compact-select select { min-width: 0; max-width: 100%; min-height: 44px; font-size: 16px; }
  table, tbody, td, button span { display: block; }
  thead, tbody tr:not(.current), tbody th { display: none; }
  .current { display: grid; grid-template-columns: repeat(auto-fit,minmax(min(40%,120px),1fr)); }
  td { border: 0; }
  button { min-height: 50px; }
  button span { font-size: 12px; color: var(--secondary); font-weight: 400; }
}
</style>
