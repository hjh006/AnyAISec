<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import { ApiError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import { runtimeRiskSeverityLabels, type RuntimeFinding, type RuntimeRisk } from './runtime-findings'
import TeamReference from './TeamReference.vue'
import { isTeamReference, teamLabel } from './team-reference'
import { canManageChecks } from './workflow'

const props = defineProps<{ workspace: Workspace; finding: RuntimeFinding; risk?: RuntimeRisk; overdue: boolean }>()
const emit = defineEmits<{ updated: [risk: RuntimeRisk]; sessionExpired: [] }>()
const edit = ref(false)
const pending = ref(false)
const notice = ref('')
const error = ref('')
const opener = ref<HTMLButtonElement>()
const severity = ref<RuntimeRisk['severity']>('medium')
const team = ref('')
const due = ref('')
const reasons: Record<string,string> = {
  evidence_reviewed: '已复核证据', exposure_confirmed: '已确认暴露', remediation_pending: '待整改', scope_verified: '已核实影响范围',
}
const reason = ref('')
const revision = ref(0)
const active = new AbortController()
onBeforeUnmount(() => active.abort())

function start() {
  revision.value = props.risk?.revision ?? 0
  severity.value = props.risk?.severity ?? 'medium'
  team.value = isTeamReference(props.risk?.ownerTeam) ? props.risk.ownerTeam : ''
  due.value = props.risk?.dueDate ?? ''
  reason.value = ''
  notice.value = ''
  error.value = ''
  edit.value = true
}

function close() {
  edit.value = false
  opener.value?.focus()
}

async function save() {
  if (pending.value || !isTeamReference(team.value) || !Object.hasOwn(reasons, reason.value)) return
  error.value = ''
  pending.value = true
  try {
    const base = workspacePath(props.workspace.slug) + '/api-security/runtime/findings/'
    const result = await request<RuntimeRisk>(base + props.finding.id + '/triage', {
      method: 'PUT',
      body: JSON.stringify({
        revision: revision.value, severity: severity.value,
        ownerTeam: team.value.trim(), dueDate: due.value, reason: reason.value.trim(),
      }),
      signal: active.signal,
    })
    emit('updated', result)
    notice.value = '已保存研判。'
    close()
  } catch (cause) {
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    else if (cause instanceof ApiError && cause.status === 409) error.value = '风险状态或版本已变化。本次草稿已保留，请核对最新状态后重试。'
    else if (!active.signal.aborted) error.value = describeError(cause)
  } finally {
    pending.value = false
  }
}
</script>

<template>
  <div class="runtime-risk">
    <template v-if="risk">
      <div class="runtime-risk-revision"><span class="badge" :class="risk.severity === 'critical' || risk.severity === 'high' ? 'status-critical' : risk.severity === 'medium' ? 'status-needs_work' : 'status-in_review'">{{ runtimeRiskSeverityLabels[risk.severity] || risk.severity || '待定' }}风险</span><span>研判 v{{ risk.revision }}</span></div>
      <span class="api-secondary">{{ teamLabel(risk.ownerTeam) }}</span>
      <span v-if="risk.dueDate" class="api-secondary">
        <span v-if="overdue" class="badge status-critical">已逾期</span> {{ risk.dueDate }}
      </span>
      <details class="runtime-risk-basis">
        <summary>研判依据</summary>
        <p>{{ reasons[risk.reason] || '已记录风险研判' }}</p>
        <p class="api-secondary">{{ risk.updatedBy }} · {{ formatDate(risk.updatedAt) }}</p>
      </details>
    </template>
    <span v-else class="badge status-draft">待研判</span>
    <button v-if="canManageChecks(workspace.role) && finding.checkStatus !== 'verified'" ref="opener" type="button"
            class="button button-secondary runtime-risk-edit" :aria-expanded="edit" @click="edit ? close() : start()">
      {{ risk ? '修改研判' : '风险研判' }}
    </button>
    <p v-if="notice" class="message message-success" role="status">{{ notice }}</p>
    <form v-if="edit" class="runtime-risk-form" @submit.prevent="save">
      <label>风险等级
        <select v-model="severity" :disabled="pending">
          <option v-for="(label, value) in runtimeRiskSeverityLabels" :key="value" :value="value">{{ label }}</option>
        </select>
      </label>
      <TeamReference v-model="team" :disabled="pending" />
      <label>整改期限 <input v-model="due" type="date" min="2000-01-01" max="9999-12-31" :disabled="pending"></label>
      <label>本次研判依据
        <select v-model="reason" required :disabled="pending">
          <option value="" disabled>选择研判依据</option>
          <option v-for="(description, code) in reasons" :key="code" :value="code">{{ description }}</option>
        </select>
      </label>
      <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
      <button type="submit" class="button button-primary" :disabled="pending">保存研判</button>
    </form>
  </div>
</template>

<style scoped>
.runtime-risk { min-width: 0; overflow-wrap: anywhere; font-size: var(--type-caption); line-height: 1.7; }
.runtime-risk-revision { display: flex; justify-content: space-between; align-items: center; gap: 10px; margin: 8px 0; }
.runtime-risk-revision > span { font-size: var(--type-caption); color: var(--secondary); }
.runtime-risk-basis { margin-top: 12px; padding: 12px 14px; background: color-mix(in srgb, var(--surface-subtle) 65%, var(--surface-solid)); border: 1px solid var(--card-border); border-radius: 12px; box-shadow: var(--card-specular); font-size: var(--type-caption); }
.runtime-risk-basis summary { cursor: pointer; font-weight: 600; color: var(--accent); min-height: 28px; transition: color 160ms var(--ease-apple); }
.runtime-risk-basis summary:hover { color: var(--ink); }
.runtime-risk-basis[open] > summary { padding-bottom: 8px; border-bottom: 1px solid var(--line); }
.runtime-risk-basis p { margin-top: 8px; white-space: pre-wrap; }
.runtime-risk-edit { width: 100%; margin-top: 14px; min-height: 38px; }
.runtime-risk-form { display: grid; gap: 12px; margin-top: 16px; padding-top: 16px; border-top: 1px solid var(--line); }
.runtime-risk-form label { display: grid; gap: 6px; font-size: var(--type-caption); font-weight: 600; color: var(--secondary); }
.runtime-risk-form input,
.runtime-risk-form select,
.runtime-risk-form textarea { width: 100%; min-width: 0; }
.runtime-risk-form textarea { min-height: 90px; resize: vertical; }
.runtime-risk-form button { width: 100%; }
</style>
