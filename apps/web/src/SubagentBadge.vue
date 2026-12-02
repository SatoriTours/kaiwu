<script setup lang="ts">
import { computed } from 'vue';
import type { SubagentSummary } from './types.ts';
import { formatSubagentBadgeText } from './subagents.ts';

const props = defineProps<{ runs: SubagentSummary[]; online: boolean }>();
const emit = defineEmits<{ open: [] }>();
const badge = computed(() => formatSubagentBadgeText(props.runs));
</script>
<template>
  <button v-if="badge" type="button" class="subagent-badge" :data-tone="badge.tone" aria-haspopup="dialog" @click.stop="emit('open')">
    <span class="subagent-badge-dot" aria-hidden="true"></span>
    <span class="subagent-badge-label">{{ badge.text }}<span v-if="!online"> · 离线</span></span>
  </button>
</template>
<style scoped>
.subagent-badge {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  border: 1px solid var(--line-hairline, #eceef1);
  border-radius: 6px;
  background: var(--bg-subtle, #f4f5f7);
  color: var(--ink-secondary, #334155);
  font-size: 12px;
  font-weight: 500;
  line-height: 1.35;
  min-height: 26px;
  padding: 2px 8px;
  text-align: left;
  white-space: normal;
  overflow-wrap: anywhere;
}
.subagent-badge-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--st-idle-dot, #94a3b8);
  flex-shrink: 0;
}
.subagent-badge[data-tone="running"] {
  background: var(--st-run-bg, #f0f9ff);
  border-color: var(--theme-blue-border, #bae6fd);
  color: var(--st-run-text, #0369a1);
}
.subagent-badge[data-tone="running"] .subagent-badge-dot {
  background: var(--st-run-dot, #0284c7);
}
.subagent-badge[data-tone="unknown"] {
  background: var(--st-wait-bg, #fef3c7);
  border-color: rgba(245, 158, 11, 0.35);
  color: var(--st-wait-text, #b45309);
}
.subagent-badge[data-tone="unknown"] .subagent-badge-dot {
  background: var(--st-wait-dot, #d97706);
}
.subagent-badge:hover {
  background: var(--bg-muted, #eef0f3);
  border-color: var(--line-card-hover, #cbd5e1);
}
.chat .subagent-badge {
  margin: 6px 18px 2px;
  align-self: flex-start;
}
@media (max-width: 600px) {
  .chat .subagent-badge {
    margin: 6px 12px 2px;
    min-height: 36px;
  }
}
</style>
