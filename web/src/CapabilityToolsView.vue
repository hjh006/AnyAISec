<script setup lang="ts">
import { defineAsyncComponent, h, type Component, onBeforeUnmount, onMounted, ref, computed } from 'vue'
import type { Workspace } from './api'
import { parseBrowserAnnotation } from './browser-annotations'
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

function validAnnotation(value: string | null): value is string {
  if (!value || value.length > 132000 || !/^[A-Za-z0-9_-]+$/.test(value)) return false
  try {
    const binary = atob(value.replace(/-/g, '+').replace(/_/g, '/'))
    const text = new TextDecoder('utf-8', { fatal: true }).decode(Uint8Array.from(binary, character => character.charCodeAt(0)))
    parseBrowserAnnotation(JSON.parse(text))
    return true
  } catch {
    return false
  }
}

function read(): { id: CapabilityTab; annotation?: string } {
  const params = new URLSearchParams(location.hash.split('?')[1] || '')
  const value = params.get('tab')
  if (value === 'browser') {
    const annotation = params.get('annotation')
    if (validAnnotation(annotation)) return { id: 'browser', annotation }
    const oldURL = window.location.href
    const url = new URL(oldURL)
    params.set('tab', 'files')
    params.delete('annotation')
    url.hash = url.hash.split('?')[0] + '?' + params
    window.history.replaceState(window.history.state, '', url)
    queueMicrotask(() => window.dispatchEvent(new HashChangeEvent('hashchange', { oldURL, newURL: url.href })))
  }
  return { id: tabs.find(tab => tab.id === value)?.id ?? 'files' }
}

const capabilityDetails: Record<CapabilityTab, { stages: string[]; input: string; output: string; boundary: string }> = {
 browser:{stages:['选中页面字段','形成接口字段候选','人工核对并采用'],input:'显式选择的结构化字段元数据',output:'候选关联、来源引用与人工确认',boundary:'不采完整页面正文或输入值；同名候选不代表已证实 DOM 到 API 血缘。'},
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
      <h1>{{ tab === 'browser' ? '浏览器辅助打标' : '接入与调查工具' }}</h1>
      <a class="button button-secondary" :href="scenarioContextHref(workspace.slug, operationsTab ? 'operations' : 'classification')">{{ operationsTab ? '查看运营与处置' : '返回分类分级' }}</a>
    </header>
    <nav v-if="tab !== 'browser'" class="capability-tool-nav" aria-label="接入与调查工具">
      <button v-for="item in tabs" :key="item.id" type="button" :aria-pressed="tab === item.id" aria-controls="capability-tool-body" @click="choose(item.id)">{{ item.label }}</button>
    </nav>
    <div id="capability-tool-body" class="capability-tool-body">
      <BrowserAnnotationsPanel v-if="tab === 'browser'" :key="selection.annotation" :workspace="workspace" @session-expired="emit('sessionExpired')"/>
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
.capability-tools { display: grid; gap: 16px; min-width: 0; }
.capability-tool-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px 20px;
  padding: 4px 0;
}
.capability-tool-header h1 { margin: 0; font-size: clamp(24px, 2.2vw, 34px); line-height: 1.3; }
.capability-tool-header .button { min-height: 44px; }
.capability-tool-nav { display: flex; flex-wrap: wrap; gap: 0 20px; border-bottom: 1px solid var(--line); }
.capability-tool-nav button {
  min-height: 44px;
  padding: 8px 0;
  border: 0;
  border-bottom: 2px solid transparent;
  background: transparent;
  color: var(--secondary);
  font: inherit;
  font-weight: 600;
  cursor: pointer;
}
.capability-tool-nav button:hover, .capability-tool-nav button[aria-pressed="true"] { color: var(--accent); }
.capability-tool-nav button[aria-pressed="true"] { border-bottom-color: var(--accent); }
.capability-tool-body { min-width: 0; }
.capability-tool-notes > summary { min-height: 44px; padding: 10px 16px; color: var(--accent); cursor: pointer; }
.capability-note-body { display: grid; gap: 10px; padding: 4px 16px 16px; color: var(--secondary); }
.capability-note-body dl, .capability-note-body ol, .capability-note-body p { margin: 0; }
.capability-note-body dl { display: grid; gap: 6px; }
.capability-note-body dl > div { display: grid; grid-template-columns: 3em minmax(0, 1fr); gap: 8px; }
.capability-note-body dd { margin: 0; color: var(--ink); }
.capability-note-body ol { padding-inline-start: 1.5em; }
</style>
