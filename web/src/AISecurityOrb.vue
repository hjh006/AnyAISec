<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'

const pillars = [
  { label: '运行时策略拦截', detail: '模型输入输出与流式 strict_hold 校验', tone: 'blue' },
  { label: '知识检索 ACL 授权', detail: '主体租约与来源文档权限实时核对', tone: 'teal' },
  { label: 'Agent / MCP 独立审批', detail: '高影响工具动作签名绑定与独立复核', tone: 'violet' },
  { label: 'AI 运行回执与审计', detail: '客户侧执行证据与审计链逐项追溯', tone: 'coral' },
] as const

const coreRef = ref<HTMLElement | null>(null)
let cleanupParallax: (() => void) | undefined

onMounted(() => {
  const core = coreRef.value
  const host = core?.closest<HTMLElement>('.login-layout')
  if (!core || !host) return
  const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)')
  const finePointer = window.matchMedia('(hover: hover) and (pointer: fine)')

  let rafId = 0
  let targetX = 0
  let targetY = 0
  let curX = 0
  let curY = 0
  let hostRect: DOMRect | null = null

  function refreshHostRect() {
    hostRect = host ? host.getBoundingClientRect() : null
  }

  function animate() {
    curX += (targetX - curX) * 0.11
    curY += (targetY - curY) * 0.11
    if (core) {
      core.style.setProperty('--core-rx', `${curY.toFixed(2)}deg`)
      core.style.setProperty('--core-ry', `${curX.toFixed(2)}deg`)
    }
    if (Math.abs(targetX - curX) > 0.04 || Math.abs(targetY - curY) > 0.04) {
      rafId = window.requestAnimationFrame(animate)
    } else {
      rafId = 0
    }
  }

  function onEnter() {
    refreshHostRect()
  }

  function onMove(event: PointerEvent) {
    if (reducedMotion.matches || !finePointer.matches) return
    if (!hostRect) refreshHostRect()
    if (!hostRect || !hostRect.width || !hostRect.height) return
    const nx = ((event.clientX - hostRect.left) / hostRect.width) * 2 - 1
    const ny = ((event.clientY - hostRect.top) / hostRect.height) * 2 - 1
    targetX = nx * 13
    targetY = -ny * 10
    if (!rafId) rafId = window.requestAnimationFrame(animate)
  }

  function onLeave() {
    targetX = 0
    targetY = 0
    if (!rafId) rafId = window.requestAnimationFrame(animate)
  }

  host.addEventListener('pointerenter', onEnter, { passive: true })
  host.addEventListener('pointermove', onMove, { passive: true })
  host.addEventListener('pointerleave', onLeave, { passive: true })
  window.addEventListener('resize', refreshHostRect, { passive: true })

  cleanupParallax = () => {
    if (rafId) window.cancelAnimationFrame(rafId)
    host.removeEventListener('pointerenter', onEnter)
    host.removeEventListener('pointermove', onMove)
    host.removeEventListener('pointerleave', onLeave)
    window.removeEventListener('resize', refreshHostRect)
  }
})

onBeforeUnmount(() => cleanupParallax?.())
</script>

<template>
  <div class="security-stage" aria-hidden="true">
    <div class="stage-visual">
      <div class="stage-aura"></div>
      <div ref="coreRef" class="holo-core">
        <!-- Spinning Volumetric Conic Energy Corona -->
        <div class="holo-corona"></div>

        <!-- 3D Multi-Axis Orbital Gyroscope Rings -->
        <div class="gyro-ring gyro-ring-1">
          <span class="gyro-track"><i class="gyro-node gyro-node-cyan"></i></span>
        </div>
        <div class="gyro-ring gyro-ring-2">
          <span class="gyro-track"><i class="gyro-node gyro-node-violet"></i></span>
        </div>
        <div class="gyro-ring gyro-ring-3">
          <span class="gyro-track"><i class="gyro-node gyro-node-scarlet"></i></span>
        </div>

        <!-- Precision SVG Holographic Shield & Laser Scanner -->
        <svg class="stage-radar" viewBox="0 0 360 360" fill="none">
          <defs>
            <linearGradient id="sp-ring-grad" x1="0" y1="0" x2="360" y2="360" gradientUnits="userSpaceOnUse">
              <stop offset="0%" stop-color="#38bdf8" stop-opacity="0.92" />
              <stop offset="48%" stop-color="#0a84ff" stop-opacity="0.72" />
              <stop offset="100%" stop-color="#c084fc" stop-opacity="0.9" />
            </linearGradient>
            <linearGradient id="sp-sweep-grad" x1="180" y1="180" x2="180" y2="24" gradientUnits="userSpaceOnUse">
              <stop offset="0%" stop-color="#38bdf8" stop-opacity="0" />
              <stop offset="100%" stop-color="#38bdf8" stop-opacity="0.46" />
            </linearGradient>
            <radialGradient id="sp-core-grad" cx="50%" cy="50%" r="50%">
              <stop offset="0%" stop-color="#38bdf8" stop-opacity="0.44" />
              <stop offset="52%" stop-color="#0a84ff" stop-opacity="0.22" />
              <stop offset="100%" stop-color="#0a84ff" stop-opacity="0" />
            </radialGradient>
            <linearGradient id="sp-shield-grad" x1="150" y1="142" x2="210" y2="220" gradientUnits="userSpaceOnUse">
              <stop offset="0%" stop-color="#38bdf8" stop-opacity="0.34" />
              <stop offset="55%" stop-color="#0a84ff" stop-opacity="0.2" />
              <stop offset="100%" stop-color="#c084fc" stop-opacity="0.32" />
            </linearGradient>
            <clipPath id="sp-shield-clip">
              <path d="M180 138 L214 152 V180 C214 203 199 219 180 227 C161 219 146 203 146 180 V152 Z" />
            </clipPath>
          </defs>

          <!-- Outer Precision Telemetry Arcs -->
          <circle cx="180" cy="180" r="154" stroke="url(#sp-ring-grad)" stroke-width="1.2" stroke-dasharray="2 8" opacity="0.75" />
          <circle cx="180" cy="180" r="124" stroke="url(#sp-ring-grad)" stroke-width="1" stroke-dasharray="28 10 6 10" opacity="0.56" />
          <circle cx="180" cy="180" r="88" stroke="url(#sp-ring-grad)" stroke-width="1.2" opacity="0.55" />
          <circle cx="180" cy="180" r="56" fill="url(#sp-core-grad)" stroke="url(#sp-ring-grad)" stroke-width="1.4" opacity="0.95" />

          <!-- Dual Expanding Holographic Sonar Shockwaves -->
          <circle class="orb-pulse-wave" cx="180" cy="180" r="56" stroke="#38bdf8" stroke-width="1.5" />
          <circle class="orb-pulse-wave orb-pulse-wave-delayed" cx="180" cy="180" r="56" stroke="#c084fc" stroke-width="1.3" />

          <!-- Rotating High-Energy Radar Sweep -->
          <g class="radar-sweep">
            <path d="M180 180 L180 26 A154 154 0 0 1 289 71 Z" fill="url(#sp-sweep-grad)" />
            <line x1="180" y1="180" x2="180" y2="26" stroke="#7dd3fc" stroke-width="2" opacity="0.92" />
          </g>

          <!-- Orbiting Sentinel Nodes -->
          <g class="radar-orbit-outer">
            <circle cx="180" cy="26" r="4.5" fill="#38bdf8" />
            <circle cx="334" cy="180" r="4" fill="#c084fc" />
            <circle cx="62" cy="280" r="4" fill="#ff586c" />
          </g>
          <g class="radar-orbit-inner">
            <circle cx="304" cy="180" r="3.4" fill="#64b5ff" />
            <circle cx="116" cy="72" r="3.4" fill="#34d399" />
          </g>

          <!-- Holographic Shield Core + Vertical Laser Scan Line -->
          <path class="orb-shield-body" d="M180 138 L214 152 V180 C214 203 199 219 180 227 C161 219 146 203 146 180 V152 Z"
                fill="url(#sp-shield-grad)" stroke="#7dd3fc" stroke-width="2" stroke-linejoin="round" />
          <g clip-path="url(#sp-shield-clip)">
            <rect class="shield-laser-scan" x="142" y="138" width="76" height="14" fill="url(#sp-sweep-grad)" />
          </g>
          <path class="orb-shield-check" d="M167 183 L176.5 192.5 L195.5 171" stroke="#e0f2fe" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round" />
        </svg>

        <!-- Stereoscopic Z-Depth Floating HUD Telemetry Chips -->
        <span class="orb-chip orb-chip-tl"><i></i>AI GUARD</span>
        <span class="orb-chip orb-chip-tr"><i></i>STRICT-HOLD</span>
        <span class="orb-chip orb-chip-bl"><i></i>MCP GUARD</span>
        <span class="orb-chip orb-chip-br"><i></i>RAG ACL</span>
      </div>
    </div>

    <div class="stage-pillars">
      <div v-for="item in pillars" :key="item.label" class="stage-pillar glass-spotlight" :data-tone="item.tone">
        <span class="pillar-dot"></span>
        <div>
          <strong>{{ item.label }}</strong>
          <small>{{ item.detail }}</small>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.security-stage {
  position: relative;
  z-index: 1;
  display: grid;
  gap: clamp(10px, 1.8dvh, 18px);
  align-content: space-between;
  flex: 1 1 auto;
  min-height: 0;
}

.stage-visual {
  position: relative;
  display: grid;
  place-items: center;
  width: clamp(188px, min(28dvh, 252px), 252px);
  height: clamp(188px, min(28dvh, 252px), 252px);
  margin: auto;
  color: var(--ink);
  perspective: 920px;
}

.stage-aura {
  position: absolute;
  inset: -10%;
  border-radius: 50%;
  background:
    radial-gradient(circle at 40% 35%, rgba(56, 189, 248, 0.36), transparent 56%),
    radial-gradient(circle at 68% 65%, rgba(192, 132, 252, 0.28), transparent 58%),
    radial-gradient(circle at 30% 72%, rgba(255, 88, 108, 0.22), transparent 56%);
  filter: blur(26px);
  animation: aura-breathe 6s ease-in-out infinite;
}

.holo-core {
  position: relative;
  width: 100%;
  height: 100%;
  transform-style: preserve-3d;
  transform: rotateX(var(--core-rx, 0deg)) rotateY(var(--core-ry, 0deg));
  will-change: transform;
}

.holo-corona {
  position: absolute;
  inset: 9%;
  border-radius: 50%;
  padding: 2px;
  background: conic-gradient(
    from 0deg,
    rgba(56, 189, 248, 0.85),
    rgba(10, 132, 255, 0.25) 22%,
    rgba(192, 132, 252, 0.88) 48%,
    rgba(255, 88, 108, 0.72) 72%,
    rgba(56, 189, 248, 0.85)
  );
  -webkit-mask: radial-gradient(farthest-side, transparent calc(100% - 2.5px), #000 calc(100% - 1.5px));
  mask: radial-gradient(farthest-side, transparent calc(100% - 2.5px), #000 calc(100% - 1.5px));
  filter: drop-shadow(0 0 12px rgba(56, 189, 248, 0.55));
  animation: radar-spin 8s linear infinite;
}

/* 3D Tilted Orbital Gyroscope Rings */
.gyro-ring {
  position: absolute;
  inset: -4%;
  border-radius: 50%;
  transform-style: preserve-3d;
  pointer-events: none;
}

.gyro-ring-1 { transform: rotateX(68deg) rotateY(-16deg); }
.gyro-ring-2 { transform: rotateX(64deg) rotateY(46deg); inset: -8%; }
.gyro-ring-3 { transform: rotateX(75deg) rotateY(-52deg); inset: 2%; }

.gyro-track {
  position: absolute;
  inset: 0;
  border-radius: 50%;
  border: 1.4px solid rgba(56, 189, 248, 0.44);
  box-shadow: 0 0 16px -4px rgba(56, 189, 248, 0.45), inset 0 0 12px -4px rgba(56, 189, 248, 0.28);
  animation: radar-spin 7.5s linear infinite;
}

.gyro-ring-2 .gyro-track {
  border-color: rgba(192, 132, 252, 0.46);
  box-shadow: 0 0 16px -4px rgba(192, 132, 252, 0.45);
  animation: radar-spin-reverse 10.5s linear infinite;
}

.gyro-ring-3 .gyro-track {
  border-color: rgba(255, 88, 108, 0.38);
  box-shadow: 0 0 14px -4px rgba(255, 88, 108, 0.42);
  animation: radar-spin 13.5s linear infinite;
}

.gyro-node {
  position: absolute;
  top: -4px;
  left: 50%;
  width: 8px;
  height: 8px;
  margin-left: -4px;
  border-radius: 50%;
  background: #ffffff;
}

.gyro-node-cyan {
  box-shadow: 0 0 10px 3px #38bdf8, 0 0 22px 6px rgba(56, 189, 248, 0.72);
}

.gyro-node-violet {
  box-shadow: 0 0 10px 3px #c084fc, 0 0 22px 6px rgba(192, 132, 252, 0.72);
}

.gyro-node-scarlet {
  box-shadow: 0 0 10px 3px #ff586c, 0 0 22px 6px rgba(255, 88, 108, 0.72);
}

.stage-radar {
  position: relative;
  width: 100%;
  height: 100%;
  overflow: visible;
  transform: translateZ(12px);
  filter: drop-shadow(0 0 14px rgba(56, 189, 248, 0.26));
}

@keyframes shield-scan {
  0% { transform: translateY(-14px); opacity: 0.2; }
  50% { opacity: 0.95; }
  100% { transform: translateY(96px); opacity: 0.15; }
}

.shield-laser-scan {
  animation: shield-scan 2.6s ease-in-out infinite;
}

@keyframes orb-chip-float {
  0%, 100% { transform: translateZ(34px) translateY(0); }
  50% { transform: translateZ(34px) translateY(-4px); }
}

.orb-chip {
  position: absolute;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 3.5px 9px;
  border: 1px solid rgba(148, 212, 255, 0.34);
  border-radius: 999px;
  background: color-mix(in srgb, var(--surface-solid) 84%, transparent);
  backdrop-filter: blur(18px) saturate(190%);
  -webkit-backdrop-filter: blur(18px) saturate(190%);
  box-shadow: var(--card-specular), 0 10px 26px -8px rgba(0, 6, 20, 0.62);
  color: var(--ink);
  font-family: var(--font-apple-mono);
  font-size: 12px;
  font-weight: 680;
  letter-spacing: 0.04em;
  white-space: nowrap;
  transform: translateZ(34px);
  animation: orb-chip-float 4.8s ease-in-out infinite;
}

.orb-chip i {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  box-shadow: 0 0 10px 1px currentColor;
}

.orb-chip-tl { top: 8px; left: -34px; animation-delay: 0s; }
.orb-chip-tl i { background: #34d399; color: #34d399; }
.orb-chip-tr { top: 24px; right: -42px; animation-delay: 1.2s; }
.orb-chip-tr i { background: #38bdf8; color: #38bdf8; }
.orb-chip-bl { bottom: 20px; left: -36px; animation-delay: 2.3s; }
.orb-chip-bl i { background: #ff586c; color: #ff586c; }
.orb-chip-br { bottom: 10px; right: -24px; animation-delay: 3.1s; }
.orb-chip-br i { background: #c084fc; color: #c084fc; }

.radar-sweep {
  transform-origin: 180px 180px;
  animation: radar-spin 7.5s linear infinite;
}

.radar-orbit-outer {
  transform-origin: 180px 180px;
  animation: radar-spin 22s linear infinite;
}

.radar-orbit-inner {
  transform-origin: 180px 180px;
  animation: radar-spin-reverse 16s linear infinite;
}

.orb-pulse-wave {
  transform-origin: 180px 180px;
  animation: orb-sonar 3.8s cubic-bezier(0.22, 1, 0.36, 1) infinite;
}

.orb-pulse-wave-delayed {
  animation-delay: 1.9s;
}

@keyframes orb-sonar {
  0% { transform: scale(1); opacity: 0.62; }
  85%, 100% { transform: scale(2.85); opacity: 0; }
}

@keyframes radar-spin {
  to { transform: rotate(360deg); }
}

@keyframes radar-spin-reverse {
  to { transform: rotate(-360deg); }
}

@keyframes aura-breathe {
  0%, 100% { transform: scale(0.94); opacity: 0.78; }
  50% { transform: scale(1.08); opacity: 1; }
}

.stage-pillars {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}

.stage-pillar {
  --pillar-glow: #38bdf8;
  display: flex;
  align-items: flex-start;
  gap: 9px;
  padding: clamp(8px, 1.1dvh, 11px) 12px;
  border: 1px solid var(--card-border);
  border-radius: 13px;
  background:
    radial-gradient(ellipse 80% 90% at 0% 0%, color-mix(in srgb, var(--pillar-glow) 16%, transparent), transparent 70%),
    color-mix(in srgb, var(--surface) 80%, transparent);
  backdrop-filter: blur(18px) saturate(175%);
  -webkit-backdrop-filter: blur(18px) saturate(175%);
  box-shadow: var(--card-specular);
  transition: transform 200ms var(--ease-apple), border-color 180ms var(--ease-apple), box-shadow 200ms var(--ease-apple);
}

.stage-pillar:hover {
  transform: translateY(-2px);
  border-color: color-mix(in srgb, var(--pillar-glow) 44%, var(--card-border));
  box-shadow: var(--card-specular), 0 12px 26px -14px color-mix(in srgb, var(--pillar-glow) 42%, rgba(0, 4, 16, 0.45));
}

.pillar-dot {
  flex: none;
  width: 7.5px;
  height: 7.5px;
  margin-top: 5px;
  border-radius: 50%;
  background: var(--pillar-glow);
  box-shadow: 0 0 12px 1px var(--pillar-glow);
}

.stage-pillar[data-tone="blue"] { --pillar-glow: #409cff; }
.stage-pillar[data-tone="teal"] { --pillar-glow: #38bdf8; }
.stage-pillar[data-tone="violet"] { --pillar-glow: #c084fc; }
.stage-pillar[data-tone="coral"] { --pillar-glow: #ff586c; }

.stage-pillar strong {
  display: block;
  color: var(--ink);
  font-size: 12.5px;
  font-weight: 640;
  line-height: 1.3;
}

.stage-pillar small {
  display: block;
  margin-top: 2px;
  color: var(--secondary);
  font-size: 12px;
  line-height: 1.45;
}

@media (max-width: 860px) {
  .stage-visual { display: none; }
  .stage-pillars { grid-template-columns: minmax(0, 1fr); }
}

@media (prefers-reduced-motion: reduce) {
  .stage-aura, .holo-corona, .gyro-track, .radar-sweep, .radar-orbit-outer, .radar-orbit-inner, .orb-chip, .orb-pulse-wave, .shield-laser-scan {
    animation: none !important;
  }
  .holo-core, .stage-pillar:hover { transform: none !important; }
}
</style>

<style>
:root[data-theme="light"] .security-stage .stage-aura {
  opacity: 0.56;
}

:root[data-theme="light"] .security-stage .stage-radar {
  filter: drop-shadow(0 4px 12px rgba(0, 113, 227, 0.16));
}

:root[data-theme="light"] .security-stage .orb-shield-body {
  fill: rgba(0, 113, 227, 0.88);
  stroke: #0058c6;
}

:root[data-theme="light"] .security-stage .orb-shield-check {
  stroke: #ffffff;
}

:root[data-theme="light"] .security-stage .orb-chip {
  background: rgba(255, 255, 255, 0.95);
  border-color: rgba(0, 113, 227, 0.24);
  box-shadow:
    inset 0 1px 0 rgba(255, 255, 255, 0.98),
    0 10px 24px -8px rgba(15, 23, 42, 0.16),
    0 2px 6px rgba(15, 23, 42, 0.06);
}

:root[data-theme="light"] .security-stage .stage-pillar {
  background:
    radial-gradient(ellipse 80% 90% at 0% 0%, color-mix(in srgb, var(--pillar-glow) 11%, transparent), transparent 70%),
    rgba(255, 255, 255, 0.92);
  border-color: rgba(15, 23, 42, 0.11);
  box-shadow:
    inset 0 1px 0 rgba(255, 255, 255, 0.98),
    0 8px 20px -12px rgba(15, 36, 78, 0.15);
}
</style>
