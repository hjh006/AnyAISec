<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { count, lanes, origins, signals, operationNames, stageLabels, defenseScope, labels, stamp, defenseOutcome, type DefenseOverview, type DefenseCases } from './ai-defense'
import Icon from './Icon.vue'

type Filters = { state: string; lane: string; priority: string; origin: string; page: number; limit: number }
const props = defineProps<{ overview: DefenseOverview; filters: Filters; rows?: DefenseCases; root: string; loading: boolean }>()
const emit = defineEmits<{ filter: [Partial<Filters>]; inspect: [number] }>()
const caseNumber = ref('')
function jump() {
  const n = Number(caseNumber.value.replace(/^#/, ''))
  if (Number.isSafeInteger(n) && n>0) emit('inspect', n)
}
const expanded = ref(false)
const refinements = computed(() => [props.filters.priority,props.filters.origin,props.filters.state !== "active"].filter(Boolean).length)
const table = ref<HTMLElement>()
const maxPage = computed(() => Math.max(1, Math.ceil((props.rows?.total || 0)/props.filters.limit)))
const changed = computed(() => props.filters.lane || props.filters.priority || props.filters.origin || props.filters.state !== 'active')
const states = [['active','未结案'],['open','待处理'],['acknowledged','处理中'],['held','隔离中'],['resolved','已结案'],['','全部']]
function reset() { emit('filter', { state:'active', origin:'', priority:'', lane:'' }) }
function select(key: keyof Omit<Filters, 'page'|'limit'>, e: Event) {
  emit('filter', { [key]: (e.target as HTMLSelectElement).value })
}
function changePage(page: number) {
  if (page < 1 || page > maxPage.value) return
  emit('filter', { page })
}
watch(() => props.filters, () => table.value?.scrollTo(0,0))
</script>

<template>
  <section class="ad-panel ad-queue" aria-label="风险预警队列">
    <div class="ad-tools">
      <div class="ad-group" aria-label="按防护范围筛选">
        <button :aria-pressed="!filters.lane" @click="emit('filter', { lane: '' })">全部范围</button>
        <button v-for="(name,key) in lanes" :key="key" :aria-pressed="filters.lane === key" @click="emit('filter', { lane: key })">
          {{ key === 'coverage' ? '防护缺口' : name }}
          <small v-if="filters.state === 'active' && !filters.priority && !filters.origin">{{ count(overview.metrics[key as 'ai' | 'data' | 'coverage']) }}</small>
        </button>
      </div>
      <button class="ad-button ad-toggle-filters" aria-controls="ad-refine" :aria-expanded="expanded" @click="expanded=!expanded"><Icon name="filter"/>{{ expanded ? '收起筛选' : '更多筛选' }}{{ refinements ? ' · ' + refinements : '' }}</button>
      <div id="ad-refine" class="ad-actions" :class="{ 'is-expanded': expanded }">
        <form class="ad-jump" role="search" aria-label="按预警编号调查" @submit.prevent="jump">
          <input v-model.trim="caseNumber" type="text" inputmode="numeric" maxlength="17" pattern="#?[1-9][0-9]{0,15}" placeholder="预警编号" aria-label="预警编号" required />
          <button type="submit" class="ad-link" aria-label="打开指定预警" title="打开指定预警"><Icon name="search"/></button>
        </form>
        <select aria-label="处理状态" :value="filters.state" @change="select('state',$event)">
          <option v-for="[id,name] in states" :key="id" :value="id">{{ id ? name : '全部状态' }}</option>
        </select>
        <select aria-label="优先级" :value="filters.priority" @change="select('priority',$event)">
          <option value="">全部优先级</option>
          <option value="1">P1 紧急</option><option value="2">P2 重要</option><option value="3">P3 关注</option>
        </select>
        <select aria-label="预警来源" :value="filters.origin" @change="select('origin',$event)">
          <option value="">全部来源</option><option v-for="(name,key) in origins" :key="key" :value="key">{{ name }}</option>
        </select>
        <button v-if="changed" class="ad-link" @click="reset">重置</button>
      </div>
    </div>
    <div ref="table" class="ad-grid-scroll" tabindex="0" role="region" aria-label="预警明细" :aria-busy="loading">
      <table v-if="rows?.items?.length" class="ad-table ad-events">
        <thead><tr>
          <th class="ad-w-p">优先级</th><th>风险与环节</th><th>来源与范围</th><th>防护结果</th>
          <th class="ad-num">命中</th><th>最近命中</th><th class="ad-w-act">操作</th>
        </tr></thead>
        <tbody>
          <tr v-for="item in rows.items" :key="item.id" @click="emit('inspect', item.id)">
            <td class="ad-w-p"><span class="ad-priority" :data-p="item.priority">P{{ item.priority }}</span></td>
            <td class="ad-risk-name">
              <strong>{{ signals[item.signal] || item.signal }}</strong>
              <small :title="labels(item.categories)">{{ operationNames[item.operation] || item.operation }} · {{ labels(item.categories) || lanes[item.lane] }}</small>
            </td>
            <td class="ad-risk-source">
              <span>{{ origins[item.origin] }}</span>
              <small :title="defenseScope(item, overview.observers)">{{ defenseScope(item, overview.observers) }}</small>
            </td>
            <td class="ad-risk-state">
              <span class="ad-dot" :data-tone="item.hold ? 'warn' : item.denied === item.hits || item.state === 'resolved' ? 'good' : 'normal'">{{ defenseOutcome(item) }}</span>
              <small>{{ item.state === 'resolved' ? '预警 #' + item.id : stageLabels[item.state] }}</small>
            </td>
            <td class="ad-num"><strong>{{ count(item.hits) }}</strong><small v-if="item.denied && item.denied < item.hits">阻断 {{ count(item.denied) }}</small></td>
            <td class="ad-risk-time" :title="stamp(item.lastSeen)">
              <time :datetime="item.lastSeen">{{ stamp(item.lastSeen).slice(-8) }}</time>
              <small>{{ stamp(item.lastSeen).slice(0,5) }}</small>
            </td>
            <td class="ad-w-act">
              <button class="ad-link" :aria-label="'调查 ' + signals[item.signal] + '，预警 #' + item.id" @click.stop="emit('inspect',item.id)">
                {{ item.state === 'resolved' ? '回看' : '调查' }}<Icon name="arrow" />
              </button>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-else-if="loading" role="status" class="ad-empty">正在读取预警…</div>
      <div v-else-if="rows" class="ad-empty">
        <svg viewBox="0 0 88 60" width="88" height="60" fill="none" aria-hidden="true">
          <ellipse cx="44" cy="44" rx="40" ry="11" fill="var(--accent-soft)"/>
          <path d="m13 35 31-12 30 12-30 13Z" stroke="currentColor" opacity=".5"/>
          <rect x="21" y="8" width="45" height="31" rx="5" fill="var(--surface-solid)" stroke="currentColor" stroke-width="1.6"/>
          <path d="M27 24h8l5-9 6 16 5-7h9" stroke="currentColor" stroke-width="2" stroke-linejoin="round"/>
        </svg>
        <strong>{{ changed ? '没有符合条件的预警' : '暂无需要跟进的预警' }}</strong>
        <p>{{ changed ? '可放宽筛选条件，或查看其他处理状态。' : '这里汇总风险命中和采集异常。请定期核对来源覆盖与最近业务事件。' }}</p>
        <button v-if="changed" class="ad-link" @click="reset">重置筛选</button>
        <a v-else class="ad-link" :href="root + '?tab=collection'">查看采集覆盖 <Icon name="arrow"/></a>
      </div>
    </div>
    <footer v-if="rows?.total" class="ad-pager">
      <span>共 {{ count(rows.total) }} 条预警</span>
      <div class="ad-actions">
        <select aria-label="每页数量" :value="filters.limit" @change="emit('filter', { limit: Number(($event.target as HTMLSelectElement).value) })">
          <option v-for="size in [15,30,50]" :key="size" :value="size">{{ size }} 条 / 页</option>
        </select>
        <button class="ad-button" :disabled="filters.page === 1 || loading" @click="changePage(filters.page-1)">上一页</button>
        <span>{{ filters.page }} / {{ maxPage }}</span>
        <button class="ad-button" :disabled="filters.page === maxPage || loading" @click="changePage(filters.page+1)">下一页</button>
      </div>
    </footer>
  </section>
</template>
