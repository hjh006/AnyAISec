<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import TeamReference from './TeamReference.vue'
import { isTeamReference } from './team-reference'
import { isSource } from './catalog-results'
import { randomReference } from './result-fields'
import { ApiError, describeError, mutationNeedsReadback, request, workspacePath } from './api'

const props = defineProps<{ workspaceSlug: string }>()
const emit = defineEmits<{ issued: []; sessionExpired: [] }>()

interface IssuedSource {
  source: { id: number; name: string; kind: string }
  token: string
}
interface Profile {
  origin: string
  workspace: string
  sourceId: number
  sourceName: string
  environment: {
    SCARLET_OPERATIONS_TOKEN: string
    SCARLET_ENDPOINT_KEY_HEX: string
    SCARLET_ENDPOINT_SCOPE: string
    SCARLET_ENDPOINT_DEVICE_ID: string
  }
}

const openPanel = ref<HTMLDetailsElement>()
const quantity = ref<number|''>(1)
const deviceNames = ref('')
function generate() {
  if (busy.value || !quantity.value || !Number.isInteger(quantity.value) || quantity.value > 20 || quantity.value < 1) return
  deviceNames.value = Array.from({length: quantity.value}, () => 'source-' + randomReference()).join('\n')
}
const ownerTeam = ref('')
const profiles = ref<Profile[]>([])
const downloaded = ref(new Set<number>())
const busy = ref(false)
const error = ref('')
let pending: AbortController | undefined
let visibilityVersion = 0

const names = computed(() => [...new Set(deviceNames.value.split(/[\r\n,，]+/).map(name => name.trim()).filter(Boolean))])
const supportedOrigin = location.protocol === 'https:' || (
  location.protocol === 'http:' && ['127.0.0.1', 'localhost', '[::1]'].includes(location.hostname)
)
const ready = computed(() => supportedOrigin && names.value.length > 0 && names.value.length <= 20 &&
  names.value.every(isSource) && isTeamReference(ownerTeam.value))

function randomHex(size: number) {
  return Array.from(crypto.getRandomValues(new Uint8Array(size)), byte => byte.toString(16).padStart(2,'0')).join('')
}

function clearProfiles() {
  profiles.value = []
  downloaded.value.clear()
  error.value = ''
}

function panelToggled() {
  if (!openPanel.value?.open) {
    visibilityVersion++
    clearProfiles()
  }
}

async function issue() {
  if (busy.value || !ready.value || profiles.value.length) return
  const controller = new AbortController()
  pending = controller
  const requested = [...names.value]
  const version = visibilityVersion
  busy.value = true
  error.value = ''
  try {
    const result = await request<{ items: IssuedSource[] }>(
      workspacePath(props.workspaceSlug) + '/operations/sources/batch',
      { method: 'POST', body: JSON.stringify({ names: requested, ownerTeam: ownerTeam.value.trim() }), signal: controller.signal },
    )
    if (controller.signal.aborted) return
    emit('issued')
    if (!openPanel.value?.open || version !== visibilityVersion) return
    if (result.items?.length !== requested.length || result.items.some(({ source, token }, i) =>
      source.name !== requested[i] || source.kind !== 'security_events' ||
      !Number.isSafeInteger(source.id) || source.id < 1 || typeof token !== 'string' || !token)) {
      throw new Error('配置回执不完整，请先在来源列表核对已登记设备。')
    }
    profiles.value = result.items.map(({source, token}) => ({
      origin: location.origin, workspace: props.workspaceSlug, sourceId: source.id, sourceName: source.name,
      environment: {
        SCARLET_OPERATIONS_TOKEN: token,
        SCARLET_ENDPOINT_KEY_HEX: randomHex(32),
        SCARLET_ENDPOINT_SCOPE: 'scarlet-endpoint-discovery',
        SCARLET_ENDPOINT_DEVICE_ID: 'device-' + randomHex(16),
      },
    }))
    deviceNames.value = ''
  } catch (cause) {
    if (controller.signal.aborted) return
    if (!openPanel.value?.open || version !== visibilityVersion) {
      if (mutationNeedsReadback(cause)) emit('issued')
      return
    }
    if (cause instanceof ApiError && cause.status === 401) { emit('sessionExpired'); return }
    if (mutationNeedsReadback(cause)) {
      error.value = '批量登记结果尚未确认。请先刷新来源列表，再核对本批设备是否已创建。'
      emit('issued')
    } else error.value = cause instanceof ApiError ? describeError(cause) : cause instanceof Error ? cause.message : describeError(cause)
  } finally {
    if (pending === controller) pending = undefined
    busy.value = false
  }
}

function download(profile: Profile) {
  const url = URL.createObjectURL(new Blob([JSON.stringify(profile, null, 2) + '\n'], {type:'application/json'}))
  const link = document.createElement('a')
  link.href = url
  link.download = 'scarlet-endpoint-' + profile.sourceId + '.json'
  document.body.append(link)
  link.click()
  link.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  downloaded.value.add(profile.sourceId)
}

onBeforeUnmount(() => { pending?.abort(); clearProfiles() })
</script>

<template>
  <details ref="openPanel" class="panel endpoint-bulk-deployment" @toggle="panelToggled">
    <summary>批量登记端侧设备</summary>
    <div class="endpoint-bulk-body">
      <p>每台设备生成独立来源和配置。批量安装时先分发公共软件包，再通过受控渠道将每份配置交给对应的设备用户。</p>
      <p v-if="!supportedOrigin" class="message message-error">请通过可信 HTTPS 控制台生成设备配置。</p>
      <div class="endpoint-bulk-actions">
        <a class="button button-secondary" href="/downloads/scarlet-windows-ai-discovery.zip" download>Windows 安装与 AD 部署包</a>
        <a class="table-link" href="/downloads/windows-discovery-deployment.md" download>AD 部署说明</a>
      </div>
      <form v-if="!profiles.length" class="endpoint-bulk-form" @submit.prevent="issue">
        <TeamReference v-model="ownerTeam" id="endpoint-bulk-team" label="归属团队" :disabled="busy" />
        <div class="endpoint-bulk-actions bulk-generate">
          <label class="field">设备数量
            <input v-model.number="quantity" type="number" min="1" max="20" step="1" :disabled="busy" @keydown.enter.prevent="generate">
          </label>
          <button type="button" class="button button-secondary"
            :disabled="busy || !quantity || !Number.isInteger(quantity) || quantity > 20 || quantity < 1" @click="generate">
            {{ names.length ? '重新生成代号' : '生成代号' }}
          </button>
        </div>
        <label class="field" for="endpoint-bulk-names">设备来源代号
          <textarea id="endpoint-bulk-names" v-model="deviceNames" required rows="4" maxlength="5200" :disabled="busy" spellcheck="false"
                    aria-describedby="endpoint-bulk-name-help" placeholder="按数量生成，或粘贴 source- 开头的客户侧代号"></textarea>
        </label>
        <small id="endpoint-bulk-name-help">设备与代号的对应关系请在本地保存。每行一台，重复代号合并，单批最多 20 台。当前 {{ names.length.toLocaleString('zh-CN') }} 台</small>
        <p v-if="names.length > 20 || names.some(name => !isSource(name))" class="message message-error" role="alert">每批最多 20 台。请使用 source- 加 32 位小写十六进制字符，不能填写原设备名。</p>
        <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
        <div class="endpoint-bulk-actions">
          <button type="submit" class="button button-primary" :disabled="busy || !ready">{{ busy ? '正在登记…' : '生成设备配置' }}</button>
        </div>
      </form>
      <div v-else class="endpoint-bulk-results">
        <h3>设备配置已生成</h3>
        <p>配置含独立凭证，仅在本次页面打开期间可下载。请将每份配置分别交付给对应用户，公共软件共享目录只存安装文件。</p>
        <ul>
          <li v-for="profile in profiles" :key="profile.sourceId">
            <span><strong>{{ profile.sourceName }}</strong><small class="endpoint-bulk-meta">来源 <span class="mono">#{{ profile.sourceId }}</span> <span v-if="downloaded.has(profile.sourceId)" class="badge status-verified">已导出</span></small></span>
            <button type="button" class="button button-secondary" :aria-label="'下载 ' + profile.sourceName + ' 的配置'" @click="download(profile)">下载配置</button>
          </li>
        </ul>
        <button type="button" class="button button-secondary" @click="clearProfiles">清除本批配置</button>
      </div>
    </div>
  </details>
</template>

<style scoped>
.endpoint-bulk-deployment { min-width: 0; }
.endpoint-bulk-deployment summary { cursor: pointer; padding: 13px 16px; min-height: 44px; font-weight: 700; transition: background-color 160ms var(--ease-apple), color 160ms var(--ease-apple); }
.endpoint-bulk-deployment summary:hover { background: color-mix(in srgb, var(--surface-subtle) 52%, transparent); color: var(--accent); }
.endpoint-bulk-deployment[open] > summary { border-bottom: 1px solid var(--line); margin-bottom: 12px; }
.endpoint-bulk-body { padding: 0 16px 16px; display: grid; gap: 12px; }
.endpoint-bulk-body p { color: var(--secondary); margin: 0; overflow-wrap: anywhere; }
.endpoint-bulk-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; }
.endpoint-bulk-form .bulk-generate { align-items: flex-end; }
.bulk-generate .field { max-width: 116px; }
.endpoint-bulk-form, .endpoint-bulk-results { display: grid; gap: 10px; min-width: 0; }
.endpoint-bulk-form .field { display: grid; gap: 6px; margin: 0; }
.endpoint-bulk-form :is(input,textarea) { width: 100%; }
.endpoint-bulk-body small { color: var(--secondary); font-variant-numeric: tabular-nums; }
.endpoint-bulk-meta { display: inline-flex; align-items: center; gap: 8px; flex-wrap: wrap; margin-top: 3px; }
.endpoint-bulk-results h3 { margin: 0; font-size: var(--type-card-title); }
.endpoint-bulk-results ul {
  list-style: none;
  margin: 0;
  padding: 0;
  border: 1px solid var(--card-border);
  border-radius: 12px;
  background: color-mix(in srgb, var(--surface-subtle) 65%, var(--surface-solid));
  box-shadow: var(--card-specular);
  overflow: hidden;
}
.endpoint-bulk-results li {
  display: flex;
  gap: 10px;
  align-items: center;
  justify-content: space-between;
  padding: 10px 14px;
  min-width: 0;
  transition: background-color 150ms var(--ease-apple);
}
.endpoint-bulk-results li:hover { background: var(--accent-soft); }
.endpoint-bulk-results li + li { border-top: 1px solid var(--line); }
.endpoint-bulk-results li span { display: grid; overflow-wrap: anywhere; min-width: 0; }
.endpoint-bulk-results .button { flex: none; }
.endpoint-bulk-results > .button { justify-self: start; }
</style>
