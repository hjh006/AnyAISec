<script setup lang="ts">
import { defineAsyncComponent, h, type Component, onBeforeUnmount, onMounted, ref, computed } from 'vue'
import type { Workspace } from './api'
import { decodeAnnotation, type BrowserAnnotationInput } from './browser-annotations'
import { scenarioContextHref } from './scenario-context'
function panel(loader:()=>Promise<{default:Component}>){return defineAsyncComponent({loader,delay:0,loadingComponent:()=>h('p',{class:'message',role:'status'},'正在载入工具…'),timeout:20000,errorComponent:()=>h('section',{class:'message message-error',role:'alert'},[h('p','工具资源暂时无法载入，请检查网络连接。'),h('button',{type:'button',class:'button button-secondary',onClick:()=>window.location.reload()},'重新载入页面')])})}
const BrowserAnnotationsPanel=panel(()=>import('./BrowserAnnotationsPanel.vue'))
const FileDiscoveryPanel=panel(()=>import('./FileDiscoveryPanel.vue'))
const ValueSearchPanel=panel(()=>import('./ValueSearchPanel.vue'))
const OperationsReportsPanel=panel(()=>import('./OperationsReportsPanel.vue'))
const ClassificationDeliveryPanel=panel(()=>import('./ClassificationDeliveryPanel.vue'))
const DataSecurityPanel=panel(()=>import('./DataSecurityPanel.vue'))
const props=defineProps<{workspace:Workspace}>();const emit=defineEmits<{sessionExpired:[]}>()
const tabs = [
  { id: 'files', label: '文件接入' },
  { id: 'value-search', label: '数据指纹溯源' },
  { id: 'data-security', label: '数据外发与调查' },
  { id: 'reports', label: '运营报告' },
  { id: 'delivery', label: '事件与结果投递' },
] as const
type CapabilityTab = typeof tabs[number]['id'] | 'browser'

function read(): { id: CapabilityTab; annotation?: BrowserAnnotationInput } {
  const url = new URL(window.location.href)
  const [, raw] = url.hash.split('?')
  const params = new URLSearchParams(raw)
  const value = params.get('tab')
  if (value === 'browser') {
    const annotation = decodeAnnotation(params.get('annotation') || '')
    // Remove all file data from the URL, including unsupported legacy previews.
    window.history.replaceState(window.history.state, '', '#/' + encodeURIComponent(props.workspace.slug) + '/classification/tools?tab=fields')
    return { id: 'browser', annotation }
  }
  return { id: tabs.find(tab => tab.id === value)?.id ?? 'files' }
}

const capabilityDetails: Record<CapabilityTab, { stages: string[]; input: string; output: string; boundary: string }> = {
 browser:{stages:['选中页面字段','形成接口字段候选','人工核对并采用'],input:'已投影的页面代号、字段槽号与类别',output:'候选关联、来源引用与人工确认',boundary:'映射候选只说明类别一致。请核实实际数据关系。'},
 files:{stages:['明确文件授权','客户侧有界识别','核对命中与覆盖缺口'],input:'已授权的文件及预算范围',output:'类型命中、来源摘要与覆盖限制',boundary:'仅处理明确授权的文件范围，不推导未接入目录或任意格式的识别质量。'},
 'value-search':{stages:['建立等值查询','客户侧来源查找','核对命中与显式关系'],input:'源端 HMAC 等值查询 token',output:'来源命中与有证据的转换关系',boundary:'不上传具体值原文，不表示通用解密或自动补全内部数据链路。'},
 delivery:{stages:['核对事件和发布范围','发送至受控目标','核对接收回执'],input:'受控安全事件或已发布分类快照',output:'交付记录、目标与接收回执',boundary:'接收回执记录通知或发布内容的送达，处置结果以来源执行回执为准。'},
 reports:{stages:['明确窗口与来源','核对实际采用证据','冻结报告与缺项'],input:'明确来源、实际窗口与证据范围',output:'可下载技术快照及完整缺项',boundary:'有限审计窗口不等于完整月度日志，内部报告形成不等于正式对外提交。'},
 'data-security':{stages:['核对来源事件','受控动作与回执','新观察与功能验证'],input:'授权来源、事件及准确目标',output:'阶段回执、复测与独立核验依据',boundary:'原生配置、主动集成与用户会话响应范围不同；Windows 功能仍需真实设备证据。'},
}
const selection = ref(read())
const tab = computed(() => selection.value.id)
const current = computed(() => capabilityDetails[tab.value])
const operationsTab = computed(() => ['data-security', 'reports', 'delivery'].includes(tab.value))
function changed(){selection.value=read()}
function choose(id: typeof tabs[number]['id']){
  const oldURL=window.location.href
  const url=new URL(oldURL),[path,query='']=url.hash.split('?'),params=new URLSearchParams(query)
  params.set('tab',id);params.delete('annotation');url.hash=path+'?'+params
  window.history.replaceState(window.history.state,'',url)
  selection.value={id}
  window.dispatchEvent(new HashChangeEvent('hashchange',{oldURL,newURL:url.href}))
}
onMounted(()=>window.addEventListener('hashchange',changed));onBeforeUnmount(()=>window.removeEventListener('hashchange',changed))
</script>
<template>
  <section class="capability-tools">
    <header class="capability-tool-header">
      <div>
        <h1>{{ tab === 'browser' ? '浏览器辅助打标' : '接入与调查工具' }}</h1>
        <p>{{ tab === 'browser' ? '核对字段槽号和类别，按已登记契约选择 API 字段候选。' : '授权文件识别、数据指纹溯源、外发调查、运营报告与事件结果投递。' }}</p>
      </div>
      <a class="button button-secondary" :href="scenarioContextHref(workspace.slug, operationsTab ? 'operations' : 'classification')">{{ operationsTab ? '查看运营与处置' : '返回分类分级' }}</a>
    </header>
    <nav v-if="tab !== 'browser'" class="workspace-tabs capability-tool-nav" aria-label="接入与调查工具">
      <button v-for="item in tabs" :key="item.id" type="button" :aria-pressed="tab === item.id" aria-controls="capability-tool-body" @click="choose(item.id)">{{ item.label }}</button>
    </nav>
    <div id="capability-tool-body" class="capability-tool-body">
      <BrowserAnnotationsPanel v-if="tab === 'browser'" :initial="selection.annotation" :workspace="workspace" @session-expired="emit('sessionExpired')"/>
      <FileDiscoveryPanel v-else-if="tab === 'files'" :workspace="workspace" @session-expired="emit('sessionExpired')"/>
      <ValueSearchPanel v-else-if="tab === 'value-search'" :workspace="workspace" @session-expired="emit('sessionExpired')"/>
      <ClassificationDeliveryPanel v-else-if="tab === 'delivery'" :workspace="workspace" @session-expired="emit('sessionExpired')"/>
      <DataSecurityPanel v-else-if="tab === 'data-security'" :workspace="workspace" @session-expired="emit('sessionExpired')"/>
      <OperationsReportsPanel v-else-if="tab === 'reports'" :workspace="workspace" @session-expired="emit('sessionExpired')"/>
    </div>
    <details :key="tab" class="panel capability-tool-notes">
      <summary>证据范围与采用边界</summary>
      <div class="capability-note-body">
        <dl>
          <div><dt>输入</dt><dd>{{ current.input }}</dd></div>
          <div><dt>输出</dt><dd>{{ current.output }}</dd></div>
        </dl>
        <ol><li v-for="stage in current.stages" :key="stage">{{ stage }}</li></ol>
        <p>{{ current.boundary }}</p>
      </div>
    </details>
  </section>
</template>
<style scoped>
.capability-tools { display: grid; gap: 18px; min-width: 0; }
.capability-tool-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px 20px;
  min-width: 0;
}
.capability-tool-header > div { min-width: 0; flex: 1 1 280px; }
.capability-tool-header p { margin: 8px 0 0; color: var(--secondary); font-size: var(--type-body); line-height: 1.65; max-width: 68ch; }
.capability-tool-header .button { flex: none; min-height: var(--control-height, 38px); }
.capability-tool-body { min-width: 0; }
.capability-tool-notes > summary { min-height: 44px; padding: 12px 18px; color: var(--accent); font-size: var(--type-meta); font-weight: 600; cursor: pointer; transition: background-color 160ms var(--ease-apple), color 160ms var(--ease-apple); }
.capability-tool-notes > summary:hover { color: var(--ink); background: color-mix(in srgb, var(--surface-subtle) 52%, transparent); }
.capability-tool-notes[open] > summary { border-bottom: 1px solid var(--line); }
.capability-note-body { display: grid; gap: 12px; padding: 14px 18px 18px; color: var(--secondary); font-size: var(--type-meta); line-height: 1.75; }
.capability-note-body dl, .capability-note-body ol, .capability-note-body p { margin: 0; max-width: 65ch; }
.capability-note-body dl { display: grid; gap: 8px; }
.capability-note-body dl > div { display: grid; grid-template-columns: 3.5em minmax(0, 1fr); gap: 10px; }
.capability-note-body dd { margin: 0; color: var(--ink); overflow-wrap: anywhere; }
.capability-note-body ol { padding-inline-start: 1.5em; display: grid; gap: 4px; }
@media (max-width: 640px) {
  .capability-note-body dl > div { grid-template-columns: minmax(0, 1fr); gap: 2px; }
}
</style>
