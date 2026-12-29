<script setup lang="ts">
import {computed, ref, watch} from 'vue'
import {ApiError, describeError, formatDate, request} from './api'
import {authModes,contractRules,type ScanResult} from './runtime-contract'
import ResultReference from './ResultReference.vue'

const props=defineProps<{home:string;base:string;source:number;revision:number}>()
const emit=defineEmits<{sessionExpired:[]}>()
type Version={revision:number;active:boolean;updatedAt:string;count:number;engine?:string;versionRef?:string;digest?:string}
type Change={method:string;routeRef:string;status:string;before?:ScanResult;after?:ScanResult;seenAt?:string;workId?:number;caseId?:number}
type Timeline={sourceId:number;revision:number;previous?:number;comparison:string;versions:Version[];operations:Change[]}
const statuses:Record<string,string>={added:'新增',removed:'移除',changed:'变动',unchanged:'未变',baseline:'基线'}
const modes:Record<string,string>={comparable:'逐项比较',first:'无更早的保留版本',inactive:'包含停用版本，暂不比较',key_changed:'密钥代号变化，不能跨版本关联',engine_changed:'扫描版本变化，暂不比较',routes_only:'仅比较路由和弃用状态'}
const result=ref<Timeline>()
const revision=ref(0)
const error=ref('')
const busy=ref(false)
const onlyChanges=ref(false)
const limit=ref(20)
const selected=computed(()=>result.value?.versions.find(v=>v.revision===result.value?.revision))
const rows=computed(()=>result.value?.operations.filter(op=>!onlyChanges.value||op.status!=='unchanged')??[])
const refresh=ref(0)
watch(()=>[props.revision,props.source],()=>{revision.value=0},{immediate:true})
watch(()=>[props.revision,props.source,revision.value,refresh.value],async(_,__,cleanup)=>{
  const controller=new AbortController()
  cleanup(()=>controller.abort())
  result.value=undefined
  busy.value=true
  error.value=''
  limit.value=20
  const selectedRevision=revision.value||props.revision
  try {
    const data=await request<Timeline>(props.base+'/sources/'+props.source+'/contract/history?revision='+selectedRevision,{signal:controller.signal})
    if(controller.signal.aborted)return
    if(data.sourceId!==props.source||data.revision!==selectedRevision||data.versions[0]?.revision!==props.revision)throw new Error('契约已更改，请重新读取最新契约。')
    result.value=data
  } catch(cause) {
    if(controller.signal.aborted)return
    if(cause instanceof ApiError&&cause.status===401)emit('sessionExpired')
    error.value=describeError(cause)
  } finally {if(!controller.signal.aborted)busy.value=false}
},{immediate:true})
function summarize(scan?:ScanResult){
  return scan?[authModes[scan.auth],scan.sensitive+' 个敏感字段候选',...scan.rules.map(code=>contractRules[code])].join(' · '):'无扫描明细'
}
</script>

<template>
  <section class="timeline" :aria-busy="busy">
    <div class="timeline-controls">
      <h3>版本对比与观测</h3>
      <label v-if="result">查看版本
        <select :value="result.revision" @change="revision=Number(($event.target as HTMLSelectElement).value)">
          <option v-for="v in result.versions" :key="v.revision" :value="v.revision">第 {{ v.revision }} 版 · {{ formatDate(v.updatedAt) }}{{v.active?'':' · 停用'}}</option>
        </select>
      </label>
      <label><input type="checkbox" v-model="onlyChanges"> 隐藏未变项</label>
      <button type="button" class="button button-secondary" :disabled="busy" @click="refresh++">刷新观测</button>
    </div>
    <p v-if="error" role="alert" class="message message-error">{{error}}</p>
    <p v-if="busy" role="status">正在核对版本…</p>
    <template v-if="result && selected">
      <p class="table-secondary"><span v-if="result.previous">与第 {{result.previous}} 版对比 · </span>{{modes[result.comparison]}}。仅当前有效版本关联近 24 小时的网关观测。未观测到流量不能证明操作已下线。</p>
      <div class="timeline-controls" v-if="selected.digest && selected.versionRef">
        <span>版本引用</span><ResultReference label="契约版本引用" :value="selected.versionRef" />
        <span>文档摘要</span><ResultReference label="契约文档摘要" :value="selected.digest" />
        <span>{{selected.engine}}</span>
      </div>
      <div class="table-scroll" role="region" aria-label="契约变化与观测" tabindex="0">
        <table class="data-table">
          <thead><tr><th scope="col">变化</th><th scope="col">操作</th><th scope="col">规则结果</th><th scope="col">运行证据</th></tr></thead>
          <tbody>
            <tr v-for="op in rows.slice(0,limit)" :key="op.method+op.routeRef">
              <th scope="row">{{statuses[op.status]}}</th>
              <td>{{op.method}} <ResultReference label="操作引用" :value="op.routeRef"/></td>
              <td>{{summarize(op.after??op.before)}}
                <details v-if="op.before && op.status==='changed'"><summary>上一版本</summary>{{summarize(op.before)}}</details>
                <a v-if="op.caseId && op.workId" :href="home+'/ai-defense/case/'+op.caseId+'?tab=work'">值班事项 #{{op.workId}}</a>
              </td>
              <td>{{op.seenAt?formatDate(op.seenAt,true):result.revision===revision && revision!==props.revision?'历史版本':'未确认'}}</td>
            </tr>
          </tbody>
        </table>
        <p v-if="!rows.length" class="empty-state">筛选后没有操作。</p>
      </div>
      <button v-if="rows.length>limit" type="button" class="button button-secondary" @click="limit+=20">更多变化（剩余 {{rows.length-limit}}）</button>
    </template>
  </section>
</template>
<style scoped>
.timeline {display:grid;gap:12px;min-width:0;padding-block:16px}
.timeline-controls {display:flex;align-items:center;gap:12px;flex-wrap:wrap}
.timeline-controls label {max-width:100%}
.timeline-controls select {max-width:100%}
.timeline a {display:block}
.timeline table {min-width:650px}
.timeline td {white-space:normal}
</style>
