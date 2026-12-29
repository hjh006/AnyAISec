<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ApiError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import { endpointChannelLabels, endpointDeploymentLabels, endpointScopeLabels, endpointNativeStateLabels,
  endpointSessionDeploymentLabels, endpointPolicyStatusLabels, type EndpointDevice } from './endpoint-channels'
import { fixtureStatus, readBrowserTrial, type BrowserTrial, type EndpointAcceptance } from './endpoint-acceptance'

const props = defineProps<{workspace: Workspace; device: EndpointDevice}>()
const emit = defineEmits<{sessionExpired: []}>()
const status = {supported:'来源支持', unsupported:'明确不支持', unreported:'未报告'}
const deployment: Record<string,string> = {...endpointDeploymentLabels, ...endpointNativeStateLabels, ...endpointSessionDeploymentLabels}
const canImport = computed(() => ['owner','operator'].includes(props.workspace.role) && !!data.value?.device.current && !!data.value.device.osVersion)
const data = ref<EndpointAcceptance>()
const trial = ref<BrowserTrial>()
const busy = ref(false), note = ref(''), error = ref('')
let active = new AbortController()

async function load(report?: BrowserTrial) {
  active.abort()
  active = new AbortController()
  const {signal} = active
  const {deviceRef,sourceId} = props.device
  const url = workspacePath(props.workspace.slug) + '/endpoint/acceptance'
  busy.value = true
  error.value = note.value = ''
  trial.value = undefined
  data.value = undefined
  try {
    if (report) {
      const result = await request<{id: number}>(url, {method:'POST',body:JSON.stringify({sourceId, report}),signal})
      if (signal.aborted) return
      note.value = '已登记浏览器测试 #' + result.id
    }
    const next = await request<EndpointAcceptance>(url + '?sourceId=' + sourceId, {signal})
    if (signal.aborted) return
    if (next.device?.deviceRef !== deviceRef || next.device.sourceId !== sourceId || next.rows?.length !== 10 ||
        new Set(next.rows.map(r => r.channel+':'+r.scope)).size !== 10 || !Array.isArray(next.browser)) {
      error.value = '未取得该设备完整的通道清单，请刷新设备后重试。'
      return
    }
    data.value = next
  } catch (e) {
    if (signal.aborted) return
    if (e instanceof ApiError && e.status === 401) emit('sessionExpired')
    else error.value = e instanceof ApiError && e.status === 409 ? '设备、系统或测试套件版本已变化，请刷新并重新核对。' : describeError(e)
  } finally {
    if (!signal.aborted) busy.value = false
  }
}
async function selectFile(event: Event) {
  const el = event.target as HTMLInputElement
  const file = el.files?.[0]
  el.value = ''
  note.value = error.value = ''
  trial.value = undefined
  if (!file || !canImport.value || !data.value) return
  const {signal} = active
  const device = data.value.device
  const suite = data.value.browserSuiteDigest
  busy.value = true
  try {
    const parsed = file.size <= 3072 ? readBrowserTrial(await file.text(), device) : undefined
    if (signal.aborted) return
    if (!parsed) error.value = '文件未发送。请使用与当前设备及系统版本匹配、包含 8 项检查的本地测试 JSON。'
    else if (parsed.suiteDigest !== suite) error.value = "测试套件版本不匹配。请用当前发布包中的浏览器测试重新生成结果。"
    else trial.value = parsed
  } catch { if (!signal.aborted) error.value = '本地文件读取失败。' }
  finally { if (!signal.aborted) busy.value = false }
}
watch(() => [props.workspace.slug, props.workspace.role, props.device], () => load(), {immediate:true})
onBeforeUnmount(() => active.abort())
</script>

<template>
  <section class="panel acceptance">
    <div class="panel-heading">
      <div><h4>通道验收与回执对账</h4><p>每种接入方式取最近获批版本。操作统计覆盖近 24 小时的最近 1,000 条，回执按策略全周期汇总。</p></div>
      <button type="button" class="button" :disabled="busy" @click="load()">刷新对账</button>
    </div>
    <p v-if="busy" role="status">正在核对该设备的记录…</p>
    <p v-if="note" role="status">{{ note }}</p><p v-if="error" role="alert">{{ error }}</p>
    <template v-if="data">
      <p>{{ data.device.os }} {{ data.device.osVersion || '版本未报告' }} · {{ formatDate(data.asOf) }} · 其他策略记录 {{ data.otherPolicyEvents }}
        <strong v-if="data.truncated"> · 样本已截断，无法确认完整结果</strong></p>
      <div class="table-wrap table-scroll" role="region" aria-label="设备验收明细" tabindex="0">
        <table class="data-table">
          <thead><tr><th scope="col">通道及方式</th><th scope="col">支持与策略</th><th scope="col">回执及回滚</th><th scope="col">观察与执行</th><th scope="col">补报与异常</th><th scope="col">样本及边界</th></tr></thead>
          <tbody><tr v-for="r in data.rows" :key="r.channel + r.scope">
            <th scope="row">{{ endpointChannelLabels[r.channel] }}<small>{{ r.scope==='observation' ? '被动观察' : endpointScopeLabels[r.scope] }}</small></th>
            <td>{{ status[r.support] }}<small v-if="r.policyId">#{{r.policyId}} v{{r.revision}} · {{ endpointPolicyStatusLabels[r.status || ''] || r.status }}{{ r.expired?' · 已过期':'' }}</small><small v-if="r.deployment">{{deployment[r.deployment] || r.deployment}}</small></td>
            <td v-if="r.policyId">共 {{ r.receipts }} · 加载 {{ r.loadReceipts }}<small>功能验证 {{ r.functional }} · 回退 {{ r.rollbacks }} · 异常 {{ r.receiptFailures }}</small></td>
            <td v-else>{{r.scope==='observation'?'无需策略':'暂无获批策略'}}</td>
            <td>观察 {{r.observations}}<small v-if="r.scope==='controlled_operations'">拦截 {{r.blocked}} · 完成 {{r.completed}} · 失败 {{r.failed}}</small>
              <small v-if="r.scope==='session_response'">变化后清除 {{r.afterChange}} · 历史 {{r.historical}}</small></td>
            <td><span v-if="['observation','controlled_operations'].includes(r.scope)">补报 {{r.replayed}} · 延迟 {{r.delayed}}</span>
              <small>未确认 {{r.unknown}} · 冲突 {{r.conflicts}}</small></td>
            <td v-if="r.scope==='controlled_operations'">{{fixtureStatus(r,data)}}<small>敏感拦截 {{r.emailBlocked}} · 普通完成 {{r.plainCompleted}} · 其他版本 {{r.otherBuild}}</small></td>
            <td v-else>{{ r.scope==='observation'?'只记录观察': r.scope==='session_response'?'清除前可能已被读取':'配置和功能验证分别核对' }}</td>
          </tr></tbody>
        </table>
      </div>
      <p>补报按来源标记的事件去重。延迟指接收与发生相差超过 60 秒。各阶段可能出自同一次操作，缺少终态时无法确认执行结果。</p>
      <details>
        <summary>受管浏览器 · 本地测试记录 {{ data.browser.length }}</summary>
        <p>仅验证指定表单的粘贴、提交、附件、页面范围和观察模式。PDF 仅验证不支持时的处置，无法推断其他网站、浏览器或全设备的保护效果。</p>
        <p>人工导入的报告不具备远程设备证明效力。每个浏览器保留最近 10 次，受工作区留存期限限制。</p>
        <div v-if="canImport">
          <p>设备引用 <code>{{ data.device.deviceRef }}</code></p>
          <p>测试套件 SHA-256 <code>{{ data.browserSuiteDigest }}</code></p>
          <label>选择本地结果文件 <input type="file" :disabled="busy" accept=".json" @change="selectFile"></label>
          <p v-if="trial">{{ trial.browser }} {{trial.build}} · {{ formatDate(trial.checkedAt) }} · 8 项通过
            <button type="button" class="button" :disabled="busy" @click="load(trial)">登记这份结果</button></p>
        </div>
        <p v-if="!data.browser.length">尚无报告，浏览器能力未验证。</p>
        <ol v-else>
          <li v-for="b in data.browser" :key="b.id">
            <strong>{{b.report.browser}} {{b.report.build}}</strong> · {{b.report.os}} {{b.report.osVersion}} · {{b.matchesBuild ? '系统版本匹配' : '历史版本'}} · {{b.report.suiteDigest === data.browserSuiteDigest ? '当前测试套件' : '历史测试套件'}}
            <p>{{formatDate(b.report.checkedAt)}} · 8 项检查通过 · 成员 #{{b.actorId}} 登记</p>
            <p>测试套件 <code>{{b.report.suiteDigest}}</code></p><p>记录摘要 <code>{{b.digest}}</code></p>
          </li>
        </ol>
      </details>
    </template>
  </section>
</template>

<style scoped>
.acceptance { min-width: 0; }
.acceptance > p, .acceptance > details { margin: .85rem 1rem; }
.acceptance summary { cursor: pointer; font-weight: 600; }
.acceptance small { display: block; line-height: 1.65; color: var(--muted); }
.acceptance td, .acceptance th { min-width: 9rem; vertical-align: top; }
.acceptance code { overflow-wrap: anywhere; }
.acceptance input { max-width: 100%; }
.acceptance [role=alert] { color: var(--danger); }
</style>
