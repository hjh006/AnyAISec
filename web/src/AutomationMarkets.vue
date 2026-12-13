<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import { formatDate, roleLabels, type Workspace } from './api'
import { controlNames, controlPath, type Monitor } from './automation-center'
import {
  marketName,
  marketSummaryCounts,
  publicationReviewLabels,
  publicReference,
  resultKinds,
  selectedMarkets,
  sourceKindLabels,
  sourceLevelLabels,
  topics,
  trackerStatusLabels,
  type Market,
  type MarketCatalog,
  type MarketReviewEntry,
  type Readiness,
} from './market-review'
import { useWorkspaceTask } from './useWorkspaceTask'
import { useAnimatedNumber } from './useVisualEffects'
import RadialGauge from './RadialGauge.vue'
import Icon from './Icon.vue'

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const { read, send, run, busy, error, notice } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const monitor = shallowRef<Monitor>()
const catalog = shallowRef<MarketCatalog>()
const report = shallowRef<Readiness>()
const selected = ref<string[]>([])
const query = ref('')
const levelFilter = ref<'all' | 'law' | 'developments' | 'missing'>('all')
const role = ref('')
const confirming = ref(false)
const owner = computed(() => props.workspace.role === 'owner')
const codes = computed(() => selectedMarkets(selected.value, catalog.value?.markets || []))
const saved = computed(() => monitor.value?.serviceMarkets || [])
const changed = computed(() => codes.value.join(',') !== saved.value.join(','))
const catalogSummary = computed(() => marketSummaryCounts(catalog.value?.markets || []))
const options = computed(() => {
  const search = query.value.toLowerCase().trim()
  return (catalog.value?.markets || []).filter(m => {
    if (levelFilter.value === 'law' && m.sourceLevel !== 'scoped_instrument') return false
    if (levelFilter.value === 'developments' && !m.developments?.length) return false
    if (levelFilter.value === 'missing' && m.sourceLevel !== 'local_sources_required') return false
    return !search || [m.code, marketName(m.code), m.name, m.m49 || ''].join(' ').toLowerCase().includes(search)
  })
})
const groups = computed(() => report.value?.reviewTasks?.filter(item => !role.value || item.role === role.value) || [])
const references = computed(() => report.value?.catalog.markets || [])
const reviewsByCode = computed(() => new Map<string, MarketReviewEntry>((report.value?.reviews || []).map(item => [item.code, item])))
const sourceCode = ref('')
const source = computed(() => references.value.find(m => m.code === sourceCode.value) || references.value[0])
const sourceReview = computed(() => source.value ? reviewsByCode.value.get(source.value.code) : undefined)

const reportControls = computed(() => report.value?.controls || [])
const observedControls = computed(() => reportControls.value.filter(c => c.status === 'observed').length)
const gapControls = computed(() => reportControls.value.filter(c => c.status === 'gap').length)
const applicableControls = computed(() => observedControls.value + gapControls.value)
const intakeTotal = computed(() => (report.value?.intake?.groups || []).reduce((sum, g) => sum + g.received, 0))
const intakeMax = computed(() => Math.max(1, ...(report.value?.intake?.groups || []).map(g => g.received)))
const animObservedControls = useAnimatedNumber(observedControls)
const animExecutionApps = useAnimatedNumber(computed(() => report.value?.coverage?.executionApps ?? 0))
const animIntakeTotal = useAnimatedNumber(intakeTotal)

function marketList(regions: string[]) {
  return regions.length ? regions.map(marketName).join('、') : '暂无'
}
function sourceLevelTone(level?: string) {
  if (level === 'scoped_instrument') return 'is-blue'
  if (level === 'local_reference') return 'is-good'
  if (level === 'regional_guidance') return 'is-violet'
  return 'is-warm'
}
function trackerTone(state?: string) {
  if (state === 'listed') return 'is-good'
  if (state === 'draft') return 'is-blue'
  if (state === 'not_listed') return 'is-warm'
  return ''
}
function sourceKindTone(kind?: string) {
  if (kind === 'law') return 'is-blue'
  if (kind === 'directive') return 'is-violet'
  if (kind === 'guidance') return 'is-good'
  return 'is-warm'
}
function shortDigest(value?: string) {
  if (!value) return '—'
  return value.length > 20 ? value.slice(0, 12) + '…' + value.slice(-8) : value
}
function marketBadgeLabel(m: Market) {
  return sourceLevelLabels[m.sourceLevel || ''] || (m.sources?.length ? '当地参考' : '缺当地资料')
}

const policyPath = '/ai-security/automation'
function readiness(scope: string) {
  return read<Readiness>('/ai-security/market-readiness?markets=' + encodeURIComponent(scope))
}
function resetReport(value: Readiness) {
  report.value = value
  sourceCode.value = value.catalog.markets[0]?.code || ''
  role.value = ''
}
function load() {
  return run(async () => {
    const [current, list, result] = await Promise.all([read<Monitor>(policyPath), read<MarketCatalog>('/ai-security/markets'), readiness('auto')])
    monitor.value = current
    catalog.value = list
    selected.value = [...(current.serviceMarkets || [])]
    confirming.value = false
    resetReport(result)
  })
}
function preview(scope: string) {
  if (!scope) return
  return run(async () => {
    confirming.value = false
    resetReport(await readiness(scope))
  })
}
function save() {
  const current = monitor.value
  if (!owner.value || !current || !changed.value || !confirming.value) return
  return run(async () => {
    monitor.value = await send<Monitor>(policyPath, { revision: current.revision, serviceMarkets: codes.value }, 'PUT')
    confirming.value = false
    report.value = undefined
    selected.value = [...saved.value]
    notice.value = '服务市场已保存。自动复核将合并实际模型处理地。'
    resetReport(await readiness('auto'))
  })
}
onMounted(load)
</script>
<template>
  <div class="ac-stack" :aria-busy="busy">
    <section class="ac-sheet">
      <header class="ac-bar">
        <div>
          <h2>全球 AI 商业交付预检
            <span v-if="report?.technicalStatus" class="ac-chip" :class="report.technicalStatus === 'observed' ? 'is-good' : 'is-warm'">
              {{ report.technicalStatus === 'observed' ? '技术控制已覆盖' : '存在技术缺口' }}
            </span>
            <span v-if="report?.publicationReviewSource" class="ac-chip" :class="report.publicationReviewSource === 'recorded' ? 'is-blue' : report.publicationReviewSource === 'legacy_verified' ? '' : 'is-warm'">
              {{ publicationReviewLabels[report.publicationReviewSource] || report.publicationReviewSource }}
            </span>
          </h2>
          <p>按服务市场与已识别的模型处理地核对技术控制、执行覆盖与法规线索；适用性与上线结论始终须人工复核。</p>
        </div>
        <div class="ac-actions">
          <time v-if="report?.asOf" class="ac-meta" :datetime="report.asOf">快照于 {{ formatDate(report.asOf) }}</time>
          <button type="button" class="button button-secondary" :disabled="busy" @click="load">重新读取</button>
        </div>
      </header>
      <div v-if="report" class="ac-monitor-hero">
        <div class="ac-market-kpi glass-spotlight" :data-tone="gapControls ? 'warn' : 'good'">
          <RadialGauge
            :value="observedControls"
            :total="Math.max(1, applicableControls)"
            :size="52"
            :stroke="4.8"
            :tone="gapControls ? 'blue' : 'good'"
          />
          <div>
            <span>技术控制覆盖</span>
            <strong>{{ animObservedControls.toLocaleString('zh-CN') }} <em>/ {{ applicableControls.toLocaleString('zh-CN') }}</em></strong>
            <small>{{ report.publishedRevision ? '目录 v' + report.publishedRevision : '目录待发布' }} · {{ report.gatewayRevision ? '网关 v' + report.gatewayRevision : '网关未绑定' }}</small>
          </div>
        </div>
        <div class="ac-market-kpi glass-spotlight" :data-tone="report.coverage.publishedApps && report.coverage.executionApps === report.coverage.publishedApps ? 'good' : 'blue'">
          <RadialGauge
            :value="report.coverage.executionApps"
            :total="Math.max(1, report.coverage.publishedApps)"
            :size="52"
            :stroke="4.8"
            tone="teal"
          />
          <div>
            <span>近 {{ report.coverage.windowDays }} 天执行回执覆盖</span>
            <strong>{{ animExecutionApps.toLocaleString('zh-CN') }} <em>/ {{ report.coverage.publishedApps.toLocaleString('zh-CN') }}</em></strong>
            <small>接收容量就绪 {{ report.coverage.intakeReadyApps }} · 近期上报 {{ report.coverage.reportingApps }}</small>
          </div>
        </div>
        <div class="ac-market-kpi glass-spotlight" :data-tone="report.intake.expiredPending ? 'warn' : 'violet'">
          <div>
            <span>近 {{ report.intake.windowDays }} 天统一结果</span>
            <strong>{{ animIntakeTotal.toLocaleString('zh-CN') }} <em>条</em></strong>
            <small>留存 {{ report.intake.retentionDays }} 天{{ report.intake.truncated ? ' · 统计达上限截断' : '' }}{{ report.intake.expiredPending ? ' · 有待清理超期记录' : '' }}</small>
          </div>
        </div>
        <div class="ac-market-kpi glass-spotlight" :data-tone="report.selection.unresolvedModelRegions ? 'warn' : 'good'">
          <div>
            <span>已覆盖市场 / 未知处理地</span>
            <strong>{{ references.length.toLocaleString('zh-CN') }} <em>市场</em></strong>
            <small :class="{ 'ac-warn': report.selection.unresolvedModelRegions }">
              {{ report.selection.unresolvedModelRegions ? report.selection.unresolvedModelRegions + ' 个模型地区待确认' : '已识别处理地：' + marketList(report.selection.processingMarkets) }}
            </small>
          </div>
        </div>
      </div>
      <div class="ac-facts" v-if="catalog && monitor">
        <div class="glass-spotlight"><span>已保存服务市场</span><strong>{{ saved.length }} 个 · {{ marketList(saved) }}</strong></div>
        <div class="glass-spotlight"><span>已识别模型处理地</span><strong>{{ marketList(report?.selection.processingMarkets || []) }}</strong></div>
        <div class="glass-spotlight"><span>全球资料库覆盖</span><strong>{{ catalogSummary.total }} 市场（{{ catalogSummary.scopedInstrument }} 含法规/指令）</strong></div>
        <div class="glass-spotlight"><span>资料版本 {{ catalog.version }}</span><strong :class="{ 'ac-warn': catalog.refreshRequired }">{{ catalog.refreshRequired ? '已达复核日，资料待更新' : '建议复核日 ' + catalog.reviewDue }}</strong></div>
      </div>
      <p v-if="report?.selection.guidance" class="ac-info-note" role="note">{{ report.selection.guidance }}</p>
      <p v-else-if="busy && !catalog" role="status" class="ac-empty">正在加载全球市场目录…</p>
    </section>

    <details v-if="report && (reportControls.length || report.intake.groups.length)" class="ac-sheet ac-details">
      <summary>技术控制清单（{{ observedControls }}/{{ applicableControls }}）与近 {{ report.intake.windowDays }} 天结果上报明细<span>展开核对当前已发布版本技术支撑与通道留存</span></summary>
      <div class="ac-market-tech-grid ac-inset">
        <section class="ac-subcard">
          <div class="ac-row">
            <h3>已发布版本技术控制</h3>
            <a class="ac-link" :href="home + 'automation-center?tab=monitor'">打开巡检详情 <Icon name="arrow" /></a>
          </div>
          <ul class="ac-control-pill-list">
            <li v-for="c in reportControls" :key="c.code" class="ac-control-pill" :data-status="c.status">
              <a :href="home + controlPath(c.code, owner)">
                <span class="ac-dot" aria-hidden="true"></span>
                <span>{{ controlNames[c.code] || c.code }}</span>
                <b>{{ c.required ? c.observed + '/' + c.required : '—' }}</b>
              </a>
            </li>
          </ul>
        </section>
        <section class="ac-subcard">
          <div class="ac-row">
            <h3>结果上报分布（保留 {{ report.intake.retentionDays }} 天）</h3>
            <a class="ac-link" :href="home + 'ai-gateway?tab=results'">查看统一结果 <Icon name="arrow" /></a>
          </div>
          <ul class="ac-intake-bars">
            <li v-for="g in report.intake.groups" :key="g.kind" class="ac-intake-row">
              <div class="ac-row">
                <span>{{ resultKinds[g.kind] || g.kind }}</span>
                <span class="ac-meta"><b>{{ g.received.toLocaleString('zh-CN') }}</b> 条<template v-if="g.incomplete"> · <em class="ac-warn">{{ g.incomplete }} 不完整</em></template></span>
              </div>
              <div class="ac-intake-track" aria-hidden="true">
                <i :style="{ width: (g.received ? Math.max(4, Math.round(g.received / intakeMax * 100)) : 0) + '%' }"></i>
              </div>
            </li>
          </ul>
        </section>
      </div>
    </details>

    <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
    <p v-if="notice" class="message message-success" role="status">{{ notice }}</p>

    <div class="ac-market-grid" v-if="catalog && monitor">
      <section class="ac-sheet ac-form ac-pad">
        <div class="ac-row">
          <h2>选择复核市场</h2>
          <span class="ac-chip">{{ catalog.markets.length }} 个国家 / 地区</span>
        </div>
        <fieldset :disabled="busy || confirming">
          <label class="field">搜索国家和地区<input type="search" placeholder="输入中文名、英文名、代码或 M49" v-model="query" autocomplete="off" /></label>
          <div class="ac-options ac-level-filters" role="group" aria-label="按资料层级筛选市场">
            <button type="button" :aria-pressed="levelFilter === 'all'" @click="levelFilter = 'all'">全部 {{ catalogSummary.total }}</button>
            <button type="button" :aria-pressed="levelFilter === 'law'" @click="levelFilter = 'law'">法规 {{ catalogSummary.scopedInstrument }}</button>
            <button type="button" :aria-pressed="levelFilter === 'developments'" @click="levelFilter = 'developments'">动向 {{ catalogSummary.withDevelopments }}</button>
            <button type="button" :aria-pressed="levelFilter === 'missing'" @click="levelFilter = 'missing'">缺资料 {{ catalogSummary.missingLocal }}</button>
          </div>
          <div class="ac-row"><span class="ac-meta">已选 {{ codes.length }} 个 · 当前列表 {{ options.length }} 个</span>
            <button v-if="selected.length" type="button" class="ac-link" @click="selected = []">清空选择</button>
          </div>
          <div v-if="selected.length" class="ac-picks">
            <button v-for="code in codes" :key="code" type="button" @click="selected = selected.filter(c => c !== code)" :aria-label="'移除' + marketName(code)">{{ marketName(code) }} ×</button>
          </div>
          <div class="ac-region-list" role="group" aria-label="国家和地区">
            <label v-for="m in options" :key="m.code" class="ac-check">
              <input type="checkbox" :value="m.code" v-model="selected" />
              <span class="ac-region-name">{{ marketName(m.code) }}</span>
              <span class="ac-region-tag" :class="sourceLevelTone(m.sourceLevel)">{{ m.code }}</span>
            </label>
            <p v-if="!options.length" class="ac-empty">没有匹配的市场。</p>
          </div>
          <div class="ac-actions">
            <button type="button" class="button button-primary" :disabled="!codes.length" @click="preview(codes.join(','))">预览所选</button>
            <button type="button" class="button button-secondary" @click="preview('all')">查看全部</button>
            <button type="button" class="ac-link" @click="preview('auto')">自动范围</button>
          </div>
          <p class="ac-note">选择和预览仅影响本页。{{ owner ? '保存后才会调整定期巡检使用的服务市场。' : '服务市场由工作区负责人设置。' }}</p>
          <button v-if="owner && !confirming" type="button" class="button button-secondary" :disabled="!changed" @click="confirming = true">{{ codes.length ? '设为服务市场' : '清除已保存的服务市场' }}</button>
        </fieldset>
        <div v-if="confirming" class="ac-review">
          <h3>确认调整服务市场</h3>
          <p>当前为{{ marketList(saved) }}。将{{ codes.length ? '替换为' + marketList(codes) : '清除服务市场配置' }}，巡检仍会核对模型处理地。</p>
          <div class="ac-actions"><button type="button" class="button button-primary" :disabled="busy" @click="save">确认保存</button><button type="button" class="ac-link" :disabled="busy" @click="confirming = false">取消</button></div>
        </div>
      </section>
      <section v-if="report" class="ac-sheet">
        <header class="ac-bar">
          <div><h2>人工复核任务清单 <span class="ac-chip is-blue">{{ ({ auto: '自动范围', explicit: '临时预览', all: '全部市场' })[report.selection.mode] }}</span></h2>
            <p role="status">{{ references.length }} 个市场 · {{ report.reviewTasks.length }} 组复核任务 · 须按实际业务角色逐项核定</p></div>
          <label class="field ac-compact">责任角色<select v-model="role"><option value="">全部角色</option><option v-for="key in ['owner','operator','reviewer']" :key="key" :value="key">{{ roleLabels[key] }}</option></select></label>
        </header>
        <p v-if="report.selection.additionalMarkets.length" class="ac-warning">本次范围未纳入 {{ marketList(report.selection.additionalMarkets) }}，请一并核对。</p>
        <div v-if="groups.length" class="ac-review-groups">
          <article v-for="item in groups" :key="item.topic">
            <div class="ac-row"><h3>{{ topics[item.topic] || '当地要求核对' }}</h3><span class="ac-chip">{{ roleLabels[item.role] }}</span></div>
            <p>{{ item.guidance }}</p>
            <details v-if="item.markets.length > 5"><summary>适用范围待核对 · {{ item.markets.length }} 个市场</summary><p>{{ marketList(item.markets) }}</p></details>
            <small v-else>{{ marketList(item.markets) }}</small>
          </article>
        </div>
        <div v-else-if="!references.length" class="ac-empty"><Icon name="search" /><h3>请先选择服务市场</h3><p>当前没有可识别的处理地或已保存的市场。选定国家或地区后，可立即预览复核任务。</p></div>
        <div v-else class="ac-empty">当前筛选下没有复核任务。</div>
      </section>
    </div>

    <section v-if="report && references.length" class="ac-sheet">
      <header class="ac-bar">
        <div>
          <h2>各市场跨境暴露与 UNCTAD 立法追踪矩阵</h2>
          <p>点击任一市场可切换下方专项法规与外部权威目录详情。UNCTAD 计数仅作检索线索，不代表合规结论。</p>
        </div>
        <span class="ac-meta">共 {{ references.length }} 个市场</span>
      </header>
      <div class="ac-scroll" tabindex="0" role="region" aria-label="市场跨境与追踪状态矩阵">
        <table class="ac-table ac-market-matrix">
          <thead>
            <tr>
              <th>市场 / M49</th>
              <th>资料覆盖层级</th>
              <th>UNCTAD 隐私立法</th>
              <th>UNCTAD 网络犯罪</th>
              <th>跨境模型 / 未知地域</th>
              <th>文档线索</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="m in references.slice(0, 60)" :key="m.code" :class="{ 'ac-selected': source?.code === m.code }">
              <th scope="row">
                {{ marketName(m.code) }}
                <small>{{ m.code }}<template v-if="m.m49"> · M49 {{ m.m49 }}</template></small>
              </th>
              <td>
                <span class="ac-chip" :class="sourceLevelTone(m.sourceLevel)">{{ marketBadgeLabel(m) }}</span>
                <small v-if="m.developments?.length">含 {{ m.developments.length }} 项政策动向</small>
              </td>
              <td><span class="ac-chip" :class="trackerTone(m.privacyTracker)">{{ trackerStatusLabels[m.privacyTracker || ''] || m.privacyTracker || '—' }}</span></td>
              <td><span class="ac-chip" :class="trackerTone(m.cybercrimeTracker)">{{ trackerStatusLabels[m.cybercrimeTracker || ''] || m.cybercrimeTracker || '—' }}</span></td>
              <td class="ac-number">
                <template v-if="reviewsByCode.get(m.code)">
                  {{ reviewsByCode.get(m.code)!.otherMarketModels }} 跨市场
                  <small v-if="reviewsByCode.get(m.code)!.unresolvedModelRegions" class="ac-warn">{{ reviewsByCode.get(m.code)!.unresolvedModelRegions }} 未知地区</small>
                </template>
                <span v-else class="ac-faint">—</span>
              </td>
              <td class="ac-number">
                <template v-if="m.documentIndexCovered">隐私 {{ m.privacyDocuments }} · 网罪 {{ m.cybercrimeDocuments }}</template>
                <span v-else class="ac-faint">未编目</span>
              </td>
              <td><button type="button" class="ac-link" @click="sourceCode = m.code">{{ source?.code === m.code ? '当前查看' : '查看资料' }}</button></td>
            </tr>
          </tbody>
        </table>
      </div>
      <footer v-if="references.length > 60" class="ac-foot">
        <span>当前矩阵显示前 60 个市场；可通过下方「查看地区」下拉框直接切换全部 {{ references.length }} 个市场。</span>
      </footer>
    </section>

    <section v-if="report" class="ac-sheet">
      <header class="ac-bar">
        <div>
          <h2>四层法规与权威参考详情
            <span v-if="source" class="ac-chip" :class="sourceLevelTone(source.sourceLevel)">{{ marketBadgeLabel(source) }}</span>
          </h2>
          <p>区分当地法规/指令、区域参考框架、立法动向与国际指南。请结合业务角色、行业和生效时间人工复核。</p>
        </div>
        <label v-if="references.length" class="field ac-compact">查看地区<select v-model="sourceCode"><option v-for="m in references" :value="m.code" :key="m.code">{{ marketName(m.code) }} · {{ m.code }}</option></select></label>
      </header>
      <div v-if="source" class="ac-facts">
        <div class="glass-spotlight"><span>目标法域</span><strong>{{ marketName(source.code) }}（{{ source.code }}）<template v-if="source.m49"> · M49 {{ source.m49 }}</template></strong></div>
        <div class="glass-spotlight"><span>UNCTAD 隐私 / 网罪追踪</span><strong>{{ trackerStatusLabels[source.privacyTracker || ''] || '—' }} / {{ trackerStatusLabels[source.cybercrimeTracker || ''] || '—' }}</strong></div>
        <div class="glass-spotlight"><span>跨境模型暴露</span><strong :class="{ 'ac-warn': Boolean(sourceReview?.otherMarketModels || sourceReview?.unresolvedModelRegions) }">{{ sourceReview ? sourceReview.otherMarketModels + ' 跨市场 · ' + sourceReview.unresolvedModelRegions + ' 未知地区' : '0 跨市场' }}</strong></div>
        <div class="glass-spotlight"><span>权威外部目录</span>
          <div class="ac-ext-links">
            <a v-if="source.policyNavigatorUrl && publicReference(source.policyNavigatorUrl)" :href="publicReference(source.policyNavigatorUrl)" target="_blank" rel="noreferrer noopener">OECD.AI <Icon name="external" /></a>
            <a v-if="source.privacyAuthorityDirectory && publicReference(source.privacyAuthorityDirectory)" :href="publicReference(source.privacyAuthorityDirectory)" target="_blank" rel="noreferrer noopener">EDPB 机构 <Icon name="external" /></a>
            <a v-if="source.readinessReportUrl && publicReference(source.readinessReportUrl)" :href="publicReference(source.readinessReportUrl)" target="_blank" rel="noreferrer noopener">UNESCO 准备度 <Icon name="external" /></a>
            <span v-if="!source.policyNavigatorUrl && !source.privacyAuthorityDirectory && !source.readinessReportUrl" class="ac-faint">暂无外链</span>
          </div>
        </div>
      </div>

      <p v-if="source && !source.sources?.length" class="ac-warning">该市场暂缺当地专项法规或官方资料，请由法务与复核人补充当地原件核查；区域政策不能替代当地法。</p>

      <div class="ac-ref-sections ac-inset">
        <section v-if="source?.sources?.length" class="ac-ref-layer">
          <h3>1. 当地法规、指令与官方指南（{{ source.sources.length }}）</h3>
          <div class="ac-ref-grid">
            <article v-for="refItem in source.sources" :key="refItem.sourceUrl + refItem.title" class="ac-ref-card glass-spotlight">
              <div class="ac-row">
                <a v-if="publicReference(refItem.sourceUrl)" class="ac-link" :href="publicReference(refItem.sourceUrl)" target="_blank" rel="noreferrer noopener">{{ refItem.title }} <Icon name="external" /></a>
                <strong v-else>{{ refItem.title }}</strong>
                <span v-if="refItem.kind" class="ac-chip" :class="sourceKindTone(refItem.kind)">{{ sourceKindLabels[refItem.kind] || refItem.kind }}</span>
              </div>
              <p>{{ refItem.review }}</p>
            </article>
          </div>
        </section>

        <section v-if="source?.regionalGuidance?.length" class="ac-ref-layer">
          <h3>2. 区域参考框架（{{ source.regionalGuidance.length }} · 不替代成员国当地法）</h3>
          <div class="ac-ref-grid">
            <article v-for="refItem in source.regionalGuidance" :key="refItem.sourceUrl + refItem.title" class="ac-ref-card glass-spotlight">
              <div class="ac-row">
                <a v-if="publicReference(refItem.sourceUrl)" class="ac-link" :href="publicReference(refItem.sourceUrl)" target="_blank" rel="noreferrer noopener">{{ refItem.title }} <Icon name="external" /></a>
                <strong v-else>{{ refItem.title }}</strong>
                <span class="ac-chip is-violet">区域参考</span>
              </div>
              <p>{{ refItem.review }}</p>
            </article>
          </div>
        </section>

        <section v-if="source?.developments?.length" class="ac-ref-layer">
          <h3>3. 提案、咨询与政策动向（{{ source.developments.length }}）</h3>
          <div class="ac-ref-grid">
            <article v-for="refItem in source.developments" :key="refItem.sourceUrl + refItem.title" class="ac-ref-card glass-spotlight">
              <div class="ac-row">
                <a v-if="publicReference(refItem.sourceUrl)" class="ac-link" :href="publicReference(refItem.sourceUrl)" target="_blank" rel="noreferrer noopener">{{ refItem.title }} <Icon name="external" /></a>
                <strong v-else>{{ refItem.title }}</strong>
                <span class="ac-chip is-warm">政策动向</span>
              </div>
              <p>{{ refItem.review }}</p>
            </article>
          </div>
        </section>

        <section v-if="report.catalog.globalGuidance?.length" class="ac-ref-layer">
          <h3>4. 国际通用治理框架（{{ report.catalog.globalGuidance.length }}）</h3>
          <div class="ac-ref-grid">
            <article v-for="refItem in report.catalog.globalGuidance" :key="refItem.sourceUrl + refItem.title" class="ac-ref-card glass-spotlight">
              <div class="ac-row">
                <a v-if="publicReference(refItem.sourceUrl)" class="ac-link" :href="publicReference(refItem.sourceUrl)" target="_blank" rel="noreferrer noopener">{{ refItem.title }} <Icon name="external" /></a>
                <strong v-else>{{ refItem.title }}</strong>
                <span class="ac-chip">国际参考</span>
              </div>
              <p>{{ refItem.review }}</p>
            </article>
          </div>
        </section>
      </div>

      <details v-if="catalog" class="ac-details">
        <summary>资料目录可信溯源与 SHA-256 校验摘要<span>版本 {{ catalog.version }} · 离线内置，处理客户数据时不外联</span></summary>
        <div class="ac-facts">
          <div><span>UNCTAD 追踪表摘要</span><strong class="mono" :title="catalog.trackerSha256">{{ shortDigest(catalog.trackerSha256) }}</strong></div>
          <div><span>UNCTAD 文档索引摘要</span><strong class="mono" :title="catalog.documentIndexSha256">{{ shortDigest(catalog.documentIndexSha256) }}</strong></div>
          <div><span>官方源目录</span>
            <div class="ac-ext-links">
              <a v-if="catalog.trackerUrl && publicReference(catalog.trackerUrl)" :href="publicReference(catalog.trackerUrl)" target="_blank" rel="noreferrer noopener">UNCTAD <Icon name="external" /></a>
              <a v-if="catalog.namesUrl && publicReference(catalog.namesUrl)" :href="publicReference(catalog.namesUrl)" target="_blank" rel="noreferrer noopener">UNSD M49 <Icon name="external" /></a>
              <a v-if="catalog.policyNavigatorUrl && publicReference(catalog.policyNavigatorUrl)" :href="publicReference(catalog.policyNavigatorUrl)" target="_blank" rel="noreferrer noopener">OECD.AI <Icon name="external" /></a>
            </div>
          </div>
        </div>
      </details>
    </section>
  </div>
</template>
