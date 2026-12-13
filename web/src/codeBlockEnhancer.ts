import { showToast } from './toast'

/**
 * Progressive macOS Terminal-style one-click copy button enhancer for `<pre>` code/command blocks.
 * Attaches a non-intrusive floating frosted copy pill inside `<pre>` blocks in `.main-content`
 * and announces copy status via the Apple Dynamic Island toast system.
 */
export function attachCodeBlockCopy(): () => void {
  if (typeof window === 'undefined' || typeof document === 'undefined') return () => {}

  function enhancePre(pre: HTMLPreElement) {
    if (pre.dataset.copyMounted === 'true' && pre.querySelector(':scope > .apple-code-copy')) return
    if (!pre.closest('.main-content, dialog.app-dialog')) return
    const existingBtn = pre.querySelector(':scope > .apple-code-copy')
    const rawPreview = (pre.textContent ?? '').trim()
    if (!rawPreview || rawPreview.length < 8) return

    pre.dataset.copyEnhanced = 'true'
    pre.dataset.copyMounted = 'true'
    pre.classList.add('apple-code-block')
    if (existingBtn) return

    const btn = document.createElement('button')
    btn.type = 'button'
    btn.className = 'apple-code-copy'
    btn.setAttribute('aria-label', '复制代码内容')
    btn.textContent = '复制'

    let resetTimer = 0
    btn.addEventListener('click', async event => {
      event.preventDefault()
      event.stopPropagation()
      const codeEl = pre.querySelector('code')
      let raw = ''
      if (codeEl) {
        raw = (codeEl.textContent ?? '').trim()
      } else {
        const clone = pre.cloneNode(true) as HTMLElement
        clone.querySelectorAll('.apple-code-copy').forEach(el => el.remove())
        raw = (clone.textContent ?? '').trim()
      }
      if (!raw) return
      try {
        await navigator.clipboard.writeText(raw)
        btn.textContent = '已复制 ✓'
        btn.dataset.copied = 'true'
        showToast({ title: '已复制到剪贴板', tone: 'success', duration: 2000 })
      } catch {
        showToast({ title: '浏览器限制了自动复制，请手动选中复制', tone: 'warning', duration: 2600 })
      }
      if (resetTimer) window.clearTimeout(resetTimer)
      resetTimer = window.setTimeout(() => {
        btn.textContent = '复制'
        delete btn.dataset.copied
        resetTimer = 0
      }, 1800)
    })

    pre.appendChild(btn)
  }

  function enhanceInlineCode(code: HTMLElement) {
    if (code.dataset.copyable === 'true') return
    if (code.closest('pre, a, button, summary, [role="button"], [aria-hidden="true"]')) return
    if (!code.closest('.main-content, dialog.app-dialog')) return
    const text = code.textContent?.trim() ?? ''
    if (text.length < 16 || text.length > 260 || /\s{2,}/.test(text)) return
    code.dataset.copyable = 'true'
    code.tabIndex = 0
    code.setAttribute('role', 'button')
    if (!code.title) code.title = '复制到剪贴板'
  }

  function scan(root: ParentNode) {
    root.querySelectorAll<HTMLPreElement>('.main-content pre, dialog.app-dialog pre').forEach(enhancePre)
    root.querySelectorAll<HTMLElement>('.main-content code, dialog.app-dialog code').forEach(enhanceInlineCode)
  }

  async function onDocumentClick(event: MouseEvent) {
    if (event.defaultPrevented || event.button !== 0) return
    if (window.getSelection()?.toString()) return
    const target = event.target instanceof Element ? event.target.closest<HTMLElement>('code[data-copyable="true"]') : null
    if (!target) return
    const raw = target.textContent?.trim() ?? ''
    if (!raw) return
    try {
      await navigator.clipboard.writeText(raw)
      target.dataset.copied = 'true'
      showToast({ title: '已复制到剪贴板', tone: 'success', duration: 2000 })
      window.setTimeout(() => { delete target.dataset.copied }, 1200)
    } catch {
      showToast({ title: '浏览器限制了自动复制，请手动选中复制', tone: 'warning', duration: 2400 })
    }
  }

  const observer = new MutationObserver(mutations => {
    for (const mutation of mutations) {
      if (mutation.target instanceof HTMLPreElement) {
        enhancePre(mutation.target)
      }
      for (const node of Array.from(mutation.addedNodes)) {
        if (!(node instanceof Element)) continue
        if (node instanceof HTMLPreElement) enhancePre(node)
        else {
          node.querySelectorAll<HTMLPreElement>('pre').forEach(enhancePre)
          if (node.tagName === 'CODE') enhanceInlineCode(node as HTMLElement)
          else node.querySelectorAll<HTMLElement>('code').forEach(enhanceInlineCode)
        }
      }
    }
  })

  scan(document)
  observer.observe(document.body, { childList: true, subtree: true })
  function copyWithKeyboard(event: KeyboardEvent) {
    if (event.defaultPrevented || event.repeat || !['Enter', ' '].includes(event.key)) return
    if (!(event.target instanceof HTMLElement) || !event.target.matches('code[data-copyable="true"]')) return
    event.preventDefault()
    event.target.click()
  }
  document.addEventListener('click', onDocumentClick)
  document.addEventListener('keydown', copyWithKeyboard)

  return () => {
    observer.disconnect()
    document.removeEventListener('click', onDocumentClick)
    document.removeEventListener('keydown', copyWithKeyboard)
  }
}
