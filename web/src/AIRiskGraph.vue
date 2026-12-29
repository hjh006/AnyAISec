<script setup lang="ts">
import DataScopePaths from './DataScopePaths.vue'
import { computed, onMounted, onUnmounted, ref, shallowRef, useId, watch } from 'vue'
import { ApiError, InputError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import { behaviorOutcomes, type BehaviorWindow } from './ai-agent-behavior'
import { affectedApplications, basisLabels, matchRiskNode, nodeKinds, nodeName, nodeStatuses, relationLabels,
  riskIndex, riskLayout, startNode, validRiskGraph, type GraphBasis, type NodeKind, type RiskGraph, type RiskLink, type RiskNode } from './ai-risk-graph'
import Icon from './Icon.vue'
import './ai-assurance.css'
import './ai-risk-graph.css'

const props = defineProps<{ workspace: Workspace; initialNode?: string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const home = '#/' + encodeURIComponent(props.workspace.slug)
const base = workspacePath(props.workspace.slug) + '/ai-security/risk-graph'
const controller = new AbortController()
const loading = ref(false)
const error = ref('')
const graph = shallowRef<RiskGraph>()
const hours = ref<BehaviorWindow>(168)
const keyword = ref('')
const kind = ref<NodeKind | ''>('')
const basis = ref<GraphBasis | ''>('')
const chosen = ref(props.initialNode ?? '')
const canvas = ref<HTMLElement>()
const width = ref(700)
const marker = useId()
const nodeIcons = {
  application: 'ai', principal: 'user', model: 'ai', provider: 'integrations', tool: 'automation',
  component: 'assets', skill: 'templates', data_asset: 'assets', document: 'templates', knowledge_base: 'assets', task: 'activities', finding: 'warning',
}
const index = computed(() => graph.value ? riskIndex(graph.value, basis.value) : new Map<string, RiskLink[]>())
const candidates = computed(() => graph.value?.nodes.filter(n => matchRiskNode(n, kind.value, keyword.value)) ?? [])
const focus = computed(() => chosen.value ? candidates.value.find(n => n.id === chosen.value) : startNode(candidates.value, index.value))
const links = computed(() => index.value.get(currentRef.value) ?? [])
const impacts = computed(() => focus.value ? affectedApplications(index.value, focus.value.id) : [])
const layout = computed(() => focus.value ? riskLayout(focus.value, links.value, width.value) : null)
const currentRef = computed(() => focus.value?.id ?? '')
const relationPage = ref(1)
const impactPage = ref(1)
const pageSize = 8
const history = ref<string[]>([])
const iconId = (key: GraphBasis) => 'edge-' + marker + '-' + key
const sourceLabels = { published: '已发布目录', draft: '已保存草稿', none: '未配置目录' }
const point = (x: number, y: number) => ({ left: x + 'px', top: y + 'px', width: layout.value!.card + 'px' })
const shortId = (id: string) => id.length > 12 ? '…' + id.slice(-9) : id
function nodeState(n: RiskNode) {
  return [n.severity === 'high' ? '高风险' : n.severity === 'medium' ? '中风险' : nodeStatuses[n.status],
    n.sensitive ? '敏感' : '', n.highImpact ? '高影响' : ''].filter(Boolean).join(' · ')
}

function choose(id: string, remember = true) {
  if (remember && currentRef.value && currentRef.value !== id) history.value = [...history.value.slice(-19), currentRef.value]
  keyword.value = ''
  kind.value = ''
  chosen.value = id
}
function reset() {
  choose('', false)
  basis.value = ''
  history.value = []
}
function changeSelection(event: Event) {
  const id = (event.target as HTMLSelectElement).value
  if (currentRef.value && currentRef.value !== id) history.value = [...history.value.slice(-19), currentRef.value]
  chosen.value = id
}

async function load(period: BehaviorWindow) {
  if (loading.value) return
  if (period !== hours.value) {
    graph.value = undefined
    hours.value = period
    reset()
  }
  error.value = ''
  loading.value = true
  try {
    const reply = await request<RiskGraph>(base + '?hours=' + period, { signal: controller.signal })
    if (controller.signal.aborted) return
    if (!validRiskGraph(reply, period)) throw new InputError('图谱时间范围或关联引用不完整，请重新读取。')
    graph.value = reply
  } catch (cause) {
    if (controller.signal.aborted) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    error.value = describeError(cause)
  } finally {
    loading.value = false
  }
}

const observer = new ResizeObserver(([entry]) => { width.value = Math.floor(entry.contentRect.width) })
watch(canvas, element => {
  observer.disconnect()
  if (element) {
    width.value = element.clientWidth
    observer.observe(element)
  }
})
watch([currentRef, basis, graph], () => { relationPage.value = impactPage.value = 1 })
watch(() => props.initialNode, id => { reset(); chosen.value = id ?? '' })
onMounted(() => load(hours.value))
onUnmounted(() => { observer.disconnect(); controller.abort() })
</script>

<template>
  <div class="section-stack ai-assurance ai-risk-graph" :aria-busy="loading">
    <header class="page-header">
      <div>
        <h1>AI 风险图谱</h1>
        <p>从应用、主体或任务追踪关联资料、模型与工具。目录声明和任务绑定不代表已实际访问。</p>
      </div>
      <div class="page-actions">
        <div role="group" class="assurance-selector" aria-label="运行证据范围">
          <button type="button" :disabled="loading" :aria-pressed="hours === 24" @click="load(24)">近 24 小时</button>
          <button type="button" :disabled="loading" :aria-pressed="hours === 168" @click="load(168)">近 7 天</button>
        </div>
        <button type="button" class="button button-secondary" :disabled="loading" @click="load(hours)"><Icon name="automation" />刷新图谱</button>
      </div>
    </header>
    <p v-if="error" class="message message-error" role="alert">{{ error }}<span v-if="graph"> 下方为上次读取的图谱。</span></p>
    <p v-if="loading && !graph" role="status" class="message">正在关联目录、任务和网关回执…</p>
    <template v-if="graph">
      <p v-if="graph.truncated" class="message message-warning" role="status">本次扫描或返回数量已达上限，以下仅展示已返回的关系，其他关联仍需核对。</p>
      <section class="panel" aria-labelledby="risk-graph-title">
        <div class="panel-heading">
          <div>
            <h2 id="risk-graph-title">{{ sourceLabels[graph.catalogSource] }}{{ graph.revision ? ' #' + graph.revision : '' }}</h2>
            <p>截至 {{ formatDate(graph.generatedAt, true) }}，共 {{ graph.nodes.length }} 个节点、{{ graph.edges.length }} 条关系。已核对 {{ graph.verifiedSteps }} / {{ graph.scannedSteps }} 个网关步骤。</p>
          </div>
          <a class="table-link" :href="home + '/ai-security/agent-behavior'">查看 Agent 行为分析</a>
        </div>
        <p v-if="graph.components" class="assurance-body field-hint">已声明 {{ graph.components.targets }} 个制品，核对 {{ graph.components.sampled }} 份有效期内清单。高危组件 {{ graph.components.highRisk }} 个，摘要不符 {{ graph.components.mismatched }} 份，风险评估不完整 {{ graph.components.unassessed }} 份。另有 {{ graph.components.missing }} 份缺失、{{ graph.components.expired }} 份到期、{{ graph.components.historical }} 份属于其他目录、{{ graph.components.untrusted }} 个制品待核实签名或登记。</p>
        <div v-if="!graph.nodes.length" class="empty-state">
          暂无可关联的节点。请先核对 <a class="table-link" :href="home + '/ai-security/inventory'">AI 资产目录</a> 和网关任务。
        </div>
        <template v-else>
          <div class="rg-filters">
            <label class="field">节点类型
              <select v-model="kind" @change="chosen = ''">
                <option value="">全部类型</option>
                <option v-for="(label, key) in nodeKinds" :key="key" :value="key">{{ label }}</option>
              </select>
            </label>
            <label class="field">搜索节点<input v-model.trim="keyword" type="search" maxlength="200" placeholder="引用、风险规则或状态" @input="chosen = ''" /></label>
            <label class="field">中心节点（{{ candidates.length }}）
              <select :value="currentRef" :disabled="!candidates.length" @change="changeSelection">
                <option v-if="!currentRef" value="">未找到对应节点</option>
                <option v-for="n in candidates" :key="n.id" :value="n.id">{{ nodeName(n) }} · {{ n.id }}</option>
              </select>
            </label>
            <label class="field">关系依据
              <select v-model="basis">
                <option value="">全部依据</option>
                <option v-for="(label, key) in basisLabels" :key="key" :value="key">{{ label }}</option>
              </select>
            </label>
            <button class="button button-secondary" type="button" @click="reset">重置</button>
          </div>
          <div v-if="!focus || !layout" role="status" class="empty-state">
            {{ chosen ? '当前图谱未返回该节点，可能已超出证据窗口或目录版本发生变化。' : '没有符合筛选条件的节点。' }}
            <button class="table-link" type="button" @click="reset">查看全部节点</button>
          </div>
          <template v-else>
            <div class="rg-bar">
              <div class="rg-legend">
                <span v-for="(label, key) in basisLabels" :key="key" :data-basis="key">{{ label }}</span>
              </div>
              <button type="button" class="table-link" :disabled="!history.length" @click="choose(history.pop()!, false)">返回上一节点</button>
            </div>
            <div ref="canvas" class="rg-canvas" :style="{ height: layout.height + 'px' }" role="group" aria-label="当前节点及相邻关系，点击节点继续追踪">
              <svg :width="width" :height="layout.height" aria-hidden="true">
                <defs>
                  <marker v-for="(_, key) in basisLabels" :id="iconId(key)" :key="key" markerWidth="8" markerHeight="8" refX="7" refY="4" markerUnits="userSpaceOnUse" orient="auto">
                    <path :data-basis="key" d="M0 0 L8 4 L0 8 Z" fill="var(--edge)" />
                  </marker>
                </defs>
                <path v-for="item in layout.others" :key="item.neighbor.id" :d="item.path" :data-basis="item.edge.basis" fill="none"
                      :stroke-dasharray="item.edge.basis === 'catalog' ? '5 4' : item.edge.basis === 'task' ? '2 3' : undefined"
                      stroke="var(--edge)" stroke-width="2" :marker-end="'url(#' + iconId(item.edge.basis) + ')'" />
              </svg>
              <div class="rg-node is-focus" :style="point(layout.centerX, layout.centerY)" :title="focus.id">
                <strong><Icon :name="nodeIcons[focus.kind]" />{{ nodeName(focus) }}</strong>
                <span class="mono">{{ shortId(focus.id) }}</span>
                <span>{{ nodeState(focus) }}</span>
              </div>
              <button v-for="item in layout.others" :key="item.neighbor.id" type="button" class="rg-node"
                      :style="point(item.x, item.y)" :data-basis="item.edge.basis" :title="item.neighbor.id"
                      :aria-label="nodeName(item.neighbor) + ' ' + item.neighbor.id + '，' + relationLabels[item.edge.relation] + '，切换为中心节点'"
                      @click="choose(item.neighbor.id)">
                <strong><Icon :name="nodeIcons[item.neighbor.kind]" />{{ nodeName(item.neighbor) }}</strong>
                <span class="mono">{{ shortId(item.neighbor.id) }}</span>
                <span>{{ relationLabels[item.edge.relation] }}</span>
              </button>
            </div>
            <div class="assurance-body rg-selected">
              <strong>{{ nodeKinds[focus.kind] }} · {{ nodeState(focus) }}</strong>
              <code>{{ focus.id }}</code>
              <time v-if="focus.occurredAt" :datetime="focus.occurredAt">{{ formatDate(focus.occurredAt, true) }}</time>
              <a v-if="focus.kind === 'task'" class="table-link" :href="home + '/ai-gateway?tab=tasks&task=' + encodeURIComponent(focus.id)">核对任务步骤</a>
              <span v-if="!links.length" role="status">当前范围没有直接关联。</span>
              <span v-else class="field-hint">图中列出 {{ layout.others.length }} / {{ layout.total }} 个相邻节点。选择节点继续追踪，全部连线依据见下方明细。</span>
            </div>
          </template>
        </template>
      </section>

      <DataScopePaths v-if="graph.dataScopes?.length" :scopes="graph.dataScopes" :focus="focus?.id" @choose="choose($event)" />
      <div v-if="focus" class="rg-records">
        <section class="panel" aria-labelledby="risk-graph-links">
          <div class="panel-heading"><h2 id="risk-graph-links">直接关联（{{ links.length }}）</h2></div>
          <p v-if="!links.length" class="empty-state">未找到符合条件的关系。</p>
          <div v-for="link in links.slice((relationPage - 1) * pageSize, relationPage * pageSize)" :key="[link.edge.from, link.edge.to, link.edge.relation, link.edge.receiptId].join(':')" class="rg-row">
            <button type="button" class="table-link" @click="choose(link.neighbor.id)">{{ nodeName(link.neighbor) }} · {{ link.neighbor.id }}</button>
            <p>{{ relationLabels[link.edge.relation] }} · {{ basisLabels[link.edge.basis] }} · {{ nodeState(link.neighbor) }}
              <span v-if="link.edge.receiptId"> · 网关回执 #{{ link.edge.receiptId }}</span>
              <span v-if="link.edge.outcome"> · {{ behaviorOutcomes[link.edge.outcome] }}</span>
            </p>
          </div>
          <div v-if="links.length > pageSize" class="rg-bar">
            <button type="button" class="table-link" :disabled="relationPage === 1" @click="relationPage--">上一页</button>
            {{ relationPage }} / {{ Math.ceil(links.length / pageSize) }}
            <button type="button" class="table-link" :disabled="relationPage * pageSize >= links.length" @click="relationPage++">下一页</button>
          </div>
        </section>
        <section class="panel" aria-labelledby="risk-graph-impact">
          <div class="panel-heading"><div><h2 id="risk-graph-impact">关联应用（{{ impacts.length }}）</h2><p>按所选依据双向查找两步以内的应用。关联仅用于评估影响范围，实际影响需另行核实。</p></div></div>
          <p v-if="!impacts.length" class="empty-state">当前范围没有关联的其他应用。</p>
          <div v-for="item in impacts.slice((impactPage - 1) * pageSize, impactPage * pageSize)" :key="item.application.id" class="rg-row">
            <button type="button" class="table-link" @click="choose(item.application.id)">{{ item.application.id }}</button>
            <p>{{ nodeState(item.application) }} · {{ item.via ? '经' + nodeKinds[item.via.kind] + ' ' + item.via.id : '直接关联' }}</p>
            <p>{{ item.basis.map(b => basisLabels[b]).join(' / ') }}</p>
          </div>
          <div v-if="impacts.length > pageSize" class="rg-bar">
            <button type="button" class="table-link" :disabled="impactPage === 1" @click="impactPage--">上一页</button>
            {{ impactPage }} / {{ Math.ceil(impacts.length / pageSize) }}
            <button type="button" class="table-link" :disabled="impactPage * pageSize >= impacts.length" @click="impactPage++">下一页</button>
          </div>
        </section>
      </div>
    </template>
  </div>
</template>
