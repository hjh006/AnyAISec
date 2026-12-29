<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { DataScope } from './ai-risk-graph'
import { pathReasons } from './ai-data-links'
const props = defineProps<{ scopes: DataScope[]; focus?: string }>()
const emit = defineEmits<{ choose: [id:string] }>()
const limit = ref(5)
const atFocus = ref(false)
const sample = computed(() => !props.focus || !atFocus.value ? props.scopes : props.scopes.filter(s =>
  [s.asset,s.document,s.application].includes(props.focus!) || s.paths?.some(p => [p.target,p.principal].includes(props.focus!))))
const short = (id:string) => '…' + id.slice(-10)
watch([sample,atFocus], () => { limit.value = 5 })
</script>

<template>
  <details class="assurance-details data-paths">
    <summary><strong>已复核的资产来源与路径（{{ scopes.length }}）</strong></summary>
    <div class="assurance-body">
      <p class="field-hint">每组按同一资产、资料和应用核对。路径表示目录条件，真实访问和工具执行请另查回执。</p>
      <label v-if="focus"><input v-model="atFocus" type="checkbox" /> 仅显示当前节点关联的来源</label>
      <p v-if="!sample.length" class="field-hint">该节点没有直接复核记录。</p>
      <article v-for="s in sample.slice(0,limit)" :key="s.ref">
        <div class="scope-items">
          <template v-for="(id,i) in [s.asset,s.document,s.application]" :key="id">
            <span v-if="i" aria-hidden="true">→</span>
            <button v-if="focus" type="button" class="table-link" :title="id" @click="emit('choose',id)">{{ ['资产','资料','应用'][i] }} {{ short(id) }}</button>
            <span v-else :title="id">{{ ['资产','资料','应用'][i] }} {{ short(id) }}</span>
          </template>
        </div>
        <p v-if="s.categoryGap" class="message message-warning">资料声明未覆盖资产分类，请先核对分类差异。</p>
        <p v-for="(p,j) in s.paths" :key="j" class="field-hint">
          <span :title="p.principal">主体 {{ short(p.principal) }}</span> →
          <span :title="p.target">{{ p.kind === 'model' ? '模型' : '工具' }} {{ short(p.target) }}</span> · {{ pathReasons[p.reason] || '待核实' }}
        </p>
        <p v-if="s.truncated" class="field-hint">本组仅覆盖部分路径。</p>
        <p v-else-if="!s.paths?.length" class="field-hint">未找到共同主体下的模型或工具路径。</p>
      </article>
      <button v-if="sample.length>limit" type="button" class="table-link" @click="limit+=5">更多来源（剩余 {{ sample.length-limit }} 组）</button>
    </div>
  </details>
</template>

<style scoped>
.data-paths { background: var(--surface); overflow-wrap: anywhere; }
.data-paths article { border-top: 1px solid var(--line); padding-block: 10px; }
.scope-items { display: flex; gap: 6px 12px; align-items: center; flex-wrap: wrap; }
</style>
