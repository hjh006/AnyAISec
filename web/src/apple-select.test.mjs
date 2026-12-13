import assert from 'node:assert/strict'
import test from 'node:test'
import { attachAppleSelects } from './appleSelect.ts'

class MockNode {
  parentElement = null
  childNodes = []
  _textContent = ''

  get isConnected() {
    let cur = this
    while (cur) {
      if (cur === globalThis.document?.body) return true
      cur = cur.parentElement
    }
    return false
  }

  get textContent() {
    if (this.childNodes.length === 0) return this._textContent
    return this.childNodes.map(c => c.textContent).join('')
  }

  set textContent(val) {
    this.childNodes = []
    this._textContent = val == null ? '' : String(val)
  }

  appendChild(node) {
    if (node instanceof MockDocumentFragment) {
      for (const child of [...node.childNodes]) {
        this.appendChild(child)
      }
      node.childNodes = []
      return node
    }
    if (node.parentElement) {
      const idx = node.parentElement.childNodes.indexOf(node)
      if (idx >= 0) node.parentElement.childNodes.splice(idx, 1)
    }
    node.parentElement = this instanceof MockElement ? this : null
    this.childNodes.push(node)
    return node
  }

  remove() {
    if (!this.parentElement) return
    const idx = this.parentElement.childNodes.indexOf(this)
    if (idx >= 0) this.parentElement.childNodes.splice(idx, 1)
    this.parentElement = null
  }

  contains(target) {
    let cur = target
    while (cur) {
      if (cur === this) return true
      cur = cur.parentElement
    }
    return false
  }
}

class MockTextNode extends MockNode {
  constructor(text) {
    super()
    this._textContent = String(text)
  }
}

class MockDocumentFragment extends MockNode {}

class MockElement extends MockNode {
  tagName
  attrs = new Map()
  dataset = {}
  style = {
    _props: new Map(),
    setProperty(k, v) { this._props.set(k, v) },
  }
  listeners = new Map()
  hidden = false
  disabled = false
  title = ''
  _value = ''
  scrollTop = 0
  clientHeight = 200
  scrollHeight = 200
  _popoverOpen = false

  constructor(tag) {
    super()
    this.tagName = tag.toUpperCase()
  }

  get value() { return this._value }
  set value(v) { this._value = String(v) }

  get id() { return this.attrs.get('id') || '' }
  set id(v) { this.attrs.set('id', String(v)) }

  get className() { return this.attrs.get('class') || '' }
  set className(v) { this.attrs.set('class', String(v)) }

  get children() {
    return this.childNodes.filter(n => n instanceof MockElement)
  }

  setAttribute(name, value) {
    this.attrs.set(name, String(value))
  }

  getAttribute(name) {
    return this.attrs.has(name) ? this.attrs.get(name) : null
  }

  hasAttribute(name) {
    return this.attrs.has(name)
  }

  removeAttribute(name) {
    this.attrs.delete(name)
  }

  replaceChildren(...nodes) {
    for (const c of this.childNodes) c.parentElement = null
    this.childNodes = []
    for (const n of nodes) this.appendChild(n)
  }

  addEventListener(type, fn) {
    if (!this.listeners.has(type)) this.listeners.set(type, [])
    this.listeners.get(type).push(fn)
  }

  removeEventListener(type, fn) {
    const list = this.listeners.get(type)
    if (!list) return
    const idx = list.indexOf(fn)
    if (idx >= 0) list.splice(idx, 1)
  }

  dispatchEvent(event) {
    if (!event.target) {
      Object.defineProperty(event, 'target', { value: this, configurable: true })
    }
    const list = this.listeners.get(event.type) || []
    for (const fn of [...list]) fn(event)
    if (event.bubbles && this.parentElement) {
      this.parentElement.dispatchEvent(event)
    }
    return !event.defaultPrevented
  }

  focus() {
    globalThis.document.activeElement = this
  }

  scrollIntoView() {}

  getBoundingClientRect() {
    return { left: 40, top: 100, right: 260, bottom: 138, width: 220, height: 38 }
  }

  showPopover() {
    this._popoverOpen = true
  }

  hidePopover() {
    this._popoverOpen = false
  }

  matches(selector) {
    if (selector === ':popover-open') return this._popoverOpen
    if (selector === 'select:not([multiple]):not([size])') {
      return this instanceof MockSelectElement && !this.multiple && !(this.size > 1)
    }
    if (selector === 'dialog[open]') {
      return this.tagName === 'DIALOG' && this.hasAttribute('open')
    }
    return false
  }

  closest(selector) {
    let cur = this
    while (cur) {
      if (cur.matches?.(selector)) return cur
      cur = cur.parentElement
    }
    return null
  }

  querySelectorAll(selector) {
    const out = []
    const walk = node => {
      for (const child of node.children || []) {
        if (matchesSimpleSelector(child, selector)) out.push(child)
        walk(child)
      }
    }
    walk(this)
    return out
  }

  querySelector(selector) {
    return this.querySelectorAll(selector)[0] || null
  }
}

function matchesSimpleSelector(el, selector) {
  if (selector === 'select:not([multiple]):not([size])') return el.matches(selector)
  if (selector.startsWith('#')) return el.id === selector.slice(1)
  if (selector.startsWith('.')) return el.className.split(/\s+/).includes(selector.slice(1))
  if (selector === '[role="listbox"]') return el.getAttribute('role') === 'listbox'
  if (selector === '[role="option"]') return el.getAttribute('role') === 'option'
  if (selector === '[role="group"]') return el.getAttribute('role') === 'group'
  if (selector === 'input') return el.tagName === 'INPUT'
  if (selector === '[aria-live]') return el.hasAttribute('aria-live')
  return el.tagName === selector.toUpperCase()
}

class MockOptionElement extends MockElement {
  selected = false
  label = ''
  constructor(value, text, { disabled = false, selected = false } = {}) {
    super('option')
    this.value = value
    this.textContent = text
    this.label = text
    this.disabled = disabled
    this.selected = selected
  }
}

class MockOptGroupElement extends MockElement {
  label = ''
  constructor(label, options) {
    super('optgroup')
    this.label = label
    for (const opt of options) this.appendChild(opt)
  }
}

class MockSelectElement extends MockElement {
  multiple = false
  size = 0
  labels = []
  _selectedIndex = 0

  constructor(label, entries) {
    super('select')
    this.setAttribute('aria-label', label)
    for (const entry of entries) this.appendChild(entry)
    this._syncSelectedFlags()
  }

  get options() {
    const opts = []
    for (const child of this.children) {
      if (child instanceof MockOptGroupElement) {
        opts.push(...child.children.filter(c => c instanceof MockOptionElement))
      } else if (child instanceof MockOptionElement) {
        opts.push(child)
      }
    }
    return opts
  }

  get selectedIndex() {
    return this._selectedIndex
  }

  set selectedIndex(idx) {
    this._selectedIndex = idx
    this._syncSelectedFlags()
  }

  get value() {
    return this.options[this._selectedIndex]?.value ?? ''
  }

  _syncSelectedFlags() {
    this.options.forEach((opt, i) => { opt.selected = i === this._selectedIndex })
  }
}

class MockDialogElement extends MockElement {
  constructor() {
    super('dialog')
  }
}

function setupMockDom() {
  const prev = {
    window: globalThis.window,
    document: globalThis.document,
    Node: globalThis.Node,
    Element: globalThis.Element,
    HTMLElement: globalThis.HTMLElement,
    HTMLSelectElement: globalThis.HTMLSelectElement,
    HTMLOptionElement: globalThis.HTMLOptionElement,
    HTMLOptGroupElement: globalThis.HTMLOptGroupElement,
    HTMLDialogElement: globalThis.HTMLDialogElement,
    MutationObserver: globalThis.MutationObserver,
  }

  const docListeners = new Map()
  const winListeners = new Map()
  const body = new MockElement('body')
  let nextRafId = 1
  const rafQueue = new Map()
  let nextTimerId = 1
  const pendingTimers = new Map()
  let deferTimers = false

  const document = {
    body,
    activeElement: null,
    createElement(tag) { return new MockElement(tag) },
    createTextNode(text) { return new MockTextNode(text) },
    createDocumentFragment() { return new MockDocumentFragment() },
    getElementById(id) { return body.querySelector(`#${id}`) },
    querySelectorAll(sel) { return body.querySelectorAll(sel) },
    querySelector(sel) { return body.querySelector(sel) },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, [])
      docListeners.get(type).push(fn)
    },
    removeEventListener(type, fn) {
      const list = docListeners.get(type)
      if (!list) return
      const idx = list.indexOf(fn)
      if (idx >= 0) list.splice(idx, 1)
    },
    dispatchEvent(event) {
      const list = docListeners.get(event.type) || []
      for (const fn of [...list]) fn(event)
    },
  }

  const window = {
    innerWidth: 1440,
    innerHeight: 900,
    matchMedia: () => ({ matches: false }),
    requestAnimationFrame(cb) {
      const id = nextRafId++
      rafQueue.set(id, cb)
      return id
    },
    cancelAnimationFrame(id) {
      rafQueue.delete(id)
    },
    setTimeout(cb) {
      if (deferTimers) {
        const id = nextTimerId++
        pendingTimers.set(id, cb)
        return id
      }
      cb()
      return 1
    },
    clearTimeout(id) {
      pendingTimers.delete(id)
    },
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, [])
      winListeners.get(type).push(fn)
    },
    removeEventListener(type, fn) {
      const list = winListeners.get(type)
      if (!list) return
      const idx = list.indexOf(fn)
      if (idx >= 0) list.splice(idx, 1)
    },
  }

  Object.assign(globalThis, {
    window,
    document,
    Node: MockNode,
    Element: MockElement,
    HTMLElement: MockElement,
    HTMLSelectElement: MockSelectElement,
    HTMLOptionElement: MockOptionElement,
    HTMLOptGroupElement: MockOptGroupElement,
    HTMLDialogElement: MockDialogElement,
    MutationObserver: class { observe() {} disconnect() {} },
  })

  function flushRaf() {
    const pending = [...rafQueue.values()]
    rafQueue.clear()
    for (const cb of pending) cb()
  }

  function flushTimers() {
    const pending = [...pendingTimers.values()]
    pendingTimers.clear()
    for (const cb of pending) cb()
  }

  function setDeferTimers(enabled) {
    deferTimers = Boolean(enabled)
  }

  function dispatchKey(target, key, opts = {}) {
    const event = {
      type: 'keydown',
      key,
      ctrlKey: Boolean(opts.ctrlKey),
      metaKey: Boolean(opts.metaKey),
      altKey: Boolean(opts.altKey),
      target,
      defaultPrevented: false,
      preventDefault() { this.defaultPrevented = true },
      stopPropagation() {},
    }
    document.dispatchEvent(event)
    if (!event.defaultPrevented) {
      target.dispatchEvent(event)
    }
    return event
  }

  function restore() {
    for (const [k, v] of Object.entries(prev)) {
      if (v === undefined) delete globalThis[k]
      else globalThis[k] = v
    }
  }

  return { body, document, flushRaf, flushTimers, setDeferTimers, dispatchKey, restore }
}

function assertValidListboxStructure(listbox) {
  assert.equal(listbox.getAttribute('role'), 'listbox')
  assert.ok(listbox.getAttribute('aria-label')?.trim(), 'listbox must have an accessible name')

  // No search inputs, live counters, clear buttons, or empty text inside listbox
  assert.equal(listbox.querySelectorAll('input').length, 0, 'listbox must not contain input elements')
  assert.equal(listbox.querySelectorAll('[aria-live]').length, 0, 'listbox must not contain aria-live elements')

  if (listbox.hidden) {
    assert.equal(listbox.children.length, 0, 'hidden empty listbox must have no children')
    return
  }

  assert.ok(listbox.children.length > 0, 'visible listbox must have required children')
  for (const child of listbox.children) {
    const role = child.getAttribute('role')
    assert.ok(role === 'option' || role === 'group', `invalid direct listbox child role: ${role}`)
    if (role === 'option') {
      assert.ok(child.getAttribute('aria-selected') === 'true' || child.getAttribute('aria-selected') === 'false')
    } else if (role === 'group') {
      assert.ok(child.getAttribute('aria-label')?.trim(), 'group must have aria-label')
      let groupOptions = 0
      for (const gc of child.children) {
        if (gc.getAttribute('aria-hidden') === 'true') continue
        assert.equal(gc.getAttribute('role'), 'option', 'non-hidden group child must be role="option"')
        groupOptions++
      }
      assert.ok(groupOptions > 0, 'group must contain at least one option')
    }
  }
}

test('AppleSelect popover wraps controls in a named region landmark and isolates role="listbox" to options only', () => {
  const { body, document, flushRaf, dispatchKey, restore } = setupMockDom()
  const detach = attachAppleSelects()

  try {
    // > 8 options triggers search bar + live count + footer (same as ai-gateway?tab=results first select)
    const select = new MockSelectElement('结果类型', [
      new MockOptionElement('', '全部类型', { selected: true }),
      new MockOptionElement('model', '模型调用'),
      new MockOptionElement('tool', '工具调用'),
      new MockOptionElement('rag', '知识检索'),
      new MockOptionElement('output', '输出检查'),
      new MockOptionElement('unknown', '未分类'),
      new MockOptionElement('scan_a', '客户端扫描 A'),
      new MockOptionElement('scan_b', '客户端扫描 B'),
      new MockOptionElement('scan_c', '客户端扫描 C'),
      new MockOptionElement('scan_d', '客户端扫描 D'),
    ])
    body.appendChild(select)
    select.focus()

    let changeCount = 0
    select.addEventListener('change', () => { changeCount++ })

    // Open with Enter
    dispatchKey(select, 'Enter')
    flushRaf()

    const popover = document.getElementById('apple-select-popover')
    const listbox = document.getElementById('apple-select-popover-listbox')
    assert.ok(popover, 'popover container should be mounted')
    assert.ok(listbox, 'listbox element should be mounted')

    // Popover itself is a named region landmark, NOT role="listbox"
    assert.equal(popover.getAttribute('role'), 'region')
    assert.equal(popover.getAttribute('aria-label'), '结果类型选项面板')

    // Listbox is inside the region landmark and contains ONLY role="option" elements
    assert.ok(popover.contains(listbox))
    assertValidListboxStructure(listbox)

    // Search input & live counter live inside the region popover, OUTSIDE the listbox
    const searchInput = popover.querySelector('.apple-select-search-input')
    const countSpan = popover.querySelector('.apple-select-count')
    assert.ok(searchInput && countSpan)
    assert.equal(listbox.contains(searchInput), false)
    assert.equal(listbox.contains(countSpan), false)
    assert.equal(searchInput.getAttribute('role'), 'combobox')
    assert.equal(searchInput.getAttribute('aria-autocomplete'), 'list')
    assert.equal(searchInput.getAttribute('aria-controls'), 'apple-select-popover-listbox')
    assert.equal(searchInput.getAttribute('aria-expanded'), 'true')
    assert.equal(select.getAttribute('aria-controls'), 'apple-select-popover-listbox')
    assert.equal(select.getAttribute('aria-expanded'), 'true')
    assert.equal(document.activeElement, searchInput)

    // Keyboard navigation: ArrowDown, End, Home, ArrowDown, Enter selects option
    dispatchKey(searchInput, 'ArrowDown')
    assert.equal(searchInput.getAttribute('aria-activedescendant'), 'apple-select-popover-listbox-opt-1')
    dispatchKey(searchInput, 'End')
    assert.equal(searchInput.getAttribute('aria-activedescendant'), 'apple-select-popover-listbox-opt-9')
    dispatchKey(searchInput, 'Home')
    assert.equal(searchInput.getAttribute('aria-activedescendant'), 'apple-select-popover-listbox-opt-0')
    dispatchKey(searchInput, 'ArrowDown')
    dispatchKey(searchInput, 'Enter')

    assert.equal(select.selectedIndex, 1)
    assert.equal(select.value, 'model')
    assert.equal(changeCount, 1)
    assert.equal(select.hasAttribute('aria-expanded'), false)
    assert.equal(searchInput.getAttribute('aria-expanded'), 'false')
    assert.equal(document.activeElement, select)

    // Reopen, filter to 0 matches: listbox hides cleanly and empty status sits outside listbox
    dispatchKey(select, 'Enter')
    flushRaf()
    searchInput.value = '不存在的筛选词'
    searchInput.dispatchEvent({ type: 'input', target: searchInput, bubbles: false })

    assert.equal(listbox.hidden, true)
    assertValidListboxStructure(listbox)
    const emptyEl = popover.querySelector('.apple-select-empty')
    assert.ok(emptyEl && !emptyEl.hidden)
    assert.equal(listbox.contains(emptyEl), false)
    assert.equal(emptyEl.getAttribute('role'), 'status')
    assert.equal(searchInput.getAttribute('aria-expanded'), 'false')
    assert.equal(searchInput.hasAttribute('aria-activedescendant'), false)

    // Escape once clears search query, second Escape closes popover & restores focus
    dispatchKey(searchInput, 'Escape')
    assert.equal(searchInput.value, '')
    assert.equal(listbox.hidden, false)
    assert.equal(searchInput.getAttribute('aria-expanded'), 'true')

    dispatchKey(searchInput, 'Escape')
    assert.equal(select.hasAttribute('aria-expanded'), false)
    assert.equal(document.activeElement, select)
  } finally {
    detach()
    restore()
  }
})

test('AppleSelect wraps optgroup options in valid role="group" containers with aria-hidden headings', () => {
  const { body, document, flushRaf, dispatchKey, restore } = setupMockDom()
  const detach = attachAppleSelects()

  try {
    const select = new MockSelectElement('分组选择', [
      new MockOptionElement('', '全部', { selected: true }),
      new MockOptGroupElement('核心通道', [
        new MockOptionElement('a', '模型调用'),
        new MockOptionElement('b', '工具调用'),
      ]),
      new MockOptGroupElement('扩展通道', [
        new MockOptionElement('c', '知识检索'),
      ]),
    ])
    body.appendChild(select)
    select.focus()

    dispatchKey(select, 'Enter')
    flushRaf()

    const listbox = document.getElementById('apple-select-popover-listbox')
    assert.ok(listbox)
    assertValidListboxStructure(listbox)

    const groups = listbox.querySelectorAll('[role="group"]')
    assert.equal(groups.length, 2)
    assert.equal(groups[0].getAttribute('aria-label'), '核心通道')
    assert.equal(groups[1].getAttribute('aria-label'), '扩展通道')
  } finally {
    detach()
    restore()
  }
})

test('AppleSelect closes native popover cleanly when closed in the same frame before entrance rAF', () => {
  const scenarios = [
    {
      name: 'Enter then Escape in same task',
      run(select, dispatchKey) {
        dispatchKey(select, 'Enter')
        dispatchKey(select, 'Escape')
      },
      expectedValue: '',
      expectedChanges: 0,
      expectFocusRestored: true,
    },
    {
      name: 'Enter then End + Enter in same task',
      run(select, dispatchKey) {
        dispatchKey(select, 'Enter')
        dispatchKey(select, 'End')
        dispatchKey(select, 'Enter')
      },
      expectedValue: 'scan_d',
      expectedChanges: 1,
      expectFocusRestored: true,
    },
    {
      name: 'Enter then Tab in same task',
      run(select, dispatchKey) {
        dispatchKey(select, 'Enter')
        dispatchKey(select, 'Tab')
      },
      expectedValue: '',
      expectedChanges: 0,
      expectFocusRestored: false,
    },
    {
      name: 'mousedown open then immediate End + Enter before rAF',
      run(select, dispatchKey, document) {
        const mouseEvent = {
          type: 'mousedown',
          button: 0,
          target: select,
          defaultPrevented: false,
          preventDefault() { this.defaultPrevented = true },
          stopPropagation() {},
        }
        document.dispatchEvent(mouseEvent)
        dispatchKey(select, 'End')
        dispatchKey(select, 'Enter')
      },
      expectedValue: 'scan_d',
      expectedChanges: 1,
      expectFocusRestored: true,
    },
  ]

  for (const scenario of scenarios) {
    const { body, document, flushRaf, flushTimers, setDeferTimers, dispatchKey, restore } = setupMockDom()
    setDeferTimers(true)
    const detach = attachAppleSelects()

    try {
      const select = new MockSelectElement('结果类型', [
        new MockOptionElement('', '全部类型', { selected: true }),
        new MockOptionElement('model', '模型调用'),
        new MockOptionElement('tool', '工具调用'),
        new MockOptionElement('rag', '知识检索'),
        new MockOptionElement('output', '输出检查'),
        new MockOptionElement('unknown', '未分类'),
        new MockOptionElement('scan_a', '客户端扫描 A'),
        new MockOptionElement('scan_b', '客户端扫描 B'),
        new MockOptionElement('scan_c', '客户端扫描 C'),
        new MockOptionElement('scan_d', '客户端扫描 D'),
      ])
      body.appendChild(select)
      select.focus()

      let changeCount = 0
      select.addEventListener('change', () => { changeCount++ })

      scenario.run(select, dispatchKey, document)

      const popover = document.getElementById('apple-select-popover')
      assert.ok(popover, `${scenario.name}: popover should be mounted`)
      assert.equal(popover.matches(':popover-open'), false, `${scenario.name}: native popover must not stay :popover-open`)
      assert.equal(popover.hasAttribute('data-open'), false, `${scenario.name}: data-open must be absent`)
      assert.equal(popover.hasAttribute('data-closing'), false, `${scenario.name}: data-closing must be absent`)
      assert.equal(popover.hasAttribute('data-fallback-open'), false, `${scenario.name}: data-fallback-open must be absent`)
      assert.equal(select.hasAttribute('aria-expanded'), false, `${scenario.name}: trigger aria-expanded must be cleared`)
      assert.equal(select.hasAttribute('data-apple-select-open'), false, `${scenario.name}: trigger open attr must be cleared`)
      assert.equal(select.value, scenario.expectedValue, `${scenario.name}: selected value mismatch`)
      assert.equal(changeCount, scenario.expectedChanges, `${scenario.name}: change event count mismatch`)
      if (scenario.expectFocusRestored) {
        assert.equal(document.activeElement, select, `${scenario.name}: focus should stay on select`)
      }

      // Flushing any remaining rAF / timers must NOT reopen or flip data-open back on
      flushRaf()
      flushTimers()
      assert.equal(popover.matches(':popover-open'), false, `${scenario.name}: must remain closed after rAF/timers`)
      assert.equal(popover.hasAttribute('data-open'), false, `${scenario.name}: data-open must remain absent after rAF/timers`)
    } finally {
      detach()
      restore()
    }
  }
})

test('AppleSelect normal open-then-close transitions cleanly and hides native popover after exit timer', () => {
  const { body, document, flushRaf, flushTimers, setDeferTimers, dispatchKey, restore } = setupMockDom()
  setDeferTimers(true)
  const detach = attachAppleSelects()

  try {
    const select = new MockSelectElement('结果类型', [
      new MockOptionElement('', '全部类型', { selected: true }),
      new MockOptionElement('model', '模型调用'),
      new MockOptionElement('tool', '工具调用'),
    ])
    body.appendChild(select)
    select.focus()

    dispatchKey(select, 'Enter')
    const popover = document.getElementById('apple-select-popover')
    assert.ok(popover)
    assert.equal(popover.matches(':popover-open'), true)

    flushRaf()
    assert.equal(popover.getAttribute('data-open'), 'true')

    dispatchKey(select, 'Escape')
    assert.equal(popover.hasAttribute('data-open'), false)
    assert.equal(popover.getAttribute('data-closing'), 'true')
    assert.equal(popover.getAttribute('aria-hidden'), 'true')
    assert.equal(select.hasAttribute('aria-expanded'), false)

    flushTimers()
    assert.equal(popover.matches(':popover-open'), false)
    assert.equal(popover.hasAttribute('data-closing'), false)
    assert.equal(popover.hasAttribute('aria-hidden'), false)
  } finally {
    detach()
    restore()
  }
})
