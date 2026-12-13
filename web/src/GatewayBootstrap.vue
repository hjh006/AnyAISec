<script setup lang="ts">
import { computed, reactive, ref, shallowRef, watch } from 'vue'
import type { Workspace } from './api'
import { blockerLabels, gatewayBindings, slot, type Setup, type SlotLabels } from './ai-onboarding'
import { useWorkspaceTask } from './useWorkspaceTask'
import Icon from './Icon.vue'

const props = defineProps<{ workspace: Workspace; setup: Setup; labels: SlotLabels }>()
const emit = defineEmits<{ sessionExpired: []; saved: [message: string] }>()
const { busy, error, send, run } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const choices = reactive<Record<number, number | ''>>(Object.fromEntries(props.setup.applications.map(item => [item.application, item.principal || ''])))
const limits = reactive({ requestsPerMinute: props.setup.requestsPerMinute, tokensPerMinute: props.setup.tokensPerMinute })
const plan = shallowRef<Setup>()
const confirmed = ref(false)
const current = computed(() => plan.value || props.setup)
const canConfigure = computed(() => props.workspace.role === 'owner' && !props.setup.gatewayRevision && props.setup.publishedRevision > 0)
const body = computed(() => ({ publishedRevision: props.setup.publishedRevision, bindings: gatewayBindings(props.setup, choices), ...limits }))
const ready = computed(() => plan.value && !plan.value.applied && !plan.value.gatewayRevision &&
  plan.value.publishedRevision === props.setup.publishedRevision && !plan.value.gatewayBlockers.length &&
  plan.value.applications.length > 0 && plan.value.applications.every(a => a.principal && a.candidates.includes(a.principal)))
function reset() {
  plan.value = undefined
  confirmed.value = false
}
watch(body, reset, { flush: 'sync' })
function submit(apply: boolean) {
  if (!canConfigure.value || (apply && !(ready.value && confirmed.value))) return
  return run(async () => {
    const payload = { ...body.value, apply }
    reset()
    const value = await send<Setup>('/ai-security/automation/gateway', payload)
    if (value.publishedRevision !== props.setup.publishedRevision || value.applied !== apply) {
      error.value = '接入结果与预期不符，请刷新进度并核对网关状态。'
      return
    }
    if (apply) emit('saved', '已创建网关配置 v' + value.gatewayRevision + '。请在客户侧配置环境变量，并核对节点健康与执行回执。')
    else plan.value = value
  })
}
</script>
<template>
  <section class="ac-sheet">
    <header class="ac-bar"><div><h2>首次配置网关</h2><p>根据已发布应用与主体的双向授权生成配置。只限制请求速率和 Token 速率，不计费。</p></div>
      <a class="ac-link" :href="home + 'ai-gateway'">网关管理 <Icon name="arrow" /></a></header>
    <div v-if="setup.gatewayRevision" class="ac-inset"><p>网关已配置为 v{{ setup.gatewayRevision }}，如需更改，请在网关管理中调整。</p></div>
    <p v-else-if="!setup.publishedRevision" class="ac-inset">请先完成 AI 目录发布。</p>
    <form v-else class="ac-form" @submit.prevent="submit(false)">
      <fieldset :disabled="busy || !canConfigure">
        <div class="ac-scroll" tabindex="0" role="region" aria-label="应用与主体绑定">
          <table class="ac-table">
            <thead><tr><th>应用</th><th>模型</th><th>调用主体</th><th>回执</th></tr></thead>
            <tbody>
              <tr v-for="item in setup.applications" :key="item.application">
                <th scope="row">{{ slot(labels, 'applications', item.application) }}</th>
                <td>{{ item.models.map(n => slot(labels, 'models', n)).join('、') || '暂无授权模型' }}</td>
                <td><select v-if="item.candidates.length > 1" v-model="choices[item.application]" :aria-label="'应用 #' + item.application + ' 调用主体'">
                    <option value="">请选择调用主体</option>
                    <option v-for="id in item.candidates" :key="id" :value="id">{{ slot(labels, 'principals', id) }}</option>
                  </select>
                  <span v-else-if="item.principal">{{ slot(labels, 'principals', item.principal) }}<small>唯一授权主体</small></span>
                  <span v-else>缺少授权主体</span>
                </td>
                <td>{{ item.executionObserved ? '已收到执行回执' : item.intakeReady ? '等待执行' : '待登记' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <div class="ac-inset ac-stack">
          <div class="ac-fields">
            <label class="field">每分钟请求数（RPM）<input type="number" min="1" max="1000000" required v-model.number="limits.requestsPerMinute" /></label>
            <label class="field">每分钟 Token 数（TPM）<input type="number" min="1" max="1000000000" required v-model.number="limits.tokensPerMinute" /></label>
          </div>
          <div class="ac-actions"><button type="submit" class="button button-primary">预览网关配置</button>
            <button type="button" class="ac-link" @click="Object.assign(limits, { requestsPerMinute: 60, tokensPerMinute: 60000 })">填入推荐值</button></div>
        </div>
      </fieldset>
    </form>
    <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
    <div v-if="!setup.gatewayRevision" class="ac-inset ac-review">
      <h3 aria-live="polite" aria-atomic="true">{{ plan ? '本次预览' : '当前接入条件' }} · {{ current.gatewayBlockers.length ? current.gatewayBlockers.length + ' 项待处理' : '条件已满足' }}</h3>
      <ul v-if="current.gatewayBlockers.length" class="ac-tags">
        <li v-for="code in current.gatewayBlockers" :key="code">{{ blockerLabels[code] || code }}</li>
      </ul>
      <div v-if="current.gatewayBlockers.length" class="ac-actions">
        <a class="ac-link" :href="home + 'automation-center?tab=setup&section=prepare'">核对证据</a>
        <a class="ac-link" :href="home + 'ai-security?tab=evaluations'">发布复核</a>
      </div>
      <template v-if="current.profiles.length">
        <p>只在客户侧配置以下环境变量。请勿上传模型地址或密钥值。</p>
        <ul class="ac-profile-list"><li v-for="profile in current.profiles" :key="profile.endpointEnv">
          <strong>模型 {{ profile.models.map(n => '#' + n).join('、') }}</strong><code>{{ profile.endpointEnv }}</code><code>{{ profile.keyEnv }}</code>
        </li></ul>
      </template>
      <template v-if="ready">
        <p>将为 {{ current.applications.length }} 个应用创建网关。每个应用限 {{ current.requestsPerMinute }} RPM、{{ current.tokensPerMinute }} TPM。</p>
        <label class="ac-check"><input type="checkbox" v-model="confirmed" :disabled="busy" />已核对调用主体、限流与客户侧通道，确认启用新网关。</label>
        <button type="button" class="button button-primary" :disabled="busy || !confirmed" @click="submit(true)">创建并启用网关</button>
      </template>
    </div>
  </section>
</template>
