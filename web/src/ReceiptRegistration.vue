<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import type { Workspace } from './api'
import { matchesPlan, parseRegistration, registrationLimit, slot, type Binding, type IntakePlan, type Setup, type SlotLabels } from './ai-onboarding'
import { useWorkspaceTask } from './useWorkspaceTask'

const props = defineProps<{workspace: Workspace; setup: Setup; labels: SlotLabels}>()
const emit = defineEmits<{sessionExpired: []; saved: [message: string]}>()
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const { busy, run, error, send } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const endpoint = '/ai-security/automation/intake'
const plan = shallowRef<IntakePlan>()
const preview = shallowRef<IntakePlan>()
const bindings = shallowRef<Binding[]>([])
const canLoad = computed(() => props.workspace.role === 'owner' && props.setup.publishedRevision > 0)
function reset() {
  preview.value = undefined
  bindings.value = []
}
function load() {
  if (!canLoad.value) return
  return run(async () => {
    reset()
    const result = await send<IntakePlan>(endpoint, {})
    if (result.publishedRevision !== props.setup.publishedRevision) {
      error.value = '目录版本已变化，请刷新接入进度。'
      return
    }
    plan.value = result
  })
}
function downloadPlan() {
  if (!plan.value) return
  const { publishedRevision, needsBinding, remainingSlots } = plan.value
  const link = document.createElement('a')
  const file = new Blob([JSON.stringify({ publishedRevision, needsBinding, remainingSlots, assignments: [] })], {type: 'application/json'})
  link.href = URL.createObjectURL(file)
  link.download = 'intake-plan.json'
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}
function selectFile(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  const current = plan.value
  if (!file || !current) return
  return run(async () => {
    reset()
    const data = file.size <= registrationLimit && /\.json$/i.test(file.name) ? parseRegistration(await file.text(), current) : undefined
    if (!data) {
      error.value = '文件未发送。请选择当前版本的登记 JSON，只允许待登记应用序号和不重复的凭证摘要，大小不超过 24 KB。'
      return
    }
    bindings.value = data
  })
}
function submit(apply: boolean) {
  const current = plan.value
  if (!current || !canLoad.value || !bindings.value.length || (apply && (!preview.value || !matchesPlan(bindings.value, preview.value, current)))) return
  return run(async () => {
    const data = bindings.value
    preview.value = undefined
    const value = await send<IntakePlan>(endpoint, { publishedRevision: current.publishedRevision, bindings: data, apply })
    if (!matchesPlan(data, value, current)) {
      reset()
      error.value = '登记结果与计划不一致，请刷新进度重新核对。'
      return
    }
    if (apply) {
      reset()
      emit('saved', '登记完成，共核对 ' + value.assignments.length + ' 个应用。请在客户侧启动结果投递并验证真实回执。')
    } else preview.value = value
  })
}
onMounted(load)
</script>

<template>
  <section class="ac-sheet">
    <header class="ac-bar">
      <div><h2>登记客户侧回执来源</h2><p>凭证由客户节点离线生成。只登记应用序号与 SHA-256 摘要。</p></div>
      <a class="ac-link" :href="home + 'ai-security?tab=deploy'">管理来源</a>
    </header>
    <div class="ac-pad ac-stack">
      <p v-if="!setup.publishedRevision">请先完成 AI 目录发布。</p>
      <p v-else-if="busy" role="status">正在核对登记计划…</p>
      <p v-if="error" role="alert" class="message message-error">{{ error }}</p>
      <button v-if="error && !plan" type="button" class="ac-link" :disabled="busy" @click="load">重试</button>
      <template v-if="plan">
        <div class="ac-row"><h3>目录 v{{ plan.publishedRevision }} · {{ plan.needsBinding.length }} 个应用待登记</h3><span class="ac-chip">{{ plan.remainingSlots }} 个可用名额</span></div>
        <p v-if="!plan.needsBinding.length">当前无需新增来源。已登记应用仍需通过实际执行验证上报链路。</p>
        <p v-else-if="!plan.remainingSlots" class="ac-warning">当前工作区没有可用名额。请在来源管理中核对已失效的来源。</p>
        <template v-else>
          <ul class="ac-tags"><li v-for="id in plan.needsBinding" :key="id">{{ slot(labels, 'applications', id) }}</li></ul>
          <h3>1. 在客户侧生成登记文件</h3>
          <p>下载缺项清单后，在客户节点使用权限为 0700 的专用目录运行以下命令。请妥善保管令牌文件。</p>
          <div class="ac-actions"><button class="button button-secondary" type="button" @click="downloadPlan">下载接入计划</button></div>
          <pre class="ac-code"><code>scarlet-ai-security-receipts -registration -token-dir /customer/secrets/receipts &lt; intake-plan.json &gt; registration.json</code></pre>
          <h3>2. 选择登记结果</h3>
          <label class="field">登记文件 registration.json<input type="file" accept=".json,application/json" :disabled="busy" @change="selectFile" /></label>
          <p class="ac-note">文件先在浏览器内校验。请勿选择令牌文件、日志或其他业务数据。</p>
          <div v-if="bindings.length" class="ac-review">
            <div class="ac-row"><h3>{{ preview ? '登记预览' : '待预览' }} · {{ bindings.length }} 个应用</h3><button type="button" class="ac-link" :disabled="busy" @click="reset">清除</button></div>
            <p>{{ bindings.map(b => slot(labels, 'applications', b.application)).join('、') }}</p>
            <p v-if="preview">登记后剩余 {{ preview.remainingSlots }} 个名额。已有来源不会被替换。</p>
            <div class="ac-actions">
              <button type="button" class="button button-primary" :disabled="busy" @click="submit(Boolean(preview))">{{ preview ? '确认登记' : '预览登记' }}</button>
            </div>
          </div>
        </template>
        <div class="ac-actions"><a class="ac-link" :href="home + 'ai-security?tab=evidence'">核对执行回执</a><a class="ac-link" :href="home + 'automation-center?tab=setup&section=gateway'">网关接入</a></div>
      </template>
    </div>
  </section>
</template>
