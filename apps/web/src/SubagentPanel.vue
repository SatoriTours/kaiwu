<script setup lang="ts">
import { computed, ref, watch, onMounted, onBeforeUnmount, nextTick } from 'vue';
import { api } from './api.ts';
import type { SubagentSummary, SubagentEvent, SubagentDetailPage } from './types.ts';
import { createSubagentQueryState, mergeSubagentEvents, formatSubagentStatusLabel, shouldFetchSubagentIncremental } from './subagents.ts';

const props = defineProps<{ projectId: string; conversationId: string; runs: SubagentSummary[]; online: boolean }>();
const emit = defineEmits<{ close: [] }>();
const dialog = ref<HTMLDialogElement>();
const selected = ref(''), events = ref<SubagentEvent[]>([]), request = ref(''), error = ref('');
const loaded = ref<SubagentSummary>(), busy = ref(false), after = ref(0), hasMore = ref(false);
const current = computed(() => props.runs.find(r => r.id === selected.value));
const activeRun = computed(() => current.value ?? loaded.value);
const query = createSubagentQueryState();
const trigger = document.activeElement as HTMLElement | null;
const listButtons = new Map<string, HTMLElement>();

function formatTimestamp(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  return isNaN(d.getTime()) ? '' : d.toLocaleString();
}

function formatEventTime(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  return isNaN(d.getTime()) ? '' : d.toLocaleTimeString();
}

function formatSource(run?: SubagentSummary): string {
  if (!run?.profile) return '';
  const parts = [run.profile.provider, run.profile.model].filter(Boolean);
  return parts.join(' / ');
}

async function load() {
  if (!selected.value || !props.online || busy.value) return;
  const runId = selected.value, p = props.projectId, c = props.conversationId;
  const token = query.nextRequest(p, c, runId);
  busy.value = true; error.value = '';
  try {
    const page = await api<SubagentDetailPage>('subagents/detail', { projectId: p, conversationId: c, runId, after: after.value, limit: 100 });
    if (!query.isCurrent(token, props.projectId, props.conversationId, selected.value)) return;
    if (page.run.id !== runId || page.run.projectId !== p || page.run.conversationId !== c) throw new Error('执行记录归属不匹配');
    events.value = mergeSubagentEvents(events.value, page.events ?? []);
    request.value = page.request; loaded.value = page.run; after.value = page.next; hasMore.value = page.hasMore;
  } catch (e) {
    if (query.isCurrent(token, props.projectId, props.conversationId, selected.value)) error.value = e instanceof Error ? e.message : '读取失败';
  } finally {
    if (query.isCurrent(token, props.projectId, props.conversationId, selected.value)) {
      busy.value = false;
      if (!error.value && !hasMore.value && current.value && shouldFetchSubagentIncremental(loaded.value?.version, current.value.version)) void load();
    }
  }
}

function reset() { query.reset(); selected.value = ''; events.value = []; request.value = ''; error.value = ''; loaded.value = undefined; after.value = 0; hasMore.value = false; busy.value = false; }
async function choose(run: SubagentSummary) { reset(); selected.value = run.id; await nextTick(); dialog.value?.querySelector<HTMLButtonElement>('[data-back]')?.focus(); void load(); }
async function back() { const id = selected.value; reset(); await nextTick(); listButtons.get(id)?.focus(); }

watch(() => [props.projectId, props.conversationId], reset);
watch(() => [current.value?.version, props.online], () => {
  if (!props.online) { query.reset(); busy.value = false; }
  else if (current.value && !hasMore.value && shouldFetchSubagentIncremental(loaded.value?.version, current.value.version)) void load();
});

function trapTab(e: KeyboardEvent) {
  if (e.key !== 'Tab') return;
  const controls = [...dialog.value!.querySelectorAll<HTMLElement>('button:not(:disabled), summary, [tabindex="0"]')].filter(el => el.getClientRects().length);
  const first = controls[0], last = controls.at(-1);
  if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last?.focus(); }
  else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first?.focus(); }
}

onMounted(() => dialog.value?.showModal());
onBeforeUnmount(() => { query.reset(); dialog.value?.close(); if (trigger?.isConnected) trigger.focus(); });
</script>
<template>
  <dialog ref="dialog" class="subagent-panel" aria-label="子 Agent 执行记录" @cancel.stop.prevent="emit('close')" @keydown="trapTab">
    <header class="subagent-head">
      <button v-if="selected" type="button" class="subagent-back" data-back @click="back">← 返回列表</button>
      <div class="subagent-head-title">
        <h2>{{ selected ? '执行详情' : '子 Agent' }}</h2>
        <span v-if="!selected" class="subagent-count">{{ runs.length }}</span>
        <span class="subagent-readonly-pill">只读</span>
      </div>
      <button type="button" class="subagent-close" aria-label="关闭子 Agent 面板" title="关闭" @click="emit('close')">×</button>
    </header>
    <p v-if="!online" class="subagent-notice is-warn" role="status">连接已断开，记录可能不是最新；重连后更新。</p>
    <div class="subagent-scroll">
      <template v-if="!selected">
        <div v-if="!runs.length" class="subagent-empty">
          <strong>暂无子 Agent 记录</strong>
          <p>当前会话尚未派发子 Agent 执行任务。</p>
        </div>
        <ul v-else class="subagent-list">
          <li v-for="run in runs" :key="run.id" class="subagent-list-item">
            <button
              :ref="el => { if (el) listButtons.set(run.id, el as HTMLElement); else listButtons.delete(run.id); }"
              type="button"
              class="subagent-row"
              @click="choose(run)"
            >
              <span class="subagent-row-head">
                <strong class="subagent-row-title">{{ run.title }}</strong>
                <span class="subagent-status" :data-status="run.status">
                  <span class="subagent-status-dot" aria-hidden="true"></span>{{ formatSubagentStatusLabel(run.status) }}
                </span>
              </span>
              <small class="subagent-meta">
                <span v-if="formatTimestamp(run.startedAt)">{{ formatTimestamp(run.startedAt) }}</span>
                <span v-if="formatTimestamp(run.startedAt) && formatSource(run)" aria-hidden="true"> · </span>
                <span v-if="formatSource(run)" class="subagent-source">{{ formatSource(run) }}</span>
              </small>
              <span v-if="run.taskSummary" class="subagent-row-summary">{{ run.taskSummary }}</span>
            </button>
          </li>
        </ul>
      </template>
      <template v-else>
        <section class="subagent-detail-head" aria-label="子 Agent 概览">
          <div class="subagent-detail-title-row">
            <h3>{{ activeRun?.title }}</h3>
            <span class="subagent-status" :data-status="activeRun?.status ?? 'unknown'">
              <span class="subagent-status-dot" aria-hidden="true"></span>{{ activeRun ? formatSubagentStatusLabel(activeRun.status) : '记录待核查' }}
            </span>
          </div>
          <p class="subagent-detail-meta">
            <span v-if="formatTimestamp(activeRun?.startedAt)">{{ formatTimestamp(activeRun?.startedAt) }}</span>
            <span v-if="formatTimestamp(activeRun?.startedAt) && formatSource(activeRun)" aria-hidden="true"> · </span>
            <span v-if="formatSource(activeRun)">{{ formatSource(activeRun) }}</span>
          </p>
          <p class="subagent-detail-disclaimer">只读记录 · 运行结束不代表验收通过</p>
        </section>
        <p v-if="activeRun?.truncated" class="subagent-notice is-warn">记录已达到保存上限，部分内容已截断。</p>

        <section class="subagent-section subagent-request-section" aria-labelledby="subagent-req-title">
          <h4 id="subagent-req-title">任务要求</h4>
          <pre class="subagent-request-pre">{{ request || (busy ? '正在读取…' : '暂无已读取的任务内容') }}</pre>
        </section>

        <section class="subagent-section subagent-events-section" aria-labelledby="subagent-events-title">
          <div class="subagent-section-head">
            <h4 id="subagent-events-title">执行记录</h4>
            <span v-if="events.length" class="subagent-events-count">{{ events.length }}{{ hasMore ? '+' : '' }} 条</span>
          </div>
          <div v-if="!events.length && !busy" class="subagent-empty compact">暂无可见执行内容</div>
          <article
            v-for="event in events"
            :key="event.sequence"
            class="subagent-event"
            :data-kind="event.kind"
            :data-failed="event.failed ? 'true' : undefined"
          >
            <div class="subagent-event-head">
              <span class="subagent-event-seq">#{{ event.sequence }}</span>
              <span v-if="formatEventTime(event.at)" class="subagent-event-time">{{ formatEventTime(event.at) }}</span>
              <span class="subagent-event-kind" :data-kind="event.kind">{{ event.toolName || (event.kind === 'text' ? '回复' : event.kind === 'status' ? '状态' : '工具') }}</span>
              <span v-if="event.failed" class="subagent-event-fail">执行失败</span>
            </div>
            <p v-if="event.status" class="subagent-event-status">{{ formatSubagentStatusLabel(event.status) }}</p>
            <pre v-if="event.text" class="subagent-event-text">{{ event.text }}</pre>
            <details v-if="event.input" class="subagent-tool-args">
              <summary>工具输入</summary>
              <pre class="subagent-code-block">{{ event.input }}</pre>
            </details>
            <pre v-if="event.output" class="subagent-code-block subagent-event-output">{{ event.output }}</pre>
          </article>
        </section>
      </template>
    </div>
    <footer v-if="selected" class="subagent-footer">
      <p v-if="error" class="subagent-error" role="alert">{{ error }} · 已读取内容仍保留</p>
      <div class="subagent-footer-actions">
        <span v-if="busy" class="subagent-busy" role="status">正在读取…</span>
        <button v-if="error || hasMore" type="button" class="subagent-load-btn" :disabled="!online || busy" @click="load">{{ error ? '重试' : '加载更多' }}</button>
      </div>
    </footer>
  </dialog>
</template>
<style src="./subagents.css"></style>
