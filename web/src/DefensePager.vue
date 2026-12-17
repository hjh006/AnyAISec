<script setup lang="ts">
defineProps<{ page:number; next:number; loading:boolean; error:string; days:number; size?:number }>()
const emit = defineEmits<{ move:[direction:'previous'|'next'|'first']; reload:[] }>()
</script>
<template>
  <div v-if="error" role="alert" class="ad-banner">{{ error }}<button class="ad-link" @click="emit('reload')">重试</button></div>
  <div class="ad-pager">
    <small>近 {{ days }} 天 · 每页 {{ size || 20 }} 条{{ page > 1 ? ' · 当前页暂停自动刷新' : '' }}</small>
    <div class="ad-actions">
      <button v-if="page > 1" class="ad-link" :disabled="loading" @click="emit('move','first')">回到最新</button>
      <button class="ad-button" :disabled="loading || page === 1" @click="emit('move','previous')">上一页</button>
      <span aria-live="polite">第 {{ page }} 页</span>
      <button class="ad-button" :disabled="loading || !next" @click="emit('move','next')">下一页</button>
    </div>
  </div>
</template>
