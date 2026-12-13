<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import type { Workspace } from './api'
import { currentPlan, transferApproval, transferBlockers, type TransferPlan } from './inventory-transfer'
import { useWorkspaceTask } from './useWorkspaceTask'
import './automation-center.css'

const props = defineProps<{ workspace: Workspace; jobId: number }>()
const emit = defineEmits<{ sessionExpired: []; close: []; transferred: [] }>()
const { send, busy, run, error, notice } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const endpoint = '/automation/jobs/' + props.jobId + '/customer-node'
const plan = shallowRef<TransferPlan>()
const heading = ref<HTMLElement>()
const confirmed = ref(false)
const approval = shallowRef<ReturnType<typeof transferApproval>>()
const reasons = computed(() => plan.value ? transferBlockers(plan.value) : [])
const owner = computed(() => props.workspace.role === 'owner')
const inputError = ref('')
const complete = ref(false)
const loopback = location.protocol === 'http:' && ['127.0.0.1','[::1]'].includes(location.hostname)
const loopbackFlag = loopback ? ' -allow-insecure-loopback' : ''

function reset() {
  confirmed.value = false
  inputError.value = ''
  approval.value = undefined
}
function preview() {
  if (!owner.value || busy.value || complete.value) return
  reset()
  plan.value = undefined
  return run(async () => {
    const data = await send<TransferPlan>(endpoint, {})
    if (!currentPlan(data, props.jobId)) {
      error.value = '任务编号或状态与预览不一致，请刷新采集任务。'
      return
    }
    plan.value = data
  })
}
async function choose(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  reset()
  const previous = plan.value
  if (!file || !previous) return
  await run(async () => {
    if (file.size <= 512) approval.value = transferApproval(await file.text(), previous)
    if (!approval.value) inputError.value = '请使用客户节点为当前修订生成的确认文件，只能包含修订号、确认标志和新令牌摘要。'
  })
}
function apply() {
  const prepared = plan.value
  const payload = approval.value
  if (!owner.value || busy.value || !confirmed.value || !prepared || !payload ||
      payload.revision !== prepared.revision || reasons.value.length || complete.value) return
  reset()
  plan.value = undefined
  return run(async () => {
    const data = await send<TransferPlan>(endpoint, payload)
    if (data.applied !== true || data.jobId !== props.jobId || data.source !== prepared.source) {
      error.value = '无法确认迁移状态，请先刷新任务列表。'
      return
    }
    complete.value = true
    notice.value = '已迁移到 ' + data.source + '。请在客户侧按原采集间隔启动节点，并在自动化中心核对回执。'
    emit('transferred')
  })
}
onMounted(() => { heading.value?.focus(); void preview() })
</script>

<template>
  <section class="ac-workbench ac-sheet ac-pad ac-stack inventory-transfer" aria-labelledby="transfer-title" :aria-busy="busy">
    <div class="ac-row">
      <h2 id="transfer-title" tabindex="-1" ref="heading">迁移到客户节点 · 任务 #{{ jobId }}</h2>
      <button type="button" class="button button-secondary" :disabled="busy" @click="emit('close')">关闭</button>
    </div>
    <p v-if="busy" role="status">正在核对迁移状态…</p>
    <p v-if="error" class="ac-warning" role="alert">{{ error }} 请核对最新任务状态后重新预览。</p>
    <p v-if="notice" class="message message-success" role="status">{{ notice }}</p>
    <template v-if="plan">
      <p>来源 <code>{{ plan.source }}</code> · 修订 {{ plan.revision }} · 每 {{ plan.intervalMinutes }} 分钟 · 关联控制来源 {{ plan.controlSources }} 个</p>
      <p v-for="reason in reasons" class="ac-warning" :key="reason">{{ reason }}</p>
      <template v-if="!reasons.length">
        <p class="ac-warning">迁移会删除平台托管连接，暂停关联控制来源，无法撤销。历史运行、检查、证据及审计记录保留。</p>
        <p v-if="plan.legacyAutoChecks || plan.legacyAutoReports">清单采集不继承旧检查权限。原有自动检查和报告需重新核实。</p>
        <p>在客户节点配置新的采集令牌、目录密钥与只读凭据，将示例中的 inventory 换成授权范围。核对节点和修订后，选择命令生成的确认文件。</p>
        <pre><code>scarlet-agent -provider postgresql -schema inventory -source {{ plan.source }} -transfer-revision {{ plan.revision }}{{ loopbackFlag }} &gt; transfer.json</code></pre>
        <label class="field">客户侧确认文件<input type="file" accept="application/json,.json" :disabled="busy" @change="choose" /></label>
        <p v-if="inputError" class="ac-warning" role="alert">{{ inputError }}</p>
        <label v-if="approval" class="ac-check"><input type="checkbox" v-model="confirmed" />已核对客户节点、任务编号和修订号，确认删除原托管连接。</label>
      </template>
    </template>
    <div v-if="!complete" class="ac-actions">
      <button class="button button-secondary" type="button" :disabled="busy" @click="preview">重新预览</button>
      <button v-if="plan && !reasons.length" class="button button-danger" type="button" :disabled="!approval || !confirmed || busy" @click="apply">确认迁移</button>
    </div>
  </section>
</template>
<style scoped>
.inventory-transfer { margin-bottom: var(--section-gap); }
.inventory-transfer pre { white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
