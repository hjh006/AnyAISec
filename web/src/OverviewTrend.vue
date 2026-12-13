<script setup lang="ts">
import { computed, ref, useId } from 'vue'

const props = defineProps<{
  values: { day: string; primary: number; secondary?: number; remaining?: number }[]
  empty: string
  events?: boolean
}>()

const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const chartMode = ref<'bar' | 'area'>('bar')
const hoveredIndex = ref<number | null>(null)
const step = computed(() => Math.max(1, Math.ceil(Math.max(0, ...props.values.map(row => row.primary + (row.secondary ?? 0) + (row.remaining ?? 0))) / 3)))
const maxScale = computed(() => step.value * 3)
const ticks = computed(() => [step.value * 3, step.value * 2, step.value, 0])
const scale = (count: number) => `${count / maxScale.value * 100}%`
const tickIndices = computed(() => {
  const end = props.values.length - 1
  return new Set([0, Math.round(end / 3), Math.round(end * 2 / 3), end])
})
const hasData = computed(() => props.values.some(day => day.primary > 0 || (day.secondary ?? 0) > 0 || (day.remaining ?? 0) > 0))
const hoveredRow = computed(() => hoveredIndex.value !== null ? props.values[hoveredIndex.value] : undefined)
const tooltipStyle = computed(() => {
  if (hoveredIndex.value === null || !props.values.length) return undefined
  const ratio = (hoveredIndex.value + 0.5) / props.values.length
  const clamped = Math.max(14, Math.min(86, ratio * 100))
  return { left: `${clamped}%` }
})

// Smooth SVG Area / Line coordinate math (viewBox 400 x 148)
const svgW = 400
const svgH = 148
function buildSeries(extract: (row: { primary: number; secondary?: number; remaining?: number }) => number) {
  const rows = props.values
  if (!rows.length) return { pts: [] as { x: number; y: number }[], line: '', area: '' }
  const count = rows.length
  const pts = rows.map((row, idx) => {
    const x = count === 1 ? svgW / 2 : ((idx + 0.5) / count) * svgW
    const val = extract(row)
    const y = svgH - 4 - (val / maxScale.value) * (svgH - 12)
    return { x: Number(x.toFixed(2)), y: Number(y.toFixed(2)) }
  })
  if (pts.length === 1) {
    const p = pts[0]
    return { pts, line: `M 0 ${p.y} L ${svgW} ${p.y}`, area: `M 0 ${p.y} L ${svgW} ${p.y} L ${svgW} ${svgH} L 0 ${svgH} Z` }
  }
  let line = `M ${pts[0].x} ${pts[0].y}`
  for (let i = 0; i < pts.length - 1; i++) {
    const curr = pts[i]
    const next = pts[i + 1]
    const midX = ((curr.x + next.x) / 2).toFixed(2)
    const midY = ((curr.y + next.y) / 2).toFixed(2)
    line += i === 0 ? ` L ${midX} ${midY}` : ` Q ${curr.x} ${curr.y} ${midX} ${midY}`
  }
  const last = pts[pts.length - 1]
  line += ` L ${last.x} ${last.y}`
  const area = `${line} L ${last.x} ${svgH} L ${pts[0].x} ${svgH} Z`
  return { pts, line, area }
}

const primarySeries = computed(() => buildSeries(row => row.primary))
const secondarySeries = computed(() => buildSeries(row => row.secondary ?? 0))
const hoveredPrimaryPt = computed(() => hoveredIndex.value !== null ? primarySeries.value.pts[hoveredIndex.value] : undefined)
const hoveredSecondaryPt = computed(() => hoveredIndex.value !== null ? secondarySeries.value.pts[hoveredIndex.value] : undefined)
</script>

<template>
  <div class="trend-wrap">
    <div v-if="hasData" class="trend-mode-switch" role="group" aria-label="图表样式">
      <button type="button" :aria-pressed="chartMode === 'bar'" @click="chartMode = 'bar'">柱状</button>
      <button type="button" :aria-pressed="chartMode === 'area'" @click="chartMode = 'area'">曲线</button>
    </div>
    <div class="trend-plot" :class="{ 'event-plot': events, 'has-hover': hoveredIndex !== null, 'mode-area': chartMode === 'area' }" @mouseleave="hoveredIndex = null">
      <div class="trend-scale" aria-hidden="true">
        <span v-for="tick in ticks" :key="tick">{{ tick.toLocaleString('zh-CN') }}</span>
      </div>
      <div class="trend-graphic" aria-hidden="true">
        <div class="trend-grid">
          <span v-for="tick in ticks" :key="tick"></span>
        </div>

        <svg v-if="chartMode === 'area' && hasData" class="trend-svg" :viewBox="`0 0 ${svgW} ${svgH}`" preserveAspectRatio="none">
          <defs>
            <linearGradient :id="`tg-main-${uid}`" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" class="tg-main-stop" stop-opacity="0.34" />
              <stop offset="100%" class="tg-main-stop" stop-opacity="0.01" />
            </linearGradient>
            <linearGradient :id="`tg-deny-${uid}`" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" class="tg-deny-stop" stop-opacity="0.32" />
              <stop offset="100%" class="tg-deny-stop" stop-opacity="0.01" />
            </linearGradient>
          </defs>
          <path :d="primarySeries.area" :fill="`url(#tg-main-${uid})`" />
          <path :d="primarySeries.line" fill="none" class="trend-svg-line main-line" vector-effect="non-scaling-stroke" />
          <template v-if="!events">
            <path :d="secondarySeries.area" :fill="`url(#tg-deny-${uid})`" />
            <path :d="secondarySeries.line" fill="none" class="trend-svg-line deny-line" vector-effect="non-scaling-stroke" />
          </template>
          <line v-if="hoveredPrimaryPt" :x1="hoveredPrimaryPt.x" y1="0" :x2="hoveredPrimaryPt.x" :y2="svgH" class="trend-crosshair" vector-effect="non-scaling-stroke" />
        </svg>

        <div class="trend-bar-list">
          <div v-for="(row, idx) in values" :key="row.day" class="trend-column"
               :class="{ 'is-active': hoveredIndex === idx }"
               :style="{ '--bar-delay': `${Math.min(idx * 18, 280)}ms` }"
               :title="`${row.day} · ${events ? '事件' : '放行'} ${row.primary}${events ? '' : ` · 拒绝 ${row.secondary ?? 0} · 其他 ${row.remaining ?? 0}`}`"
               @mouseenter="hoveredIndex = idx">
            <template v-if="chartMode === 'bar'">
              <span v-if="row.primary" class="trend-bar main-bar" :style="{ height: scale(row.primary) }"></span>
              <span v-if="row.secondary" class="trend-bar deny-bar" :style="{ height: scale(row.secondary) }"></span>
              <span v-if="row.remaining" class="trend-bar other-bar" :style="{ height: scale(row.remaining) }"></span>
            </template>
          </div>
        </div>

        <span
          v-if="chartMode === 'area' && hoveredPrimaryPt"
          class="trend-point main-point"
          :style="{ left: `${(hoveredPrimaryPt.x / svgW) * 100}%`, top: `${(hoveredPrimaryPt.y / svgH) * 100}%` }"
        ></span>
        <span
          v-if="chartMode === 'area' && !events && hoveredSecondaryPt && (hoveredRow?.secondary ?? 0) > 0"
          class="trend-point deny-point"
          :style="{ left: `${(hoveredSecondaryPt.x / svgW) * 100}%`, top: `${(hoveredSecondaryPt.y / svgH) * 100}%` }"
        ></span>

        <div v-if="hoveredRow && hasData" class="trend-tooltip" :style="tooltipStyle" role="presentation">
          <strong>{{ hoveredRow.day }}</strong>
          <div v-if="events" class="trend-tooltip-rows">
            <span><i class="tip-dot tip-event"></i>已上报 <b>{{ hoveredRow.primary.toLocaleString('zh-CN') }}</b></span>
          </div>
          <div v-else class="trend-tooltip-rows">
            <span><i class="tip-dot tip-allow"></i>放行 <b>{{ hoveredRow.primary.toLocaleString('zh-CN') }}</b></span>
            <span><i class="tip-dot tip-deny"></i>拒绝 <b>{{ (hoveredRow.secondary ?? 0).toLocaleString('zh-CN') }}</b></span>
            <span><i class="tip-dot tip-other"></i>其他 <b>{{ (hoveredRow.remaining ?? 0).toLocaleString('zh-CN') }}</b></span>
          </div>
        </div>
      </div>
      <div v-if="values.length" class="trend-dates" :class="{ 'dense-dates': values.length > 10 }" aria-hidden="true" :style="{ '--days': values.length }">
        <span v-for="(row, index) in values" :key="row.day" :class="{ 'edge-start': index === 0, 'edge-end': index === values.length - 1 }">{{ tickIndices.has(index) ? row.day.slice(5).replace('-', '/') : '' }}</span>
      </div>
      <p v-if="!hasData" class="trend-empty">{{ empty }}</p>
    </div>
  </div>
</template>

<style scoped>
.trend-wrap {
  position: relative;
  display: grid;
}
.trend-mode-switch {
  display: inline-flex;
  justify-self: end;
  margin-top: 8px;
  gap: 2px;
  padding: 2px;
  border: 1px solid var(--card-border);
  border-radius: 999px;
  background: color-mix(in srgb, var(--surface-subtle) 82%, transparent);
}
.trend-mode-switch button {
  min-height: 26px;
  border: 0;
  border-radius: 999px;
  padding: 2px 10px;
  background: transparent;
  color: var(--secondary);
  font: inherit;
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  transition: background-color 150ms var(--ease-apple), color 150ms var(--ease-apple);
}
.trend-mode-switch button[aria-pressed="true"] {
  background: var(--surface-elevated);
  color: var(--ink);
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.22);
}
.trend-svg {
  grid-area: 1 / 1;
  width: 100%;
  height: 100%;
  overflow: visible;
  pointer-events: none;
}
.tg-main-stop { stop-color: var(--posture-allow); }
.event-plot .tg-main-stop { stop-color: var(--posture-events); }
.tg-deny-stop { stop-color: var(--posture-deny); }
.trend-svg-line {
  stroke-width: 2;
  stroke-linecap: round;
  stroke-linejoin: round;
}
.main-line {
  stroke: var(--posture-allow);
  filter: drop-shadow(0 2px 6px color-mix(in srgb, var(--posture-allow) 42%, transparent));
}
.event-plot .main-line {
  stroke: var(--posture-events);
  filter: drop-shadow(0 2px 6px color-mix(in srgb, var(--posture-events) 42%, transparent));
}
.deny-line {
  stroke: var(--posture-deny);
}
.trend-crosshair {
  stroke: color-mix(in srgb, var(--accent) 52%, var(--line));
  stroke-width: 1;
  stroke-dasharray: 3 3;
}
.trend-point {
  position: absolute;
  width: 9px;
  height: 9px;
  border-radius: 50%;
  border: 2px solid var(--surface-solid);
  transform: translate(-50%, -50%);
  pointer-events: none;
  z-index: 3;
}
.main-point {
  background: var(--posture-allow);
  box-shadow: 0 0 0 4px color-mix(in srgb, var(--posture-allow) 24%, transparent);
}
.event-plot .main-point {
  background: var(--posture-events);
  box-shadow: 0 0 0 4px color-mix(in srgb, var(--posture-events) 24%, transparent);
}
.deny-point {
  background: var(--posture-deny);
  box-shadow: 0 0 0 4px color-mix(in srgb, var(--posture-deny) 24%, transparent);
}
.trend-plot.mode-area .trend-column.is-active {
  background: transparent;
}
.trend-plot {
  --plot-height: 148px;
  display: grid;
  position: relative;
  grid-template-columns: minmax(22px, max-content) minmax(0, 1fr);
  grid-template-rows: var(--plot-height) auto;
  column-gap: 12px;
  row-gap: 9px;
  min-width: 0;
  margin: 12px 0 0;
  color: var(--secondary);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
.trend-scale, .trend-grid {
  display: flex;
  flex-direction: column;
  justify-content: space-between;
}
.trend-scale { align-items: end; margin-block: -5px; line-height: 10px; opacity: 0.85; }
.trend-graphic { position: relative; display: grid; grid-template-columns: minmax(0, 1fr); }
.trend-grid, .trend-bar-list { grid-area: 1 / 1; min-width: 0; }
.trend-grid span { width: 100%; border-block-start: 1px dashed color-mix(in srgb, var(--line) 82%, transparent); }
.trend-grid span:last-child { border-block-start-style: solid; border-color: var(--line-strong); }
.trend-bar-list { display: flex; align-items: stretch; gap: 2px; }
.trend-column {
  display: flex;
  flex: 1 1 0;
  flex-direction: column-reverse;
  align-items: center;
  gap: 2px;
  min-width: 0;
  padding-inline: 1px;
  border-radius: 6px;
  transition: opacity 160ms var(--ease-apple), background-color 160ms var(--ease-apple);
}
.trend-plot.has-hover .trend-column:not(.is-active) {
  opacity: 0.48;
}
.trend-column.is-active {
  background: color-mix(in srgb, var(--accent-soft) 55%, transparent);
}
@keyframes trend-bar-rise {
  from { transform: scaleY(0); opacity: 0.2; }
  to { transform: scaleY(1); opacity: 1; }
}
.trend-bar {
  flex: 0 1 auto;
  width: min(74%, 24px);
  min-height: 3px;
  border-radius: 4px;
  transform-origin: bottom center;
  animation: trend-bar-rise 420ms var(--ease-apple) var(--bar-delay, 0ms) both;
  transition: filter 160ms var(--ease-apple), transform 160ms var(--ease-apple);
}
.trend-column.is-active .trend-bar {
  filter: brightness(1.12);
}
.main-bar {
  background: linear-gradient(180deg, var(--teal), var(--posture-allow));
  box-shadow: 0 2px 10px -2px color-mix(in srgb, var(--posture-allow) 45%, transparent);
}
.event-plot .main-bar {
  background: linear-gradient(180deg, #7ee8fa, var(--posture-events));
  box-shadow: 0 2px 10px -2px color-mix(in srgb, var(--posture-events) 45%, transparent);
}
.other-bar {
  background: linear-gradient(180deg, #d8c8ff, var(--posture-other));
}
.deny-bar {
  background: linear-gradient(180deg, #ff8a80, var(--posture-deny));
  box-shadow: 0 2px 10px -2px color-mix(in srgb, var(--posture-deny) 45%, transparent);
}
.trend-tooltip {
  position: absolute;
  top: 4px;
  transform: translateX(-50%);
  z-index: 4;
  pointer-events: none;
  padding: 8px 12px;
  border: 1px solid var(--line-strong);
  border-radius: 12px;
  background: color-mix(in srgb, var(--surface-solid) 90%, transparent);
  backdrop-filter: blur(20px) saturate(185%);
  -webkit-backdrop-filter: blur(20px) saturate(185%);
  box-shadow: 0 12px 30px -8px rgba(0, 6, 18, 0.45), var(--card-specular);
  color: var(--ink);
  white-space: nowrap;
  transition: left 140ms var(--ease-apple);
}
.trend-tooltip strong {
  display: block;
  margin-bottom: 4px;
  font-size: 12px;
  color: var(--secondary);
  font-weight: 600;
}
.trend-tooltip-rows {
  display: flex;
  gap: 10px;
  font-size: 12px;
}
.trend-tooltip-rows span {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
.trend-tooltip-rows b {
  font-weight: 700;
}
.tip-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
}
.tip-allow { background: var(--posture-allow); }
.tip-deny { background: var(--posture-deny); }
.tip-other { background: var(--posture-other); }
.tip-event { background: var(--posture-events); }
.trend-dates {
  grid-column: 2;
  display: grid;
  grid-template-columns: repeat(var(--days), minmax(0, 1fr));
  justify-items: center;
}
.trend-dates span { white-space: nowrap; }
.dense-dates .edge-start { justify-self: start; }
.dense-dates .edge-end { justify-self: end; }
.trend-empty {
  position: absolute;
  inset: 0 0 auto 28px;
  padding: 8px 14px;
  margin: calc(var(--plot-height) / 2 - 19px) auto 0;
  width: fit-content;
  max-width: calc(100% - 28px);
  text-align: center;
  border: 1px solid var(--card-border);
  border-radius: 999px;
  background: color-mix(in srgb, var(--surface-solid) 86%, transparent);
  backdrop-filter: blur(14px);
  color: var(--secondary);
  font-size: 12px;
  box-shadow: var(--card-shadow);
}
@media (prefers-reduced-motion: reduce) {
  .trend-bar { animation: none; }
  .trend-tooltip { transition: none; }
}
@media (forced-colors: active) {
  .trend-bar { border: 1px solid CanvasText; }
  .main-bar { forced-color-adjust: none; background: LinkText; }
  .deny-bar { border-style: dashed; }
  .other-bar { border-style: dotted; }
}
</style>

<style>
:root[data-theme="light"] .trend-wrap .trend-mode-switch button[aria-pressed="true"] {
  background: #ffffff;
  color: var(--accent);
  box-shadow: 0 1px 3px rgba(15, 23, 42, 0.1);
}

:root[data-theme="light"] .trend-wrap .event-plot .main-bar {
  background: linear-gradient(180deg, #0ea5e9, var(--posture-events));
  box-shadow: 0 2px 8px -2px color-mix(in srgb, var(--posture-events) 30%, transparent);
}

:root[data-theme="light"] .trend-wrap .other-bar {
  background: linear-gradient(180deg, #8b5cf6, var(--posture-other));
}

:root[data-theme="light"] .trend-wrap .deny-bar {
  background: linear-gradient(180deg, #f43f5e, var(--posture-deny));
  box-shadow: 0 2px 8px -2px color-mix(in srgb, var(--posture-deny) 30%, transparent);
}

:root[data-theme="light"] .trend-wrap .trend-tooltip {
  background: rgba(255, 255, 255, 0.96);
  border-color: rgba(15, 34, 68, 0.14);
  box-shadow: 0 12px 28px -8px rgba(15, 23, 42, 0.18), inset 0 1px 0 rgba(255, 255, 255, 0.98);
}
</style>
