<script setup lang="ts">
import { computed, ref } from 'vue'
import { roleLabels, type Workspace } from './api'
import Icon from './Icon.vue'
import NeuralMeshCanvas from './NeuralMeshCanvas.vue'
import AISecurityOverview, { type SecuritySnapshot } from './AISecurityOverview.vue'
import { useScenarioContext, withAIWorkflow } from './scenario-context'

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const { href } = useScenarioContext(props.workspace.slug)
const snapshot = ref<SecuritySnapshot>()
const formatNumber = new Intl.NumberFormat('zh-CN')
const safeNum = (value: unknown) => {
  const n = Number(value)
  return Number.isFinite(n) ? n : 0
}
const hasMetric = (value: unknown) => value !== undefined && value !== null && Number.isFinite(Number(value))

const counts = computed(() => snapshot.value?.counts)
const hasPendingTelemetry = computed(() =>
  Boolean(
    counts.value && (
      hasMetric(counts.value.openRuntimeFindings) ||
      hasMetric(counts.value.pendingApprovals) ||
      hasMetric(counts.value.overdueRisks) ||
      hasMetric(counts.value.pendingClassification)
    ),
  ),
)
const pendingTotal = computed(() =>
  hasPendingTelemetry.value
    ? safeNum(counts.value?.openRuntimeFindings) + safeNum(counts.value?.pendingApprovals) + safeNum(counts.value?.overdueRisks) + safeNum(counts.value?.pendingClassification)
    : undefined,
)
const totalDecisions = computed(() =>
  counts.value ? safeNum(counts.value.allowed) + safeNum(counts.value.denied) + safeNum(counts.value.otherDecisions) : undefined,
)
const workspaceRoleLabel = computed(() => roleLabels[props.workspace.role] || props.workspace.role)

const heroLayers = computed(() => [
  {
    title: '策略拦截',
    code: 'Strict-Hold',
    detail: counts.value
      ? `${formatNumber.format(totalDecisions.value ?? 0)} 次决策 · ${formatNumber.format(safeNum(counts.value.denied))} 拒绝`
      : '实时模型输入输出与流式拦截',
    path: 'ai-security?tab=evidence&evidenceScope=workspace',
    workflow: 'security',
    tone: 'blue',
  },
  {
    title: '知识授权',
    code: 'RAG ACL',
    detail: hasMetric(counts.value?.aiDocuments)
      ? `${formatNumber.format(safeNum(counts.value?.aiDocuments))} 份知识资料受控`
      : '主体租约与来源文档权限核对',
    path: 'ai-security?section=documents',
    workflow: 'data',
    tone: 'teal',
  },
  {
    title: 'AI 资产目录',
    code: 'AI Catalog',
    detail: counts.value
      ? `${formatNumber.format(safeNum(counts.value.aiApplications))} 应用 · ${formatNumber.format(safeNum(counts.value.aiModels))} 模型 · ${formatNumber.format(safeNum(counts.value.aiTools))} 工具`
      : '统一盘点应用、模型与 Agent 工具',
    path: 'ai-security/inventory',
    workflow: 'security',
    tone: 'violet',
  },
] as const)

const quickIntents = computed(() => [
  {
    label: '应用与网关',
    hint: '接入模型，配置路由与策略',
    path: 'ai-gateway?tab=applications',
    workflow: 'security',
    icon: 'integrations',
    tone: 'blue',
  },
  {
    label: '知识授权',
    hint: hasMetric(counts.value?.aiDocuments)
      ? `${formatNumber.format(safeNum(counts.value?.aiDocuments))} 份资料的访问权限`
      : '核对资料访问范围与 ACL 边界',
    path: 'ai-security?section=documents',
    workflow: 'data',
    icon: 'assets',
    tone: 'teal',
  },
  {
    label: '策略与回执',
    hint: '追溯放行、拦截与执行回执',
    path: 'ai-security?tab=evidence&evidenceScope=workspace',
    workflow: 'data',
    icon: 'audit',
    tone: 'violet',
  },
  {
    label: '场景检查',
    hint: '按业务场景运行合规检查',
    path: 'scenarios',
    workflow: 'data',
    icon: 'checks',
    tone: 'good',
  },
] as const)

function focusPending() {
  document.getElementById('posture-work-title')?.focus()
}

function openQuickStart() {
  window.dispatchEvent(new CustomEvent('scarlet:open-guide', { detail: 'start' }))
}

const steps = [
  {
    path: 'activities?kind=ai&scene=ai',
    workflow: 'data',
    icon: 'activities',
    tone: 'blue',
    title: '关联处理活动',
    description: '确认知识库问答场景和需要保护的处理活动。',
  },
  {
    path: 'ai-security?section=documents',
    workflow: 'data',
    icon: 'assets',
    tone: 'teal',
    title: '配置资料授权',
    description: '核对知识来源和调用主体可访问的资料范围。',
  },
  {
    path: 'ai-gateway?tab=applications',
    workflow: 'security',
    icon: 'integrations',
    tone: 'violet',
    title: '接入应用与身份',
    description: '登记业务应用和模型，限制实际调用权限。',
  },
  {
    path: 'ai-security?tab=evidence&evidenceScope=workspace',
    workflow: 'data',
    icon: 'audit',
    tone: 'good',
    title: '核对回执',
    description: '从工作区回执核对资料访问、策略判定和执行结果。',
  },
] as const
</script>

<template>
  <div class="ai-workspace-overview">
    <header class="page-header knowledge-hero">
      <NeuralMeshCanvas density="hero" />
      <div class="hero-grid-veil" data-hero-backdrop aria-hidden="true"></div>

      <div class="hero-copy">
        <div class="hero-kicker-row">
          <span class="hero-live-pill"><i aria-hidden="true"></i>AI 安全与数据治理实时态势</span>
          <span class="hero-workspace-pill">{{ workspace.name }} · {{ workspaceRoleLabel }}</span>
        </div>
        <h1>工作区概览</h1>
        <p class="hero-lead">统一管理 AI 应用运行、知识资料授权、模型外发拦截与安全运行回执。</p>

        <nav class="hero-actions" aria-label="工作台">
          <a class="button button-primary" :href="href('automation-center')">自动化中心
            <svg width="15" height="15" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 10h12m-5-5 5 5-5 5"/></svg>
          </a>
          <a class="button button-secondary" :href="href('ai-security/workflows')">AI 安全</a>
          <a class="button button-secondary" :href="href('ai-data-security')">AI 数据安全</a>
          <button type="button" class="button button-secondary hero-guide-btn" @click="openQuickStart">3 步快速上手</button>
        </nav>

        <dl class="hero-posture-strip" aria-label="当前工作区的安全目录、回执来源、拒绝拦截和治理待办">
          <div>
            <dt>安全目录版本</dt>
            <dd>{{ counts ? (counts.publishedRevision ? 'v' + counts.publishedRevision : '待发布') : '—' }}</dd>
          </div>
          <div>
            <dt>启用的回执来源</dt>
            <dd>{{ hasMetric(counts?.activeRuntimeSources) ? `${formatNumber.format(safeNum(counts?.activeRuntimeSources))} 路` : '—' }}</dd>
          </div>
          <div>
            <dt>近 7 天拒绝拦截</dt>
            <dd :class="{ 'is-coral': safeNum(counts?.denied) > 0 }">{{ counts ? `${formatNumber.format(safeNum(counts.denied))} 次` : '—' }}</dd>
          </div>
          <div>
            <dt>治理待办</dt>
            <dd v-if="pendingTotal !== undefined" :class="{ 'is-warn': pendingTotal > 0, 'is-good': pendingTotal === 0 }">
              <button type="button" class="hero-pending-btn" @click="focusPending">
                {{ formatNumber.format(pendingTotal) }} 项
                <svg aria-hidden="true" width="12" height="12" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="m4 6 4 4 4-4" /></svg>
              </button>
            </dd>
            <dd v-else>—</dd>
          </div>
        </dl>
      </div>

      <div class="hero-telemetry-stage">
        <div class="hero-orb-wrap" aria-hidden="true">
          <div class="hero-orb-aura"></div>
          <div class="hero-gyro-ring hero-gyro-1"><span><i></i></span></div>
          <div class="hero-gyro-ring hero-gyro-2"><span><i></i></span></div>
          <svg class="hero-orb-svg" viewBox="0 0 180 180" fill="none">
            <defs>
              <linearGradient id="ov-ring-grad" x1="0" y1="0" x2="180" y2="180" gradientUnits="userSpaceOnUse">
                <stop offset="0%" stop-color="#38bdf8" stop-opacity="0.92" />
                <stop offset="50%" stop-color="#0a84ff" stop-opacity="0.72" />
                <stop offset="100%" stop-color="#c084fc" stop-opacity="0.92" />
              </linearGradient>
              <linearGradient id="ov-sweep-grad" x1="90" y1="90" x2="90" y2="14" gradientUnits="userSpaceOnUse">
                <stop offset="0%" stop-color="#38bdf8" stop-opacity="0" />
                <stop offset="100%" stop-color="#38bdf8" stop-opacity="0.46" />
              </linearGradient>
              <clipPath id="ov-shield-clip">
                <path d="M90 66 L109 74 V89 C109 102 101 111 90 116 C79 111 71 102 71 89 V74 Z" />
              </clipPath>
            </defs>
            <circle cx="90" cy="90" r="76" stroke="url(#ov-ring-grad)" stroke-width="1.1" stroke-dasharray="2 6" opacity="0.78" />
            <circle cx="90" cy="90" r="58" stroke="url(#ov-ring-grad)" stroke-width="1" stroke-dasharray="18 8 4 8" opacity="0.58" />
            <circle cx="90" cy="90" r="38" stroke="url(#ov-ring-grad)" stroke-width="1.2" opacity="0.76" />
            <circle class="hero-ping" cx="90" cy="90" r="38" stroke="#38bdf8" stroke-width="1.3" />
            <circle class="hero-ping hero-ping-2" cx="90" cy="90" r="38" stroke="#c084fc" stroke-width="1.2" />
            <g class="hero-radar-sweep">
              <path d="M90 90 L90 14 A76 76 0 0 1 144 36 Z" fill="url(#ov-sweep-grad)" />
              <line x1="90" y1="90" x2="90" y2="14" stroke="#7dd3fc" stroke-width="1.6" opacity="0.9" />
            </g>
            <g class="hero-orbit-outer">
              <circle cx="90" cy="14" r="3.2" fill="#38bdf8" />
              <circle cx="166" cy="90" r="2.8" fill="#c084fc" />
              <circle cx="32" cy="140" r="2.8" fill="#ff586c" />
            </g>
            <path class="hero-shield-body" d="M90 66 L109 74 V89 C109 102 101 111 90 116 C79 111 71 102 71 89 V74 Z" stroke-width="1.8" stroke-linejoin="round" />
            <g clip-path="url(#ov-shield-clip)">
              <rect class="hero-shield-laser" x="68" y="66" width="44" height="9" fill="url(#ov-sweep-grad)" />
            </g>
            <path class="hero-shield-check" d="M82.5 91.5 L88 97 L98.5 85" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
        </div>

        <div class="hero-layers">
          <a
            v-for="layer in heroLayers"
            :key="layer.code"
            class="hero-layer-card glass-spotlight"
            :data-tone="layer.tone"
            :href="href(withAIWorkflow(layer.path, layer.workflow))"
          >
            <div class="hero-layer-top">
              <span class="hero-layer-title"><i aria-hidden="true"></i>{{ layer.title }}</span>
              <span class="hero-layer-code">{{ layer.code }}</span>
            </div>
            <div class="hero-layer-bottom">
              <small>{{ layer.detail }}</small>
              <svg width="13" height="13" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m7.5 5 5 5-5 5"/></svg>
            </div>
          </a>
        </div>
      </div>
    </header>

    <nav class="quick-intent-bar" aria-label="按目标快速开始">
      <div class="quick-intent-pills">
        <a
          v-for="intent in quickIntents"
          :key="intent.path"
          class="quick-intent-pill glass-spotlight"
          :data-tone="intent.tone"
          :href="href(withAIWorkflow(intent.path, intent.workflow))"
        >
          <span class="quick-intent-icon"><Icon :name="intent.icon" /></span>
          <span class="quick-intent-copy">
            <strong>{{ intent.label }}</strong>
            <small>{{ intent.hint }}</small>
          </span>
          <svg class="quick-intent-arrow" width="15" height="15" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m7.5 5 5 5-5 5"/></svg>
        </a>
      </div>
    </nav>

    <AISecurityOverview :workspace-slug="workspace.slug" @session-expired="emit('sessionExpired')" @snapshot="snapshot = $event" />

    <section class="knowledge-flow" aria-labelledby="ai-workspace-flow">
      <div class="knowledge-flow-head">
        <div>
          <h2 id="ai-workspace-flow">知识库问答安全链路</h2>
          <p>从登记业务用途到核对执行结果，逐步确认资料的访问权限与模型边界。</p>
        </div>
      </div>
      <ol class="workflow-list" role="list">
        <li v-for="(step, index) in steps" :key="step.path">
          <a class="workflow-link glass-spotlight" :data-tone="step.tone" :href="href(withAIWorkflow(step.path, step.workflow))">
            <div class="workflow-link-top">
              <span class="workflow-icon"><Icon :name="step.icon" :label="step.title" /></span>
              <span class="workflow-step-badge" aria-hidden="true">STEP 0{{ index + 1 }}</span>
            </div>
            <span class="workflow-copy">
              <strong>{{ step.title }}</strong>
              <span>{{ step.description }}</span>
            </span>
          </a>
        </li>
      </ol>
    </section>
  </div>
</template>

<style scoped>
.ai-workspace-overview {
  display: grid;
  gap: var(--section-gap);
  min-width: 0;
  container-type: inline-size;
}

.ai-workspace-overview .page-header.knowledge-hero {
  position: relative;
  isolation: isolate;
  overflow: hidden;
  display: grid;
  grid-template-columns: minmax(0, 1.24fr) minmax(300px, 0.94fr);
  align-items: center;
  gap: clamp(18px, 2.4cqw, 30px);
  padding: clamp(22px, 2.6cqw, 34px);
  border-radius: var(--radius-lg);
  background:
    radial-gradient(ellipse 62% 120% at 88% 48%, rgba(10, 132, 255, 0.22), transparent 66%),
    radial-gradient(ellipse 48% 95% at 12% 0%, rgba(56, 189, 248, 0.16), transparent 64%),
    radial-gradient(ellipse 46% 85% at 58% 100%, rgba(168, 85, 247, 0.16), transparent 68%),
    linear-gradient(128deg, rgba(13, 21, 38, 0.96) 0%, rgba(10, 19, 36, 0.94) 55%, rgba(19, 17, 39, 0.94) 100%);
  box-shadow:
    inset 0 1px 0 rgba(255, 255, 255, 0.14),
    0 22px 54px -24px rgba(0, 6, 22, 0.72);
}

.ai-workspace-overview .page-header.knowledge-hero::before {
  display: none;
}

.hero-grid-veil {
  position: absolute !important;
  inset: 0;
  z-index: 0 !important;
  pointer-events: none;
  background-image:
    radial-gradient(circle at center, color-mix(in srgb, var(--accent) 26%, transparent) 1px, transparent 1px);
  background-size: 24px 24px;
  mask-image: radial-gradient(ellipse 92% 88% at 72% 50%, #000 18%, transparent 82%);
  -webkit-mask-image: radial-gradient(ellipse 92% 88% at 72% 50%, #000 18%, transparent 82%);
  opacity: 0.42;
}

.hero-copy {
  position: relative;
  z-index: 1;
  min-width: 0;
  display: grid;
  align-content: center;
  gap: 0;
}

.hero-kicker-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
}

.hero-live-pill {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 4px 12px;
  border: 1px solid color-mix(in srgb, var(--accent) 30%, var(--card-border));
  border-radius: 999px;
  background: color-mix(in srgb, var(--surface-solid) 86%, transparent);
  color: var(--accent);
  font-size: 12px;
  font-weight: 640;
  letter-spacing: 0.02em;
  box-shadow: var(--card-specular);
}

.hero-live-pill i {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--state-good);
  box-shadow: 0 0 10px var(--state-good);
  animation: ov-pulse-dot 2.4s ease-in-out infinite;
}

@keyframes ov-pulse-dot {
  0%, 100% { opacity: 1; transform: scale(1); }
  50% { opacity: 0.55; transform: scale(0.84); }
}

.hero-workspace-pill {
  display: inline-flex;
  align-items: center;
  padding: 4px 11px;
  border: 1px solid var(--card-border);
  border-radius: 999px;
  background: color-mix(in srgb, var(--surface-subtle) 78%, var(--surface-solid));
  color: var(--secondary);
  font-size: 12px;
  font-weight: 560;
}

.hero-copy h1 {
  margin: 0;
  font-size: clamp(26px, 2.5cqw, 34px);
  font-weight: 720;
  letter-spacing: -0.03em;
  line-height: 1.22;
}

.hero-lead {
  margin: 6px 0 0;
  color: var(--secondary);
  font-size: 14px;
  line-height: 1.62;
  max-width: 58ch;
}

.hero-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 9px;
  margin-top: 15px;
}

.hero-actions .button {
  min-height: 39px;
  padding-inline: 16px;
  border-radius: 999px;
  text-decoration: none;
}

.hero-actions .button svg {
  transition: transform 180ms var(--ease-apple);
}

.hero-actions .button:hover svg {
  transform: translateX(2.5px);
}

.hero-posture-strip {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px 14px;
  margin: 18px 0 0;
  padding: 12px 15px;
  border: 1px solid var(--card-border);
  border-radius: 14px;
  background: color-mix(in srgb, var(--surface-solid) 78%, transparent);
  box-shadow: var(--card-specular);
}

.hero-posture-strip > div {
  min-width: 0;
  display: grid;
  gap: 3px;
}

.hero-posture-strip > div + div {
  padding-inline-start: 12px;
  border-inline-start: 1px solid var(--line);
}

.hero-posture-strip dt {
  color: var(--secondary);
  font-size: 12px;
  font-weight: 550;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.hero-posture-strip dd {
  margin: 0;
  color: var(--ink);
  font-size: 15px;
  font-weight: 700;
  letter-spacing: -0.02em;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.hero-posture-strip dd.is-coral { color: var(--coral); }
.hero-posture-strip dd.is-warn { color: var(--state-warn); }
.hero-posture-strip dd.is-good { color: var(--state-good); }

.hero-pending-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 0;
  border: 0;
  background: transparent;
  color: inherit;
  font: inherit;
  cursor: pointer;
}

.hero-pending-btn:hover {
  text-decoration: underline;
  text-underline-offset: 3px;
}

.hero-telemetry-stage {
  position: relative;
  z-index: 1;
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  align-items: center;
  gap: 18px;
  min-width: 0;
}

.hero-orb-wrap {
  position: relative;
  width: 144px;
  height: 144px;
  flex: none;
  display: grid;
  place-items: center;
  perspective: 520px;
}

.hero-orb-aura {
  position: absolute;
  inset: 2%;
  border-radius: 50%;
  background:
    radial-gradient(circle at 38% 36%, rgba(56, 189, 248, 0.44), transparent 58%),
    radial-gradient(circle at 68% 68%, rgba(168, 85, 247, 0.36), transparent 62%);
  filter: blur(18px);
}

.hero-gyro-ring {
  position: absolute;
  inset: -4%;
  border-radius: 50%;
  transform-style: preserve-3d;
  pointer-events: none;
}

.hero-gyro-1 { transform: rotateX(68deg) rotateY(-18deg); }
.hero-gyro-2 { transform: rotateX(64deg) rotateY(44deg); inset: -8%; }

.hero-gyro-ring > span {
  position: absolute;
  inset: 0;
  border-radius: 50%;
  border: 1.4px solid rgba(56, 189, 248, 0.56);
  box-shadow: 0 0 14px -3px rgba(56, 189, 248, 0.48);
  animation: ov-spin 7.2s linear infinite;
}

.hero-gyro-2 > span {
  border-color: rgba(168, 85, 247, 0.52);
  box-shadow: 0 0 14px -3px rgba(168, 85, 247, 0.45);
  animation: ov-spin-rev 10s linear infinite;
}

.hero-gyro-ring i {
  position: absolute;
  top: -3.5px;
  left: 50%;
  width: 7px;
  height: 7px;
  margin-left: -3.5px;
  border-radius: 50%;
  background: #ffffff;
  box-shadow: 0 0 8px 2px #0ea5e9, 0 0 16px 4px rgba(56, 189, 248, 0.72);
}

.hero-gyro-2 i {
  box-shadow: 0 0 8px 2px #a855f7, 0 0 16px 4px rgba(168, 85, 247, 0.72);
}

.hero-orb-svg {
  position: relative;
  width: 100%;
  height: 100%;
  overflow: visible;
  filter: drop-shadow(0 0 14px rgba(14, 165, 233, 0.34));
}

.hero-shield-body {
  fill: rgba(10, 132, 255, 0.28);
  stroke: #7dd3fc;
}

.hero-shield-check {
  stroke: #f0f9ff;
}

.hero-radar-sweep {
  transform-origin: 90px 90px;
  animation: ov-spin 7.5s linear infinite;
}

.hero-orbit-outer {
  transform-origin: 90px 90px;
  animation: ov-spin 22s linear infinite;
}

.hero-ping {
  transform-origin: 90px 90px;
  animation: ov-ping 3.4s cubic-bezier(0.22, 1, 0.36, 1) infinite;
}

.hero-ping-2 {
  animation-delay: 1.7s;
}

.hero-shield-laser {
  animation: ov-laser 2.4s ease-in-out infinite;
}

@keyframes ov-spin { to { transform: rotate(360deg); } }
@keyframes ov-spin-rev { to { transform: rotate(-360deg); } }
@keyframes ov-laser {
  0% { transform: translateY(-6px); opacity: 0.2; }
  50% { opacity: 0.95; }
  100% { transform: translateY(48px); opacity: 0.15; }
}
@keyframes ov-ping {
  0% { transform: scale(1); opacity: 0.64; }
  80%, 100% { transform: scale(2.12); opacity: 0; }
}

.hero-layers {
  display: grid;
  gap: 8px;
  min-width: 0;
}

.hero-layer-card {
  --chip-dot: var(--accent);
  position: relative;
  overflow: hidden;
  display: grid;
  gap: 4px;
  padding: 10px 13px;
  border: 1px solid var(--card-border);
  border-radius: 13px;
  background: color-mix(in srgb, var(--surface-solid) 86%, transparent);
  box-shadow: var(--card-specular), 0 6px 16px -10px rgba(0, 0, 0, 0.32);
  text-decoration: none;
  transition: transform 180ms var(--ease-apple), border-color 180ms var(--ease-apple), background-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}

.hero-layer-card[data-tone="blue"] { --chip-dot: #0a84ff; }
.hero-layer-card[data-tone="teal"] { --chip-dot: #06b6d4; }
.hero-layer-card[data-tone="violet"] { --chip-dot: #8b5cf6; }

.hero-layer-card:hover {
  transform: translateY(-1.5px);
  border-color: color-mix(in srgb, var(--chip-dot) 48%, var(--card-border));
  background: color-mix(in srgb, var(--chip-dot) 10%, var(--surface-solid));
  box-shadow: var(--card-specular), var(--card-shadow-hover);
}

.hero-layer-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.hero-layer-title {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  color: var(--ink);
  font-size: 13px;
  font-weight: 660;
}

.hero-layer-title i {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--chip-dot);
  box-shadow: 0 0 9px var(--chip-dot);
}

.hero-layer-code {
  padding: 1.5px 7px;
  border-radius: 999px;
  background: color-mix(in srgb, var(--chip-dot) 14%, transparent);
  color: var(--chip-dot);
  font-family: var(--font-apple-mono);
  font-size: 12px;
  font-weight: 640;
}

.hero-layer-bottom {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  color: var(--secondary);
}

.hero-layer-bottom small {
  font-size: 12px;
  line-height: 1.45;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.hero-layer-bottom svg {
  flex: none;
  opacity: 0.68;
  transition: transform 180ms var(--ease-apple), opacity 180ms var(--ease-apple);
}

.hero-layer-card:hover .hero-layer-bottom svg {
  transform: translateX(2.5px);
  opacity: 1;
  color: var(--chip-dot);
}

/* Quick Intent Bento Command Strip */
.quick-intent-pills {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
}

.quick-intent-pill {
  --pill-accent: var(--accent);
  position: relative;
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
  padding: 14px 16px;
  border: 1px solid var(--card-border);
  border-radius: var(--radius);
  background:
    radial-gradient(ellipse 80% 90% at 0% 0%, color-mix(in srgb, var(--pill-accent) 13%, transparent), transparent 68%),
    var(--surface-solid);
  box-shadow: var(--card-specular), var(--card-shadow);
  color: var(--ink);
  text-decoration: none;
  transition: transform 200ms var(--ease-apple), border-color 180ms var(--ease-apple), box-shadow 200ms var(--ease-apple);
}

.quick-intent-pill[data-tone="teal"] { --pill-accent: var(--teal); }
.quick-intent-pill[data-tone="violet"] { --pill-accent: var(--violet); }
.quick-intent-pill[data-tone="good"] { --pill-accent: var(--state-good); }

.quick-intent-icon,
.workflow-icon {
  flex: none;
  display: grid;
  place-items: center;
  width: 38px;
  height: 38px;
  border-radius: 11px;
  border: 1px solid color-mix(in srgb, var(--pill-accent, var(--accent)) 28%, var(--line));
  background: linear-gradient(
    145deg,
    color-mix(in srgb, var(--pill-accent, var(--accent)) 18%, var(--surface-solid)),
    color-mix(in srgb, var(--pill-accent, var(--accent)) 8%, var(--surface-subtle))
  );
  box-shadow: var(--card-specular);
  transition: transform 200ms var(--ease-apple);
}

.quick-intent-icon :deep(.icon),
.workflow-icon :deep(.icon) {
  width: 20px;
  height: 20px;
}

.quick-intent-copy {
  min-width: 0;
  display: grid;
  gap: 3px;
  line-height: 1.45;
}

.quick-intent-copy strong {
  font-size: 14.5px;
  font-weight: 660;
  letter-spacing: -0.01em;
}

.quick-intent-copy small {
  color: var(--secondary);
  font-size: 12.5px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.quick-intent-arrow {
  flex: none;
  margin-inline-start: auto;
  color: var(--secondary);
  opacity: 0.72;
  transition: transform 180ms var(--ease-apple), color 180ms var(--ease-apple), opacity 180ms var(--ease-apple);
}

.quick-intent-pill:is(:hover, :focus-visible) {
  transform: translateY(-2px);
  border-color: color-mix(in srgb, var(--pill-accent) 46%, var(--card-border));
  box-shadow: var(--card-specular), var(--card-shadow-hover);
}

.quick-intent-pill:is(:hover, :focus-visible) .quick-intent-icon {
  transform: scale(1.06);
}

.quick-intent-pill:is(:hover, :focus-visible) .quick-intent-arrow {
  transform: translateX(3px);
  color: var(--pill-accent);
  opacity: 1;
}

/* 4-Step Knowledge Security Chain */
.knowledge-flow-head {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 14px;
}

.knowledge-flow h2 {
  margin: 0;
  font-size: var(--type-section-title);
  font-weight: 680;
  letter-spacing: -0.02em;
}

.knowledge-flow-head p {
  margin: 4px 0 0;
  color: var(--secondary);
  font-size: var(--type-meta);
}

.workflow-list {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 14px;
  padding: 0;
  margin: 0;
  list-style: none;
}

.workflow-link {
  --pill-accent: var(--accent);
  display: grid;
  align-content: start;
  gap: 14px;
  height: 100%;
  padding: 18px 20px;
  border: 1px solid var(--card-border);
  border-radius: var(--radius);
  background:
    linear-gradient(90deg, color-mix(in srgb, var(--pill-accent) 78%, transparent), transparent 76%) top 0 left 18px / calc(100% - 36px) 2px no-repeat,
    radial-gradient(ellipse 80% 70% at 0% 0%, color-mix(in srgb, var(--pill-accent) 12%, transparent), transparent 68%),
    var(--surface-solid);
  text-decoration: none;
  color: var(--ink);
  box-shadow: var(--card-specular), var(--card-shadow);
  transition: transform 200ms var(--ease-apple), border-color 180ms var(--ease-apple), box-shadow 200ms var(--ease-apple);
}

.workflow-link[data-tone="teal"] { --pill-accent: var(--teal); }
.workflow-link[data-tone="violet"] { --pill-accent: var(--violet); }
.workflow-link[data-tone="good"] { --pill-accent: var(--state-good); }

.workflow-link:hover {
  transform: translateY(-2.5px);
  border-color: color-mix(in srgb, var(--pill-accent) 46%, var(--card-border));
  box-shadow: var(--card-specular), var(--card-shadow-hover);
}

.workflow-link:hover .workflow-icon {
  transform: scale(1.06);
}

.workflow-link-top {
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.workflow-step-badge {
  padding: 2px 9px;
  border: 1px solid color-mix(in srgb, var(--pill-accent) 26%, var(--line));
  border-radius: 999px;
  background: color-mix(in srgb, var(--pill-accent) 11%, transparent);
  color: var(--pill-accent);
  font-family: var(--font-apple-mono);
  font-size: 12px;
  font-weight: 660;
  letter-spacing: 0.04em;
}

.workflow-copy {
  display: grid;
  gap: 5px;
}

.workflow-copy strong {
  font-size: 15px;
  line-height: 1.45;
  font-weight: 660;
  letter-spacing: -0.012em;
}

.workflow-copy > span {
  font-size: var(--type-meta);
  color: var(--secondary);
  line-height: 1.62;
}

@container (max-width: 1020px) {
  .ai-workspace-overview .page-header.knowledge-hero {
    grid-template-columns: minmax(0, 1fr);
  }
  .hero-telemetry-stage {
    grid-template-columns: auto minmax(0, 1fr);
  }
}

@container (max-width: 900px) {
  .quick-intent-pills,
  .workflow-list {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@container (max-width: 680px) {
  .hero-posture-strip {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .hero-posture-strip > div:nth-child(3) {
    padding-inline-start: 0;
    border-inline-start: 0;
  }
  .hero-posture-strip > div:nth-child(n + 3) {
    padding-top: 10px;
    border-top: 1px solid color-mix(in srgb, var(--line) 72%, transparent);
  }
  .hero-telemetry-stage {
    grid-template-columns: minmax(0, 1fr);
  }
  .hero-orb-wrap {
    display: none;
  }
}

@container (max-width: 520px) {
  .quick-intent-pills,
  .workflow-list {
    grid-template-columns: minmax(0, 1fr);
  }
}

@media (prefers-reduced-motion: reduce) {
  .hero-radar-sweep,
  .hero-orbit-outer,
  .hero-ping,
  .hero-gyro-ring > span,
  .hero-shield-laser,
  .hero-live-pill i {
    animation: none;
  }
  .hero-layer-card:hover,
  .quick-intent-pill:hover,
  .workflow-link:hover {
    transform: none;
  }
}
</style>

<style>
:root[data-theme="light"] .ai-workspace-overview .page-header.knowledge-hero {
  background:
    radial-gradient(ellipse 58% 120% at 86% 48%, rgba(0, 113, 227, 0.13), transparent 66%),
    radial-gradient(ellipse 48% 95% at 12% 0%, rgba(14, 165, 233, 0.11), transparent 64%),
    radial-gradient(ellipse 46% 85% at 54% 100%, rgba(109, 40, 217, 0.09), transparent 68%),
    linear-gradient(130deg, #ffffff 0%, #f3f7ff 52%, #f6f3ff 100%);
  box-shadow:
    inset 0 1px 0 rgba(255, 255, 255, 0.98),
    inset 0 -1px 0 rgba(0, 113, 227, 0.14),
    0 14px 36px -18px rgba(15, 36, 78, 0.18);
}

:root[data-theme="light"] .ai-workspace-overview .hero-grid-veil {
  opacity: 0.46;
}

:root[data-theme="light"] .ai-workspace-overview .hero-posture-strip {
  background: rgba(255, 255, 255, 0.95);
  border-color: rgba(15, 28, 56, 0.12);
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.98), 0 6px 16px -10px rgba(15, 23, 42, 0.14);
}

:root[data-theme="light"] .ai-workspace-overview .hero-gyro-ring > span {
  border-color: rgba(0, 113, 227, 0.48);
  box-shadow: 0 0 14px -3px rgba(0, 113, 227, 0.34);
}

:root[data-theme="light"] .ai-workspace-overview .hero-shield-body {
  fill: rgba(0, 113, 227, 0.9);
  stroke: #0058c6;
}

:root[data-theme="light"] .ai-workspace-overview .hero-shield-check {
  stroke: #ffffff;
}

:root[data-theme="light"] .ai-workspace-overview .hero-layer-card {
  background: rgba(255, 255, 255, 0.96);
  border-color: rgba(15, 28, 56, 0.12);
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.98), 0 6px 18px -10px rgba(15, 36, 78, 0.16);
}
</style>
