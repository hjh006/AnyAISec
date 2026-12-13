<script setup lang="ts">
import { ref, watch } from 'vue'
import { teamLabels } from './team-reference'
import { randomReference } from './result-fields'

const props = defineProps<{ id?: string; disabled?: boolean; optional?: boolean; label?: string }>()
const team = defineModel<string>({required: true})
const custom = ref(false)
watch(team, value => {
  if (value) custom.value = !Object.hasOwn(teamLabels, value)
}, {immediate: true})
function change(value: string) {
  custom.value = value === 'ref'
  team.value = custom.value ? 'team-' + randomReference() : value
}
</script>

<template>
  <div class="field team-reference">
    <label>{{ props.label || '责任团队' }}
      <select :id="props.id" :required="!optional" :disabled="disabled" :value="custom ? 'ref' : team"
        @change="change(($event.target as HTMLSelectElement).value)">
        <option value="" :disabled="!optional">{{ optional ? '暂不指定' : '选择团队' }}</option>
        <option v-for="(name,key) in teamLabels" :key="key" :value="key">{{ name }}</option>
        <option value="ref">自定义团队代号</option>
      </select>
    </label>
    <label v-if="custom">团队代号
      <input v-model.trim="team" required autocomplete="off" spellcheck="false" maxlength="37"
        :disabled="disabled" pattern="team-[0-9a-f]{32}" title="team- 后接 32 位小写十六进制字符">
      <small>可替换为已有团队代号。同一团队请沿用同一代号。</small>
    </label>
  </div>
</template>

<style scoped>
.team-reference, .team-reference label { display: grid; gap: 7px; min-width: 0; }
.team-reference :is(select,input) { width: 100%; min-width: 0; }
.team-reference small { font-size: 12px; color: var(--secondary); line-height: 1.55; font-weight: 450; }
</style>
