<script setup lang="ts">
import { computed, useId } from 'vue'

const props = withDefaults(defineProps<{
  value: number
  total: number
  size?: number
  stroke?: number
  tone?: 'blue' | 'teal' | 'violet' | 'good'
}>(), {
  size: 46,
  stroke: 4.5,
  tone: 'blue',
})

const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const radius = computed(() => (props.size - props.stroke) / 2)
const circumference = computed(() => 2 * Math.PI * radius.value)
const ratio = computed(() => {
  if (!props.total || props.total <= 0) return 0
  return Math.max(0, Math.min(1, props.value / props.total))
})
const percent = computed(() => Math.round(ratio.value * 100))
const dashOffset = computed(() => circumference.value * (1 - ratio.value))
</script>

<template>
  <span class="radial-gauge" :data-tone="tone" :style="{ width: `${size}px`, height: `${size}px` }" aria-hidden="true">
    <svg :viewBox="`0 0 ${size} ${size}`" :width="size" :height="size">
      <defs>
        <linearGradient :id="`rg-${uid}`" x1="0%" y1="0%" x2="100%" y2="100%">
          <stop offset="0%" class="rg-stop-start" />
          <stop offset="100%" class="rg-stop-end" />
        </linearGradient>
      </defs>
      <circle
        class="rg-track"
        :cx="size / 2"
        :cy="size / 2"
        :r="radius"
        :stroke-width="stroke"
        fill="none"
      />
      <circle
        class="rg-arc"
        :cx="size / 2"
        :cy="size / 2"
        :r="radius"
        :stroke-width="stroke"
        :stroke="`url(#rg-${uid})`"
        :stroke-dasharray="circumference"
        :stroke-dashoffset="dashOffset"
        stroke-linecap="round"
        fill="none"
      />
    </svg>
    <span class="rg-label">{{ percent }}%</span>
  </span>
</template>

<style scoped>
.radial-gauge {
  position: relative;
  display: inline-grid;
  place-items: center;
  flex: none;
  --rg-a: var(--teal);
  --rg-b: var(--primary);
}
.radial-gauge[data-tone="teal"] { --rg-a: #7ee8fa; --rg-b: var(--teal); }
.radial-gauge[data-tone="violet"] { --rg-a: #d8c8ff; --rg-b: var(--violet); }
.radial-gauge[data-tone="good"] { --rg-a: #6ee7b7; --rg-b: var(--state-good); }

.radial-gauge svg {
  transform: rotate(-90deg);
  overflow: visible;
}
.rg-stop-start { stop-color: var(--rg-a); }
.rg-stop-end { stop-color: var(--rg-b); }
.rg-track {
  stroke: color-mix(in srgb, var(--line-strong) 72%, transparent);
}
.rg-arc {
  filter: drop-shadow(0 0 6px color-mix(in srgb, var(--rg-b) 42%, transparent));
  transition: stroke-dashoffset 680ms var(--ease-apple);
}
.rg-label {
  position: absolute;
  font-size: 12px;
  font-weight: 700;
  letter-spacing: -0.04em;
  font-variant-numeric: tabular-nums;
  color: var(--ink);
}
@media (prefers-reduced-motion: reduce) {
  .rg-arc { transition: none; }
}
</style>

<style>
:root[data-theme="light"] .radial-gauge[data-tone="teal"] { --rg-a: #0ea5e9; }
:root[data-theme="light"] .radial-gauge[data-tone="violet"] { --rg-a: #8b5cf6; }
:root[data-theme="light"] .radial-gauge[data-tone="good"] { --rg-a: #10b981; }
:root[data-theme="light"] .radial-gauge .rg-arc { filter: drop-shadow(0 0 4px color-mix(in srgb, var(--rg-b) 24%, transparent)); }
</style>
