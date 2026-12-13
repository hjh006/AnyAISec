<script setup lang="ts">
import { activityOption } from './activity'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import { useScenarioContext, withAIWorkflow } from './scenario-context'
import AIArtifactProvenance from './AIArtifactProvenance.vue'
import AIAgentInventory from './AIAgentInventory.vue'
import RadialGauge from './RadialGauge.vue'
import './workbench-heading.css'

type AssetKind = 'applications' | 'models' | 'tools'
interface AssetVersion {
  enabled: boolean
  version?: string
  modelIds?: string[]
  toolIds?: string[]
  documentCount?: number
  principalCount?: number
  provider?: string
  region?: string
  protocol?: 'json' | 'mcp_http'
  actionCount?: number
  definitionPinned?: boolean
  highImpact?: boolean
}
interface ActivityBinding { id: number; assetId: number; name: string; assetOwnerTeam?: string }
interface InventoryAsset {
  id: string
  name: string
  draft?: AssetVersion
  published?: AssetVersion
  receipts?: { currentCount: number; historicalCount: number; lastCurrentAt?: string; lastHistoricalAt?: string }
  coverage?: {
    authorizedSources: number
    lastReportAt?: string
    recentReport: boolean
    executionReceipt: boolean
    outputHeldReceipt: boolean
  }
  activities?: ActivityBinding[]
  activityCount?: number
}
interface Inventory {
  draftRevision: number
  publishedRevision: number
  publishedDigest: string
  coverage?: { windowDays: number; publishedApps: number; reportingApps: number }
  applications: InventoryAsset[]
  models: InventoryAsset[]
  tools: InventoryAsset[]
}

const props = defineProps<{ workspace: Workspace; initialSection?: string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const { href } = useScenarioContext(props.workspace.slug)
function inventoryHref(query = '') {
  return href(withAIWorkflow('ai-security/inventory' + (query ? '?' + query : ''), 'security'))
}

function assetKind(section?: string): AssetKind {
  return section === 'models' || section === 'tools' ? section : 'applications'
}
const catalogViews = {
  applications: {
    label: '应用',
    title: 'AI 应用资产',
    description: '对照应用资产的草稿与发布版本，核对运行回执和关联处理活动。',
    listTitle: '应用列表',
    placeholder: '应用名称或标识',
  },
  models: {
    label: '模型',
    title: 'AI 模型资产',
    description: '对照模型的草稿与发布版本，核对提供方、处理地域与启用状态。',
    listTitle: '模型列表',
    placeholder: '模型名称、标识或提供方',
  },
  tools: {
    label: '工具与 MCP',
    title: '工具与 MCP 资产',
    description: '核对工具协议、许可动作、高影响审批要求和 MCP 定义是否固定。',
    listTitle: '工具与 MCP 列表',
    placeholder: '工具名称、标识或协议（如 MCP）',
  },
} as const
const controller = new AbortController()
const inventory = ref<Inventory>()
const loading = ref(false)
const error = ref('')
const kind = ref<AssetKind>(assetKind(props.initialSection))
const view = computed(() => catalogViews[kind.value])
const query = ref('')
const selectedId = ref('')
const detail = ref<HTMLElement | null>(null)
const tabs = ['applications', 'models', 'tools'] as const

const matched = computed(() => {
  const text = query.value.trim().toLowerCase()
  return (inventory.value?.[kind.value] ?? []).filter(item =>
    !text || [item.name, item.id, item.published?.provider, item.draft?.provider, item.published?.protocol, item.draft?.protocol]
      .some(value => value?.toLowerCase().includes(text)))
})
const selected = computed(() => matched.value.find(item => item.id === selectedId.value) ?? matched.value[0])
const versions = computed(() => [
  { key: 'draft', label: '草稿', value: selected.value?.draft },
  { key: 'published', label: '已发布配置', value: selected.value?.published },
] as const)

async function load() {
  if (loading.value) return
  loading.value = true
  error.value = ''
  try {
    inventory.value = await request<Inventory>(workspacePath(props.workspace.slug) + '/ai-security/inventory', { signal: controller.signal })
  } catch (cause) {
    if (controller.signal.aborted) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    else error.value = describeError(cause)
  } finally { loading.value = false }
}

function select(next: AssetKind, id = '') {
  kind.value = next
  query.value = ''
  selectedId.value = id
  if (next !== assetKind(props.initialSection)) {
    window.location.hash = inventoryHref(next === 'applications' ? '' : 'section=' + next)
  }
}

watch(() => props.initialSection, section => {
  if (section !== 'agents' && !inventory.value) void load()
  const next = assetKind(section)
  if (next === kind.value) return
  kind.value = next
  query.value = ''
  selectedId.value = ''
})

function findAsset(next: 'models' | 'tools', id: string) {
  return inventory.value?.[next].find(item => item.id === id)
}

function receiptHref(app: InventoryAsset, activity?: ActivityBinding) {
  const params = new URLSearchParams({ tab: 'evidence', applicationId: app.id, catalogDigest: inventory.value?.publishedDigest ?? '' })
  return href(withAIWorkflow('ai-security?' + params, 'security'), {
    activityId: activity ? String(activity.id) : '', assetId: activity ? String(activity.assetId) : '',
  })
}

function activityHref(activity: ActivityBinding) {
  return href(withAIWorkflow('activities/'+activity.id, 'security'), {
    activityId: String(activity.id), assetId: String(activity.assetId),
  })
}

function observedState(app: InventoryAsset) {
  if (app.coverage) {
    if (app.coverage.recentReport) return '收到近期上报'
    if (app.coverage.lastReportAt) return '上报已超统计期'
    return app.coverage.authorizedSources ? '授权来源尚无上报' : '当前目录无授权来源'
  }
  if (app.receipts?.currentCount || app.receipts?.historicalCount) return '有保留回执'
  return '暂无运行回执'
}

onMounted(() => { if (props.initialSection !== 'agents') void load() })
onBeforeUnmount(() => controller.abort())
</script>

<template>
  <AIAgentInventory v-if="initialSection === 'agents'" :workspace="workspace" @session-expired="emit('sessionExpired')" />
  <div v-else class="asset-inventory">
    <header class="workbench-masthead">
      <div><h1>AI 资产目录</h1><p>核对应用、模型与工具的草稿、发布版本和关联记录。</p></div>
      <div class="page-actions">
        <a v-if="['owner', 'operator', 'reviewer'].includes(workspace.role)" class="button button-secondary" :href="inventoryHref('section=agents')">Agent 资产与授权</a>
        <a class="button button-secondary" :href="inventoryHref('tab=endpoints')">端侧 AI 发现</a>
        <button class="button button-secondary" type="button" :disabled="loading" @click="load">刷新目录</button>
      </div>
    </header>
    <nav class="workspace-tabs inventory-tabs inventory-type-switch" aria-label="资产类型">
      <button v-for="tab in tabs" :key="tab" type="button"
              :class="{ active: kind === tab }" :aria-pressed="kind === tab" @click="select(tab)">
        {{ catalogViews[tab].label }} <span v-if="inventory" class="inventory-tab-count">{{ inventory[tab].length }}</span>
      </button>
    </nav>
    <p v-if="error" class="message message-error" role="alert">{{ error }}<span v-if="inventory"> 下方保留上次读取结果。</span></p>
    <p v-if="loading" class="message" role="status">正在读取{{ view.title }}…</p>
    <div v-if="inventory" :aria-busy="loading">
      <AIArtifactProvenance v-if="kind !== 'applications'" :workspace="workspace" :kind="kind === 'models' ? 'model' : 'tool'"
        :asset-id="selected?.id" @session-expired="emit('sessionExpired')" />
      <section class="inventory-release" aria-label="目录版本">
        <div class="inventory-release-tile glass-spotlight" data-tone="blue">
          <span>草稿修订</span>
          <strong>{{ inventory.draftRevision ? 'v' + inventory.draftRevision : '尚未登记' }}</strong>
        </div>
        <div class="inventory-release-tile glass-spotlight" data-tone="good">
          <span>发布版本</span>
          <strong>{{ inventory.publishedRevision ? 'v' + inventory.publishedRevision : '尚未发布' }}</strong>
        </div>
        <div v-if="kind === 'applications' && inventory.coverage && inventory.coverage.publishedApps" class="inventory-release-tile inventory-release-coverage glass-spotlight" data-tone="teal">
          <div class="inventory-release-copy">
            <span>发布启用应用中近 {{ inventory.coverage.windowDays }} 天有上报</span>
            <strong>{{ inventory.coverage.reportingApps.toLocaleString('zh-CN') }} <em>/ {{ inventory.coverage.publishedApps.toLocaleString('zh-CN') }}</em></strong>
          </div>
          <RadialGauge :value="inventory.coverage.reportingApps" :total="inventory.coverage.publishedApps" :size="42" :stroke="4" tone="teal" />
        </div>
        <div v-if="inventory.publishedDigest" class="inventory-release-tile inventory-release-digest glass-spotlight" data-tone="violet">
          <span>发布目录摘要</span>
          <code>{{ inventory.publishedDigest }}</code>
        </div>
      </section>

      <div class="inventory-workbench">
        <section class="panel inventory-list" aria-labelledby="inventory-list-title">
          <div class="panel-heading"><div><h2 id="inventory-list-title">{{ view.listTitle }}</h2><p>{{ view.description }}</p></div></div>
          <div class="inventory-controls">
            <label class="field">搜索{{ view.label }}<input v-model="query" type="search" autocomplete="off" :placeholder="view.placeholder"></label>
          </div>
          <ul v-if="matched.length" class="inventory-entries">
            <li v-for="item in matched" :key="item.id">
              <button type="button" :aria-pressed="selected?.id === item.id" @click="selectedId = item.id">
                <span class="inventory-entry-main">
                  <span class="inventory-entry-title">
                    <i class="inventory-state-dot" :data-state="item.published ? (item.published.enabled ? 'enabled' : 'disabled') : 'draft'" aria-hidden="true"></i>
                    <strong>{{ item.name || item.id }}</strong>
                  </span>
                  <code>{{ item.id }}</code>
                </span>
                <span class="inventory-entry-status">
                  <span class="inventory-status-pill" :data-state="item.published ? (item.published.enabled ? 'enabled' : 'disabled') : 'draft'">{{ item.published ? item.published.enabled ? '已发布 · 启用' : '已发布 · 停用' : '仅草稿' }}</span>
                  <small v-if="kind === 'applications'">{{ observedState(item) }}</small>
                </span>
              </button>
            </li>
          </ul>
          <p v-else class="empty-state">{{ query.trim() ? '未找到匹配的' : '尚未登记' }}{{ view.label }}。</p>
          <button v-if="selected" type="button" class="inventory-detail-jump table-link" @click="detail?.scrollIntoView({block:'start'}); detail?.focus({preventScroll:true})">查看选中资产详情</button>
        </section>

        <section v-if="selected" id="inventory-asset-detail" ref="detail" tabindex="-1" class="panel inventory-detail" aria-labelledby="inventory-detail-title">
          <div class="panel-heading">
            <div><h2 id="inventory-detail-title">{{ selected.name || selected.id }}</h2><p class="mono">{{ selected.id }}</p></div>
            <span class="badge" :class="selected.published ? (selected.published.enabled ? 'status-verified' : 'status-needs_work') : 'status-draft'">
              {{ selected.published ? (selected.published.enabled ? '已发布 · 启用' : '已发布 · 停用') : '仅草稿' }}
            </span>
          </div>
          <section v-if="kind === 'applications' && selected.receipts" class="inventory-observation">
            <h3>应用回执与处理活动</h3>
            <dl class="inventory-facts">
              <template v-if="selected.coverage && inventory.coverage">
                <div><dt>当前目录授权来源</dt><dd>{{ selected.coverage.authorizedSources.toLocaleString('zh-CN') }} 个</dd></div>
                <div><dt>授权来源最近上报</dt><dd>{{ selected.coverage.lastReportAt ? formatDate(selected.coverage.lastReportAt) : '暂无上报' }}</dd><dd v-if="selected.coverage.lastReportAt" class="table-secondary">{{ observedState(selected) }}</dd></div>
                <div><dt>近 {{ inventory.coverage.windowDays }} 天执行结果回执</dt><dd :class="selected.coverage.executionReceipt ? 'fact-positive' : 'fact-muted'">{{ selected.coverage.executionReceipt ? '已收到' : '尚未收到' }}</dd></div>
                <div><dt>近 {{ inventory.coverage.windowDays }} 天输出拦截回执</dt><dd :class="selected.coverage.outputHeldReceipt ? 'fact-positive' : 'fact-muted'">{{ selected.coverage.outputHeldReceipt ? '已收到' : '尚未收到' }}</dd></div>
              </template>
              <div><dt>发布版本保留回执</dt><dd>{{ selected.receipts.currentCount.toLocaleString('zh-CN') }} 条</dd><dd v-if="selected.receipts.lastCurrentAt" class="table-secondary">最近 {{ formatDate(selected.receipts.lastCurrentAt) }}</dd></div>
              <div><dt>其他版本回执</dt><dd>{{ selected.receipts.historicalCount.toLocaleString('zh-CN') }} 条</dd><dd v-if="selected.receipts.lastHistoricalAt" class="table-secondary">最近 {{ formatDate(selected.receipts.lastHistoricalAt) }}</dd></div>
            </dl>
            <p class="inventory-note">保留回执包含历史来源。近期执行和输出拦截回执仅说明来源上报的对应执行。</p>
            <a v-if="selected.published && inventory.publishedDigest" class="button button-secondary" :href="receiptHref(selected)">查看应用版本回执</a>
            <p v-if="selected.activities?.length" class="inventory-note">当前关联 {{ selected.activityCount }} 项 AI 处理活动<span v-if="(selected.activityCount ?? 0) > selected.activities.length">，显示最近 {{ selected.activities.length.toLocaleString('zh-CN') }} 项</span>。</p>
            <ul v-if="selected.activities?.length" class="inventory-relations">
              <li v-for="activity in selected.activities" :key="activity.id">
                <div><a class="table-link" :href="activityHref(activity)">{{ activityOption(activity) }}</a><span class="table-secondary inventory-activity-owner">资产责任团队 {{ activity.assetOwnerTeam || '待登记' }}</span></div>
                <a class="table-link" :href="receiptHref(selected, activity)">查看活动范围回执</a>
              </li>
            </ul>
          </section>
          <div class="inventory-versions">
            <section v-for="version in versions" :key="version.key" class="inventory-version" :data-version="version.key">
              <div class="inventory-version-head">
                <h3>{{ version.label }}</h3>
                <span v-if="version.value" class="badge" :class="version.value.enabled ? 'status-verified' : 'status-needs_work'">{{ version.value.enabled ? '启用' : '停用' }}</span>
              </div>
              <p v-if="!version.value" class="table-secondary">未列入{{ version.label }}</p>
              <template v-else>
                <p v-if="version.value.version" class="inventory-version-tag mono">{{ version.value.version }}</p>
                <template v-if="kind === 'applications'">
                  <p class="table-secondary">{{ version.value.documentCount ?? 0 }} 份资料 · {{ version.value.principalCount ?? 0 }} 个身份引用</p>
                  <h4>关联模型</h4>
                  <ul v-if="version.value.modelIds?.length" class="inventory-asset-links">
                    <li v-for="id in version.value.modelIds" :key="id"><button v-if="findAsset('models', id)" type="button" class="inventory-chip-link" @click="select('models', id)">{{ findAsset('models', id)?.name || id }}</button><span v-else class="inventory-chip-muted">{{ id }}</span></li>
                  </ul>
                  <p v-else class="table-secondary">无模型引用</p>
                  <h4>关联工具</h4>
                  <ul v-if="version.value.toolIds?.length" class="inventory-asset-links">
                    <li v-for="id in version.value.toolIds" :key="id"><button v-if="findAsset('tools', id)" type="button" class="inventory-chip-link" @click="select('tools', id)">{{ findAsset('tools', id)?.name || id }}</button><span v-else class="inventory-chip-muted">{{ id }}</span></li>
                  </ul>
                  <p v-else class="table-secondary">无工具引用</p>
                </template>
                <dl v-else-if="kind === 'models'" class="inventory-facts inventory-facts-compact">
                  <div><dt>提供方</dt><dd>{{ version.value.provider || '未登记' }}</dd></div>
                  <div><dt>处理地域</dt><dd>{{ version.value.region || '未登记' }}</dd></div>
                </dl>
                <dl v-else class="inventory-facts inventory-facts-compact">
                  <div><dt>协议</dt><dd class="mono">{{ version.value.protocol === 'mcp_http' ? 'MCP HTTP' : 'JSON HTTP' }}</dd></div>
                  <div><dt>许可动作</dt><dd>{{ version.value.actionCount ?? 0 }} 项</dd></div>
                  <div><dt>高影响审批</dt><dd :class="version.value.highImpact ? 'fact-warn' : ''">{{ version.value.highImpact ? '需要' : '未标记' }}</dd></div>
                  <div v-if="version.value.protocol === 'mcp_http'"><dt>MCP 定义摘要</dt><dd :class="version.value.definitionPinned ? 'fact-positive' : 'fact-warn'">{{ version.value.definitionPinned ? '已固定' : '尚未完整固定' }}</dd></div>
                </dl>
              </template>
            </section>
          </div>
        </section>
      </div>
    </div>
  </div>
</template>

<style scoped>
.asset-inventory { min-width: 0; }
.inventory-type-switch { margin-block-end: var(--section-gap); }
.inventory-tab-count {
  display: inline-grid;
  place-items: center;
  min-width: 20px;
  height: 20px;
  padding: 0 6px;
  margin-inline-start: 4px;
  border-radius: 999px;
  background: color-mix(in srgb, var(--surface-subtle) 88%, transparent);
  border: 1px solid var(--line);
  font-size: 12px;
  font-weight: 650;
  font-variant-numeric: tabular-nums;
}
.inventory-release {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
  margin-block-end: 18px;
}
.inventory-release:not(:has(.inventory-release-coverage)) {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}
.inventory-release-tile {
  --tile-accent: var(--accent);
  position: relative;
  overflow: hidden;
  display: grid;
  align-content: center;
  gap: 6px;
  min-width: 0;
  padding: 15px 18px;
  border: 1px solid var(--card-border);
  border-radius: 15px;
  background:
    linear-gradient(90deg, color-mix(in srgb, var(--tile-accent) 78%, transparent), transparent 76%) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    radial-gradient(ellipse 85% 80% at 100% 0%, color-mix(in srgb, var(--tile-accent) 13%, transparent), transparent 68%),
    var(--surface-solid);
  box-shadow: var(--card-specular), var(--card-shadow);
  transition: transform 180ms var(--ease-apple), border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}
.inventory-release-tile:hover {
  transform: translateY(-2px);
  border-color: var(--spot-border);
  box-shadow: var(--card-specular), var(--card-shadow-hover);
}
.inventory-release-tile[data-tone="good"] { --tile-accent: var(--state-good); }
.inventory-release-tile[data-tone="teal"] { --tile-accent: var(--teal); }
.inventory-release-tile[data-tone="violet"] { --tile-accent: var(--violet); }
.inventory-release-coverage {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.inventory-release-copy {
  display: grid;
  gap: 4px;
  min-width: 0;
}
.inventory-release-digest {
  grid-column: 1 / -1;
}
.inventory-release-tile span, .inventory-facts dt { color: var(--secondary); font-size: 12px; font-weight: 560; }
.inventory-release-tile strong { font-size: 22px; font-weight: 700; letter-spacing: -0.02em; font-variant-numeric: tabular-nums; line-height: 1.2; }
.inventory-release-tile strong em { font-style: normal; font-size: 13px; font-weight: 500; color: var(--secondary); }
.inventory-release-tile code { font-size: 12px; overflow-wrap: anywhere; }
.inventory-workbench { display: grid; grid-template-columns: minmax(300px, 2fr) minmax(0, 3fr); align-items: start; gap: 18px; }
.inventory-workbench > .panel { min-width: 0; }
.inventory-detail {
  container-type: inline-size;
  position: sticky;
  top: var(--sticky-offset, 76px);
  max-height: calc(100dvh - var(--sticky-offset, 76px) - 20px);
  overflow-y: auto;
}
.inventory-controls { padding: 14px 16px; border-bottom: 1px solid var(--line); }
.inventory-tabs { display: flex; flex-wrap: wrap; gap: 6px; margin-bottom: 16px; }
.inventory-entries, .inventory-relations, .inventory-asset-links { list-style: none; margin: 0; padding: 0; }
.inventory-entries { padding: 8px; display: grid; gap: 6px; }
.inventory-entries button {
  width: 100%;
  display: flex;
  gap: 12px;
  padding: 12px 14px;
  border: 1px solid transparent;
  border-radius: 12px;
  background: transparent;
  color: var(--ink);
  text-align: start;
  justify-content: space-between;
  align-items: center;
  cursor: pointer;
  transition: background-color 160ms var(--ease-apple), border-color 160ms var(--ease-apple), box-shadow 160ms var(--ease-apple);
}
.inventory-entries button:hover {
  background: color-mix(in srgb, var(--surface-subtle) 78%, transparent);
  border-color: var(--line);
}
.inventory-entries button[aria-pressed=true] {
  background: color-mix(in srgb, var(--accent-soft) 72%, var(--surface-solid));
  border-color: color-mix(in srgb, var(--accent) 44%, var(--line));
  box-shadow: inset 3px 0 var(--accent);
}
.inventory-entry-main { min-width: 0; display: grid; align-content: start; gap: 4px; overflow-wrap: anywhere; }
.inventory-entry-title { display: inline-flex; align-items: center; gap: 8px; min-width: 0; }
.inventory-state-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex: none;
  background: var(--secondary);
}
.inventory-state-dot[data-state="enabled"] { background: var(--state-good); box-shadow: 0 0 9px color-mix(in srgb, var(--state-good) 70%, transparent); }
.inventory-state-dot[data-state="disabled"] { background: var(--state-warn); box-shadow: 0 0 8px color-mix(in srgb, var(--state-warn) 60%, transparent); }
.inventory-entries code { color: var(--secondary); font-size: 12px; overflow-wrap: anywhere; }
.inventory-entry-status { display: grid; justify-items: end; gap: 4px; flex: none; text-align: end; font-size: 12px; color: var(--secondary); }
.inventory-entry-status small { font-size: 12px; line-height: 1.35; }
.inventory-status-pill {
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 600;
  border: 1px solid var(--line);
  background: color-mix(in srgb, var(--surface-subtle) 80%, transparent);
  color: var(--secondary);
}
.inventory-status-pill[data-state="enabled"] { color: var(--state-good); background: var(--state-good-bg); border-color: var(--state-good-line); }
.inventory-status-pill[data-state="disabled"] { color: var(--state-warn); background: var(--state-warn-bg); border-color: var(--state-warn-line); }
.inventory-detail-jump { display: none; align-items: center; min-height: 40px; margin: 4px 16px 8px; padding: 0; border: 0; background: transparent; color: var(--accent); font-size: 12.5px; cursor: pointer; }
.inventory-observation { padding: 18px 20px; border-bottom: 1px solid var(--line); min-width: 0; }
.inventory-observation h3 { margin: 0 0 12px; font-size: 15px; font-weight: 650; }
.inventory-facts {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 170px), 1fr));
  gap: 10px;
  margin: 0 0 12px;
}
.inventory-facts-compact {
  grid-template-columns: minmax(0, 1fr);
}
.inventory-facts > div {
  padding: 11px 13px;
  border: 1px solid var(--card-border);
  border-radius: 12px;
  background: color-mix(in srgb, var(--surface-subtle) 58%, transparent);
  min-width: 0;
}
.inventory-facts dd { margin: 5px 0 0; font-size: 13.5px; font-weight: 620; font-variant-numeric: tabular-nums; overflow-wrap: anywhere; }
.fact-positive { color: var(--state-good); }
.fact-warn { color: var(--state-warn); }
.fact-muted { color: var(--secondary); }
.inventory-observation .button { margin-block: 4px 10px; }
.inventory-note { color: var(--secondary); font-size: 12.5px; line-height: 1.65; margin: 8px 0; }
.inventory-relations { margin-top: 8px; }
.inventory-relations li { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: 4px 12px; padding: 10px 0; border-top: 1px solid var(--line); }
.inventory-activity-owner { display: block; margin-top: 3px; }
.inventory-versions { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px; padding: 18px 20px; }
.inventory-version {
  padding: 16px 18px;
  border: 1px solid var(--card-border);
  border-radius: 14px;
  background: color-mix(in srgb, var(--surface-subtle) 50%, var(--surface-solid));
  box-shadow: var(--card-specular);
  min-width: 0;
}
.inventory-version[data-version="published"] {
  background:
    radial-gradient(ellipse 80% 70% at 100% 0%, color-mix(in srgb, var(--state-good) 11%, transparent), transparent 66%),
    var(--surface-solid);
  border-color: color-mix(in srgb, var(--state-good) 26%, var(--card-border));
}
.inventory-version-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 10px;
}
.inventory-version-head h3 { margin: 0; font-size: 15px; font-weight: 650; }
.inventory-version-tag { margin: 0 0 8px; font-size: 12.5px; color: var(--secondary); }
.inventory-version h4 { margin: 14px 0 8px; font-size: 12.5px; font-weight: 620; color: var(--secondary); }
.inventory-asset-links { display: flex; flex-wrap: wrap; gap: 7px; }
.inventory-chip-link,
.inventory-chip-muted {
  display: inline-flex;
  align-items: center;
  padding: 4px 11px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 580;
  border: 1px solid var(--card-border);
  background: var(--surface-solid);
  color: var(--accent);
  overflow-wrap: anywhere;
}
.inventory-chip-link {
  cursor: pointer;
  transition: background-color 150ms var(--ease-apple), border-color 150ms var(--ease-apple), transform 150ms var(--ease-apple);
}
.inventory-chip-link:hover {
  background: var(--accent-soft);
  border-color: color-mix(in srgb, var(--accent) 44%, var(--line));
  transform: translateY(-1px);
}
.inventory-chip-muted { color: var(--secondary); }
@container (max-width: 540px) {
  .inventory-versions { grid-template-columns: minmax(0, 1fr); }
}
@media (max-width: 1120px) {
  .inventory-workbench { grid-template-columns: minmax(0, 1fr); }
  .inventory-detail { position: static; max-height: none; overflow: visible; }
  .inventory-detail-jump { display: inline-flex; }
}
@media (max-width: 780px) {
  .inventory-release,
  .inventory-release:not(:has(.inventory-release-coverage)) { grid-template-columns: minmax(0, 1fr); }
}
@media (max-width: 600px) {
  .inventory-versions { grid-template-columns: minmax(0, 1fr); }
}
</style>
