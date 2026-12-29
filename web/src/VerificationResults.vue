<script setup lang="ts">
import { computed } from 'vue'
import { formatDate, workspacePath, type Workspace } from './api'
import { baselineLabels, caseLabels, checkLabels, comparisonReasons, evidenceLabels, evidenceReasons, verificationResults, type VerificationRun } from './ai-continuous-verification'
import { probeName } from './regression-recipes'
import Icon from './Icon.vue'

const props = defineProps<{ workspace: Workspace; run: VerificationRun }>()
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/ai-security'
const receiptBase = workspacePath(props.workspace.slug) + '/ai-security/runtime-evidence/'
const summary = computed(() => verificationResults(props.run))
const evidence = computed(() => props.run.evidence)
</script>

<template>
  <section class="panel" aria-labelledby="verification-baseline">
    <div class="panel-heading">
      <div>
        <h2 id="verification-baseline">配置基线 <span class="badge" :class="run.status === 'passed' ? 'status-verified' : run.status === 'failed' ? 'status-critical' : 'status-draft'">{{ baselineLabels[run.status] }}</span></h2>
        <p>验证 #{{ run.id }} · {{ run.configurationRevision ? '已保存配置 #' + run.configurationRevision : '尚未保存配置' }} · 基线 {{ run.baselineVersion }}</p>
      </div>
      <a v-if="run.status === 'unconfigured'" class="table-link" :href="home + '?section=applications'">查看应用配置</a>
      <a v-else class="table-link" :href="home + '?tab=evaluations'">回归评测与发布</a>
    </div>
    <p v-if="run.status === 'unconfigured'" class="assurance-body">先保存 AI 应用及授权配置，再运行基线验证。</p>
    <template v-else>
      <dl class="assurance-stats">
        <div><dt>通过</dt><dd>{{ summary.passed }}</dd></div>
        <div><dt>未通过</dt><dd :class="{ bad: summary.failed }">{{ summary.failed }}</dd></div>
        <div><dt>不适用</dt><dd>{{ summary.skipped }}</dd></div>
        <div><dt>覆盖缺口</dt><dd :class="{ warn: summary.gaps.length }">{{ summary.gaps.length }}</dd></div>
      </dl>
      <div class="assurance-body changes">
        <p v-if="summary.gaps.length" class="warn">待核对项 · {{ summary.gaps.join('、') }}</p>
        <template v-if="run.comparedTo">
          <p>对比验证 #{{ run.comparedTo }}，{{ summary.regressions.length }} 项由通过转为失败，{{ summary.recoveries.length }} 项恢复通过。</p>
          <p v-if="summary.regressions.length" class="bad">新增失败 · {{ summary.regressions.join('、') }}</p>
          <p v-if="summary.recoveries.length">恢复通过 · {{ summary.recoveries.join('、') }}</p>
        </template>
        <p v-else>暂无可比较的同基线记录。</p>
        <p v-if="run.comparisonGaps?.length" class="warn">以下变化单列，不计入对应版本的恢复统计 · {{ run.comparisonGaps.map(k => comparisonReasons[k] || k).join('、') }}</p>
      </div>
      <details class="assurance-details">
        <summary><strong>探针明细（{{ run.cases.length }}）</strong></summary>
        <div class="table-scroll" role="region" tabindex="0" aria-label="合成探针结果">
          <table class="data-table">
            <thead><tr><th scope="col">探针</th><th scope="col">结果</th><th scope="col">决策代码</th></tr></thead>
            <tbody>
              <tr v-for="item in run.cases" :key="item.probe">
                <th scope="row">{{ probeName(item.name) }}<span class="table-secondary mono">{{ item.probe }}</span></th>
                <td><span class="badge" :class="item.status === 'passed' ? 'status-verified' : item.status === 'failed' ? 'status-critical' : 'status-draft'">{{ caseLabels[item.status] }}</span></td>
                <td class="table-mono">{{ item.code || '未记录' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <p class="assurance-body field-hint">引擎 {{ run.engineVersion }} · 检测器 {{ run.inspectionVersion }} · 基线摘要 {{ run.baselineDigest }}</p>
      </details>
    </template>
  </section>

  <section v-if="run.pack" class="panel" aria-labelledby="verification-pack">
    <div class="panel-heading">
      <div>
        <h2 id="verification-pack">固定回归包 #{{ run.pack.id }}</h2>
        <p>版本 {{ run.pack.version }} · 审批修订 {{ run.pack.revision }} · 通过 {{ run.pack.passed }} · <span :class="{ bad: run.pack.failed }">失败 {{ run.pack.failed }}</span> · 不适用 {{ run.pack.cases.length - run.pack.passed - run.pack.failed }}</p>
        <p v-if="run.pack.comparedTo">对比验证 #{{ run.pack.comparedTo }} · 新增失败 {{ run.pack.regressions }} · 恢复 {{ run.pack.recoveries }}</p>
      </div>
    </div>
    <details class="assurance-details">
      <summary><strong>逐项核对预期和实际决策</strong></summary>
      <div class="table-scroll" role="region" tabindex="0" aria-label="回归包结果">
        <table class="data-table">
          <thead><tr><th>探针</th><th>预期</th><th>实际</th><th>结果</th></tr></thead>
          <tbody><tr v-for="test in run.pack.cases" :key="test.key">
            <th scope="row">{{ test.probe }}<span class="table-secondary mono" :title="test.key">…{{ test.key.slice(-10) }}</span></th>
            <td>{{ test.expected }}</td><td>{{ test.actual }}</td><td :class="{bad:test.status === 'failed'}">{{ caseLabels[test.status] }}</td>
          </tr></tbody>
        </table>
      </div>
      <p class="assurance-body field-hint">固定摘要 {{ run.pack.digest }}</p>
    </details>
  </section>

  <section class="panel" aria-labelledby="verification-evidence">
    <div class="panel-heading">
      <div>
        <h2 id="verification-evidence">独立来源回执覆盖 <span class="badge" :class="evidence.status === 'covered' ? 'status-in_progress' : 'status-needs_work'">{{ evidenceLabels[evidence.status] }}</span></h2>
        <p v-if="evidence.publishedRevision">发布版本 #{{ evidence.publishedRevision }} · 仅核对发布后、验证前 {{ evidence.windowHours }} 小时内的来源报告。回执覆盖不能替代独立验收。</p>
      </div>
      <a class="table-link" :href="home + '?tab=evidence&evidenceScope=workspace'">工作区运行回执</a>
    </div>
    <p v-if="evidence.status === 'unpublished'" class="assurance-body">发布配置并接入执行点后，即可核对实际运行回执。</p>
    <p v-else-if="evidence.status === 'inactive'" class="assurance-body">此发布版本未启用应用。</p>
    <template v-else>
      <dl class="assurance-stats">
        <div><dt>检查项齐全的应用</dt><dd>{{ evidence.covered }} <small>/ {{ evidence.applications }}</small></dd></div>
        <div><dt>有回执的检查项</dt><dd>{{ evidence.observed }} <small>/ {{ evidence.required }}</small></dd></div>
        <div><dt>执行结果未知</dt><dd :class="{ warn: evidence.unknown }">{{ evidence.unknown }}</dd></div>
        <div><dt>阶段冲突的请求</dt><dd :class="{ warn: evidence.conflicts }">{{ evidence.conflicts }}</dd></div>
      </dl>
      <p v-if="evidence.truncated" role="status" class="message message-warning">
        已达读取或展示上限。每个来源最多核对 128 条回执，最多列出 50 个应用，无法确认全部覆盖。
      </p>
      <div class="assurance-body field-hint">
        <p>缺少回执时，先核对应用权限、执行点接入和上报范围。缺失本身不能证明策略失效。回执编号可在新标签页查看保留期内的 JSON。</p>
        <p>发布目录摘要 <code>{{ evidence.catalogDigest }}</code></p>
      </div>
      <div v-for="item in evidence.items" :key="item.applicationRef" class="assurance-body application-checks">
        <div>
          <strong>应用引用 {{ item.applicationRef }}</strong>
          <p v-if="item.reason" class="table-secondary">{{ evidenceReasons[item.reason] || item.reason }} · {{ item.lastValidAt ? '最后有效 ' + formatDate(item.lastValidAt, true) : '本轮无有效回执' }}</p>
          <p class="table-secondary">{{ item.activeSources ? '有效来源 ' + item.activeSources : '暂无有效来源' }} · 结果未知 {{ item.unknown }} · 阶段冲突 {{ item.conflicts }}<span v-if="item.limited"> · 采样受限</span></p>
          <details v-if="item.sources?.length">
            <summary>接入点明细</summary>
            <p v-for="source in item.sources" :key="source.id" class="field-hint">
              来源 #{{ source.id }} · {{ evidenceReasons[source.reason] || source.reason }}
              <span v-if="source.lastValidAt"> · {{ formatDate(source.lastValidAt,true) }} · {{ source.valid?.map(k => checkLabels[k]).join('、') }}</span>
            </p>
          </details>
        </div>
        <dl>
          <div v-for="check in item.checks" :key="check.kind">
            <dt>{{ checkLabels[check.kind] }}</dt>
            <dd>
              <span v-if="check.receiptUnavailable" class="field-hint">回执 #{{ check.receiptId }} 已不可查</span>
            <a v-else-if="check.receiptId" class="table-link" :href="receiptBase + check.receiptId" target="_blank" rel="noopener" :aria-label="checkLabels[check.kind] + '回执 #' + check.receiptId + '，在新标签页查看 JSON'">
                #{{ check.receiptId }} <Icon name="external" />
              </a>
              <span v-else class="warn">缺少回执</span>
            </dd>
          </div>
        </dl>
      </div>
    </template>
  </section>
</template>

<style scoped>
h2 .badge { margin-inline-start: 6px; vertical-align: middle; }
.warn { color: var(--state-warn); }
.bad { color: var(--state-bad); }
.changes { padding-top: 0; }
.application-checks {
  display: grid;
  grid-template-columns: minmax(0, 2fr) minmax(0, 5fr);
  align-items: center;
  border-top: 1px solid var(--line);
}
.application-checks dl {
  margin: 0;
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(7.5rem, 1fr));
  gap: 10px;
}
.application-checks dt { color: var(--secondary); font-size: var(--type-meta); }
.application-checks dd { margin: 5px 0 0; }
.application-checks .icon { width: 14px; height: 14px; vertical-align: middle; }
@media (max-width: 72rem) {
  .application-checks { grid-template-columns: minmax(0, 1fr); }
}
</style>
