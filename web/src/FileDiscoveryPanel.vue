<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { ApiError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import { scenarioContextHref } from './scenario-context'
import type { CatalogEntry, DiscoverySource } from './discovery'
const props=defineProps<{workspace:Workspace}>();const emit=defineEmits<{sessionExpired:[]}>()
const sources=ref<DiscoverySource[]>([]),files=ref<CatalogEntry[]>([]),error=ref(''),loading=ref(false);const controller=new AbortController()
async function load(){loading.value=true;error.value='';try{const [a,b]=await Promise.all([request<{items:DiscoverySource[]}>(workspacePath(props.workspace.slug)+'/discovery/sources',{signal:controller.signal}),request<{items:CatalogEntry[]}>(workspacePath(props.workspace.slug)+'/catalog?kind=file',{signal:controller.signal})]);sources.value=a.items.filter(s=>s.provider==='local_files');files.value=b.items}catch(e){if(!controller.signal.aborted){if(e instanceof ApiError&&e.status===401)emit('sessionExpired');else error.value=describeError(e)}}finally{loading.value=false}}
function evidence(file:CatalogEntry){return file.metadata.fileEvidence as {mediaType?:string;sizeBytes?:number;contentDigest?:string;scope?:string;fields?:{name:string;type:string;hits?:{ruleKey:string;ruleVersion:number;category:string;method:string;matchCount:number;scannedCount:number}[]}[];locations?:{unit:string;index:number;ruleKey:string;ruleVersion:number;category:string;matchCount:number}[];coverage?:{status:string;warnings?:string[]}}|undefined}
function coverageBadgeClass(status?: string) {
  const s = (status || '').toLowerCase()
  if (s === 'complete' || s === 'full' || s === 'covered' || s === 'ok') return 'status-verified'
  if (s === 'partial' || s === 'truncated' || s === 'skipped' || s === 'warning') return 'status-needs_work'
  if (s === 'failed' || s === 'error' || s === 'unsupported') return 'status-danger'
  return 'status-in_review'
}
onMounted(load);onBeforeUnmount(()=>controller.abort())
</script>
<template><section class="file-discovery"><div class="panel-heading"><div><h2>受控文件接入</h2><p>客户侧采集器仅扫描 SCARLET_FILE_ROOT 内已授权相对目录，平台只接收文件结构、识别统计和证据摘要，不接收正文。</p></div><a class="button button-primary" :href="scenarioContextHref(workspace.slug,'discovery')">配置文件发现来源</a></div><p v-if="error" class="message message-error" role="alert">{{error}}</p><section class="panel"><div class="panel-heading"><div><h3>已登记文件来源 · {{sources.length.toLocaleString('zh-CN')}}</h3><p>来源 provider 选择 local_files，数据库项填写逻辑文件集别名；范围填写“.”或相对目录。绝对路径只在客户侧环境配置。</p></div><button class="button button-secondary" :disabled="loading" @click="load">刷新</button></div><p v-if="loading" class="message" role="status">正在读取文件接入…</p><p v-else-if="!sources.length" class="message">尚未登记文件来源。先配置来源并部署客户侧采集器，再运行采集。</p><ul v-else><li v-for="source in sources" :key="source.id"><div class="file-source-head"><span><strong>{{source.source}}</strong> · {{source.database}} · {{source.scopes.join(', ')||'.'}}</span><span class="badge" :class="source.enabled ? 'status-verified' : 'status-draft'">{{source.enabled?'已启用':'已暂停'}}</span></div><small>{{source.latestRun?'最近观察 '+formatDate(source.latestRun.observedAt):'尚未收到采集结果'}}</small></li></ul></section><section class="panel"><div class="panel-heading"><div><h3>已观察文件资产</h3><p>当前目录 API 返回范围内的文件记录。完整分页与检索请在业务资产目录中选择“文件”。</p></div><a class="button button-secondary" :href="scenarioContextHref(workspace.slug,'asset-catalog')">查看资产目录</a></div><p v-if="!loading&&!files.length" class="message">尚无文件观察记录。未采集、跳过或不支持的内容属于覆盖缺口。</p><div v-else class="table-wrap table-scroll" role="region" tabindex="0" aria-label="授权文件资产与采集覆盖"><table class="data-table file-assets-table"><thead><tr><th scope="col">文件 / 来源</th><th scope="col">格式 / 大小</th><th scope="col">采集覆盖</th><th scope="col" class="table-date">观察</th></tr></thead><tbody><tr v-for="file in files" :key="file.id"><th scope="row"><a :href="scenarioContextHref(workspace.slug,'classification/'+file.assetId,{assetId:String(file.assetId)})">{{file.name}}</a><small>{{file.source}} · <span class="mono">{{file.sourceRef}}</span></small></th><td><span class="mono">{{evidence(file)?.mediaType||'未知格式'}}</span><small class="file-bytes">{{evidence(file)?.sizeBytes != null ? evidence(file)!.sizeBytes!.toLocaleString('zh-CN') : '未知'}} bytes</small></td><td><span class="badge" :class="coverageBadgeClass(evidence(file)?.coverage?.status)">{{evidence(file)?.coverage?.status||'待核对'}}</span><small>{{evidence(file)?.coverage?.warnings?.map(w=>w==='ocr_requires_review'?'OCR 结果需人工核对':w).join('；')}}</small><details><summary>识别命中与位置证据</summary><p>授权目录 {{evidence(file)?.scope||'未记录'}}；仅保留匿名文件名与源端 HMAC 引用，不上传原路径或正文。</p><ul><li v-for="(field,index) in evidence(file)?.fields||[]" :key="index">{{field.name}} · {{field.type}}<span v-for="(hit,i) in field.hits||[]" :key="i" class="file-hit">{{hit.ruleKey}} v{{hit.ruleVersion}} · {{hit.category}} · {{hit.matchCount}}/{{hit.scannedCount}} · {{hit.method}}</span></li></ul><p v-if="!evidence(file)?.fields?.some(f=>f.hits?.length)">当前结构没有已记录命中，不代表全文无敏感数据。</p><ul><li v-for="(location,index) in (evidence(file)?.locations||[]).slice(0,50)" :key="index">{{location.unit}} #{{location.index}} · {{location.ruleKey}} v{{location.ruleVersion}} · {{location.category}} · {{location.matchCount}} 次</li></ul><p v-if="(evidence(file)?.locations?.length||0)>50">此处显示前 50 条位置，完整来源快照可在资产目录核对。</p></details></td><td class="table-date">{{formatDate(file.observedAt)}}<div class="file-current-wrap"><span class="badge" :class="file.current ? 'status-verified' : 'status-needs_work'">{{file.current?'当前来源观察':'历史观察，需新采集核对'}}</span></div></td></tr></tbody></table></div></section></section></template>
<style scoped>
.file-discovery { display: grid; gap: 18px; min-width: 0; }
.file-discovery > .panel-heading { padding: 0; }
.file-discovery h2 { font-size: 18px; letter-spacing: -0.02em; }
.file-discovery h3 { font-size: 15px; letter-spacing: -0.015em; }
.file-discovery p:not(.message):not(.empty-state) { font-size: var(--type-caption); color: var(--secondary); line-height: 1.8; max-width: 68ch; }
.file-discovery > .panel > ul { list-style: none; padding: 14px 18px 18px; margin: 0; display: grid; gap: 10px; }
.file-discovery > .panel > ul > li {
  padding: 13px 16px;
  border: 1px solid var(--card-border);
  border-radius: 12px;
  background: color-mix(in srgb, var(--surface-subtle) 68%, var(--surface-solid));
  box-shadow: var(--card-specular);
  font-size: var(--type-caption);
  transition: border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple), transform 180ms var(--ease-apple);
}
.file-discovery > .panel > ul > li:hover { border-color: var(--spot-border); box-shadow: var(--card-specular), var(--card-shadow); transform: translateY(-1px); }
.file-source-head { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px; }
.file-discovery small { display: block; font-size: var(--type-caption); font-weight: 400; color: var(--secondary); margin-top: 5px; overflow-wrap: anywhere; }
.file-bytes { font-variant-numeric: tabular-nums; font-family: var(--mono); }
.file-current-wrap { margin-top: 6px; }
.file-discovery table { min-width: 740px; width: 100%; table-layout: fixed; }
.file-assets-table th:first-child { width: 28%; }
.file-assets-table th:nth-child(2) { width: 18%; }
.file-assets-table th:nth-child(3) { width: 34%; }
.file-assets-table th:last-child { width: 20%; }
.file-discovery th, .file-discovery td { font-size: var(--type-caption); vertical-align: top; overflow-wrap: anywhere; }
.file-discovery summary { cursor: pointer; color: var(--accent); min-height: 28px; font-weight: 600; transition: color 160ms var(--ease-apple); }
.file-discovery summary:hover { color: var(--ink); }
.file-discovery details { max-width: 440px; margin-top: 8px; }
.file-discovery details ul { list-style: none; padding: 6px 0 0; margin: 0; display: grid; gap: 6px; }
.file-discovery details li { padding: 7px 10px; border: 1px solid var(--line); border-radius: 8px; background: color-mix(in srgb, var(--surface-subtle) 65%, transparent); font-size: 12px; }
.file-hit {
  display: inline-flex;
  margin-top: 5px;
  margin-right: 6px;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent);
  font-size: 12px;
  font-weight: 560;
}
.file-discovery a { color: var(--accent); }
</style>
