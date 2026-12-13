<script setup lang="ts">
import { computed, ref } from 'vue'
import { governanceFields, type GovernanceDraft } from './governance-operations'
import {
  channelLabels, incidentChannels, incidentInstant, incidentOwners, incidentReasons,
  incidentRefPattern, incidentTime, industryDecisions,
} from './incident-fields'

defineProps<{ disabled: boolean; scope: string }>()
const draft = defineModel<GovernanceDraft>({required:true})
const channels = computed(() => incidentChannels(draft.value.details.channels))
const extraChannels = computed(() => channels.value.filter(value=>!Object.hasOwn(channelLabels,value)))
const reference = new RegExp('^'+incidentRefPattern+'$')
const formatHint = 'ref: 后接 32 位小写十六进制字符'
const extra = ref('')
const customOwner = ref(!!draft.value.owner && !Object.hasOwn(incidentOwners,draft.value.owner))
const customRule = ref(!!draft.value.details.industryRule && !Object.hasOwn(industryDecisions,String(draft.value.details.industryRule)))
function changeContext(field: 'owner'|'industryRule', value: string) {
  const custom = value === 'custom'
  if (field === 'owner') {
    customOwner.value = custom
    draft.value.owner = custom ? '' : value
  } else {
    customRule.value = custom
    draft.value.details.industryRule = custom ? '' : value
  }
}
defineExpose({pending:computed(() => !!extra.value)})
const selectFields = governanceFields.incident.filter(field=>field.type === 'select')
const dates = [{key:'detectedAt',label:'发现或获知时间',required:true},{key:'responseEndedAt',label:'处置结束时间（可选）',required:false}]

function toggle(channel: string, checked: boolean) {
  if (checked && (channels.value.length >= 20 || channels.value.includes(channel))) return
  draft.value.details.channels = (checked ? [...channels.value,channel] : channels.value.filter(c=>c!==channel)).join('\n')
  if (!checked) for (const row of draft.value.receipts) if (row.system === channel) row.system = ''
}
function add() {
  if (!reference.test(extra.value)) return
  toggle(extra.value,true)
  extra.value = ''
}
</script>

<template>
  <div class="ai-security-body incident-fields">
    <h3>事件归属和适用范围</h3>
    <p class="table-secondary">仅登记判断结果、时间和代号。事件原文、姓名及收件地址保留在客户侧。</p>
    <fieldset class="ai-security-fields" :disabled="disabled">
      <legend class="visually-hidden">事件和适用范围</legend>
      <div class="field">
        <label for="incident-number">事件编号</label>
        <select id="incident-number" :value="draft.title === 'incident' ? 'auto' : 'custom'"
          @change="draft.title = ($event.target as HTMLSelectElement).value === 'auto' ? 'incident' : ''">
          <option value="auto">使用系统编号</option>
          <option value="custom">沿用客户侧事件代号</option>
        </select>
        <label v-if="draft.title !== 'incident'">事件代号
          <input v-model.trim="draft.title" required :pattern="incidentRefPattern" :placeholder="formatHint" :title="formatHint" autocomplete="off" spellcheck="false" maxlength="36">
        </label>
      </div>
      <div class="field">
        <label for="incident-owner">责任团队</label>
        <select id="incident-owner" :value="customOwner ? 'custom' : draft.owner" required
          @change="changeContext('owner', ($event.target as HTMLSelectElement).value)">
          <option value="" disabled>选择责任团队</option>
          <option v-for="(label,code) in incidentOwners" :value="code" :key="code">{{ label }}</option>
          <option value="custom">客户侧团队代号</option>
        </select>
        <label v-if="customOwner">团队代号
          <input v-model.trim="draft.owner" :placeholder="formatHint" :pattern="incidentRefPattern" :title="formatHint" autocomplete="off" spellcheck="false" maxlength="36" required>
        </label>
      </div>
      <label class="field">适用性判断
        <select v-model="draft.applicability" required>
          <option value="unknown">待核定</option><option value="applicable">适用</option><option value="not_applicable">不适用</option>
        </select>
      </label>
      <label class="field">判断依据
        <select v-model="draft.applicabilityReason" required>
          <option value="" disabled>选择判断依据</option>
          <option v-for="(label,code) in incidentReasons" :value="code" :key="code">{{ label }}</option>
        </select>
      </label>
    </fieldset>
  </div>
  <div class="ai-security-body incident-fields">
    <h3>事件事实</h3>
    <p class="table-secondary">关联处理活动 #{{ scope }}。按北京时间登记实际时间，处置尚未结束时可留空结束时间。</p>
    <fieldset class="ai-security-fields" :disabled="disabled">
      <legend class="visually-hidden">事件事实</legend>
      <label v-for="field in selectFields" :key="field.key" class="field">{{ field.label }}
        <select v-model="draft.details[field.key]" required>
          <option v-for="(name, key) in field.options" :key="key" :value="key">{{ name }}</option>
        </select>
      </label>
      <label v-for="field in dates" :key="field.key" class="field">{{ field.label }}
        <input type="datetime-local" step="1" min="2000-01-01T00:00" :required="field.required"
          :value="incidentTime(draft.details[field.key])"
          @change="draft.details[field.key] = incidentInstant(($event.target as HTMLInputElement).value)">
      </label>
      <div class="field field-wide">
        <label for="incident-industry">并行行业报告义务（可选）</label>
        <select id="incident-industry" :value="customRule ? 'custom' : draft.details.industryRule"
          @change="changeContext('industryRule', ($event.target as HTMLSelectElement).value)">
          <option value="">暂未核定</option>
          <option v-for="(name,key) in industryDecisions" :key="key" :value="key">{{ name }}</option>
          <option value="custom">客户侧依据代号</option>
        </select>
        <label v-if="customRule">依据代号
          <input v-model.trim="draft.details.industryRule" :placeholder="formatHint" required :pattern="incidentRefPattern" :title="formatHint" autocomplete="off" spellcheck="false" maxlength="36">
        </label>
      </div>
    </fieldset>
    <fieldset class="incident-channel-picker" :disabled="disabled">
      <legend>已核定的报送渠道（可选）</legend>
      <div class="incident-options">
        <label v-for="(name,key) in channelLabels" :key="key">
          <input type="checkbox" :value="key" :checked="channels.includes(key)" :disabled="channels.length >= 20 && !channels.includes(key)"
            @change="toggle(key,($event.target as HTMLInputElement).checked)">{{ name }}
        </label>
      </div>
      <div v-for="id in extraChannels" :key="id" class="incident-channel">
        <code>{{ id }}</code><button type="button" class="button button-secondary" @click="toggle(id,false)">移除</button>
      </div>
      <details>
        <summary>添加客户侧渠道代号</summary>
        <div class="incident-channel">
          <input v-model.trim="extra" aria-label="客户侧渠道代号" maxlength="36" autocomplete="off" spellcheck="false" :placeholder="formatHint" @keydown.enter.prevent="add">
          <button type="button" class="button button-secondary" :disabled="!reference.test(extra) || channels.includes(extra) || channels.length >= 20" @click="add">添加渠道</button>
        </div>
        <small v-if="extra">请先添加渠道或清空输入，未添加的代号不会提交。</small>
      </details>
    </fieldset>
  </div>
</template>

<style scoped>
.incident-fields :is(div,fieldset,label,select,input) { min-width: 0; }
.incident-fields .ai-security-fields { margin-top: 16px; align-items: start; }
.incident-fields .field { display: grid; gap: 7px; margin: 0; }
.incident-fields .field > label { margin: 0; }
.incident-fields .field :is(input,select) { width: 100%; max-width: 100%; }
.incident-channel-picker { padding: 0; border: 0; margin: 18px 0 0; }
.incident-channel-picker legend { padding: 0; font-size: 14px; font-weight: 620; }
.incident-options { display: grid; grid-template-columns: repeat(auto-fit,minmax(min(168px,100%),1fr)); gap: 8px; margin: 10px 0; }
.incident-options label { display: flex; align-items: center; gap: 8px; border: 1px solid var(--line); border-radius: 10px; padding: 9px 12px; cursor: pointer; min-height: 44px; font-size: 14px; }
.incident-options label:has(:checked) { border-color: var(--accent); background: var(--accent-soft); color: var(--accent); }
.incident-options input { margin: 0; accent-color: var(--accent); width: 16px; height: 16px; }
.incident-channel { display:flex; flex-wrap:wrap; gap:10px; align-items:center; margin-block:10px; }
.incident-channel code, .incident-channel input { flex:1 1 236px; overflow-wrap:anywhere; }
.incident-channel-picker summary { font-size: 14px; color: var(--accent); cursor: pointer; }
</style>
