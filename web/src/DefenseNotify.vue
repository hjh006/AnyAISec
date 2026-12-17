<script setup lang="ts">
import { computed, ref } from 'vue'
import { showToast } from './toast'

const channel = ref('wecom')
const options = [
  ['wecom','企业微信'],['feishu','飞书 / Lark'],['dingtalk','钉钉'],['slack','Slack'],['cloudevents','CloudEvents 接收端'],
]
const local = location.protocol === 'http:' && ['127.0.0.1','[::1]'].includes(location.hostname)
const base = local || location.protocol === 'https:' ? location.origin : 'https://security.example.org'
const command = computed(() => './scarlet-ai-observer -url ' + base + (local ? ' -allow-insecure-loopback' : '') + ' -relay ' + channel.value + ' -relay-interval 30s')
async function copy() {
  try { await navigator.clipboard.writeText(command.value); showToast('已复制中继命令，不含密钥') }
  catch { showToast('无法访问剪贴板，请手动复制命令') }
}
</script>
<template>
  <div class="ad-kit">
    <div class="ad-flow">
      <select v-model="channel" aria-label="通知接收端">
        <option v-for="[key,title] in options" :key="key" :value="key">{{ title }}</option>
      </select>
      <button class="ad-link ad-push" type="button" @click="copy">复制命令</button>
    </div>
    <p>在客户侧设置订阅密钥 SCARLET_AI_ALERT_TOKEN 和接收地址 SCARLET_AI_ALERT_WEBHOOK。请为每个目标单独创建订阅。</p>
    <p v-if="channel === 'feishu' || channel === 'dingtalk'">机器人开启加签时，另设 SCARLET_AI_ALERT_SECRET。</p>
    <p v-else-if="channel === 'cloudevents'">接收端需要 Bearer 认证时，另设 SCARLET_AI_ALERT_BEARER。</p>
    <code>{{ command }}</code>
    <small>运行后每 30 秒检查一次。{{ channel === 'cloudevents' ? '按批次转发预警。' : '向所选群组发送预警摘要，含编号和次数。' }}目标端接受后才确认接收，网络中断可能造成重复。</small>
  </div>
</template>
