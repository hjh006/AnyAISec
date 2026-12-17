<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import type { Workspace } from './api'
import { count, modes, scopeDraft, stamp, validateScope, type DefenseMode, type DefenseOverview, type DefensePolicy, type DefensePreview } from './ai-defense'
import { useWorkspaceTask } from './useWorkspaceTask'
import { showToast } from './toast'
import DefenseDialog from './DefenseDialog.vue'

const props = defineProps<{ workspace: Workspace; overview: DefenseOverview }>()
const emit = defineEmits<{ reload: []; sessionExpired: [] }>()
const { send, busy, error, run } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const owner = computed(() => props.workspace.role === 'owner')
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const policy = computed(() => props.overview.policy)
const starting = shallowRef(policy.value)
const draft = ref(scopeDraft(policy.value.settings))
const preview = shallowRef<DefensePreview>()
const search = ref('')
const confirm = ref(false)
const agreed = ref(false)
const options: Array<[DefenseMode,string]> = [
  ['monitor','记录预警，保留原有拦截'],
  ['simulate','记录达到阈值的凭据'],
  ['protect','对所选凭据执行处置'],
]
const active = computed(() => draft.value.mode !== 'monitor')
const effective = computed(() => scopeDraft(draft.value))
const changed = computed(() => JSON.stringify(effective.value) !== JSON.stringify(starting.value.settings))
const stale = computed(() => starting.value.revision !== policy.value.revision)
const issue = computed(() => validateScope(draft.value, props.overview.credentials))
const visible = computed(() => {
  const q = search.value.trim().toLowerCase()
  return props.overview.credentials.filter(item => !q || (item.name+' '+item.application+' #'+item.id).toLowerCase().includes(q))
})
const missing = computed(() => draft.value.credentials.filter(id => !props.overview.credentials.some(c => c.id === id)))
function adopt(p: DefensePolicy) {
  starting.value = p
  draft.value = scopeDraft(p.settings)
  error.value = ''
  search.value = ''
  preview.value = undefined
  agreed.value = confirm.value = false
}
watch(draft, () => { preview.value = undefined; agreed.value = confirm.value = false; error.value = '' }, { deep: true })
watch(policy, next => {
  if (next.revision < starting.value.revision || busy.value) return
  if (!changed.value && !preview.value) adopt(next)
  else if (next.revision !== starting.value.revision) preview.value = undefined
})
function setMode(mode: DefenseMode) {
  const prev = draft.value.mode
  if (mode !== 'monitor' && prev === 'monitor' && !draft.value.repairText) draft.value.isolate = true
  draft.value.mode = mode
}
function forecast() {
  if (issue.value || stale.value || !owner.value) return
  run(async () => {
    preview.value = await send<DefensePreview>('/ai-defense/policy/preview', { revision: starting.value.revision, settings: effective.value })
    confirm.value = true
    agreed.value = false
  })
}
function save() {
  if (!preview.value || stale.value || issue.value || !owner.value || (draft.value.mode === 'protect' && !agreed.value)) return
  const body = { revision: starting.value.revision, settings: effective.value, confirmation: preview.value.confirmation }
  run(async () => {
    const result = await send<DefensePolicy>('/ai-defense/policy', body, 'PUT')
    adopt(result)
    showToast({ title: '策略已更新为' + modes[result.settings.mode], tone: 'success' })
    emit('reload')
  })
}
</script>
<template>
  <div class="ad-columns ad-policy">
    <section class="ad-panel ad-padded">
      <div class="ad-between">
        <h2>响应策略</h2>
        <button v-if="owner && (changed || stale)" class="ad-link" :disabled="busy" @click="adopt(policy)">放弃更改</button>
      </div>
      <p v-if="!owner">当前为只读视图，负责人可以预演和发布策略。</p>
      <fieldset :disabled="!owner || busy || stale" class="ad-policy-fields">
        <legend class="ad-sr">处置模式和执行范围</legend>
        <div class="ad-mode-list">
          <label v-for="[key,detail] in options" :key="key" :class="{ selected: draft.mode === key }">
            <input type="radio" name="ad-mode" :value="key" :checked="draft.mode === key" @change="setMode(key)" />
            <span><strong>{{ modes[key] }}</strong><small>{{ detail }}</small></span>
          </label>
        </div>
        <template v-if="active">
          <div class="ad-block">
            <label class="ad-check"><input v-model="draft.isolate" type="checkbox" /><strong>临时隔离高风险凭据</strong></label>
            <p>只统计当前策略生效后，网关核验到同一凭据的 P1 拒绝事件。解除后冷却 5 分钟。</p>
            <div v-if="draft.isolate" class="ad-inputs">
              <label>观察窗口（分钟）<input v-model.number="draft.windowMinutes" type="number" min="1" max="60" /><small>1 至 60</small></label>
              <label>触发次数<input v-model.number="draft.threshold" type="number" min="2" max="20" /><small>2 至 20</small></label>
              <label>隔离时长（分钟）<input v-model.number="draft.holdMinutes" type="number" min="1" max="120" /><small>1 至 120</small></label>
              <label>每小时最多隔离<input v-model.number="draft.hourlyLimit" type="number" min="1" max="10" /><small>1 至 10 个凭据</small></label>
            </div>
          </div>
          <div class="ad-block">
            <label class="ad-check"><input v-model="draft.repairText" type="checkbox" /><strong>自动脱敏并复检模型文本</strong></label>
            <p>对选中凭据的 OpenAI Chat 输入和输出逐次检查邮箱、电话、身份证号和金融账号。先执行原有策略，脱敏后复检失败会阻断。</p>
            <p v-if="draft.repairText" class="ad-warn">正式启用后跳过响应缓存。旧版网关或策略范围变化时，所选凭据可能拒绝新请求。仅处理支持的文本格式。</p>
          </div>
          <div class="ad-block">
            <div class="ad-between">
              <h3>凭据范围 <small>已选 {{ draft.credentials.length }} / 50</small></h3>
              <button v-if="draft.credentials.length && owner" type="button" class="ad-link" @click="draft.credentials=[]">清空选择</button>
            </div>
            <p>新建凭据不会自动加入。按网关的凭据编号核对，共用同一凭据的客户端会一同受到影响。</p>
            <template v-if="owner">
              <input v-if="overview.credentials.length > 5" v-model="search" type="search" aria-label="查找网关凭据" placeholder="查找凭据编号或应用引用" />
              <div v-if="missing.length" class="ad-note">
                已不可用的凭据 #{{ missing.join('、#') }}
                <button class="ad-link" @click="draft.credentials=draft.credentials.filter(id => !missing.includes(id))">移除</button>
              </div>
              <div v-if="overview.credentials.length" class="ad-credentials">
                <label v-for="item in visible" :key="item.id">
                  <input v-model="draft.credentials" type="checkbox" :value="item.id" :disabled="!draft.credentials.includes(item.id) && draft.credentials.length >= 50"/>
                  <strong>凭据 #{{ item.id }}</strong>
                  <small :title="item.application">{{ item.application }}</small>
                  <span>{{ item.repairable ? '支持文本脱敏' : '仅可隔离' }}</span>
                </label>
                <p v-if="!visible.length">未找到匹配的凭据。</p>
              </div>
              <div v-else class="ad-note">还没有可用的网关凭据。<a class="ad-link" :href="home + 'ai-gateway?tab=credentials'">管理网关凭据 ↗</a></div>
            </template>
            <p v-else>#{{ draft.credentials.join('、#') }}</p>
          </div>
        </template>
        <div v-else class="ad-note">
          <strong>当前设置不新增自动动作</strong>
          <p>已有网关拦截、知识库权限和人工隔离保持有效。启用前可选择模拟处置，查看哪些凭据会达到隔离阈值。</p>
        </div>
      </fieldset>
      <p v-if="stale" role="alert" class="ad-banner">策略已由其他操作更新。草稿已保留，请核对当前策略后放弃更改并重新设置。</p>
      <p v-if="error && !confirm" class="ad-banner" role="alert">{{ error }}</p>
      <div v-if="owner" class="ad-between ad-policy-save">
        <small :class="{ 'ad-warn': issue }">{{ issue || '先查看近 24 小时影响，再确认发布。' }}</small>
        <button type="button" class="ad-button ad-primary" :disabled="busy || stale || !!issue || (!changed && policy.current)" @click="forecast">预演影响</button>
      </div>
    </section>
    <aside class="ad-panel ad-padded ad-aside">
      <div class="ad-between"><h2>线上策略</h2><small>{{ policy.revision ? '版本 ' + policy.revision : '默认' }}</small></div>
      <strong class="ad-policy-live">{{ policy.current ? modes[policy.settings.mode] : '等待复核' }}</strong>
      <dl class="ad-list">
        <div><dt>选中凭据</dt><dd>{{ policy.settings.credentials.length }} 个</dd></div>
        <div><dt>临时隔离</dt><dd>{{ policy.settings.isolate ? policy.settings.windowMinutes + ' 分钟内 ' + policy.settings.threshold + ' 次' : '关闭' }}</dd></div>
        <div><dt>文本脱敏</dt><dd>{{ policy.settings.repairText ? policy.settings.mode === 'simulate' ? '仅估算调用量' : '开启' : '关闭' }}</dd></div>
        <div><dt>隔离中</dt><dd>{{ overview.holds.length }} 个</dd></div>
      </dl>
      <a class="ad-link" :href="home + 'ai-defense?tab=history'">查看响应记录 ↗</a>
      <div class="ad-block">
        <h3>如何停止</h3>
        <p>选择“仅监测”并发布可停止新增动作。已隔离的凭据可在响应记录中提前解除，也可等待自动到期。</p>
      </div>
    </aside>
    <DefenseDialog v-if="preview && confirm" title="核对策略影响" hint="历史回执预演 · 近 24 小时" :busy="busy" @close="confirm = false">
      <div class="ad-between"><h3>{{ modes[effective.mode] }}</h3><small>确认有效至 {{ stamp(preview.validUntil) }}</small></div>
      <p v-if="active">范围为凭据 #{{ effective.credentials.join('、#') }}，绑定网关配置 v{{ preview.gatewayRevision }}。</p>
      <div v-if="effective.isolate" class="ad-note">
        <strong>历史上 {{ count(preview.wouldHold) }} 个凭据达到阈值</strong>
        <p>共 {{ count(preview.boundDenials) }} 次有效拒绝。按 {{ effective.windowMinutes }} 分钟内 {{ effective.threshold }} 次估算，未扣除冷却和每小时上限。</p>
        <p>正式启用后每次隔离 {{ effective.holdMinutes }} 分钟，每小时最多 {{ effective.hourlyLimit }} 次。历史事件不触发新动作。</p>
      </div>
      <div v-if="effective.repairText" class="ad-note">
        <strong>范围内有 {{ count(preview.eligibleCalls) }} 次模型调用授权</strong>
        <p>仅估算检查量，未保存原始文本，无法回放或推断脱敏命中次数。</p>
      </div>
      <p v-if="!active || preview.existingHolds">已有 {{ preview.existingHolds }} 个凭据正在隔离，切换模式不会提前解除。</p>
      <label v-if="effective.mode === 'protect'" class="ad-check"><input v-model="agreed" type="checkbox" />已核对共享凭据、节点版本和影响范围，允许执行所选动作</label>
      <p v-if="error" class="ad-banner" role="alert">{{ error }}</p>
      <template #footer>
        <button class="ad-button" :disabled="busy" @click="confirm=false">返回修改</button>
        <button class="ad-button ad-primary" :disabled="busy || !!issue || (effective.mode === 'protect' && !agreed)" @click="save">确认发布</button>
      </template>
    </DefenseDialog>
  </div>
</template>
