<script setup lang="ts">
import { investigationModule } from './investigation-module.ts'
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { roleLabels, type Workspace } from './api'
import DefenseInbox from './DefenseInbox.vue'
import Brand from './Brand.vue'
import Icon from './Icon.vue'
import {
  activeWorkspaceNavigation,
  canOpenNavigationEntry,
  navigationRank,
  highlightSearchTerms,
  workspaceSearchShortcuts,
  workspaceNavigationEntries,
  workspaceNavigationGroups,
  type NavigationEntry,
} from './navigation'

interface DomainSectionConfig {
  id: string
  label: string
  drawer?: boolean
  paths: readonly string[]
}

interface DomainMetaConfig {
  tone: 'blue' | 'cyan' | 'violet' | 'emerald'
  subtitle: string
  sections: readonly DomainSectionConfig[]
}

interface RenderSection {
  id: string
  label: string
  drawer: boolean
  items: NavigationEntry[]
}

interface RenderDomain {
  id: string
  label: string
  icon: string
  tone: 'blue' | 'cyan' | 'violet' | 'emerald'
  subtitle: string
  totalCount: number
  sections: RenderSection[]
}

const DOMAIN_META: Record<string, DomainMetaConfig> = {
  security: {
    tone: 'blue',
    subtitle: '模型、Agent 与工具权限',
    sections: [
      {
        id: 'security-assets',
        label: '态势与资产盘点',
        paths: [
          'ai-security/workflows',
          'ai-security/inventory',
          'ai-security/inventory?section=agents',
          'ai-security/inventory?tab=endpoints',
        ],
      },
      {
        id: 'security-assurance',
        label: '验证与行为分析',
        paths: [
          'ai-security/continuous-verification',
          'ai-security/agent-behavior',
          'ai-security/risk-graph',
        ],
      },
      {
        id: 'security-runtime',
        label: '执行点与主机防护',
        drawer: true,
        paths: [
          'ai-security?section=applications',
          'ai-security?tab=evidence',
          'ai-security?tab=deploy',
          'ai-security/host-protection',
          'assessments?kind=ai',
        ],
      },
    ],
  },
  data: {
    tone: 'cyan',
    subtitle: '数据分级与知识库权限',
    sections: [
      {
        id: 'data-rag',
        label: '知识库安全',
        paths: [
          'ai-data-security',
          'ai-security?section=documents',
          'ai-security?section=principals',
          'ai-security?tab=rag',
        ],
      },
      {
        id: 'data-classification',
        label: '资产与分类流转',
        paths: [
          'classification',
          'assets',
          'asset-catalog',
          'data-flows',
        ],
      },
      {
        id: 'data-collection',
        label: '采集、标准与检查',
        drawer: true,
        paths: [
          'classification/standards',
          'discovery',
          'automation',
          'capabilities?tab=files',
          'activities',
          'security-platform?tab=risks',
          'scenarios/ai',
        ],
      },
    ],
  },
  aidr: {
    tone: 'blue',
    subtitle: 'AI 检测与响应',
    sections: [],
  },
  [investigationModule.path]: {
    tone: 'emerald',
    subtitle: '防护核验与安全调查',
    sections: [],
  },
  spear: {
    tone: 'cyan',
    subtitle: '分级处置与自动恢复',
    sections: [],
  },
  gateway: {
    tone: 'violet',
    subtitle: '模型路由与拦截',
    sections: [
      {
        id: 'gateway-access',
        label: '接入与模型路由',
        paths: [
          'ai-gateway',
          'ai-gateway?tab=providers',
          'ai-security?section=models',
          'ai-gateway?tab=applications',
          'ai-gateway?tab=credentials',
          'ai-gateway?tab=connect',
        ],
      },
      {
        id: 'gateway-governance',
        label: '观测与企业治理',
        paths: [
          'ai-gateway?tab=nodes',
          'tenant',
          'ai-gateway?tab=audit',
          'ai-gateway?tab=results',
          'ai-gateway?tab=usage',
          'ai-gateway?tab=tasks',
          'ai-gateway?tab=identity',
        ],
      },
      {
        id: 'gateway-policy',
        label: '拦截策略与评测',
        drawer: true,
        paths: [
          'ai-security?section=policy',
          'ai-security?tab=runtime',
          'ai-security?section=tools',
          'ai-security?tab=agent',
          'ai-security?tab=approvals',
          'ai-security?tab=evaluations',
        ],
      },
    ],
  },
  operations: {
    tone: 'emerald',
    subtitle: '处置、API 与审计',
    sections: [
      {
        id: 'ops-response',
        label: '事件与安全检查',
        paths: [
          'operations',
          'scenarios/incident',
          'checks',
          'audit/actions',
        ],
      },
      {
        id: 'ops-api',
        label: '应用 API 防护',
        drawer: true,
        paths: [
          'api-security',
          'api-security/runtime',
          'runtime-policies',
        ],
      },
      {
        id: 'ops-investigation',
        label: '溯源调查与报告',
        drawer: true,
        paths: [
          'capabilities?tab=data-security',
          'capabilities?tab=value-search',
          'capabilities?tab=delivery',
          'capabilities?tab=reports',
        ],
      },
    ],
  },
}

const props = defineProps<{
  workspace: Workspace
  username: string
  routePath: string
  home: string
  collapsed?: boolean
  href: (item: NavigationEntry) => string
}>()
const emit = defineEmits<{ activateCurrent: []; toggleCollapse: [] }>()

const menuButton = ref<HTMLButtonElement>()
const nav = ref<HTMLElement>()
const navInner = ref<HTMLElement>()
const filterInput = ref<HTMLInputElement>()
const mobileOpen = ref(false)
const filterQuery = ref('')

const active = computed(() => activeWorkspaceNavigation(props.routePath, props.workspace.role))

const pinnedEntries = computed(() => {
  const group = workspaceNavigationGroups.find(item => item.id === 'workspace')
  return group ? workspaceNavigationEntries(group).filter(item => canOpenNavigationEntry(item, props.workspace.role)) : []
})

const domains = computed<RenderDomain[]>(() => {
  const result: RenderDomain[] = []
  for (const group of workspaceNavigationGroups) {
    if (group.id === 'workspace') continue
    const entries = workspaceNavigationEntries(group).filter(item => canOpenNavigationEntry(item, props.workspace.role))
    if (!entries.length) continue
    const byPath = new Map(entries.map(item => [item.path, item]))
    const meta = DOMAIN_META[group.id]
    const used = new Set<string>()
    const sections: RenderSection[] = []

    if (meta) {
      for (const config of meta.sections) {
        const items: NavigationEntry[] = []
        for (const path of config.paths) {
          const match = byPath.get(path)
          if (match) {
            items.push(match)
            used.add(path)
          }
        }
        if (items.length) {
          sections.push({
            id: config.id,
            label: config.label,
            drawer: Boolean(config.drawer),
            items,
          })
        }
      }
    }

    const remaining = entries.filter(item => !used.has(item.path))
    if (remaining.length) {
      sections.push({
        id: `${group.id}-other`,
        label: sections.length ? '更多能力' : '',
        drawer: sections.length > 0,
        items: remaining,
      })
    }

    result.push({
      id: group.id,
      label: group.label,
      icon: group.icon,
      tone: meta?.tone ?? 'blue',
      subtitle: meta?.subtitle ?? '',
      totalCount: entries.length,
      sections,
    })
  }
  return result
})

const activeDomainId = computed(() => active.value?.group.id || 'workspace')
const activeDomainTone = computed(() => {
  const found = domains.value.find(item => item.id === activeDomainId.value)
  return found?.tone ?? 'blue'
})

const normalizedQuery = computed(() => filterQuery.value.trim().toLowerCase())
const queryWords = computed(() => normalizedQuery.value ? normalizedQuery.value.split(/\s+/).filter(Boolean) : [])
const filteredMatches = computed(() => {
  const query = normalizedQuery.value
  if (!query) return []
  const matches: { entry: NavigationEntry; domainLabel: string; tone: RenderDomain['tone']; rank: number }[] = []
  function add(entry: NavigationEntry, domainLabel: string, tone: RenderDomain['tone'], section = '') {
    const rank = navigationRank(entry, query, domainLabel + ' ' + section)
    if (rank >= 0) matches.push({ entry, domainLabel, tone, rank })
  }
  for (const entry of pinnedEntries.value) add(entry, '概览', 'blue')
  for (const entry of workspaceSearchShortcuts) {
    if (canOpenNavigationEntry(entry, props.workspace.role)) add(entry, entry.group, 'blue')
  }
  for (const domain of domains.value) {
    for (const section of domain.sections) {
      for (const entry of section.items) add(entry, domain.label, domain.tone, section.label)
    }
  }
  return matches.sort((a,b) => a.rank - b.rank)
})

function onFilterKey(event: KeyboardEvent) {
  if (!normalizedQuery.value || event.defaultPrevented || event.isComposing || event.keyCode === 229 ||
    event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
  const input = filterInput.value
  const fromInput = event.target === input
  const links = Array.from(nav.value?.querySelectorAll<HTMLAnchorElement>('.nav-search-results a') ?? [])
  if (!links.length) return
  const index = links.findIndex(link => link === event.target)
  if (!fromInput && index === -1) return
  let next: HTMLElement | undefined
  if (event.key === 'ArrowDown') next = links[index + 1] ?? input
  if (event.key === 'ArrowUp') next = fromInput ? links.at(-1) : links[index - 1] ?? input
  if (!fromInput && event.key === 'Home') next = links[0]
  if (!fromInput && event.key === 'End') next = links.at(-1)
  if (next) {
    event.preventDefault()
    next.focus()
  } else if (fromInput && event.key === 'Enter') {
    event.preventDefault()
    links[0].click()
  }
}

const storageKey = 'scarlet-workspace-nav-focus-v2'
const mobileLayout = window.matchMedia('(max-width: 43.99rem)')

function loadSavedState(): { domain: string; drawers: string[] } {
  try {
    const raw = JSON.parse(localStorage.getItem(storageKey) || '{}') as { domain?: unknown; drawers?: unknown }
    return {
      domain: typeof raw.domain === 'string' ? raw.domain : '',
      drawers: Array.isArray(raw.drawers) ? raw.drawers.filter((id): id is string => typeof id === 'string') : [],
    }
  } catch {
    return { domain: '', drawers: [] }
  }
}

const initialSaved = loadSavedState()
const openDomain = ref(initialSaved.domain)
const openDrawers = ref(new Set<string>(initialSaved.drawers))

function persistState() {
  try {
    localStorage.setItem(storageKey, JSON.stringify({
      domain: openDomain.value,
      drawers: [...openDrawers.value],
    }))
  } catch { /* Navigation remains usable in this tab. */ }
}

function findDrawerForPath(path: string): string | undefined {
  for (const domain of domains.value) {
    for (const section of domain.sections) {
      if (section.drawer && section.items.some(item => item.path === path)) {
        return section.id
      }
    }
  }
  return undefined
}

watch([active, () => props.workspace.slug], ([entry, slug], previous) => {
  if (entry && entry.group.id !== 'workspace') {
    openDomain.value = entry.group.id
    const drawerId = findDrawerForPath(entry.item.path)
    if (drawerId) openDrawers.value.add(drawerId)
    persistState()
  }
  if (previous && slug !== previous[1]) {
    mobileOpen.value = false
    filterQuery.value = ''
  }
}, { immediate: true })

watch(() => props.routePath, () => {
  mobileOpen.value = false
})

function toggleDomain(id: string) {
  if (props.collapsed && !mobileLayout.matches) {
    openDomain.value = id
    persistState()
    emit('toggleCollapse')
    return
  }
  openDomain.value = openDomain.value === id ? '' : id
  persistState()
}

function toggleDrawer(id: string) {
  if (openDrawers.value.has(id)) openDrawers.value.delete(id)
  else openDrawers.value.add(id)
  persistState()
}

function isDrawerActive(section: RenderSection): boolean {
  const activePath = active.value?.item.path
  return Boolean(activePath && section.items.some(item => item.path === activePath))
}

function current(path: string) {
  return active.value?.item.path === path ? (active.value.exact ? 'page' : 'location') : undefined
}

// Elastic Sliding Active Indicator
const indicator = ref({ top: 0, left: 8, width: 0, height: 0, visible: false, ready: false })
let indicatorRaf = 0
let resizeObserver: ResizeObserver | undefined

function measureIndicator() {
  if (indicatorRaf) window.cancelAnimationFrame(indicatorRaf)
  indicatorRaf = window.requestAnimationFrame(() => {
    indicatorRaf = 0
    const container = navInner.value
    if (!container || (props.collapsed && !mobileLayout.matches)) {
      indicator.value = { ...indicator.value, visible: false }
      return
    }
    const target = container.querySelector<HTMLElement>('a[aria-current]')
    if (!target) {
      indicator.value = { ...indicator.value, visible: false }
      return
    }
    if (target.closest('.nav-accordion:not(.is-open)') || target.closest('.nav-drawer-panel:not(.is-open)')) {
      indicator.value = { ...indicator.value, visible: false }
      return
    }
    const cRect = container.getBoundingClientRect()
    const tRect = target.getBoundingClientRect()
    if (tRect.height < 8 || tRect.width < 8) {
      indicator.value = { ...indicator.value, visible: false }
      return
    }
    indicator.value = {
      top: Math.round(tRect.top - cRect.top),
      left: Math.round(tRect.left - cRect.left),
      width: Math.round(tRect.width),
      height: Math.round(tRect.height),
      visible: true,
      ready: true,
    }
  })
}

function focusCurrentNavigation() {
  const container = nav.value
  const currentLink = container?.querySelector<HTMLElement>('a[aria-current]')
  if (!container || !currentLink) return
  const windowBounds = container.getBoundingClientRect()
  const linkBounds = currentLink.getBoundingClientRect()
  if (!linkBounds.height) return
  if (linkBounds.top < windowBounds.top) container.scrollTop -= windowBounds.top - linkBounds.top + 12
  else if (linkBounds.bottom > windowBounds.bottom) container.scrollTop += linkBounds.bottom - windowBounds.bottom + 12
}

watch(
  [active, openDomain, () => openDrawers.value.size, normalizedQuery, () => props.collapsed],
  async () => {
    await nextTick()
    measureIndicator()
    window.setTimeout(measureIndicator, 290)
    if (!mobileLayout.matches) focusCurrentNavigation()
  },
  { flush: 'post', immediate: true },
)

function closeMenu(restoreFocus = false) {
  if (!mobileOpen.value) return
  mobileOpen.value = false
  if (restoreFocus) menuButton.value?.focus()
}

async function toggleMenu() {
  if (mobileOpen.value) { closeMenu(true); return }
  mobileOpen.value = true
  await nextTick()
  focusCurrentNavigation()
  measureIndicator()
}

function escapeMenu(event: KeyboardEvent) {
  if (event.isComposing || event.keyCode === 229) return
  if (filterQuery.value) {
    event.preventDefault()
    event.stopPropagation()
    clearFilter()
    return
  }
  if (!mobileOpen.value) return
  event.preventDefault()
  event.stopPropagation()
  closeMenu(true)
}

function followLink(event: MouseEvent, clearSearch = false) {
  if (event.defaultPrevented || event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return
  if (clearSearch) filterQuery.value = ''
  closeMenu()
  if (event.currentTarget instanceof HTMLAnchorElement && event.currentTarget.hash === window.location.hash) emit('activateCurrent')
}

function clearFilter() {
  filterQuery.value = ''
  filterInput.value?.focus()
}

function closeOnLayoutChange() {
  if (!mobileLayout.matches) closeMenu()
  measureIndicator()
}

onMounted(() => {
  mobileLayout.addEventListener('change', closeOnLayoutChange)
  if (navInner.value && typeof ResizeObserver !== 'undefined') {
    resizeObserver = new ResizeObserver(() => measureIndicator())
    resizeObserver.observe(navInner.value)
  }
  measureIndicator()
})

onUnmounted(() => {
  mobileLayout.removeEventListener('change', closeOnLayoutChange)
  resizeObserver?.disconnect()
  if (indicatorRaf) window.cancelAnimationFrame(indicatorRaf)
})
</script>

<template>
  <aside
    class="sidebar workspace-sidebar"
    aria-label="工作区与账号"
    :class="{ 'sidebar-open': mobileOpen, 'is-collapsed': collapsed }"
    :data-tone="activeDomainTone"
    @keydown.esc="escapeMenu"
  >
    <div class="sidebar-brand-row">
      <Brand class="console-brand" :href="home" subtitle="AI 安全工作台" @click="followLink" />
      <button
        type="button"
        class="sidebar-collapse-btn"
        :aria-label="collapsed ? '展开侧边导航栏 (⌘B)' : '收起侧边导航栏 (⌘B)'"
        :title="collapsed ? '展开导航栏 (⌘B)' : '收起导航栏 (⌘B)'"
        :aria-pressed="Boolean(collapsed)"
        @click="emit('toggleCollapse')"
      >
        <svg viewBox="0 0 18 18" fill="none" aria-hidden="true">
          <rect x="2" y="3" width="14" height="12" rx="3" stroke="currentColor" stroke-width="1.45" />
          <line x1="6.8" y1="3.6" x2="6.8" y2="14.4" stroke="currentColor" stroke-width="1.45" />
          <path v-if="collapsed" d="M10.2 7.2 12 9l-1.8 1.8" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round" />
          <path v-else d="M11.6 7.2 9.8 9l1.8 1.8" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
      </button>
    </div>

    <div id="mobile-tools" @click="closeMenu()"></div>
    <button
      ref="menuButton"
      class="mobile-menu button button-secondary"
      type="button"
      :aria-label="mobileOpen ? '关闭导航菜单' : '打开导航菜单'"
      aria-controls="workspace-navigation"
      :aria-expanded="mobileOpen"
      @click="toggleMenu"
    >
      <Icon :name="mobileOpen ? 'close' : 'menu'" /><span>菜单</span>
    </button>

    <div v-show="!collapsed || mobileOpen" class="sidebar-filter-wrap">
      <label class="sidebar-filter-box" for="workspace-sidebar-filter">
        <Icon name="search" />
        <input
          id="workspace-sidebar-filter"
          ref="filterInput"
          v-model="filterQuery"
          type="search"
          placeholder="筛选菜单"
          autocomplete="off"
          aria-label="快速筛选侧边导航"
          @keydown="onFilterKey"
        >
        <button
          v-if="filterQuery"
          type="button"
          class="sidebar-filter-clear"
          aria-label="清空菜单筛选"
          @click="clearFilter"
        >
          <Icon name="close" />
        </button>
      </label>
    </div>

    <nav id="workspace-navigation" ref="nav" class="sidebar-nav workspace-nav" aria-label="工作区导航">
      <div ref="navInner" class="workspace-nav-inner">
        <span
          class="nav-glide-indicator"
          :class="{ 'is-visible': indicator.visible, 'is-ready': indicator.ready }"
          :style="{
            transform: `translate3d(${indicator.left}px, ${indicator.top}px, 0)`,
            width: `${indicator.width}px`,
            height: `${indicator.height}px`,
          }"
          aria-hidden="true"
        ></span>

        <!-- Instant Cross-Domain Search Mode -->
        <template v-if="normalizedQuery">
          <div class="nav-search-head" role="status">
            <span>匹配结果</span>
            <em>{{ filteredMatches.length }}</em>
          </div>
          <ul v-if="filteredMatches.length" class="nav-search-results" aria-label="菜单筛选结果" @keydown="onFilterKey">
            <li v-for="match in filteredMatches" :key="match.entry.path">
              <a
                class="workspace-nav-link"
                :data-tone="match.tone"
                :href="href(match.entry)"
                :aria-current="current(match.entry.path)"
                @click="followLink($event, true)"
              >
                <Icon :name="match.entry.icon" :label="match.entry.label" />
                <span class="workspace-nav-label" :title="match.entry.label">
                  <template v-for="(seg, idx) in highlightSearchTerms(match.entry.label, queryWords)" :key="idx">
                    <mark v-if="seg.hit" class="nav-filter-match">{{ seg.text }}</mark>
                    <template v-else>{{ seg.text }}</template>
                  </template>
                </span>
                <span class="nav-match-domain" :data-tone="match.tone">{{ match.domainLabel }}</span>
              </a>
            </li>
          </ul>
          <p v-else class="nav-search-empty">没有匹配“{{ filterQuery.trim() }}”的菜单项。</p>
        </template>

        <!-- Clean Categorized Domain Mode -->
        <template v-else>
          <div class="nav-pinned-wrap">
            <a v-for="entry in pinnedEntries" :key="entry.path"
              class="workspace-nav-overview"
              data-tone="blue"
              :href="href(entry)"
              :aria-current="current(entry.path)"
              :data-dock-tip="entry.label"
              :title="collapsed ? entry.label : undefined"
              @click="followLink"
            >
              <span class="workspace-nav-symbol" data-tone="blue">
                <Icon :name="entry.icon" :label="entry.label" />
              </span>
              <span class="domain-copy">
                <strong>{{ entry.label }}</strong>
                <small v-if="entry.path === 'ai-defense'">预警与自动处置</small>
              </span>
              <DefenseInbox v-if="entry.path === 'ai-defense' && !routePath.startsWith('ai-defense')" :key="workspace.slug" :slug="workspace.slug" />
            </a>
          </div>

          <div class="nav-divider-label" aria-hidden="true"><span>安全能力域</span></div>

          <ul class="workspace-nav-groups">
            <template v-for="domain in domains" :key="domain.id">
            <li v-if="domain.id === 'gateway'" class="nav-divider-label" aria-hidden="true"><span>接入与运营</span></li>
            <li
              class="workspace-nav-group"
              :data-tone="domain.tone"
              :class="{
                'is-current-group': active?.group.id === domain.id,
                'is-open-group': openDomain === domain.id,
              }"
            >
              <button
                type="button"
                class="workspace-domain-card"
                :data-tone="domain.tone"
                :aria-expanded="openDomain === domain.id"
                :aria-controls="'workspace-nav-' + domain.id"
                :data-dock-tip="domain.label + ' · ' + domain.subtitle"
                :title="collapsed ? domain.label : undefined"
                @click="toggleDomain(domain.id)"
              >
                <span class="workspace-nav-symbol" :data-tone="domain.tone">
                  <Icon :name="domain.icon" :label="domain.label" />
                  <i v-if="active?.group.id === domain.id" class="symbol-active-dot" aria-hidden="true"></i>
                </span>
                <span class="domain-copy">
                  <strong>{{ domain.label }}</strong>
                  <small>{{ domain.subtitle }}</small>
                </span>
                <span v-if="active?.group.id === domain.id && openDomain !== domain.id" class="domain-live-dot" aria-hidden="true"></span>
                <Icon class="domain-chevron" name="chevron" />
              </button>

              <div
                :id="'workspace-nav-' + domain.id"
                class="nav-accordion"
                :class="{ 'is-open': openDomain === domain.id }"
                :aria-hidden="openDomain !== domain.id"
                :inert="openDomain !== domain.id"
                @transitionend="measureIndicator"
              >
                <div class="nav-accordion-inner">
                  <div class="nav-domain-body" :data-tone="domain.tone">
                    <template v-for="section in domain.sections" :key="section.id">
                      <!-- Collapsible Secondary Drawer (Keeps Everyday Menu Ultra-Clean!) -->
                      <div
                        v-if="section.drawer"
                        class="nav-drawer"
                        :class="{ 'is-open': openDrawers.has(section.id), 'has-active': isDrawerActive(section) }"
                      >
                        <button
                          type="button"
                          class="nav-drawer-trigger"
                          :tabindex="openDomain === domain.id ? undefined : -1"
                          :aria-expanded="openDrawers.has(section.id)"
                          :aria-controls="'drawer-' + section.id"
                          @click="toggleDrawer(section.id)"
                        >
                          <span class="nav-drawer-title">{{ section.label }}</span>
                          <span class="nav-drawer-count">{{ section.items.length }}</span>
                          <Icon class="nav-drawer-chevron" name="chevron" />
                        </button>
                        <div
                          :id="'drawer-' + section.id"
                          class="nav-drawer-panel"
                          :class="{ 'is-open': openDrawers.has(section.id) }"
                          :aria-hidden="!openDrawers.has(section.id)"
                          :inert="!openDrawers.has(section.id)"
                          @transitionend="measureIndicator"
                        >
                          <div class="nav-accordion-inner">
                            <ul class="nav-section-list" :aria-label="section.label || domain.label">
                              <li v-for="entry in section.items" :key="entry.path">
                                <a
                                  class="workspace-nav-link"
                                  :data-tone="domain.tone"
                                  :href="href(entry)"
                                  :aria-current="current(entry.path)"
                                  :tabindex="openDomain === domain.id && openDrawers.has(section.id) ? undefined : -1"
                                  @click="followLink"
                                >
                                  <Icon :name="entry.icon" :label="entry.label" />
                                  <span class="workspace-nav-label" :title="entry.label">{{ entry.label }}</span>
                                </a>
                              </li>
                            </ul>
                          </div>
                        </div>
                      </div>

                      <!-- Direct Categorized Mini-Section -->
                      <div v-else class="nav-section">
                        <div v-if="section.label" class="nav-section-heading">{{ section.label }}</div>
                        <ul class="nav-section-list" :aria-label="section.label || domain.label">
                          <li v-for="entry in section.items" :key="entry.path">
                            <a
                              class="workspace-nav-link"
                              :data-tone="domain.tone"
                              :href="href(entry)"
                              :aria-current="current(entry.path)"
                              :tabindex="openDomain === domain.id ? undefined : -1"
                              @click="followLink"
                            >
                              <Icon :name="entry.icon" :label="entry.label" />
                              <span class="workspace-nav-label" :title="entry.label">{{ entry.label }}</span>
                            </a>
                          </li>
                        </ul>
                      </div>
                    </template>
                  </div>
                </div>
              </div>
            </li>
            </template>
          </ul>
        </template>
      </div>
    </nav>

    <div class="sidebar-footer">
      <div class="sidebar-dock-card">
        <a
          href="#/"
          class="sidebar-workspace"
          :data-dock-tip="workspace.name + ' · 切换工作区'"
          @click="followLink"
        >
          <span class="workspace-dock-icon">
            <Icon name="workspace" />
            <i class="workspace-online-dot" aria-hidden="true"></i>
          </span>
          <span class="workspace-dock-copy">
            <strong>{{ workspace.name }}</strong>
            <small>{{ workspace.slug }} · 切换工作区</small>
          </span>
          <Icon class="workspace-switch-arrow" name="chevron" />
        </a>
        <div class="sidebar-identity">
          <span class="account-avatar"><Icon name="user" /></span>
          <span class="identity-copy">
            <strong>{{ username }}</strong>
            <small>{{ roleLabels[workspace.role] || workspace.role }}</small>
          </span>
          <span class="identity-role-pill">{{ roleLabels[workspace.role] || workspace.role }}</span>
          <span id="mobile-signout"></span>
        </div>
      </div>
    </div>
  </aside>
</template>

<style scoped>
.workspace-sidebar {
  --sidebar-aura: #0a84ff;
  --sidebar-aura-ink: #7cc4ff;
  --sidebar-aura-soft: var(--accent-soft);
  --workspace-nav-entry-height: 38px;
  position: relative;
}

.workspace-sidebar[data-tone="cyan"] { --sidebar-aura: #06b6d4; --sidebar-aura-ink: #67e8f9; }
.workspace-sidebar[data-tone="violet"] { --sidebar-aura: #8b5cf6; --sidebar-aura-ink: #d8b4fe; }
.workspace-sidebar[data-tone="emerald"] { --sidebar-aura: #10b981; --sidebar-aura-ink: #6ee7b7; }

#mobile-tools, #mobile-signout { display: none; }

.sidebar-brand-row {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0 12px 12px;
}

.sidebar-brand-row :deep(.console-brand) {
  flex: 1;
  min-width: 0;
  margin: 0 !important;
}

.sidebar-collapse-btn {
  flex: none;
  display: inline-grid;
  place-items: center;
  width: 32px;
  height: 32px;
  padding: 0;
  border: 1px solid var(--card-border);
  border-radius: 10px;
  background: color-mix(in srgb, var(--surface-subtle) 65%, transparent);
  color: var(--nav-muted);
  cursor: pointer;
  transition: background-color 180ms var(--ease-apple), border-color 180ms var(--ease-apple), color 180ms var(--ease-apple), transform 180ms var(--ease-apple);
}

.sidebar-collapse-btn:hover {
  background: var(--nav-hover);
  border-color: color-mix(in srgb, var(--sidebar-aura) 42%, var(--line));
  color: var(--ink);
  transform: scale(1.04);
}

.sidebar-collapse-btn svg {
  width: 16px;
  height: 16px;
}

/* Inline Quick Menu Filter */
.sidebar-filter-wrap {
  margin: 0 12px 10px;
}

.sidebar-filter-box {
  position: relative;
  display: flex;
  align-items: center;
  gap: 7px;
  min-height: 34px;
  padding: 0 8px 0 10px;
  border: 1px solid var(--line);
  border-radius: 11px;
  background: color-mix(in srgb, var(--surface-subtle) 72%, var(--surface-solid));
  box-shadow: inset 0 1px 2px rgba(0, 0, 0, 0.12);
  color: var(--nav-muted);
  transition: border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple), background-color 180ms var(--ease-apple);
}

.sidebar-filter-box:focus-within {
  border-color: color-mix(in srgb, var(--sidebar-aura) 65%, var(--line));
  background: var(--surface-solid);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--sidebar-aura) 16%, transparent);
  color: var(--ink);
}

.sidebar-filter-box > .icon {
  flex: none;
  width: 14px;
  height: 14px;
  opacity: 0.78;
}

.sidebar-filter-box input {
  flex: 1;
  min-width: 0;
  height: 32px;
  padding: 0;
  border: 0 !important;
  background: transparent !important;
  box-shadow: none !important;
  color: var(--ink);
  font: inherit;
  font-size: 12.5px;
  outline: none;
}

.sidebar-filter-box input::-webkit-search-cancel-button {
  display: none;
  -webkit-appearance: none;
}

.sidebar-filter-box input::placeholder {
  color: var(--nav-muted);
  opacity: 0.85;
}

.sidebar-filter-clear {
  flex: none;
  display: inline-grid;
  place-items: center;
  width: 20px;
  height: 20px;
  padding: 0;
  border: 0;
  border-radius: 999px;
  background: color-mix(in srgb, var(--secondary) 20%, transparent);
  color: var(--ink);
  cursor: pointer;
}

.sidebar-filter-clear > .icon {
  width: 11px;
  height: 11px;
}

/* Main Navigation Scroll Container */
.workspace-nav {
  overscroll-behavior: contain;
  padding: 8px 0 12px;
  -webkit-mask-image: linear-gradient(180deg, transparent 0, #000 12px, #000 calc(100% - 14px), transparent 100%);
  mask-image: linear-gradient(180deg, transparent 0, #000 12px, #000 calc(100% - 14px), transparent 100%);
}

.workspace-nav-inner {
  position: relative;
  padding-inline: 10px;
}

.workspace-sidebar ul {
  list-style: none;
  margin: 0;
  padding: 0;
}

/* Elastic Spring-Gliding Luminous Active Capsule */
.nav-glide-indicator {
  position: absolute;
  top: 0;
  left: 0;
  z-index: 0;
  pointer-events: none;
  border-radius: 11px;
  background:
    linear-gradient(105deg, color-mix(in srgb, var(--sidebar-aura) 26%, transparent), color-mix(in srgb, var(--sidebar-aura) 10%, transparent) 68%, color-mix(in srgb, var(--violet) 12%, transparent));
  border: 1px solid color-mix(in srgb, var(--sidebar-aura) 42%, transparent);
  box-shadow:
    inset 0 1px 0 rgba(255, 255, 255, 0.2),
    0 6px 18px -8px color-mix(in srgb, var(--sidebar-aura) 64%, transparent);
  opacity: 0;
  will-change: transform, height;
}

.nav-glide-indicator.is-ready {
  transition:
    transform 300ms cubic-bezier(0.22, 1, 0.36, 1),
    width 240ms cubic-bezier(0.22, 1, 0.36, 1),
    height 240ms cubic-bezier(0.22, 1, 0.36, 1),
    opacity 180ms var(--ease-apple);
}

.nav-glide-indicator.is-visible {
  opacity: 1;
}

.nav-glide-indicator::before {
  content: '';
  position: absolute;
  left: 0;
  top: 50%;
  width: 3px;
  height: 54%;
  transform: translateY(-50%);
  border-radius: 0 999px 999px 0;
  background: var(--sidebar-aura);
  box-shadow: 0 0 12px 1px var(--sidebar-aura);
}

[data-tone="blue"] { --item-accent: #0a84ff; --item-accent-ink: #7cc4ff; }
[data-tone="cyan"] { --item-accent: #06b6d4; --item-accent-ink: #67e8f9; }
[data-tone="violet"] { --item-accent: #8b5cf6; --item-accent-ink: #d8b4fe; }
[data-tone="emerald"] { --item-accent: #10b981; --item-accent-ink: #6ee7b7; }

/* Pinned Overview Card */
.nav-pinned-wrap {
  display: grid;
  gap: 3px;
  margin-bottom: 10px;
}

.workspace-nav-overview {
  position: relative;
  z-index: 1;
  display: flex;
  align-items: center;
  gap: 10px;
  min-height: 46px;
  padding: 7px 10px;
  border: 1px solid transparent;
  border-radius: 12px;
  color: var(--nav-text);
  text-decoration: none;
  transition: background-color 180ms var(--ease-apple), border-color 180ms var(--ease-apple), color 180ms var(--ease-apple);
}

.workspace-nav-overview:hover {
  background: color-mix(in srgb, var(--nav-hover) 72%, transparent);
  border-color: var(--card-border);
}

.workspace-nav-overview:is([aria-current="page"], [aria-current="location"]) {
  color: var(--nav-active-ink);
}

/* Divider Kicker */
.nav-divider-label {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 10px 6px;
  color: var(--nav-muted);
  font-size: 12px;
  font-weight: 600;
  letter-spacing: 0.03em;
  opacity: 0.78;
}

.nav-divider-label::after {
  content: '';
  flex: 1;
  height: 1px;
  background: linear-gradient(90deg, var(--line), transparent);
}

/* Domain Cards */
.workspace-nav-group {
  min-width: 0;
  margin-bottom: 6px;
}

.workspace-domain-card {
  position: relative;
  z-index: 1;
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  min-height: 48px;
  padding: 7px 10px;
  border: 1px solid transparent;
  border-radius: 13px;
  background: transparent;
  color: var(--nav-text);
  text-align: start;
  cursor: pointer;
  transition: background-color 180ms var(--ease-apple), border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple), color 180ms var(--ease-apple);
}

.workspace-domain-card:hover {
  background: color-mix(in srgb, var(--nav-hover) 75%, transparent);
  border-color: var(--card-border);
}

.is-open-group > .workspace-domain-card {
  background: var(--surface-subtle);
  border-color: transparent;
  box-shadow: none;
}

.is-current-group > .workspace-domain-card strong,
.workspace-nav-overview[aria-current] strong { color: var(--item-accent-ink, var(--accent)); }

.workspace-nav-symbol {
  position: relative;
  display: grid;
  flex: none;
  place-items: center;
  width: 30px;
  height: 30px;
  border-radius: 9px;
  background: var(--surface-subtle);
  color: var(--accent);
}

.workspace-nav-symbol > .icon { display: inline-grid; width: 18px; height: 18px; }
:is(.is-current-group > .workspace-domain-card, .workspace-nav-overview[aria-current]) .workspace-nav-symbol {
  background: var(--surface-solid);
}

.symbol-active-dot {
  display: none;
  position: absolute;
  top: -2px;
  right: -2px;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  border: 1.5px solid var(--nav-surface);
  background: var(--item-accent);
  box-shadow: 0 0 8px var(--item-accent);
}

.domain-copy {
  display: grid;
  flex: 1;
  min-width: 0;
  gap: 1px;
}

.domain-copy strong {
  color: var(--ink);
  font-size: 14px;
  font-weight: 650;
  line-height: 1.3;
  letter-spacing: -0.01em;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.domain-copy small {
  color: var(--nav-muted);
  font-size: 12px;
  font-weight: 450;
  line-height: 1.25;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.domain-live-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex: none;
  background: var(--item-accent);
  box-shadow: 0 0 9px var(--item-accent);
}

.domain-chevron {
  width: 13px;
  height: 13px;
  flex: none;
  color: var(--nav-muted);
  opacity: 0.72;
  transition: transform 240ms cubic-bezier(0.22, 1, 0.36, 1), opacity 180ms var(--ease-apple);
}

.is-open-group > .workspace-domain-card .domain-chevron {
  transform: rotate(90deg);
  opacity: 1;
  color: var(--item-accent-ink);
}

/* Silky CSS Grid Accordion Spring */
.nav-accordion,
.nav-drawer-panel {
  display: grid;
  grid-template-rows: 0fr;
  opacity: 0;
  transition:
    grid-template-rows 260ms cubic-bezier(0.22, 1, 0.36, 1),
    opacity 200ms var(--ease-apple);
}

.nav-accordion.is-open,
.nav-drawer-panel.is-open {
  grid-template-rows: 1fr;
  opacity: 1;
}

.nav-accordion-inner {
  overflow: hidden;
  min-height: 0;
}

.nav-domain-body {
  display: grid;
  gap: 8px;
  margin: 6px 0 4px 15px;
  padding: 2px 0 4px 10px;
  border-inline-start: 1.5px solid color-mix(in srgb, var(--item-accent) 24%, var(--line));
}

.nav-section {
  display: grid;
  gap: 2px;
}

.nav-section-heading {
  padding: 4px 10px 3px;
  color: var(--nav-muted);
  font-size: 12px;
  font-weight: 620;
  letter-spacing: 0.02em;
}

.nav-section-list {
  display: grid;
  gap: 2px;
}

/* Menu Item Link */
.workspace-nav-link {
  position: relative;
  z-index: 1;
  display: flex;
  align-items: center;
  gap: 9px;
  min-height: var(--workspace-nav-entry-height);
  padding: 6px 10px;
  border-radius: 10px;
  color: var(--nav-text);
  font-size: 14px;
  font-weight: 480;
  line-height: 1.35;
  text-decoration: none;
  transition: color 160ms var(--ease-apple), background-color 160ms var(--ease-apple), transform 160ms var(--ease-apple);
}

.workspace-nav-link > .icon {
  flex: none;
  width: 15px;
  height: 15px;
  opacity: 0.84;
  transition: transform 180ms var(--ease-apple), opacity 180ms var(--ease-apple);
}

.workspace-nav-link:hover {
  color: var(--ink);
  background: color-mix(in srgb, var(--nav-hover) 72%, transparent);
}

.workspace-nav-link:hover > .icon {
  opacity: 1;
  transform: scale(1.08);
}

.workspace-nav-link:is([aria-current="page"], [aria-current="location"]) {
  color: var(--ink);
  font-weight: 650;
}

.workspace-nav-link:is([aria-current="page"], [aria-current="location"]) > .icon {
  opacity: 1;
  color: var(--item-accent-ink);
}

.workspace-nav-label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

/* Secondary Collapsible Drawer */
.nav-drawer {
  margin-top: 2px;
  padding-top: 4px;
  border-top: 1px dashed color-mix(in srgb, var(--line) 85%, transparent);
}

.nav-drawer-trigger {
  display: flex;
  align-items: center;
  gap: 7px;
  width: 100%;
  min-height: 32px;
  padding: 4px 10px;
  border: 0;
  border-radius: 9px;
  background: transparent;
  color: var(--nav-muted);
  font: inherit;
  font-size: 12px;
  font-weight: 600;
  text-align: start;
  cursor: pointer;
  transition: background-color 160ms var(--ease-apple), color 160ms var(--ease-apple);
}

.nav-drawer-trigger:hover {
  background: color-mix(in srgb, var(--nav-hover) 65%, transparent);
  color: var(--ink);
}

.nav-drawer.has-active > .nav-drawer-trigger {
  color: var(--item-accent-ink);
}

.nav-drawer-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.nav-drawer-count {
  padding: 1px 7px;
  border-radius: 999px;
  background: color-mix(in srgb, var(--item-accent) 12%, var(--surface-subtle));
  color: var(--nav-muted);
  font-family: var(--mono);
  font-size: 12px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.nav-drawer.has-active .nav-drawer-count {
  color: var(--item-accent-ink);
}

.nav-drawer-chevron {
  width: 12px;
  height: 12px;
  flex: none;
  opacity: 0.72;
  transition: transform 220ms cubic-bezier(0.22, 1, 0.36, 1);
}

.nav-drawer.is-open > .nav-drawer-trigger .nav-drawer-chevron {
  transform: rotate(90deg);
  opacity: 1;
}

.nav-drawer-panel.is-open .nav-section-list {
  padding-top: 4px;
}

/* Search Results Mode */
.nav-search-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 2px 10px 8px;
  color: var(--nav-muted);
  font-size: 12px;
  font-weight: 620;
}

.nav-search-head em {
  font-style: normal;
  padding: 1px 7px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--state-info);
  font-variant-numeric: tabular-nums;
}

.nav-search-results {
  display: grid;
  gap: 3px;
}

.nav-match-domain {
  flex: none;
  padding: 2px 7px;
  border-radius: 999px;
  background: color-mix(in srgb, var(--item-accent) 12%, transparent);
  color: var(--item-accent-ink);
  font-size: 12px;
  font-weight: 600;
}

.nav-filter-match {
  padding: 0 2px;
  border-radius: 4px;
  background: color-mix(in srgb, var(--item-accent) 16%, var(--surface-solid));
  color: var(--ink);
  font-weight: 680;
}

.nav-search-empty {
  margin: 12px 10px;
  color: var(--nav-muted);
  font-size: 12.5px;
  line-height: 1.65;
}

/* Luxury Bottom Workspace & Operator Dock */
.sidebar-footer {
  margin: 10px 10px 0 !important;
  padding: 0 !important;
  border-top: 0 !important;
}

.sidebar-dock-card {
  display: grid;
  gap: 8px;
  padding: 10px;
  border: 1px solid var(--card-border);
  border-radius: 15px;
  background: color-mix(in srgb, var(--surface-subtle) 72%, var(--surface-solid));
  box-shadow: var(--card-specular);
}

.sidebar-workspace {
  display: flex;
  align-items: center;
  gap: 9px;
  padding: 5px 6px !important;
  border-radius: 10px;
  text-decoration: none;
  transition: background-color 160ms var(--ease-apple);
}

.sidebar-workspace:hover {
  background: color-mix(in srgb, var(--nav-hover) 70%, transparent) !important;
}

.sidebar-workspace > .workspace-dock-icon {
  position: relative;
  flex: none;
  display: inline-grid;
  place-items: center;
  width: 30px;
  height: 30px;
  border-radius: 9px;
  border: 1px solid color-mix(in srgb, var(--sidebar-aura) 26%, var(--line));
  background: color-mix(in srgb, var(--sidebar-aura) 12%, var(--surface-solid));
  color: var(--sidebar-aura-ink);
}

.workspace-dock-icon > .icon {
  width: 15px;
  height: 15px;
}

.workspace-online-dot {
  position: absolute;
  right: -2px;
  bottom: -2px;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  border: 1.5px solid var(--surface-solid);
  background: var(--state-good);
  box-shadow: 0 0 8px var(--state-good);
}

.sidebar-workspace > .workspace-dock-copy {
  flex: 1 1 auto;
  min-width: 0;
}

.sidebar-workspace strong {
  display: block;
  color: var(--ink);
  font-size: 12.5px;
  font-weight: 640;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sidebar-workspace small {
  display: block;
  color: var(--nav-muted);
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sidebar-workspace > .workspace-switch-arrow {
  width: 14px;
  height: 14px;
  flex: none;
  color: var(--nav-muted);
  transition: transform 180ms var(--ease-apple), color 180ms var(--ease-apple);
}

.sidebar-workspace:hover .workspace-switch-arrow {
  color: var(--sidebar-aura-ink);
  transform: translateX(2.5px);
}

.sidebar-identity {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 0 !important;
  padding: 8px 6px 2px;
  border-top: 1px solid var(--line);
}

.sidebar-identity > .account-avatar {
  display: grid;
  place-items: center;
  flex: none;
  width: 26px;
  height: 26px;
  border-radius: 999px;
  border: 1px solid color-mix(in srgb, var(--sidebar-aura) 34%, transparent);
  background: linear-gradient(145deg, color-mix(in srgb, var(--sidebar-aura) 20%, transparent), color-mix(in srgb, var(--violet) 14%, transparent));
  color: var(--sidebar-aura-ink);
}

.sidebar-identity .account-avatar > .icon {
  display: inline-grid;
  width: 14px;
  height: 14px;
}

.sidebar-identity > span:nth-child(2) {
  flex: 1;
  min-width: 0;
}

.sidebar-identity strong {
  display: block;
  color: var(--ink);
  font-size: 12.5px;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sidebar-identity small {
  display: none;
}

.identity-role-pill {
  flex: none;
  padding: 2px 8px;
  border: 1px solid color-mix(in srgb, var(--sidebar-aura) 28%, transparent);
  border-radius: 999px;
  background: color-mix(in srgb, var(--sidebar-aura) 14%, transparent);
  color: var(--sidebar-aura-ink);
  font-size: 12px;
  font-weight: 620;
  line-height: 1.35;
}

/* ================================================================
   Collapsed macOS / visionOS Floating Slim-Rail Icon Dock (72px)
   ================================================================ */
.workspace-sidebar.is-collapsed .sidebar-brand-row {
  flex-direction: column;
  margin: 0 8px 12px;
  gap: 8px;
}

.workspace-sidebar.is-collapsed .sidebar-brand-row :deep(.console-brand) {
  width: 48px;
  height: 48px;
  padding: 6px;
  justify-content: center;
  gap: 0;
}

.workspace-sidebar.is-collapsed .sidebar-brand-row :deep(.brand-mark),
.workspace-sidebar.is-collapsed .sidebar-brand-row :deep(.brand-mark img) {
  width: 34px;
  height: 34px;
}

.workspace-sidebar.is-collapsed .sidebar-brand-row :deep(.brand-name) {
  display: none;
}

.workspace-sidebar.is-collapsed .workspace-nav-inner {
  padding-inline: 8px;
}

.workspace-sidebar.is-collapsed .nav-divider-label,
.workspace-sidebar.is-collapsed .nav-glide-indicator {
  display: none;
}

.workspace-sidebar.is-collapsed .workspace-nav-overview,
.workspace-sidebar.is-collapsed .workspace-domain-card {
  width: 48px;
  height: 48px;
  min-height: 48px;
  margin-inline: auto;
  padding: 0;
  justify-content: center;
}

.workspace-sidebar.is-collapsed .workspace-nav-symbol {
  width: 36px;
  height: 36px;
  border-radius: 11px;
}

.workspace-sidebar.is-collapsed .symbol-active-dot {
  display: block;
}

.workspace-sidebar.is-collapsed .workspace-domain-card:hover .workspace-nav-symbol,
.workspace-sidebar.is-collapsed .workspace-nav-overview:hover .workspace-nav-symbol {
  transform: scale(1.1);
}

@media (min-width: 44rem) {
  .workspace-sidebar.is-collapsed .domain-copy,
  .workspace-sidebar.is-collapsed .domain-chevron,
  .workspace-sidebar.is-collapsed .domain-live-dot,
  .workspace-sidebar.is-collapsed .nav-accordion {
    display: none !important;
  }
}

.workspace-sidebar.is-collapsed .sidebar-footer {
  margin-inline: 8px !important;
}

.workspace-sidebar.is-collapsed .sidebar-dock-card {
  padding: 6px;
  gap: 6px;
}

.workspace-sidebar.is-collapsed .sidebar-workspace {
  justify-content: center;
  padding: 4px !important;
}

.workspace-sidebar.is-collapsed .sidebar-workspace > .workspace-dock-copy,
.workspace-sidebar.is-collapsed .sidebar-workspace > .workspace-switch-arrow,
.workspace-sidebar.is-collapsed .sidebar-identity > .identity-copy,
.workspace-sidebar.is-collapsed .identity-role-pill {
  display: none;
}

.workspace-sidebar.is-collapsed .sidebar-identity {
  justify-content: center;
  padding: 6px 0 2px;
}

/* Floating Glass Tooltips in Collapsed Slim-Rail Mode */
@media (min-width: 44rem) and (min-height: 540px) {
  .workspace-sidebar.is-collapsed,
  .workspace-sidebar.is-collapsed .workspace-nav {
    overflow: visible;
    -webkit-mask-image: none;
    mask-image: none;
  }
  .workspace-sidebar.is-collapsed [data-dock-tip] {
    position: relative;
    overflow: visible;
  }
  .workspace-sidebar.is-collapsed [data-dock-tip]::after {
    content: attr(data-dock-tip);
    position: absolute;
    inset: auto;
    left: calc(100% + 14px);
    top: 50%;
    z-index: 70;
    padding: 7px 13px;
    border-radius: 11px;
    border: 1px solid var(--line-strong);
    background: color-mix(in srgb, var(--surface-solid) 94%, transparent);
    backdrop-filter: blur(22px) saturate(190%);
    -webkit-backdrop-filter: blur(22px) saturate(190%);
    box-shadow: var(--card-specular), 0 14px 32px -10px rgba(0, 4, 16, 0.5);
    color: var(--ink);
    font-size: 12.5px;
    font-weight: 600;
    white-space: nowrap;
    pointer-events: none;
    opacity: 0;
    transform: translate(-6px, -50%) scale(0.95);
    transition: opacity 150ms var(--ease-apple), transform 200ms cubic-bezier(0.22, 1, 0.36, 1);
  }
  .workspace-sidebar.is-collapsed [data-dock-tip]:is(:hover, :focus-visible)::after {
    opacity: 1;
    transform: translate(0, -50%) scale(1);
  }
}

/* Mobile Responsive Sheet */
@media (max-width: 43.99rem) {
  .sidebar-collapse-btn, .mobile-menu span:not(.icon) { display: none; }
  .desktop-design .workspace-sidebar {
    grid-template-columns: minmax(0,1fr) auto auto;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    max-height: 100dvh;
    overflow-y: auto;
    border-right: 0;
  }
  #mobile-tools, #mobile-signout { display: flex; align-items: center; gap: 4px; }
  .desktop-design .workspace-sidebar .mobile-menu { width: 44px; min-height: 44px; padding: 0; }
  #mobile-tools :deep(button), #mobile-signout :deep(button) {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 44px;
    min-width: 44px;
    height: 44px;
    padding: 0;
    margin: 0;
    border: none;
    border-radius: 9px;
    background: transparent;
    color: var(--ink);
    box-shadow: none;
  }
  #mobile-tools :deep(button:hover), #mobile-signout :deep(button:hover) { background: var(--accent-soft); }
  #mobile-tools :deep(.scroll-top-inline) { order: -1; }
  #mobile-tools :deep(.icon), .mobile-menu :deep(.icon) { width: 18px; height: 18px; }
  #mobile-tools :deep(.guide-trigger-mark) { width: 20px; height: 20px; }
  .sidebar-brand-row :deep(.brand-name small) { display: none; }
  .sidebar-brand-row :deep(.brand-name) { font-size: clamp(17px,5.3vw,20px); letter-spacing: .025em; white-space: nowrap; }
  .desktop-design .sidebar-brand-row :deep(.console-brand) { padding: 0; gap: 6px; }
  @media (max-width: 369px) {
    .desktop-design .workspace-sidebar { padding-inline: 8px; gap: 2px; }
    #mobile-tools { gap: 0; }
    .sidebar-brand-row :deep(.brand-mark), .sidebar-brand-row :deep(.brand-mark img) { width: 30px; height: 30px; }
  }
  .sidebar-brand-row { margin: 0; }
  .workspace-sidebar:not(.sidebar-open) .sidebar-filter-wrap { display: none; }
  .workspace-sidebar.sidebar-open .sidebar-filter-wrap { grid-column: 1 / -1; margin: 4px 0 6px; padding: 0; }
  .workspace-nav { -webkit-mask-image: none; mask-image: none; padding: 4px 0 8px; }
  .workspace-sidebar.is-collapsed .sidebar-brand-row { flex-direction: row; margin: 0; }
  .workspace-sidebar.is-collapsed .sidebar-brand-row :deep(.console-brand) { width: fit-content; height: auto; padding: 4px 8px; gap: 9px; }
  .workspace-sidebar.is-collapsed .sidebar-brand-row :deep(.brand-name) { display: block; }
  .workspace-sidebar.is-collapsed .workspace-nav-overview,
  .workspace-sidebar.is-collapsed .workspace-domain-card { width: 100%; height: auto; padding: 7px 10px; justify-content: flex-start; }
  .workspace-sidebar.is-collapsed .sidebar-workspace > .workspace-dock-copy,
  .workspace-sidebar.is-collapsed .sidebar-workspace > .workspace-switch-arrow,
  .workspace-sidebar.is-collapsed .sidebar-identity > .identity-copy,
  .workspace-sidebar.is-collapsed .identity-role-pill { display: block; }
  .desktop-design .workspace-sidebar { position: sticky; top: 0; z-index: 9; }
  .desktop-design .workspace-sidebar.sidebar-open .workspace-nav { max-block-size: min(56dvh, 30rem); overflow-y: auto; }
  .desktop-design .workspace-sidebar.sidebar-open .sidebar-footer { margin: 8px 4px 0 !important; }
  .workspace-sidebar { --workspace-nav-entry-height: 42px; }
  .workspace-nav-link { font-size: 13.5px; }
}

@media (prefers-reduced-motion: reduce) {
  .nav-glide-indicator,
  .nav-accordion,
  .nav-drawer-panel,
  .domain-chevron,
  .nav-drawer-chevron,
  .workspace-nav-symbol {
    transition: none !important;
  }
}
</style>

<style>
:root[data-theme="light"] .workspace-sidebar {
  --sidebar-aura-ink: #0052b4;
  --item-accent-ink: #0052b4;
}

:root[data-theme="light"] .workspace-sidebar[data-tone="cyan"] {
  --sidebar-aura-ink: #0e677a;
  --item-accent-ink: #0e677a;
}

:root[data-theme="light"] .workspace-sidebar[data-tone="violet"] {
  --sidebar-aura-ink: #5b21b6;
  --item-accent-ink: #5b21b6;
}

:root[data-theme="light"] .workspace-sidebar[data-tone="emerald"] {
  --sidebar-aura-ink: #046c4e;
  --item-accent-ink: #046c4e;
}

:root[data-theme="light"] .workspace-sidebar [data-tone="blue"] {
  --item-accent-ink: #0052b4;
}

:root[data-theme="light"] .workspace-sidebar [data-tone="cyan"] {
  --item-accent-ink: #0e677a;
}

:root[data-theme="light"] .workspace-sidebar [data-tone="violet"] {
  --item-accent-ink: #5b21b6;
}

:root[data-theme="light"] .workspace-sidebar [data-tone="emerald"] {
  --item-accent-ink: #046c4e;
}

:root[data-theme="light"] .workspace-sidebar .sidebar-filter-box {
  background: #ffffff;
  border-color: rgba(15, 28, 56, 0.14);
  box-shadow: inset 0 1px 2px rgba(15, 23, 42, 0.05);
}

:root[data-theme="light"] .workspace-sidebar .nav-glide-indicator {
  background:
    linear-gradient(105deg, color-mix(in srgb, var(--sidebar-aura) 14%, #ffffff), color-mix(in srgb, var(--sidebar-aura) 7%, #ffffff));
  border-color: color-mix(in srgb, var(--sidebar-aura) 34%, transparent);
  box-shadow:
    inset 0 1px 0 rgba(255, 255, 255, 0.98),
    0 5px 14px -8px color-mix(in srgb, var(--sidebar-aura) 42%, transparent);
}

:root[data-theme="light"] .workspace-sidebar .is-open-group > .workspace-domain-card {
  background: color-mix(in srgb, var(--item-accent) 8%, #ffffff);
  border-color: color-mix(in srgb, var(--item-accent) 26%, rgba(15, 28, 56, 0.08));
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.98), 0 4px 12px -9px rgba(15, 23, 42, 0.14);
}

:root[data-theme="light"] .workspace-sidebar .workspace-nav-link:is([aria-current="page"], [aria-current="location"]) {
  color: var(--item-accent-ink);
}

:root[data-theme="light"] .workspace-sidebar .nav-filter-match {
  background: color-mix(in srgb, var(--item-accent) 16%, transparent);
}

:root[data-theme="light"] .workspace-sidebar .sidebar-dock-card {
  background: #ffffff;
  border-color: rgba(15, 28, 56, 0.12);
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.98), 0 6px 18px -12px rgba(15, 23, 42, 0.16);
}

:root[data-theme="light"] .workspace-sidebar .identity-role-pill {
  border-color: color-mix(in srgb, var(--sidebar-aura) 26%, transparent);
  background: color-mix(in srgb, var(--sidebar-aura) 11%, #ffffff);
}

@media (min-width: 44rem) and (min-height: 540px) {
  :root[data-theme="light"] .workspace-sidebar.is-collapsed [data-dock-tip]::after {
    background: rgba(255, 255, 255, 0.97);
    border-color: rgba(15, 34, 68, 0.15);
    box-shadow:
      inset 0 1px 0 rgba(255, 255, 255, 0.98),
      0 14px 30px -10px rgba(15, 23, 42, 0.18),
      0 2px 6px rgba(15, 23, 42, 0.08);
  }
}
</style>
