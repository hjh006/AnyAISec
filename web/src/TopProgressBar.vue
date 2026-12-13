<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { onNetworkActivity } from './api'

const visible = ref(false)
const progress = ref(0)
let trickleTimer = 0
let hideTimer = 0
let delayTimer = 0
let unsubscribe: (() => void) | undefined

function clearTimers() {
  if (trickleTimer) { window.clearInterval(trickleTimer); trickleTimer = 0 }
  if (hideTimer) { window.clearTimeout(hideTimer); hideTimer = 0 }
  if (delayTimer) { window.clearTimeout(delayTimer); delayTimer = 0 }
}

function handleActivity(inFlight: number) {
  if (inFlight > 0) {
    if (hideTimer) { window.clearTimeout(hideTimer); hideTimer = 0 }
    if (!visible.value && !delayTimer) {
      // Avoid flashing for sub-90ms cached responses
      delayTimer = window.setTimeout(() => {
        delayTimer = 0
        visible.value = true
        progress.value = 18
        if (!trickleTimer) {
          trickleTimer = window.setInterval(() => {
            if (progress.value < 88) {
              progress.value = Math.min(88, progress.value + Math.max(2, (90 - progress.value) * 0.14))
            }
          }, 180)
        }
      }, 90)
    }
  } else {
    if (delayTimer) { window.clearTimeout(delayTimer); delayTimer = 0 }
    if (trickleTimer) { window.clearInterval(trickleTimer); trickleTimer = 0 }
    if (visible.value) {
      progress.value = 100
      hideTimer = window.setTimeout(() => {
        visible.value = false
        progress.value = 0
        hideTimer = 0
      }, 280)
    }
  }
}

onMounted(() => {
  unsubscribe = onNetworkActivity(handleActivity)
})

onBeforeUnmount(() => {
  unsubscribe?.()
  clearTimers()
})
</script>

<template>
  <div class="top-progress-track" :class="{ active: visible }" aria-hidden="true">
    <div class="top-progress-beam" :style="{ transform: `scaleX(${progress / 100})` }"></div>
  </div>
</template>

<style scoped>
.top-progress-track {
  position: fixed;
  top: 0;
  inset-inline: 0;
  height: 2.5px;
  z-index: 99990;
  pointer-events: none;
  opacity: 0;
  transition: opacity 220ms var(--ease-apple);
}

.top-progress-track.active {
  opacity: 1;
}

.top-progress-beam {
  position: relative;
  width: 100%;
  height: 100%;
  transform-origin: left center;
  background: linear-gradient(90deg, #0a84ff 0%, #38bdf8 38%, #c084fc 72%, #ff586c 100%);
  box-shadow: 0 0 16px rgba(56, 189, 248, 0.78), 0 0 6px rgba(10, 132, 255, 0.9);
  transition: transform 220ms var(--ease-apple);
}

.top-progress-beam::after {
  content: '';
  position: absolute;
  right: 0;
  top: -1px;
  width: 48px;
  height: 4.5px;
  border-radius: 999px;
  background: radial-gradient(circle at 85% 50%, #ffffff 0%, #7dd3fc 42%, transparent 100%);
  filter: blur(0.6px);
  box-shadow: 0 0 14px 3px rgba(56, 189, 248, 0.9);
}

@media (prefers-reduced-motion: reduce) {
  .top-progress-beam { transition: none; }
}
</style>

<style>
:root[data-theme="light"] .top-progress-track .top-progress-beam {
  background: linear-gradient(90deg, #0071e3 0%, #0284c7 42%, #7c3aed 78%, #e11d48 100%);
  box-shadow: 0 0 12px rgba(0, 113, 227, 0.48), 0 0 4px rgba(124, 58, 237, 0.42);
}
</style>
