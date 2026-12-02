<script setup lang="ts">
import { computed, ref, watch, nextTick, onMounted, onUnmounted, useId } from 'vue';
import type { Topic, Task, Conversation, GitStatus, Execution, DeliverySummary, MergeOperation, SubagentSummary } from "./types.ts";
import { taskState } from "./task-state.ts";
import { deliveryView, isDeliveryActive } from "./delivery.ts";
import { createCompletionIntent } from './task-completion.ts';
import {
  BOARD_STATUS_OPTIONS,
  canArchiveTask,
  collectAttentionItems,
  filterBoardTasks,
  type AttentionItem,
  type BoardScope,
  type BoardStatusFilter,
  type BoardStateContext,
} from "./board-workflow.ts";
import GitStatusView from "./GitStatus.vue";
import MergeIcon from "./MergeIcon.vue";
import TaskActionIcon from "./TaskActionIcon.vue";
import CustomSelect from "./CustomSelect.vue";
import SubagentBadge from "./SubagentBadge.vue";
import { summarizeSubagents } from "./subagents.ts";

const props = defineProps<{
  projectId: string;
  subagents?: Record<string, SubagentSummary>;
  topics: Topic[];
  executions: Record<string, Execution>;
  git: Record<string, GitStatus>;
  deliveries?: Record<string, DeliverySummary>;
  merges?: Record<string, MergeOperation>;
  tasks: Task[];
  unread: Record<string, number>;
  selected: string;
  mobileTopic: string;
  online: boolean;
  pending: Record<string, boolean>;
  archiving: Record<string, boolean>;
  archiveUnknown: Record<string, 'archive_task' | 'restore_task'>;
  stopBlocked: Record<string, boolean>;
  conversations: Record<string, Conversation>;
}>();

const emit = defineEmits<{
  subagents: [Task];
  select: [Task];
  process: [Task];
  attention: [AttentionItem];
  archive: [Task];
  restore: [Task];
  project: [];
  start: [Task];
  merge: [Task];
  complete: [Task];
  topic: [string];
  addTopic: [];
  addTask: [string];
  deleteTopic: [Topic];
}>();

const now = ref(Date.now());
const isMobile = ref(window.innerWidth <= 599);
const boardRoot = ref<HTMLElement>();
let lastBoardFocus: HTMLElement | undefined;
function rememberBoardFocus(event: FocusEvent) { lastBoardFocus = event.target as HTMLElement; }
function forgetBoardFocus(event: FocusEvent) {
  if (event.relatedTarget && !boardRoot.value?.contains(event.relatedTarget as Node)) lastBoardFocus = undefined;
}

const topicDescriptionId = useId();
const attentionPanelId = useId();
const searchInputId = useId();

const boardScope = ref<BoardScope>('active');
const searchQuery = ref('');
const statusFilter = ref<BoardStatusFilter>('all');
const attentionOpen = ref(false);
const mobileFiltersOpen = ref(false);
const attentionTrigger = ref<HTMLButtonElement>();
const attentionPanel = ref<HTMLElement>();
const searchInput = ref<HTMLInputElement>();
const attentionPosition = ref<Record<string, string>>({});

watch(() => props.projectId, () => {
  boardScope.value = 'active';
  searchQuery.value = '';
  statusFilter.value = 'all';
  attentionOpen.value = false;
  mobileFiltersOpen.value = false;
  openMenu.value = '';
});

const boardCtx = computed<BoardStateContext>(() => ({
  conversations: props.conversations,
  executions: props.executions,
  deliveries: props.deliveries,
  merges: props.merges,
  subagents: props.subagents,
  stopBlocked: props.stopBlocked,
}));

const activeTasks = computed(() => props.tasks.filter(t => !t.archived));
const archivedTasks = computed(() => props.tasks.filter(t => !!t.archived));
const hasActiveFilter = computed(() => searchQuery.value.trim().length > 0 || statusFilter.value !== 'all');
const showFilterControls = computed(() => !isMobile.value || mobileFiltersOpen.value || hasActiveFilter.value || boardScope.value === 'archived');

const filteredTasks = computed(() =>
  filterBoardTasks(props.tasks, boardCtx.value, {
    scope: boardScope.value,
    query: searchQuery.value,
    status: statusFilter.value,
    now: now.value,
  })
);

const visibleTopics = computed(() => {
  if (boardScope.value !== 'active') return [];
  if (!hasActiveFilter.value) return props.topics;
  return props.topics.filter(topic => filteredTasks.value.some(t => t.topicId === topic.id));
});

const topicCounts = computed(() => {
  const counts: Record<string, number> = {};
  for (const task of activeTasks.value) counts[task.topicId] = (counts[task.topicId] ?? 0) + 1;
  return counts;
});

const topicNameMap = computed(() => new Map(props.topics.map(t => [t.id, t.name])));
function topicName(topicId: string) {
  return topicNameMap.value.get(topicId) ?? '其他';
}

const topicOptions = computed(() => props.topics.map(topic => ({ value: topic.id, label: topic.name })));
const currentTopic = computed(() => props.topics.find(topic => topic.id === props.mobileTopic));
const statusFilterOptions = BOARD_STATUS_OPTIONS.map(o => ({ value: o.value, label: o.label }));

const attentionItems = computed(() =>
  collectAttentionItems(props.projectId, props.tasks, props.topics, boardCtx.value, now.value)
);
const attentionUrgency = computed(() => {
  if (attentionItems.value.some(i => i.kind === 'waiting')) return 'waiting';
  if (attentionItems.value.some(i => i.kind === 'review')) return 'review';
  if (attentionItems.value.some(i => i.kind === 'failed')) return 'failed';
  return 'none';
});

function clearFilters() {
  searchQuery.value = '';
  statusFilter.value = 'all';
}

function setBoardScope(scope: BoardScope) {
  closeMenu();
  attentionOpen.value = false;
  boardScope.value = scope;
}

async function toggleMobileFilters() {
  attentionOpen.value = false;
  mobileFiltersOpen.value = !mobileFiltersOpen.value;
  if (mobileFiltersOpen.value) {
    await nextTick();
    searchInput.value?.focus({ preventScroll: true });
  }
}

async function positionAttentionPanel(anchor?: HTMLElement | null) {
  await nextTick();
  const trigger = anchor ?? attentionTrigger.value;
  if (!trigger) return;
  const rect = trigger.getBoundingClientRect();
  const top = Math.min(rect.bottom + 6, Math.max(8, window.innerHeight - 120));
  if (window.innerWidth <= 599) {
    attentionPosition.value = {
      left: '12px',
      right: '12px',
      top: top + 'px',
      maxHeight: Math.max(180, window.innerHeight - top - 16) + 'px',
    };
    return;
  }
  const panelWidth = Math.min(380, window.innerWidth - 16);
  const left = Math.max(8, Math.min(rect.left, window.innerWidth - panelWidth - 8));
  attentionPosition.value = {
    left: left + 'px',
    top: top + 'px',
    width: panelWidth + 'px',
    maxHeight: Math.max(200, window.innerHeight - top - 16) + 'px',
  };
}

let attentionReturnEl: HTMLElement | undefined;

async function toggleAttention(event?: MouseEvent) {
  closeMenu();
  const next = !attentionOpen.value;
  if (!next) {
    attentionOpen.value = false;
    return;
  }
  attentionReturnEl = (event?.currentTarget as HTMLElement | undefined) ?? attentionTrigger.value;
  attentionOpen.value = true;
  await positionAttentionPanel(attentionReturnEl);
  await nextTick();
  const first = attentionPanel.value?.querySelector<HTMLButtonElement>('.attention-item');
  if (first) first.focus({ preventScroll: true });
  else attentionPanel.value?.focus({ preventScroll: true });
}

function closeAttention(restoreFocus = false) {
  if (!attentionOpen.value) return;
  attentionOpen.value = false;
  if (restoreFocus) {
    const target = attentionReturnEl?.isConnected ? attentionReturnEl : attentionTrigger.value;
    target?.focus({ preventScroll: true });
  }
}

function attentionKeys(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    e.preventDefault();
    e.stopPropagation();
    closeAttention(true);
    return;
  }
  if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) return;
  const items = [...(attentionPanel.value?.querySelectorAll<HTMLButtonElement>('.attention-item') ?? [])];
  if (!items.length) return;
  e.preventDefault();
  const i = items.indexOf(document.activeElement as HTMLButtonElement);
  const nextIdx = e.key === 'Home' ? 0 : e.key === 'End' ? items.length - 1 : (i + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length;
  items[nextIdx]?.focus();
}

function chooseAttentionItem(item: AttentionItem) {
  attentionOpen.value = false;
  emit('attention', item);
}

const openMenu = ref('');
let menuTrigger: HTMLElement | undefined;
const menuPosition = ref({ left: '0px', top: '0px' });

function closeMenu() {
  const panel = openMenu.value ? document.getElementById('task-menu-' + openMenu.value) : null;
  const restoreFocus = !!panel?.contains(document.activeElement);
  openMenu.value = '';
  if (restoreFocus && menuTrigger?.isConnected) menuTrigger.focus({ preventScroll: true });
}

function completion(task: Task) {
  return createCompletionIntent({
    task,
    conversation: props.conversations[task.conversationId],
    execution: props.executions[task.executionId ?? ''],
    delivery: props.deliveries?.[task.id],
    online: props.online,
    pending: props.pending[task.conversationId] || props.stopBlocked[task.conversationId],
  });
}

function canArchive(task: Task) {
  return canArchiveTask(task, boardCtx.value, now.value);
}

async function toggleMenu(id: string, event: MouseEvent) {
  attentionOpen.value = false;
  menuTrigger = event.currentTarget as HTMLElement;
  openMenu.value = openMenu.value === id ? '' : id;
  if (!openMenu.value) return;
  await nextTick();
  const panel = document.getElementById('task-menu-' + id);
  if (!panel) return;
  const trigger = menuTrigger.getBoundingClientRect();
  const bounds = panel.getBoundingClientRect();
  const left = Math.max(8, Math.min(trigger.right - bounds.width, window.innerWidth - bounds.width - 8));
  const above = trigger.top - bounds.height - 6;
  const top = Math.max(8, Math.min(above >= 8 ? above : trigger.bottom + 6, window.innerHeight - bounds.height - 8));
  menuPosition.value = { left: left + 'px', top: top + 'px' };
  await nextTick();
  panel.querySelector<HTMLButtonElement>('button:not(:disabled)')?.focus();
}

function dismissOverlays(e: Event) {
  const target = e.target as Element | null;
  if (!target?.closest('.task-actions-menu')) openMenu.value = '';
  if (attentionOpen.value && !target?.closest('.attention-wrap') && !target?.closest('.board-interaction-count') && !target?.closest('.attention-panel')) {
    attentionOpen.value = false;
  }
}

function menuKeys(e: KeyboardEvent) {
  const el = e.currentTarget as HTMLElement;
  const items = [...el.querySelectorAll<HTMLButtonElement>('button:not(:disabled)')];
  if (e.key === 'Escape') {
    e.preventDefault();
    e.stopPropagation();
    openMenu.value = '';
    menuTrigger?.focus();
  } else if (['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) {
    e.preventDefault();
    const i = items.indexOf(document.activeElement as HTMLButtonElement);
    items[e.key === 'Home' ? 0 : e.key === 'End' ? items.length - 1 : (i + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length]?.focus();
  }
}

function menuBlur(e: FocusEvent) {
  if (!(e.currentTarget as HTMLElement).contains(e.relatedTarget as Node | null)) openMenu.value = '';
}

function resizeBoard() {
  closeMenu();
  if (attentionOpen.value) void positionAttentionPanel();
  const mobile = window.innerWidth <= 599;
  if (mobile === isMobile.value) return;
  // Media-query hiding can blur the old control before the resize event fires.
  const active = document.activeElement === document.body ? lastBoardFocus : document.activeElement as HTMLElement | null;
  const fromMobile = !!active?.closest('.mobile-board-header');
  const fromDesktop = !!active?.closest('.toolbar button');
  const fromColumn = !!active?.closest('.column-head button');
  const focusedTopic = fromColumn ? active?.closest<HTMLElement>('.column')?.dataset.topicid : undefined;
  const wasTask = ['new-task', 'column-new-task'].includes(active?.dataset.action ?? '');
  isMobile.value = mobile;
  if (mobile && focusedTopic && focusedTopic !== props.mobileTopic) emit('topic', focusedTopic);
  if (fromMobile || fromDesktop || fromColumn) void nextTick(() => {
    const selector = mobile
      ? (wasTask ? '.mobile-board-header [data-action="new-task"]' : '.mobile-board-header [role="combobox"]')
      : (wasTask ? '.toolbar [data-action="new-task"]' : '.toolbar [data-action="new-topic"]');
    boardRoot.value?.querySelector<HTMLElement>(selector)?.focus({ preventScroll: true });
  });
}

let expiryClock: ReturnType<typeof setInterval> | undefined;
onMounted(() => {
  document.addEventListener('pointerdown', dismissOverlays);
  window.addEventListener('resize', resizeBoard);
  expiryClock = setInterval(() => { now.value = Date.now(); }, 1000);
});
onUnmounted(() => {
  document.removeEventListener('pointerdown', dismissOverlays);
  window.removeEventListener('resize', resizeBoard);
  if (expiryClock) clearInterval(expiryClock);
});

function presentation(task: Task) {
  return taskState(task, props.conversations[task.conversationId], props.executions[task.executionId ?? ''], undefined, now.value);
}

const waitingCount = computed(() => props.tasks.filter(task => presentation(task).pendingInteractionCount > 0).length);

function actionLabel(task: Task) {
  if (presentation(task).status === 'interrupted') return '继续开发';
  if (presentation(task).status === 'waiting_user') return presentation(task).label;
  return props.pending[task.conversationId]
    ? "启动中…"
    : task.status === "running"
      ? "执行中"
      : task.status === "idle"
        ? "开始开发"
        : task.status === "failed"
          ? "重试开发"
          : "查看结果";
}
</script>
<template>
  <section ref="boardRoot" class="board-side" aria-label="项目任务看板" @focusin="rememberBoardFocus" @focusout="forgetBoardFocus">
    <div v-if="!isMobile || waitingCount" class="toolbar" :class="{ 'mobile-waiting-toolbar': isMobile }">
      <h1 v-if="!isMobile" class="board-heading">功能专题</h1>
      <span class="running">{{ activeTasks.length }} 个任务</span>
      <button
        v-if="waitingCount"
        type="button"
        class="board-interaction-count"
        :aria-expanded="attentionOpen"
        :aria-controls="attentionPanelId"
        @click="toggleAttention($event)"
      >{{ waitingCount }} 项待你处理</button>
      <button
        v-if="!isMobile"
        class="board-add-topic"
        data-action="new-topic"
        :disabled="!online"
        @click="emit('addTopic')"
      >
        ＋ 专题</button
      ><button
        v-if="!isMobile"
        class="primary"
        data-action="new-task"
        :disabled="!online"
        @click="emit('addTask', '')"
      >
        ＋ 任务</button
      >
    </div>

    <div class="board-controls" aria-label="任务筛选与待处理入口">
      <div class="board-controls-primary">
        <div class="attention-wrap">
          <button
            ref="attentionTrigger"
            type="button"
            class="attention-trigger"
            :class="[`urgency-${attentionUrgency}`, { open: attentionOpen }]"
            :aria-expanded="attentionOpen"
            :aria-controls="attentionPanelId"
            aria-haspopup="dialog"
            @click="toggleAttention($event)"
          >
            <span class="attention-dot" aria-hidden="true"></span>
            <span class="attention-label">需要我处理</span>
            <span class="attention-count" :class="{ zero: !attentionItems.length }">{{ attentionItems.length }}</span>
          </button>
        </div>

        <button
          v-if="isMobile && boardScope !== 'archived'"
          type="button"
          class="mobile-filter-toggle"
          :class="{ active: showFilterControls, filtered: hasActiveFilter }"
          aria-label="搜索与筛选任务"
          :aria-expanded="showFilterControls"
          @click="toggleMobileFilters"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/></svg>
          <span>筛选</span>
          <span v-if="hasActiveFilter" class="filter-active-dot" aria-hidden="true"></span>
        </button>

        <div v-if="!isMobile" class="board-filter-inline">
          <div class="board-search">
            <svg class="board-search-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/></svg>
            <input
              :id="searchInputId"
              ref="searchInput"
              v-model="searchQuery"
              type="search"
              class="board-search-input"
              aria-label="按标题搜索任务"
              :placeholder="boardScope === 'archived' ? '搜索已归档标题…' : '按标题找任务…'"
              autocomplete="off"
              @keydown.escape="searchQuery && (searchQuery = '')"
            />
            <button
              v-if="searchQuery"
              type="button"
              class="board-search-clear"
              aria-label="清空标题搜索"
              title="清空搜索"
              @click="searchQuery = ''; searchInput?.focus()"
            >×</button>
          </div>
          <CustomSelect
            class="board-status-filter"
            aria-label="按状态筛选任务"
            :model-value="statusFilter"
            :options="statusFilterOptions"
            @update:model-value="statusFilter = ($event as BoardStatusFilter)"
          />
          <button
            v-if="hasActiveFilter"
            type="button"
            class="board-filter-reset"
            @click="clearFilters"
          >清除筛选</button>
        </div>

        <div class="board-scope-switch" role="group" aria-label="看板视图范围">
          <button
            type="button"
            class="board-scope-btn"
            :class="{ active: boardScope === 'active' }"
            :aria-pressed="boardScope === 'active'"
            @click="setBoardScope('active')"
          >日常</button>
          <button
            type="button"
            class="board-scope-btn"
            :class="{ active: boardScope === 'archived' }"
            :aria-pressed="boardScope === 'archived'"
            @click="setBoardScope('archived')"
          >已归档<span v-if="archivedTasks.length" class="scope-count">{{ archivedTasks.length }}</span></button>
        </div>
      </div>

      <div v-if="isMobile && showFilterControls" class="board-filter-row">
        <div class="board-search">
          <svg class="board-search-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/></svg>
          <input
            :id="searchInputId"
            ref="searchInput"
            v-model="searchQuery"
            type="search"
            class="board-search-input"
            aria-label="按标题搜索任务"
            :placeholder="boardScope === 'archived' ? '搜索已归档标题…' : '按标题找任务…'"
            autocomplete="off"
            @keydown.escape="searchQuery && (searchQuery = '')"
          />
          <button
            v-if="searchQuery"
            type="button"
            class="board-search-clear"
            aria-label="清空标题搜索"
            title="清空搜索"
            @click="searchQuery = ''; searchInput?.focus()"
          >×</button>
        </div>
        <div class="board-filter-row-sub">
          <CustomSelect
            class="board-status-filter"
            aria-label="按状态筛选任务"
            :model-value="statusFilter"
            :options="statusFilterOptions"
            @update:model-value="statusFilter = ($event as BoardStatusFilter)"
          />
          <button
            v-if="hasActiveFilter"
            type="button"
            class="board-filter-reset"
            @click="clearFilters"
          >清除</button>
        </div>
      </div>
    </div>

    <div
      v-if="attentionOpen"
      :id="attentionPanelId"
      ref="attentionPanel"
      class="attention-panel"
      :style="attentionPosition"
      role="dialog"
      aria-label="需要我处理列表"
      tabindex="-1"
      @keydown="attentionKeys"
    >
      <header class="attention-panel-head">
        <strong>需要我处理</strong>
        <span class="attention-panel-meta">当前项目 · {{ attentionItems.length }} 项</span>
        <button type="button" class="attention-panel-close" aria-label="关闭需要我处理列表" @click="closeAttention(true)">×</button>
      </header>
      <div v-if="!attentionItems.length" class="attention-empty">
        当前项目暂无等待回复、待验收或执行失败的任务
      </div>
      <div v-else class="attention-list">
        <button
          v-for="item in attentionItems"
          :key="item.task.id"
          type="button"
          class="attention-item"
          :data-attention-kind="item.kind"
          :data-taskid="item.task.id"
          @click="chooseAttentionItem(item)"
        >
          <div class="attention-item-top">
            <span class="attention-item-title">{{ item.task.title }}</span>
            <span class="attention-item-badge" :data-kind="item.kind">{{ item.badge }}</span>
          </div>
          <p class="attention-item-reason">{{ item.reason }}</p>
          <div class="attention-item-meta">
            <span>{{ item.topicName }}</span>
            <span v-if="item.archived" class="attention-archived-tag">已归档</span>
          </div>
        </button>
      </div>
    </div>

    <div v-if="boardScope === 'archived'" class="board archive-board" id="board" @scroll="closeMenu">
      <div class="archive-banner">
        <div class="archive-banner-text">
          <strong>已归档任务</strong>
          <span>共 {{ archivedTasks.length }} 个 · 保留原专题、聊天记录、草稿与工作区，不会终止任何进程</span>
        </div>
        <button type="button" class="archive-back-btn" @click="setBoardScope('active')">返回日常看板</button>
      </div>
      <div v-if="!archivedTasks.length" class="board-empty-panel">
        <p>暂无已归档任务</p>
        <small>已确认完成的任务可从卡片归档到这里，随时查看或恢复。</small>
        <button type="button" class="board-filter-reset" @click="setBoardScope('active')">返回日常看板</button>
      </div>
      <div v-else-if="!filteredTasks.length" class="board-empty-panel">
        <p>已归档任务中没有匹配结果</p>
        <button type="button" class="board-filter-reset" @click="clearFilters">清除筛选</button>
      </div>
      <div v-else class="archive-grid">
        <article
          v-for="task in filteredTasks"
          :key="task.id"
          class="task-card archived-card"
          :class="{ selected: selected === task.id, 'waiting-for-user': presentation(task).pendingInteractionCount > 0 }"
          :data-taskid="task.id"
          @click="emit('select', task)"
        >
          <div class="task-top">
            <h3 :aria-label="task.title">
              <button
                class="task-select"
                :aria-pressed="selected === task.id"
                :aria-label="'选择任务 ' + task.title"
                :aria-describedby="'task-status-' + task.id + (unread[task.conversationId] ? ' task-unread-' + task.id : '')"
                :title="task.title"
                @click.stop="emit('select', task)"
              >
                <span class="task-title">{{ task.title }}</span>
                <span
                  v-if="unread[task.conversationId]"
                  :id="'task-unread-' + task.id"
                  class="unread"
                  role="img"
                  aria-label="有新回复"
                />
              </button>
            </h3>
            <span :id="'task-status-' + task.id" class="task-status" :data-status="presentation(task).status">{{
              presentation(task).label
            }}<small v-if="presentation(task).pendingInteractionCount > 1"> · {{ presentation(task).pendingInteractionCount }}</small></span>
          </div>
          <div class="archive-card-meta">
            <span class="archive-topic-tag">专题 · {{ topicName(task.topicId) }}</span>
            <span class="archive-flag">已归档</span>
          </div>
          <div
            v-if="deliveries?.[task.id]?.phase || summarizeSubagents(subagents, task.projectId, task.conversationId).length"
            class="task-auxiliary"
          >
            <SubagentBadge :runs="summarizeSubagents(subagents, task.projectId, task.conversationId)" :online="online" @open="emit('subagents', task)" />
            <span
              v-if="deliveries?.[task.id]?.phase"
              class="task-delivery-badge"
              :class="deliveries[task.id].phase"
              :title="'自动交付: ' + deliveryView(deliveries[task.id]).label"
            >交付 · {{ deliveryView(deliveries[task.id]).label }}</span>
          </div>
          <div class="task-bottom">
            <div class="task-identity">
              <span class="task-number">KW-{{ task.id.slice(0, 6) }}</span>
              <GitStatusView v-if="task.executionId" :status="git[task.id]" />
            </div>
            <div class="task-actions">
              <button
                type="button"
                class="restore-task"
                :aria-label="'恢复任务 ' + task.title"
                :title="archiveUnknown[task.id] === 'restore_task' ? '重试恢复（保留原操作标识）' : '恢复到原专题'"
                :aria-busy="!!archiving[task.id]"
                :disabled="!online || !!archiving[task.id]"
                @click.stop="emit('restore', task)"
              >{{ archiving[task.id] ? '恢复中…' : archiveUnknown[task.id] === 'restore_task' ? '重试恢复' : '恢复' }}</button>
              <div class="task-actions-menu" @focusout="menuBlur" @click.stop @keydown.stop>
                <button type="button" class="task-menu-toggle" aria-label="任务操作" title="任务操作" aria-haspopup="menu" :aria-expanded="openMenu === task.id" :aria-controls="'task-menu-' + task.id" @click.stop="toggleMenu(task.id, $event)"><svg viewBox="0 0 24 24" width="15" height="15" fill="none" aria-hidden="true"><circle cx="5" cy="12" r="1.5" fill="currentColor"/><circle cx="12" cy="12" r="1.5" fill="currentColor"/><circle cx="19" cy="12" r="1.5" fill="currentColor"/></svg></button>
                <div v-if="openMenu === task.id" :id="'task-menu-' + task.id" :style="menuPosition" class="task-menu-panel" role="menu" aria-label="任务操作" @keydown="menuKeys">
                  <button role="menuitem" @click="openMenu = ''; emit('select', task)">打开任务对话</button>
                  <button
                    role="menuitem"
                    :disabled="!online || !!archiving[task.id]"
                    @click="openMenu = ''; menuTrigger?.focus(); emit('restore', task)"
                  >{{ archiving[task.id] ? '恢复中…' : archiveUnknown[task.id] === 'restore_task' ? '重试恢复' : '恢复到看板' }}</button>
                </div>
              </div>
            </div>
          </div>
        </article>
      </div>
    </div>

    <div v-else class="board" :class="{ 'is-filtered': hasActiveFilter }" id="board" @scroll="closeMenu">
      <header v-if="isMobile && !hasActiveFilter" class="mobile-board-header" aria-label="当前专题操作">
        <span :id="topicDescriptionId" class="sr-only">{{ currentTopic?.name }}，{{ topicCounts[mobileTopic] ?? 0 }} 个任务</span>
        <CustomSelect
          class="mobile-topic"
          aria-label="当前看板专题"
          :aria-describedby="topicDescriptionId"
          :title="currentTopic?.name"
          :model-value="mobileTopic"
          :options="topicOptions"
          @update:model-value="emit('topic', $event)"
        >
          <template #trigger="{ option }">
            <span class="mobile-topic-name">{{ option?.label ?? '选择专题' }}</span>
            <span class="mobile-topic-count">{{ topicCounts[mobileTopic] ?? 0 }}</span>
          </template>
          <template #option="{ option }">
            <span class="mobile-option-name">{{ option.label }}</span>
            <span class="mobile-option-count">{{ topicCounts[option.value] ?? 0 }}</span>
          </template>
          <template #footer="{ close }">
            <button type="button" class="mobile-add-topic" data-action="new-topic" :disabled="!online" @click="close(); emit('addTopic')">
              <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 5v14M5 12h14" /></svg>
              新建专题
            </button>
            <button v-if="currentTopic && !currentTopic.protected" type="button" class="mobile-delete-topic" :aria-label="'删除专题 ' + currentTopic.name" title="删除当前专题" :disabled="!online" @click="close(); emit('deleteTopic', currentTopic)">
              <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 11v5M14 11v5" /></svg>
            </button>
          </template>
        </CustomSelect>
        <button type="button" class="mobile-new-task" data-action="new-task" :aria-label="'在 ' + (currentTopic?.name ?? '当前专题') + ' 新建任务'" title="新建任务" :disabled="!online || !currentTopic" @click="emit('addTask', mobileTopic)">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 5v14M5 12h14" /></svg>
          任务
        </button>
      </header>
      <div v-if="hasActiveFilter && !visibleTopics.length" class="board-empty-panel">
        <p>当前日常看板中没有匹配的任务</p>
        <small v-if="archivedTasks.length">共有 {{ archivedTasks.length }} 个已归档任务，可切换到「已归档」搜索查看。</small>
        <div class="board-empty-actions">
          <button type="button" class="board-filter-reset" @click="clearFilters">清除筛选</button>
          <button v-if="archivedTasks.length" type="button" class="archive-back-btn" @click="setBoardScope('archived')">查看已归档</button>
        </div>
      </div>
      <section
        v-for="topic in visibleTopics"
        :key="topic.id"
        class="column"
        :class="{ 'mobile-hidden': !hasActiveFilter && mobileTopic !== topic.id }"
        :data-topicid="topic.id"
        :aria-label="topic.name"
      >
        <header class="column-head">
          <h2>{{ topic.name }}</h2>
          <span class="count">{{
            filteredTasks.filter((t) => t.topicId === topic.id).length
          }}</span>
          <div class="column-actions">
            <button
              v-if="!topic.protected"
              class="icon"
              data-action="column-delete-topic"
              :aria-label="'删除专题 ' + topic.name"
              :disabled="!online"
              @click="emit('deleteTopic', topic)"
            ><svg viewBox="0 0 24 24" width="15" height="15" fill="none" aria-hidden="true"><circle cx="5" cy="12" r="1.5" fill="currentColor"/><circle cx="12" cy="12" r="1.5" fill="currentColor"/><circle cx="19" cy="12" r="1.5" fill="currentColor"/></svg></button
            ><button
              class="icon"
              data-action="column-new-task"
              :aria-label="'在 ' + topic.name + ' 新建任务'"
              :disabled="!online"
              @click="emit('addTask', topic.id)"
            ><svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" aria-hidden="true"><path d="M12 5v14M5 12h14"/></svg></button>
          </div>
        </header>
        <div class="column-cards" @scroll="closeMenu">
          <article
            v-for="task in filteredTasks.filter((t) => t.topicId === topic.id)"
            :key="task.id"
            class="task-card"
            :class="{ selected: selected === task.id, 'waiting-for-user': presentation(task).pendingInteractionCount > 0 }"
            :data-taskid="task.id"
            @click="emit('select', task)"
          >
            <div class="task-top">
              <h3 :aria-label="task.title">
                <button
                  class="task-select"
                  :aria-pressed="selected === task.id"
                  :aria-label="'选择任务 ' + task.title"
                  :aria-describedby="'task-status-' + task.id + (unread[task.conversationId] ? ' task-unread-' + task.id : '')"
                  :title="task.title"
                  @click.stop="emit('select', task)"
                >
                  <span class="task-title">{{ task.title }}</span>
                  <span v-if="task.titleState && task.titleState !== 'ready'" class="task-title-status" :title="task.titleError || '正在根据完整需求总结标题'">{{ task.titleState === 'running' || task.titleState === 'pending' ? '正在总结标题…' : task.titleState === 'needs_model' ? '待选模型总结标题' : '标题暂用需求摘要' }}</span>
                  <span
                    v-if="unread[task.conversationId]"
                    :id="'task-unread-' + task.id"
                    class="unread"
                    role="img"
                    aria-label="有新回复"
                  />
                </button>
              </h3>
              <span :id="'task-status-' + task.id" class="task-status" :data-status="presentation(task).status">{{
                presentation(task).label
              }}<small v-if="presentation(task).pendingInteractionCount > 1"> · {{ presentation(task).pendingInteractionCount }}</small></span>
            </div>
            <div
              v-if="deliveries?.[task.id]?.phase || summarizeSubagents(subagents,task.projectId,task.conversationId).length"
              class="task-auxiliary"
            >
              <SubagentBadge :runs="summarizeSubagents(subagents,task.projectId,task.conversationId)" :online="online" @open="emit('subagents',task)" />
              <span
                v-if="deliveries?.[task.id]?.phase"
                class="task-delivery-badge"
                :class="deliveries[task.id].phase"
                :title="'自动交付: ' + deliveryView(deliveries[task.id]).label"
              >交付 · {{ deliveryView(deliveries[task.id]).label }}</span>
            </div>
            <div class="task-bottom">
              <div class="task-identity">
                <span class="task-number">KW-{{ task.id.slice(0, 6) }}</span>
                <GitStatusView v-if="task.executionId" :status="git[task.id]" />
              </div>
              <div class="task-actions">
              <button
                v-if="canArchive(task)"
                type="button"
                class="archive-task"
                :aria-label="'归档任务 ' + task.title"
                :title="archiveUnknown[task.id] === 'archive_task' ? '重试归档（保留原操作标识）' : '归档任务'"
                :aria-busy="!!archiving[task.id]"
                :disabled="!online || !!archiving[task.id] || !!stopBlocked[task.conversationId]"
                @click.stop="emit('archive', task)"
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4" width="18" height="4" rx="1"/><path d="M5 8v10a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8"/><path d="M10 12h4"/></svg>
              </button>
              <button
                v-if="task.executionId && !isDeliveryActive(deliveries?.[task.id]?.phase)"
                class="merge-task"
                aria-label="合并到主分支"
                :title="git[task.id]?.reason || '合并到主分支'"
                :disabled="!online || stopBlocked[task.conversationId] || task.status === 'running' || presentation(task).status === 'waiting_user'"
                @click.stop="emit('merge', task)"
              >
                <MergeIcon />
              </button>
              <button
                v-if="presentation(task).status === 'waiting_user' || !isDeliveryActive(deliveries?.[task.id]?.phase)"
                class="start-task"
                :class="{ 'needs-participation': presentation(task).status === 'waiting_user' }"
                :aria-label="actionLabel(task)"
                :title="actionLabel(task)"
                :aria-busy="
                  presentation(task).status !== 'waiting_user' && (!!pending[task.conversationId] || task.status === 'running')
                "
                :disabled="
                  presentation(task).status !== 'waiting_user' && (!online ||
                  stopBlocked[task.conversationId] || pending[task.conversationId] ||
                  task.status === 'running' ||
                  (['idle', 'failed', 'interrupted'].includes(presentation(task).status) &&
                    ['starting', 'running'].includes(
                      conversations[task.conversationId]?.runState ?? '',
                    )))
                "
                @click.stop="
                  presentation(task).status === 'waiting_user'
                    ? emit('process', task)
                    : ['idle', 'failed', 'interrupted'].includes(presentation(task).status)
                      ? emit('start', task)
                      : emit('select', task)
                "
              >
                <TaskActionIcon
                  :status="presentation(task).status"
                  :interaction-kind="presentation(task).interactionKind"
                  :pending="pending[task.conversationId]"
                />
              </button>
              <div class="task-actions-menu" @focusout="menuBlur" @click.stop @keydown.stop>
                <button type="button" class="task-menu-toggle" aria-label="任务操作" title="任务操作" aria-haspopup="menu" :aria-expanded="openMenu===task.id" :aria-controls="'task-menu-'+task.id" @click.stop="toggleMenu(task.id,$event)"><svg viewBox="0 0 24 24" width="15" height="15" fill="none" aria-hidden="true"><circle cx="5" cy="12" r="1.5" fill="currentColor"/><circle cx="12" cy="12" r="1.5" fill="currentColor"/><circle cx="19" cy="12" r="1.5" fill="currentColor"/></svg></button>
                <div v-if="openMenu===task.id" :id="'task-menu-'+task.id" :style="menuPosition" class="task-menu-panel" role="menu" aria-label="任务操作" @keydown="menuKeys">
                  <button role="menuitem" @click="openMenu='';emit('select',task)">打开任务对话</button>
                  <button v-if="completion(task)" role="menuitem" @click="openMenu='';menuTrigger?.focus();emit('complete',task)">标记任务完成</button>
                  <button
                    v-if="canArchive(task)"
                    role="menuitem"
                    :disabled="!online || !!archiving[task.id] || !!stopBlocked[task.conversationId]"
                    @click="openMenu='';menuTrigger?.focus();emit('archive',task)"
                  >{{ archiving[task.id] ? '归档中…' : archiveUnknown[task.id] === 'archive_task' ? '重试归档' : '归档任务' }}</button>
                </div>
              </div>
              </div>
            </div>
          </article>
          <div v-if="!filteredTasks.some((t) => t.topicId === topic.id)" class="empty">
            暂无任务，点击上方 ＋ 添加
          </div>
        </div>
      </section>
    </div>
  </section>
</template>

<style scoped>
.task-actions-menu{position:relative;flex-shrink:0}.task-menu-toggle{border:0;background:transparent;color:var(--ink-muted);width:28px;min-height:28px;padding:0;font-size:16px}.task-menu-panel{position:absolute;right:0;bottom:32px;width:184px;border:1px solid var(--line-hairline);border-radius:8px;background:var(--bg-card);padding:5px;box-shadow:var(--shadow-popover);z-index:2}.task-menu-panel button{display:flex;align-items:center;width:100%;text-align:left;min-height:34px;border:0;border-radius:6px;background:transparent;color:var(--ink-primary);font-size:13px;padding:6px 10px}.task-menu-panel button:hover:not(:disabled){background:var(--bg-subtle)}
</style>
