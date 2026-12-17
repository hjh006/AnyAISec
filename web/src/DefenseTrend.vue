<script setup lang="ts">
import { computed, ref } from 'vue'
import { count, stamp, type DefenseHour } from './ai-defense'

const props = defineProps<{ trend: DefenseHour[]; total: number }>()
const peak = computed(() => Math.max(1, ...props.trend.map(h => h.hits)))
const index = ref(-1)
const last = computed(() => Math.max(0,props.trend.length - 1))
const focus = computed(() => props.trend[index.value])
const spoken = computed(() => {
  const item = focus.value || props.trend[last.value]
  return item ? stamp(item.at).slice(0,-3) + ' 起，命中 ' + count(item.hits) + ' 次，网关阻断 ' + count(item.blocked) + ' 次' : '暂无数据'
})
function point(event: PointerEvent) {
  const rect = (event.currentTarget as SVGSVGElement).getBoundingClientRect()
  if (rect.width <= 0) return
  index.value = Math.min(last.value,Math.max(0,Math.floor((event.clientX - rect.left) / rect.width * props.trend.length)))
}
function leave(event: PointerEvent) {
  if (event.pointerType === 'mouse' && document.activeElement !== event.currentTarget) index.value = -1
}
function keyboard(event: KeyboardEvent) {
  const current = index.value === -1 ? last.value : index.value
  switch (event.key) {
    case 'ArrowRight': case 'ArrowUp': index.value = Math.min(current + 1,last.value); break
    case 'ArrowLeft': case 'ArrowDown': index.value = Math.max(current - 1,0); break
    case 'Home': index.value = 0; break
    case 'End': index.value = last.value; break
    case 'Escape': index.value = -1; break
    default: return
  }
  event.preventDefault()
}
</script>
<template>
  <figure class="ad-plot">
    <figcaption>
      <template v-if="focus">
        <span>{{ stamp(focus.at).slice(0,-3) }} 起</span>
        <b>{{ count(focus.hits) }} 次 · 阻断 {{ count(focus.blocked) }}</b>
      </template>
      <template v-else><span>近 24 小时风险命中</span><b>{{ count(total) }} 次</b></template>
    </figcaption>
    <svg role="slider" tabindex="0" aria-label="按小时查看风险命中与网关阻断" aria-valuemin="0" :aria-valuemax="last"
      :aria-valuenow="index < 0 ? last : index" :aria-valuetext="spoken" viewBox="0 0 312 48" preserveAspectRatio="none"
      @focus="index < 0 && (index = last)" @blur="index = -1" @keydown="keyboard"
      @pointerdown="point" @pointermove="point" @pointerleave="leave" @pointercancel="index = -1">
      <path d="M0 46h312M0 24h312M0 2h312" stroke="var(--line)" stroke-dasharray="3 3"/>
      <g v-for="(h,i) in trend" :key="i" :transform="'translate(' + i*13 + ' 0)'"
         :opacity="!focus || index === i ? 1 : 0.52" aria-hidden="true">
        <rect width="12" height="48" rx="2" :fill="index === i ? 'var(--accent-soft)' : 'transparent'"/>
        <rect width="8" x="2" rx="2" :y="46 - h.hits/peak * 44" :height="h.hits/peak * 44" fill="var(--accent)"/>
        <rect width="8" x="2" rx="2" :y="46 - h.blocked/peak * 44" :height="h.blocked/peak * 44" fill="var(--state-good)"/>
      </g>
    </svg>
    <small><span>24 小时前</span><span>绿色为网关阻断</span><span>现在</span></small>
  </figure>
</template>
