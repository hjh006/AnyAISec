<script setup lang="ts">
import { computed, useId } from 'vue'

const props = withDefaults(defineProps<{
  values: readonly number[]
  tone?: 'blue' | 'coral' | 'teal' | 'violet'
}>(), {
  tone: 'blue',
})

const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const width = 132
const height = 38
const padX = 4
const padTop = 5
const padBottom = 5

const points = computed(() => {
  const list = props.values.length ? props.values : [0, 0]
  const safe = list.length === 1 ? [list[0], list[0]] : list
  const max = Math.max(...safe)
  const plotW = width - padX * 2
  const plotH = height - padTop - padBottom

  return safe.map((val, idx) => {
    const x = padX + (idx / (safe.length - 1)) * plotW
    const y = max > 0 ? padTop + (1 - val / max) * plotH : height - padBottom
    return { x: Number(x.toFixed(2)), y: Number(y.toFixed(2)), val }
  })
})

const hasSignal = computed(() => props.values.some(v => v > 0))

const linePath = computed(() => {
  const pts = points.value
  if (pts.length < 2) return ''
  let d = `M ${pts[0].x} ${pts[0].y}`
  for (let i = 0; i < pts.length - 1; i++) {
    const curr = pts[i]
    const next = pts[i + 1]
    const midX = ((curr.x + next.x) / 2).toFixed(2)
    const midY = ((curr.y + next.y) / 2).toFixed(2)
    if (i === 0) {
      d += ` L ${midX} ${midY}`
    } else {
      d += ` Q ${curr.x} ${curr.y} ${midX} ${midY}`
    }
  }
  const last = pts[pts.length - 1]
  d += ` L ${last.x} ${last.y}`
  return d
})

const areaPath = computed(() => {
  const pts = points.value
  if (pts.length < 2 || !linePath.value) return ''
  const first = pts[0]
  const last = pts[pts.length - 1]
  const baseY = height - 1
  return `${linePath.value} L ${last.x} ${baseY} L ${first.x} ${baseY} Z`
})

const tip = computed(() => points.value[points.value.length - 1])
</script>

<template>
  <svg
    class="metric-sparkline"
    :data-tone="tone"
    :class="{ 'is-flat': !hasSignal }"
    :viewBox="`0 0 ${width} ${height}`"
    preserveAspectRatio="none"
    aria-hidden="true"
  >
    <defs>
      <linearGradient :id="`spark-fill-${uid}`" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="currentColor" stop-opacity="0.32" />
        <stop offset="100%" stop-color="currentColor" stop-opacity="0.01" />
      </linearGradient>
      <linearGradient :id="`spark-stroke-${uid}`" x1="0" y1="0" x2="1" y2="0">
        <stop offset="0%" stop-color="currentColor" stop-opacity="0.62" />
        <stop offset="65%" stop-color="currentColor" stop-opacity="0.96" />
        <stop offset="100%" stop-color="currentColor" stop-opacity="1" />
      </linearGradient>
    </defs>
    <path v-if="hasSignal" :d="areaPath" :fill="`url(#spark-fill-${uid})`" class="spark-area" />
    <path :d="linePath" fill="none" :stroke="`url(#spark-stroke-${uid})`" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round" class="spark-line" />
    <circle v-if="tip && hasSignal" :cx="tip.x" :cy="tip.y" r="5" fill="currentColor" opacity="0.22" class="spark-halo" />
    <circle v-if="tip" :cx="tip.x" :cy="tip.y" r="2.4" fill="currentColor" class="spark-tip" />
  </svg>
</template>

<style scoped>
.metric-sparkline {
  display: block;
  width: 100%;
  height: 36px;
  overflow: visible;
  color: var(--primary);
}
.metric-sparkline[data-tone="coral"] { color: var(--coral); }
.metric-sparkline[data-tone="teal"] { color: var(--teal); }
.metric-sparkline[data-tone="violet"] { color: var(--violet); }
.metric-sparkline.is-flat { opacity: 0.42; }

.spark-line {
  filter: drop-shadow(0 2px 6px color-mix(in srgb, currentColor 38%, transparent));
}

@keyframes spark-pulse {
  0%, 100% { opacity: 0.16; transform: scale(0.9); }
  50% { opacity: 0.34; transform: scale(1.22); }
}
.spark-halo {
  transform-box: fill-box;
  transform-origin: center;
  animation: spark-pulse 2.4s ease-in-out infinite;
}

@media (prefers-reduced-motion: reduce) {
  .spark-halo { animation: none; }
}
</style>
