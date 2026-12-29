<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { ApiError, InputError, describeError, formatDate, mutationNeedsReadback, request, workspacePath, type Workspace } from './api'
import type { OperationsSource } from './security-operations'
import { channelLabels, type AIDRChannel } from './aidr'
import { randomReference } from './result-fields'
import { isTeamReference, teamLabel } from './team-reference'
import TeamReference from './TeamReference.vue'
import DefenseDialog from './DefenseDialog.vue'
import Icon from './Icon.vue'

const props = defineProps<{ workspace: Workspace; asOf: string; canConfigure: boolean }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const path = workspacePath(props.workspace.slug) + '/operations/sources'
const endpoint = location.origin + '/api/v1/aidr/signals'
const list = shallowRef<OperationsSource[]>([])
const busy = ref(false)
const listError = ref('')
const issueError = ref('')
const dialog = ref<'create' | 'token' | 'revoke' | ''>('')
const channel = ref<AIDRChannel>('endpoint')
const team = ref('')
const name = ref('')
const issued = ref('')
const reveal = ref(false)
const info = ref('')
const uncertain = ref('')
const revoke = shallowRef<OperationsSource>()
const os = ref('darwin')
const arch = ref('arm64')
const osNames = { darwin: 'macOS', windows: 'Windows', linux: 'Linux' }
const packageUrl = computed(() => '/downloads/aidr-collector-' + os.value + '-' + arch.value + '.tar.gz')
const signalName = (s: OperationsSource) => channelLabels[s.scope?.source as AIDRChannel] || '待核对'
const controller = new AbortController()
const signal = controller.signal
let timer = 0
function dismiss() {
  window.clearTimeout(timer)
  issued.value = issueError.value = info.value = dialog.value = ''
  reveal.value = false
  revoke.value = undefined
}
function create() {
  name.value = 'source-' + randomReference()
  team.value = ''
  dialog.value = 'create'
}
function failure(cause: unknown) {
  if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
  return describeError(cause)
}
async function refresh() {
  try {
    const res = await request<{items: OperationsSource[]}>(path, { signal, cache: 'no-store' })
    if (signal.aborted) return
    if (!Array.isArray(res?.items)) throw new InputError('来源列表不完整，请重试。')
    list.value = res.items.filter(s => s.kind === 'aidr')
    listError.value = ''
  } catch (e) { if (!signal.aborted) listError.value = failure(e) }
}
async function load() {
  if (busy.value) return
  busy.value = true
  try { await refresh() } finally { busy.value = false }
}
async function submit() {
  if (busy.value || !props.canConfigure || uncertain.value || !isTeamReference(team.value) || dialog.value !== 'create') return
  const body = { name: name.value, kind: 'aidr', ownerTeam: team.value, signalChannel: channel.value }
  busy.value = true
  issueError.value = ''
  try {
    const res = await request<{ source: OperationsSource; token: string }>(path, { method: 'POST', body: JSON.stringify(body), signal })
    if (signal.aborted) return
    if (!res?.token || res.source?.kind !== 'aidr' || res.source.name !== body.name ||
        res.source.scope?.source !== body.signalChannel || res.source.ownerTeam !== body.ownerTeam) {
      throw new InputError('签发结果与请求范围不一致。')
    }
    issued.value = res.token
    dialog.value = 'token'
    timer = window.setTimeout(dismiss, 60000)
    await refresh()
  } catch (e) {
    if (signal.aborted) return
    if (mutationNeedsReadback(e, true)) {
      uncertain.value = body.name
      dismiss()
      await refresh()
    } else issueError.value = failure(e)
  } finally { busy.value = false }
}
async function revokeToken() {
  const source = revoke.value
  if (busy.value || !props.canConfigure || !source || source.revokedAt || !list.value.includes(source)) return
  busy.value = true
  try {
    await request(path + '/' + source.id, { method: 'DELETE', signal })
    dismiss()
    await refresh()
  } catch (e) {
    if (!signal.aborted) issueError.value = failure(e) + ' 请关闭窗口并刷新，确认当前授权状态。'
  } finally { busy.value = false }
}
async function copy() {
  try {
    await navigator.clipboard.writeText(issued.value)
    info.value = '已复制，请妥善保管并及时清理剪贴板。'
  } catch { info.value = '无法访问剪贴板，请临时显示后手动复制。' }
}
watch(() => props.asOf, load, { immediate: true })
onBeforeUnmount(() => { controller.abort(); dismiss() })
</script>

<template>
  <div class="ad-columns">
    <section class="ad-panel tw-ledger">
      <div class="ad-panel-head">
        <div><h2>信号来源</h2><p>每个令牌只授权一种通道。授权后请用来源编号确认事件已到达。</p></div>
        <button v-if="canConfigure" class="ad-button ad-primary" :disabled="busy || !!listError || !!uncertain" @click="create"><Icon name="plus"/>新增来源</button>
      </div>
      <div v-if="listError" class="ad-banner" role="alert">{{ listError }} <button class="ad-link" :disabled="busy" @click="load">重新读取</button></div>
      <div v-if="uncertain" role="alert" class="ad-banner">
        <span>签发结果待核对。请确认 {{ uncertain }} 是否已登记。无法取回令牌时请先撤销对应授权。</span>
        <button class="ad-link" :disabled="busy || !!listError || list.some(s => s.name === uncertain && !s.revokedAt)" @click="uncertain = ''">已核对来源</button>
      </div>
      <div v-if="!canConfigure" class="ad-note">当前只读，工作区负责人可以签发或撤销令牌。</div>
      <div v-if="!list.length && !listError" class="ad-empty" role="status">
        <Icon name="integrations"/><strong>{{ busy ? '正在读取来源…' : '尚未登记 AIDR 来源' }}</strong>
        <p>终端、EDR、XDR、SIEM 和身份系统可分别接入。已启用的 AI 网关自动纳入观测，无需在此重复登记。</p>
      </div>
      <div v-else-if="list.length" class="tw-rows" role="region" tabindex="0" aria-label="AIDR 来源授权">
        <article v-for="s in list" :key="s.id" class="tw-source">
          <div class="ad-between">
            <strong>#{{ s.id }} · {{ signalName(s) }}</strong>
            <span class="ad-dot" :data-tone="s.revokedAt ? 'warn' : 'normal'">{{ s.revokedAt ? '已撤销' : '已授权' }}</span>
          </div>
          <small class="mono">{{ s.name }}</small>
          <small>{{ teamLabel(s.ownerTeam) }} · 创建于 {{ formatDate(s.createdAt) }}</small>
          <div class="ad-between">
            <span>{{ s.lastSeen ? '最近接收 ' + formatDate(s.lastSeen,true) : '尚未收到事件' }}</span>
            <button v-if="canConfigure && !s.revokedAt" class="ad-link ad-destructive" :disabled="busy || !!listError" @click="revoke = s; dialog = 'revoke'">撤销令牌</button>
          </div>
        </article>
      </div>
      <div class="ad-pager"><small>从最近 100 项集成来源中筛选，优先保留有效授权。</small><button class="ad-link" :disabled="busy" @click="load">刷新来源</button></div>
    </section>
    <aside class="ad-panel ad-padded tw-distribution">
      <h2>部署采集器</h2>
      <p>使用 AIDR 专用令牌上报事件。受管浏览器还需安装扩展和本机配套程序。</p>
      <code>{{ endpoint }}</code>
      <div class="ad-form">
        <label>操作系统<select v-model="os"><option v-for="(label,key) in osNames" :key="key" :value="key">{{ label }}</option></select></label>
        <label>处理器架构<select v-model="arch"><option value="arm64">ARM64</option><option value="amd64">x86-64</option></select></label>
        <a class="ad-button" :href="packageUrl" download><Icon name="download"/>下载 AIDR 采集器</a>
      </div>
      <div class="ad-block">
        <a class="ad-link" href="/downloads/aidr-signals.md" download>部署与接入手册 <Icon name="download"/></a>
        <a class="ad-link" href="/downloads/aidr-collector-sha256.txt" download>SHA-256 校验清单 <Icon name="download"/></a>
      </div>
      <small>下载文件由发布镜像提供。采集器仅报告已支持的进程、受管表单活动或上游告警。进程出现不代表已经发出 AI 请求。</small>
    </aside>
  </div>
  <DefenseDialog v-if="dialog" :busy="busy" :title="dialog === 'create' ? '新增 AIDR 来源' : dialog === 'revoke' ? '撤销来源令牌' : '保存来源令牌'" @close="dismiss">
    <div v-if="issueError" role="alert" class="ad-banner">{{ issueError }}</div>
    <form v-if="dialog === 'create'" id="tw-create" class="ad-form" @submit.prevent="submit">
      <label>上报通道
        <select v-model="channel" :disabled="busy">
          <option v-for="(label,key) in channelLabels" :key="key" :value="key">{{ label }}</option>
        </select>
      </label>
      <TeamReference v-model="team" id="tw-team" :disabled="busy"/>
      <label>来源代号<input readonly class="mono" :value="name"/></label>
      <p>该令牌仅用于此通道的信号上报。签发后请立即保存。</p>
    </form>
    <template v-else-if="dialog === 'token'">
      <p>{{ channelLabels[channel] }} · {{ name }}</p>
      <p>仅本次显示。60 秒后或离开本页会清除显示，令牌仍然有效。</p>
      <label>来源令牌<input readonly spellcheck="false" autocomplete="off" :type="reveal ? 'text' : 'password'" :value="issued" @focus="($event.target as HTMLInputElement).select()"/></label>
      <div class="ad-actions">
        <button class="ad-button" @click="reveal = !reveal">{{ reveal ? '遮挡令牌' : '临时显示' }}</button>
        <button class="ad-button" @click="copy">复制令牌</button>
      </div>
      <p v-if="info" role="status">{{ info }}</p>
    </template>
    <template v-else-if="revoke">
      <strong>来源 #{{ revoke.id }} · {{ signalName(revoke) }}</strong><code>{{ revoke.name }}</code>
      <p>撤销后，此令牌立即停止接收新事件。恢复接入需要重新签发并更新采集器。</p>
    </template>
    <template #footer>
      <button class="ad-button" :disabled="busy" @click="dismiss">{{ dialog === 'token' ? '已保存，关闭显示' : '取消' }}</button>
      <button v-if="dialog === 'create'" class="ad-button ad-primary" form="tw-create" type="submit" :disabled="busy || !canConfigure || !isTeamReference(team)">创建并签发令牌</button>
      <button v-if="dialog === 'revoke'" class="ad-button ad-danger" :disabled="busy || !canConfigure" @click="revokeToken">确认撤销</button>
    </template>
  </DefenseDialog>
</template>
