import { readonly, ref } from 'vue'

export type ToastTone = 'info' | 'success' | 'warning' | 'error'

export interface ToastItem {
  id: number
  title: string
  detail?: string
  tone: ToastTone
  duration: number
}

const items = ref<ToastItem[]>([])
let nextId = 1
const timers = new Map<number, number>()

export const toasts = readonly(items)

export function dismissToast(id: number) {
  const timer = timers.get(id)
  if (timer) {
    window.clearTimeout(timer)
    timers.delete(id)
  }
  items.value = items.value.filter(item => item.id !== id)
}

export function pauseToast(id: number) {
  const timer = timers.get(id)
  if (timer) {
    window.clearTimeout(timer)
    timers.delete(id)
  }
}

export function resumeToast(id: number, remaining = 2200) {
  if (!items.value.some(item => item.id === id)) return
  pauseToast(id)
  timers.set(id, window.setTimeout(() => dismissToast(id), remaining))
}

export function showToast(input: string | { title: string; detail?: string; tone?: ToastTone; duration?: number }) {
  if (typeof window === 'undefined') return 0
  const normalized = typeof input === 'string' ? { title: input } : input
  const tone: ToastTone = normalized.tone ?? 'info'
  const duration = normalized.duration ?? 2800
  const id = nextId++

  // Keep the Dynamic Island stack sleek and concise (max 3 simultaneous pills)
  if (items.value.length >= 3) {
    const oldest = items.value[0]
    if (oldest) dismissToast(oldest.id)
  }

  items.value = [...items.value, { id, title: normalized.title, detail: normalized.detail, tone, duration }]
  if (duration > 0) {
    timers.set(id, window.setTimeout(() => dismissToast(id), duration))
  }
  return id
}
