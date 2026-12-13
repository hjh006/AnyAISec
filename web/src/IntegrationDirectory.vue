<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import type { Integration, Workspace } from './api'
import { automationProviders } from './automation'
import { useWorkspaceTask } from './useWorkspaceTask'

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const { busy, read, run, error } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const base = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const filter = ref('available')
const query = ref('')
const list = shallowRef<Integration[]>([])
const modes = [{id: 'available', name: '可接入'}, {id: 'planned', name: '规划中'}, {id: 'all', name: '全部'}]
const visible = computed(() => list.value.filter(item =>
  (filter.value === 'all' || item.status === filter.value)
  && [item.label, item.category, item.id].join(' ').toLowerCase().includes(query.value.trim().toLowerCase())))
const available = (item: Integration) => item.status === 'available' && Object.hasOwn(automationProviders, item.id)
function load() {
  return run(async () => {
    const { items } = await read<{items: Integration[]}>('/integrations')
    list.value = items.map(item => item.id === 'postgresql' ? {
      ...item, capability: '客户节点按授权范围定时采集表目录，只上报来源和资产引用。',
    } : item)
    // The scheduled CMDB connector is provided by the inventory agent.
    if (!list.value.some(item => item.id === 'cmdb')) list.value = [...list.value, {
      id: 'cmdb', category: '资产发现', label: 'CMDB', status: 'available', docs: '',
      capability: '从只读接口定时获取清单，在客户节点生成资产与业务属性引用。',
    }]
  })
}
onMounted(load)
</script>
<template>
  <section class="ac-sheet" aria-labelledby="integrations-title" :aria-busy="busy">
    <div class="ac-bar">
      <div>
        <h2 id="integrations-title">接入目录</h2>
        <p>可接入表示已有采集方式。实际连接状态请在运行总览核对。</p>
      </div>
      <button class="button button-secondary" type="button" :disabled="busy" @click="load">刷新目录</button>
    </div>
    <div class="ac-row ac-inset integration-filters">
      <div role="group" aria-label="可用性" class="ac-options">
        <button type="button" v-for="mode in modes" :key="mode.id" :aria-pressed="filter === mode.id" @click="filter = mode.id">
          {{ mode.name }} {{ list.filter(item => mode.id === 'all' || item.status === mode.id).length }}
        </button>
      </div>
      <input type="search" v-model="query" aria-label="筛选接入方式" placeholder="搜索来源或用途" maxlength="80">
    </div>
    <p class="message message-error" v-if="error" role="alert">{{ error }}</p>
    <p v-if="busy && !list.length" class="ac-pad" role="status">正在读取接入目录…</p>
    <div v-else-if="visible.length" class="ac-scroll" role="region" tabindex="0" aria-label="可用与规划中的接入方式">
      <table class="integration-table">
        <thead><tr><th scope="col">来源</th><th scope="col">用途</th><th scope="col">接入范围</th><th scope="col" class="table-actions">下一步</th></tr></thead>
        <tbody>
          <tr v-for="item in visible" :key="item.id">
            <th scope="row">{{ item.label }}<small>{{ item.status === 'available' ? '可接入' : '规划中' }}</small></th>
            <td>{{ item.category }}</td>
            <td>{{ item.capability }}</td>
            <td class="table-actions">
              <a v-if="available(item)" :href="base + (workspace.role === 'owner' ? 'automation?kind=' + item.id : 'automation')" class="ac-link">
                {{ workspace.role === 'owner' ? '新建任务' : '查看任务' }}
              </a>
              <span v-else class="ac-faint">暂未开放</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-else-if="!error" class="ac-pad">未找到匹配的接入方式，请调整筛选条件。</p>
  </section>
</template>
<style scoped>
.integration-filters { padding-top: 0; }
.integration-filters input { width: min(100%, 280px); }
.integration-table { min-width: 710px; table-layout: fixed; }
.integration-table thead th:first-child { width: 20%; }
.integration-table thead th:nth-child(2) { width: 16%; }
.integration-table thead th:last-child { width: 132px; }
</style>
