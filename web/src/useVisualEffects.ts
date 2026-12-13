import { onBeforeUnmount, onMounted, ref, watch, type Ref } from 'vue'

/**
 * Lightweight, GPU-friendly pointer spotlight & subtle VisionOS spatial tilt
 * tracker for Apple/AI glass cards. Sets `--spot-x`, `--spot-y`, and transient
 * `--tilt-rx`/`--tilt-ry` on matching elements via event delegation using a
 * single `requestAnimationFrame` throttle (zero lingering transforms on leave).
 */
const SPOTLIGHT_SELECTOR = [
  '.glass-spotlight',
  '.posture-kpi',
  '.workflow-link',
  '.workspace-row',
  '.gateway-setup-steps a',
  '.ai-gateway-metrics > .panel',
  '.ai-gateway-capabilities > article',
  '.workflow-section',
  '.security-platform-metrics > .panel',
  '.operations-metrics > div',
  '.rw-action-record',
  '.rw-audit-timeline li > button',
  '.scenario-directory a',
  '.scenario-result-list a',
  '.governance-adoption-cards > article',
  '.governance-activity-stages > article',
  '.governance-scene-shortcuts > a',
  '.endpoint-metrics > div',
  '.evidence-path li',
  '.check-status-tile',
  '.api-metric',
  '.host-kpi-card',
  '.host-dl-card',
  '.inventory-release-tile',
  '.flow-request-spine button',
  '.stage-pillar',
  '.scenario-check-counts > div',
  '.ac-metric',
  '.ac-facts > div',
  '.ac-queue-list li',
  '.ac-steps a',
  '.ac-policy-card',
  '.ac-market-kpi',
  '.ac-ref-card',
  '.delivery-kpi',
  '.ops-delivery-card',
  '.quick-intent-pill',
  '.hero-layer-card',
].join(', ')

const TILT_SELECTOR = [
  '.posture-kpi',
  '.workflow-link',
  '.gateway-setup-steps a',
  '.ai-gateway-metrics > .panel',
  '.ai-gateway-capabilities > article',
  '.security-platform-metrics > .panel',
  '.check-status-tile',
  '.host-kpi-card',
  '.host-dl-card',
  '.governance-adoption-cards > article',
  '.governance-activity-stages > article',
  '.governance-scene-shortcuts > a',
  '.api-metric',
  '.stage-pillar',
  '.workbench-metrics > div',
  '.flow-summary > div',
  '.catalog-stats > span',
  '.postgres-counts > div',
  '.runtime-monitor-counts > div',
  '.validation-proof-grid > article',
  '.assessment-workflow > div',
  '.report-counts > div',
  '.training-metrics > div',
  '.task-overview > div',
  '.calibration-metrics > div',
  '.incident-retest-comparison > div',
  '.execution-checkpoints > div',
  '.operations-metrics > div',
  '.endpoint-metrics > div',
  '.quick-intent-pill',
  '.hero-layer-card',
  '.agents-kpi-card',
  '.identity-counts > div',
  '.connection-inputs > article',
  '.workspace-row',
  '.scenario-check-counts > div',
  '.evidence-path li',
  '.ac-metric',
  '.ac-facts > div',
  '.ac-market-kpi',
  '.delivery-kpi',
].join(', ')

export function attachGlobalSpotlight() {
  if (typeof window === 'undefined') return () => {}
  const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)')
  const finePointer = window.matchMedia('(hover: hover) and (pointer: fine)')

  let activeEl: HTMLElement | null = null
  let activeRect: DOMRect | null = null
  let rafId = 0
  let pendingX = 0
  let pendingY = 0
  let pendingTarget: HTMLElement | null = null

  function invalidateRect() {
    activeRect = null
  }

  function releaseElement(el: HTMLElement | null) {
    if (!el) return
    el.removeAttribute('data-spot-active')
    if (el.hasAttribute('data-tilt-active')) {
      el.removeAttribute('data-tilt-active')
      el.style.removeProperty('--tilt-rx')
      el.style.removeProperty('--tilt-ry')
    }
  }

  function flush() {
    rafId = 0
    const target = pendingTarget
    if (!target || !target.isConnected) return
    if (activeEl !== target) {
      releaseElement(activeEl)
      activeEl = target
      activeRect = target.getBoundingClientRect()
      target.setAttribute('data-spot-active', 'true')
    } else if (!activeRect) {
      activeRect = target.getBoundingClientRect()
    }
    const rect = activeRect
    if (!rect || !rect.width || !rect.height) return
    const x = Math.max(0, Math.min(rect.width, pendingX - rect.left))
    const y = Math.max(0, Math.min(rect.height, pendingY - rect.top))
    target.style.setProperty('--spot-x', `${x.toFixed(1)}px`)
    target.style.setProperty('--spot-y', `${y.toFixed(1)}px`)
    if (target.matches(TILT_SELECTOR)) {
      const nx = (x / rect.width) * 2 - 1
      const ny = (y / rect.height) * 2 - 1
      target.style.setProperty('--tilt-rx', `${(-ny * 3.4).toFixed(2)}deg`)
      target.style.setProperty('--tilt-ry', `${(nx * 3.4).toFixed(2)}deg`)
      target.setAttribute('data-tilt-active', 'true')
    }
  }

  function onPointerMove(event: PointerEvent) {
    if (reducedMotion.matches || !finePointer.matches) return
    const node = event.target instanceof Element
      ? event.target.closest<HTMLElement>(SPOTLIGHT_SELECTOR)
      : null
    if (!node) {
      if (activeEl) {
        releaseElement(activeEl)
        activeEl = null
        activeRect = null
      }
      pendingTarget = null
      return
    }
    pendingTarget = node
    pendingX = event.clientX
    pendingY = event.clientY
    if (!rafId) rafId = window.requestAnimationFrame(flush)
  }

  function clearActive() {
    if (rafId) {
      window.cancelAnimationFrame(rafId)
      rafId = 0
    }
    if (activeEl) {
      releaseElement(activeEl)
      activeEl = null
    }
    activeRect = null
    pendingTarget = null
  }

  window.addEventListener('pointermove', onPointerMove, { passive: true })
  window.addEventListener('pointerleave', clearActive, { passive: true })
  window.addEventListener('scroll', invalidateRect, { passive: true, capture: true })
  window.addEventListener('resize', invalidateRect, { passive: true })
  window.addEventListener('blur', clearActive)

  return () => {
    clearActive()
    window.removeEventListener('pointermove', onPointerMove)
    window.removeEventListener('pointerleave', clearActive)
    window.removeEventListener('scroll', invalidateRect, true)
    window.removeEventListener('resize', invalidateRect)
    window.removeEventListener('blur', clearActive)
  }
}

/**
 * Apple macOS / iOS spring-gliding active pill indicator for segmented controls.
 * Uses CSS custom properties + `::before` on the container (zero extra DOM nodes)
 * so Vue patching and `:first-child`/`:last-child` selectors stay 100% untouched.
 */
const SEGMENTED_BAR_SELECTOR = [
  '.posture-period',
  '.lease-tabs',
  '.trend-mode-switch',
  '.capability-tabs',
  '.api-detail-tabs',
  '.runtime-view-tabs',
  '.check-detail-tabs',
  '.scenario-check-task-nav',
  '.scenario-check-tabs',
  '.scenario-task-switcher',
  '.scenario-material-filters',
  '.operations-tabs',
  '.classification-evidence-tabs',
  '.discovery-tabs',
  '.standards-tabs',
  '.postgres-tabs',
  '.catalog-tabs',
  '.operations-control-detail-tabs',
  '.asset-scope-tabs',
  '.activity-kind-tabs',
  '.guide-tabs',
  '.report-tabs',
  '.workspace-tabs',
  '.ac-options',
].join(', ')

const ACTIVE_TAB_SELECTOR = ':scope > :is(a, button):is([aria-pressed="true"], [aria-current="page"], [aria-selected="true"], .active)'

export function attachSegmentedGlider() {
  if (typeof window === 'undefined' || typeof document === 'undefined') return () => {}

  let rafId = 0

  function syncBar(bar: HTMLElement) {
    const active = bar.querySelector<HTMLElement>(ACTIVE_TAB_SELECTOR)
    if (!active) {
      bar.removeAttribute('data-glider-ready')
      bar.removeAttribute('data-glider-animated')
      return
    }
    const barRect = bar.getBoundingClientRect()
    const actRect = active.getBoundingClientRect()
    if (!barRect.width || !actRect.width || !actRect.height) {
      bar.removeAttribute('data-glider-ready')
      return
    }
    const x = actRect.left - barRect.left + bar.scrollLeft - bar.clientLeft
    const y = actRect.top - barRect.top + bar.scrollTop - bar.clientTop
    bar.style.setProperty('--glider-x', `${x.toFixed(1)}px`)
    bar.style.setProperty('--glider-y', `${y.toFixed(1)}px`)
    bar.style.setProperty('--glider-w', `${actRect.width.toFixed(1)}px`)
    bar.style.setProperty('--glider-h', `${actRect.height.toFixed(1)}px`)
    const wasReady = bar.getAttribute('data-glider-ready') === 'true'
    if (!wasReady) {
      bar.setAttribute('data-glider-ready', 'true')
      window.requestAnimationFrame(() => {
        if (bar.isConnected && bar.getAttribute('data-glider-ready') === 'true') {
          bar.setAttribute('data-glider-animated', 'true')
        }
      })
    }
  }

  function syncAll() {
    rafId = 0
    document.querySelectorAll<HTMLElement>(SEGMENTED_BAR_SELECTOR).forEach(syncBar)
  }

  function scheduleSync() {
    if (!rafId) rafId = window.requestAnimationFrame(syncAll)
  }

  const observer = new MutationObserver(scheduleSync)
  if (document.body) {
    observer.observe(document.body, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ['aria-pressed', 'aria-current', 'aria-selected', 'class', 'open'],
    })
  }
  function onTransitionEnd(event: TransitionEvent) {
    if (event.propertyName === 'grid-template-columns' || event.propertyName === 'width') {
      scheduleSync()
    }
  }

  window.addEventListener('resize', scheduleSync, { passive: true })
  window.addEventListener('hashchange', scheduleSync)
  window.addEventListener('transitionend', onTransitionEnd, { passive: true })
  document.fonts?.ready.then(scheduleSync).catch(() => {})
  scheduleSync()

  return () => {
    if (rafId) window.cancelAnimationFrame(rafId)
    observer.disconnect()
    window.removeEventListener('resize', scheduleSync)
    window.removeEventListener('hashchange', scheduleSync)
    window.removeEventListener('transitionend', onTransitionEnd)
  }
}

/**
 * Tactile zero-DOM-node Liquid Glass specular click burst on `.button` controls.
 * Sets `--ripple-x` / `--ripple-y` and transient `data-ripple="active"` for 420ms.
 */
export function attachClickRipple() {
  if (typeof window === 'undefined' || typeof document === 'undefined') return () => {}
  const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)')
  const timers = new WeakMap<HTMLElement, number>()

  function onPointerDown(event: PointerEvent) {
    if (reducedMotion.matches || event.button !== 0) return
    const target = event.target instanceof Element
      ? event.target.closest<HTMLElement>('.button:not(:disabled):not([aria-disabled="true"])')
      : null
    if (!target) return
    const rect = target.getBoundingClientRect()
    if (!rect.width || !rect.height) return
    target.style.setProperty('--ripple-x', `${(event.clientX - rect.left).toFixed(1)}px`)
    target.style.setProperty('--ripple-y', `${(event.clientY - rect.top).toFixed(1)}px`)
    const prev = timers.get(target)
    if (prev) window.clearTimeout(prev)
    target.removeAttribute('data-ripple')
    // Trigger clean CSS restart on rapid successive clicks
    void target.offsetWidth
    target.setAttribute('data-ripple', 'active')
    const id = window.setTimeout(() => {
      target.removeAttribute('data-ripple')
      timers.delete(target)
    }, 430)
    timers.set(target, id)
  }

  document.addEventListener('pointerdown', onPointerDown, { passive: true })
  return () => {
    document.removeEventListener('pointerdown', onPointerDown)
  }
}

/**
 * Smooth Apple-curve animated number transition for live KPI telemetry.
 * Immediately snaps when `prefers-reduced-motion: reduce` is active.
 */
export function useAnimatedNumber(source: Ref<number>, duration = 420) {
  const display = ref(source.value)
  let rafId = 0

  function animateTo(target: number) {
    if (rafId) window.cancelAnimationFrame(rafId)
    if (
      typeof window === 'undefined' ||
      window.matchMedia('(prefers-reduced-motion: reduce)').matches ||
      !Number.isFinite(target)
    ) {
      display.value = target
      return
    }
    const startValue = display.value
    const delta = target - startValue
    if (delta === 0) return
    const startTime = performance.now()
    const step = (now: number) => {
      const progress = Math.min(1, (now - startTime) / duration)
      // Apple ease-out quintic deceleration
      const eased = 1 - Math.pow(1 - progress, 4)
      display.value = Math.round(startValue + delta * eased)
      if (progress < 1) {
        rafId = window.requestAnimationFrame(step)
      } else {
        display.value = target
        rafId = 0
      }
    }
    rafId = window.requestAnimationFrame(step)
  }

  watch(source, value => animateTo(value), { immediate: true })
  onMounted(() => animateTo(source.value))
  onBeforeUnmount(() => {
    if (rafId) window.cancelAnimationFrame(rafId)
  })

  return display
}

/**
 * Tracks horizontal overflow on scrollable data tables and updates
 * `data-scroll-left` / `data-scroll-right` attributes so subtle Apple edge
 * shadow affordances reveal off-screen columns with zero extra DOM nodes.
 */
const SCROLL_SELECTOR = '.table-scroll, .api-table-frame, .rw-comparison-scroll, .asset-table-scroll, .ac-scroll, .workspace-tabs'

export function attachTableScrollAffordance() {
  if (typeof window === 'undefined' || typeof document === 'undefined') return () => {}

  let rafId = 0
  const observed = new WeakSet<HTMLElement>()
  const selected = new WeakMap<HTMLElement, {item: HTMLElement; width: number}>()

  function reveal(nav: HTMLElement, item: HTMLElement) {
    const bounds = nav.getBoundingClientRect()
    const tab = item.getBoundingClientRect()
    if (tab.left < bounds.left + 20) nav.scrollLeft -= bounds.left - tab.left + 24
    else if (tab.right > bounds.right - 20) nav.scrollLeft += tab.right - bounds.right + 24
  }

  function syncEl(el: HTMLElement) {
    if (el.classList.contains('workspace-tabs')) {
      const active = el.querySelector<HTMLElement>(ACTIVE_TAB_SELECTOR)
      const last = selected.get(el)
      if (active && (last?.item !== active || last.width !== el.clientWidth)) {
        selected.set(el, {item: active, width: el.clientWidth})
        reveal(el, active)
      }
    }
    const canLeft = el.scrollLeft > 4
    const canRight = el.scrollLeft + el.clientWidth < el.scrollWidth - 4
    if (canLeft) el.setAttribute('data-scroll-left', 'true')
    else el.removeAttribute('data-scroll-left')
    if (canRight) el.setAttribute('data-scroll-right', 'true')
    else el.removeAttribute('data-scroll-right')
  }

  const resizeObserver = typeof ResizeObserver === 'function'
    ? new ResizeObserver(entries => {
        for (const entry of entries) {
          if (entry.target instanceof HTMLElement) syncEl(entry.target)
        }
      })
    : null

  function scanAll() {
    rafId = 0
    document.querySelectorAll<HTMLElement>(SCROLL_SELECTOR).forEach(el => {
      if (resizeObserver && !observed.has(el)) {
        observed.add(el)
        resizeObserver.observe(el)
      }
      syncEl(el)
    })
  }

  function scheduleScan() {
    if (!rafId) rafId = window.requestAnimationFrame(scanAll)
  }

  function onScroll(event: Event) {
    const target = event.target
    if (target instanceof HTMLElement && target.matches(SCROLL_SELECTOR)) {
      syncEl(target)
    }
  }

  const mutationObserver = new MutationObserver(scheduleScan)
  if (document.body) {
    mutationObserver.observe(document.body, { childList: true, subtree: true,
      attributes: true, attributeFilter: ['aria-selected', 'aria-current', 'aria-pressed'] })
  }

  function onTabKey(event: KeyboardEvent) {
    if (event.defaultPrevented || event.altKey || event.metaKey || event.ctrlKey || event.shiftKey) return
    if (!(event.target instanceof HTMLElement) || !event.target.matches('.workspace-tabs > :is(button, a)')) return
    const bar = event.target.parentElement!
    const tabs = Array.from(bar.querySelectorAll<HTMLElement>(':scope > :is(a[href],button:enabled)'))
    const index = tabs.indexOf(event.target)
    const next = event.key === 'Home' ? 0 : event.key === 'End' ? tabs.length - 1 :
      event.key === 'ArrowLeft' ? index - 1 : event.key === 'ArrowRight' ? index + 1 : -1
    if (!tabs[next]) return
    event.preventDefault()
    tabs[next].focus({preventScroll: true})
    reveal(bar, tabs[next])
  }

  document.addEventListener('keydown', onTabKey)
  document.addEventListener('scroll', onScroll, { passive: true, capture: true })
  window.addEventListener('resize', scheduleScan, { passive: true })
  window.addEventListener('hashchange', scheduleScan)
  scheduleScan()

  return () => {
    if (rafId) window.cancelAnimationFrame(rafId)
    mutationObserver.disconnect()
    resizeObserver?.disconnect()
    document.removeEventListener('keydown', onTabKey)
    document.removeEventListener('scroll', onScroll, true)
    window.removeEventListener('resize', scheduleScan)
    window.removeEventListener('hashchange', scheduleScan)
  }
}
