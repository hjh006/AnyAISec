<script setup lang="ts">
import { computed } from 'vue'
import Icon from './Icon.vue'

const options = {
  openapi_scan: ['契约扫描', '客户节点在本地解析 OpenAPI 文档，平台接收检查和命中计数。', 'customer-openapi.json'],
  rule_calibration: ['规则校准', '在客户节点核对规则与测试样本，只上报校准统计。', 'calibration.json'],
  classification_training: ['分类训练', '训练样本和模型文件保留在客户侧，只上报处理计数。', 'training.json'],
  classification_evaluation: ['分类评估', '使用客户侧样本评估分类效果，在平台核对成功与失败计数。', 'evaluation.json'],
} as const
const props = defineProps<{ slug: string; kind: keyof typeof options }>()
const info = computed(() => options[props.kind])
const home = '#/' + encodeURIComponent(props.slug)
</script>
<template>
  <section class="local-projection" :aria-label="'客户侧' + info[0]">
    <h2><Icon name="shield" />客户侧{{ info[0] }}</h2>
    <p>{{ info[1] }}</p>
    <details>
      <summary>生成结果的本地命令</summary>
      <pre><code>scarlet-result-projector -kind {{ kind }} &lt; {{ info[2] }}</code></pre>
      <p>请在客户环境内运行，使用已授权的客户节点提交输出结果。</p>
    </details>
    <a class="button button-secondary" :href="home + '/ai-gateway?tab=results&section=' + kind">查看上报结果 <Icon name="arrow" /></a>
  </section>
</template>
<style scoped>
.local-projection { display: grid; grid-template-columns: minmax(0,1fr); min-width: 0; align-content: start; padding: var(--card-inline,22px); gap: 14px; background: var(--surface-solid); border: 1px solid var(--line); border-radius: 15px; }
.local-projection :is(h2, p, pre) { margin: 0; }
.local-projection h2 { display: flex; align-items: center; gap: 10px; font-size: 16px; }
.local-projection p { color: var(--secondary); font-size: 14px; line-height: 1.7; }
.local-projection pre { margin-block: 10px; overflow-wrap: anywhere; white-space: pre-wrap; padding: 12px; background: var(--surface-subtle); border-radius: 9px; font-size: 13px; }
.local-projection summary { font-size: 14px; color: var(--accent); cursor: pointer; }
.local-projection .button { justify-self: start; }
</style>
