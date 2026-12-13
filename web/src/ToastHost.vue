<script setup lang="ts">
import { dismissToast, pauseToast, resumeToast, toasts } from './toast'
</script>

<template>
  <div class="toast-island-host" aria-live="polite" aria-atomic="false">
    <TransitionGroup name="toast-island">
      <div
        v-for="item in toasts"
        :key="item.id"
        class="toast-capsule"
        :data-tone="item.tone"
        role="status"
        @mouseenter="pauseToast(item.id)"
        @mouseleave="resumeToast(item.id)"
        @click="dismissToast(item.id)"
      >
        <span class="toast-icon" aria-hidden="true">
          <svg v-if="item.tone === 'success'" viewBox="0 0 16 16" fill="none">
            <path d="M3.2 8.4 6.5 11.7 13 4.8" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
          <svg v-else-if="item.tone === 'warning'" viewBox="0 0 16 16" fill="none">
            <path d="M8 4.8v3.6M8 11.4h.01" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
          </svg>
          <svg v-else-if="item.tone === 'error'" viewBox="0 0 16 16" fill="none">
            <path d="M4.5 4.5l7 7M11.5 4.5l-7 7" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" />
          </svg>
          <svg v-else viewBox="0 0 16 16" fill="none">
            <circle cx="8" cy="8" r="2.2" fill="currentColor" />
          </svg>
        </span>
        <span class="toast-copy">
          <strong>{{ item.title }}</strong>
          <small v-if="item.detail">{{ item.detail }}</small>
        </span>
        <span
          v-if="item.duration > 0"
          class="toast-progress"
          :style="{ animationDuration: `${item.duration}ms` }"
          aria-hidden="true"
        ></span>
      </div>
    </TransitionGroup>
  </div>
</template>

<style scoped>
.toast-island-host {
  position: fixed;
  top: 68px;
  left: 50%;
  transform: translateX(-50%);
  z-index: 99980;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  width: min(440px, calc(100vw - 28px));
  pointer-events: none;
}

@media (max-width: 43.99rem) {
  .toast-island-host {
    top: auto;
    bottom: max(18px, env(safe-area-inset-bottom, 18px));
  }
}

.toast-capsule {
  --toast-accent: var(--accent);
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 10px;
  max-width: 100%;
  padding: 9px 15px 10px 11px;
  overflow: hidden;
  border: 1px solid color-mix(in srgb, var(--toast-accent) 28%, var(--line-strong));
  border-radius: 999px;
  background: color-mix(in srgb, var(--surface-solid) 84%, transparent);
  backdrop-filter: blur(28px) saturate(195%);
  -webkit-backdrop-filter: blur(28px) saturate(195%);
  color: var(--ink);
  box-shadow:
    inset 0 1px 0 rgba(255, 255, 255, 0.16),
    0 18px 46px -10px rgba(0, 4, 16, 0.56),
    0 4px 14px rgba(0, 4, 16, 0.24);
  cursor: pointer;
  pointer-events: auto;
  transition: transform 180ms var(--ease-apple), border-color 180ms var(--ease-apple);
}
.toast-capsule:hover {
  transform: scale(1.015);
  border-color: color-mix(in srgb, var(--toast-accent) 52%, var(--line-strong));
}

.toast-capsule[data-tone="success"] { --toast-accent: var(--state-good); }
.toast-capsule[data-tone="warning"] { --toast-accent: var(--state-warn); }
.toast-capsule[data-tone="error"] { --toast-accent: var(--coral); }

.toast-icon {
  flex: none;
  display: inline-grid;
  place-items: center;
  width: 24px;
  height: 24px;
  border-radius: 50%;
  background: color-mix(in srgb, var(--toast-accent) 18%, transparent);
  border: 1px solid color-mix(in srgb, var(--toast-accent) 36%, transparent);
  color: var(--toast-accent);
  box-shadow: 0 0 12px -2px color-mix(in srgb, var(--toast-accent) 44%, transparent);
}

.toast-icon svg {
  width: 13px;
  height: 13px;
}

.toast-copy {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.toast-copy strong {
  font-size: 13px;
  font-weight: 600;
  line-height: 1.35;
  letter-spacing: -0.008em;
}

.toast-copy small {
  margin-top: 1px;
  color: var(--secondary);
  font-size: 12px;
  line-height: 1.4;
}

@keyframes toast-drain {
  from { transform: scaleX(1); }
  to { transform: scaleX(0); }
}

.toast-progress {
  position: absolute;
  inset: auto 18px 0 18px;
  height: 2px;
  border-radius: 999px;
  background: linear-gradient(90deg, transparent, var(--toast-accent), transparent);
  opacity: 0.72;
  transform-origin: left center;
  animation: toast-drain linear forwards;
}

.toast-capsule:hover .toast-progress {
  animation-play-state: paused;
}

.toast-capsule::before {
  content: '';
  position: absolute;
  top: 0;
  inset-inline: 22px;
  height: 1px;
  background: linear-gradient(90deg, transparent, color-mix(in srgb, var(--toast-accent) 85%, #ffffff), transparent);
  opacity: 0.85;
  pointer-events: none;
}

.toast-island-enter-active {
  transition: opacity 220ms var(--ease-apple), transform 340ms cubic-bezier(0.34, 1.48, 0.64, 1);
}

.toast-island-leave-active {
  transition: opacity 200ms var(--ease-apple), transform 220ms var(--ease-apple);
}

.toast-island-enter-from {
  opacity: 0;
  transform: translateY(-12px) scale(0.92);
}

.toast-island-leave-to {
  opacity: 0;
  transform: translateY(-8px) scale(0.94);
}

@media (prefers-reduced-motion: reduce) {
  .toast-capsule:hover { transform: none; }
  .toast-island-enter-active,
  .toast-island-leave-active { transition: opacity 120ms ease; }
  .toast-island-enter-from,
  .toast-island-leave-to { transform: none; }
  .toast-progress { animation: none; display: none; }
}
</style>

<style>
:root[data-theme="light"] .toast-island-host .toast-capsule {
  background: rgba(255, 255, 255, 0.96);
  border-color: rgba(15, 34, 68, 0.14);
  box-shadow:
    inset 0 1px 0 rgba(255, 255, 255, 0.98),
    0 16px 38px -10px rgba(15, 23, 42, 0.18),
    0 4px 12px rgba(15, 23, 42, 0.08);
}

:root[data-theme="light"] .toast-island-host .toast-capsule::before {
  background: linear-gradient(90deg, transparent, color-mix(in srgb, var(--toast-accent) 72%, transparent), transparent);
  opacity: 0.72;
}
</style>
