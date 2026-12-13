<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { ApiError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import Icon from './Icon.vue'
import { useScenarioContext, withAIWorkflow } from './scenario-context'
import { operationsSeverityLabels } from './security-operations'
import { useAnimatedNumber } from './useVisualEffects'

interface Exposure {
  advisory: string
  source: string
  severity: string
  exposure: string
  binding: string
  sbomStale: boolean
  upatchId?: string
  appliedOperation?: string
  nextOperation?: string
  appliedSequence?: number
  nextSequence?: number
  shieldLink?: string
  nextShields?: boolean
}

interface NodeSnapshot {
  sourceId: number
  source: string
  assetId?: number
  observedAt: string
  receivedAt: string
  sourceRevokedAt?: string
  fresh: boolean
  fleet: {
    status: 'healthy' | 'unhealthy' | 'stale'
    trust: 'untrusted' | 'enrolled'
    lastSeen: string
    failedCheck: number
    loaded: number
    setSha256?: string
    generation?: number
    lastSeq?: number
    headSeq?: number
  }
  exposures: Exposure[]
  exposuresTruncated?: boolean
}

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const { href } = useScenarioContext(props.workspace.slug)
const sourcesHref = computed(() => href(withAIWorkflow('operations?tab=sources', 'security')))
const controller = new AbortController()
const data = shallowRef<{ items: NodeSnapshot[]; hasMore: boolean }>()
const loading = ref(true)
const error = ref('')
const selectedSource = ref<number>()
const selected = computed(() => data.value?.items.find(item => item.sourceId === selectedSource.value) ?? data.value?.items[0])
const findings = computed(() => selected.value?.exposures?.filter(item => item.advisory) ?? [])
const inventory = computed(() => selected.value?.exposures?.[0])
const clock = ref(Date.now())
const freshnessWindow = 10 * 60 * 1000
let clockTimer: number | undefined

const checkLabels: Record<number, string> = {
  2: '证明时效', 3: '节点与构建状态', 4: '发布链一致性', 5: '发布进度', 6: '加载集合一致性', 7: '集群证据一致性',
}
const exposureLabels: Record<string, string> = {
  shielded: '上游报告已防护', shield_pending: '防护待发布完成', shield_module_absent: '目标模块未加载',
  shield_excludes_node: '选择条件未覆盖', shield_withdrawn: '防护已撤回', exposed_no_shield: '暂无关联防护',
  unknown: '覆盖待核实',
}
const bindingLabels: Record<string, string> = {
  verified: '镜像根已匹配', declared: '按镜像声明匹配', root_mismatch: '镜像根不一致',
  no_sbom: '缺少可用 SBOM', no_image: '来源未报告镜像',
}
const operationLabels: Record<string, string> = { add: '应用', delete: '撤回' }
const linkLabels: Record<string, string> = { fixes: '已签名发布关联', manual: '上游人工关联', none: '无已知关联' }

function isFresh(node: NodeSnapshot) {
  return node.fresh && !node.sourceRevokedAt && !error.value &&
    [node.observedAt, node.fleet.lastSeen].every(value => clock.value - Date.parse(value) <= freshnessWindow)
}

function status(node: NodeSnapshot) {
  if (node.sourceRevokedAt) return { label: '来源已撤销', tone: 'status-needs_work' }
  if (error.value) return { label: '保留上次读取', tone: 'status-needs_work' }
  if (!isFresh(node)) return { label: '证据待更新', tone: 'status-needs_work' }
  if (node.fleet.status === 'healthy') return { label: '上游判定健康', tone: 'status-verified' }
  return { label: '上游检查异常', tone: 'status-critical' }
}

function coverageTone(item: Exposure, node: NodeSnapshot) {
  if (!isFresh(node)) return ''
  if (item.exposure === 'shielded') {
    return node.fleet.status === 'healthy' && node.fleet.trust === 'enrolled' && !item.sbomStale ? 'status-verified' : 'status-draft'
  }
  return item.exposure === 'exposed_no_shield' || item.exposure === 'shield_withdrawn' ? 'status-critical' : 'status-needs_work'
}

function operationLabel(operation?: string, sequence?: number) {
  return operation && operationLabels[operation] ? `${operationLabels[operation]} #${sequence ?? '—'}` : '—'
}

const eventsHref = computed(() => selected.value
  ? href(withAIWorkflow(`operations?tab=events&sourceId=${selected.value.sourceId}`, 'security'))
  : href(withAIWorkflow('operations?tab=events', 'security')))

const totalNodes = computed(() => data.value?.items.length ?? 0)
const healthyNodes = computed(() => (data.value?.items ?? []).filter(node => isFresh(node) && node.fleet.status === 'healthy').length)
const attentionNodes = computed(() => Math.max(0, totalNodes.value - healthyNodes.value))
const freshLoadedShields = computed(() => (data.value?.items ?? []).reduce((sum, node) => sum + (isFresh(node) ? node.fleet.loaded : 0), 0))
const animatedTotalNodes = useAnimatedNumber(totalNodes)
const animatedHealthyNodes = useAnimatedNumber(healthyNodes)
const animatedAttentionNodes = useAnimatedNumber(attentionNodes)
const animatedLoadedShields = useAnimatedNumber(freshLoadedShields)

async function load() {
  loading.value = true
  try {
    const result = await request<{ items: NodeSnapshot[]; hasMore: boolean }>(
      workspacePath(props.workspace.slug) + '/operations/host-protection/nodes', { signal: controller.signal },
    )
    if (controller.signal.aborted) return
    data.value = result
    error.value = ''
    clock.value = Date.now()
  } catch (cause) {
    if (controller.signal.aborted) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    else error.value = describeError(cause)
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}

onMounted(() => {
  void load()
  clockTimer = window.setInterval(() => { clock.value = Date.now() }, 30_000)
})
onBeforeUnmount(() => {
  controller.abort()
  window.clearInterval(clockTimer)
})
</script>

<template>
  <div class="section-stack host-protection">
    <header class="page-header host-protection-hero">
      <div>
        <h1>Linux 主机防护</h1>
        <p>核对 Linux 节点状态、TPM 证明时效和临时防护覆盖。</p>
      </div>
      <div class="page-actions">
        <a class="button button-secondary" :href="sourcesHref">集成来源</a>
        <button class="button button-secondary" type="button" :disabled="loading" @click="load">
          <Icon name="automation" />{{ loading ? '正在读取…' : '刷新节点' }}
        </button>
      </div>
    </header>

    <section v-if="data" class="host-kpi-strip" aria-label="Linux 节点防护态势">
      <div class="host-kpi-card glass-spotlight" data-tone="blue">
        <span class="host-kpi-label"><i aria-hidden="true"></i>纳管节点快照</span>
        <strong>{{ animatedTotalNodes.toLocaleString('zh-CN') }}</strong>
        <small>{{ data.hasMore ? '当前展示最近 100 个来源' : '当前授权工作区已上报节点' }}</small>
      </div>
      <div class="host-kpi-card glass-spotlight" data-tone="good">
        <span class="host-kpi-label"><i aria-hidden="true"></i>上游判定健康</span>
        <strong>{{ animatedHealthyNodes.toLocaleString('zh-CN') }}</strong>
        <small>10 分钟新鲜窗口内健康节点</small>
      </div>
      <div class="host-kpi-card glass-spotlight" :data-tone="attentionNodes > 0 ? 'warn' : 'slate'">
        <span class="host-kpi-label"><i aria-hidden="true"></i>待更新 / 异常</span>
        <strong>{{ animatedAttentionNodes.toLocaleString('zh-CN') }}</strong>
        <small>证据超时、已撤销或检查异常</small>
      </div>
      <div class="host-kpi-card glass-spotlight" data-tone="teal">
        <span class="host-kpi-label"><i aria-hidden="true"></i>新鲜节点防护数</span>
        <strong>{{ animatedLoadedShields.toLocaleString('zh-CN') }}</strong>
        <small>新鲜快照累计已报送临时防护</small>
      </div>
    </section>

    <details class="panel host-protection-tools">
      <summary>接入工具与校验清单</summary>
      <div class="host-protection-tools-body">
        <p>连接器和运行脚本随接入包提供。获准的 Linux 节点负责执行临时防护。</p>
        <div class="host-protection-tools-links">
          <a class="host-dl-card glass-spotlight" href="/downloads/scarlet-host-protection-linux-amd64.tar.gz" download>
            <span class="host-dl-tag">x86-64</span>
            <strong>Linux AMD64 接入包</strong>
            <small><Icon name="download" />tar.gz 安装归档</small>
          </a>
          <a class="host-dl-card glass-spotlight" href="/downloads/scarlet-host-protection-linux-arm64.tar.gz" download>
            <span class="host-dl-tag">ARM64</span>
            <strong>Linux ARM64 接入包</strong>
            <small><Icon name="download" />tar.gz 安装归档</small>
          </a>
          <a class="host-dl-card glass-spotlight" href="/downloads/scarlet-host-protection-sha256.txt" download>
            <span class="host-dl-tag">SHA-256</span>
            <strong>完整性校验清单</strong>
            <small><Icon name="download" />离线核验摘要</small>
          </a>
          <a class="host-dl-card glass-spotlight" href="/downloads/host-protection.md" download>
            <span class="host-dl-tag">DOCS</span>
            <strong>主机防护接入说明</strong>
            <small><Icon name="download" />部署与 TPM 校验指南</small>
          </a>
        </div>
      </div>
    </details>

    <p v-if="loading && !data" class="message" role="status">正在读取节点快照…</p>
    <p v-if="error" class="message message-error" role="alert">{{ error }}<span v-if="data"> 下方保留上次成功读取的快照。</span></p>

    <section v-if="data" class="panel" :aria-busy="loading" aria-labelledby="host-protection-nodes">
      <div class="panel-heading">
        <div>
          <h2 id="host-protection-nodes">节点快照</h2>
          <p>客户侧防护系统提供健康判定与密钥登记状态，赤翎接收快照并检查时效。</p>
        </div>
      </div>
      <div v-if="data.items.length" class="table-scroll" tabindex="0" role="region" aria-label="主机节点明细表">
        <table class="data-table host-protection-table host-nodes-table">
          <thead>
            <tr><th scope="col">节点来源</th><th scope="col">节点状态</th><th scope="col">上游密钥登记</th><th scope="col" class="table-number">已报送防护数</th><th scope="col" class="table-date">上游最近收到证明</th></tr>
          </thead>
          <tbody>
            <tr v-for="node in data.items" :key="node.sourceId" :aria-selected="selected?.sourceId === node.sourceId" :class="{ 'host-protection-selected': selected?.sourceId === node.sourceId }">
              <th scope="row">
                <button class="host-protection-node" type="button" :aria-pressed="selected?.sourceId === node.sourceId" aria-controls="host-protection-detail" @click="selectedSource = node.sourceId">{{ node.source }}</button>
                <span class="table-secondary">
                  来源 #{{ node.sourceId }}
                  <template v-if="node.assetId"> · <a class="table-link" :href="href(withAIWorkflow('classification/' + node.assetId, 'security'), { assetId: String(node.assetId), activityId: '' })">资产 #{{ node.assetId }}</a></template>
                </span>
              </th>
              <td><span class="badge" :class="status(node).tone">{{ status(node).label }}</span></td>
              <td><span class="badge" :class="node.fleet.trust === 'enrolled' ? 'status-draft' : 'status-needs_work'">{{ node.fleet.trust === 'enrolled' ? '上游已登记' : '上游未登记' }}</span></td>
              <td class="table-number">{{ node.fleet.loaded.toLocaleString('zh-CN') }}<span v-if="!isFresh(node)" class="table-secondary">历史记录</span></td>
              <td class="table-date"><time :datetime="node.fleet.lastSeen">{{ formatDate(node.fleet.lastSeen, true) }}</time></td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-else class="empty-state">当前工作区尚未收到 Linux 节点快照。请核对集成来源与客户侧采集。</p>
      <p v-if="data.hasMore" class="host-protection-note table-secondary">当前展示最近 100 个来源的快照，仍有其他来源。</p>
    </section>

    <template v-if="selected">
      <section id="host-protection-detail" class="panel" aria-labelledby="host-protection-evidence">
        <div class="panel-heading">
          <div>
            <h2 id="host-protection-evidence">上游证明快照 · {{ selected.source }}</h2>
            <p v-if="selected.sourceRevokedAt">来源于 {{ formatDate(selected.sourceRevokedAt, true) }} 撤销，以下为历史记录。</p>
            <p v-else-if="!isFresh(selected)">当前缺少新鲜证据，以下为最近一次收到的快照。</p>
          </div>
          <a :href="eventsHref" class="button button-secondary">查看此来源的安全事件</a>
        </div>
        <dl class="host-protection-facts">
          <div><dt>上游快照时间</dt><dd><time :datetime="selected.observedAt">{{ formatDate(selected.observedAt, true) }}</time></dd></div>
          <div><dt>赤翎接收时间</dt><dd><time :datetime="selected.receivedAt">{{ formatDate(selected.receivedAt, true) }}</time></dd></div>
          <div v-if="selected.fleet.failedCheck"><dt>上游未通过项</dt><dd>{{ checkLabels[selected.fleet.failedCheck] || '待核对' }}</dd></div>
          <div v-if="selected.fleet.generation != null"><dt>发布代次</dt><dd>{{ selected.fleet.generation }}</dd></div>
          <div v-if="selected.fleet.lastSeq != null || selected.fleet.headSeq != null"><dt>已应用 / 发布序号</dt><dd>{{ selected.fleet.lastSeq ?? '—' }} / {{ selected.fleet.headSeq ?? '—' }}</dd></div>
          <div v-if="selected.fleet.setSha256" class="host-protection-digest"><dt>加载集合摘要（SHA-256）</dt><dd><code>{{ selected.fleet.setSha256 }}</code></dd></div>
        </dl>
      </section>

      <section class="panel" aria-labelledby="host-protection-exposure">
        <div class="panel-heading">
          <div>
            <h2 id="host-protection-exposure">漏洞暴露与临时防护</h2>
            <p v-if="inventory">软件清单（SBOM） · {{ bindingLabels[inventory.binding] || '清单绑定待核实' }}<template v-if="inventory.sbomStale"> · 扫描已过期</template></p>
            <p v-else>尚未收到软件清单和暴露明细。</p>
          </div>
        </div>
        <p v-if="findings.length && !isFresh(selected)" class="host-protection-note table-secondary">下方防护状态来自历史快照，当前覆盖待核实。</p>
        <div v-if="findings.length" class="table-scroll" tabindex="0" role="region" aria-label="主机暴露情况明细表">
          <table class="data-table host-protection-table host-exposure-table">
            <thead><tr><th scope="col">漏洞公告</th><th scope="col">临时防护状态</th><th scope="col">防护包与关联</th><th scope="col">节点已执行 / 发布记录</th></tr></thead>
            <tbody>
              <tr v-for="(item, index) in findings" :key="`${item.advisory}/${item.source}/${index}`">
                <th scope="row">
                  <code>{{ item.advisory }}</code>
                  <span class="table-secondary">{{ operationsSeverityLabels[item.severity.toLowerCase()] || '等级待核实' }} · {{ item.source === 'kernel' ? '内核公告' : 'SBOM 扫描' }}</span>
                </th>
                <td><span class="badge" :class="coverageTone(item, selected)">{{ exposureLabels[item.exposure] || '覆盖待核实' }}</span></td>
                <td>
                  <code v-if="item.upatchId">{{ item.upatchId }}</code><span v-else>—</span>
                  <span v-if="item.shieldLink" class="table-secondary">{{ linkLabels[item.shieldLink] || '关联依据待核实' }}</span>
                </td>
                <td>
                  {{ operationLabel(item.appliedOperation, item.appliedSequence) }} / {{ operationLabel(item.nextOperation, item.nextSequence) }}
                  <span v-if="item.nextOperation === 'delete' && (item.nextSequence ?? 0) > (item.appliedSequence ?? 0)" class="table-secondary">撤回已发布，等待节点执行</span>
                  <span v-else-if="item.nextOperation === 'add' && item.nextShields === false && item.exposure === 'shielded' && (item.nextSequence ?? 0) > (item.appliedSequence ?? 0)" class="table-secondary">下一发布未关联此公告，请核对持续覆盖</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-else-if="inventory?.exposure === 'none' && !inventory.sbomStale && isFresh(selected)" class="empty-state">上游在此次已检查范围内未报告受影响项。</p>
        <p v-else class="empty-state">{{ inventory ? '当前漏洞暴露范围待核实。' : '当前快照未包含漏洞暴露结果。' }}</p>
        <p v-if="selected.exposuresTruncated" class="host-protection-note table-secondary">来源仅发送部分漏洞明细。请在客户侧防护系统核对完整结果。</p>
      </section>
    </template>
  </div>
</template>

<style scoped>
.host-protection > .page-header { margin-block-end: 0; }
.host-kpi-strip {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 14px;
}
.host-kpi-card {
  --kpi-accent: var(--accent);
  position: relative;
  overflow: hidden;
  display: grid;
  align-content: start;
  gap: 6px;
  padding: 16px 18px;
  border: 1px solid var(--card-border);
  border-radius: var(--radius);
  background:
    linear-gradient(90deg, color-mix(in srgb, var(--kpi-accent) 78%, transparent), transparent 76%) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    radial-gradient(ellipse 85% 75% at 0% 0%, color-mix(in srgb, var(--kpi-accent) 14%, transparent), transparent 68%),
    var(--surface-solid);
  box-shadow: var(--card-specular), var(--card-shadow);
  transition: transform 180ms var(--ease-apple), border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}
.host-kpi-card:hover {
  transform: translateY(-2px);
  border-color: color-mix(in srgb, var(--kpi-accent) 44%, var(--card-border));
  box-shadow: var(--card-specular), var(--card-shadow-hover);
}
.host-kpi-card[data-tone="good"] { --kpi-accent: var(--state-good); }
.host-kpi-card[data-tone="warn"] { --kpi-accent: var(--state-warn); }
.host-kpi-card[data-tone="teal"] { --kpi-accent: var(--teal); }
.host-kpi-card[data-tone="slate"] { --kpi-accent: var(--secondary); }
.host-kpi-label {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 12.5px;
  font-weight: 580;
  color: var(--secondary);
}
.host-kpi-label i {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--kpi-accent);
  box-shadow: 0 0 9px color-mix(in srgb, var(--kpi-accent) 68%, transparent);
}
.host-kpi-card strong {
  font-size: clamp(24px, 2vw, 30px);
  font-weight: 700;
  letter-spacing: -0.028em;
  font-variant-numeric: tabular-nums;
  line-height: 1.18;
}
.host-kpi-card small {
  color: var(--secondary);
  font-size: 12px;
}
.host-protection-tools summary {
  min-height: 46px;
  padding: var(--card-block) var(--card-inline);
  cursor: pointer;
  font-weight: 650;
  transition: color 150ms var(--ease-apple);
}
.host-protection-tools summary:hover { color: var(--accent); }
.host-protection-tools[open] > summary { border-bottom: 1px solid var(--line); margin-bottom: 12px; }
.host-protection-tools-body { padding: 0 var(--card-inline) var(--card-block); }
.host-protection-tools-body p { margin: 0 0 14px; color: var(--secondary); font-size: 13px; }
.host-protection-tools-links {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
}
.host-dl-card {
  position: relative;
  overflow: hidden;
  display: grid;
  gap: 6px;
  padding: 14px 15px;
  border: 1px solid var(--card-border);
  border-radius: 13px;
  background: color-mix(in srgb, var(--surface-subtle) 58%, var(--surface-solid));
  box-shadow: var(--card-specular);
  color: var(--ink);
  text-decoration: none;
  transition: transform 180ms var(--ease-apple), border-color 180ms var(--ease-apple), background-color 180ms var(--ease-apple);
}
.host-dl-card:hover {
  transform: translateY(-2px);
  border-color: var(--spot-border);
  background: color-mix(in srgb, var(--accent-soft) 56%, var(--surface-solid));
}
.host-dl-tag {
  width: fit-content;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--accent-soft);
  border: 1px solid color-mix(in srgb, var(--accent) 28%, transparent);
  color: var(--accent);
  font-family: var(--font-apple-mono);
  font-size: 12px;
  font-weight: 700;
  letter-spacing: 0.04em;
}
.host-dl-card strong {
  font-size: 13.5px;
  font-weight: 640;
  line-height: 1.4;
}
.host-dl-card small {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: var(--secondary);
  font-size: 12px;
}
.host-dl-card small :deep(.icon) {
  width: 14px;
  height: 14px;
  color: var(--accent);
}
.host-protection-table { min-width: 860px; table-layout: fixed; }
.host-protection-table :is(th, td) { overflow-wrap: anywhere; vertical-align: top; }
.host-nodes-table th:first-child { width: 26%; }
.host-nodes-table th:nth-child(2) { width: 17%; }
.host-nodes-table th:nth-child(3) { width: 17%; }
.host-nodes-table th:nth-child(4) { width: 18%; }
.host-nodes-table th:last-child { width: 22%; }
.host-exposure-table th:first-child { width: 24%; }
.host-exposure-table th:nth-child(2) { width: 18%; }
.host-exposure-table th:nth-child(3) { width: 24%; }
.host-exposure-table th:last-child { width: 34%; }
.host-protection-selected { background: var(--accent-soft); }
.host-protection-selected > th { box-shadow: inset 3px 0 var(--accent); }
.host-protection-node {
  display: inline-block;
  max-width: 100%;
  min-height: 36px;
  padding: 4px 0;
  border: 0;
  background: transparent;
  color: var(--accent);
  font: inherit;
  font-weight: 650;
  text-align: start;
  overflow-wrap: anywhere;
  cursor: pointer;
}
.host-protection-node:is(:hover, [aria-pressed='true']) { text-decoration: underline; text-underline-offset: .22em; }
.host-protection-facts {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 13rem), 1fr));
  gap: 12px;
  margin: 0;
  padding: 16px var(--card-inline) var(--card-block);
}
.host-protection-facts > div {
  padding: 13px 15px;
  border: 1px solid var(--card-border);
  border-radius: 13px;
  background: color-mix(in srgb, var(--surface-subtle) 58%, var(--surface-solid));
  box-shadow: var(--card-specular);
}
.host-protection-facts dt { color: var(--secondary); font-size: 12px; font-weight: 560; }
.host-protection-facts dd { margin: 5px 0 0; font-weight: 620; overflow-wrap: anywhere; font-variant-numeric: tabular-nums; }
.host-protection-digest { grid-column: 1 / -1; }
.host-protection-note { margin: 0; padding: var(--card-block) var(--card-inline); }
@media (max-width: 1080px) {
  .host-kpi-strip, .host-protection-tools-links { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 560px) {
  .host-kpi-strip, .host-protection-tools-links { grid-template-columns: minmax(0, 1fr); }
}
</style>
