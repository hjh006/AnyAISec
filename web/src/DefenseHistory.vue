<script setup lang="ts">
import { actionNames, stamp, type DefenseOverview, type DefenseAction } from './ai-defense'
import { useDefensePage } from './useDefensePage'
import type { Workspace } from './api'
import type { DefenseQuestion } from './defense-operations'
import DefenseVerification from './DefenseVerification.vue'
import DefensePager from './DefensePager.vue'
const props = defineProps<{ overview: DefenseOverview; workspace:Workspace }>()
const emit = defineEmits<{ inspect: [number, number?]; consult: [DefenseQuestion]; sessionExpired:[] }>()
const { rows:list, page, facet:kind, next, move, load, loading, error, scroll } = useDefensePage<DefenseAction>(
  props.workspace.slug,'actions',() => props.overview.asOf,() => emit('sessionExpired'),
)
</script>
<template>
  <section v-if="overview.holds.length" class="ad-panel ad-padded">
    <h2>正在隔离 · {{ overview.holds.length }}</h2>
    <div v-for="hold in overview.holds" :key="hold.id" class="ad-between ad-block">
      <strong>凭据 #{{ hold.credentialId }}</strong><span>{{ hold.actorId ? '手动' : '自动' }}隔离 · {{ stamp(hold.until) }} 到期</span>
      <button class="ad-link" @click="emit('inspect',hold.caseId)">管理隔离</button>
    </div>
  </section>
  <DefenseVerification :workspace="workspace" :as-of="overview.asOf" @inspect="(id,refId) => emit('inspect',id,refId)" @consult="q => emit('consult',q)" @session-expired="emit('sessionExpired')" />
  <section class="ad-panel">
    <div class="ad-panel-head">
      <div><h2>最近响应</h2><p>脱敏复检记录来自网关回执，客户端交付状态需单独核对。</p></div>
      <select aria-label="响应类型" v-model="kind">
        <option value="all">全部响应</option><option value="human">人工操作</option>
        <option value="system">系统执行</option><option value="hold">隔离与解除</option><option value="repair">自动脱敏</option>
      </select>
    </div>
    <div v-if="list.length" ref="scroll" class="ad-grid-scroll" role="region" aria-label="响应记录" tabindex="0">
      <table class="ad-table ad-source-table">
        <thead><tr><th>发生时间</th><th>动作</th><th>执行方</th><th>作用范围</th><th>关联预警</th></tr></thead>
        <tbody><tr v-for="item in list" :key="item.id">
          <td>{{ stamp(item.occurredAt) }}</td>
          <td><strong>{{ actionNames[item.action] || item.action }}</strong><small v-if="item.until">原定 {{ stamp(item.until) }} 解除</small></td>
          <td>{{ item.actorId ? '成员 #' + item.actorId : '系统' }}<small v-if="item.policyRevision">策略 v{{ item.policyRevision }}</small></td>
          <td>{{ item.credentialId ? '凭据 #' + item.credentialId : item.caseId ? '关联预警' : '工作区策略' }}</td>
          <td><button v-if="item.caseId" class="ad-link" @click="emit('inspect',item.caseId)">预警 #{{ item.caseId }}</button><span v-else>—</span></td>
        </tr></tbody>
      </table>
    </div>
    <div v-else-if="!error" class="ad-empty">{{ loading ? '正在读取响应…' : '暂无符合条件的响应记录。' }}</div>
    <DefensePager :page="page" :days="90" :next="next" :loading="loading" :error="error" @move="move" @reload="load()"/>
  </section>
</template>
