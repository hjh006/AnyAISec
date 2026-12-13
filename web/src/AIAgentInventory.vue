<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ApiError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import { useScenarioContext, withAIWorkflow } from './scenario-context'
import { namespaceRef, parseAgentSnapshot } from './agent-results'
import { parseResultJSON, randomReference } from './result-fields'
import './ai-security.css'

interface AgentAsset {
  id: string
  name: string
  platform: string
  environment: string
  owner?: string
  applicationId?: string
}

interface AgentSource {
  sourceId: string
  observedAt: string
  receivedAt: string
  importedBy: number
  stale: boolean
  assets: AgentAsset[]
}

interface AgentApplication {
  id: string
  name: string
  requireTask: boolean
  coverage: string
  lastReportAt?: string
  hasCurrentGateway: boolean
}

interface AgentPath {
  kind: string
  id: string
  name: string
  knowledgeBaseId?: string
  taskRequired?: boolean
  highImpact?: boolean
  gatewayScoped: boolean
}

interface AgentTask {
  id: string
  parentId?: string
  rootId: string
  principalId: string
  createdBy?: number
  credentialId: number
  workloadBindingId?: number
  workloadBindingRevision?: number
  status: string
  currentCatalog: boolean
  createdAt: string
  lastReceiptAt?: string
  lastReceiptSourceId?: number
  lastReceiptAuditSequence?: number
  lastReceiptKind?: string
  lastReceiptOutcome?: string
}

interface AgentInventory {
  checkedAt: string
  canImport: boolean
  applications: AgentApplication[]
  sources: AgentSource[]
  kubernetes: {
    sourceId: string
    namespace: string
    active: boolean
    deploymentCount?: number
    observedAt?: string
  }[]
  detail?: {
    applicationId: string
    principalId: string
    principals: { id: string; status: string; expiresAt?: string }[]
    paths: AgentPath[]
    tasks: AgentTask[]
    tasksTruncated: boolean
  }
}

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const { href } = useScenarioContext(props.workspace.slug)
const base = workspacePath(props.workspace.slug) + '/ai-security/inventory/agents'
const inventory = ref<AgentInventory>()
const applicationId = ref('')
const principalId = ref('')
const detail = computed(() => inventory.value?.detail?.applicationId === applicationId.value ? inventory.value.detail : undefined)
const selectedApp = computed(() => inventory.value?.applications?.find(app => app.id === applicationId.value))
const fileInput = ref<HTMLInputElement>()
const loading = ref(false)
const importing = ref(false)
const reading = ref(false)
const snapshot = ref<ReturnType<typeof parseAgentSnapshot>>()
const replaced = computed(() => inventory.value?.sources?.find(item => item.sourceId === snapshot.value?.sourceId))
const confirmEmpty = ref(false)
const error = ref('')
const importError = ref('')
const importNotice = ref('')
const sourceId = ref('feed-' + randomReference())
const pendingRevoke = ref('')
const namespace = ref('')
const sourceToken = ref('')
const showSourceToken = ref(false)
const updatingSource = ref(false)
const observedAgentCount = computed(() =>
  (inventory.value?.sources ?? []).reduce((sum, item) => sum + (item.assets?.length || 0), 0),
)
const activeK8sCount = computed(() =>
  (inventory.value?.kubernetes ?? []).filter(item => item.active).length,
)
const sourceError = ref('')
let loadController: AbortController | undefined
const life = new AbortController()

const coverageLabels: Record<string, string> = {
  observed_execution: '近 7 天有执行回执',
  reported: '近 7 天有来源上报',
  stale: '上报已超统计期',
  unverified: '运行覆盖待验证',
  disabled: '目录已停用',
}
const principalLabels: Record<string, string> = {
  catalog_eligible: '双向授权有效',
  disabled: '已停用',
  one_sided: '授权绑定不完整',
  lease_inactive: '租约缺失或到期',
}
const kindLabels: Record<string, string> = { model: '模型', rag: '检索', tool: '工具', document: '知识资料' }
const taskLabels: Record<string, string> = { active: '进行中', completed: '已完成', cancelled: '已停止', expired: '已到期' }
const outcomeLabels: Record<string, string> = { succeeded: '已成功', failed: '执行失败', blocked_output: '输出已阻断', unknown: '结果未知' }

function feedback(cause: unknown) {
  if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
  return cause instanceof ApiError && (cause.status === 403 || cause.status === 409)
    ? (cause.status === 403 ? '当前角色没有盘点或导入权限。' : '此来源已有同一时间或更晚的不同快照。')
    : describeError(cause)
}

async function load() {
  loadController?.abort()
  const controller = new AbortController()
  loadController = controller
  loading.value = true
  error.value = ''
  const params = new URLSearchParams()
  if (applicationId.value) params.set('applicationId', applicationId.value)
  if (principalId.value) params.set('principalId', principalId.value)
  try {
    const result = await request<AgentInventory>(base + (params.size ? '?' + params : ''), { signal: controller.signal })
    if (!controller.signal.aborted) inventory.value = result
  } catch (cause) {
    if (!controller.signal.aborted) error.value = feedback(cause)
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}

function selectApplication(id: string) {
  applicationId.value = id
  principalId.value = ''
  void load()
}

async function checkFile() {
  const file = fileInput.value?.files?.[0]
  if (importing.value || reading.value) return
  snapshot.value = undefined
  confirmEmpty.value = false
  importError.value = ''
  importNotice.value = ''
  if (!file || !inventory.value?.canImport) return
  reading.value = true
  try {
    if (file.size > 64 * 1024) {
      importError.value = '结果文件超过 64 KiB。请核对是否选择了客户侧处理后的文件。'
      return
    }
    const parsed = parseAgentSnapshot(parseResultJSON(await file.text()), inventory.value.applications ?? [])
    if (life.signal.aborted) return
    if (!parsed) {
      importError.value = '结果格式、资产引用或关联应用无效。请在客户侧重新生成，并仅关联已发布的应用。文件未上传。'
      return
    }
    snapshot.value = parsed
  } catch {
    importError.value = '无法读取 JSON 结果。请重新选择文件。'
  } finally {
    if (!snapshot.value && fileInput.value) fileInput.value.value = ''
    reading.value = false
  }
}

async function importManifest() {
  if (!inventory.value?.canImport || importing.value || reading.value || !snapshot.value) return
  const payload = parseAgentSnapshot(snapshot.value, inventory.value.applications ?? [])
  if (!payload) {
    importError.value = '关联应用已变更。请重新检查结果文件。'
    return
  }
  if (!payload.assets.length && !confirmEmpty.value) return
  importing.value = true
  importError.value = ''
  try {
    await request<void>(base + '/import', { method: 'POST', body: JSON.stringify(payload), signal: life.signal })
    importNotice.value = '已保存来源快照，共 ' + payload.assets.length + ' 项。'
    if (fileInput.value) fileInput.value.value = ''
    snapshot.value = undefined
    await load()
  } catch (cause) {
    if (!life.signal.aborted) importError.value = cause instanceof ApiError && cause.status === 400
      ? '请检查采集时间是否在最近 30 天内、应用是否已发布。' : feedback(cause)
  } finally {
    importing.value = false
  }
}

async function manageSource(source?: string) {
  if (updatingSource.value) return
  if (!inventory.value?.canImport) return
  if (!source && !namespaceRef(namespace.value.trim())) {
    sourceError.value = '请粘贴由客户侧生成的命名空间引用，以 ns- 开头，后接 40 位小写十六进制字符。'
    return
  }
  if (source && (pendingRevoke.value !== source || !inventory.value.kubernetes?.some(row => row.sourceId === source && row.active))) return
  sourceError.value = ''
  sourceToken.value = ''
  showSourceToken.value = false
  updatingSource.value = true
  try {
    if (source) {
      await request<void>(base + '/kubernetes/' + encodeURIComponent(source) + '/revoke', { method: 'POST', signal: life.signal })
    } else {
      const issued = await request<{ token: string }>(base + '/kubernetes', {
        method: 'POST', body: JSON.stringify({ sourceId: sourceId.value.trim(), namespace: namespace.value.trim() }),
        signal: life.signal,
      })
      sourceToken.value = issued.token
      sourceId.value = 'feed-' + randomReference()
      namespace.value = ''
    }
    pendingRevoke.value = ''
    await load()
  } catch (cause) {
    if (!life.signal.aborted) sourceError.value = feedback(cause)
  } finally {
    updatingSource.value = false
  }
}

onMounted(load)
onBeforeUnmount(() => {
  life.abort()
  loadController?.abort()
})
</script>

<template>
  <div class="section-stack ai-security-workspace">
    <header class="workbench-masthead">
      <div><h1>Agent 资产与授权</h1><p>按已发布应用检查主体、知识资料、模型、工具及有来源的任务记录。</p></div>
      <div class="page-actions">
        <a class="button button-secondary" :href="href(withAIWorkflow('ai-security/inventory', 'security'))">AI 应用资产</a>
        <a class="button button-secondary" :href="href(withAIWorkflow('ai-gateway?tab=tasks', 'security'))">网关任务与委托</a>
        <button class="button button-secondary" type="button" :disabled="loading" @click="load">刷新盘点</button>
      </div>
    </header>
    <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
    <p v-if="loading" class="message" role="status">正在核对盘点范围…</p>
    <template v-if="inventory">
      <section class="agents-kpi-strip" aria-label="Agent 资产与来源概览">
        <div class="agents-kpi-card glass-spotlight" data-tone="blue">
          <span>已发布 AI 应用</span>
          <strong>{{ (inventory.applications ?? []).length.toLocaleString('zh-CN') }}</strong>
          <small>已纳入目录核对范围</small>
        </div>
        <div class="agents-kpi-card glass-spotlight" data-tone="teal">
          <span>Kubernetes 采集源</span>
          <strong>{{ activeK8sCount.toLocaleString('zh-CN') }} <em>/ {{ (inventory.kubernetes ?? []).length.toLocaleString('zh-CN') }}</em></strong>
          <small>当前有效命名空间凭据</small>
        </div>
        <div class="agents-kpi-card glass-spotlight" data-tone="violet">
          <span>外部观察来源</span>
          <strong>{{ (inventory.sources ?? []).length.toLocaleString('zh-CN') }}</strong>
          <small>JSON 清单与 K8s 观察快照</small>
        </div>
        <div class="agents-kpi-card glass-spotlight" data-tone="good">
          <span>已登记 Agent 观察</span>
          <strong>{{ observedAgentCount.toLocaleString('zh-CN') }}</strong>
          <small>可追溯至来源快照</small>
        </div>
      </section>

      <section class="panel">
        <div class="panel-heading"><h2>应用与主体</h2><p>核对时间 {{ formatDate(inventory.checkedAt) }}</p></div>
        <div class="ai-security-body">
          <div v-if="(inventory.applications ?? []).length" class="agents-fields">
            <label class="field">已发布应用
              <select :value="applicationId" @change="selectApplication(($event.target as HTMLSelectElement).value)">
                <option value="">选择应用</option>
                <option v-for="app in inventory.applications" :key="app.id" :value="app.id">{{ app.name }} · {{ app.id }}</option>
              </select>
            </label>
            <label v-if="detail?.principals.length" class="field">目录主体
              <select v-model="principalId" @change="load">
                <option value="">选择主体</option>
                <option v-for="principal in detail.principals" :key="principal.id" :value="principal.id">
                  {{ principal.id }} · {{ principalLabels[principal.status] }}
                </option>
              </select>
            </label>
          </div>
          <p v-else class="empty-state">暂无已发布应用。</p>
          <p v-if="selectedApp" class="table-secondary">
            {{ coverageLabels[selectedApp.coverage] }}<template v-if="selectedApp.lastReportAt"> · 最近上报 {{ formatDate(selectedApp.lastReportAt) }}</template>
            · {{ selectedApp.hasCurrentGateway ? '已连到当前网关配置' : '当前网关配置未关联' }}
            <template v-if="selectedApp.requireTask"> · 需要任务授权</template>
          </p>
          <p v-if="detail && !detail.principals.length" class="table-secondary">该应用未关联已发布的主体。</p>
          <template v-if="detail && principalId && detail.principalId === principalId && !error">
            <h3>符合目录条件的授权路径</h3>
            <p class="table-secondary">执行时继续校验源端实际权限、任务、请求范围和数据策略。</p>
            <div v-if="detail.paths.length" class="table-scroll" role="region" aria-label="授权路径" tabindex="0">
              <table class="data-table agents-paths-table">
                <thead><tr><th scope="col">类型</th><th scope="col">目标</th><th scope="col">执行条件</th><th scope="col">网关范围</th></tr></thead>
                <tbody><tr v-for="path in detail.paths" :key="path.kind+':'+path.id">
                  <th scope="row">{{ kindLabels[path.kind] }}</th>
                  <td>{{ path.name }} <code>{{ path.id }}</code><span v-if="path.knowledgeBaseId" class="table-secondary"> · 知识库 {{ path.knowledgeBaseId }}</span></td>
                  <td>{{ [path.taskRequired && '任务', path.highImpact && '独立审批'].filter(Boolean).join('、') || '请求校验' }}</td>
                  <td><span class="badge" :class="path.gatewayScoped ? 'status-verified' : 'status-draft'">{{ path.gatewayScoped ? '在当前范围内' : '未列入当前范围' }}</span></td>
                </tr></tbody>
              </table>
            </div>
            <p v-else class="empty-state">该主体没有符合当前目录条件的路径。</p>
          </template>
        </div>
      </section>

      <section class="panel">
        <div class="panel-heading"><h2>Kubernetes 采集来源</h2></div>
        <div class="ai-security-body">
          <p class="table-secondary">每个来源绑定一个命名空间。客户节点只采集显式标记的 Deployment，真实命名空间和密钥留在本地。</p>
          <form v-if="inventory.canImport" class="agents-import" @submit.prevent="manageSource()">
            <details class="agents-import-help">
              <summary>如何生成命名空间引用</summary>
              <p class="table-secondary">在客户节点设置专用密钥 SCARLET_AGENT_INVENTORY_PRIVACY_KEY，替换示例中的 ai-pilot 后运行下方命令。</p>
              <pre class="ai-security-code">scarlet-ai-agent-inventory -namespace ai-pilot -namespace-ref</pre>
            </details>
            <label class="field">来源编号（自动生成）<input :value="sourceId" class="mono" readonly></label>
            <label class="field">命名空间引用<input v-model.trim="namespace" class="mono" required placeholder="ns- 开头的引用" :disabled="updatingSource" spellcheck="false" autocomplete="off"></label>
            <button class="button button-primary" :disabled="updatingSource" type="submit">创建采集凭据</button>
          </form>
          <p v-if="sourceError" class="message message-error" role="alert">{{ sourceError }}</p>
          <div v-if="sourceToken" class="agents-token-box">
            <label class="field">采集令牌仅在签发时显示
              <input class="mono" :value="sourceToken" :type="showSourceToken ? 'text' : 'password'" readonly spellcheck="false" autocomplete="off">
            </label>
            <div class="agents-actions">
              <button class="button button-secondary" type="button" :aria-pressed="showSourceToken" @click="showSourceToken = !showSourceToken">{{ showSourceToken ? '隐藏明文' : '临时显示' }}</button>
              <button class="button button-secondary" type="button" @click="sourceToken = ''; showSourceToken = false">清除令牌</button>
            </div>
          </div>
          <div v-if="(inventory.kubernetes ?? []).length" class="table-scroll agents-source" role="region" aria-label="Kubernetes 来源范围和上报" tabindex="0">
            <table class="data-table agents-k8s-table">
              <thead><tr><th scope="col">来源</th><th scope="col">命名空间</th><th scope="col" class="table-date">上次上报</th><th v-if="inventory.canImport" scope="col" class="table-actions">操作</th></tr></thead>
              <tbody><tr v-for="source in (inventory.kubernetes ?? [])" :key="source.sourceId">
                <th scope="row"><span class="mono">{{ source.sourceId }}</span> <span class="badge" :class="source.active ? 'status-verified' : 'status-draft'">{{ source.active ? '启用' : '已失效' }}</span></th>
                <td class="table-mono">{{ source.namespace }}</td>
                <td v-if="source.observedAt" class="table-date"><time :datetime="source.observedAt">{{ formatDate(source.observedAt) }}</time><span class="table-secondary">{{ (source.deploymentCount ?? 0).toLocaleString('zh-CN') }} 个 Deployment 已核对</span></td>
                <td v-else class="table-date table-secondary">尚无上报</td>
                <td v-if="inventory.canImport" class="table-actions"><div v-if="pendingRevoke === source.sourceId && source.active" class="agents-actions">
                  <button class="button button-danger" type="button" :disabled="updatingSource" @click="manageSource(source.sourceId)">确认撤销并停止上报</button>
                  <button class="button button-secondary" type="button" :disabled="updatingSource" @click="pendingRevoke = ''">取消</button>
                </div><button v-else-if="source.active" type="button" class="button button-danger" :disabled="updatingSource" @click="pendingRevoke = source.sourceId">撤销采集凭据</button><span v-else class="table-secondary">已撤销</span></td>
              </tr></tbody>
            </table>
          </div>
          <p v-else class="empty-state">暂无 Kubernetes 来源。</p>
        </div>
      </section>

      <section v-if="detail" class="panel">
        <div class="panel-heading"><h2>应用近期任务</h2><p v-if="detail.tasksTruncated">显示最近 {{ detail.tasks.length.toLocaleString('zh-CN') }} 个任务</p></div>
        <div class="ai-security-body">
          <div v-if="detail.tasks.length" class="table-scroll" role="region" aria-label="任务归因与执行证据" tabindex="0">
            <table class="data-table agents-tasks-table">
              <thead><tr><th scope="col">任务与委托</th><th scope="col">身份</th><th scope="col">最近执行回执</th></tr></thead>
              <tbody><tr v-for="task in detail.tasks" :key="task.id">
                <th scope="row"><code>{{ task.id }}</code> <span class="badge" :class="task.status === 'active' ? 'status-verified' : task.status === 'cancelled' ? 'status-danger' : task.status === 'expired' ? 'status-needs_work' : 'status-draft'">{{ taskLabels[task.status] || task.status || '待核对' }}</span>
                  <small class="agents-line">{{ formatDate(task.createdAt) }} · {{ task.currentCatalog ? '当前目录' : '历史目录' }}</small>
                  <small v-if="task.parentId" class="agents-line">父任务 <code>{{ task.parentId }}</code></small>
                </th>
                <td>主体 <code>{{ task.principalId }}</code><small class="agents-line">任务创建账号 {{ task.createdBy ? '#'+task.createdBy : '未记录' }}</small>
                  <small class="agents-line">当前执行凭据 #{{ task.credentialId }}
                    <template v-if="task.workloadBindingId"> · 工作负载 #{{ task.workloadBindingId }}<template v-if="task.workloadBindingRevision"> v{{ task.workloadBindingRevision }}</template></template>
                  </small>
                </td>
                <td v-if="task.lastReceiptAt">{{ kindLabels[task.lastReceiptKind || ''] }} <span class="badge" :class="task.lastReceiptOutcome === 'succeeded' || task.lastReceiptOutcome === 'allowed' ? 'status-verified' : task.lastReceiptOutcome === 'failed' || task.lastReceiptOutcome === 'blocked_output' || task.lastReceiptOutcome === 'blocked' || task.lastReceiptOutcome === 'denied' ? 'status-danger' : task.lastReceiptOutcome === 'held' ? 'status-needs_work' : 'status-draft'">{{ outcomeLabels[task.lastReceiptOutcome || ''] || task.lastReceiptOutcome || '待核对' }}</span>
                  <small class="agents-line">{{ formatDate(task.lastReceiptAt) }} · {{ task.lastReceiptAuditSequence ? '网关审计 #'+task.lastReceiptAuditSequence : '执行点来源 #'+task.lastReceiptSourceId }}</small>
                </td>
                <td v-else class="table-secondary">暂无当前来源的匹配回执</td>
              </tr></tbody>
            </table>
          </div>
          <p v-else class="empty-state">暂无网关任务。</p>
        </div>
      </section>

      <section class="panel">
        <div class="panel-heading"><h2>外部 Agent 观察</h2></div>
        <div class="ai-security-body">
          <form v-if="inventory.canImport" class="agents-import" @submit.prevent="importManifest">
            <p class="table-secondary agents-import-help">仅接受客户侧生成的 JSON 结果。每份最多 100 项、64 KiB，同一来源保留最近一次快照。</p>
            <label class="field">选择盘点结果
              <input ref="fileInput" type="file" accept=".json,application/json" required :disabled="reading || importing" @change="checkFile">
            </label>
            <button class="button button-primary" type="submit" :disabled="reading || importing || !snapshot || (!snapshot.assets.length && !confirmEmpty)">
              {{ reading ? '正在校验…' : importing ? '正在保存…' : replaced ? '确认更新快照' : '确认导入结果' }}
            </button>
            <div v-if="snapshot" class="agents-import-help agents-preview" role="status">
              <strong>{{ formatDate(snapshot.observedAt) }} · {{ snapshot.assets.length }} 项资产 · {{ snapshot.assets.filter(asset => asset.applicationId).length }} 项已关联应用</strong>
              <span class="mono">{{ snapshot.sourceId }}</span>
              <span v-if="replaced">将更新该来源的快照，当前有 {{ replaced.assets?.length || 0 }} 项资产。</span>
              <label v-if="!snapshot.assets.length"><input v-model="confirmEmpty" type="checkbox" :disabled="importing"> 确认将此来源更新为空快照</label>
            </div>
            <details class="agents-import-help">
              <summary>如何生成盘点结果</summary>
              <p class="table-secondary">在客户节点通过 SCARLET_AGENT_INVENTORY_PRIVACY_KEY 设置专用密钥。执行下方命令，只选择生成的 agent-results.json。需要关联应用时，在 -manual 后添加 -application-id 和已发布应用的编号。</p>
              <pre class="ai-security-code">scarlet-ai-agent-inventory -manual &lt; inventory.json &gt; agent-results.json</pre>
            </details>
          </form>
          <p v-if="importError" class="message message-error" role="alert">{{ importError }}</p>
          <p v-if="importNotice" class="message message-success" role="status">{{ importNotice }}</p>
          <details v-for="source in (inventory.sources ?? [])" :key="source.sourceId" class="agents-source">
            <summary><strong>{{ source.sourceId }}</strong> · {{ (source.assets ?? []).length.toLocaleString('zh-CN') }} 条 · {{ source.stale ? '历史观察' : '7 天内观察' }}</summary>
            <p class="table-secondary">源端观察 {{ formatDate(source.observedAt) }} · 接收 {{ formatDate(source.receivedAt) }}
              · {{ source.sourceId.startsWith('k8s:') ? '来源创建账号' : '导入账号' }} #{{ source.importedBy }}
            </p>
            <div v-if="(source.assets ?? []).length" class="table-scroll" role="region" :aria-label="source.sourceId+' 观察记录'" tabindex="0">
              <table class="data-table agents-observed-table">
                <thead><tr><th scope="col">Agent</th><th scope="col">平台与环境</th><th scope="col">责任方</th><th scope="col">清单引用</th></tr></thead>
                <tbody><tr v-for="asset in (source.assets ?? [])" :key="asset.id">
                  <th scope="row">{{ asset.name }} <code>{{ asset.id }}</code></th><td>{{ asset.platform }} · {{ asset.environment }}</td><td>{{ asset.owner || '待确认' }}</td>
                  <td><button v-if="(inventory.applications ?? []).some(app => app.id === asset.applicationId)" type="button" class="table-link" @click="selectApplication(asset.applicationId || '')">{{ asset.applicationId }} · 核对目录</button>
                    <span v-else>{{ asset.applicationId || '未关联' }}</span>
                  </td>
                </tr></tbody>
              </table>
            </div>
            <p v-else class="empty-state">本次快照没有 Agent 条目。</p>
          </details>
          <p v-if="!(inventory.sources ?? []).length" class="empty-state">暂无外部观察来源。</p>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.agents-kpi-strip {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
}
.agents-kpi-card {
  --kpi-accent: var(--accent);
  position: relative;
  overflow: hidden;
  display: grid;
  gap: 4px;
  padding: 15px 18px;
  border: 1px solid var(--card-border);
  border-radius: 15px;
  background:
    linear-gradient(90deg, color-mix(in srgb, var(--kpi-accent) 76%, transparent), transparent 76%) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    radial-gradient(ellipse 84% 75% at 100% 0%, color-mix(in srgb, var(--kpi-accent) 13%, transparent), transparent 66%),
    var(--surface-solid);
  box-shadow: var(--card-specular), var(--card-shadow);
  min-width: 0;
  transition: transform 180ms var(--ease-apple), border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}
.agents-kpi-card:hover {
  transform: translateY(-2px);
  border-color: var(--spot-border);
  box-shadow: var(--card-specular), var(--card-shadow-hover);
}
.agents-kpi-card[data-tone="teal"] { --kpi-accent: var(--teal); }
.agents-kpi-card[data-tone="violet"] { --kpi-accent: var(--violet); }
.agents-kpi-card[data-tone="good"] { --kpi-accent: var(--state-good); }
.agents-kpi-card span { color: var(--secondary); font-size: 12px; font-weight: 580; }
.agents-kpi-card strong { color: var(--ink); font-size: clamp(22px, 2vw, 28px); font-weight: 700; letter-spacing: -0.025em; line-height: 1.2; font-variant-numeric: tabular-nums; }
.agents-kpi-card strong em { font-style: normal; font-size: 13px; font-weight: 500; color: var(--secondary); }
.agents-kpi-card small { color: var(--secondary); font-size: 12px; }
.agents-token-box {
  display: grid;
  gap: 10px;
  margin-top: 14px;
  padding: 15px 18px;
  border: 1px solid var(--state-warn-line);
  border-radius: 14px;
  background: color-mix(in srgb, var(--state-warn-bg) 52%, var(--surface-solid));
  box-shadow: var(--card-specular);
  max-width: 560px;
}
.agents-actions, .agents-fields, .agents-import { display: flex; flex-wrap: wrap; gap: 12px; align-items: end; }
.agents-fields > .field, .agents-import > .field { flex: 1 1 240px; max-width: 28rem; min-width: 0; }
.agents-import-help { flex-basis: 100%; min-width: 0; overflow-wrap: anywhere; }
.agents-import { margin-top: 14px; }
.agents-import .ai-security-code { white-space: pre-wrap; overflow-wrap: anywhere; }
.agents-preview { display: grid; gap: 6px; padding: 14px 16px; border-radius: 12px; background: var(--surface-subtle); color: var(--secondary); }
.agents-preview strong { color: var(--ink); }
.agents-source summary { overflow-wrap: anywhere; }
.agents-import-help > summary { color: var(--accent); font-weight: 600; cursor: pointer; transition: color 150ms var(--ease-apple); }
.agents-import-help > summary:hover { color: var(--accent-hover); }
.agents-source { margin-top: 14px; }
details.agents-source {
  padding: 12px 16px;
  border: 1px solid var(--card-border);
  border-radius: 13px;
  background: color-mix(in srgb, var(--surface-subtle) 58%, var(--surface-solid));
  box-shadow: var(--card-specular);
  transition: border-color 160ms var(--ease-apple);
}
details.agents-source:hover { border-color: var(--spot-border); }
details.agents-source > summary { cursor: pointer; font-weight: 620; color: var(--ink); transition: color 150ms var(--ease-apple); }
details.agents-source > summary:hover { color: var(--accent); }
details.agents-source[open] > summary { padding-bottom: 10px; margin-bottom: 10px; border-bottom: 1px solid color-mix(in srgb, var(--line) 72%, transparent); }
.agents-line { display: block; margin-top: 4px; color: var(--secondary); font-size: 12.5px; }
.data-table { min-width: 720px; table-layout: fixed; }
.data-table :is(th, td) { vertical-align: top; overflow-wrap: anywhere; }
.agents-paths-table th:first-child { width: 15%; }
.agents-paths-table th:nth-child(2) { width: 41%; }
.agents-paths-table th:nth-child(3) { width: 22%; }
.agents-paths-table th:last-child { width: 22%; }
.agents-k8s-table th:first-child { width: 28%; }
.agents-k8s-table th:nth-child(2) { width: 22%; }
.agents-k8s-table th:nth-child(3) { width: 28%; }
.agents-k8s-table th:last-child { width: 22%; }
.agents-tasks-table th:first-child { width: 34%; }
.agents-tasks-table th:nth-child(2) { width: 34%; }
.agents-tasks-table th:last-child { width: 32%; }
.agents-observed-table th:first-child { width: 32%; }
.agents-observed-table th:nth-child(2) { width: 22%; }
.agents-observed-table th:nth-child(3) { width: 20%; }
.agents-observed-table th:last-child { width: 26%; }
@media (max-width: 960px) {
  .agents-kpi-strip { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 520px) {
  .agents-kpi-strip { grid-template-columns: minmax(0, 1fr); }
}
</style>
