<script setup lang="ts">
import { computed, onMounted, reactive, ref, shallowRef } from 'vue'
import { formatDate, roleLabels, type Workspace } from './api'
import { controlNames, controlPath, monitorStates, renewalNames, type Monitor, type Renewal } from './automation-center'
import { useWorkspaceTask } from './useWorkspaceTask'
import { useAnimatedNumber } from './useVisualEffects'
import RadialGauge from './RadialGauge.vue'
import Icon from './Icon.vue'

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const { read, send, run, busy, error, notice } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const owner = computed(() => props.workspace.role === 'owner')
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const endpoint = '/ai-security/automation'
const modes = { automatic: '自动巡检', interval: '固定间隔', manual: '手动巡检' }
const labels = { gap: '有缺口', observed: '已覆盖', not_applicable: '不适用' }
const monitor = shallowRef<Monitor>()
const editing = ref(false)
const draft = reactive({ mode: 'automatic' as Monitor['mode'], intervalMinutes: 15, renewalDays: 30 })
const dirty = computed(() => monitor.value && (monitor.value.mode !== draft.mode || monitor.value.intervalMinutes !== draft.intervalMinutes || monitor.value.renewalDays !== draft.renewalDays))
const check = computed(() => monitor.value?.lastCheck)
const controls = computed(() => check.value?.controls || [])
const gaps = computed(() => controls.value.filter(c => c.status === 'gap'))
const covered = computed(() => controls.value.filter(c => c.status === 'observed').length)
const applicable = computed(() => covered.value + gaps.value.length)
const marketReview = computed(() => check.value?.marketReview)
const expiringTotal = computed(() => (check.value?.renewals || []).reduce((sum, item) => sum + item.dueSoon + item.expired + item.missingOrInvalid, 0))
const animCovered = useAnimatedNumber(covered)
const animGaps = useAnimatedNumber(computed(() => gaps.value.length))
const animExpiring = useAnimatedNumber(expiringTotal)
const selected = ref('all')
const filterOptions = computed(() => [
  { id: 'all', label: '全部', count: controls.value.length },
  { id: 'gap', label: '缺口', count: gaps.value.length },
  { id: 'observed', label: '已覆盖', count: covered.value },
  { id: 'not_applicable', label: '不适用', count: controls.value.length - gaps.value.length - covered.value },
])
const visible = computed(() => [...gaps.value, ...controls.value.filter(c => c.status !== 'gap')]
  .filter(c => selected.value === 'all' || selected.value === c.status))
const advice = computed(() => new Map(monitor.value?.actions?.map(item => [item.code, item])))
function renewalTotal(item: Renewal) {
  return item.current + item.dueSoon + item.expired + item.missingOrInvalid
}
function load() {
  return run(async () => {
    monitor.value = await read<Monitor>(endpoint)
    editing.value = false
  })
}
function editPolicy() {
  if (!monitor.value) return
  const { mode, intervalMinutes, renewalDays } = monitor.value
  Object.assign(draft, { mode, intervalMinutes, renewalDays })
  editing.value = true
}
function save() {
  const current = monitor.value
  if (!current || !owner.value || !dirty.value) return
  return run(async () => {
    monitor.value = await send<Monitor>(endpoint, { revision: current.revision, ...draft }, 'PUT')
    editing.value = false
  }, '巡检计划已更新。')
}
function inspect() {
  return run(async () => {
    monitor.value = await send<Monitor>(endpoint + '/check', {})
  }, '已按当前发布目录完成巡检。')
}
function suggestion(code: string) {
  if (code === 'gateway_catalog_binding') return '核对已发布的目录和网关版本，预览绑定影响。'
  if (code === 'gateway_application_identity') return '为应用选择已获双向授权的调用主体。'
  if (code === 'intake_capacity') return '核对接收容量，按需登记客户节点的凭证摘要。'
  return advice.value.get(code)?.guidance
}
onMounted(load)
</script>

<template>
  <div class="ac-stack" :aria-busy="busy">
    <section class="ac-sheet">
      <header class="ac-bar">
        <div><h2>AI 安全巡检 <span v-if="monitor" class="ac-chip" :class="monitor.state === 'observed' ? 'is-good' : 'is-warm'">{{ monitorStates[monitor.state] || '待确认' }}</span></h2>
          <p v-if="monitor">{{ modes[monitor.mode] }} · {{ monitor.mode === 'manual' ? '仅按需运行' : '每 ' + monitor.intervalMinutes + ' 分钟' }} · 提前 {{ monitor.renewalDays }} 天提醒</p>
          <p v-else role="status">{{ busy ? '正在读取巡检快照…' : '未读取到巡检快照' }}</p>
        </div>
        <div class="ac-actions" v-if="!editing">
          <button class="ac-link" type="button" :disabled="busy" @click="load">刷新</button>
          <button v-if="owner && monitor" type="button" class="button button-secondary" :disabled="busy" @click="editPolicy">调整计划</button>
          <button v-if="monitor && (owner || workspace.role === 'operator')" type="button" class="button button-primary"
            :disabled="busy || monitor.state === 'awaiting_publication'" @click="inspect">立即巡检</button>
        </div>
      </header>
      <p v-if="monitor?.workerFailures" class="ac-warning" role="alert">
        后台巡检最近连续异常 {{ monitor.workerFailures }} 次。{{ monitor.workerRetryAt ? '系统将于 ' + formatDate(monitor.workerRetryAt) + ' 自动重试；也可手动触发立即巡检。' : '请核对发布目录或手动触发巡检。' }}
      </p>
      <form v-if="editing && monitor && owner" class="ac-form ac-inset" @submit.prevent="save">
        <fieldset :disabled="busy">
          <legend>调整巡检计划</legend>
          <div class="ac-fields">
            <label class="field">巡检方式<select v-model="draft.mode"><option v-for="(name, code) in modes" :key="code" :value="code">{{ name }}</option></select></label>
            <label class="field">{{ draft.mode === 'manual' ? '快照有效期' : '巡检间隔' }}（分钟）<input type="number" min="5" max="1440" v-model.number="draft.intervalMinutes" required /></label>
            <label class="field">到期前提醒（天）<input type="number" min="1" max="90" v-model.number="draft.renewalDays" required /></label>
          </div>
          <p class="ac-note">{{ draft.mode === 'automatic' ? '自动模式会在授权临近到期或配置变化时提前巡检。' : draft.mode === 'interval' ? '按固定间隔运行，配置变化时不提前巡检。' : '手动模式停止定时巡检。快照超时后需手动更新。' }}</p>
          <div class="ac-actions">
            <button class="button button-primary" :disabled="!dirty" type="submit">保存计划</button>
            <button class="button button-secondary" type="button" @click="editing = false">取消</button>
            <button type="button" class="ac-link" @click="Object.assign(draft, { mode: 'automatic', intervalMinutes: 15, renewalDays: 30 })">填入推荐值</button>
          </div>
        </fieldset>
      </form>
      <div v-if="check" class="ac-monitor-hero">
        <div class="ac-market-kpi glass-spotlight" :data-tone="gaps.length ? 'warn' : 'good'">
          <RadialGauge :value="covered" :total="Math.max(1, applicable)" :size="52" :stroke="4.8" :tone="gaps.length ? 'blue' : 'good'" />
          <div>
            <span>适用控制已覆盖</span>
            <strong>{{ animCovered.toLocaleString('zh-CN') }} <em>/ {{ applicable.toLocaleString('zh-CN') }}</em></strong>
            <small>共 {{ controls.length }} 项技术控制</small>
          </div>
        </div>
        <div class="ac-market-kpi glass-spotlight" :data-tone="gaps.length ? 'warn' : 'good'">
          <div>
            <span>待补齐控制缺口</span>
            <strong :class="{ 'ac-warn': gaps.length }">{{ animGaps.toLocaleString('zh-CN') }}</strong>
            <small>{{ gaps.length ? '请按下方优先级逐项补齐' : '当前快照暂无缺口' }}</small>
          </div>
        </div>
        <div class="ac-market-kpi glass-spotlight" :data-tone="expiringTotal ? 'warn' : 'teal'">
          <div>
            <span>授权与证据异常</span>
            <strong :class="{ 'ac-warn': expiringTotal }">{{ animExpiring.toLocaleString('zh-CN') }}</strong>
            <small>含临期、已过期与缺失项</small>
          </div>
        </div>
        <a class="ac-market-kpi ac-market-kpi-link glass-spotlight" :data-tone="monitor?.healthyGatewayNow ? 'good' : 'warn'" :href="home + 'ai-gateway?tab=nodes'">
          <div>
            <span>实时网关节点健康 <Icon name="arrow" /></span>
            <strong>{{ monitor?.healthyGatewayNow ? '在线健康' : '无近期心跳' }}</strong>
            <small>按查询时 90 秒窗口实时计算</small>
          </div>
        </a>
      </div>
      <div v-if="monitor" class="ac-facts">
        <div class="glass-spotlight"><span>上次巡检</span><strong>{{ check ? formatDate(check.asOf) : '尚未运行' }}</strong></div>
        <div class="glass-spotlight"><span>{{ monitor.workerRetryAt ? '安排重试' : '下次巡检' }}</span><strong>{{ monitor.workerRetryAt || monitor.nextCheckAt ? formatDate((monitor.workerRetryAt || monitor.nextCheckAt)!) : '未排期' }}</strong></div>
        <div class="glass-spotlight"><span>发布目录 / 网关</span><strong>{{ check ? '目录 v' + check.publishedRevision + ' · ' + (check.gatewayRevision ? '网关 v' + check.gatewayRevision : '网关未绑定') : '等待首次巡检' }}</strong></div>
        <div class="glass-spotlight"><span>市场复核范围</span><a :href="home + 'automation-center?tab=markets'">{{ marketReview ? '已纳入 ' + marketReview.selected + ' 个市场' : '查看复核范围' }} <Icon name="arrow" /></a></div>
      </div>
    </section>
    <p v-if="error" role="alert" class="message message-error">{{ error }}</p>
    <p v-if="notice" role="status" class="message message-success">{{ notice }}</p>
    <template v-if="check">
      <section v-if="marketReview" class="ac-sheet">
        <header class="ac-bar">
          <div>
            <h2>市场复核快照摘要 <span v-if="marketReview.refreshRequired" class="ac-chip is-warm">资料待更新</span><span v-else-if="marketReview.catalogVersion" class="ac-chip is-blue">目录 {{ marketReview.catalogVersion }}</span></h2>
            <p>巡检自动合并配置的服务市场与已识别模型处理地；技术观测通过不替代属地法律适用判断。</p>
          </div>
          <a class="button button-secondary" :href="home + 'automation-center?tab=markets'">打开全球市场复核 <Icon name="arrow" /></a>
        </header>
        <div class="ac-facts">
          <div class="glass-spotlight"><span>覆盖市场</span><strong>{{ marketReview.selected }} 个</strong></div>
          <div class="glass-spotlight"><span>复核任务组</span><strong>{{ marketReview.reviewTaskGroups }} 组</strong></div>
          <div class="glass-spotlight"><span>缺当地专项资料</span><strong :class="{ 'ac-warn': marketReview.missingLocalSources }">{{ marketReview.missingLocalSources ?? 0 }} 个</strong></div>
          <div class="glass-spotlight"><span>立法 / 政策动向</span><strong>{{ marketReview.developments ?? 0 }} 个市场</strong></div>
          <div class="glass-spotlight"><span>未知处理地模型</span><strong :class="{ 'ac-warn': marketReview.unresolvedModelRegions }">{{ marketReview.unresolvedModelRegions }} 个</strong></div>
          <div v-if="marketReview.reviewDue" class="glass-spotlight"><span>建议资料复核日</span><strong :class="{ 'ac-warn': marketReview.refreshRequired }">{{ marketReview.reviewDue }}</strong></div>
        </div>
      </section>
      <section class="ac-sheet">
        <header class="ac-bar">
          <div><h2>技术控制</h2><p>巡检快照 · 目录 v{{ check.publishedRevision }} · {{ check.gatewayRevision ? '网关 v' + check.gatewayRevision : '网关未绑定' }}</p></div>
          <div class="ac-options" role="group" aria-label="控制状态">
            <button v-for="option in filterOptions" :key="option.id" :aria-pressed="selected === option.id" type="button" @click="selected = option.id">{{ option.label }} {{ option.count }}</button>
          </div>
        </header>
        <div v-if="visible.length" class="ac-scroll" tabindex="0" role="region" aria-label="技术控制明细">
          <table class="ac-table ac-control-table">
            <thead><tr><th scope="col">控制项</th><th scope="col">状态</th><th scope="col">已覆盖 / 目标</th><th scope="col">处理建议</th><th scope="col">操作</th></tr></thead>
            <tbody><tr v-for="c in visible" :key="c.code">
              <th scope="row">{{ controlNames[c.code] || c.code }}<small v-if="advice.has(c.code)">{{ roleLabels[advice.get(c.code)!.role] }} · {{ advice.get(c.code)!.priority === 'urgent' ? '优先处理' : '待核对' }}</small></th>
              <td><span class="ac-chip" :class="c.status === 'gap' ? 'is-warm' : c.status === 'observed' ? 'is-good' : ''">{{ labels[c.status] }}</span></td>
              <td class="ac-number">{{ c.required ? c.observed + ' / ' + c.required : '—' }}</td>
              <td>{{ c.status === 'gap' ? suggestion(c.code) || '核对当前配置与证据。' : c.status === 'observed' ? '当前快照已覆盖。' : '当前目录无适用对象。' }}</td>
              <td><a class="ac-link" :href="home + controlPath(c.code, owner)">{{ c.status === 'gap' ? '去核对' : '查看' }} <Icon name="arrow" /></a></td>
            </tr></tbody>
          </table>
        </div>
        <p v-else class="ac-empty">当前筛选下没有控制项。</p>
      </section>
      <section class="ac-sheet">
        <header class="ac-bar"><div><h2>授权与证据有效期</h2><p>提前 {{ monitor?.renewalDays }} 天提醒。到期前请重新核实授权与扫描签名。</p></div>
          <a class="ac-link" :href="home + (owner ? 'automation-center?tab=setup' : 'ai-security/inventory')">核对证据 <Icon name="arrow" /></a>
        </header>
        <div class="ac-scroll" tabindex="0" role="region" aria-label="授权与证据有效期">
          <table class="ac-table"><thead><tr><th>证据</th><th>健康分布</th><th>有效</th><th>即将到期</th><th>已过期</th><th>缺失或无效</th><th>最早到期</th></tr></thead>
            <tbody><tr v-for="item in check.renewals" :key="item.kind"><th scope="row">{{ renewalNames[item.kind] || item.kind }}<small v-if="advice.get('renew_' + item.kind)">{{ advice.get('renew_' + item.kind)?.guidance }}</small></th>
              <td>
                <div v-if="renewalTotal(item) > 0" class="ac-renewal-bar" :title="'有效 ' + item.current + ' · 临期 ' + item.dueSoon + ' · 过期 ' + item.expired + ' · 缺失 ' + item.missingOrInvalid">
                  <i v-if="item.current" data-state="healthy" :style="{ flex: item.current }"></i>
                  <i v-if="item.dueSoon" data-state="attention" :style="{ flex: item.dueSoon }"></i>
                  <i v-if="item.expired" data-state="danger" :style="{ flex: item.expired }"></i>
                  <i v-if="item.missingOrInvalid" data-state="paused" :style="{ flex: item.missingOrInvalid }"></i>
                </div>
                <span v-else class="ac-faint">无对象</span>
              </td>
              <td class="ac-number">{{ item.current }}</td>
              <td class="ac-number" :class="{ 'ac-warn': item.dueSoon }">{{ item.dueSoon }}</td>
              <td class="ac-number" :class="{ 'ac-danger': item.expired }">{{ item.expired }}</td>
              <td class="ac-number">{{ item.missingOrInvalid }}</td>
              <td class="ac-time">{{ item.earliestExpiry ? formatDate(item.earliestExpiry) : '—' }}</td>
            </tr></tbody>
          </table>
        </div>
      </section>
    </template>
    <div v-else-if="monitor" class="ac-sheet ac-empty">{{ monitor.state === 'awaiting_publication' ? '请先发布 AI 目录。' : '暂无可用快照，请等待下一次巡检或联系负责人。' }} <a class="ac-link" :href="home + 'ai-security?tab=evaluations'">查看发布复核</a></div>
  </div>
</template>
