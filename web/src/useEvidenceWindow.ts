import { onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { ApiError, InputError, describeError, request } from './api'
import type { AIDRWindow, EvidenceWindow } from './aidr'

export function useEvidenceWindow<T extends EvidenceWindow>(
  base: string,
  validate: (result: T, windowHours: AIDRWindow) => boolean,
  isInspecting: () => boolean,
  allowRefresh: () => boolean,
  expired: () => void,
  initialHours: AIDRWindow = 24,
) {
  const snapshot = shallowRef<T>()
  const hours = ref<AIDRWindow>(initialHours)
  const error = ref('')
  const loading = ref(false)
  const auto = ref(true)
  let timer = 0
  let inFlight: AbortController | undefined
  let disposed = false
  async function load(windowHours = hours.value) {
    if (disposed || isInspecting()) return
    if (hours.value !== windowHours) {
      hours.value = windowHours
      snapshot.value = undefined
    }
    inFlight?.abort()
    const ctrl = new AbortController()
    inFlight = ctrl
    loading.value = true
    try {
      const result = await request<T>(base + '?hours=' + windowHours, { signal: ctrl.signal, cache: 'no-store' })
      if (ctrl.signal.aborted || isInspecting()) return
      if (!validate(result, windowHours)) throw new InputError('时间范围、证据引用或调查版本不完整，请刷新核对。')
      snapshot.value = result
      error.value = ''

    } catch (cause) {
      if (ctrl.signal.aborted) return
      if (cause instanceof ApiError && cause.status === 401) expired()
      else error.value = describeError(cause)
    } finally {
      if (inFlight === ctrl) loading.value = false
    }
  }
  function tick() {
    if (document.hidden || !auto.value || isInspecting() || loading.value || !allowRefresh()) return
    void load()
  }
  onMounted(() => {
    void load()
    timer = window.setInterval(tick, 30000)
    document.addEventListener('visibilitychange', tick)
  })
  onBeforeUnmount(() => {
    disposed = true
    inFlight?.abort()
    window.clearInterval(timer)
    document.removeEventListener('visibilitychange', tick)
  })
  return { snapshot, hours, error, loading, auto, load, tick }
}
