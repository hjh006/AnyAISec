<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { formatDate, InputError, type Workspace } from './api'
import DefenseDialog from './DefenseDialog.vue'
import Icon from './Icon.vue'
import { spearScopes } from './ai-gateway-workloads'
import { useWorkspaceTask } from './useWorkspaceTask'
import {
  selectedSpearRecord, singleCredentialRules, singleCredentialSnapshot, spearCapabilities,
  spearDecisionNote, spearEndpointLabels, spearLevels, spearRelease, spearRules, spearStateLabel, validSpearSnapshot,
  type SpearRecord, type SpearSnapshot,
} from './spear'
import './ai-defense.css'
import './spear.css'

const props = defineProps<{ workspace: Workspace; tab: string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const { busy, error, read, send, run } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const snapshot = shallowRef<SpearSnapshot>()
const choice = ref<number>()
const selected = computed(() => selectedSpearRecord(snapshot.value?.records ?? [], choice.value))
const live = computed(() => snapshot.value?.records.find(r => r.state === 'active') ??
  snapshot.value?.records.find(r => r.state === 'recovering'))
const capabilities = ref(false)
const assessment = computed(() => {
  const record = selected.value
  if (!record?.automatic || (record.state === 'expired' && !record.until)) return
  return record
})
const rules = computed(() => assessment.value && singleCredentialSnapshot(assessment.value) ? singleCredentialRules : spearRules)
const current = computed(() => assessment.value && !singleCredentialSnapshot(assessment.value) ? assessment.value : undefined)
const level = computed(() => {
  const row = current.value
  if (!row?.level || row.scopeType !== 'dedicated') return
  return spearLevels.find(item => item.id === row.level)
})
const levelLabel = computed(() => {
  if (current.value?.state === 'watching') return '建议'
  if (!current.value?.until) return '评估'
  if (current.value.state === 'active') return '生效'
  return '原处置'
})
const passed = computed(() => assessment.value?.gates.filter(g => g.passed).length ?? 0)
const dialog = shallowRef<SpearRecord>()
const stale = ref(false)
const updated = ref('')
const message = ref('')
const detail = ref<HTMLElement>()
const release = computed(() => snapshot.value && selected.value && spearRelease(snapshot.value, props.workspace.role, selected.value))

function releaseLabel(record: SpearRecord) {
  if (record.state === 'recovering') return '结束恢复期限流'
  return record.level ? '提前解除限制' : '解除隔离'
}

function selectRecord(id: number) {
  message.value = ''
  choice.value = id
  detail.value?.focus()
}
async function load() {
  const next = await read<SpearSnapshot>('/spear')
  if (!validSpearSnapshot(next)) throw new InputError('隔离条件或记录不完整，请刷新核对。')
  if (!next.records.some(r => r.id === choice.value)) choice.value = undefined
  snapshot.value = next
  message.value = ''
  updated.value = new Date().toISOString()
  stale.value = false
}
function refresh() {
  if (busy.value || dialog.value) return
  void run(async () => {
    try { await load() } catch (cause) { stale.value = true; throw cause }
  })
}
async function releaseHold() {
  const target = dialog.value
  if (busy.value || stale.value || !snapshot.value || !target) return
  const body = spearRelease(snapshot.value, props.workspace.role, target)
  if (!body) return
  await run(async () => {
    stale.value = true
    await send('/spear', body)
    choice.value = target.id
    await load()
    if (selected.value?.id === target.id && selected.value.state === 'released') message.value = '已提前解除本次网关限制。'
  })
  dialog.value = undefined
}

let timer = 0
function tick() {
  if (!document.hidden) refresh()
}
onMounted(() => {
  refresh()
  timer = window.setInterval(tick, 10000)
  document.addEventListener('visibilitychange', tick)
})
onBeforeUnmount(() => {
  window.clearInterval(timer)
  document.removeEventListener('visibilitychange', tick)
})
</script>

<template>
  <div class="ad-center spear-desk">
    <header class="ad-heading">
      <div>
        <h1>Spear of Judgment</h1>
        <div class="ad-caption">
          <strong>分级处置与自动恢复</strong>
          <time v-if="updated" :datetime="updated">{{ formatDate(updated, true) }} 更新</time>
        </div>
      </div>
      <div class="ad-actions">
        <small>每 10 秒刷新</small>
        <button class="ad-button" aria-haspopup="dialog" @click="capabilities = true">查看 12 项能力</button>
        <button class="ad-button" :disabled="busy" @click="refresh"><Icon name="automation"/>刷新</button>
      </div>
    </header>
    <div v-if="message" class="ad-note" role="status">{{ message }}</div>
    <div v-if="error" class="ad-banner" role="alert">
      {{ error }}{{ snapshot ? ' 下方保留上次读取的记录，更新成功后才可操作。' : '' }}
      <button class="ad-link" :disabled="busy" @click="refresh">重新核对</button>
    </div>
    <div v-else-if="!snapshot" class="ad-empty" role="status">正在读取值守记录…</div>
    <div v-if="snapshot" class="spear-columns">
      <div class="spear-stack">
        <section class="ad-panel">
          <div class="ad-panel-head">
            <div>
              <h2>值守记录</h2>
              <p>跟踪签名阻断和关联凭据。系统在后台自动判断、处置和恢复。</p>
              <small v-if="snapshot.records.length === 50">仅显示最近 50 条记录</small>
            </div>
          </div>
          <div v-if="!snapshot.records.length" class="ad-empty">
            <Icon name="shield"/>
            <strong>暂无值守记录</strong>
            <p>只有受管工作负载的有效签名阻断才会开启观察。</p>
          </div>
          <div v-else class="spear-list">
            <button v-for="row in snapshot.records" :key="row.id" class="spear-row" :aria-pressed="selected?.id === row.id" @click="selectRecord(row.id)">
              <span class="ad-between">
                <strong>{{ row.scopeType === 'dedicated' && row.bindingId ? '绑定 #' + row.bindingId : '凭据 #' + row.credentialId }}</strong>
                <span class="ad-dot" :data-tone="row.state === 'active' ? 'warn' : row.state === 'recovering' ? 'good' : undefined">{{ spearStateLabel(row) }}</span>
              </span>
              <small>
                <template v-if="row.level && row.until">L{{ row.level }} · </template>
                {{ row.automatic ? '记录' : '历史记录' }} #{{ row.id }} · {{ formatDate(row.createdAt, true).slice(5) }}
              </small>
            </button>
          </div>
          <div v-if="live && live.id !== selected?.id" class="ad-help" role="status">
            <button class="ad-link" @click="selectRecord(live.id)">查看{{ spearStateLabel(live) }}的记录 #{{ live.id }} <Icon name="arrow"/></button>
          </div>
        </section>
        <section class="ad-panel spear-guide">
          <div class="ad-panel-head">
            <div>
              <h2>五级处置</h2>
              <p>以下时长适用于专用绑定。共享、关键业务和演练用途不参与自动处置。</p>
            </div>
          </div>
          <ol class="spear-levels">
            <li v-for="item in spearLevels" :key="item.id" :class="{ 'spear-chosen': level === item }">
              <span class="spear-number">L{{ item.id }}</span>
              <div>
                <div class="ad-between">
                  <strong>{{ item.name }}</strong>
                  <span v-if="level === item" class="spear-mark">{{ levelLabel }}</span>
                </div>
                <small>{{ item.detail }}</small>
                <small class="spear-duration">处置 {{ item.duration }} 分钟 · 恢复 {{ item.recovery }} 秒</small>
              </div>
            </li>
          </ol>
          <div class="ad-help">
            <a class="ad-link" :href="home + 'ai-gateway?tab=applications'">身份绑定 <Icon name="arrow"/></a>
            <a class="ad-link" :href="home + 'ai-defense?tab=history'">响应记录 <Icon name="arrow"/></a>
          </div>
        </section>
      </div>

      <section ref="detail" class="ad-panel spear-detail" tabindex="-1" aria-label="隔离条件详情">
        <div class="ad-panel-head">
          <div>
            <h2>十项隔离条件</h2>
            <p v-if="assessment && singleCredentialSnapshot(assessment)">旧版单凭据判断，保留原规则和执行范围。</p>
            <p v-else>处置与升级均须重新验证十项条件。任一项未通过，后台不会执行。</p>
          </div>
          <div v-if="assessment" class="spear-count">
            <strong>{{ passed }} / 10</strong>
            <small>{{ assessment.until ? '执行时快照' : assessment.state === 'watching' ? '当前通过' : '终止时快照' }}</small>
          </div>
        </div>
        <div v-if="selected" class="spear-summary">
          <div class="ad-between">
            <strong role="status">
              <span v-if="level" class="spear-mark">{{ levelLabel }} L{{ level.id }} · {{ level.label }}</span>
              凭据 #{{ selected.credentialId }} · {{ spearStateLabel(selected) }}
            </strong>
            <button v-if="release" class="ad-button" aria-haspopup="dialog" :disabled="busy || stale" @click="dialog = selected">{{ releaseLabel(selected) }}</button>
          </div>
          <p :class="{ 'ad-warn': selected.state === 'cancelled' }">{{ spearDecisionNote(selected) }}</p>
          <div class="ad-flow">
            <a class="ad-link" :href="home + 'ai-defense/' + selected.caseId">预警 #{{ selected.caseId }} <Icon name="arrow"/></a>
            <span>网关版本 {{ selected.gatewayRevision }}</span>
            <span>记录 #{{ selected.id }}</span>
          </div>
          <dl v-if="current" class="ad-facts spear-identity">
            <div><dt>身份范围</dt><dd>{{ spearScopes[current.scopeType ?? ''] }}<template v-if="current.bindingId"> #{{ current.bindingId }}</template></dd></div>
            <div><dt>关联凭据</dt><dd>{{ current.credentialCount === undefined ? '未记录' : current.credentialCount + ' 枚' }}</dd></div>
            <div><dt>目标凭据持有证明</dt><dd>{{ current.mtlsBound ? '已绑定 mTLS 证书' : '未见证书绑定' }}</dd></div>
            <div><dt>近 1 小时启动并自然恢复的 L2 及以上处置</dt><dd>{{ current.previousIncidents ?? 0 }} 次</dd></div>
          </dl>
          <dl class="ad-facts">
            <div><dt>记录时间</dt><dd>{{ formatDate(selected.createdAt, true) }}</dd></div>
            <div v-if="selected.automatic && !selected.until"><dt>观察截止</dt><dd>{{ formatDate(selected.expiresAt, true) }}</dd></div>
            <div v-if="selected.until"><dt>主处置截止</dt><dd>{{ formatDate(selected.until, true) }}</dd></div>
            <div v-if="selected.recoveryUntil"><dt>恢复期截止</dt><dd>{{ formatDate(selected.recoveryUntil, true) }}</dd></div>
            <div v-if="selected.until"><dt>首次执行限制</dt><dd>{{ selected.enforcedAt ? formatDate(selected.enforcedAt, true) : '尚无执行回执' }}</dd></div>
            <div v-if="selected.releasedAt"><dt>解除时间</dt><dd>{{ formatDate(selected.releasedAt, true) }}</dd></div>
          </dl>
          <div v-if="level && level.id >= 4 && selected.until" class="ad-between spear-endpoint">
            <span>EDR 回执 · <strong>{{ spearEndpointLabels[selected.endpointStatus ?? 'none'] }}</strong></span>
            <span v-if="selected.endpointUntil">租约截止 {{ formatDate(selected.endpointUntil, true) }}</span>
            <small v-if="!selected.endpointStatus || selected.endpointStatus === 'none'">仅在验证专用终端映射、证书和心跳后联动。网关限制不能证明设备已经隔离。</small>
          </div>
          <div v-if="assessment" class="ad-flow spear-evidence">
            <strong>去重阻断 {{ assessment.hits }} 次</strong>
            <span>提示注入 {{ assessment.injections }} 次</span>
            <span>工具滥用 {{ assessment.toolAbuses }} 次</span>
            <span>双信号节点 {{ assessment.nodes }} 个</span>
          </div>
          <small v-else>下方仅展示当前规则。</small>
        </div>
        <ol class="spear-rules">
          <li v-for="(rule, i) in rules" :key="rule.key" :class="{ 'spear-veto': assessment && !assessment.gates[i].passed }">
            <span class="spear-number" aria-hidden="true">{{ String(i + 1).padStart(2, '0') }}</span>
            <div>
              <div class="ad-between">
                <strong>{{ rule.name }}</strong>
                <span v-if="assessment" class="spear-result" :data-pass="assessment.gates[i].passed">
                  {{ assessment.gates[i].passed ? '通过' : '未通过' }}
                </span>
              </div>
              <small>{{ rule.detail }}</small>
            </div>
          </li>
        </ol>
        <div class="ad-help"><small>网关证据用于关联工作负载和凭据，无法确认自然人身份。处置仅限本工作区授权范围。</small></div>
      </section>
    </div>

    <DefenseDialog v-if="capabilities" side title="12 项防护能力" hint="Spear of Judgment" @close="capabilities = false">
      <div class="ad-section">
        <h3>专用绑定如何定级</h3>
        <p>所有等级均需至少 6 次去重后的有效阻断。十项全部通过后，后台采用符合条件的最高等级。历史仅计同一绑定与修订在近 1 小时启动且已自然恢复的 L2 及以上处置。</p>
        <dl class="spear-limits">
          <div v-for="item in spearLevels" :key="item.id"><dt>L{{ item.id }} · {{ item.name }}</dt><dd>{{ item.threshold }}</dd></div>
        </dl>
        <p>兼容模式十项通过后仅隔离单枚凭据，最长 5 分钟，不晚于凭据到期，无恢复期限流。</p>
      </div>
      <h3>能力与适用范围</h3>
      <ol class="spear-capabilities">
        <li v-for="item in spearCapabilities" :key="item.name">
          <div class="ad-between"><strong>{{ item.name }}</strong><small>{{ item.scope }}</small></div>
          <p>{{ item.detail }}</p>
        </li>
      </ol>
      <template #footer><button class="ad-button" @click="capabilities = false">返回值守记录</button></template>
    </DefenseDialog>

    <DefenseDialog v-if="dialog" :title="releaseLabel(dialog)" :hint="workspace.name" :busy="busy" @close="dialog = undefined">
      <dl class="ad-facts">
        <div><dt>网关凭据</dt><dd>#{{ dialog.credentialId }}</dd></div>
        <div><dt>预警</dt><dd>#{{ dialog.caseId }}</dd></div>
        <div><dt>值守记录</dt><dd>#{{ dialog.id }}</dd></div>
        <div><dt>网关版本</dt><dd>{{ dialog.gatewayRevision }}</dd></div>
        <div v-if="dialog.level"><dt>原处置级别</dt><dd>L{{ dialog.level }} · {{ spearStateLabel(dialog) }}</dd></div>
        <div v-if="dialog.bindingId"><dt>工作负载绑定</dt><dd>#{{ dialog.bindingId }}</dd></div>
      </dl>
      <p v-if="dialog.scopeType === 'dedicated'">提前结束本条记录对专用绑定下凭据的限制，包括恢复期限流。其他记录和网关授权仍有效。</p>
      <p v-else>仅提前解除本次凭据隔离。原有网关授权仍有效，后台继续自动监测。</p>
      <p v-if="dialog.level && dialog.level >= 4">终端解除以独立回执为准。请在记录中核对结果。</p>
      <template #footer>
        <button class="ad-button" :disabled="busy" @click="dialog = undefined">取消</button>
        <button class="ad-button ad-primary" :disabled="busy || !release" @click="releaseHold">{{ busy ? '提交中…' : dialog.level ? '确认解除限制' : '确认解除隔离' }}</button>
      </template>
    </DefenseDialog>
  </div>
</template>
