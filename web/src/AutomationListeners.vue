<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import { ApiError, describeError, formatDate, mutationNeedsReadback, type Workspace } from './api'
import {
  applyListenerPolicy,
  listenerNames,
  listenerPolicyHint,
  listenerPolicyLabel,
  listenerPolicyMode,
  listenerPolicyPath,
  listenerRows,
  listenerSummary,
  parseListenerPolicy,
  reasonLabels,
  type AutomationStatus,
  type ListenerChannel,
  type ListenerPolicy,
  type ListenerPolicyMode,
  type ListenerRow,
  type ListenerSource,
} from './automation-center'
import { useWorkspaceTask } from './useWorkspaceTask'

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const { busy, error, notice, run, read, send } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const owner = computed(() => props.workspace.role === 'owner')
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'

const sources = shallowRef<ListenerRow[]>()
const statusAsOf = ref('')
const filter = ref<'' | ListenerChannel>('')
const current = ref('')
const mode = ref<ListenerPolicyMode | ''>('')
const draftTouched = ref(false)
const readingKeys = ref<Record<string, boolean>>({})
const verifiedAt = ref<Record<string, string>>({})
const policyErrors = ref<Record<string, string>>({})

let refreshEpoch = 0
const rowSeq = new Map<string, number>()

const channels: { id: '' | ListenerChannel; label: string }[] = [
  { id: '', label: '全部通道' },
  { id: 'otlp', label: listenerNames.otlp },
  { id: 'gateway', label: listenerNames.gateway },
  { id: 'security_events', label: listenerNames.security_events },
]

const channelOptions = computed(() => {
  const all = sources.value || []
  return channels.map(option => ({
    ...option,
    count: option.id ? all.filter(item => item.channel === option.id).length : all.length,
  }))
})

const visible = computed(() => sources.value?.filter(item => !filter.value || item.channel === filter.value) || [])
const summary = computed(() => listenerSummary(visible.value))
const selected = computed(() => visible.value.find(item => item.key === current.value))
const draftRequireActivity = computed<boolean | undefined>(() =>
  mode.value === 'required' ? true : mode.value === 'optional' ? false : undefined,
)
const unchanged = computed(() =>
  selected.value?.requireActivity !== undefined && draftRequireActivity.value === selected.value.requireActivity,
)
const canSave = computed(() =>
  Boolean(selected.value && owner.value && !busy.value && draftRequireActivity.value !== undefined && !unchanged.value),
)

function closeDetail() {
  current.value = ''
  mode.value = ''
  draftTouched.value = false
}

function selectFilter(next: '' | ListenerChannel) {
  filter.value = next
  if (current.value && !visible.value.some(item => item.key === current.value)) closeDetail()
}

function setKeyFlag(target: typeof readingKeys, key: string, value: boolean) {
  const next = { ...target.value }
  if (value) next[key] = true
  else delete next[key]
  target.value = next
}

function setKeyText(target: typeof policyErrors, key: string, value: string) {
  const next = { ...target.value }
  if (value) next[key] = value
  else delete next[key]
  target.value = next
}

async function readPolicy(source: ListenerRow, syncDraft = false) {
  const key = source.key
  const epoch = refreshEpoch
  const seq = (rowSeq.get(key) || 0) + 1
  rowSeq.set(key, seq)
  setKeyFlag(readingKeys, key, true)
  setKeyText(policyErrors, key, '')
  try {
    const result = await read<ListenerPolicy>(listenerPolicyPath(source.channel, source.id))
    if (epoch !== refreshEpoch || rowSeq.get(key) !== seq) return
    const confirmed = parseListenerPolicy(result, source.channel, source.id)
    if (confirmed === undefined) {
      setKeyText(policyErrors, key, '服务端返回的监听策略格式无效，请重试。')
      return
    }
    if (sources.value) {
      sources.value = applyListenerPolicy(sources.value, source.channel, source.id, confirmed)
    }
    setKeyText(verifiedAt, key, new Date().toISOString())
    if (syncDraft && current.value === key && !draftTouched.value) {
      mode.value = listenerPolicyMode(confirmed)
    }
  } catch (cause) {
    if (cause instanceof DOMException && cause.name === 'AbortError') return
    if (cause instanceof ApiError && cause.status === 401) {
      emit('sessionExpired')
      return
    }
    if (epoch === refreshEpoch && rowSeq.get(key) === seq) {
      setKeyText(policyErrors, key, describeError(cause))
    }
  } finally {
    if (rowSeq.get(key) === seq) setKeyFlag(readingKeys, key, false)
  }
}

function toggleRow(source: ListenerRow) {
  if (current.value === source.key) {
    closeDetail()
    return
  }
  current.value = source.key
  mode.value = listenerPolicyMode(source.requireActivity)
  draftTouched.value = false
  void readPolicy(source, true)
}

async function refresh() {
  const [state, runtime, events] = await Promise.all([
    read<AutomationStatus>('/automation/status'),
    read<{ items: ListenerSource[] }>('/api-security/runtime/sources'),
    read<{ items: ListenerSource[] }>('/operations/sources'),
  ])
  refreshEpoch += 1
  readingKeys.value = {}
  policyErrors.value = {}
  verifiedAt.value = {}
  statusAsOf.value = state.asOf || ''
  sources.value = listenerRows(state, runtime.items || [], events.items || [])
  closeDetail()
}

function save() {
  const source = selected.value
  const requireActivity = draftRequireActivity.value
  if (!source || !owner.value || requireActivity === undefined || unchanged.value) return
  return run(async () => {
    try {
      await send<void>('/automation/listeners/policy', {
        sourceId: source.id,
        channel: source.channel,
        requireActivity,
      }, 'PUT')
    } catch (cause) {
      if (mutationNeedsReadback(cause)) void readPolicy(source, false)
      throw cause
    }

    try {
      const [policyRes, state, runtime, events] = await Promise.all([
        read<ListenerPolicy>(listenerPolicyPath(source.channel, source.id)),
        read<AutomationStatus>('/automation/status'),
        read<{ items: ListenerSource[] }>('/api-security/runtime/sources'),
        read<{ items: ListenerSource[] }>('/operations/sources'),
      ])
      const confirmed = parseListenerPolicy(policyRes, source.channel, source.id)
      let nextRows = listenerRows(state, runtime.items || [], events.items || [])
      if (confirmed !== undefined) {
        nextRows = applyListenerPolicy(nextRows, source.channel, source.id, confirmed)
      }
      refreshEpoch += 1
      readingKeys.value = {}
      policyErrors.value = {}
      verifiedAt.value = confirmed !== undefined ? { [source.key]: new Date().toISOString() } : {}
      statusAsOf.value = state.asOf || ''
      sources.value = nextRows
      const finalValue = confirmed ?? nextRows.find(row => row.key === source.key)?.requireActivity
      closeDetail()
      if (finalValue === requireActivity) {
        notice.value = `${source.name}（${listenerNames[source.channel]} #${source.id}）已保存为「${listenerPolicyLabel(requireActivity)}」，已从服务端回读确认。`
      } else if (finalValue !== undefined) {
        notice.value = `已提交更改，服务端当前回读为「${listenerPolicyLabel(finalValue)}」，请核对是否有并发修改。`
      } else {
        notice.value = `${source.name}（${listenerNames[source.channel]} #${source.id}）已保存为「${listenerPolicyLabel(requireActivity)}」。`
      }
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 401) throw cause
      error.value = `要求已提交保存，但回读最新状态失败：${describeError(cause)} 请点击「刷新」核对结果。`
    }
  })
}

onMounted(() => run(refresh))
</script>
<template>
  <div class="ac-stack" :aria-busy="busy">
    <section class="ac-sheet">
      <header class="ac-bar">
        <div>
          <h2>监听与活动要求</h2>
          <p>已保存要求与当前运行状态相互独立，没有业务观测也可读取。监听心跳用于确认节点在线。</p>
        </div>
        <div class="ac-actions">
          <div class="ac-options" role="group" aria-label="按监听通道筛选">
            <button
              v-for="option in channelOptions"
              :key="option.id || 'all'"
              type="button"
              :disabled="busy"
              :aria-pressed="filter === option.id"
              @click="selectFilter(option.id)"
            >
              {{ option.label }} {{ option.count }}
            </button>
          </div>
          <button class="button button-secondary" type="button" :disabled="busy" @click="run(refresh)">
            {{ busy ? '刷新中…' : '刷新' }}
          </button>
        </div>
      </header>

      <div v-if="sources?.length" class="ac-facts">
        <div>
          <span>当前范围来源</span>
          <strong>{{ summary.total }}</strong>
        </div>
        <div>
          <span>每天需有业务活动</span>
          <strong>{{ summary.required }}</strong>
        </div>
        <div>
          <span>允许静默监听</span>
          <strong>{{ summary.optional }}</strong>
        </div>
        <div v-if="summary.unknown">
          <span>待回读要求</span>
          <strong class="ac-warn">{{ summary.unknown }}</strong>
        </div>
        <div v-else>
          <span>当前运行状态</span>
          <strong>
            {{ summary.attention ? summary.attention + ' 项待处理' : summary.listening ? summary.listening + ' 项静默监听中' : '无运行提醒' }}
          </strong>
        </div>
      </div>

      <p v-if="notice" role="status" class="message message-success">{{ notice }}</p>
      <p v-if="error" role="alert" class="message message-error">{{ error }}{{ sources ? ' 当前显示上次读取的结果。' : '' }}</p>
      <p v-if="!owner" class="ac-info-note">当前为只读权限，可查看并按来源回读已保存要求；修改监听策略需由工作区负责人操作。</p>

      <div v-if="visible.length" class="ac-scroll ac-expandable" tabindex="0" role="region" aria-label="监听来源与策略">
        <table class="ac-table ac-listener-table">
          <thead>
            <tr>
              <th scope="col">来源</th>
              <th scope="col">通道</th>
              <th scope="col">已保存要求</th>
              <th scope="col">运行状态</th>
              <th scope="col">最近业务观测</th>
              <th scope="col">操作</th>
            </tr>
          </thead>
          <tbody>
            <template v-for="item in visible" :key="item.key">
              <tr :class="{ 'ac-selected': current === item.key }">
                <th scope="row">
                  {{ item.name }}
                  <small>来源 #{{ item.id }}</small>
                </th>
                <td>{{ listenerNames[item.channel] }}</td>
                <td>
                  <div v-if="item.requireActivity !== undefined" class="ac-policy-cell">
                    <span class="ac-policy-tag" :class="item.requireActivity ? 'is-required' : 'is-optional'">
                      <i></i>{{ listenerPolicyLabel(item.requireActivity) }}
                    </span>
                    <small>{{ listenerPolicyHint(item.requireActivity) }}</small>
                  </div>
                  <div v-else class="ac-policy-cell">
                    <div class="ac-policy-inline">
                      <span class="ac-chip is-warm">暂未读取</span>
                      <button
                        type="button"
                        class="ac-link"
                        :disabled="busy || readingKeys[item.key]"
                        @click="readPolicy(item, current === item.key)"
                      >
                        {{ readingKeys[item.key] ? '回读中…' : '回读要求' }}
                      </button>
                    </div>
                    <small v-if="policyErrors[item.key]" class="ac-warn">{{ policyErrors[item.key] }}</small>
                    <small v-else>{{ listenerPolicyHint(undefined) }}</small>
                  </div>
                </td>
                <td>
                  <span v-if="item.reason" class="ac-chip is-warm">{{ reasonLabels[item.reason] || '待核对' }}</span>
                  <span v-else-if="item.listening" class="ac-chip is-blue">静默监听中</span>
                  <span v-else-if="item.lastSeen" class="ac-chip is-good">正常</span>
                  <span v-else class="ac-faint">暂无业务观测</span>
                </td>
                <td class="ac-time">{{ item.lastSeen ? formatDate(item.lastSeen) : '暂无记录' }}</td>
                <td>
                  <button
                    type="button"
                    class="ac-link"
                    :disabled="busy"
                    :aria-expanded="item.key === current"
                    @click="toggleRow(item)"
                  >
                    {{ item.key === current ? '收起' : owner ? '调整要求' : '核对要求' }}
                  </button>
                </td>
              </tr>

              <tr v-if="selected?.key === item.key" class="ac-detail-row">
                <td colspan="6">
                  <form v-if="owner" class="ac-form ac-row-detail ac-policy-detail" @submit.prevent="save">
                    <fieldset :disabled="busy">
                      <div class="ac-policy-head">
                        <div>
                          <legend>{{ item.name }} · 活动要求配置</legend>
                          <p class="ac-meta">{{ listenerNames[item.channel] }} · 来源 #{{ item.id }}</p>
                        </div>
                        <div class="ac-policy-sync">
                          <span v-if="readingKeys[item.key]" role="status" class="ac-meta">正在从服务端回读…</span>
                          <span v-else-if="verifiedAt[item.key]" class="ac-chip is-good">
                            已回读 · {{ formatDate(verifiedAt[item.key], true).split(' ').at(-1) }}
                          </span>
                          <span v-else-if="item.requireActivity !== undefined" class="ac-meta">
                            已保存：{{ listenerPolicyLabel(item.requireActivity) }}
                          </span>
                          <button
                            type="button"
                            class="ac-link"
                            :disabled="busy || readingKeys[item.key]"
                            @click="readPolicy(item, true)"
                          >
                            重新回读
                          </button>
                        </div>
                      </div>

                      <p v-if="policyErrors[item.key]" role="alert" class="ac-warning">
                        按来源回读失败：{{ policyErrors[item.key] }}
                        <button type="button" class="ac-link" :disabled="busy || readingKeys[item.key]" @click="readPolicy(item, true)">重试</button>
                      </p>

                      <div class="ac-policy-choices" role="radiogroup" :aria-label="'为 ' + item.name + ' 选择活动要求'">
                        <label class="ac-policy-card">
                          <input
                            type="radio"
                            required
                            value="optional"
                            v-model="mode"
                            :name="'activity-' + item.key"
                            @change="draftTouched = true"
                          />
                          <div class="ac-policy-card-body">
                            <div class="ac-policy-card-title">
                              <strong>允许静默监听</strong>
                              <span v-if="item.requireActivity === false" class="ac-chip is-blue">当前已保存</span>
                            </div>
                            <p>适合低频或偶发上报的来源。只要监听心跳正常，无业务观测不会触发提醒。</p>
                          </div>
                        </label>

                        <label class="ac-policy-card">
                          <input
                            type="radio"
                            required
                            value="required"
                            v-model="mode"
                            :name="'activity-' + item.key"
                            @change="draftTouched = true"
                          />
                          <div class="ac-policy-card-body">
                            <div class="ac-policy-card-title">
                              <strong>每天需有业务活动</strong>
                              <span v-if="item.requireActivity === true" class="ac-chip is-good">当前已保存</span>
                            </div>
                            <p>适合持续上报的核心来源。超过 24 小时未收到业务结果时将触发提醒。</p>
                          </div>
                        </label>
                      </div>

                      <div class="ac-policy-bar">
                        <div class="ac-actions">
                          <button type="submit" class="button button-primary" :disabled="!canSave">保存要求</button>
                          <button type="button" class="ac-link" @click="closeDetail">取消</button>
                        </div>
                        <span class="ac-meta">
                          <template v-if="unchanged">当前选择与服务端已保存要求一致。</template>
                          <template v-else-if="draftRequireActivity !== undefined">
                            保存后将设为「{{ listenerPolicyLabel(draftRequireActivity) }}」并自动从服务端回读确认。
                          </template>
                          <template v-else>请选择该来源的活动要求。</template>
                        </span>
                      </div>
                    </fieldset>
                  </form>

                  <div v-else class="ac-row-detail ac-policy-detail ac-policy-readonly">
                    <div class="ac-policy-head">
                      <div>
                        <h3>{{ item.name }} · 已保存要求核对</h3>
                        <p class="ac-meta">{{ listenerNames[item.channel] }} · 来源 #{{ item.id }}</p>
                      </div>
                      <div class="ac-policy-sync">
                        <span v-if="readingKeys[item.key]" role="status" class="ac-meta">正在从服务端回读…</span>
                        <span v-else-if="verifiedAt[item.key]" class="ac-chip is-good">
                          已回读 · {{ formatDate(verifiedAt[item.key], true).split(' ').at(-1) }}
                        </span>
                        <button
                          type="button"
                          class="ac-link"
                          :disabled="busy || readingKeys[item.key]"
                          @click="readPolicy(item, false)"
                        >
                          重新回读
                        </button>
                        <button type="button" class="ac-link" @click="closeDetail">收起</button>
                      </div>
                    </div>

                    <p v-if="policyErrors[item.key]" role="alert" class="ac-warning">
                      按来源回读失败：{{ policyErrors[item.key] }}
                    </p>

                    <div class="ac-policy-readonly-body">
                      <span
                        v-if="item.requireActivity !== undefined"
                        class="ac-policy-tag"
                        :class="item.requireActivity ? 'is-required' : 'is-optional'"
                      >
                        <i></i>{{ listenerPolicyLabel(item.requireActivity) }}
                      </span>
                      <span v-else class="ac-chip is-warm">暂未读取</span>
                      <p>{{ listenerPolicyHint(item.requireActivity) }}</p>
                    </div>
                    <p class="ac-meta">运行状态与已保存要求相互独立。仅工作区负责人可修改监听策略。</p>
                  </div>
                </td>
              </tr>
            </template>
          </tbody>
        </table>
      </div>

      <div v-else-if="!error" role="status" class="ac-empty">
        <template v-if="busy">正在读取监听来源与策略…</template>
        <template v-else-if="sources?.length && filter">
          <p>当前通道（{{ listenerNames[filter] }}）下暂无可用的监听来源。</p>
          <button type="button" class="ac-link" @click="selectFilter('')">查看全部通道</button>
        </template>
        <template v-else>
          <p>当前工作区暂无可用的监听来源。</p>
        </template>
      </div>

      <footer class="ac-foot">
        <span>
          静默监听需要近 3 分钟内的有效心跳。
          <template v-if="statusAsOf">状态更新于 {{ formatDate(statusAsOf, true).split(' ').at(-1) }}。</template>
        </span>
        <div class="ac-actions">
          <a class="ac-link" :href="home + 'api-security/runtime'">运行观测</a>
          <a class="ac-link" :href="home + 'operations?tab=sources'">事件来源</a>
        </div>
      </footer>
    </section>
  </div>
</template>
