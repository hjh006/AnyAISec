<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { ApiError, describeError, request, workspacePath, type Workspace } from './api'
import { activeProfile, type AIProfile, type EngineState } from './classification-recognition'
import ClassificationDialog from './ClassificationDialog.vue'
import Icon from './Icon.vue'

const props = defineProps<{ workspace: Workspace; initial?: EngineState }>()
const emit = defineEmits<{ sessionExpired: []; selectAsset: []; updated: [state: EngineState] }>()
const base = workspacePath(props.workspace.slug) + '/classification'
const active = new AbortController()
const owner = computed(() => props.workspace.role === 'owner')
const state = ref<EngineState | undefined>(props.initial)
const current = computed(() => activeProfile(state.value))
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const notice = ref('')
function failed(cause: unknown) {
  if (active.signal.aborted) return
  if (cause instanceof ApiError && cause.status === 401) { emit('sessionExpired'); return }
  error.value = describeError(cause)
}
async function load() {
  if (loading.value) return false
  loading.value = true; error.value = ''
  try {
    state.value = await request<EngineState>(base + '/engine', { signal: active.signal })
    emit('updated', state.value)
    return true
  } catch (cause) { failed(cause); return false }
  finally { loading.value = false }
}
async function setDefault(profile?: AIProfile) {
  if (!state.value || !owner.value || busy.value) return
  busy.value = true; error.value = ''; notice.value = ''
  try {
    await request(base + '/engine', { method: 'PUT', signal: active.signal, body: JSON.stringify({
      mode: profile ? 'hybrid' : 'local', defaultProfileId: profile?.id ?? null, revision: state.value.settings.revision,
    }) })
    if (await load()) notice.value = profile ? '已开启 AI 增强。请在资产台账中选择范围，预览后生成建议。' : '已关闭 AI 增强，内置策略继续运行。'
  } catch (cause) { failed(cause) }
  finally { busy.value = false }
}

const profileForm = ref(false)
const editingProfile = ref<AIProfile>()
const profileDraft = reactive({ name: '', baseUrl: '', protocol: 'chat_completions' as 'chat_completions' | 'responses', model: '', enabled: true, allowMetadata: false })
const apiKey = ref('')
const clearApiKey = ref(false)
const models = ref<string[]>([])
const testedProfileId = ref<number>()
const editorModels = computed(() => editingProfile.value?.id === testedProfileId.value ? models.value : [])
const profileConflict = ref(false)
const changedKeyDestination = computed(() => !!editingProfile.value?.hasApiKey && profileDraft.baseUrl.trim() !== editingProfile.value.baseUrl && !apiKey.value.trim() && !clearApiKey.value)
function editProfile(profile?: AIProfile) {
  if (!owner.value || busy.value) return
  editingProfile.value = profile
  Object.assign(profileDraft, profile ? { name: profile.name, baseUrl: profile.baseUrl, protocol: profile.protocol, model: profile.model, enabled: profile.enabled, allowMetadata: profile.allowMetadata } : { name: '', baseUrl: '', protocol: 'chat_completions', model: '', enabled: true, allowMetadata: false })
  apiKey.value = ''; clearApiKey.value = false; profileConflict.value = false
  profileForm.value = true; error.value = ''; notice.value = ''
}
function closeProfile() { apiKey.value = ''; clearApiKey.value = false; profileForm.value = false }
watch(clearApiKey, value => { if (value) apiKey.value = '' })
watch(owner, value => { if (!value) closeProfile() })
async function saveProfile() {
  if (!owner.value || busy.value || changedKeyDestination.value || profileConflict.value) return
  busy.value = true; error.value = ''; notice.value = ''
  try {
    const profile = editingProfile.value
    await request(base + '/ai/profiles' + (profile ? '/' + profile.id : ''), { method: profile ? 'PUT' : 'POST', signal: active.signal, body: JSON.stringify({ ...profileDraft, name: profileDraft.name.trim(), baseUrl: profileDraft.baseUrl.trim(), model: profileDraft.model.trim(), ...(profile ? { revision: profile.revision } : {}), ...(apiKey.value ? { apiKey: apiKey.value } : {}), ...(clearApiKey.value ? { clearApiKey: true } : {}) }) })
    closeProfile(); models.value = []; testedProfileId.value = undefined; await load(); notice.value = '模型配置已保存。'
  } catch (cause) { profileConflict.value = cause instanceof ApiError && cause.status === 409; failed(cause) }
  finally { apiKey.value = ''; busy.value = false }
}
async function reloadProfile() {
  const id = editingProfile.value?.id
  if (!await load()) return
  const profile = state.value?.profiles.find(item => item.id === id)
  if (profile) editProfile(profile)
}
async function testProfile(profile: AIProfile) {
  if (!owner.value || busy.value) return
  busy.value = true; error.value = ''; notice.value = ''; models.value = []; testedProfileId.value = profile.id
  try {
    const result = await request<{ models: string[] }>(base + '/ai/profiles/' + profile.id + '/test', { method: 'POST', signal: active.signal })
    models.value = result.models ?? []
    notice.value = models.value.length ? `连接成功，读取到 ${models.value.length} 个模型标识。` : '连接成功，服务未返回模型列表，可手动填写模型标识。'
  } catch (cause) { failed(cause) }
  finally { busy.value = false }
}

onMounted(load)
onBeforeUnmount(() => { apiKey.value = ''; active.abort() })
</script>

<template>
  <section class="cl-engine" :aria-busy="loading || busy" aria-label="AI 增强">
    <p v-if="!profileForm && error" class="message message-error" role="alert">
      {{ error }} <button v-if="!busy && !loading" type="button" class="cl-link" @click="load">重新读取</button>
    </p>
    <p v-if="notice && !error" class="message message-success" role="status">{{ notice }}</p>
    <p v-if="loading && !state" class="empty-state" role="status">正在读取模型配置…</p>
    <template v-if="state">
      <div class="cl-surface">
        <div class="cl-section-heading">
          <div>
            <h2>{{ current ? 'AI 增强已开启' : '仅使用本地识别' }}</h2>
            <p>{{ current ? '默认使用 ' + current.name + '。每次调用前都需在台账中确认范围。' : '可接入兼容 OpenAI 协议的模型，为证据不足的资产补充建议。' }}</p>
          </div>
          <div class="cl-actions">
            <button v-if="owner && state.settings.mode === 'hybrid'" class="button button-secondary" :disabled="busy || loading" @click="setDefault()">关闭 AI 增强</button>
            <button v-if="owner" class="button button-primary" type="button" :disabled="busy || loading || state.profiles.length >= 50" @click="editProfile()"><Icon name="plus"/>接入模型</button>
          </div>
        </div>
        <p v-if="owner && !state.encryptionReady" class="cl-warning">服务端未配置密钥加密。当前仅可接入无需密钥的服务。</p>
        <div v-if="!state.profiles.length" class="cl-engine-empty">
          <Icon name="ai"/>
          <div><strong>尚未接入模型</strong><p>{{ owner ? '保存 HTTPS 地址和模型标识，授权发送匿名特征后，设为默认即可启用。' : '工作区负责人可在此添加模型。' }}</p></div>
        </div>
        <div v-for="profile in state.profiles" :key="profile.id" class="cl-model">
          <div>
            <strong>{{ profile.name }}</strong>
            <span v-if="current?.id === profile.id" class="cl-auto">默认模型</span>
            <span v-else-if="!profile.enabled">已停用</span>
            <span v-else-if="!profile.allowMetadata">未授权发送</span>
            <span v-else>可选用</span>
            <p>{{ profile.model }} · {{ profile.protocol === 'responses' ? 'Responses' : 'Chat Completions' }} · {{ profile.hasApiKey ? '已保存密钥' : '未配置密钥' }}</p>
            <small>{{ profile.baseUrl }}</small>
          </div>
          <div v-if="owner" class="cl-actions">
            <button v-if="profile.enabled && profile.allowMetadata && current?.id !== profile.id"
                    class="button button-secondary" :disabled="busy || loading" @click="setDefault(profile)">{{ current ? '设为默认' : '设为默认并启用' }}</button>
            <button type="button" class="cl-link" :disabled="busy || loading" @click="testProfile(profile)">测试连接</button>
            <button type="button" class="cl-link" :disabled="busy || loading" @click="editProfile(profile)">编辑</button>
          </div>
          <details v-if="testedProfileId === profile.id && models.length">
            <summary>查看返回的 {{ models.length }} 个模型标识</summary><p>{{ models.join('、') }}</p>
          </details>
        </div>
      </div>

      <section class="cl-surface cl-steps">
        <div class="cl-section-heading">
          <div><h2>如何使用 AI 建议</h2><p>开启后，自动采集依然只运行本地策略。</p></div>
          <button type="button" class="cl-link" @click="emit('selectAsset')">前往资产台账 <Icon name="arrow"/></button>
        </div>
        <ol>
          <li><strong>选定资产</strong><p>打开“复核建议”，优先补充本地未能判断的项目。</p></li>
          <li><strong>核对发送内容</strong><p>仅发送对象类型、字段序号、固定标签和命中频率区间。原值、名称、注释与系统名留在本地。</p></li>
          <li><strong>逐项采用</strong><p>对照本地线索和模型建议，确认后写入分类版本。法定类别需另行认定。</p></li>
        </ol>
      </section>

      <ClassificationDialog v-if="profileForm && owner" :title="editingProfile ? '编辑模型' : '接入模型'"
         subtitle="保存配置后，可测试连接并选择默认模型。" :busy="busy || loading" @close="closeProfile">
        <form id="cl-model-form" class="cl-fields" @submit.prevent="saveProfile">
          <label>配置名称<input v-model="profileDraft.name" required maxlength="80" autocomplete="off" placeholder="例如，企业内部推理服务" :disabled="busy"/></label>
          <label>兼容协议<select v-model="profileDraft.protocol" :disabled="busy">
            <option value="chat_completions">Chat Completions</option>
            <option value="responses">Responses</option>
          </select></label>
          <label class="cl-full">HTTPS 基础地址<input v-model="profileDraft.baseUrl" type="url" required pattern="https://.*" maxlength="2048" autocomplete="off" spellcheck="false" :disabled="busy" placeholder="https://api.example.com/v1"/>
            <small>填写 API 根路径。测试连接只读取模型列表，服务地址需符合部署环境的访问限制。</small>
          </label>
          <label>模型标识<input v-model="profileDraft.model" required maxlength="160" list="classification-profile-models" autocomplete="off" spellcheck="false" :disabled="busy" placeholder="填写模型 ID"/>
            <datalist id="classification-profile-models"><option v-for="model in editorModels" :key="model" :value="model"/></datalist>
          </label>
          <label>API 密钥<input v-model="apiKey" type="password" autocomplete="new-password" autocapitalize="off" spellcheck="false" :disabled="busy || clearApiKey || !state.encryptionReady"
                 :placeholder="!state.encryptionReady ? '服务端未配置加密' : editingProfile?.hasApiKey ? '留空保留已有密钥' : '按需填写，保存后不回显'"/></label>
          <label v-if="editingProfile?.hasApiKey" class="cl-check cl-full"><input v-model="clearApiKey" type="checkbox" :disabled="busy"/>清除已保存密钥</label>
          <p v-if="changedKeyDestination" class="cl-warning cl-full" role="alert">地址已更改。请填写新密钥或明确清除旧密钥。</p>
          <label class="cl-check cl-full"><input v-model="profileDraft.enabled" type="checkbox" :disabled="busy"/>启用此配置</label>
          <label class="cl-check cl-full"><input v-model="profileDraft.allowMetadata" type="checkbox" :disabled="busy"/>允许将所选资产的匿名特征发送给该服务</label>
          <p v-if="editingProfile && current?.id === editingProfile.id && (!profileDraft.enabled || !profileDraft.allowMetadata)" class="cl-warning cl-full">停用默认模型或撤回授权后，工作区将切回本地识别。</p>
          <p v-if="error" class="message message-error cl-full" role="alert">{{ error }}</p>
        </form>
        <template #footer>
          <button type="button" class="button button-secondary" :disabled="busy || loading" @click="closeProfile">取消</button>
          <button v-if="profileConflict" class="button button-secondary" type="button" :disabled="busy || loading" @click="reloadProfile">重新读取并替换草稿</button>
          <button form="cl-model-form" class="button button-primary" :disabled="busy || loading || changedKeyDestination || profileConflict">{{ busy ? '保存中…' : '保存模型配置' }}</button>
        </template>
      </ClassificationDialog>
    </template>
  </section>
</template>
