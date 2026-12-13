<script setup lang="ts">
import { computed, onMounted, reactive, shallowRef } from 'vue'
import type { Workspace } from './api'
import type { ActivityInput } from './activity'
import { activityFacts, factKeys, isIssuedReference, type ActivityFact } from './activity-declaration'
import { marketName, type MarketCatalog } from './market-review'
import { useWorkspaceTask } from './useWorkspaceTask'
import ResultReference from './ResultReference.vue'

const props = defineProps<{
  workspace: Workspace
  current: Pick<ActivityInput, ActivityFact | 'kind'>
  previous?: ActivityInput
  disabled: boolean
}>()
const emit = defineEmits<{ sessionExpired: []; set: [key: ActivityFact, value: string] }>()
const { read, run, error, busy } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const custom = reactive<Partial<Record<ActivityFact, boolean>>>({})
const regions = shallowRef<Record<string,string>>({})
const crossBorder = computed(() => props.current.kind === 'cross_border')
const ai = computed(() => props.current.kind === 'ai')
const labels = computed(() => ({
  purpose: '处理目的', recipient: ai.value ? '模型服务或供应商' : '接收方',
  region: crossBorder.value ? '出境目的地' : '处理地域',
  retentionPolicy: ai.value ? '留存和训练条款' : '保存安排',
  transferPath: '出境路径', safeguards: '保护措施',
}))
const visible = computed(() => factKeys.filter(key => {
  if (key === 'transferPath') return crossBorder.value || !!props.previous?.transferPath
  if (key === 'safeguards') return props.current.kind !== 'internal' || !!props.previous?.safeguards
  return true
}))
function required(key: ActivityFact) {
  return key === 'purpose' || (crossBorder.value && (key === 'recipient' || key === 'region'))
}
function id(key: ActivityFact) {
  return (props.previous ? 'activity-edit-' : 'activity-') + (key === 'retentionPolicy' ? 'retention' : key === 'transferPath' ? 'transfer' : key)
}
function choose(key: ActivityFact, value: string) {
  custom[key] = value === 'custom'
  emit('set', key, custom[key] ? '' : value)
}
function loadRegions() {
  return run(async () => {
    const catalog = await read<MarketCatalog>('/ai-security/markets')
    const codes = catalog.markets.map(m => m.code).filter(code => /^[A-Z]{2}$/.test(code))
    regions.value = Object.fromEntries(codes.sort().map(code => [code, code + ' · ' + marketName(code)]))
  })
}
onMounted(loadRegions)
</script>

<template>
  <p class="field-hint declaration-tip">选择已核实的事实，无法确认的项目可选“待核实”。仅提交分类代码或客户侧代号，保存后以工作区引用显示。</p>
  <div v-for="key in visible" :key="key" class="field fact-field">
    <label :for="id(key)">{{ labels[key] }}{{ required(key) ? '' : '（可选）' }}</label>
    <select :id="id(key)" :disabled="disabled" :required="required(key)"
      :value="custom[key] ? 'custom' : current[key]" @change="choose(key, ($event.target as HTMLSelectElement).value)">
      <option value="" :disabled="required(key)">{{ required(key) ? '请选择' : '暂不登记' }}</option>
      <option v-if="previous && isIssuedReference(previous[key])" :value="previous[key]">保留现有引用</option>
      <option v-for="(label, code) in key === 'region' ? regions : activityFacts[key]" :key="code" :value="code">{{ label }}</option>
      <option value="unknown">待核实</option>
      <option value="custom">使用客户侧结果代号</option>
    </select>
    <ResultReference v-if="isIssuedReference(current[key])" :value="current[key]" :label="labels[key] + '引用'" />
    <template v-if="key === 'region'">
      <small v-if="busy" role="status">正在读取国家和地区…</small>
      <button v-if="error" type="button" class="button button-secondary" @click="loadRegions">重新读取国家和地区</button>
    </template>
    <label v-if="custom[key]" class="fact-custom">{{ labels[key] }}代号
      <input :value="current[key]" autocomplete="off" spellcheck="false" placeholder="ref- 后接 32 位小写十六进制字符"
        pattern="ref-[a-f0-9]{32}" maxlength="36" :disabled="disabled" required
        @input="emit('set',key,($event.target as HTMLInputElement).value.trim())">
    </label>
  </div>
</template>

<style scoped>
.declaration-tip { grid-column: 1 / -1; margin: 0; }
.fact-field, .fact-custom { display: grid; align-content: start; min-width: 0; gap: 8px; margin: 0; }
.fact-field :is(select,input) { width: 100%; min-width: 0; }
.fact-custom, small { color: var(--secondary); font-size: var(--type-caption); }
</style>
