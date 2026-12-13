<script setup lang="ts">
import Icon from './Icon.vue'

defineProps<{ items: { label: string; value: string; note?: string; tone?: 'known' | 'pending' | 'error' }[]; label?: string }>()
</script>

<template>
  <ol class="evidence-path" :aria-label="label || '实际阶段与证据'">
    <li v-for="(item, index) in items" :key="item.label" class="glass-spotlight" :class="item.tone || 'pending'">
      <div class="path-head">
        <span class="path-number">{{ index + 1 }}</span>
        <span class="path-status-dot" aria-hidden="true"></span>
      </div>
      <div class="path-copy">
        <strong>{{ item.label }}</strong>
        <span>{{ item.value }}</span>
        <small v-if="item.note">{{ item.note }}</small>
      </div>
      <Icon v-if="index < items.length - 1" name="arrow" class="path-arrow" />
    </li>
  </ol>
</template>

<style scoped>
.evidence-path {
  list-style: none;
  padding: 16px;
  margin: 0 0 18px;
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 155px), 1fr));
  gap: 14px;
  background: var(--surface-solid);
  border: 1px solid var(--card-border);
  border-radius: var(--radius);
  box-shadow: var(--card-specular), var(--card-shadow);
}

.evidence-path li {
  --stage-tone: var(--secondary);
  position: relative;
  min-width: 0;
  display: grid;
  align-content: start;
  gap: 10px;
  padding: 14px 15px;
  background:
    radial-gradient(ellipse 86% 74% at 100% 0%, color-mix(in srgb, var(--stage-tone) 13%, transparent), transparent 66%),
    color-mix(in srgb, var(--surface-subtle) 58%, var(--surface-solid));
  border: 1px solid var(--card-border);
  border-radius: 13px;
  box-shadow: var(--card-specular);
  transition: transform 190ms var(--ease-apple), border-color 190ms var(--ease-apple), box-shadow 190ms var(--ease-apple);
}

.evidence-path li:hover {
  transform: translateY(-2px);
  border-color: color-mix(in srgb, var(--stage-tone) 42%, var(--card-border));
  box-shadow: var(--card-specular), var(--card-shadow);
}

.evidence-path li.known {
  --stage-tone: var(--state-good);
  border-color: color-mix(in srgb, var(--state-good) 32%, var(--card-border));
}

.evidence-path li.error {
  --stage-tone: var(--coral);
  border-color: color-mix(in srgb, var(--coral) 36%, var(--card-border));
}

.path-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.path-number {
  display: inline-grid;
  place-items: center;
  flex: none;
  width: 26px;
  height: 26px;
  border-radius: 8px;
  border: 1px solid color-mix(in srgb, var(--stage-tone) 32%, var(--line));
  background: color-mix(in srgb, var(--stage-tone) 15%, transparent);
  color: var(--ink);
  font-size: 12px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}

.known .path-number { color: var(--state-good); }
.error .path-number { color: var(--state-bad); }

.path-status-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--stage-tone);
  box-shadow: 0 0 8px color-mix(in srgb, var(--stage-tone) 75%, transparent);
  opacity: 0.72;
}

.known .path-status-dot,
.error .path-status-dot {
  opacity: 1;
}

.path-copy { min-width: 0; }

.evidence-path strong {
  display: block;
  font-size: 13.5px;
  font-weight: 650;
  letter-spacing: -0.01em;
  line-height: 1.45;
  color: var(--ink);
}

.evidence-path .path-copy > span {
  display: block;
  font-size: 12.5px;
  color: var(--secondary);
  margin-top: 4px;
  line-height: 1.55;
  overflow-wrap: anywhere;
}

.known .path-copy > span {
  color: var(--ink);
  font-weight: 540;
}

.evidence-path small {
  display: inline-block;
  margin-top: 6px;
  padding: 2px 8px;
  border-radius: 999px;
  background: color-mix(in srgb, var(--surface-solid) 75%, transparent);
  border: 1px solid var(--line);
  font-family: var(--font-apple-mono);
  font-size: 12px;
  color: var(--secondary);
  line-height: 1.45;
}

.path-arrow {
  display: none;
}

@media (prefers-reduced-motion: reduce) {
  .evidence-path li:hover { transform: none; }
}
</style>
