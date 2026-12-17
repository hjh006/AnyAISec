<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { request, workspacePath, type Workspace } from './api'
import { channelPath, type AutomationStatus } from './automation-center'
import { count, labels, operationNames, signals, stageLabels, stamp, techLabels, observationTitle, vectorSources, type DefenseObservation, type ObserverMethod, type VectorSource, type DefenseOverview } from './ai-defense'
import { useWorkspaceTask } from './useWorkspaceTask'
import { showToast } from './toast'
import { useDefensePage } from './useDefensePage'
import DefensePager from './DefensePager.vue'
import DefenseNotify from './DefenseNotify.vue'
import DefenseCollectorSetup from './DefenseCollectorSetup.vue'
import DefenseDialog from './DefenseDialog.vue'
import Icon from './Icon.vue'

const props = defineProps<{ workspace: Workspace; overview: DefenseOverview; alerts: boolean }>()
const emit = defineEmits<{ reload: []; sessionExpired: []; inspect: [id:number, anchor:number] }>()
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const owner = computed(() => props.workspace.role === 'owner')
const panel = ref<'create' | 'token' | 'revoke' | ''>('')
const name = ref('')
const mode = ref<ObserverMethod>('listen')
const engine = ref<VectorSource>('qdrant')
const activity = ref(false)
const priority = ref(2)
const token = ref('')
const reveal = ref(false)
const copied = ref(false)
const target = ref<{ id:number; name:string }>()
const status = shallowRef<AutomationStatus>()
const feed = ref('observations')
const sourceFilter = ref(0)
const path = props.alerts ? '/ai-defense/alert-readers' : '/ai-defense/observers'
const { run, send, busy, error } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
// A background inventory can be slow. Keep enrolment usable while it loads.
const { run:runStatus, read, busy:checking, error:statusError } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const sources = computed(() => props.overview.observers)
const readers = computed(() => props.overview.readers)
const { rows:results, page, facet, next, move, load, loading, error:pageError, scroll } = useDefensePage<DefenseObservation>(
  props.workspace.slug,'observations',() => props.overview.asOf,() => emit('sessionExpired'),sourceFilter,
  () => !props.alerts && feed.value === 'observations',
)
const available = computed(() => status.value?.channels.filter(c => !['reports','assessment'].includes(c.kind)) ?? [])
const controller = new AbortController()
const accessName = computed(() => props.alerts ? '告警订阅' : '观测来源')
const channels = [
  ['OTLP/HTTP 与 gRPC', '链路和日志', 'HTTP 支持 /v1/traces 和 /v1/logs 的 Protobuf 与 JSON，gRPC 支持原生 Export 接口。两者都可用 gzip。'],
  ['CloudEvents / OCSF', '结构化安全事件', '向 /v1/events 发送结构化 CloudEvents 1.0、OCSF 检测发现 2004 或规范化事件。'],
  ['模型与应用日志', 'JSON、JSONL 与 SSE', '识别 OpenAI 兼容响应、Anthropic、Gemini、Bedrock、Dify 和 LiteLLM 记录。支持部分模型的完整流式回复。'],
  ['只读抽检', '向量与检索服务', '按指定字段检查 Qdrant、Milvus、Weaviate、Chroma、Elasticsearch 和 OpenSearch 的知识文档。'],
] as const
function getStatus() {
  if (props.alerts || checking.value || panel.value) return
  runStatus(async () => { status.value = await read<AutomationStatus>('/automation/status') })
}
onMounted(getStatus)
watch(() => props.overview.asOf, getStatus)
onBeforeUnmount(() => { token.value = ''; controller.abort() })
function create() {
  if (!owner.value || busy.value) return
  closePanel()
  name.value = ''
  mode.value = 'listen'
  engine.value = 'qdrant'
  priority.value = 2
  activity.value = false
  panel.value = 'create'
}
defineExpose({ create, busy })
function closePanel() {
  token.value = ''
  reveal.value = copied.value = false
  panel.value = ''
  error.value = ''
  target.value = undefined
}
function enroll() {
  if (!owner.value || !name.value.trim() || panel.value !== 'create') return
  run(async () => {
    const data = props.alerts ? { name:name.value.trim(), maxPriority:priority.value } :
      { name:name.value.trim(), mode:mode.value === 'vector' ? 'import' : mode.value, requireActivity:activity.value }
    const response = await send<{ token:string }>(path, data)
    if (controller.signal.aborted) return
    token.value = response.token
    panel.value = 'token'
    emit('reload')
  })
}
async function copyToken() {
  try {
    await navigator.clipboard.writeText(token.value)
    copied.value = true
    error.value = ''
  } catch { error.value = '剪贴板不可用，请选择显示后手动复制。' }
}
function confirmRevoke(row: { id:number; name:string }) {
  target.value = row
  error.value = ''
  panel.value = 'revoke'
}
function revoke() {
  if (!target.value || !owner.value) return
  const id = target.value.id
  run(async () => {
    await request<void>(workspacePath(props.workspace.slug) + path + '/' + id, { method:'DELETE', signal:controller.signal })
    closePanel()
    sourceFilter.value = 0
    emit('reload')
    showToast({ title:accessName.value + '已撤销', tone:'success' })
  })
}
async function requireEvents(id: number, value: boolean) {
  run(async () => {
    await send<void>('/automation/listeners/policy', { channel:'ai_observer', sourceId:id, requireActivity:value }, 'PUT')
    emit('reload')
    showToast('观测要求已更新')
  })
}
</script>

<template>
  <p v-if="error && !panel" role="alert" class="ad-banner">{{ error }}</p>
  <p v-if="statusError && !panel" role="alert" class="ad-banner">采集状态暂时无法读取。{{ statusError }} <button class="ad-link" :disabled="checking" @click="getStatus">重试</button></p>
  <template v-if="alerts">
    <div class="ad-columns">
      <section class="ad-panel ad-padded">
        <h2>同步到安全运营系统</h2>
        <p>用独立订阅密钥拉取近 7 天内变更的预警。每条预警只同步最新状态和累计命中，接收确认不会触发隔离、认领或结案。</p>
        <div v-if="!owner" class="ad-note">订阅密钥由工作区负责人管理。</div>
        <div v-else-if="!readers.length" class="ad-empty">
          <Icon name="integrations"/><strong>尚未创建告警订阅</strong>
          <p>为每套接收系统单独创建密钥，分别确认接收进度。</p>
          <button class="ad-link" @click="create">创建第一个订阅</button>
        </div>
        <div v-for="sub in readers" :key="sub.id" class="ad-block">
          <div class="ad-between"><strong>{{ sub.name }}</strong><button class="ad-link ad-destructive" @click="confirmRevoke(sub)">撤销</button></div>
          <p>{{ sub.authorized ? '已授权' : '授权已失效' }} · {{ sub.maxPriority === 1 ? '仅 P1' : 'P1 至 P' + sub.maxPriority }}</p>
          <dl class="ad-facts">
            <div><dt>最近拉取</dt><dd>{{ stamp(sub.lastReadAt) }}</dd></div>
            <div><dt>最近确认</dt><dd>{{ stamp(sub.lastAckAt) }}</dd></div>
          </dl>
        </div>
      </section>
      <aside class="ad-panel ad-padded ad-aside">
        <h2>主动通知</h2>
        <DefenseNotify />
        <a class="ad-link" :href="home+'ai-defense?tab=collection'">前往采集接入下载中继程序 ↗</a>
        <details class="ad-help">
        <summary>由接收系统拉取 CloudEvents 1.0</summary>
        <p>请求头使用 Authorization Bearer 订阅密钥。请通过 HTTPS 访问。</p>
        <h3>1　拉取批次</h3><code>GET /api/v1/ai-alerts?limit=50</code>
        <p>按 source 和 id 去重，先保存事件，再取 data 中的 caseId 与 revision 确认接收。</p>
        <h3>2　确认已接收</h3><code>POST /api/v1/ai-alerts/ack</code>
        <pre>{"items":[{"caseId":123,"revision":2}]}</pre>
        <p>示例编号需替换为实际响应。未确认的记录下次仍会返回，单批最多 100 条。</p>
        </details>
      </aside>
    </div>
  </template>
  <template v-else>
    <section class="ad-panel">
      <div class="ad-panel-head">
        <div>
          <h2>AI 观测来源 <small>{{ sources.length }} / 50</small></h2>
          <p>客户侧解析调用并提取风险类别。平台只接收结构化结果，观测明细保留 7 天。</p>
        </div>
        <div class="ad-count"><strong>{{ count(overview.metrics.observations) }}</strong><small>近 24 小时事件</small></div>
      </div>
      <details class="ad-help" :open="!sources.length">
        <summary>下载采集器 · 查看协议与接入示例</summary>
        <div class="ad-protocols">
          <div v-for="[name,detail,info] in channels" :key="name"><strong>{{ name }}</strong><small>{{ detail }}</small><p>{{ info }}</p></div>
        </div>
        <DefenseCollectorSetup />
      </details>
      <div v-if="sources.length" class="ad-grid-scroll" role="region" aria-label="已授权来源" tabindex="0">
        <table class="ad-table ad-source-table">
          <thead><tr><th>来源</th><th>状态</th><th>最近心跳</th><th>最近业务事件</th><th>累计接收</th><th>静默预警</th><th v-if="owner">操作</th></tr></thead>
          <tbody><tr v-for="source in sources" :key="source.id">
            <td><strong>{{ source.name }}</strong><small>#{{ source.id }} · {{ source.mode === 'listen' ? '持续监听' : '主动采集' }}</small></td>
            <td><span class="ad-dot" :data-tone="['online','received'].includes(source.status) ? 'good' : source.status === 'waiting' ? 'normal' : 'warn'">{{ stageLabels[source.status] }}</span></td>
            <td>{{ source.mode === 'import' ? '无需心跳' : stamp(source.listenerAt) }}</td>
            <td>{{ stamp(source.lastObservedAt) }}<small v-if="source.lastReceivedAt">入库 {{ stamp(source.lastReceivedAt) }}</small></td>
            <td>{{ count(source.count) }}</td>
            <td><button v-if="owner" class="ad-link" :aria-label="source.name+' 24 小时静默预警'" :aria-pressed="source.requireActivity"
               :disabled="busy" @click="requireEvents(source.id, !source.requireActivity)">{{ source.requireActivity ? '24 小时' : '未开启' }}</button>
              <span v-else>{{ source.requireActivity ? '24 小时' : '未开启' }}</span></td>
            <td v-if="owner"><button class="ad-link ad-destructive" :disabled="busy" @click="confirmRevoke(source)">撤销</button></td>
          </tr></tbody>
        </table>
      </div>
      <div v-else class="ad-empty">
        <strong>接入首个模型或智能体应用</strong>
        <p>按应用或环境分配密钥。监听进程连续 3 分钟无心跳会产生预警。</p>
        <button v-if="owner" class="ad-link" @click="create">创建观测来源</button>
        <span v-else>请联系工作区负责人创建来源。</span>
      </div>
    </section>
    <section class="ad-panel">
      <div class="ad-tools">
        <div class="ad-group">
          <button :aria-pressed="feed === 'observations'" @click="feed='observations'">最近事件</button>
          <button :aria-pressed="feed === 'coverage'" @click="feed='coverage'">其他采集通道</button>
        </div>
        <div v-if="feed === 'observations'" class="ad-actions">
          <select v-model="facet" aria-label="按检查结果筛选">
            <option value="all">全部事件</option><option value="risk">有风险信号</option>
            <option value="linked">有链路标识</option><option value="knowledge_scan">知识库抽检</option>
            <option v-for="v in ['metadata','absent','sampled','limited']" :key="v" :value="v">{{ stageLabels[v] }}</option>
          </select>
          <select v-if="sources.length" v-model.number="sourceFilter" aria-label="按观测来源筛选">
            <option :value="0">全部来源</option><option v-for="o in sources" :key="o.id" :value="o.id">{{ o.name }}</option>
          </select>
        </div>
        <a v-else class="ad-link" :href="home+'automation-center'">自动化中心 ↗</a>
      </div>
      <template v-if="feed === 'observations'">
        <div v-if="results.length" ref="scroll" class="ad-grid-scroll" role="region" aria-label="最近观测明细" tabindex="0">
          <table class="ad-table ad-source-table">
            <thead><tr><th>时间与来源</th><th>框架与格式</th><th>环节与服务方</th><th>检查结果</th><th>采样范围</th><th>输入 / 输出 Token</th><th>关联预警</th></tr></thead>
            <tbody><tr v-for="item in results" :key="item.id">
              <td>{{ stamp(item.observedAt) }}<small>{{ sources.find(s => s.id === item.sourceId)?.name || '已撤销来源 #' + item.sourceId }}</small></td>
              <td>{{ observationTitle(item) }}<small>{{ item.operation === 'knowledge_scan' ? '只读抽检' : item.framework === 'other' ? '未标明框架' : techLabels[item.format] }}</small></td>
              <td>{{ operationNames[item.operation] }}<small v-if="item.operation !== 'knowledge_scan'">{{ techLabels[item.provider] || item.provider }}</small></td>
              <td>{{ signals[item.signal] }}<small class="ad-warn" v-if="item.contextRisk && item.signal !== 'injection'">可疑指令</small><small>{{ labels(item.categories) || stageLabels[item.outcome] }}</small></td>
              <td>{{ stageLabels[item.inspection] }}</td>
              <td>{{ item.operation === 'knowledge_scan' ? '不适用' : item.inputTokens || item.outputTokens ? count(item.inputTokens) + ' / ' + count(item.outputTokens) : '未报告' }}</td>
              <td>
                <button v-if="item.chainCaseId" class="ad-link" @click="emit('inspect',item.chainCaseId,item.id)">链路 #{{ item.chainCaseId }}</button>
                <button v-else-if="item.caseId" class="ad-link" @click="emit('inspect',item.caseId,item.id)">预警 #{{ item.caseId }}</button>
                <span v-else>—</span>
              </td>
            </tr></tbody>
          </table>
        </div>
        <div v-else-if="!pageError" class="ad-empty">{{ loading ? '正在读取观测…' : '最近 7 天没有匹配的观测。' }}</div>
        <DefensePager :page="page" :days="7" :next="next" :loading="loading" :error="pageError" @move="move" @reload="load()"/>
      </template>
      <div v-else class="ad-channel-list">
        <a v-for="ch in available" :key="ch.kind" :href="home+channelPath(ch.kind)">
          <div><strong>{{ ch.label }}</strong><small>{{ ch.total ? '已配置 ' + ch.total + ' · 正常 ' + ch.healthy + ' · 待关注 ' + ch.attention : '尚未配置' }}</small></div>
          <Icon name="arrow" />
        </a>
      </div>
    </section>
  </template>
<DefenseDialog v-if="panel" :title="panel === 'token' ? '保存一次性密钥' : (panel === 'create' ? '创建' : '撤销') + accessName" :busy="busy" @close="closePanel">
    <form v-if="panel === 'create'" id="ad-enroll" class="ad-form" @submit.prevent="enroll">
      <label>{{ alerts ? '订阅名称' : '来源别名' }}
        <input v-model.trim="name" required maxlength="80" autocomplete="off" :placeholder="alerts ? '例如，安全运营平台' : '例如，客服助手生产环境'" />
      </label>
      <p>使用便于辨认的别名，请勿填写个人信息、地址或密钥。</p>
      <label v-if="alerts">同步范围
        <select v-model.number="priority"><option :value="1">仅 P1</option><option :value="2">P1 和 P2</option><option :value="3">全部优先级</option></select>
      </label>
      <template v-else>
        <label>接入方式
          <select v-model="mode"><option value="listen">持续监听 · 本机 OTLP 与事件接口</option><option value="import">事件文件 · 单次导入</option><option value="vector">知识库 · 只读抽检</option></select>
        </label>
        <label v-if="mode === 'vector'">知识库类型
          <select v-model="engine"><option v-for="id in vectorSources" :key="id" :value="id">{{ techLabels[id] }}</option></select>
        </label>
        <p v-if="mode === 'vector'">在客户侧明确指定可读的集合和文本字段。只上报抽检结果，不向平台提供知识库密钥。</p>
        <label class="ad-check"><input v-model="activity" type="checkbox"/>连续 24 小时未观测到业务事件时预警</label>
      </template>
    </form>
    <template v-if="panel === 'token'">
      <p>仅显示一次，请保存到客户环境的密钥管理工具。关闭后无法找回。</p>
      <div class="ad-key">
        <input aria-label="一次性密钥" autocomplete="off" readonly :type="reveal ? 'text' : 'password'" :value="token" @focus="($event.target as HTMLInputElement).select()" />
        <button class="ad-link" @click="reveal = !reveal">{{ reveal ? '隐藏' : '显示' }}</button>
        <button class="ad-link" @click="copyToken">{{ copied ? '已复制' : '复制' }}</button>
      </div>
      <DefenseCollectorSetup v-if="!alerts" :fixed="mode" :engine="engine" />
      <template v-else>
        <p>可使用此密钥拉取 CloudEvents，或在客户侧启动通知中继。</p>
        <DefenseNotify />
      </template>
    </template>
    <template v-if="panel === 'revoke'">
      <strong>{{ target?.name }} · #{{ target?.id }}</strong>
      <p>撤销后此密钥立即失效，{{ alerts ? '接收系统无法继续拉取和确认预警。' : '采集器将停止上报，未送达的队列需要在客户端处理。' }}历史记录按原期限保留。</p>
    </template>
    <p v-if="error" class="ad-banner" role="alert">{{ error }}</p>
    <template #footer>
      <button class="ad-button" :disabled="busy" @click="closePanel">{{ panel === 'token' ? '我已保存' : '取消' }}</button>
      <button v-if="panel === 'create'" type="submit" form="ad-enroll" class="ad-button ad-primary" :disabled="busy || !name">创建并获取密钥</button>
      <button v-if="panel === 'revoke'" class="ad-button ad-danger" :disabled="busy" @click="revoke">确认撤销</button>
    </template>
  </DefenseDialog>
</template>
