<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import Icon from './Icon.vue'
import { containDialogTab } from './dialog-keyboard'
import { canOpenNavigationEntry, highlightSearchTerms, navigationRank, workspaceProductPath, type NavigationEntry } from './navigation'

const props = defineProps<{
  entries: readonly NavigationEntry[]
  defaults: readonly NavigationEntry[]
  role: string
  workspaceSlug?: string
  currentPath?: string
  theme?: string
  sidebarCollapsed?: boolean
  href: (item: NavigationEntry) => string
}>()
const emit = defineEmits<{ activateCurrent: []; toggleTheme: []; toggleSidebar: []; openGuide: [] }>()
const dialog = ref<HTMLDialogElement>()
const input = ref<HTMLInputElement>()
const results = ref<HTMLElement>()
const query = ref('')
const normalizedQuery = computed(() => query.value.trim().toLocaleLowerCase())
const recentKey = computed(() => `scarlet-recent-nav-v1:${props.workspaceSlug || 'default'}`)
const recentPaths = ref<string[]>([])

function loadRecents() {
  try {
    const raw = JSON.parse(localStorage.getItem(recentKey.value) || '[]')
    const paths = Array.isArray(raw) ? raw.filter((v): v is string => typeof v === 'string').slice(0, 4) : []
    recentPaths.value = [...new Set(paths.map(workspaceProductPath))]
  } catch {
    recentPaths.value = []
  }
}

function recordRecent(path: string) {
  if (!path) return
  const next = [path, ...recentPaths.value.filter(p => p !== path)].slice(0, 4)
  recentPaths.value = next
  try { localStorage.setItem(recentKey.value, JSON.stringify(next)) } catch { /* Storage optional. */ }
}

watch(() => props.workspaceSlug, loadRecents, { immediate: true })
watch(() => props.currentPath, path => {
  if (dialog.value?.open) close()
  if (path && props.entries.some(e => e.path === path)) recordRecent(path)
}, { immediate: true })

const recentEntries = computed(() => {
  if (normalizedQuery.value) return []
  return recentPaths.value
    .map(path => props.entries.find(item => item.path === path && canOpenNavigationEntry(item, props.role)))
    .filter((item): item is NavigationEntry => Boolean(item))
})

interface QuickCommand {
  id: 'guide' | 'theme' | 'sidebar'
  label: string
  hint: string
  keywords: string
  icon: string
}

const quickCommands = computed<QuickCommand[]>(() => {
  const all: QuickCommand[] = [
    {
      id: 'guide',
      label: '查看当前页指南与术语解释',
      hint: '?',
      keywords: 'help guide onboarding glossary tutorial 帮助 指南 新手 入门 教程 术语 词典 怎么用',
      icon: 'info',
    },
    {
      id: 'theme',
      label: props.theme === 'light' ? '切换为深色外观' : '切换为浅色外观',
      hint: '外观',
      keywords: 'theme dark light 深色 浅色 外观 主题',
      icon: props.theme === 'light' ? 'moon' : 'sun',
    },
    {
      id: 'sidebar',
      label: props.sidebarCollapsed ? '展开左侧导航栏' : '收起左侧导航栏（宽屏模式）',
      hint: '⌘B',
      keywords: 'sidebar collapse expand 侧边栏 导航栏 折叠 收起 展开 宽屏',
      icon: 'menu',
    },
  ]
  const value = normalizedQuery.value
  if (!value) return all
  const words = value.split(/\s+/)
  return all.filter(cmd => words.every(w => `${cmd.label} ${cmd.keywords}`.toLocaleLowerCase().includes(w)))
})

const quickIntentSuggestions = [
  { label: '接入 AI 应用', query: '应用' },
  { label: '查自动化待办', query: '自动化中心' },
  { label: '配知识库权限', query: '知识资料' },
  { label: '看拦截回执', query: '回执' },
  { label: '查数据流转', query: '数据流转' },
  { label: '扫 API 风险', query: 'API' },
] as const

function applySuggestion(text: string) {
  query.value = text
  input.value?.focus({ preventScroll: true })
}

const words = computed(() => normalizedQuery.value.split(/\s+/).filter(Boolean))

function runQuickCommand(id: QuickCommand['id']) {
  close()
  if (id === 'theme') emit('toggleTheme')
  else if (id === 'sidebar') emit('toggleSidebar')
  else if (id === 'guide') emit('openGuide')
}

const matches = computed(() => {
  const value = normalizedQuery.value
  const available = (value ? props.entries : props.defaults).filter(item => canOpenNavigationEntry(item, props.role))
  if (!value) return available
  return available.flatMap(item => {
    const rank = navigationRank(item, value)
    return rank < 0 ? [] : [{ item, rank }]
  }).sort((a, b) => a.rank - b.rank).map(({ item }) => item)
})

const groups = computed(() => {
  const byGroup = new Map<string, NavigationEntry[]>()
  for (const item of matches.value) {
    if (!byGroup.has(item.group)) byGroup.set(item.group, [])
    byGroup.get(item.group)!.push(item)
  }
  return [...byGroup]
})

watch(normalizedQuery, () => { if (results.value) results.value.scrollTop = 0 })

async function open() {
  if (!dialog.value?.open) {
    if (document.querySelector('dialog:modal')) return
    query.value = ''
    dialog.value?.showModal()
  }
  await nextTick()
  input.value?.focus({ preventScroll: true })
}

function close() { dialog.value?.close() }
defineExpose({ open, close })

function clearQuery() {
  query.value = ''
  input.value?.focus({ preventScroll: true })
}

function activateLink(event: MouseEvent) {
  if (event.defaultPrevented || event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return
  const link = event.currentTarget
  close()
  if (link instanceof HTMLAnchorElement && link.hash === window.location.hash) emit('activateCurrent')
}

function onCancel(event: Event) {
  if (query.value.trim()) {
    event.preventDefault()
    clearQuery()
  }
}

function onKeydown(event: KeyboardEvent) {
  if (event.isComposing || event.keyCode === 229) return
  if (event.key === 'Tab') { containDialogTab(event); return }
  if (event.key === 'Escape' && query.value.trim()) {
    event.preventDefault()
    clearQuery()
    return
  }
  if (event.defaultPrevented || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
  const fromInput = event.target === input.value
  const current = event.target instanceof HTMLElement && event.target.classList.contains('navigation-result') ? event.target : null
  if (!fromInput && !current) return
  if (current && (event.key === 'Backspace' || (event.key.length === 1 && event.key !== ' '))) {
    input.value?.focus({ preventScroll: true })
    return
  }
  if (!['ArrowDown', 'ArrowUp', 'Home', 'End', 'Enter'].includes(event.key)) return
  const links = Array.from(results.value?.querySelectorAll<HTMLElement>('.navigation-result') ?? [])
  if (!links.length) return
  const index = current ? links.indexOf(current) : -1
  let target: HTMLElement | undefined
  switch (event.key) {
    case 'ArrowDown': target = links[index + 1] ?? links[0]; break
    case 'ArrowUp': target = fromInput ? links.at(-1) : links[index - 1] ?? input.value; break
    case 'Home': if (!fromInput) target = links[0]; break
    case 'End': if (!fromInput) target = links.at(-1); break
    case 'Enter':
      if (fromInput && links[0]) {
        event.preventDefault()
        links[0].click()
      }
      return
  }
  if (target) {
    event.preventDefault()
    target.focus()
  }
}
</script>

<template>
  <dialog ref="dialog" class="app-dialog navigation-dialog" aria-labelledby="navigation-dialog-title"
          @keydown="onKeydown" @cancel="onCancel" @close="!dialog?.open && (query = '')" @click="event => event.target === dialog && close()">
    <header class="dialog-heading">
      <h2 id="navigation-dialog-title">查找功能</h2>
      <button class="icon-button" type="button" aria-label="关闭功能查找" @click="close"><Icon name="close" /></button>
    </header>
    <div class="navigation-dialog-search">
      <div class="navigation-search-field">
        <Icon name="search" />
        <label class="visually-hidden" for="navigation-query">功能名称</label>
        <input id="navigation-query" class="navigation-query" ref="input" v-model="query" placeholder="搜索功能、场景或你想做的事（如：回执、知识资料、网关）" autocomplete="off" autofocus aria-describedby="navigation-search-status navigation-keyboard-help">
        <button v-if="query" class="icon-button" type="button" aria-label="清空搜索" @click="clearQuery"><Icon name="close" /></button>
      </div>
      <div v-if="!normalizedQuery" class="navigation-suggestions" aria-label="常见目标快捷词">
        <span>试着找：</span>
        <button v-for="chip in quickIntentSuggestions" :key="chip.label" type="button" class="nav-suggest-chip" @click="applySuggestion(chip.query)">{{ chip.label }}</button>
      </div>
      <p id="navigation-search-status" role="status">{{ normalizedQuery ? `找到 ${matches.length + quickCommands.length} 项匹配结果` : '常用入口与快捷操作' }}</p>
    </div>
    <nav ref="results" class="dialog-body navigation-results" aria-label="功能查找结果">
      <section v-if="recentEntries.length" aria-labelledby="navigation-group-recent" class="navigation-group">
        <h3 id="navigation-group-recent">最近访问</h3>
        <a v-for="item in recentEntries" :key="'recent-' + item.path" :href="href(item)" class="navigation-result" @click="activateLink">
          <Icon :name="item.icon" :label="item.label" />
          <span class="navigation-result-label">{{ item.label }}<span v-if="item.path === currentPath" class="nav-current-pill">当前页</span></span>
          <Icon name="arrow" />
        </a>
      </section>
      <section v-for="([group, items], index) in groups" :key="group" :aria-labelledby="`navigation-group-${index}`" class="navigation-group">
        <h3 :id="`navigation-group-${index}`">{{ group }}</h3>
        <a v-for="item in items" :key="item.path" :href="href(item)" class="navigation-result" @click="activateLink">
          <Icon :name="item.icon" :label="item.label" />
          <span class="navigation-result-label">
            <span class="navigation-result-text"><template v-for="(seg, idx) in highlightSearchTerms(item.label, words)" :key="idx"><mark v-if="seg.hit" class="nav-match">{{ seg.text }}</mark><template v-else>{{ seg.text }}</template></template></span>
            <span v-if="item.path === currentPath" class="nav-current-pill">当前页</span>
          </span>
          <Icon name="arrow" />
        </a>
      </section>
      <section v-if="quickCommands.length" aria-labelledby="navigation-group-actions" class="navigation-group">
        <h3 id="navigation-group-actions">快捷操作</h3>
        <button v-for="cmd in quickCommands" :key="cmd.id" type="button" class="navigation-result navigation-action-item" @click="runQuickCommand(cmd.id)">
          <Icon :name="cmd.icon" />
          <span class="navigation-result-label">
            <span class="navigation-result-text"><template v-for="(seg, idx) in highlightSearchTerms(cmd.label, words)" :key="idx"><mark v-if="seg.hit" class="nav-match">{{ seg.text }}</mark><template v-else>{{ seg.text }}</template></template></span>
          </span>
          <kbd class="navigation-action-hint">{{ cmd.hint }}</kbd>
        </button>
      </section>
      <p v-if="!matches.length && !quickCommands.length" class="empty-state">没有匹配的功能，换个关键词试试。</p>
    </nav>
    <footer id="navigation-keyboard-help" class="navigation-shortcuts">
      <span><kbd>↑</kbd><kbd>↓</kbd> 移动</span><span><kbd>Enter</kbd> 执行</span><span><kbd>⌘B</kbd> 侧栏</span><span><kbd>?</kbd> 操作指南</span><span><kbd>Esc</kbd> 关闭</span>
    </footer>
  </dialog>
</template>

<style scoped>
.navigation-dialog {
  --dialog-width: 640px;
  max-height: min(620px, calc(100dvh - 2 * var(--dialog-gap)));
  background:
    linear-gradient(90deg, transparent, var(--accent), var(--teal), transparent) top 0 left 24px / calc(100% - 48px) 2px no-repeat,
    color-mix(in srgb, var(--surface-solid) 88%, transparent);
}
.navigation-dialog-search { flex: none; padding: 14px var(--dialog-inset) 10px; }
.navigation-search-field {
  display: flex;
  align-items: center;
  gap: 10px;
  padding-inline: 14px 6px;
  min-height: 46px;
  border: 1px solid var(--line-strong);
  border-radius: 13px;
  background: var(--input-surface);
  box-shadow: inset 0 1px 2px rgba(0, 0, 0, 0.14);
  transition: border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}
.navigation-search-field:focus-within {
  border-color: color-mix(in srgb, var(--focus) 72%, var(--violet));
  box-shadow:
    var(--control-focus-shadow),
    0 0 28px -6px rgba(10, 132, 255, 0.34),
    0 0 38px -10px rgba(191, 154, 255, 0.28);
}
.navigation-search-field > .icon { flex: none; color: var(--accent); transition: filter 180ms var(--ease-apple), transform 180ms var(--ease-apple); }
.navigation-search-field:focus-within > .icon { filter: drop-shadow(0 0 8px color-mix(in srgb, var(--accent) 55%, transparent)); transform: scale(1.06); }
.navigation-dialog .navigation-search-field > .navigation-query {
  padding: 10px 0;
  border: 0;
  border-radius: 0;
  outline: none;
  background: transparent;
  color: var(--ink);
  font-size: 15px;
  box-shadow: none;
}
.navigation-search-field > button { flex: none; min-width: var(--control-height); min-height: var(--control-height); }
.navigation-dialog-search > p { margin: 8px 2px 0; color: var(--secondary); font-size: 12px; font-weight: 520; }
.navigation-suggestions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-top: 9px;
  font-size: 12px;
  color: var(--secondary);
}
.nav-suggest-chip {
  display: inline-flex;
  align-items: center;
  min-height: 28px;
  padding: 3px 11px;
  border-radius: 999px;
  border: 1px solid var(--card-border);
  background: color-mix(in srgb, var(--surface-subtle) 78%, transparent);
  color: var(--ink);
  font: inherit;
  font-size: 12px;
  font-weight: 560;
  cursor: pointer;
  transition: background-color 150ms var(--ease-apple), border-color 150ms var(--ease-apple), color 150ms var(--ease-apple);
}
.nav-suggest-chip:hover {
  background: var(--accent-soft);
  border-color: color-mix(in srgb, var(--accent) 44%, var(--line));
  color: var(--accent);
}
.navigation-results { padding: 4px calc(var(--dialog-inset) - 6px) 14px; scroll-padding: 8px; }
.navigation-group + .navigation-group { margin-top: 12px; padding-top: 10px; border-top: 1px solid var(--line); }
.navigation-group h3 {
  margin: 0 0 4px;
  padding: 4px 10px;
  color: var(--secondary);
  font-size: 12px;
  font-weight: 650;
  letter-spacing: 0.03em;
  text-transform: uppercase;
}
.navigation-result {
  display: grid;
  grid-template-columns: 18px minmax(0, 1fr) 16px;
  align-items: center;
  gap: 12px;
  min-height: 42px;
  padding: 8px 12px;
  border: 1px solid transparent;
  border-radius: 11px;
  color: var(--ink);
  font-weight: 520;
  text-decoration: none;
  transition: background-color 160ms var(--ease-apple), border-color 160ms var(--ease-apple), transform 160ms var(--ease-apple);
}
.navigation-result-label { display: inline-flex; flex-wrap: wrap; align-items: center; gap: 8px; overflow-wrap: anywhere; }
.navigation-result-text { display: inline; }
.nav-current-pill {
  padding: 1px 7px;
  border-radius: 999px;
  background: var(--state-good-bg);
  border: 1px solid var(--state-good-line);
  color: var(--state-good);
  font-size: 12px;
  font-weight: 620;
  line-height: 1.4;
}
.nav-match {
  padding: 0 1px;
  border-radius: 3px;
  background: color-mix(in srgb, var(--accent) 16%, var(--surface-solid));
  color: var(--ink);
  font-weight: 700;
}
.navigation-action-item {
  width: 100%;
  background: transparent;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.navigation-action-hint {
  justify-self: end;
  padding: 1px 7px;
  border: 1px solid var(--line-strong);
  border-radius: 6px;
  background: var(--surface-subtle);
  color: var(--secondary);
  font-family: var(--font-apple-mono);
  font-size: 12px;
  white-space: nowrap;
}
.navigation-result > .icon { width: 16px; height: 16px; color: var(--accent); }
.navigation-result > .icon:last-child { opacity: 0.48; transition: transform 180ms var(--ease-apple), opacity 180ms var(--ease-apple); }
.navigation-result:hover,
.navigation-result:focus-visible,
.navigation-dialog:has(input:focus):not(:has(.navigation-result:hover)) .navigation-group:first-child .navigation-result:first-of-type {
  border-color: color-mix(in srgb, var(--accent) 32%, var(--line));
  background: var(--accent-soft);
  box-shadow: inset 3px 0 0 var(--accent);
}
.navigation-result:hover > .icon:last-child,
.navigation-result:focus-visible > .icon:last-child {
  opacity: 1;
  transform: translateX(3px);
}
.navigation-shortcuts {
  display: flex;
  flex: none;
  flex-wrap: wrap;
  gap: 6px 16px;
  padding: 10px var(--dialog-inset);
  border-top: 1px solid var(--line);
  background: color-mix(in srgb, var(--surface-subtle) 78%, transparent);
  color: var(--secondary);
  font-size: 12px;
}
.navigation-shortcuts span { display: inline-flex; align-items: center; gap: 5px; }
.navigation-shortcuts kbd {
  min-width: 22px;
  padding: 1px 6px;
  border: 1px solid var(--line-strong);
  border-radius: 6px;
  background: var(--surface-solid);
  box-shadow: 0 1.5px 0 var(--line);
  color: var(--ink);
  font-family: var(--font-apple-mono);
  font-size: 12px;
  font-weight: 600;
  text-align: center;
}
@media (prefers-reduced-motion: reduce) {
  .navigation-search-field:focus-within > .icon,
  .navigation-result:hover > .icon:last-child,
  .navigation-result:focus-visible > .icon:last-child {
    transform: none;
  }
}
</style>

<style>
:root[data-theme="light"] .navigation-dialog {
  background:
    linear-gradient(90deg, transparent, var(--accent), var(--teal), transparent) top 0 left 24px / calc(100% - 48px) 2px no-repeat,
    rgba(255, 255, 255, 0.97);
}

:root[data-theme="light"] .navigation-dialog .navigation-search-field {
  box-shadow: inset 0 1px 2px rgba(15, 23, 42, 0.06);
}

</style>
