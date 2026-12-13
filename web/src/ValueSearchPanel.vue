<script setup lang="ts">
import { valueSearchQuery } from './result-fields'
import type { DiscoverySource } from './discovery'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import { readScenarioContext, scenarioContextHref } from './scenario-context'
const props=defineProps<{workspace:Workspace}>();const emit=defineEmits<{sessionExpired:[]}>()
interface Hit {id:number;sourceId:number;source:string;runId:number;runRef:string;assetId:number;observedAt:string;locator:unknown;category:string;keyId:string;scope:string;version:string;digest:string;current:boolean}
interface Transform {id:number;sourceId:number;source:string;record:string;traceRef:string;spanRef:string;observedAt:string;operation:string;algorithm:string;input:{keyId:string;scope:string;version:string;digest:string};output:{keyId:string;scope:string;version:string;digest:string};current:boolean;evidenceType:string}
interface RuntimeHit {sourceId:number;source:string;service:string;observedAt:string;method:string;route:string;subjectRef?:string;clientIp?:string;locator:string;category:string;record:string}
const context=readScenarioContext(props.workspace.slug)
const token = ref('')
const sourceChoice = ref('')
const manualSource = ref('')
const sources = ref<DiscoverySource[]>([])
const loadingSources = ref(false)
const sourceError = ref(false)
const selectedSource = computed(() => sourceChoice.value === 'manual' ? manualSource.value : sourceChoice.value)
const fileOnly = computed(() => sourceChoice.value !== '')
const canQuery = computed(() => ['owner','operator','reviewer'].includes(props.workspace.role))
const busy = ref(false)
const error = ref('')
interface SearchResult {items:Hit[];runtimeItems?:RuntimeHit[];relations?:Transform[];limit:number;truncated:boolean;coverage:string;warnings:string[]}
const result = ref<SearchResult | null>(null)
const directory = new AbortController()
let active: AbortController | undefined

async function loadSources() {
  if (!canQuery.value || loadingSources.value) return
  loadingSources.value = true
  sourceError.value = false
  try {
    const data = await request<{items:DiscoverySource[]}>(workspacePath(props.workspace.slug)+'/discovery/sources', {signal:directory.signal})
    sources.value = (data.items ?? []).filter(source => source.provider === 'local_files')
  } catch (cause) {
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    else if (!directory.signal.aborted) sourceError.value = true
  } finally { loadingSources.value = false }
}

watch([token, sourceChoice, manualSource], () => {
  active?.abort()
  busy.value = false
  error.value = ''
  result.value = null
}, { flush: 'sync' })

async function search() {
  if (!canQuery.value || busy.value) return
  error.value = ''
  result.value = null
  if (fileOnly.value && !selectedSource.value) {
    error.value = '请填写文件来源编号。'
    return
  }
  let body
  try { body = valueSearchQuery(token.value, selectedSource.value) }
  catch (cause) { error.value = cause instanceof Error ? cause.message : '请核对查询令牌。'; return }
  active = new AbortController()
  const signal = active.signal
  busy.value = true
  try {
    const matches = await request<SearchResult>(workspacePath(props.workspace.slug)+'/investigations/value-search', {
      method: 'POST', body: JSON.stringify(body), signal,
    })
    if (!signal.aborted) result.value = matches
  } catch (cause) {
    if (signal.aborted) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    else error.value = describeError(cause)
  } finally { if(!signal.aborted) busy.value = false }
}

onMounted(loadSources)
onBeforeUnmount(() => { directory.abort(); active?.abort(); token.value = '' })
</script>
<template><section class="value-search"><div><h2>指纹溯源</h2><p>使用客户侧工具生成查询令牌。请只粘贴令牌，原始值和 HMAC 密钥留在本地。</p></div><p v-if="context.assetId||context.activityId">已保留导航资产 {{context.assetId||'未选'}} / 活动 {{context.activityId||'未选'}}；查询范围由本地指纹的密钥标识、scope 和版本明确限定。</p>
    <p v-if="!canQuery" class="message">需由工作区负责人、操作员或复核员发起查询。</p>
    <form v-else class="panel value-form" @submit.prevent="search">
      <label>本地工具生成的查询令牌
        <textarea v-model="token" class="mono" rows="5" spellcheck="false" autocomplete="off" autocorrect="off"
          placeholder='{"keyId":"…","scope":"…","version":"utf8_exact_v1","digest":"64 位小写十六进制"}' required></textarea>
      </label>
      <label>查询范围
        <select v-model="sourceChoice" aria-describedby="value-query-scope">
          <option value="">全部已记录的指纹</option>
          <option v-for="source in sources" :key="source.id" :value="String(source.id)">#{{ source.id }} · {{ source.source }}{{ source.enabled ? '' : '（已停用）' }}</option>
          <option value="manual">按文件来源编号查询</option>
        </select>
      </label>
      <div v-if="sourceError" class="value-response" role="status">
        来源列表未能加载，可手动输入编号。
        <button type="button" class="table-link" @click="loadSources">重试</button>
      </div>
      <label v-if="sourceChoice === 'manual'">文件来源编号
        <input v-model="manualSource" class="mono" type="text" inputmode="numeric" maxlength="16" required>
      </label>
      <p class="value-scope" id="value-query-scope">{{ fileOnly ? '仅查询所选文件来源，运行时指纹和加解密关系不在本次范围内。' : '查询文件、运行时指纹和加解密关系。' }}仅匹配相同密钥标识、作用域和版本的指纹。未采集的记录保持未知。</p>
      <p v-if="error" class="message message-error" role="alert">{{error}}</p>
      <button class="button button-primary" :disabled="busy || !token.trim() || (fileOnly && !selectedSource)">{{busy?'正在查询…':'查询已记录指纹'}}</button>
    </form>
    <p v-if="result" class="value-response" role="status">已完成查询，共有 {{ result.items.length }} 条文件命中{{ fileOnly ? '。' : '、' + (result.runtimeItems?.length || 0) + ' 条运行时命中和 ' + (result.relations?.length || 0) + ' 条转换关系。' }}</p>
    <section v-if="result" class="panel"><div class="panel-heading"><div><h3>文件指纹命中 · {{result.items.length.toLocaleString('zh-CN')}} 条</h3><p>本次查询{{ fileOnly ? '仅包括文件来源 #' + selectedSource : '包括文件、运行时和已登记的加解密关系' }}。{{result.truncated?'已达到返回上限，仅展示前 ' + result.limit + ' 条。':''}}</p></div></div><p v-if="!result.items.length" class="message">当前文件指纹范围没有已记录命中，未采集或未启用指纹的来源保持未知。</p><div v-else class="table-wrap table-scroll" role="region" tabindex="0" aria-label="来源指纹命中"><table class="data-table value-file-table"><thead><tr><th scope="col">来源 / 运行</th><th scope="col">资产</th><th scope="col">位置 / 数据标识</th><th scope="col" class="table-date">观察时间</th><th scope="col">有效性</th></tr></thead><tbody><tr v-for="hit in result.items" :key="hit.id"><th scope="row">{{hit.source}}<small class="mono">{{hit.runRef}} · #{{hit.runId}}</small></th><td><a :href="scenarioContextHref(workspace.slug,'classification/'+hit.assetId,{assetId:String(hit.assetId)})">资产 #{{hit.assetId}}</a></td><td><code>{{typeof hit.locator==='string'?hit.locator:JSON.stringify(hit.locator)}}</code><small>{{hit.category}}</small></td><td class="table-date">{{formatDate(hit.observedAt)}}</td><td><span class="badge" :class="hit.current ? 'status-verified' : 'status-needs_work'">{{hit.current?'当前来源观察':'历史记录，需结合新采集'}}</span></td></tr></tbody></table></div></section><section v-if="result && !fileOnly" class="panel"><div class="panel-heading"><div><h3>运行时指纹命中 · {{(result.runtimeItems?.length||0).toLocaleString('zh-CN')}} 条</h3><p>仅包含已上报指纹的运行时观察。</p></div></div><p v-if="!result.runtimeItems?.length" class="message">当前范围没有已记录运行时指纹命中；未启用指纹的历史观察保持未知。</p><div v-else class="table-wrap table-scroll" role="region" tabindex="0" aria-label="运行时指纹命中"><table class="data-table value-runtime-table"><thead><tr><th scope="col">来源 / 服务</th><th scope="col">实际方法与路由</th><th scope="col">主体 / IP</th><th scope="col">位置 / 标识</th><th scope="col" class="table-date">观察与记录</th></tr></thead><tbody><tr v-for="(hit,index) in result.runtimeItems" :key="index"><th scope="row">{{hit.source}}<small>{{hit.service}} · #{{hit.sourceId}}</small></th><td><code>{{hit.method}}</code> <span class="mono">{{hit.route}}</span></td><td><span class="mono">{{hit.subjectRef||'主体未记录'}}</span><small class="mono">{{hit.clientIp||'IP 未记录'}}</small></td><td><span class="mono">{{hit.locator}}</span><small>{{hit.category}}</small></td><td class="table-date">{{formatDate(hit.observedAt)}}<small class="mono">{{hit.record}}</small></td></tr></tbody></table></div></section><section v-if="result && !fileOnly" class="panel"><div class="panel-heading"><div><h3>来源显式登记的加解密关系 · {{(result.relations?.length||0).toLocaleString('zh-CN')}} 条</h3><p>仅展示客户侧仪表登记、绑定授权观察记录的匿名输入输出关系；平台未解密数据，不证明数据库加密有效或真实人员身份。</p></div></div><p v-if="!result.relations?.length" class="message">没有命中已登记的加解密转换关系；未采集部分保持未知。</p><div v-else class="table-wrap table-scroll" role="region" tabindex="0" aria-label="已登记指纹转换关系"><table class="data-table value-relation-table"><thead><tr><th scope="col">来源 / 证据</th><th scope="col">操作 / 算法</th><th scope="col">输入指纹</th><th scope="col">输出指纹</th><th scope="col" class="table-date">观察</th></tr></thead><tbody><tr v-for="relation in result.relations" :key="relation.id"><th scope="row">{{relation.source}}<small class="mono">{{relation.record}}</small><small class="mono">trace {{relation.traceRef}} / span {{relation.spanRef}}</small></th><td><span class="badge" :class="relation.operation==='encrypt' ? 'status-verified' : relation.operation==='decrypt' ? 'status-needs_work' : 'status-in_review'">{{relation.operation==='encrypt'?'加密':relation.operation==='decrypt'?'解密':relation.operation}}</span><small class="mono">{{relation.algorithm}}</small></td><td><details><summary>{{relation.input.keyId}} · {{relation.input.version}}</summary><pre data-copy-enhanced="true">{{JSON.stringify(relation.input,null,2)}}</pre></details></td><td><details><summary>{{relation.output.keyId}} · {{relation.output.version}}</summary><pre data-copy-enhanced="true">{{JSON.stringify(relation.output,null,2)}}</pre></details></td><td class="table-date">{{formatDate(relation.observedAt)}}<div class="value-current-wrap"><span class="badge" :class="relation.current ? 'status-verified' : 'status-draft'">{{relation.current?'当前授权观察':'历史来源关系'}}</span></div></td></tr></tbody></table></div></section></section></template>
<style scoped>
.value-search { display: grid; gap: 18px; min-width: 0; }
.value-search h2 { font-size: 18px; font-weight: 660; letter-spacing: -0.02em; }
.value-search h3 { font-size: 15px; font-weight: 640; letter-spacing: -0.015em; }
.value-search p:not(.message):not(.empty-state) { font-size: var(--type-meta); color: var(--secondary); line-height: 1.75; max-width: 65ch; }
.value-form { padding: 20px 22px; display: grid; gap: 16px; }
.value-form label { display: grid; gap: 7px; font-size: var(--type-meta); font-weight: 600; min-width: 0; }
.value-form textarea, .value-form input { max-width: 100%; min-width: 0; }
.value-form input { max-width: 260px; }
.value-form select { width: min(100%, 480px); }
.value-form .value-scope { max-width: none; }
.value-response { color: var(--secondary); font-size: var(--type-meta); }
.value-form button { justify-self: start; }
.value-search table { width: 100%; min-width: 760px; table-layout: fixed; }
.value-file-table th:first-child { width: 24%; }
.value-file-table th:nth-child(2) { width: 14%; }
.value-file-table th:nth-child(3) { width: 26%; }
.value-file-table th:nth-child(4) { width: 18%; }
.value-file-table th:last-child { width: 18%; }
.value-runtime-table th:first-child { width: 18%; }
.value-runtime-table th:nth-child(2) { width: 24%; }
.value-runtime-table th:nth-child(3) { width: 20%; }
.value-runtime-table th:nth-child(4) { width: 18%; }
.value-runtime-table th:last-child { width: 20%; }
.value-relation-table th:first-child { width: 24%; }
.value-relation-table th:nth-child(2) { width: 14%; }
.value-relation-table th:nth-child(3) { width: 21%; }
.value-relation-table th:nth-child(4) { width: 21%; }
.value-relation-table th:last-child { width: 20%; }
.value-search th, .value-search td { font-size: var(--type-caption); vertical-align: top; overflow-wrap: anywhere; }
.value-search small { display: block; color: var(--secondary); font-size: var(--type-caption); margin-top: 4px; overflow-wrap: anywhere; }
.value-current-wrap { margin-top: 6px; }
.value-search code { overflow-wrap: anywhere; }
.value-search summary { cursor: pointer; color: var(--accent); font-weight: 600; min-height: 28px; transition: color 160ms var(--ease-apple); }
.value-search summary:hover { color: var(--ink); }
.value-search pre { white-space: pre-wrap; overflow-wrap: anywhere; max-width: 460px; }
.value-search a { color: var(--accent); }
</style>
