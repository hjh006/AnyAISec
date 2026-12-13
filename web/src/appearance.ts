import { readonly, ref } from 'vue'
import { showToast } from './toast'

type Theme = 'dark' | 'light'

const storageKey = 'scarlet-console-theme'
const theme = ref<Theme>('dark')
export const consoleTheme = readonly(theme)

function applyTheme(value: Theme) {
  theme.value = value
  document.documentElement.dataset.theme = value
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', value === 'light' ? '#edf1f7' : '#060911')
}

export function initializeTheme() {
  let saved: string | null = null
  try {
    saved = window.localStorage.getItem(storageKey)
  } catch {
    // Storage can be unavailable in a restricted browser session.
  }
  applyTheme(saved === 'light' ? 'light' : 'dark')
}

export function toggleTheme() {
  const nextTheme = theme.value === 'dark' ? 'light' : 'dark'
  const doc = document as Document & {
    startViewTransition?: (callback: () => void) => void
  }
  const prefersReduced =
    typeof window !== 'undefined' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches

  if (typeof doc.startViewTransition === 'function' && !prefersReduced) {
    doc.startViewTransition(() => applyTheme(nextTheme))
  } else {
    applyTheme(nextTheme)
  }
  try {
    window.localStorage.setItem(storageKey, nextTheme)
  } catch {
    // The theme is still applied for this session.
  }
  showToast({
    title: nextTheme === 'light' ? '已切换至浅色白瓷外观' : '已切换至深色黑曜石外观',
    tone: 'info',
    duration: 2000,
  })
}
