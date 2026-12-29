<script setup lang="ts">
import { ref, shallowRef } from 'vue'
import { behaviorOperations } from './ai-agent-behavior'
import { categories } from './behavior-evaluation'
import { contextReportLimit, readContextReport, type LocalComparison } from './context-evaluation'
import ResultReference from './ResultReference.vue'

const report = shallowRef<LocalComparison>()
const error = ref('')
let version = 0
function clear() {
  version++
  report.value = undefined
  error.value = ''
}
async function inspect(event: Event) {
  clear()
  const sequence = version
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  try {
    const value = file.size <= contextReportLimit ? readContextReport(await file.text()) : undefined
    if (sequence !== version) return
    if (value) report.value = value
    else error.value = '请选择客户侧生成的上下文评测结果，文件上限 64 KiB。请核对规则版本、分组计数和样本总数。'
  } catch {
    if (sequence === version) error.value = '无法读取本地结果。'
  }
}
</script>

<template>
  <details class="assurance-details">
    <summary><strong>用本地样本核对上下文规则</strong></summary>
    <div class="assurance-body local-context">
      <p>在客户侧运行 <code>result-projector -kind context_evaluation</code>，选择生成的统计文件。仅在本页读取，关闭页面即清除。请保留原始样本在本地。</p>
      <p>候选规则额外检查同一句中的外发动作、敏感对象和外部目的地。仅供复核，不能证明已经外发。</p>
      <label class="field">选择统计结果
        <input type="file" accept=".json,application/json" @change="inspect">
      </label>
      <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
      <template v-if="report">
        <div class="page-actions">
          <strong>共 {{ report.summary.samples }} 条 · 计分 {{ report.summary.scores.base.scored }} 条</strong>
          <button class="table-link" type="button" @click="clear">清除本地结果</button>
        </div>
        <p>样本集 <ResultReference :value="report.summary.sampleDigest" label="本地样本摘要"/></p>
        <p>从 {{ report.summary.baseVersion }} 到 {{ report.summary.candidateVersion }}，误报
          {{ report.summary.scores.base.fp }} → {{ report.summary.scores.candidate.fp }}，漏报
          {{ report.summary.scores.base.fn }} → {{ report.summary.scores.candidate.fn }}。</p>
        <div class="table-scroll" role="region" aria-label="本地样例分组" tabindex="0">
          <table class="data-table">
            <thead><tr><th>应用</th><th>操作与数据</th><th>计分</th><th>命中</th><th>误报</th><th>漏报</th><th>未核验</th><th>其中截断</th></tr></thead>
            <tbody>
              <tr v-for="g in report.groups" :key="[g.applicationRef, g.operation, g.category].join('/')">
                <td><ResultReference label="应用" :value="g.applicationRef"/></td>
                <td>{{ behaviorOperations[g.operation] }} · {{ categories[g.category] }}</td>
                <td>{{ g.scores.base.scored }}</td>
                <td>{{ g.scores.base.tp }} → {{ g.scores.candidate.tp }}</td>
                <td>{{ g.scores.base.fp }} → {{ g.scores.candidate.fp }}</td>
                <td>{{ g.scores.base.fn }} → {{ g.scores.candidate.fn }}</td>
                <td>{{ g.scores.base.unverified }}</td>
                <td>{{ g.scores.base.limited }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <p class="field-hint">本地文件仅校验统计结构和计数。样本审批及来源请在客户侧核对，结果不会写入平台报告或发布审批。</p>
      </template>
    </div>
  </details>
</template>

<style scoped>
.local-context { display: grid; gap: 12px; min-width: 0; overflow-wrap: anywhere; }
.local-context > *, .local-context input { min-width: 0; max-width: 100%; }
.local-context .field { display: grid; gap: 6px; }
.local-context td { white-space: nowrap; }
.local-context td:first-child { white-space: normal; min-width: 10rem; }
</style>
