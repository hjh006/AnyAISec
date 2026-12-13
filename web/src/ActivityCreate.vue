<script setup lang="ts">
import DeclarationAlias from './DeclarationAlias.vue'
import ActivityFacts from './ActivityFacts.vue'
import { activityDeclaration } from './activity-declaration'
import { randomReference } from './result-fields'
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { activityKindLabels, type Activity, type ActivityKind } from './activity'
import { ApiError, describeError, request, workspacePath, type Asset, type AssetPage, type Workspace } from './api'
import { canManageChecks } from './workflow'
import Icon from './Icon.vue'
import ScenarioDataPanel from './ScenarioDataPanel.vue'
import { useScenarioContext } from './scenario-context'

const props = defineProps<{ workspace: Workspace; initialKind?: string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const apiUrl = workspacePath(props.workspace.slug)
const home = `#/${encodeURIComponent(props.workspace.slug)}`
const { context, href, setScope } = useScenarioContext(props.workspace.slug)
const requestedKind = props.initialKind && Object.hasOwn(activityKindLabels, props.initialKind) ? props.initialKind as ActivityKind : undefined
const pageUrl = computed(() => href(requestedKind ? `activities?kind=${requestedKind}` : 'activities'))
const materialsScene = computed(() => ['personal', 'domestic', 'crossborder'].includes(context.value.scene))
const assets = ref<Asset[]>([])
const cursor = ref<number | null>(null)
const loading = ref(true)
const saving = ref(false)
const loadError = ref('')
const formError = ref('')
const active = new AbortController()
let loadSequence = 0
const draft = reactive({
  assetId: context.value.assetId,
  name: 'activity-' + randomReference(),
  kind: requestedKind ?? (context.value.scene === 'ai' ? 'ai' : context.value.scene === 'crossborder' ? 'cross_border' : 'internal'),
  purpose: '',
  recipient: '',
  region: '',
  retentionPolicy: '',
  transferPath: '',
  safeguards: '',
})
const selectedAsset = computed(() => assets.value.find(asset => String(asset.id) === draft.assetId))


function focusField(id: string) { const field=document.getElementById(id); field?.scrollIntoView({block:'center',behavior:'auto'}); field?.focus({preventScroll:true}) }

function errorText(error: unknown) {
  if (active.signal.aborted) return ''
  if (error instanceof ApiError && error.status === 401) {
    emit('sessionExpired')
    return ''
  }
  return describeError(error)
}

async function load(append = false) {
  if (!canManageChecks(props.workspace.role)) {
    loading.value = false
    return
  }
  const sequence = ++loadSequence
  const selectedID = draft.assetId
  loading.value = true
  loadError.value = ''
  const query = append && cursor.value !== null ? '?after=' + cursor.value : ''
  try {
    const page = await request<AssetPage>(apiUrl + '/assets' + query, { signal: active.signal })
    if (active.signal.aborted || sequence !== loadSequence) return
    assets.value = append ? [...assets.value, ...page.items] : page.items
    cursor.value = page.nextCursor
    if (draft.assetId && !assets.value.some(asset => String(asset.id) === draft.assetId)) {
      const selected = await request<{ asset: Asset }>(apiUrl + '/classification/assets/' + encodeURIComponent(draft.assetId), { signal: active.signal })
      if (sequence !== loadSequence || selectedID !== draft.assetId) return
      assets.value.push(selected.asset)
    }
  } catch (error) {
    if (sequence === loadSequence) loadError.value = errorText(error)
  } finally {
    if (sequence === loadSequence) loading.value = false
  }
}

async function createActivity() {
  if (saving.value || loading.value || !canManageChecks(props.workspace.role)) return
  if (!selectedAsset.value) { formError.value = '请核对本工作区已读取的关联资产。'; return }
  const input = activityDeclaration({...draft, assetId:Number(draft.assetId)})
  if (!input) { formError.value = '请核对活动代号和必填选项，填写客户侧生成的结果代号。'; return }
  saving.value = true
  formError.value = ''
  try {
    const activity = await request<Activity>(apiUrl + '/activities', {
      method: 'POST',
      body: JSON.stringify(input), signal: active.signal,
    })
    if (!active.signal.aborted) window.location.hash = href('activities/' + activity.id, { assetId: String(activity.assetId), activityId: String(activity.id) })
  } catch (error) {
    formError.value = errorText(error)
  } finally {
    saving.value = false
  }
}

watch(() => context.value.assetId, value => { if (value !== draft.assetId) { draft.assetId = value; void load() } })
function selectAsset() { setScope({ assetId: draft.assetId, activityId: '' }) }
onMounted(() => { void load() })
onBeforeUnmount(() => active.abort())
</script>

<template>
  <a class="back-link" :href="pageUrl"><Icon name="back" />返回处理活动</a>
  <header class="page-header">
    <div><p class="eyebrow">AI 数据安全</p><h1>新建处理活动</h1><p>关联一项资产，选择处理目的和数据流向。签发后的活动引用可用于检查和复评。</p></div>
  </header>
  <ScenarioDataPanel v-if="materialsScene && draft.assetId" :workspace="workspace" :asset-id="draft.assetId" activity-id="" compact @session-expired="emit('sessionExpired')" />
  <p v-if="!canManageChecks(workspace.role)" class="message message-warning" role="alert">当前账号无权登记活动。</p>
  <p v-else-if="loading && !assets.length" class="message" role="status">正在读取数据资产…</p>
  <div v-else-if="loadError && !assets.length" class="message message-error page-feedback">
    <p role="alert">{{ loadError }}</p>
    <button type="button" class="button button-secondary" @click="load()">重新读取</button>
  </div>
  <section v-else-if="!assets.length" class="panel empty-state">
    <h2>请先登记数据资产</h2>
    <p>每项处理活动关联本工作区的一项资产。</p>
    <a class="button button-primary" :href="href('assets')">前往数据资产</a>
  </section>
  <div v-else class="form-workbench activity-create-layout"><aside class="panel activity-form-outline" aria-label="登记步骤"><div class="panel-heading"><h2>配置步骤</h2></div><ol class="workflow-spine"><li><button type="button" @click="focusField('activity-name')">关联范围</button></li><li><button type="button" @click="focusField('activity-purpose')">处理目的</button></li><li><button type="button" @click="focusField('activity-recipient')">接收与区域</button></li><li><button type="button" @click="focusField('activity-retention')">保留与保障</button></li></ol></aside><form class="panel form-main activity-create-form" @submit.prevent="createActivity"><div class="panel-heading"><h2>处理范围与用途</h2></div><div class="activity-create-fields">
    <p v-if="formError" class="message message-error page-feedback" role="alert">{{ formError }}</p>
    <DeclarationAlias id="activity-name" v-model="draft.name" class="activity-alias" prefix="activity" label="活动代号" :disabled="saving" />
    <div class="field">
      <label for="activity-asset">关联资产</label>
      <select id="activity-asset" v-model="draft.assetId" :disabled="saving" required @change="selectAsset">
        <option value="" disabled>选择本工作区资产</option>
        <option v-for="asset in assets" :key="asset.id" :value="String(asset.id)">{{ asset.name }} · {{ asset.system }}</option>
      </select>
      <button v-if="cursor !== null" type="button" class="button button-secondary more-assets" :disabled="loading" @click="load(true)">
        {{ loading ? '正在读取…' : '加载更多资产' }}
      </button>
      <p v-if="loadError" class="field-hint" role="alert">{{ loadError }}</p>
    </div>
    <div class="field">
      <label for="activity-kind">活动类型</label>
      <select id="activity-kind" v-model="draft.kind" :disabled="saving" required>
        <option v-for="(label, value) in activityKindLabels" :key="value" :value="value">{{ label }}</option>
      </select>
    </div>
    <ActivityFacts :workspace="workspace" :current="draft" :disabled="saving" @set="(key, value) => draft[key] = value"
      @session-expired="emit('sessionExpired')" />
    </div><div class="form-actions">
      <a class="button button-secondary" :href="pageUrl">取消</a>
      <button type="submit" class="button button-primary" :disabled="saving || loading">{{ saving ? '正在保存…' : '保存活动' }}</button>
    </div>
  </form><aside class="form-aside context-rail section-stack" aria-label="活动关联信息"><section class="panel"><div class="panel-heading"><h2>关联资产</h2></div><dl class="activity-create-context"><div><dt>当前资产</dt><dd>{{selectedAsset?.name||'尚未选择'}}</dd></div><div><dt>所属系统</dt><dd>{{selectedAsset?.system||'未记录'}}</dd></div><div><dt>责任团队</dt><dd>{{selectedAsset?.ownerTeam||'待确认'}}</dd></div><div><dt>来源</dt><dd>{{selectedAsset?.source||'手工登记 / 未记录'}}</dd></div></dl></section><section class="panel"><div class="panel-heading"><h2>核验提示</h2></div><p class="activity-create-note">采集可以提供资产与识别事实；处理依据、实际用途、接收方保障和留存条款仍需明确取证。</p></section><section class="panel"><div class="panel-heading"><h2>修订与范围</h2></div><p class="activity-create-note">首次保存后记录活动修订。后续变化将单独留存，已采用的评估和历史报告保持各自时点。</p></section></aside></div>
</template>
<style scoped>
.activity-create-layout > * { min-width: 0; }
.activity-create-layout { display: grid; grid-template-columns: 176px minmax(0, 1fr) 268px; gap: 16px; align-items: start; }
.activity-form-outline,
.activity-create-layout > .form-aside {
  position: sticky;
  top: var(--sticky-offset, 76px);
  max-height: calc(100dvh - var(--sticky-offset, 76px) - 16px);
  overflow-y: auto;
}
.activity-form-outline ol { margin: 0; padding: 18px 18px 20px 36px; display: grid; gap: 18px; font-size: var(--type-caption); }
.activity-form-outline button {
  min-height: 32px;
  border: 0;
  padding: 4px 6px;
  border-radius: 8px;
  background: none;
  color: var(--secondary);
  font: inherit;
  font-weight: 560;
  text-align: left;
  cursor: pointer;
  transition: color 150ms var(--ease-apple), background-color 150ms var(--ease-apple);
}
.activity-form-outline button:hover, .activity-form-outline button:focus-visible { color: var(--accent); background: var(--accent-soft); }
.activity-form-outline .workflow-spine > li + li::before { left: -12px; top: -15px; width: 1.5px; height: 16px; background: color-mix(in srgb, var(--accent) 32%, var(--line)); }
.activity-create-fields { scroll-margin-top: 90px; display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 20px; padding: 20px; }
.activity-create-fields > .field { margin: 0; min-width: 0; }
.activity-create-fields > .activity-alias { grid-column: 1 / -1; }
.activity-create-fields > .field { align-content: start; }
.activity-create-form > .form-actions {
  position: sticky;
  bottom: 0;
  z-index: 10;
  display: flex;
  justify-content: flex-end;
  gap: 10px;
  margin: 0;
  padding: 14px 20px;
  border-top: 1px solid var(--line);
  background: color-mix(in srgb, var(--surface-solid) 88%, transparent);
  backdrop-filter: blur(18px) saturate(170%);
  -webkit-backdrop-filter: blur(18px) saturate(170%);
  border-radius: 0 0 calc(var(--radius) - 1px) calc(var(--radius) - 1px);
}
.activity-create-context { margin: 0; padding: 12px 18px; display: grid; font-size: var(--type-caption); }
.activity-create-context > div { display: grid; grid-template-columns: 75px minmax(0, 1fr); gap: 10px; padding: 11px 0; border-bottom: 1px solid var(--line); }
.activity-create-context > div:last-child { border: 0; }
.activity-create-context dt { color: var(--secondary); }
.activity-create-context dd { margin: 0; overflow-wrap: anywhere; font-weight: 560; }
.activity-create-note { margin: 0; padding: 16px 18px; font-size: var(--type-caption); color: var(--secondary); line-height: 1.75; max-width: 65ch; }
.activity-create-form .message { margin: 16px 20px 0; }
.activity-create-fields .more-assets { margin-top: 10px; }

@media (max-width: 1400px) {
  .activity-create-layout { grid-template-columns: 168px minmax(0, 1fr) 256px; }
}
@media (max-width: 1099px) {
  .activity-create-layout { grid-template-columns: minmax(0, 1fr); }
  .activity-form-outline,
  .activity-create-layout > .form-aside { position: static; max-height: none; overflow: visible; }
  .activity-form-outline ol { grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 8px; padding: 12px; list-style: none; }
  .activity-form-outline .workflow-spine > li + li::before { display: none; }
  .activity-form-outline button { width: 100%; min-height: 44px; padding: 8px; border: 1px solid var(--line); border-radius: 10px; text-align: center; }
}
@media (max-width: 540px) {
  .activity-create-fields { grid-template-columns: minmax(0, 1fr); padding: 16px; gap: 16px; }
  .activity-form-outline ol { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
</style>
