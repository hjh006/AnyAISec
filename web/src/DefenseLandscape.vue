<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { assetBusinessLevelLabels, type Workspace } from './api'
import { count, labels, stamp } from './ai-defense'
import type { Attribution, Landscape, Portrait } from './defense-operations'
import { useWorkspaceTask } from './useWorkspaceTask'
import { showToast } from './toast'
import DefenseDialog from './DefenseDialog.vue'
import Icon from './Icon.vue'

const props = defineProps<{ workspace:Workspace; asOf:string; application:string }>()
const emit = defineEmits<{ sessionExpired:[]; chosen:[] }>()
const root = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const { run, read, send, busy, error, conflict } = useWorkspaceTask(props.workspace,()=>emit('sessionExpired'))
const data = shallowRef<Landscape>()
const pending = ref(false)
const selected = ref('')
const query = ref('')
const kind = ref('')
const candidate = shallowRef<Attribution>()
const target = ref('')
const unlink = ref(false)
const limit = ref(15)
const kinds:Record<string,string> = {
  catalog:'发布目录',gateway:'网关配置',manual:'手工盘点',kubernetes:'Kubernetes',endpoint:'终端发现',observer:'AI 观测',
  asset:'数据资产',cmdb:'CMDB',runtime:'应用接入',gateway_receipt:'网关回执',runtime_receipt:'应用回执',
}
const basis:Record<string,string> = {
  published:'已发布应用',gateway:'路由已启用',disabled:'路由未启用',conflict:'标识或版本冲突',identifier:'应用标识一致',stale:'来源已过期或失效',
  unassigned:'缺少明确标识',similar:'名称相同，待核对',changed:'原关联已失效',reviewed:'负责人已确认',authorized:'接入授权有效',activity:'处理活动已关联',observed:'近 24 小时执行记录',
}
const kindsAvailable = computed(() => Array.from(new Set(data.value?.pending.map(p=>p.kind))))
function matches(...values:string[]) {
  const q = query.value.trim().toLocaleLowerCase()
  return !q || values.some(v=>v.toLocaleLowerCase().includes(q))
}
const apps = computed(() => (data.value?.applications || []).filter(a=>matches(a.name,a.id,...a.models,...a.tools,...a.owners,...a.sources.map(s=>s.name))))
const rows = computed(() => (data.value?.pending || []).filter(p=>(!kind.value || kind.value===p.kind) && matches(p.name,kinds[p.kind] || p.kind,p.reference || '')))
const current = computed(() => {
  const exact = apps.value.find(a=>a.id===selected.value)
  // Never substitute a different application when a deep link goes stale.
  return selected.value && !query.value.trim() ? exact : exact || apps.value[0]
})
const eligible = computed(() => data.value?.applications.filter(a=>a.enabled && !a.drift) || [])
const name = (id:string) => data.value?.applications.find(a=>a.id===id)?.name || id
const status = (a:Portrait) => a.drift ? '目录与路由不一致' : !a.enabled ? '未启用' : a.published && a.gateway ? '已发布 · 网关已启用' : a.published ? '已发布' : '仅网关配置'
function evidenceLabel(s:Attribution) {
  if (s.kind==='endpoint') return count(s.count) + ' 台设备 · 仅证明已发现'
  if (s.kind==='observer') return count(s.count)+' 条累计观测'
  if (s.basis==='observed') return count(s.count)+' 条执行回执'
  if (s.basis==='activity') return count(s.count)+' 项资产 · '+(assetBusinessLevelLabels[s.name] || s.name)
  return s.name
}
function categoryLabel(value:string) {
  const [category,level] = value.split('.')
  return level && assetBusinessLevelLabels[level] ? labels([category])+'（'+assetBusinessLevelLabels[level]+'）' : labels([value])
}
function selectApp() {
  if (!props.application || !data.value) return
  query.value = ''
  pending.value = false
  selected.value = props.application
  emit('chosen')
}
function load() {
  if (candidate.value) return
  void run(async () => {
    const first = !data.value
    data.value = await read<Landscape>('/ai-defense/landscape')
    if (first) pending.value = !data.value.applications.length && !!data.value.pending.length
    selectApp()
  })
}
function preview(c:Attribution,remove=false) {
  candidate.value=c
  unlink.value=remove
  target.value=remove ? '' : c.suggested?.length===1 ? c.suggested[0] : ''
  error.value=''
  conflict.value=false
}
function apply() {
  const c = candidate.value
  if (!c?.key || !c.signature || (!target.value && !unlink.value) || conflict.value) return
  const destination = target.value
  void run(async () => {
    await send('/ai-defense/attribution',{key:c.key,revision:c.revision || 0,signature:c.signature,applicationId:destination,unlink:unlink.value},'PUT')
    candidate.value=undefined
    data.value=undefined
    showToast({tone:'success',title:destination ? '已确认调查归属' : '已解除调查关联'})
    data.value=await read<Landscape>('/ai-defense/landscape')
    query.value=''
    kind.value=''
    selected.value=destination
    pending.value=!destination
  })
}
function cancel() {
  candidate.value=undefined
  error.value=''
  if (conflict.value) load()
}
watch(()=>props.asOf,load,{immediate:true})
watch(()=>props.application,selectApp)
watch(pending,()=>{query.value='';kind.value=''})
watch([kind,query],()=>{limit.value=15})
</script>
<template>
  <div v-if="error && !candidate" role="alert" class="ad-banner">{{ error }}<button class="ad-link" @click="load">重新读取</button></div>
  <section class="ad-panel" aria-label="应用归集" :aria-busy="busy">
    <div class="ad-panel-head">
      <div class="ops-switch">
        <button :aria-pressed="!pending" @click="pending=false">应用画像 <span>{{ data?.applications.length ?? '…' }}</span></button>
        <button :aria-pressed="pending" @click="pending=true">待确认 <span>{{ data?.pending.length ?? '…' }}</span></button>
      </div>
      <div class="ad-actions">
        <select v-if="pending" v-model="kind" aria-label="归集来源"><option value="">全部来源</option><option v-for="k in kindsAvailable" :key="k" :value="k">{{ kinds[k] }}</option></select>
        <label class="ops-search"><Icon name="search"/><input type="search" aria-label="搜索归集记录" v-model="query" :placeholder="pending?'搜索名称或来源':'搜索应用、模型、工具'" /></label>
      </div>
    </div>
    <p v-if="data?.unmatchedExecutions && !pending" class="ops-note">近 24 小时另有 {{ count(data.unmatchedExecutions) }} 条执行回执无法对应当前应用或版本，其中 {{ count(data.unmatchedSensitive) }} 条含敏感类别，已单独统计。</p>
    <p v-if="data?.limited" class="ops-note">终端记录较多，仅列出最近 500 组来源与产品。</p>
    <div v-if="!data && busy" class="ad-empty" role="status">正在核对来源与应用身份…</div>
    <template v-if="data && pending">
      <div class="ops-footline"><span>同名只作为线索。人工关联仅更新调查视图，不授予访问权限，也不改变处置范围。</span></div>
      <div v-if="!rows.length" class="ad-empty">{{ data.pending.length?'没有匹配的来源。':'当前没有待确认的来源。' }}</div>
      <article v-for="(row,i) in rows.slice(0,limit)" :key="row.key || i" class="ops-candidate">
        <div>
          <strong>{{ row.name }}</strong><small>{{ kinds[row.kind] }} · {{ row.reference }}</small>
          <small v-if="['endpoint','observer'].includes(row.kind)">{{ evidenceLabel(row) }}</small>
        </div>
        <div>
          <span class="ad-dot" data-tone="warn">{{ basis[row.basis] }}</span>
          <small v-if="row.suggested?.length">建议核对 {{ row.suggested.map(name).join('、') }}</small>
          <small v-else>{{ row.at ? stamp(row.at) : '尚无观测时间' }}</small>
        </div>
        <div class="ad-actions">
          <button v-if="row.basis==='changed' && data.canReview" class="ad-link" :disabled="busy" @click="preview(row,true)">清除旧关联</button>
          <button v-if="data.canReview && row.key && eligible.length" class="ad-button" :disabled="busy" @click="preview(row)">核对归属</button>
          <small v-else>{{ !row.key ? '请先更新来源' : !data.canReview ? '仅负责人可确认' : '暂无可关联的应用' }}</small>
        </div>
      </article>
      <div v-if="rows.length>limit" class="ops-footline"><button class="ad-link" @click="limit+=15">显示更多来源</button></div>
    </template>
    <div v-else-if="data && current" class="ops-directory">
      <nav aria-label="应用列表">
        <button v-for="a in apps" :key="a.id" :aria-current="current.id===a.id ? 'true' : undefined" @click="selected=a.id">
          <strong>{{ a.name }}</strong>
          <small>{{ a.sources.length }} 组证据 · {{ a.activeCases ? a.activeCases+' 条未结预警' : status(a) }}</small>
        </button>
      </nav>
      <div class="ops-portrait">
        <div class="ad-between">
          <div class="ops-app-title"><Icon name="ai"/><div><h2>{{ current.name }}</h2><small>{{ current.id }} · {{ status(current) }}</small></div></div>
          <a class="ad-link" :href="root+'ai-security/inventory?section=agents'">核对授权 ↗</a>
        </div>
        <div v-if="current.drift || current.mismatch.length || current.modelMismatch.length" class="ad-banner">
          <span v-if="current.drift">网关与已发布目录不一致，请核对应用和版本。</span>
          <span v-if="current.modelMismatch.length">模型声明不一致 · {{ current.modelMismatch.join('、') }}</span>
          <span v-if="current.mismatch.length">工具声明不一致 · {{ current.mismatch.join('、') }}</span>
        </div>
        <div class="ops-kpis">
          <div><small>执行回执 · 24h</small><strong>{{ count(current.executions) }}</strong></div>
          <div><small>含敏感类别 · 24h</small><strong>{{ count(current.sensitive) }}</strong></div>
          <div><small>未结网关预警</small><strong :class="{'ad-risk':current.activeCases}">{{ count(current.activeCases) }}</strong></div>
          <div><small>隔离 / 有效凭据</small><strong>{{ current.holds }} / {{ current.credentialCount }}</strong></div>
        </div>
        <dl class="ops-attributes">
          <div><dt>模型声明</dt><dd>{{ current.models.join('、') || '未登记' }}</dd></div>
          <div><dt>工具声明</dt><dd>{{ current.tools.join('、') || '未登记' }}<small v-if="current.mcp.length">MCP · {{ current.mcp.join('、') }}</small><small v-if="current.impact.length" class="ad-warn">高影响 · {{ current.impact.join('、') }}</small></dd></div>
          <div><dt>资料与主体</dt><dd>{{ current.documents }} 份已启用资料 · {{ current.principals }} 个声明主体</dd></div>
          <div v-if="current.owners.length"><dt>资产负责团队</dt><dd>{{ current.owners.join('、') }}</dd></div>
          <div v-if="current.categories.length"><dt>关联资产类别</dt><dd>{{ current.categories.map(categoryLabel).join('、') }}</dd></div>
        </dl>
        <div class="ad-between"><h3>归集依据</h3><small v-if="current.lastAt">最近执行 {{ stamp(current.lastAt) }}</small></div>
        <ol class="ops-sources">
          <li v-for="(s,i) in current.sources" :key="i">
            <span><strong>{{ kinds[s.kind] || s.kind }}</strong><small>{{ basis[s.basis] }}</small></span>
            <span>{{ evidenceLabel(s) }}<small v-if="s.reference">{{ s.reference }}</small><small v-if="s.at">{{ stamp(s.at) }}</small></span>
            <button v-if="s.basis==='reviewed' && data.canReview" :disabled="busy" class="ad-link" @click="preview(s,true)">解除关联</button>
          </li>
        </ol>
        <p>执行次数仅统计明确关联应用、已尝试执行并完成上报的回执。安装记录、手工关联和调用前拒绝不计入。</p>
      </div>
    </div>
    <div v-else-if="data && selected && !query.trim()" class="ad-empty">
      <span>应用 {{ selected }} 已不在当前目录中。</span>
      <button class="ad-link" @click="selected=''">查看当前目录</button>
    </div>
    <div v-else-if="data" class="ad-empty">
      <span>{{ data.applications.length?'没有匹配的应用。':'尚未发布应用或配置网关。' }}</span>
      <button v-if="query" class="ad-link" @click="query=''">清除搜索</button>
      <a v-else class="ad-link" :href="root+'ai-security/inventory'">查看 AI 资产目录 ↗</a>
    </div>
  </section>
  <DefenseDialog v-if="candidate" :title="unlink?'解除调查关联':'确认应用归属'" :busy="busy" @close="cancel">
    <dl class="ad-facts">
      <div><dt>来源</dt><dd>{{ kinds[candidate.kind] }} · {{ candidate.name }}</dd></div>
      <div><dt>识别依据</dt><dd>{{ basis[candidate.basis] }}</dd></div>
      <div v-if="candidate.matched"><dt>当前归属</dt><dd>{{ name(candidate.matched) }}</dd></div>
    </dl>
    <label v-if="!unlink" class="ad-form">关联到应用
      <select v-model="target" :disabled="busy || conflict">
        <option value="">请选择已核实的应用</option>
        <option v-for="a in eligible" :key="a.id" :value="a.id">{{ a.name }} · {{ a.id }}</option>
      </select>
    </label>
    <p>{{ unlink?'解除后，来源会回到待确认列表。':'确认后，该来源会出现在应用的归集依据中。' }}仅影响调查视图，权限和处置策略保持不变。{{ !unlink?'来源或目录变化后需要重新核对。':'' }}</p>
    <div class="ad-banner" role="alert" v-if="error">{{ error }}</div>
    <template #footer>
      <button class="ad-button" :disabled="busy" @click="cancel">{{ conflict?'重新核对':'取消' }}</button>
      <button v-if="!conflict" class="ad-button ad-primary" :disabled="busy || (!unlink && !target)" @click="apply">{{ busy?'提交中…':unlink?'确认解除':'确认关联' }}</button>
    </template>
  </DefenseDialog>
</template>
