<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import { isIssuedReference } from './activity-declaration'
import { randomReference } from './result-fields'
import ResultReference from './ResultReference.vue'

const props = defineProps<{
  label: string
  choices?: Record<string,string>
  original?: string
  required?: boolean
  evidence?: boolean
  generate?: boolean
}>()
const value = defineModel<string>({required:true})
const fieldId = useId()
const field = ref<HTMLInputElement>()
const custom = ref(false)
const retained = computed(() => !!props.original && isIssuedReference(props.original))
const placeholder = computed(() => props.evidence ? '客户侧代号或 SHA-256 摘要' : 'ref- 后接 32 位小写十六进制字符')
watch(() => props.original, () => { custom.value = false })
function choose(code: string) {
  custom.value = code === 'custom'
  value.value = custom.value ? '' : code
}
function generateCode() {
  value.value = 'ref-' + randomReference()
  void nextTick(() => field.value?.select())
}
</script>

<template>
  <div class="field network-reference">
    <label v-if="choices || retained">{{ label }}{{ required ? '' : '（可选）' }}
      <select :required="required" :value="custom ? 'custom' : value" @change="choose(($event.target as HTMLSelectElement).value)">
        <option value="" :disabled="required">{{ required ? '请选择' : '暂不登记' }}</option>
        <option v-if="retained" :value="original">保留现有引用</option>
        <option v-for="(title, code) in choices" :key="code" :value="code">{{ title }}</option>
        <option value="custom">填写客户侧代号</option>
      </select>
    </label>
    <ResultReference v-if="retained && value === original" :value="value" :label="label" />
    <template v-if="custom || (!choices && !retained)">
      <label :for="fieldId">{{ label }}{{ custom ? '的代号' : required ? '' : '（可选）' }}</label>
      <span class="reference-entry">
        <input :id="fieldId" ref="field" v-model.trim="value" class="mono" :required="required || custom" spellcheck="false" autocomplete="off"
          :maxlength="evidence ? 64 : 36" :placeholder="placeholder" :title="placeholder"
          :pattern="evidence ? '(?:ref-[a-f0-9]{32}|[a-f0-9]{64})' : 'ref-[a-f0-9]{32}'">
        <button v-if="props.generate && !value" type="button" class="button button-secondary" :aria-label="'生成' + label + '代号'" @click="generateCode">生成</button>
      </span>
    </template>
  </div>
</template>

<style scoped>
.network-reference, .network-reference label { display: grid; gap: 7px; margin: 0; min-width: 0; align-content: start; }
.reference-entry { display: flex; gap: 8px; min-width: 0; }
.reference-entry .button { flex: none; }
.reference-entry input, .network-reference select { min-width: 0; width: 100%; }
</style>
