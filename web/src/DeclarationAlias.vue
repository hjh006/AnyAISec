<script setup lang="ts">
import { ref } from 'vue'
import { randomReference } from './result-fields'
const props = defineProps<{ id: string; prefix: 'activity' | 'asset'; label: string; disabled: boolean }>()
const alias = defineModel<string>({required:true})
const custom = ref(false)
function choose(value: string) {
  custom.value = value === 'custom'
  alias.value = custom.value ? '' : props.prefix + '-' + randomReference()
}
</script>

<template>
  <div class="field declaration-alias">
    <label :for="id">{{ label }}</label>
    <select :id="id" :value="custom ? 'custom' : 'automatic'" :disabled="disabled" @change="choose(($event.target as HTMLSelectElement).value)">
      <option value="automatic">自动生成随机代号</option>
      <option value="custom">沿用客户侧代号</option>
    </select>
    <label v-if="custom" class="alias-field">客户侧{{ label }}
      <input v-model.trim="alias" required :disabled="disabled" class="mono" autocomplete="off" spellcheck="false"
        :maxlength="prefix.length + 33" :pattern="prefix + '-[a-f0-9]{32}'" :title="prefix + '- 后接 32 位小写十六进制字符'"
        :placeholder="prefix + '- 后接 32 位小写十六进制字符'">
    </label>
  </div>
</template>

<style scoped>
.declaration-alias > label { margin-block: 0; }
.declaration-alias, .alias-field { display: grid; gap: 7px; min-width: 0; align-content: start; margin: 0; }
.declaration-alias :is(select,input) { width: 100%; min-width: 0; }
.alias-field { font-size: 13px; color: var(--secondary); }
</style>
