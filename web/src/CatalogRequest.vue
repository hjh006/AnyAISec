<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { ApiError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import { aiRecords, aiString, type AISecurityBundle } from './ai-security'
import { buildAIWireRequest, newAIRequestId, validateAIModelPayload, validateAIToolRequest, type AIRecord, type AIRequestDraft } from './ai-security-editor'
import { approvalSelection, catalogApprovalRequest, catalogArguments, catalogStrings } from './catalog-approval'
import type { GatewayTask, GatewayTaskPage } from './ai-gateway-tasks'

const props = defineProps<{
  workspace: Workspace
  bundle: AISecurityBundle
  initialKind: AIRequestDraft['kind']
  restore?: AIRecord
  locked: boolean
  busy: boolean
}>()
const emit = defineEmits<{ approval: [request: AIRecord]; kind: [kind: AIRequestDraft['kind']]; sessionExpired: []; configuration: [section: string] }>()
const home = '#/' + encodeURIComponent(props.workspace.slug)
const config = computed(() => props.bundle.configuration)
const form = ref<HTMLFormElement>()
const message = ref('')
const template = ref('')
const now = ref(Date.now())
const expiry = computed(() => Date.parse(draft.expiresAt) <= now.value)
const applications = computed(() => aiRecords(config.value, 'applications'))
const application = computed(() => applications.value.find(item => item.id === draft.applicationId))
const principals = computed(() => aiRecords(config.value, 'principals'))
const documents = computed(() => aiRecords(config.value, 'documents'))
const models = computed(() => aiRecords(config.value, 'models'))
const tools = computed(() => aiRecords(config.value, 'tools'))
const tool = computed(() => tools.value.find(item => item.id === draft.toolId))
const args = computed(() => catalogArguments(tool.value))
const selected = ref<number[]>([])
const frozen = ref(false)
const draft = reactive<AIRequestDraft>({
  kind: props.initialKind, requestId: '', issuedAt: '', expiresAt: '', taskId: '', approvalId: '',
  applicationId: '', principalId: '', documentIds: [], modelId: '', toolId: '', action: '', target: '',
  argumentsJSON: '{}', input: JSON.stringify({messages: [{ role:'user', content:'请回复测试成功。' }]}, null, 2), output: '',
})
const tasks = ref<GatewayTask[]>([])
const more = ref('')
const loadingTasks = ref(false)
const tasksError = ref('')
const matching = computed(() => tasks.value.filter(task => task.applicationId === draft.applicationId &&
  task.principalId === draft.principalId && task.status === 'active' && Date.parse(task.expiresAt) > now.value &&
  task.stepsUsed < task.maxSteps))
const controller = new AbortController()
let clock: ReturnType<typeof setInterval>

async function loadTasks(next = false) {
  if (loadingTasks.value || frozen.value || (next && !more.value)) return
  tasksError.value = ''
  loadingTasks.value = true
  try {
    const cursor = next ? more.value : ''
    const data = await request<GatewayTaskPage>(workspacePath(props.workspace.slug) +
      '/ai-gateway/tasks?limit=100&after=' + encodeURIComponent(cursor), {signal: controller.signal})
    if (!Array.isArray(data.items) || (data.hasMore && (!data.nextCursor || data.nextCursor === cursor))) {
      throw new Error('任务列表不完整，请刷新后重试。')
    }
    const prior = next ? tasks.value : []
    tasks.value = [...new Map([...prior, ...data.items].map(item => [item.id, item])).values()]
    more.value = data.hasMore ? data.nextCursor : ''
    if (!matching.value.some(item => item.id === draft.taskId)) draft.taskId = ''
  } catch (cause) {
    if (controller.signal.aborted) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    tasksError.value = describeError(cause)
  } finally { loadingTasks.value = false }
}

function renew() {
  const policy = config.value.policy as AIRecord | undefined
  const seconds = Math.max(1, Math.min(Number(policy?.maxRequestAgeSeconds) || 300, 900))
  now.value = Date.now()
  draft.requestId = newAIRequestId()
  draft.issuedAt = new Date(now.value).toISOString()
  draft.expiresAt = new Date(now.value + seconds * 1000).toISOString()
  draft.approvalId = ''
  if (frozen.value) {
    frozen.value = false
    draft.taskId = ''
    void loadTasks()
  }
}

function chooseTool() {
  draft.action = ''
  draft.target = ''
  selected.value = args.value.map(() => 0)
  const actions = catalogStrings(tool.value?.actions), targets = catalogStrings(tool.value?.targets)
  if (actions.length === 1) draft.action = actions[0]
  if (targets.length === 1) draft.target = targets[0]
}

function current(): AIRequestDraft {
  if (Date.parse(draft.expiresAt) <= Date.now()) throw new Error('请求已过期，请先刷新编号和有效期。')
  if (!frozen.value && draft.taskId && !matching.value.some(task => task.id === draft.taskId)) {
    throw new Error('所选任务已失效，请重新选择。')
  }
  if (draft.kind === 'tool' && args.value.some((arg, index) => arg.required && !selected.value[index])) {
    throw new Error('请选择全部必填参数。')
  }
  const values = args.value.flatMap((arg, i) => selected.value[i] ? [[arg.key, arg.values[selected.value[i] - 1]]] : [])
  return { ...draft, argumentsJSON: JSON.stringify(Object.fromEntries(values)) }
}

function generate() {
  template.value = ''
  message.value = ''
  try {
    const wire = buildAIWireRequest(current())
    if (draft.kind === 'model') {
      const model = models.value.find(item => item.id === draft.modelId)
      validateAIModelPayload(draft.input, aiString(model, 'upstreamModel', 'id'), model?.media)
    }
    if (draft.kind === 'tool') validateAIToolRequest(tool.value, wire.arguments)
    template.value = JSON.stringify(wire, null, 2)
  } catch (cause) {
    message.value = cause instanceof SyntaxError ? '示例输入需要有效的 JSON 对象。' : describeError(cause)
  }
}

function apply() {
  if (props.locked || props.busy || frozen.value || !form.value?.reportValidity()) return
  try {
    emit('approval', catalogApprovalRequest(current(), config.value))
  } catch (cause) { message.value = describeError(cause) }
}

function init() {
  const item = props.restore
  if (!item) {
    if (applications.value.length === 1) draft.applicationId = aiString(applications.value[0], 'id')
    if (principals.value.length === 1) draft.principalId = aiString(principals.value[0], 'id')
    if (tools.value.length === 1) { draft.toolId = aiString(tools.value[0], 'id'); chooseTool() }
    if (models.value.length === 1) draft.modelId = aiString(models.value[0], 'id')
    renew()
    void loadTasks()
    return
  }
  const selection = approvalSelection(item, props.bundle)
  if (!selection) {
    renew()
    message.value = '批准引用与当前目录不匹配。请重新核对配置修订。'
    return
  }
  frozen.value = true
  Object.assign(draft, {
    requestId: item.requestId, taskId: item.taskId || '', kind: 'tool', applicationId: item.applicationId,
    principalId: item.principalId, toolId: item.toolId, action: item.action, target: selection.target,
    approvalId: item.status === 'approved' ? aiString(item,'id') : '', issuedAt: item.issuedAt, expiresAt: item.expiresAt,
  })
  selected.value = args.value.map(arg => arg.values.indexOf(selection.arguments[arg.key]) + 1)
}

init()
watch([draft, selected], () => { template.value = ''; message.value = '' }, {deep: true, flush: 'sync'})
onMounted(() => { clock = setInterval(() => { now.value = Date.now() }, 1000) })
onBeforeUnmount(() => { clearInterval(clock); controller.abort() })
</script>

<template>
  <section class="panel catalog-request">
    <div class="ai-security-heading">
      <div>
        <h2>客户侧请求模板</h2>
        <p>使用第 {{ bundle.revision }} 版目录在浏览器生成示例。不会提交模型输入，也不会调用上游。</p>
      </div>
      <span v-if="frozen" class="badge status-in_review">已锁定批准范围</span>
      <button v-else type="button" class="ai-link" @click="emit('configuration', 'applications')">查看目录</button>
    </div>
    <form ref="form" class="ai-security-body" autocomplete="off" @submit.prevent="generate">
      <fieldset class="ai-security-fields" :disabled="busy || frozen">
        <label class="field">请求类型
          <select v-model="draft.kind" @change="emit('kind', draft.kind)">
            <option value="rag">知识检索</option><option value="model">模型调用</option><option value="tool">工具动作</option>
          </select>
        </label>
        <label class="field">应用
          <select v-model="draft.applicationId" required @change="draft.taskId = ''">
            <option value="">选择应用</option>
            <option v-for="item in applications" :key="aiString(item,'id')" :value="aiString(item,'id')">{{ aiString(item,'name','id') }}</option>
          </select>
        </label>
        <label class="field">调用主体
          <select v-model="draft.principalId" required @change="draft.taskId = ''">
            <option value="">选择主体</option>
            <option v-for="item in principals" :key="aiString(item,'id')" :value="aiString(item,'id')">{{ aiString(item,'name','id') }}</option>
          </select>
        </label>
        <div class="field">
          <label for="catalog-request-task">绑定任务{{ application?.requireTask ? '（必选）' : '（可选）' }}</label>
          <input v-if="frozen" id="catalog-request-task" class="mono" :value="draft.taskId || '未绑定'" readonly>
          <select v-else id="catalog-request-task" v-model="draft.taskId" :required="!!application?.requireTask">
            <option value="">{{ loadingTasks ? '读取中…' : matching.length ? '选择可用任务' : '暂无匹配的活动任务' }}</option>
            <option v-for="task in matching" :key="task.id" :value="task.id">{{ task.id }} · {{ formatDate(task.expiresAt) }} 到期</option>
          </select>
          <small v-if="!frozen" class="catalog-task-actions">
            <a :href="home+'/ai-gateway?tab=tasks'">任务与委托</a>
            <button v-if="more" type="button" class="ai-link" :disabled="loadingTasks" @click="loadTasks(true)">加载更多</button>
            <button v-if="tasksError || tasks.length" type="button" class="ai-link" :disabled="loadingTasks" @click="loadTasks()">刷新</button>
          </small>
          <small v-if="tasksError" role="alert">{{ tasksError }}</small>
        </div>
        <template v-if="draft.kind === 'tool'">
          <label class="field field-wide">工具
            <select v-model="draft.toolId" required @change="chooseTool">
              <option value="">选择已登记的工具</option>
              <option v-for="item in tools" :key="aiString(item,'id')" :value="aiString(item,'id')">{{ aiString(item,'name','id') }}{{ item.highImpact ? ' · 需要独立批准' : '' }}</option>
            </select>
          </label>
          <p v-if="!tools.length" class="field-wide message">目录中还没有工具。<button class="ai-link" type="button" @click="emit('configuration', 'tools')">登记工具</button></p>
          <template v-if="tool">
            <label class="field">请求动作
              <select v-model="draft.action" required>
                <option value="">选择动作</option>
                <option v-for="action in catalogStrings(tool.actions)" :key="action" :value="action">{{ action }}</option>
              </select>
            </label>
            <label class="field">固定目标
              <select v-model="draft.target" required>
                <option value="">选择目标</option>
                <option v-for="(target, index) in catalogStrings(tool.targets)" :key="index" :value="target">#{{ index + 1 }} · {{ target }}</option>
              </select>
            </label>
            <label v-for="(arg, i) in args" :key="arg.key" class="field">
              {{ arg.key }}{{ arg.required ? '（必选）' : '（可选）' }}
              <select v-model="selected[i]" :required="arg.required">
                <option :value="0" :disabled="arg.required">{{ arg.required ? '请选择参数' : '不传此项' }}</option>
                <option v-for="(value, j) in arg.values" :key="j" :value="j + 1">#{{ j + 1 }} · {{ value }}</option>
              </select>
            </label>
          </template>
        </template>
        <template v-else>
          <label class="field field-wide">引用资料{{ draft.kind === 'model' ? '（可选）' : '' }}
            <select v-model="draft.documentIds" multiple size="4" :required="draft.kind === 'rag'">
              <option v-for="item in documents" :key="aiString(item,'id')" :value="aiString(item,'id')">{{ aiString(item,'name','id') }} · {{ aiString(item,'version') }}</option>
            </select>
            <small>按住 ⌘ 或 Ctrl 可多选。执行时由客户节点核对资料权限与版本。</small>
          </label>
          <template v-if="draft.kind === 'model'">
            <label class="field field-wide">模型目标
              <select v-model="draft.modelId" required>
                <option value="">选择模型</option>
                <option v-for="item in models" :key="aiString(item,'id')" :value="aiString(item,'id')">{{ aiString(item,'name','id') }} · {{ aiString(item,'region') }}</option>
              </select>
            </label>
            <label class="field field-wide">示例输入 · 仅在浏览器使用
              <textarea v-model="draft.input" class="mono" required rows="5" maxlength="64000" spellcheck="false"></textarea>
              <small>请只使用合成内容，勿粘贴客户数据或凭据。</small>
            </label>
          </template>
        </template>
      </fieldset>
      <div class="request-validity">
        <div>
          <strong>{{ expiry ? '已过期' : '有效至 ' + formatDate(draft.expiresAt, true) }}</strong>
          <span class="mono">{{ draft.requestId }}</span>
        </div>
        <button class="ai-link" type="button" :disabled="busy" @click="renew">{{ frozen ? '另建请求并清除批准' : '刷新编号与有效期' }}</button>
      </div>
      <p v-if="draft.kind === 'tool' && tool?.highImpact && !frozen" class="table-secondary">
        申请批准时只提交目录引用、请求编号与有效期。批准后请从审批记录载入绑定的请求。
      </p>
      <p v-if="message" class="message message-error" role="alert">{{ message }}</p>
      <div class="ai-security-actions">
        <button class="button button-primary" type="submit" :disabled="busy || expiry || (draft.kind === 'tool' && !tools.length)">生成本地模板</button>
        <button v-if="draft.kind === 'tool' && tool?.highImpact && !frozen && ['owner','operator'].includes(workspace.role)"
          class="button button-secondary" type="button" :disabled="busy || locked || expiry" @click="apply">
          申请独立批准
        </button>
      </div>
      <div v-if="template" class="request-output">
        <h3>客户侧执行示例</h3>
        <p class="table-secondary">供客户侧 /v1/execute 使用。实际身份由调用凭证绑定，执行点会再次检查权限及有效期。</p>
        <pre class="ai-security-code" tabindex="0">{{ template }}</pre>
      </div>
    </form>
  </section>
</template>

<style scoped>
.catalog-request { min-width: 0; overflow-wrap: anywhere; }
.catalog-task-actions, .request-validity { display: flex; gap: 12px; align-items: center; flex-wrap: wrap; }
.request-validity { padding: 14px 16px; background: var(--surface-subtle); border-radius: 12px; justify-content: space-between; margin-top: 20px; }
.request-validity strong, .request-validity span { display: block; font-size: var(--type-caption); }
.request-validity span { margin-top: 4px; color: var(--secondary); }
.request-output { margin-top: 20px; }
.request-output pre { white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
