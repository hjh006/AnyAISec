/**
 * Global Apple Sequoia / visionOS Frosted-Glass Popover Select Enhancer.
 *
 * Progressively upgrades every single-select `<select:not([multiple],[size])>`
 * across the entire application — including filter bars, forms, pagination, and
 * modal `<dialog>` top-layer sheets — without wrapping or mutating the Vue DOM.
 *
 * Preserves 100% of Vue `v-model`, `@change`, `<label for>`, `:disabled`,
 * form validation, ARIA listbox semantics (`aria-expanded`, `aria-controls`,
 * `aria-activedescendant`), and keyboard navigation (`Space`, `Enter`,
 * `ArrowUp/Down`, `PageUp/Down`, `Home`, `End`, `Escape`, `Tab`, and
 * typeahead / built-in instant search with match counter for long lists).
 */

interface SelectEntry {
  kind: 'group' | 'option'
  label: string
  groupLabel?: string
  optionIndex?: number
  disabled?: boolean
  selected?: boolean
  placeholder?: boolean
}

const SINGLE_SELECT_SELECTOR = 'select:not([multiple]):not([size])'
const SEARCH_THRESHOLD = 8
const POPOVER_ID = 'apple-select-popover'
const LISTBOX_ID = 'apple-select-popover-listbox'

function isPlaceholderOption(opt: HTMLOptionElement | null | undefined): boolean {
  if (!opt) return false
  if (opt.value !== '') return false
  const text = (opt.textContent ?? opt.label ?? '').trim()
  return opt.disabled || /^(请选择|选择|暂未选择|未选择|暂无)/.test(text)
}

function syncSelectPlaceholderState(select: HTMLSelectElement) {
  const selected = select.options[select.selectedIndex]
  if (isPlaceholderOption(selected)) {
    select.setAttribute('data-apple-select-placeholder', 'true')
  } else {
    select.removeAttribute('data-apple-select-placeholder')
  }
}

function isEnhanceableSelect(target: EventTarget | null): HTMLSelectElement | null {
  if (!(target instanceof HTMLSelectElement)) return null
  if (target.multiple || target.size > 1) return null
  if (target.dataset.nativeSelect === 'true') return null
  if (window.matchMedia('(forced-colors: active)').matches) return null
  return target
}

function splitOptionText(text: string): { primary: string; secondary: string } {
  const trimmed = text.trim()
  for (const sep of [' · ', ' — ']) {
    const idx = trimmed.indexOf(sep)
    if (idx > 0 && idx < trimmed.length - sep.length) {
      return {
        primary: trimmed.slice(0, idx),
        secondary: trimmed.slice(idx + sep.length),
      }
    }
  }
  return { primary: trimmed, secondary: '' }
}

function resolveSelectLabel(select: HTMLSelectElement): string {
  const explicit = select.getAttribute('aria-label')?.trim()
  if (explicit) return explicit
  const firstLabel = select.labels?.[0]
  if (firstLabel) {
    const clone = firstLabel.cloneNode(true) as HTMLElement
    clone.querySelectorAll('select, input, textarea, small').forEach(el => el.remove())
    const labelText = clone.textContent?.replace(/\s+/g, ' ').trim()
    if (labelText) return labelText
  }
  return '下拉选项'
}

function appendHighlighted(target: HTMLElement, text: string, words: readonly string[]) {
  if (!words.length || !text) {
    target.textContent = text
    return
  }
  const lower = text.toLocaleLowerCase()
  const ranges: [number, number][] = []
  for (const word of words) {
    if (!word) continue
    let pos = 0
    while (pos < lower.length) {
      const idx = lower.indexOf(word, pos)
      if (idx < 0) break
      ranges.push([idx, idx + word.length])
      pos = idx + word.length
    }
  }
  if (!ranges.length) {
    target.textContent = text
    return
  }
  ranges.sort((a, b) => a[0] - b[0] || b[1] - a[1])
  const merged: [number, number][] = []
  for (const [start, end] of ranges) {
    const prev = merged.at(-1)
    if (prev && start <= prev[1]) prev[1] = Math.max(prev[1], end)
    else merged.push([start, end])
  }
  let cursor = 0
  for (const [start, end] of merged) {
    if (start > cursor) target.appendChild(document.createTextNode(text.slice(cursor, start)))
    const mark = document.createElement('mark')
    mark.className = 'apple-select-match'
    mark.textContent = text.slice(start, end)
    target.appendChild(mark)
    cursor = end
  }
  if (cursor < text.length) target.appendChild(document.createTextNode(text.slice(cursor)))
}

function collectEntries(select: HTMLSelectElement): SelectEntry[] {
  const entries: SelectEntry[] = []
  let optionIndex = 0
  for (const child of Array.from(select.children)) {
    if (child instanceof HTMLOptGroupElement) {
      if (child.hidden) {
        optionIndex += child.children.length
        continue
      }
      entries.push({ kind: 'group', label: child.label, disabled: child.disabled })
      for (const opt of Array.from(child.children)) {
        if (opt instanceof HTMLOptionElement) {
          const idx = optionIndex++
          if (!opt.hidden) {
            entries.push({
              kind: 'option',
              label: opt.textContent ?? opt.label ?? '',
              groupLabel: child.label,
              optionIndex: idx,
              disabled: child.disabled || opt.disabled,
              selected: opt.selected,
              placeholder: isPlaceholderOption(opt),
            })
          }
        }
      }
    } else if (child instanceof HTMLOptionElement) {
      const idx = optionIndex++
      if (!child.hidden) {
        entries.push({
          kind: 'option',
          label: child.textContent ?? child.label ?? '',
          optionIndex: idx,
          disabled: child.disabled,
          selected: child.selected,
          placeholder: isPlaceholderOption(child),
        })
      }
    }
  }
  return entries
}

export function attachAppleSelects(): () => void {
  if (typeof window === 'undefined' || typeof document === 'undefined') return () => {}

  const popover = document.createElement('div')
  popover.id = POPOVER_ID
  popover.className = 'apple-select-popover'
  popover.setAttribute('role', 'region')
  popover.setAttribute('aria-label', '下拉选项面板')
  popover.setAttribute('tabindex', '-1')
  const supportsPopover = typeof HTMLElement.prototype.showPopover === 'function'
  if (supportsPopover) {
    popover.setAttribute('popover', 'manual')
  }

  const searchWrap = document.createElement('div')
  searchWrap.className = 'apple-select-search'

  const searchField = document.createElement('div')
  searchField.className = 'apple-select-search-field'

  const searchInput = document.createElement('input')
  searchInput.type = 'text'
  searchInput.inputMode = 'search'
  searchInput.className = 'apple-select-search-input'
  searchInput.placeholder = '筛选选项…'
  searchInput.autocomplete = 'off'
  searchInput.spellcheck = false
  searchInput.setAttribute('role', 'combobox')
  searchInput.setAttribute('aria-autocomplete', 'list')
  searchInput.setAttribute('aria-expanded', 'false')
  searchInput.setAttribute('aria-label', '筛选下拉选项')
  searchInput.setAttribute('aria-controls', LISTBOX_ID)

  const searchCount = document.createElement('span')
  searchCount.className = 'apple-select-count'
  searchCount.setAttribute('aria-live', 'polite')

  const clearBtn = document.createElement('button')
  clearBtn.type = 'button'
  clearBtn.className = 'apple-select-clear'
  clearBtn.setAttribute('aria-label', '清除筛选词')
  clearBtn.hidden = true
  clearBtn.textContent = '×'

  searchField.appendChild(searchInput)
  searchField.appendChild(searchCount)
  searchField.appendChild(clearBtn)
  searchWrap.appendChild(searchField)

  const listWrap = document.createElement('div')
  listWrap.className = 'apple-select-list-wrap'

  const listEl = document.createElement('div')
  listEl.id = LISTBOX_ID
  listEl.className = 'apple-select-list'
  listEl.setAttribute('role', 'listbox')
  listEl.setAttribute('aria-label', '下拉选项')

  const emptyEl = document.createElement('div')
  emptyEl.className = 'apple-select-empty'
  emptyEl.setAttribute('role', 'status')
  emptyEl.hidden = true
  emptyEl.textContent = '无匹配选项'

  listWrap.appendChild(listEl)
  listWrap.appendChild(emptyEl)

  const footerEl = document.createElement('div')
  footerEl.className = 'apple-select-footer'
  footerEl.setAttribute('aria-hidden', 'true')
  footerEl.innerHTML = '<span><kbd>↑</kbd><kbd>↓</kbd> 移动</span><span><kbd>↵</kbd> 选择</span><span><kbd>Esc</kbd> 关闭</span>'

  popover.appendChild(searchWrap)
  popover.appendChild(listWrap)
  popover.appendChild(footerEl)

  let activeSelect: HTMLSelectElement | null = null
  let allEntries: SelectEntry[] = []
  let totalOptionCount = 0
  let optionButtons: HTMLButtonElement[] = []
  let activeButtonIndex = -1
  let openRaf = 0
  let openGeneration = 0
  let closeTimer = 0
  let typeahead = ''
  let typeaheadTimer = 0
  let suppressClickSelect: HTMLSelectElement | null = null
  let suppressClickTimer = 0
  let selectObserver: MutationObserver | null = null

  function disconnectSelectObserver() {
    if (selectObserver) {
      selectObserver.disconnect()
      selectObserver = null
    }
  }

  function syncListScrollCue() {
    if (!activeSelect) return
    const canUp = listEl.scrollTop > 4
    const canDown = listEl.scrollTop + listEl.clientHeight < listEl.scrollHeight - 4
    if (canUp) listWrap.setAttribute('data-can-scroll-up', 'true')
    else listWrap.removeAttribute('data-can-scroll-up')
    if (canDown) listWrap.setAttribute('data-can-scroll-down', 'true')
    else listWrap.removeAttribute('data-can-scroll-down')
  }

  function mountPopoverFor(select: HTMLSelectElement) {
    const host = select.closest('dialog[open]') ?? document.body
    if (popover.parentElement !== host) {
      host.appendChild(popover)
    }
  }

  function syncActiveDescendant(btn: HTMLButtonElement | null) {
    if (!activeSelect) return
    if (btn?.id) {
      activeSelect.setAttribute('aria-activedescendant', btn.id)
      searchInput.setAttribute('aria-activedescendant', btn.id)
    } else {
      activeSelect.removeAttribute('aria-activedescendant')
      searchInput.setAttribute('aria-expanded', 'false')
    searchInput.removeAttribute('aria-activedescendant')
    }
  }

  function setHighlighted(index: number, scroll = true) {
    if (!optionButtons.length) {
      activeButtonIndex = -1
      syncActiveDescendant(null)
      return
    }
    const clamped = Math.max(0, Math.min(optionButtons.length - 1, index))
    if (activeButtonIndex >= 0 && optionButtons[activeButtonIndex]) {
      optionButtons[activeButtonIndex].removeAttribute('data-highlighted')
    }
    activeButtonIndex = clamped
    const current = optionButtons[activeButtonIndex]
    if (current) {
      current.setAttribute('data-highlighted', 'true')
      syncActiveDescendant(current)
      if (scroll) {
        current.scrollIntoView({ block: 'nearest' })
        syncListScrollCue()
      }
    }
  }

  function moveHighlight(step: number) {
    if (!optionButtons.length) return
    if (activeButtonIndex < 0) {
      highlightEdge(step >= 0 ? 'first' : 'last')
      return
    }
    const dir = step >= 0 ? 1 : -1
    const jump = Math.abs(step)
    let idx = activeButtonIndex
    let remaining = jump
    for (let i = 0; i < optionButtons.length * jump; i++) {
      idx = (idx + dir + optionButtons.length) % optionButtons.length
      if (!optionButtons[idx].disabled) {
        remaining--
        if (remaining <= 0) {
          setHighlighted(idx)
          return
        }
      }
    }
  }

  function highlightEdge(direction: 'first' | 'last') {
    if (!optionButtons.length) return
    const indices = optionButtons.map((_, i) => i)
    if (direction === 'last') indices.reverse()
    for (const idx of indices) {
      if (!optionButtons[idx].disabled) {
        setHighlighted(idx)
        return
      }
    }
  }

  function renderOptions(query = '') {
    const q = query.trim().toLocaleLowerCase()
    const words = q ? q.split(/\s+/).filter(Boolean) : []
    listEl.replaceChildren()
    optionButtons = []
    activeButtonIndex = -1

    let currentGroupLabel: string | undefined
    let currentGroupEl: HTMLDivElement | null = null
    let renderedCount = 0
    let selectedButtonIdx = -1

    const fragment = document.createDocumentFragment()

    for (const entry of allEntries) {
      if (entry.kind === 'group') {
        continue
      }
      if (words.length) {
        const hay = entry.label.toLocaleLowerCase()
        if (!words.every(word => hay.includes(word))) continue
      }

      const btn = document.createElement('button')
      btn.type = 'button'
      btn.id = `${LISTBOX_ID}-opt-${entry.optionIndex ?? renderedCount}`
      btn.className = 'apple-select-option'
      btn.setAttribute('role', 'option')
      btn.setAttribute('aria-selected', entry.selected ? 'true' : 'false')
      btn.dataset.optionIndex = String(entry.optionIndex ?? -1)
      btn.title = entry.label.trim()
      btn.disabled = Boolean(entry.disabled)
      if (entry.placeholder) {
        btn.setAttribute('data-placeholder-option', 'true')
      }
      if (entry.selected) {
        btn.setAttribute('data-selected', 'true')
        selectedButtonIdx = optionButtons.length
      }

      const { primary, secondary } = splitOptionText(entry.label)
      const textWrap = document.createElement('span')
      textWrap.className = 'apple-select-option-text'

      const primarySpan = document.createElement('span')
      primarySpan.className = 'apple-select-option-primary'
      appendHighlighted(primarySpan, primary, words)
      textWrap.appendChild(primarySpan)

      if (secondary) {
        const secondarySpan = document.createElement('span')
        secondarySpan.className = 'apple-select-option-secondary'
        appendHighlighted(secondarySpan, secondary, words)
        textWrap.appendChild(secondarySpan)
      }

      const checkSpan = document.createElement('span')
      checkSpan.className = 'apple-select-option-check'
      checkSpan.setAttribute('aria-hidden', 'true')

      btn.appendChild(textWrap)
      btn.appendChild(checkSpan)

      const buttonIdx = optionButtons.length
      btn.addEventListener('pointerenter', () => {
        if (!btn.disabled) setHighlighted(buttonIdx, false)
      })
      btn.addEventListener('mousedown', event => {
        // Keep focus cleanly controlled and prevent premature blur dismissal
        event.preventDefault()
      })
      btn.addEventListener('click', event => {
        event.preventDefault()
        event.stopPropagation()
        if (!btn.disabled && entry.optionIndex !== undefined) {
          commitSelection(entry.optionIndex)
        }
      })

      optionButtons.push(btn)
      if (entry.groupLabel !== undefined) {
        if (!currentGroupEl || currentGroupLabel !== entry.groupLabel) {
          const groupWrap = document.createElement('div')
          groupWrap.className = 'apple-select-group-wrap'
          groupWrap.setAttribute('role', 'group')
          groupWrap.setAttribute('aria-label', entry.groupLabel || '选项分组')

          const groupEl = document.createElement('div')
          groupEl.className = 'apple-select-group'
          groupEl.setAttribute('aria-hidden', 'true')
          groupEl.textContent = entry.groupLabel

          groupWrap.appendChild(groupEl)
          fragment.appendChild(groupWrap)
          currentGroupEl = groupWrap
          currentGroupLabel = entry.groupLabel
        }
        currentGroupEl.appendChild(btn)
      } else {
        currentGroupEl = null
        currentGroupLabel = undefined
        fragment.appendChild(btn)
      }
      renderedCount++
    }

    const hasOptions = renderedCount > 0
    listEl.hidden = !hasOptions
    emptyEl.hidden = hasOptions
    if (!hasOptions) {
      emptyEl.textContent = q ? `未找到匹配“${query.trim()}”的选项` : '暂无可选项目'
    } else {
      listEl.appendChild(fragment)
    }

    searchInput.setAttribute('aria-expanded', hasOptions ? 'true' : 'false')
    clearBtn.hidden = !query.length
    searchCount.textContent = q
      ? `${renderedCount}/${totalOptionCount}`
      : `${totalOptionCount} 项`

    if (selectedButtonIdx >= 0 && !optionButtons[selectedButtonIdx]?.disabled) {
      setHighlighted(selectedButtonIdx, true)
    } else if (optionButtons.length) {
      highlightEdge('first')
    } else {
      syncActiveDescendant(null)
    }

    window.requestAnimationFrame(syncListScrollCue)
  }

  function positionPopover(select: HTMLSelectElement) {
    const rect = select.getBoundingClientRect()
    const gap = 6
    const margin = 12
    const vw = window.innerWidth
    const vh = window.innerHeight

    const isCompact = rect.width < 110
    const minWidth = isCompact && searchWrap.hidden ? Math.max(rect.width, 114) : Math.max(rect.width, 216)
    const maxWidth = Math.min(460, vw - margin * 2)
    popover.style.minWidth = `${Math.min(minWidth, maxWidth)}px`
    popover.style.maxWidth = `${maxWidth}px`

    // Measure natural popover dimensions
    const popRect = popover.getBoundingClientRect()
    const popWidth = Math.min(Math.max(popRect.width, minWidth), maxWidth)
    const chromeHeight = (searchWrap.hidden ? 0 : 48) + (footerEl.hidden ? 0 : 32) + 14
    const popHeight = Math.min(popRect.height || 260, Math.min(360, vh * 0.56))

    const spaceBelow = vh - rect.bottom - gap - margin
    const spaceAbove = rect.top - gap - margin
    const openUp = spaceBelow < Math.min(popHeight, 224) && spaceAbove > spaceBelow

    const availableTotal = Math.max(150, Math.min(380, openUp ? spaceAbove : spaceBelow))
    const availableList = Math.max(112, availableTotal - chromeHeight)
    popover.style.setProperty('--apple-select-max-h', `${Math.round(availableList)}px`)

    let left = rect.left
    if (left + popWidth > vw - margin) {
      left = Math.max(margin, rect.right - popWidth)
    }
    if (left < margin) left = margin

    popover.style.left = `${Math.round(left)}px`
    if (openUp) {
      popover.dataset.placement = 'top'
      popover.style.top = 'auto'
      popover.style.bottom = `${Math.round(vh - rect.top + gap)}px`
    } else {
      popover.dataset.placement = 'bottom'
      popover.style.bottom = 'auto'
      popover.style.top = `${Math.round(rect.bottom + gap)}px`
    }
  }

  function commitSelection(optionIndex: number) {
    const select = activeSelect
    if (!select) return
    const previousIndex = select.selectedIndex
    const targetOption = select.options[optionIndex]
    if (!targetOption || targetOption.disabled) return

    select.selectedIndex = optionIndex
    targetOption.selected = true
    syncSelectPlaceholderState(select)
    if (previousIndex !== optionIndex) {
      select.dispatchEvent(new Event('input', { bubbles: true }))
      select.dispatchEvent(new Event('change', { bubbles: true }))
    }
    closePopover(true)
  }

  function hideImmediately() {
    if (openRaf) {
      window.cancelAnimationFrame(openRaf)
      openRaf = 0
    }
    if (closeTimer) {
      window.clearTimeout(closeTimer)
      closeTimer = 0
    }
    popover.removeAttribute('data-open')
    popover.removeAttribute('data-closing')
    popover.removeAttribute('data-fallback-open')
    popover.removeAttribute('aria-hidden')
    listWrap.removeAttribute('data-can-scroll-up')
    listWrap.removeAttribute('data-can-scroll-down')
    if (supportsPopover) {
      try {
        if (popover.matches(':popover-open')) popover.hidePopover()
      } catch {
        // Already closed.
      }
    }
  }

  function closePopover(restoreFocus = false) {
    openGeneration++
    if (openRaf) {
      window.cancelAnimationFrame(openRaf)
      openRaf = 0
    }
    disconnectSelectObserver()
    const prevSelect = activeSelect
    if (prevSelect) {
      prevSelect.removeAttribute('data-apple-select-open')
      prevSelect.removeAttribute('aria-expanded')
      prevSelect.removeAttribute('aria-controls')
      prevSelect.removeAttribute('aria-activedescendant')
    }
    searchInput.setAttribute('aria-expanded', 'false')
    searchInput.removeAttribute('aria-activedescendant')
    activeSelect = null
    typeahead = ''

    if (!popover.hasAttribute('data-open')) {
      hideImmediately()
      if (restoreFocus && prevSelect?.isConnected) {
        prevSelect.focus({ preventScroll: true })
      }
      return
    }

    const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches
    if (reducedMotion) {
      hideImmediately()
    } else {
      popover.removeAttribute('data-open')
      popover.setAttribute('data-closing', 'true')
      popover.setAttribute('aria-hidden', 'true')
      if (closeTimer) window.clearTimeout(closeTimer)
      closeTimer = window.setTimeout(() => {
        closeTimer = 0
        hideImmediately()
      }, 145)
    }

    if (restoreFocus && prevSelect?.isConnected) {
      prevSelect.focus({ preventScroll: true })
    }
  }

  function openPopover(select: HTMLSelectElement) {
    if (select.disabled) return
    const isCurrentlyOpen =
      popover.hasAttribute('data-open') ||
      Boolean(openRaf) ||
      popover.hasAttribute('data-fallback-open') ||
      (supportsPopover && popover.matches(':popover-open'))
    if (activeSelect === select && isCurrentlyOpen) {
      closePopover(true)
      return
    }
    if (activeSelect && activeSelect !== select) {
      disconnectSelectObserver()
      activeSelect.removeAttribute('data-apple-select-open')
      activeSelect.removeAttribute('aria-expanded')
      activeSelect.removeAttribute('aria-controls')
      activeSelect.removeAttribute('aria-activedescendant')
    }

    mountPopoverFor(select)
    openGeneration++
    const currentGeneration = openGeneration
    if (openRaf) {
      window.cancelAnimationFrame(openRaf)
      openRaf = 0
    }
    if (closeTimer) {
      window.clearTimeout(closeTimer)
      closeTimer = 0
    }
    popover.removeAttribute('data-closing')
    popover.removeAttribute('aria-hidden')

    activeSelect = select
    syncSelectPlaceholderState(select)
    const selectLabel = resolveSelectLabel(select)
    select.setAttribute('data-apple-select-open', 'true')
    select.setAttribute('aria-expanded', 'true')
    select.setAttribute('aria-controls', LISTBOX_ID)
    popover.setAttribute('aria-label', `${selectLabel}选项面板`)
    listEl.setAttribute('aria-label', selectLabel)

    allEntries = collectEntries(select)
    totalOptionCount = allEntries.filter(e => e.kind === 'option').length
    const showSearch = totalOptionCount > SEARCH_THRESHOLD
    searchWrap.hidden = !showSearch
    footerEl.hidden = !showSearch
    searchInput.placeholder = showSearch ? `筛选 ${totalOptionCount} 个选项…` : '筛选选项…'
    searchInput.value = ''

    renderOptions('')

    selectObserver = new MutationObserver(() => {
      if (!activeSelect || activeSelect !== select) return
      if (!select.isConnected || select.disabled) {
        closePopover(false)
        return
      }
      allEntries = collectEntries(select)
      totalOptionCount = allEntries.filter(e => e.kind === 'option').length
      const nextShowSearch = totalOptionCount > SEARCH_THRESHOLD
      searchWrap.hidden = !nextShowSearch
      footerEl.hidden = !nextShowSearch
      renderOptions(searchInput.value)
      positionPopover(select)
    })
    selectObserver.observe(select, { childList: true, subtree: true, attributes: true, attributeFilter: ['disabled', 'hidden', 'label'] })

    if (supportsPopover) {
      try {
        if (popover.matches(':popover-open')) popover.hidePopover()
        popover.showPopover()
      } catch {
        popover.setAttribute('data-fallback-open', 'true')
      }
    } else {
      popover.setAttribute('data-fallback-open', 'true')
    }

    positionPopover(select)

    // Trigger CSS spring entrance on next frame
    openRaf = window.requestAnimationFrame(() => {
      openRaf = 0
      if (openGeneration !== currentGeneration || activeSelect !== select) return
      popover.setAttribute('data-open', 'true')
      if (showSearch) {
        searchInput.focus({ preventScroll: true })
      }
      const selectedBtn = optionButtons.find(b => b.hasAttribute('data-selected'))
      selectedBtn?.scrollIntoView({ block: 'nearest' })
      syncListScrollCue()
    })
  }

  listEl.addEventListener('scroll', syncListScrollCue, { passive: true })

  searchField.addEventListener('mousedown', event => {
    const target = event.target
    if (target === searchInput || (target instanceof Node && clearBtn.contains(target))) return
    event.preventDefault()
    searchInput.focus({ preventScroll: true })
  })

  clearBtn.addEventListener('mousedown', event => {
    event.preventDefault()
  })
  clearBtn.addEventListener('click', event => {
    event.preventDefault()
    event.stopPropagation()
    searchInput.value = ''
    renderOptions('')
    if (activeSelect) positionPopover(activeSelect)
    searchInput.focus({ preventScroll: true })
  })

  searchInput.addEventListener('input', () => {
    renderOptions(searchInput.value)
    if (activeSelect) positionPopover(activeSelect)
  })

  searchInput.addEventListener('keydown', event => {
    if (!activeSelect) return
    if (event.key === 'ArrowDown') {
      event.preventDefault()
      moveHighlight(1)
    } else if (event.key === 'ArrowUp') {
      event.preventDefault()
      moveHighlight(-1)
    } else if (event.key === 'PageDown') {
      event.preventDefault()
      moveHighlight(5)
    } else if (event.key === 'PageUp') {
      event.preventDefault()
      moveHighlight(-5)
    } else if (event.key === 'Home' && (!searchInput.value || event.altKey)) {
      event.preventDefault()
      highlightEdge('first')
    } else if (event.key === 'End' && (!searchInput.value || event.altKey)) {
      event.preventDefault()
      highlightEdge('last')
    } else if (event.key === 'Enter') {
      event.preventDefault()
      const btn = optionButtons[activeButtonIndex]
      if (btn && !btn.disabled) {
        const idx = Number(btn.dataset.optionIndex)
        if (Number.isInteger(idx) && idx >= 0) commitSelection(idx)
      }
    } else if (event.key === 'Escape') {
      event.preventDefault()
      event.stopPropagation()
      if (searchInput.value) {
        searchInput.value = ''
        renderOptions('')
      } else {
        closePopover(true)
      }
    } else if (event.key === 'Tab') {
      closePopover(false)
    }
  })

  function onMouseDown(event: MouseEvent) {
    if (event.button !== 0) return
    const target = event.target

    if (target instanceof Node && popover.contains(target)) {
      return
    }

    const select = isEnhanceableSelect(target)
    if (select) {
      if (select.disabled) return
      // Prevent native OS dropdown popup from opening
      event.preventDefault()
      select.focus({ preventScroll: true })
      openPopover(select)
      return
    }

    if (activeSelect) {
      // Allow clicking the associated <label> to toggle cleanly without double-reopen
      if (target instanceof Element) {
        const label = target.closest('label')
        if (label && label.control === activeSelect) {
          event.preventDefault()
          suppressClickSelect = activeSelect
          if (suppressClickTimer) window.clearTimeout(suppressClickTimer)
          suppressClickTimer = window.setTimeout(() => {
            suppressClickSelect = null
            suppressClickTimer = 0
          }, 120)
          closePopover(true)
          return
        }
      }
      closePopover(false)
    }
  }

  function onClick(event: MouseEvent) {
    // Handle programmatic or label-forwarded click when native mouseDown wasn't on the select itself
    const target = event.target
    if (target instanceof Element && target.matches(SINGLE_SELECT_SELECTOR)) {
      const select = isEnhanceableSelect(target)
      if (select && suppressClickSelect === select) {
        event.preventDefault()
        suppressClickSelect = null
        if (suppressClickTimer) {
          window.clearTimeout(suppressClickTimer)
          suppressClickTimer = 0
        }
        return
      }
      if (select && !select.disabled && activeSelect !== select && event.detail === 0) {
        event.preventDefault()
        openPopover(select)
      }
    }
  }

  function onKeyDown(event: KeyboardEvent) {
    if (activeSelect) {
      if (document.activeElement === searchInput) return
      switch (event.key) {
        case 'Escape':
          event.preventDefault()
          event.stopPropagation()
          closePopover(true)
          return
        case 'ArrowDown':
          event.preventDefault()
          moveHighlight(1)
          return
        case 'ArrowUp':
          event.preventDefault()
          moveHighlight(-1)
          return
        case 'PageDown':
          event.preventDefault()
          moveHighlight(5)
          return
        case 'PageUp':
          event.preventDefault()
          moveHighlight(-5)
          return
        case 'Home':
          event.preventDefault()
          highlightEdge('first')
          return
        case 'End':
          event.preventDefault()
          highlightEdge('last')
          return
        case 'Enter':
        case ' ': {
          event.preventDefault()
          const btn = optionButtons[activeButtonIndex]
          if (btn && !btn.disabled) {
            const idx = Number(btn.dataset.optionIndex)
            if (Number.isInteger(idx) && idx >= 0) commitSelection(idx)
          }
          return
        }
        case 'Tab':
          closePopover(false)
          return
        default:
          if (event.key.length === 1 && !event.ctrlKey && !event.metaKey && !event.altKey) {
            typeahead += event.key.toLocaleLowerCase()
            if (typeaheadTimer) window.clearTimeout(typeaheadTimer)
            typeaheadTimer = window.setTimeout(() => { typeahead = '' }, 650)
            const normalizedLabel = (btn: HTMLButtonElement) => (btn.textContent ?? '').trim().toLocaleLowerCase()
            let matchIdx = optionButtons.findIndex(
              btn => !btn.disabled && normalizedLabel(btn).startsWith(typeahead),
            )
            if (matchIdx < 0) {
              matchIdx = optionButtons.findIndex(
                btn => !btn.disabled && normalizedLabel(btn).includes(typeahead),
              )
            }
            if (matchIdx >= 0) {
              event.preventDefault()
              setHighlighted(matchIdx, true)
            }
          }
          return
      }
    }

    const select = isEnhanceableSelect(event.target)
    if (!select || select.disabled) return
    if (
      event.key === ' ' ||
      event.key === 'Enter' ||
      event.key === 'ArrowDown' ||
      event.key === 'ArrowUp'
    ) {
      event.preventDefault()
      openPopover(select)
    }
  }

  function onScroll(event: Event) {
    if (!activeSelect) return
    if (event.target instanceof Node && popover.contains(event.target)) return
    if (!activeSelect.isConnected) {
      closePopover(false)
      return
    }
    const rect = activeSelect.getBoundingClientRect()
    if (rect.bottom < 0 || rect.top > window.innerHeight || rect.width === 0) {
      closePopover(false)
      return
    }
    positionPopover(activeSelect)
  }

  function onResize() {
    if (!activeSelect) return
    if (!activeSelect.isConnected) {
      closePopover(false)
      return
    }
    positionPopover(activeSelect)
  }

  function onHashChange() {
    if (activeSelect) closePopover(false)
    window.requestAnimationFrame(syncAllSelectPlaceholders)
  }

  function onWindowBlur() {
    if (activeSelect) closePopover(false)
  }

  function onDialogClose(event: Event) {
    if (event.target instanceof HTMLDialogElement && activeSelect && event.target.contains(activeSelect)) {
      closePopover(false)
    }
  }

  function onSelectChange(event: Event) {
    const select = isEnhanceableSelect(event.target)
    if (select) syncSelectPlaceholderState(select)
  }

  function syncAllSelectPlaceholders() {
    document.querySelectorAll<HTMLSelectElement>(SINGLE_SELECT_SELECTOR).forEach(syncSelectPlaceholderState)
  }

  let placeholderSyncRaf = 0
  function schedulePlaceholderSync() {
    if (placeholderSyncRaf) return
    placeholderSyncRaf = window.requestAnimationFrame(() => {
      placeholderSyncRaf = 0
      syncAllSelectPlaceholders()
    })
  }

  let domPlaceholderObserver: MutationObserver | null = null
  if (typeof MutationObserver === 'function' && document.body) {
    domPlaceholderObserver = new MutationObserver(mutations => {
      for (const mutation of mutations) {
        if (mutation.target instanceof HTMLSelectElement) {
          schedulePlaceholderSync()
          return
        }
        for (const node of mutation.addedNodes) {
          if (node instanceof HTMLSelectElement || node instanceof HTMLOptionElement || (node instanceof HTMLElement && node.querySelector('select'))) {
            schedulePlaceholderSync()
            return
          }
        }
      }
    })
    domPlaceholderObserver.observe(document.body, { childList: true, subtree: true })
  }

  document.addEventListener('mousedown', onMouseDown, true)
  document.addEventListener('click', onClick, true)
  document.addEventListener('keydown', onKeyDown, true)
  document.addEventListener('change', onSelectChange, true)
  document.addEventListener('close', onDialogClose, true)
  window.addEventListener('scroll', onScroll, true)
  window.addEventListener('resize', onResize, { passive: true })
  window.addEventListener('hashchange', onHashChange)
  window.addEventListener('blur', onWindowBlur)
  schedulePlaceholderSync()

  return () => {
    disconnectSelectObserver()
    if (domPlaceholderObserver) {
      domPlaceholderObserver.disconnect()
      domPlaceholderObserver = null
    }
    if (placeholderSyncRaf) {
      window.cancelAnimationFrame(placeholderSyncRaf)
      placeholderSyncRaf = 0
    }
    if (suppressClickTimer) {
      window.clearTimeout(suppressClickTimer)
      suppressClickTimer = 0
    }
    if (typeaheadTimer) {
      window.clearTimeout(typeaheadTimer)
      typeaheadTimer = 0
    }
    hideImmediately()
    if (popover.isConnected) popover.remove()
    document.removeEventListener('mousedown', onMouseDown, true)
    document.removeEventListener('click', onClick, true)
    document.removeEventListener('keydown', onKeyDown, true)
    document.removeEventListener('change', onSelectChange, true)
    document.removeEventListener('close', onDialogClose, true)
    window.removeEventListener('scroll', onScroll, true)
    window.removeEventListener('resize', onResize)
    window.removeEventListener('hashchange', onHashChange)
    window.removeEventListener('blur', onWindowBlur)
  }
}
