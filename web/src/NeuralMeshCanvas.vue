<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'

const props = withDefaults(defineProps<{ density?: 'hero' | 'stage' }>(), { density: 'hero' })
const canvasRef = ref<HTMLCanvasElement | null>(null)

interface Particle {
  x: number
  y: number
  vx: number
  vy: number
  radius: number
  tone: number
  phase: number
  boost: number
}

interface Pulse {
  a: number
  b: number
  t: number
  speed: number
  tone: number
}

interface Shockwave {
  x: number
  y: number
  r: number
  maxR: number
  alpha: number
  tone: number
}

const DARK_PALETTE = [
  'rgba(56, 189, 248,',  // Electric Cyan
  'rgba(10, 132, 255,',  // Apple Sapphire
  'rgba(192, 132, 252,', // Plasma Violet
  'rgba(255, 88, 108,',  // Scarlet Plume Neon
  'rgba(52, 211, 153,',  // Emerald Shield
]

const LIGHT_PALETTE = [
  'rgba(2, 132, 199,',
  'rgba(0, 113, 227,',
  'rgba(124, 58, 237,',
  'rgba(225, 29, 72,',
  'rgba(5, 122, 85,',
]

let rafId = 0
let resizeObserver: ResizeObserver | undefined
let intersectionObserver: IntersectionObserver | undefined
let themeObserver: MutationObserver | undefined
let cleanupListeners: (() => void) | undefined

onMounted(() => {
  const canvas = canvasRef.value
  const host = canvas?.parentElement
  if (!canvas || !host) return
  const ctx = canvas.getContext('2d')
  if (!ctx) return

  const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)')
  let width = 0
  let height = 0
  let dpr = 1
  let isLight = document.documentElement.dataset.theme === 'light'
  let visible = true
  let pointerX = -9999
  let pointerY = -9999
  let pointerActive = false
  let hostRect: DOMRect | null = null
  let waveCount = 0

  function refreshHostRect() {
    hostRect = host ? host.getBoundingClientRect() : null
  }

  const count = props.density === 'stage' ? 76 : 34
  const linkDist = props.density === 'stage' ? 176 : 144
  const pointerDist = props.density === 'stage' ? 235 : 175

  const particles: Particle[] = []
  const pulses: Pulse[] = []
  const shockwaves: Shockwave[] = []

  function seedParticles() {
    particles.length = 0
    pulses.length = 0
    for (let i = 0; i < count; i++) {
      const speed = props.density === 'stage' ? 0.34 : 0.25
      const angle = (i * 2.39996) % (Math.PI * 2)
      particles.push({
        x: Math.random() * Math.max(width, 320),
        y: Math.random() * Math.max(height, 180),
        vx: Math.cos(angle) * (speed * (0.6 + Math.random() * 0.9)),
        vy: Math.sin(angle) * (speed * (0.6 + Math.random() * 0.9)),
        radius: 1.55 + (i % 4) * 0.55,
        tone: i % DARK_PALETTE.length,
        phase: Math.random() * Math.PI * 2,
        boost: 0,
      })
    }
  }

  function resize() {
    if (!canvas || !host) return
    const widthCss = host.clientWidth || host.getBoundingClientRect().width
    const heightCss = host.clientHeight || host.getBoundingClientRect().height
    const nextWidth = Math.max(1, Math.round(widthCss))
    const nextHeight = Math.max(1, Math.round(heightCss))
    if (nextWidth === width && nextHeight === height && particles.length) return
    width = nextWidth
    height = nextHeight
    hostRect = host.getBoundingClientRect()
    dpr = Math.min(window.devicePixelRatio || 1, 2)
    canvas.width = Math.round(width * dpr)
    canvas.height = Math.round(height * dpr)
    if (!particles.length) {
      seedParticles()
    } else {
      for (const p of particles) {
        if (p.x > width) p.x = Math.random() * width
        if (p.y > height) p.y = Math.random() * height
      }
    }
    if (reducedMotion.matches) drawFrame(0, false)
  }

  function spawnShockwave(x: number, y: number) {
    if (shockwaves.length > 4) shockwaves.shift()
    shockwaves.push({
      x,
      y,
      r: 12,
      maxR: props.density === 'stage' ? 320 : 220,
      alpha: isLight ? 0.52 : 0.78,
      tone: waveCount++ % 3,
    })
  }

  function drawFrame(now: number, advance: boolean) {
    if (!ctx || !width || !height) return
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    ctx.clearRect(0, 0, width, height)

    const palette = isLight ? LIGHT_PALETTE : DARK_PALETTE
    const lineScale = isLight ? 0.3 : 0.38
    const nodeAlphaBase = isLight ? 0.74 : 0.84

    if (advance) {
      // Advance shockwaves & energize particles crossed by the wave front
      for (let i = shockwaves.length - 1; i >= 0; i--) {
        const w = shockwaves[i]!
        w.r += 5.4
        w.alpha *= 0.955
        if (w.r >= w.maxR || w.alpha < 0.02) {
          shockwaves.splice(i, 1)
        }
      }

      for (const p of particles) {
        p.x += p.vx
        p.y += p.vy
        p.boost *= 0.93

        // Gentle magnetic cursor pull + luminance excitation
        if (pointerActive) {
          const dx = pointerX - p.x
          const dy = pointerY - p.y
          const d2 = dx * dx + dy * dy
          if (d2 > 144 && d2 < pointerDist * pointerDist) {
            const d = Math.sqrt(d2)
            const pull = (1 - d / pointerDist) * 0.018
            p.x += (dx / d) * pull * 8
            p.y += (dy / d) * pull * 8
            p.boost = Math.max(p.boost, (1 - d / pointerDist) * 0.9)
          }
        }

        // Shockwave ring excitation
        for (const w of shockwaves) {
          const dx = p.x - w.x
          const dy = p.y - w.y
          const d = Math.sqrt(dx * dx + dy * dy)
          if (Math.abs(d - w.r) < 26) {
            p.boost = 1
          }
        }

        if (p.x < -16) p.x = width + 16
        else if (p.x > width + 16) p.x = -16
        if (p.y < -16) p.y = height + 16
        else if (p.y > height + 16) p.y = -16
      }
    }

    // Draw expanding neon sonar shockwaves
    for (const w of shockwaves) {
      const grad = ctx.createRadialGradient(w.x, w.y, Math.max(0, w.r - 18), w.x, w.y, w.r + 4)
      grad.addColorStop(0, `${palette[w.tone]}0)`)
      grad.addColorStop(0.7, `${palette[w.tone]}${(w.alpha * 0.45).toFixed(3)})`)
      grad.addColorStop(1, `${palette[w.tone]}0)`)
      ctx.strokeStyle = `${palette[w.tone]}${w.alpha.toFixed(3)})`
      ctx.lineWidth = 1.6
      ctx.beginPath()
      ctx.arc(w.x, w.y, w.r, 0, Math.PI * 2)
      ctx.stroke()

      ctx.fillStyle = grad
      ctx.beginPath()
      ctx.arc(w.x, w.y, w.r + 4, 0, Math.PI * 2)
      ctx.fill()
    }

    // Draw neural constellation filaments
    for (let i = 0; i < particles.length; i++) {
      const a = particles[i]!
      for (let j = i + 1; j < particles.length; j++) {
        const b = particles[j]!
        const dx = b.x - a.x
        const dy = b.y - a.y
        const distSq = dx * dx + dy * dy
        if (distSq > linkDist * linkDist) continue
        const dist = Math.sqrt(distSq)
        const boost = Math.max(a.boost, b.boost)
        const alpha = (1 - dist / linkDist) * (lineScale + boost * 0.34)
        ctx.lineWidth = 0.9 + boost * 0.8
        ctx.strokeStyle = `${palette[a.tone]}${Math.min(0.95, alpha).toFixed(3)})`
        ctx.beginPath()
        ctx.moveTo(a.x, a.y)
        ctx.lineTo(b.x, b.y)
        ctx.stroke()

        // Launch luminous data-packet comets along active links
        const maxPulses = props.density === 'stage' ? 14 : 5
        if (advance && pulses.length < maxPulses && Math.random() < 0.0032) {
          pulses.push({ a: i, b: j, t: 0, speed: 0.016 + Math.random() * 0.018, tone: a.tone })
        }
      }

      // Interactive cursor energy web
      if (pointerActive) {
        const pdx = pointerX - a.x
        const pdy = pointerY - a.y
        const pDistSq = pdx * pdx + pdy * pdy
        if (pDistSq < pointerDist * pointerDist) {
          const pDist = Math.sqrt(pDistSq)
          const pAlpha = (1 - pDist / pointerDist) * (isLight ? 0.38 : 0.58)
          ctx.lineWidth = 1.15
          ctx.strokeStyle = `${palette[a.tone]}${pAlpha.toFixed(3)})`
          ctx.beginPath()
          ctx.moveTo(a.x, a.y)
          ctx.lineTo(pointerX, pointerY)
          ctx.stroke()
        }
      }
    }

    // Draw luminous pointer energy focal bloom
    if (pointerActive) {
      const pGrad = ctx.createRadialGradient(pointerX, pointerY, 0, pointerX, pointerY, 76)
      pGrad.addColorStop(0, isLight ? 'rgba(0, 113, 227, 0.16)' : 'rgba(56, 189, 248, 0.24)')
      pGrad.addColorStop(0.5, isLight ? 'rgba(124, 58, 237, 0.06)' : 'rgba(192, 132, 252, 0.1)')
      pGrad.addColorStop(1, 'rgba(0, 0, 0, 0)')
      ctx.fillStyle = pGrad
      ctx.beginPath()
      ctx.arc(pointerX, pointerY, 76, 0, Math.PI * 2)
      ctx.fill()
    }

    // Draw signal comet pulses gliding along filaments
    for (let i = pulses.length - 1; i >= 0; i--) {
      const pulse = pulses[i]!
      const a = particles[pulse.a]
      const b = particles[pulse.b]
      if (!a || !b) {
        pulses.splice(i, 1)
        continue
      }
      const dx = b.x - a.x
      const dy = b.y - a.y
      if (dx * dx + dy * dy > linkDist * linkDist * 1.2) {
        pulses.splice(i, 1)
        continue
      }
      const px = a.x + dx * pulse.t
      const py = a.y + dy * pulse.t
      const tailT = Math.max(0, pulse.t - 0.18)
      const tx = a.x + dx * tailT
      const ty = a.y + dy * tailT

      // Comet tail
      const tailGrad = ctx.createLinearGradient(tx, ty, px, py)
      tailGrad.addColorStop(0, `${palette[pulse.tone]}0)`)
      tailGrad.addColorStop(1, `${palette[pulse.tone]}0.92)`)
      ctx.strokeStyle = tailGrad
      ctx.lineWidth = 2.2
      ctx.beginPath()
      ctx.moveTo(tx, ty)
      ctx.lineTo(px, py)
      ctx.stroke()

      // Hot luminous head
      ctx.fillStyle = isLight ? `${palette[pulse.tone]}0.96)` : 'rgba(240, 250, 255, 0.96)'
      ctx.beginPath()
      ctx.arc(px, py, 2.3, 0, Math.PI * 2)
      ctx.fill()

      if (advance) {
        pulse.t += pulse.speed
        if (pulse.t >= 1) pulses.splice(i, 1)
      }
    }

    // Draw glowing multi-halo telemetry nodes
    for (const p of particles) {
      const breathe = 0.78 + 0.22 * Math.sin(now * 0.0022 + p.phase)
      const energy = Math.min(1, nodeAlphaBase * breathe + p.boost * 0.4)
      const r = p.radius * (1 + p.boost * 0.55)

      ctx.fillStyle = `${palette[p.tone]}${(energy * 0.28).toFixed(3)})`
      ctx.beginPath()
      ctx.arc(p.x, p.y, r * 3.8, 0, Math.PI * 2)
      ctx.fill()

      ctx.fillStyle = `${palette[p.tone]}${energy.toFixed(3)})`
      ctx.beginPath()
      ctx.arc(p.x, p.y, r, 0, Math.PI * 2)
      ctx.fill()

      if (!isLight) {
        ctx.fillStyle = `rgba(240, 252, 255, ${(energy * 0.75).toFixed(3)})`
        ctx.beginPath()
        ctx.arc(p.x, p.y, r * 0.45, 0, Math.PI * 2)
        ctx.fill()
      }
    }
  }

  function loop(now: number) {
    rafId = 0
    if (!visible || document.hidden || reducedMotion.matches) return
    drawFrame(now, true)
    rafId = window.requestAnimationFrame(loop)
  }

  function start() {
    if (reducedMotion.matches) {
      drawFrame(0, false)
      return
    }
    if (!rafId && visible && !document.hidden) {
      rafId = window.requestAnimationFrame(loop)
    }
  }

  function stop() {
    if (rafId) {
      window.cancelAnimationFrame(rafId)
      rafId = 0
    }
  }

  function onPointerEnter() {
    refreshHostRect()
  }

  function onPointerMove(event: PointerEvent) {
    if (!hostRect) refreshHostRect()
    if (!hostRect) return
    pointerX = event.clientX - hostRect.left
    pointerY = event.clientY - hostRect.top
    pointerActive = true
  }

  function onPointerDown(event: PointerEvent) {
    if (reducedMotion.matches || event.button !== 0) return
    refreshHostRect()
    if (!hostRect) return
    spawnShockwave(event.clientX - hostRect.left, event.clientY - hostRect.top)
  }

  function onPointerLeave() {
    pointerActive = false
    pointerX = -9999
    pointerY = -9999
  }

  function onViewportScroll() {
    if (pointerActive) refreshHostRect()
    else hostRect = null
  }

  function onVisibilityChange() {
    if (document.hidden) stop()
    else start()
  }

  resize()

  resizeObserver = new ResizeObserver(() => resize())
  resizeObserver.observe(host)

  intersectionObserver = new IntersectionObserver(entries => {
    visible = entries.some(entry => entry.isIntersecting)
    if (visible) start()
    else stop()
  }, { threshold: 0.02 })
  intersectionObserver.observe(host)

  themeObserver = new MutationObserver(() => {
    isLight = document.documentElement.dataset.theme === 'light'
    if (reducedMotion.matches) drawFrame(0, false)
  })
  themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] })

  host.addEventListener('pointerenter', onPointerEnter, { passive: true })
  host.addEventListener('pointermove', onPointerMove, { passive: true })
  host.addEventListener('pointerdown', onPointerDown, { passive: true })
  host.addEventListener('pointerleave', onPointerLeave, { passive: true })
  window.addEventListener('scroll', onViewportScroll, { passive: true })
  document.addEventListener('visibilitychange', onVisibilityChange)

  cleanupListeners = () => {
    stop()
    host.removeEventListener('pointerenter', onPointerEnter)
    host.removeEventListener('pointermove', onPointerMove)
    host.removeEventListener('pointerdown', onPointerDown)
    host.removeEventListener('pointerleave', onPointerLeave)
    window.removeEventListener('scroll', onViewportScroll)
    document.removeEventListener('visibilitychange', onVisibilityChange)
  }

  start()
})

onBeforeUnmount(() => {
  cleanupListeners?.()
  resizeObserver?.disconnect()
  intersectionObserver?.disconnect()
  themeObserver?.disconnect()
})
</script>

<template>
  <canvas ref="canvasRef" class="neural-mesh-canvas" aria-hidden="true"></canvas>
</template>

<style scoped>
.neural-mesh-canvas {
  position: absolute !important;
  inset: 0;
  display: block;
  width: 100%;
  height: 100%;
  pointer-events: none;
  z-index: 0 !important;
  opacity: 0.96;
}
</style>
