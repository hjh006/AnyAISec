<script setup lang="ts">
import ResultReference from './ResultReference.vue'
import { isIssuedReference } from './activity-declaration'

defineProps<{ value?: string; label: string; empty?: string }>()
</script>

<template>
  <ResultReference v-if="value && isIssuedReference(value)" :value="value" :label="label + '引用'" />
  <span v-else>{{ value === 'unknown' ? '待核实' : value || empty || '未记录' }}</span>
</template>
