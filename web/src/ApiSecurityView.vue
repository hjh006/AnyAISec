<script setup lang="ts">
import './runtime-workspaces.css'
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ApiError, describeError, downloadFile, formatDate, request, workspacePath, type Workspace } from './api'
import { postgresSensitivityLabel as sensitivityLabel } from './postgresql'
import LocalProjection from './LocalProjection.vue'
import Icon from './Icon.vue'
import ApiProtectionNav from './ApiProtectionNav.vue'
import './api-security-view.css'
import './workbench-heading.css'

interface ScanSummary {
  id: number
  source: string
  createdAt: string
  version: string
  operationCount: number
  sensitiveFieldCount: number
  findingCount: number
  checkCount: number
  unresolvedReferences: number
}

interface ScanDetail extends ScanSummary {
  operations: {
    method: string
    path: string
    auth: string
    deprecated: boolean
    sensitiveFields: { location: string; name: string; category: string }[] | null
    findings: { code: string; title: string; severity: string }[] | null
    assetId?: number
    checkId?: number
  }[]
}

const props = defineProps<{ workspace: Workspace; scanId?: string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const home = `#/${encodeURIComponent(props.workspace.slug)}`
const apiPath = workspacePath(props.workspace.slug) + '/api-security/scans'
const scanPath = home + '/api-security'
const detailPath = props.scanId ? apiPath + '/' + encodeURIComponent(props.scanId) : ''
const loading = ref(true)
const loadError = ref('')
const exportError = ref('')
const exporting = ref(false)
const scans = ref<ScanSummary[]>([])
const detail = ref<ScanDetail | null>(null)
const selectedOperationKey = ref('')
const detailTab = ref<'operations'|'findings'|'fields'>('operations')
const visibleOperations = computed(() => detail.value?.operations.filter(operation => detailTab.value === 'findings' ? operation.findings?.length : detailTab.value === 'fields' ? operation.sensitiveFields?.length : true) ?? [])
const selectedOperation = computed(() => visibleOperations.value.find(operation => operation.method + ' ' + operation.path === selectedOperationKey.value) ?? visibleOperations.value[0])
const active = new AbortController()
const authLabels: Record<string, string> = {
  required: '声明鉴权',
  declared: '已声明鉴权',
  anonymous: '允许匿名',
  unspecified: '未声明鉴权',
  invalid: '鉴权声明无效',
}
const severityLabels: Record<string, string> = {
  critical: '严重', high: '高', medium: '中', low: '低', info: '提示',
}
const locationLabels: Record<string, string> = {
  parameter: '参数', request: '请求体', response: '响应体', body: '请求体', query: '查询参数', header: '请求头', path: '路径参数', cookie: 'Cookie',
}

function errorText(error: unknown) {
  if (active.signal.aborted) return ''
  if (error instanceof ApiError && error.status === 401) {
    emit('sessionExpired')
    return ''
  }
  return describeError(error)
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const options = { signal: active.signal }
    if (detailPath) detail.value = await request<ScanDetail>(detailPath, options)
    else {
      const result = await request<{ items: ScanSummary[] }>(apiPath, options)
      if (!Array.isArray(result?.items)) {
        loadError.value = '扫描列表响应缺少有效记录，请重新读取。'
        return
      }
      scans.value = result.items
    }
  } catch (error) {
    loadError.value = errorText(error)
  } finally {
    loading.value = false
  }
}

async function exportScan() {
  if (!detail.value || exporting.value) return
  exporting.value = true
  exportError.value = ''
  try {
    await downloadFile(detailPath + '/export', 'scarlet-plume-api-scan-' + detail.value.id + '.json', active.signal)
  } catch (error) {
    exportError.value = errorText(error)
  } finally {
    exporting.value = false
  }
}

onMounted(() => { void load() })
onBeforeUnmount(() => active.abort())
</script>

<template>
  <div class="api-workbench" :class="{'api-workbench--list': !scanId }">
    <a v-if="scanId" class="back-link api-back" :href="scanPath"><Icon name="back" />返回契约扫描</a>
    <header class="workbench-masthead">
      <div class="api-masthead-copy">
        <p v-if="scanId" class="api-scan-index">API 安全 · 扫描 #{{ scanId }}</p>
        <h1>{{ scanId ? (detail?.source ? detail.source + ' · 契约扫描详情' : 'API 契约扫描详情') : 'API 契约扫描' }}</h1>
        <p class="api-scan-context">
          {{ scanId ? '依据接口契约分析，运行时行为待验证。' : '查看历史契约发现，核对客户侧扫描结果与运行时观测。' }}
        </p>
      </div>
      <div v-if="detail" class="page-actions">
        <button type="button" class="button button-primary api-export" :disabled="exporting" @click="exportScan">
          <Icon name="download" />{{ exporting ? '正在导出…' : '导出 JSON' }}
        </button>
      </div>
    </header>
    <p v-if="exportError" class="message message-error page-feedback" role="alert">{{ exportError }}</p>

    <ApiProtectionNav v-if="!scanId" :slug="workspace.slug" current="contract" />
    <dl v-if="!scanId && scans.length" class="api-metrics" aria-label="最近扫描范围与最新契约">
      <div class="api-metric glass-spotlight"><dt><span class="api-metric-icon api-metric-icon--blue"><Icon name="reports" /></span>已显示扫描（最多 25 次）</dt><dd>{{ scans.length.toLocaleString('zh-CN') }}</dd></div>
      <div class="api-metric glass-spotlight"><dt><span class="api-metric-icon api-metric-icon--teal"><Icon name="api-security" /></span>最新契约 · 接口操作</dt><dd>{{ (scans[0]?.operationCount ?? 0).toLocaleString('zh-CN') }}</dd></div>
      <div class="api-metric glass-spotlight"><dt><span class="api-metric-icon api-metric-icon--violet"><Icon name="classification" /></span>最新契约 · 字段候选</dt><dd>{{ (scans[0]?.sensitiveFieldCount ?? 0).toLocaleString('zh-CN') }}</dd></div>
      <div class="api-metric glass-spotlight"><dt><span class="api-metric-icon api-metric-icon--coral"><Icon name="checks" /></span>最新契约 · 待核查信号</dt><dd>{{ (scans[0]?.findingCount ?? 0).toLocaleString('zh-CN') }}</dd></div>
    </dl>
    <div v-if="!scanId" class="api-scan-layout">    <section  class="panel api-panel" aria-labelledby="api-history-title" :aria-busy="loading">
      <div class="api-panel-heading">
        <div><h2 id="api-history-title">历史契约记录</h2><p>此处保留最近 25 次历史扫描。新扫描统计见统一结果，逐项版本变化与流量证据见运行时契约。</p></div>
        <button type="button" class="button button-secondary" :disabled="loading" @click="load">刷新扫描</button>
      </div>
      <p v-if="loadError" class="message message-error report-feedback" role="alert">{{ loadError }}{{ scans.length ? ' 已保留上次读取的扫描记录。' : '' }}</p>
      <p v-if="loading && !scans.length" class="empty-state" role="status">正在读取扫描记录…</p>
      <div v-if="scans.length" class="api-table-frame table-scroll" role="region" tabindex="0" aria-label="契约历史明细表">
        <table class="api-table api-history-table" role="table">
          <thead role="rowgroup"><tr role="row"><th scope="col" role="columnheader">来源</th><th scope="col" role="columnheader" class="table-number">接口</th><th scope="col" role="columnheader" class="table-number">疑似敏感字段</th><th scope="col" role="columnheader" class="table-number">契约发现</th><th scope="col" role="columnheader" class="table-date">扫描时间</th></tr></thead>
          <tbody role="rowgroup">
            <tr v-for="entry in scans" :key="entry.id" role="row">
              <th scope="row" role="rowheader">
                <a class="table-link" :href="scanPath + '/' + entry.id">{{ entry.source }}</a>
                <span class="api-secondary">OpenAPI {{ entry.version }}</span>
              </th>
              <td role="cell" class="table-number"><span class="api-cell-label" aria-hidden="true">接口</span>{{ entry.operationCount.toLocaleString('zh-CN') }}</td>
              <td role="cell" class="table-number"><span class="api-cell-label" aria-hidden="true">疑似敏感字段</span>{{ entry.sensitiveFieldCount.toLocaleString('zh-CN') }}</td>
              <td role="cell" class="table-number"><span class="api-cell-label" aria-hidden="true">契约发现</span>{{ entry.findingCount.toLocaleString('zh-CN') }}<span class="api-secondary">{{ entry.checkCount.toLocaleString('zh-CN') }} 项关联检查</span></td>
              <td role="cell" class="table-date"><span class="api-cell-label" aria-hidden="true">扫描时间</span><time :datetime="entry.createdAt">{{ formatDate(entry.createdAt) }}</time></td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-else-if="!loading && !loadError" class="empty-state"><strong>暂无 API 扫描</strong><p>可在客户节点生成 openapi_contract 结果，在运行时契约登记并核对新版本。</p></div>
    </section>

<aside class="context-rail api-scan-rail">
      <LocalProjection :slug="workspace.slug" kind="openapi_scan" />
<section class="panel api-panel"><div class="api-panel-heading"><h2>范围与依据</h2></div><div class="api-basis"><p>契约文档在客户侧处理。契约发现需要结合运行时观测、来源取证与独立复核。</p><dl><div><dt>输入范围</dt><dd>OpenAPI 3.0 / 3.1 JSON</dd></div><div><dt>当前权限</dt><dd>查看已登记结果</dd></div><div><dt>行为结论</dt><dd>待运行时验证</dd></div></dl></div></section></aside></div>

    <p v-else-if="loading" class="message" role="status">正在读取 API 扫描结果…</p>
    <div v-else-if="loadError" class="message message-error page-feedback" role="alert"><p>{{ loadError }}</p><button type="button" class="button button-secondary" @click="load">重试接口详情</button></div>
    <template v-else-if="detail">
      <div class="rw-scope-bar"><span><Icon name="reports" /><strong>{{ detail.source }}</strong><template v-if="detail.version"> · OpenAPI {{ detail.version }}</template></span><span>扫描 {{ formatDate(detail.createdAt) }}</span><span>{{ (detail.operationCount ?? 0).toLocaleString('zh-CN') }} 项接口 · {{ (detail.sensitiveFieldCount ?? 0).toLocaleString('zh-CN') }} 项字段候选 · {{ (detail.findingCount ?? 0).toLocaleString('zh-CN') }} 项契约发现 · {{ (detail.checkCount ?? 0).toLocaleString('zh-CN') }} 项关联检查</span></div>
      <div class="rw-api-workspace"><nav class="rw-panel rw-endpoint-list" aria-label="选择契约中的接口"><div class="rw-section-heading"><h2>端点目录</h2><span>{{ (detail.operations?.length ?? 0).toLocaleString('zh-CN') }} 项</span></div><button v-for="operation in detail.operations || []" :key="operation.method + operation.path" type="button" :aria-pressed="selectedOperation === operation" @click="detailTab = 'operations'; selectedOperationKey = operation.method + ' ' + operation.path"><span class="rw-method" :data-method="operation.method.toUpperCase()">{{ operation.method.toUpperCase() }}</span><strong>{{ operation.path }}</strong><small>{{ operation.findings?.length ? operation.findings.length + ' 项契约提示' : '仅契约声明' }}</small></button><p v-if="!detail.operations?.length" class="empty-state">此契约没有可扫描的接口。</p></nav>
      <section v-if="selectedOperation" class="rw-panel rw-contract-comparison"><div class="rw-section-heading"><div><h2><span class="rw-method" :data-method="selectedOperation.method.toUpperCase()">{{ selectedOperation.method.toUpperCase() }}</span>{{ selectedOperation.path }}</h2><p>契约声明、扫描候选与实际观察分别核对。</p></div><a class="button button-secondary" :href="home + '/api-lifecycle'">核对版本变化</a></div><div class="rw-comparison-scroll table-scroll" role="region" tabindex="0" aria-label="契约与观察对照"><table class="data-table rw-comparison-table"><thead><tr><th scope="col">核对对象</th><th scope="col"><Icon name="reports" />契约声明 / 扫描</th><th scope="col"><Icon name="audit" />来源观察</th><th scope="col">下一步依据</th></tr></thead><tbody><tr><th scope="row">鉴权</th><td>{{ authLabels[selectedOperation.auth] || selectedOperation.auth || '未声明' }}</td><td class="rw-unknown">本次契约扫描不返回实际鉴权观察</td><td><a :href="scanPath + '/runtime'">进入运行时核对</a></td></tr><tr><th scope="row">字段类别</th><td><ul v-if="selectedOperation.sensitiveFields?.length" class="rw-compact-list"><li v-for="field in selectedOperation.sensitiveFields" :key="field.location + field.name + field.category"><code>{{ field.name }}</code> · {{ locationLabels[field.location] || field.location }} · {{ sensitivityLabel(field.category) }}</li></ul><span v-else>本次契约未识别到字段候选</span></td><td class="rw-unknown">本页尚未关联运行时内容证据；候选不证明实际返回</td><td><a v-if="selectedOperation.assetId" :href="home + '/classification/' + selectedOperation.assetId">核对资产分类 #{{ selectedOperation.assetId }}</a><span v-else>需取得实际来源及分类依据</span></td></tr><tr><th scope="row">契约提示</th><td><ul v-if="selectedOperation.findings?.length" class="rw-compact-list"><li v-for="(finding, fidx) in selectedOperation.findings" :key="finding.code || fidx">{{ finding.title || finding.code || '契约提示' }} · {{ severityLabels[finding.severity] || finding.severity }}</li></ul><span v-else>本次契约扫描未检出提示</span></td><td class="rw-unknown">静态提示不能直接认定实际漏洞</td><td><a v-if="selectedOperation.checkId" :href="home + '/checks/' + selectedOperation.checkId">查看关联检查 #{{ selectedOperation.checkId }}</a><span v-else>当前接口暂无关联检查</span></td></tr></tbody></table></div><p class="rw-boundary"><Icon name="warning" />没有行为来源的对象保持未知；未检出契约提示不代表接口安全。</p></section></div>
      <details class="rw-ledger"><summary>完整接口台账与采用依据</summary>
      <div class="api-detail-layout"><section class="panel api-panel api-operations" aria-labelledby="api-operations-title">
        <div class="api-panel-heading">
          <h2 id="api-operations-title">接口与发现</h2>
          <p class="api-scan-date">OpenAPI {{ detail.version }} · <time :datetime="detail.createdAt">{{ formatDate(detail.createdAt) }}</time></p>
        </div>
        <nav class="api-detail-tabs" aria-label="扫描结果视图"><button v-for="item in ([{id:'operations',label:'接口'},{id:'findings',label:'发现'},{id:'fields',label:'字段'}] as const)" :key="item.id" type="button" :aria-pressed="detailTab === item.id" @click="detailTab = item.id">{{ item.label }}</button></nav><div v-if="visibleOperations.length" class="api-table-frame table-scroll" role="region" tabindex="0" aria-label="接口明细表">
          <table class="api-table api-operations-table" role="table">
            <thead role="rowgroup">
              <tr role="row">
                <th scope="col" role="columnheader">接口操作</th><th scope="col" role="columnheader">鉴权声明</th>
                <th scope="col" role="columnheader">疑似敏感字段</th><th scope="col" role="columnheader">契约发现</th>
                <th scope="col" role="columnheader" class="table-actions">关联记录</th>
              </tr>
            </thead>
            <tbody role="rowgroup">
              <tr v-for="operation in visibleOperations" :key="operation.method + ' ' + operation.path" role="row" :class="{ 'api-row-selected': selectedOperation === operation }">
                <th scope="row" role="rowheader">
                  <span class="api-endpoint">
                    <span class="api-method mono" :data-method="operation.method.toUpperCase()" :class="{ 'api-method--write': operation.method !== 'GET' && operation.method !== 'HEAD' }">{{ operation.method.toUpperCase() }}</span>
                    <button type="button" class="api-operation-select mono" :aria-pressed="selectedOperation === operation" @click="selectedOperationKey = operation.method + ' ' + operation.path">{{ operation.path }}</button>
                  </span>
                  <span v-if="operation.deprecated" class="api-secondary">已标记弃用</span>
                </th>
                <td role="cell">
                  <span class="api-cell-label" aria-hidden="true">鉴权声明</span>
                  <span class="api-auth" :class="'api-auth--' + operation.auth">{{ authLabels[operation.auth] || operation.auth }}</span>
                </td>
                <td role="cell">
                  <span class="api-cell-label" aria-hidden="true">疑似敏感字段</span>
                  <details v-if="operation.sensitiveFields?.length" class="api-fields">
                    <summary :aria-label="`查看 ${operation.sensitiveFields.length} 个疑似敏感字段详情`">
                      <span v-for="field in operation.sensitiveFields.slice(0, 2)" :key="`${field.location}/${field.name}/${field.category}`" class="api-field-chip mono">{{ field.name }}</span>
                      <span class="api-field-more">
                        <template v-if="operation.sensitiveFields.length > 2">+{{ operation.sensitiveFields.length - 2 }}</template>
                        <Icon name="chevron" />
                      </span>
                    </summary>
                    <ul class="api-field-list">
                      <li v-for="field in operation.sensitiveFields" :key="`${field.location}/${field.name}/${field.category}`">
                        <span class="mono">{{ field.name }}</span>
                        <span class="api-secondary">{{ locationLabels[field.location] || field.location }} · {{ sensitivityLabel(field.category) }}</span>
                      </li>
                    </ul>
                  </details>
                  <span v-else class="api-muted">未识别到</span>
                </td>
                <td role="cell">
                  <span class="api-cell-label" aria-hidden="true">契约发现</span>
                  <ul v-if="operation.findings?.length" class="api-findings">
                    <li v-for="(finding, fidx) in operation.findings" :key="finding.code || fidx" class="api-finding" :class="'api-finding--' + finding.severity">
                      <span>
                        <strong class="api-finding-title">{{ (finding.title || finding.code || '契约提示').split('，', 1)[0] }}</strong>
                        <span v-if="finding.title?.includes('，')" class="api-finding-detail">{{ finding.title.slice(finding.title.indexOf('，') + 1) }}</span>
                      </span>
                      <span class="api-severity">{{ severityLabels[finding.severity] || finding.severity }}</span>
                    </li>
                  </ul>
                  <span v-else class="api-muted">未检出</span>
                </td>
                <td role="cell" class="table-actions">
                  <span class="api-cell-label" aria-hidden="true">关联记录</span>
                  <a v-if="operation.checkId" class="api-check-link table-link" :href="home + '/checks/' + operation.checkId" :aria-label="`查看检查 #${operation.checkId}`">查看检查<Icon name="arrow" /></a>
                  <span v-else class="api-muted">—</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-else class="empty-state">{{ detail.operations.length ? '当前视图暂无匹配接口。' : '此文档没有可扫描的接口。' }}</p>
        <p class="api-scan-note">
          <Icon name="info" />
          <span>结果基于 OpenAPI 定义。<template v-if="detail.unresolvedReferences"> 有 {{ detail.unresolvedReferences }} 处引用未解析，对应内容未纳入扫描。</template></span>
        </p>
      </section><aside v-if="selectedOperation" class="context-rail"><section class="panel api-panel"><div class="api-panel-heading"><h2>接口采用依据</h2></div><div class="api-basis"><span class="api-method mono" :data-method="selectedOperation.method.toUpperCase()">{{ selectedOperation.method.toUpperCase() }}</span><h3 class="mono">{{ selectedOperation.path }}</h3><span class="badge status-in_review">契约声明 · 待运行时验证</span><dl><div><dt>鉴权声明</dt><dd>{{ authLabels[selectedOperation.auth] || selectedOperation.auth }}</dd></div><div><dt>采用版本</dt><dd>OpenAPI {{ detail.version }}</dd></div><div><dt>扫描来源</dt><dd>{{ detail.source }}</dd></div><div><dt>采用时点</dt><dd>{{ formatDate(detail.createdAt) }}</dd></div><div><dt>生命周期</dt><dd>{{ selectedOperation.deprecated ? '契约已标记弃用' : '未声明弃用' }}</dd></div></dl><a v-if="selectedOperation.checkId" class="button button-primary" :href="home + '/checks/' + selectedOperation.checkId">查看关联检查</a><p v-else class="muted">当前接口暂无关联检查。</p></div></section><section class="panel api-panel"><div class="api-panel-heading"><h3>字段候选</h3></div><ul v-if="selectedOperation.sensitiveFields?.length" class="api-proof-fields"><li v-for="field in selectedOperation.sensitiveFields" :key="field.location + field.name"><strong class="mono">{{ field.name }}</strong><small>{{ locationLabels[field.location] || field.location }} · {{ sensitivityLabel(field.category) }}</small></li></ul><p v-else class="empty-state">契约范围内未识别到字段候选。</p></section></aside></div>
      </details>
    </template>
  </div>
</template>
