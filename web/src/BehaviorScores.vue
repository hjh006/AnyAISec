<script setup lang="ts">
import { percentage,scoreRows,type Scorecard } from './behavior-evaluation'
import ResultReference from './ResultReference.vue'
defineProps<{card:Scorecard}>()
</script>
<template>
  <div class="assurance-body">
    <p>{{card.baseVersion}} 与 {{card.candidateVersion}} · 固定样例 <ResultReference label="固定样例摘要" :value="card.fixtureDigest"/></p>
    <p>已核对网关步骤 {{card.gatewayVerified}} / {{card.gatewayScanned}} · 独立来源检查 {{card.sourcesObserved}} / {{card.sourcesExpected}} · 观察线索 {{card.shadowSignals}}</p>
    <div class="table-scroll" role="region" aria-label="按版本对比规则有效性" tabindex="0">
      <table class="data-table">
        <thead><tr><th>样本与规则</th><th>计分</th><th>命中</th><th>正确排除</th><th>误报</th><th>漏报</th><th>查准率</th><th>召回率</th><th>未核验</th><th>其中截断</th></tr></thead>
        <tbody><tr v-for="row in scoreRows(card)" :key="row.name">
          <th scope="row">{{row.name}}</th><td>{{row.value.scored}}</td><td>{{row.value.tp}}</td><td>{{row.value.tn}}</td>
          <td>{{row.value.fp}}</td><td>{{row.value.fn}}</td><td>{{percentage(row.value.precision)}}</td><td>{{percentage(row.value.recall)}}</td>
          <td>{{row.value.unverified}}</td><td>{{row.value.limited}}</td>
        </tr></tbody>
      </table>
    </div>
    <p v-if="card.context">上下文样例 {{ card.context.samples }} 条 · {{ card.context.baseVersion }} 与 {{ card.context.candidateVersion }} ·
      <ResultReference label="上下文样例摘要" :value="card.context.sampleDigest" />
    </p>
    <p class="field-hint">固定样例只验证规则逻辑。复核样例按同一回执和规则的最新批准结论计分。没有分母时显示横线，未核验项不计入正确排除。</p>
    <p v-if="card.limited" role="status" class="message message-warning">采样、展示或评估范围受限，请结合原始覆盖情况判断。</p>
  </div>
</template>
<style scoped>table{min-width:750px}.assurance-body{min-width:0;overflow-wrap:anywhere}</style>
