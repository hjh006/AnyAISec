<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { GatewayBundle } from './ai-gateway'

const props = defineProps<{ bundle: GatewayBundle; home: string }>()
const emit = defineEmits<{ navigate: [tab: 'applications' | 'providers' | 'credentials' | 'nodes' | 'tasks' | 'audit'] }>()

const applicationId = ref('')
const modelId = ref('')
const includeTask = ref(false)
const copyStatus = ref('')
const applications = computed(() => props.bundle.config.applications.filter(item => item.enabled))
const application = computed(() => applications.value.find(item => item.id === applicationId.value))
const routes = computed(() => props.bundle.config.providers.filter(item => item.enabled && application.value?.modelIds.includes(item.modelId)))
const chatModels = computed(() => routes.value.filter(item => item.responseFormat === 'openai_chat'))
const otherModels = computed(() => routes.value.filter(item => item.responseFormat !== 'openai_chat'))
const taskHeader = computed(() => Boolean(application.value?.requireTask || includeTask.value))
const commandStart = computed(() => [
  '(',
  '  : "${SCARLET_GATEWAY_BASE_URL:?请先设置业务网关 Base URL}"',
  '  : "${SCARLET_API_KEY:?请先设置应用 API Key}"',
  ...(taskHeader.value ? ['  : "${SCARLET_TASK_ID:?请先设置有效任务 ID}"'] : []),
])
const modelListExample = computed(() => [
  ...commandStart.value,
  '  curl --include --silent --show-error \\',
  '    --url "${SCARLET_GATEWAY_BASE_URL%/}/v1/models" \\',
  taskHeader.value ? '    --header "Authorization: Bearer ${SCARLET_API_KEY}" \\' : '    --header "Authorization: Bearer ${SCARLET_API_KEY}"',
  ...(taskHeader.value ? ['    --header "X-Scarlet-Task-Id: ${SCARLET_TASK_ID}"'] : []),
  ')',
].join('\n'))
const requestExample = computed(() => {
  if (!modelId.value) return ''
  const body = JSON.stringify({ model: modelId.value, messages: [{ role: 'user', content: '请回复「收到」。' }], max_tokens: 16, stream: false }, null, 2)
  return [
    ...commandStart.value,
    '  curl --include --silent --show-error --request POST \\',
    '    --url "${SCARLET_GATEWAY_BASE_URL%/}/v1/chat/completions" \\',
    '    --header "Authorization: Bearer ${SCARLET_API_KEY}" \\',
    ...(taskHeader.value ? ['    --header "X-Scarlet-Task-Id: ${SCARLET_TASK_ID}" \\'] : []),
    "    --header 'Content-Type: application/json' \\",
    "    --data-binary @- <<'SCARLET_REQUEST'",
    body,
    'SCARLET_REQUEST',
    ')',
  ].join('\n')
})

watch(applications, values => {
  if (!values.some(item => item.id === applicationId.value)) applicationId.value = values[0]?.id ?? ''
}, { immediate: true })
watch(chatModels, values => {
  if (!values.some(item => item.modelId === modelId.value)) modelId.value = values[0]?.modelId ?? ''
}, { immediate: true })
watch([applicationId, modelId, taskHeader], () => { copyStatus.value = '' })
watch(applicationId, () => { includeTask.value = false })

async function copy(value: string, label: string) {
  if (!value) return
  try {
    await navigator.clipboard.writeText(value)
    copyStatus.value = `已复制${label}。`
  } catch {
    copyStatus.value = '剪贴板不可用，请选中显示的内容手动复制。'
  }
}
</script>

<template>
  <section class="panel gateway-connection" aria-labelledby="gateway-connection-heading">
    <div class="ai-security-heading">
      <div>
        <h2 id="gateway-connection-heading">接入与验证</h2>
        <p>使用应用 API Key 查询可用模型，再发送文本请求并核对调用审计。</p>
      </div>
    </div>
    <div class="ai-security-body connection-body">
      <div class="connection-inputs">
        <article class="glass-spotlight">
          <div>
            <span class="connection-step-pill">STEP 01 · 接入端点</span>
            <h3>网关 Base URL</h3>
            <p>将 <code>SCARLET_GATEWAY_BASE_URL</code> 设为业务网关地址。OpenAI SDK 的 <code>baseURL</code> 使用该地址加 <code>/v1</code>。8890 是管理控制台端口。</p>
          </div>
          <button class="button button-secondary" type="button" @click="emit('navigate', 'nodes')">查看节点与健康</button>
        </article>
        <article class="glass-spotlight">
          <div>
            <span class="connection-step-pill">STEP 02 · 认证凭证</span>
            <h3>应用 API Key</h3>
            <p>在 API 密钥页为所选应用签发，将密钥交给业务服务。上游供应商密钥由节点环境注入。</p>
          </div>
          <button class="button button-secondary" type="button" @click="emit('navigate', 'credentials')">打开 API 密钥</button>
        </article>
      </div>

      <div v-if="!bundle.config.enabled" class="ai-security-note connection-notice">
        <p>当前配置尚未启用调用。请在应用授权页绑定已发布目录，再启用网关调用。</p>
        <button class="button button-secondary" type="button" @click="emit('navigate', 'applications')">打开应用授权与额度</button>
      </div>

      <div v-if="!applications.length" class="empty-state connection-empty">
        <p>暂无已启用的应用。先配置模型渠道，再保存并启用应用授权。</p>
        <div class="page-actions">
          <button class="button button-secondary" type="button" @click="emit('navigate', 'providers')">配置模型渠道</button>
          <button class="button button-secondary" type="button" @click="emit('navigate', 'applications')">打开应用授权</button>
        </div>
      </div>
      <template v-else>
        <div class="ai-security-fields">
          <label class="field">
            已启用应用
            <select v-model="applicationId">
              <option v-for="item in applications" :key="item.id" :value="item.id">{{ item.name }} · {{ item.id }}</option>
            </select>
          </label>
          <label class="field">
            可用于文本请求的模型 ID
            <select v-model="modelId" :disabled="!chatModels.length">
              <option v-if="!chatModels.length" value="">暂无已授权的文本模型</option>
              <option v-for="item in chatModels" :key="item.modelId" :value="item.modelId">{{ item.modelId }}</option>
            </select>
          </label>
        </div>
        <p v-if="otherModels.length" class="connection-muted">
          该应用还授权了以下已启用模型，保存的渠道格式为运行时 JSON
          <code v-for="item in otherModels" :key="item.modelId" class="connection-model">{{ item.modelId }}</code>
        </p>
        <div v-if="!chatModels.length" class="ai-security-note connection-notice">
          <p>在应用授权中核对模型范围，并确认对应文本渠道已启用。</p>
          <button class="button button-secondary" type="button" @click="emit('navigate', 'applications')">核对应用授权</button>
        </div>
      </template>

      <div v-if="application" class="connection-request">
        <div class="connection-request-heading">
          <h3>查询获授权的模型</h3>
          <button class="button button-secondary" type="button" @click="copy(modelListExample, '模型查询命令')">复制查询命令</button>
        </div>
        <p class="connection-muted">在能访问网关的终端设置下列环境变量后执行。查询返回当前应用授权范围内的网关模型 ID。指定任务时，结果进一步受任务范围限制。</p>
        <label v-if="!application.requireTask" class="ai-security-toggle connection-task-toggle">
          <input v-model="includeTask" type="checkbox"> 附带任务 ID
        </label>
        <p v-if="taskHeader" class="connection-muted">为 <code>SCARLET_TASK_ID</code> 设置当前应用和 API Key 获授权的有效任务 ID。 <button class="connection-link" type="button" @click="emit('navigate', 'tasks')">查看任务与委托</button></p>
        <div class="connection-terminal">
          <div class="connection-terminal-bar" aria-hidden="true">
            <span class="terminal-dots"><i></i><i></i><i></i></span>
            <span class="terminal-title">GET /v1/models</span>
          </div>
          <pre class="connection-code" data-copy-enhanced="true" tabindex="0" aria-label="可复制的模型查询命令"><code>{{ modelListExample }}</code></pre>
        </div>
      </div>

      <template v-if="requestExample">
        <div class="connection-request">
          <div class="connection-request-heading">
            <h3>文本调用示例</h3>
            <div class="page-actions">
              <button class="button button-secondary" type="button" @click="copy(modelId, '模型 ID')">复制模型 ID</button>
              <button class="button button-primary" type="button" @click="copy(requestExample, '请求示例')">复制请求</button>
            </div>
          </div>
          <p class="connection-muted">选用模型列表返回的 ID。请求仍需通过限流、应用授权及内容拦截策略。</p>
          <div class="connection-terminal">
            <div class="connection-terminal-bar" aria-hidden="true">
              <span class="terminal-dots"><i></i><i></i><i></i></span>
              <span class="terminal-title">POST /v1/chat/completions · cURL 验证命令</span>
              <span class="terminal-tag">{{ modelId }}</span>
            </div>
            <pre class="connection-code" data-copy-enhanced="true" tabindex="0" aria-label="可复制的文本调用命令"><code>{{ requestExample }}</code></pre>
          </div>
        </div>

        <div class="connection-verification">
          <div>
            <h3>核对调用结果</h3>
            <p>查看 HTTP 状态和 <code>X-Scarlet-Request-ID</code>。用请求 ID 在审计中核对授权、实际渠道和执行结果。网关依据<a :href="home + '/ai-security?section=applications'">已发布的安全目录</a>校验应用和模型范围。</p>
          </div>
          <button class="button button-secondary" type="button" @click="emit('navigate', 'audit')">查看调用审计</button>
        </div>
      </template>
      <p v-if="copyStatus" class="message" :class="copyStatus.startsWith('已复制') ? 'message-success' : 'message-warning'" role="status">{{ copyStatus }}</p>
    </div>
  </section>
</template>

<style scoped>
.connection-body { display: grid; gap: 20px; }
.connection-body :is(p, h3, pre) { margin: 0; }
.connection-inputs { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px; }
.connection-inputs > article {
  position: relative;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  align-items: flex-start;
  gap: 14px;
  min-width: 0;
  padding: 18px 20px;
  border: 1px solid var(--card-border);
  border-radius: 15px;
  background:
    radial-gradient(ellipse 84% 72% at 100% 0%, color-mix(in srgb, var(--accent) 10%, transparent), transparent 64%),
    color-mix(in srgb, var(--surface-subtle) 58%, var(--surface-solid));
  box-shadow: var(--card-specular);
  transition: transform 200ms var(--ease-apple), border-color 200ms var(--ease-apple), box-shadow 200ms var(--ease-apple);
}
.connection-inputs > article:hover {
  transform: translateY(-2px);
  border-color: var(--spot-border);
  box-shadow: var(--card-specular), var(--card-shadow);
}
.connection-step-pill {
  display: inline-flex;
  align-items: center;
  margin-bottom: 8px;
  padding: 2px 9px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent);
  font-family: var(--mono);
  font-size: 12px;
  font-weight: 650;
}
.connection-inputs h3, .connection-request-heading h3, .connection-verification h3 { font-size: var(--type-card-title); font-weight: 680; }
.connection-inputs p, .connection-muted, .connection-verification p { color: var(--secondary); font-size: var(--type-meta); line-height: 1.65; max-width: 78ch; }
.connection-inputs p { margin-top: 6px; }
.connection-notice, .connection-request-heading, .connection-verification { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px; }
.connection-empty { display: grid; gap: 10px; justify-items: start; padding: 16px; border: 1px dashed var(--line); border-radius: 12px; text-align: start; }
.connection-model {
  display: inline-block;
  margin-inline-start: 6px;
  padding: 2px 8px;
  border: 1px solid var(--line);
  border-radius: 7px;
  background: var(--surface-subtle);
  color: var(--ink);
  font-size: 12.5px;
}
.connection-request { display: grid; gap: 10px; min-width: 0; }
.connection-task-toggle { padding-block: 0; min-height: var(--control-height); }
.connection-link { padding: 0; border: 0; background: none; color: var(--accent); text-decoration: underline; text-underline-offset: 2px; cursor: pointer; }
.connection-terminal {
  overflow: hidden;
  border: 1px solid var(--card-border);
  border-radius: 15px;
  background: var(--input-surface);
  box-shadow: var(--card-specular), var(--card-shadow);
  transition: border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}
.connection-terminal:hover {
  border-color: var(--spot-border);
  box-shadow: var(--card-specular), var(--card-shadow-hover);
}
.connection-terminal-bar {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 14px;
  border-bottom: 1px solid var(--line);
  background: color-mix(in srgb, var(--surface-subtle) 84%, var(--surface-solid));
}
.terminal-dots {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.terminal-dots i {
  width: 10px;
  height: 10px;
  border-radius: 50%;
  background: #ff5f57;
}
.terminal-dots i:nth-child(2) { background: #febc2e; }
.terminal-dots i:nth-child(3) { background: #28c840; }
.terminal-title {
  color: var(--secondary);
  font-family: var(--mono);
  font-size: 12px;
  font-weight: 560;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.terminal-tag {
  margin-inline-start: auto;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent);
  font-family: var(--mono);
  font-size: 12px;
  font-weight: 600;
}
.connection-code { padding: 16px 18px; border: 0 !important; border-radius: 0 !important; background: transparent !important; color: var(--ink); white-space: pre-wrap; overflow-wrap: anywhere; }
.connection-code code { font-size: var(--type-meta); line-height: 1.6; }
.connection-verification { align-items: start; padding-top: 16px; border-top: 1px solid var(--line); }
.connection-verification > div { flex: 1 1 250px; }
.connection-verification p { margin-top: 5px; }
.connection-verification a { color: var(--accent); }
.connection-body .button { min-height: var(--control-height); }
@media (max-width: 680px) {
  .connection-inputs { grid-template-columns: minmax(0, 1fr); gap: 10px; }
  .connection-body .button { min-height: 44px; }
}
</style>
