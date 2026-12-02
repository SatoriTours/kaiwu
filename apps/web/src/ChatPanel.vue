<script setup lang="ts">
import StopTurnButton from "./StopTurnButton.vue";
import type { TurnStopView } from "./turn-stop.ts";
import AttachmentList from "./AttachmentList.vue";
import { ref, watch, nextTick, computed, onMounted, onUnmounted } from "vue";
import type { Conversation, Task, Execution, GitStatus, Message, DeliverySummary, TaskPreview, Attachment, SubagentSummary } from "./types.ts";
import { isStartRequest } from "./workbench.ts";
import {taskState} from "./task-state.ts";
import MergeIcon from "./MergeIcon.vue";
import { isMergeRequest } from "./git.ts";
import TaskActionIcon from "./TaskActionIcon.vue";
import AssistantReply from "./AssistantReply.vue";
import {groupChatMessages, filterChatEntries, type ChatEntry} from './chat-messages.ts';
import {failureView} from './failure.ts';
import ChatFailure from "./ChatFailure.vue";
import MarkdownContent from "./MarkdownContent.vue";
import DeliveryStatus from "./DeliveryStatus.vue";
import { isDeliveryActive } from "./delivery.ts";
import InteractionCard from "./InteractionCard.vue";
import InteractionHistory from './InteractionHistory.vue';
import InteractionIcon from './InteractionIcon.vue';
import "./interaction.css";
import {
  splitInteractions,
  interactionPresentation,
  isInteractionCollapsed,
  type InteractionRequest,
  type InteractionAnswers,
  type InteractionOthers,
} from "./interaction.ts";
import SubagentBadge from "./SubagentBadge.vue";
import { getRoundOptions, livePreviewRoundId } from "./result-history.ts";
const props = defineProps<{
  subagents?: SubagentSummary[];
  conversation: Conversation;
  tasks:Task[];
  task?: Task;
  git?: GitStatus;
  execution?: Execution;
  delivery?: DeliverySummary;
  projectName: string;
  draft: string;
  attachments?:Attachment[];
  uploading?:boolean;
  pending: boolean;
  online: boolean;
  agentAvailable: boolean;
  visible: boolean;
  preview?: TaskPreview;
  canStop: boolean;
  turnStop?: TurnStopView;
  canQueryStop: boolean;
  canArchive?: boolean;
  archiving?: boolean;
  archiveUnknown?: 'archive_task' | 'restore_task';
}>();
const emit = defineEmits<{
  subagents: [];
  draft: [string];
  attach:[File[]];
  removeAttachment:[string];
  screenshot:[];
  send: [];
  stopTurn: [];
  queryStop: [];
  retryMessage: [messageId: string];
  project: [];
  create: [];
  close: [];
  resume: [];
  start: [];
  merge: [];
  complete: [];
  archive: [];
  restore: [];
  model: [];
  files:[string];
  previewResult:[string];
  acceptDelivery: [summary: DeliverySummary];
  pauseDelivery: [summary: DeliverySummary];
  resumeDelivery: [summary: DeliverySummary];
  cancelDelivery: [summary: DeliverySummary];
  extendBudgetDelivery: [summary: DeliverySummary];
  answerInteraction: [
    payload: {
      conversationId: string;
      requestId: string;
      requestVersion: number;
      answerMode: "form" | "text";
      answers?: InteractionAnswers;
      others?: InteractionOthers;
      comment?: string;
      text?: string;
    },
  ];
  cancelInteraction: [payload: { conversationId: string; requestId: string; requestVersion: number }];
  retryInteraction: [payload: { conversationId: string; requestId: string; requestVersion: number }];
}>();
const attachmentInput=ref<HTMLInputElement>();
function acceptFiles(files:FileList|null){if(files?.length)emit("attach",Array.from(files))}
function pasteFiles(e:ClipboardEvent){if(e.clipboardData?.files.length){e.preventDefault();acceptFiles(e.clipboardData.files)}}
function dropFiles(e:DragEvent){if(e.dataTransfer?.files.length){e.preventDefault();acceptFiles(e.dataTransfer.files)}}
const now = ref(Date.now());
const taskStatus=computed(()=>props.task?taskState(props.task,props.conversation,props.execution,undefined,now.value).status:pendingInteractions.value.some(ix=>ix.blocking)?'waiting_user':'idle');
// Notices belong to a turn, never to idle connection state.
const notices = computed(() => new Map(rawChatEntries.value.map(entry =>
  [entry.id, failureView(props.conversation, props.execution, entry)])));
const canRetry = computed(() => props.online && props.agentAvailable && !props.pending && !props.turnStop?.blocks &&
 !props.draft.trim() && !props.attachments?.length && !props.uploading &&
 !['starting', 'running'].includes(props.conversation.runState));
const deliveryActive=computed(()=>props.delivery?isDeliveryActive(props.delivery.phase):false);
const chatFilter = ref<'all' | 'questions'>('all');
const rounds = computed(() => props.conversation.rounds ?? []);
const latestRoundId = computed(() => rounds.value.at(-1)?.id ?? '');
const liveResultRoundId = computed(() => livePreviewRoundId(props.task, props.conversation, props.execution));
const roundOptions = computed(() => getRoundOptions(rounds.value, props.conversation));
const selectedRoundId = ref('');
const viewingHistoricalRound = computed(() => !!selectedRoundId.value && selectedRoundId.value !== latestRoundId.value);
const selectedIsLiveDevelopmentResult = computed(() =>
  viewingHistoricalRound.value && !!liveResultRoundId.value && selectedRoundId.value === liveResultRoundId.value
);
const selectedRoundOption = computed(() => roundOptions.value.find(o => o.id === selectedRoundId.value));

watch(() => props.conversation.id, () => {
  selectedRoundId.value = '';
});
watch(rounds, (list) => {
  if (selectedRoundId.value && !list.some(r => r.id === selectedRoundId.value)) {
    selectedRoundId.value = '';
  }
});

async function selectHistoryRound(roundId: string) {
  if (!roundId || roundId === latestRoundId.value) {
    await returnToLatest();
    return;
  }
  selectedRoundId.value = roundId;
  if (chatFilter.value !== 'all') chatFilter.value = 'all';
  userInteractedScroll.value = true;
  await nextTick();
  const target = Array.from(messages.value?.querySelectorAll<HTMLElement>('[data-round-id]') ?? [])
    .find(el => el.dataset.roundId === roundId);
  if (target && messages.value) {
    target.scrollIntoView({ behavior: 'auto', block: 'nearest' });
  }
}

async function returnToLatest() {
  selectedRoundId.value = '';
  userInteractedScroll.value = true;
  await nextTick();
  if (messages.value) {
    messages.value.scrollTop = messages.value.scrollHeight;
  }
}

const rawChatEntries = computed(() =>
  groupChatMessages(props.conversation.messages, {
    runState: props.conversation.runState,
    taskStatus: taskStatus.value,
    rounds: props.conversation.rounds,
  })
);

const chatEntries = computed(() => filterChatEntries(rawChatEntries.value, chatFilter.value));

async function setChatFilter(filter: 'all' | 'questions') {
  chatFilter.value = filter;
}

function onQuestionKeydown(e: KeyboardEvent, messageId: string) {
  if (chatFilter.value !== 'questions') return;
  if (e.key === 'Enter' || e.key === ' ' || e.key === 'Spacebar') {
    e.preventDefault();
    locateQuestion(messageId);
  }
}

async function locateQuestion(messageId: string) {
  chatFilter.value = 'all';
  userInteractedScroll.value = true;
  await nextTick();
  const el = messages.value?.querySelector<HTMLElement>(`[data-message-id~="${messageId}"]`)
    ?? messages.value?.querySelector<HTMLElement>(`[data-message-id="${messageId}"]`);
  if (el && messages.value) {
    el.scrollIntoView({ behavior: 'smooth', block: 'center' });
    const nextAssistant = el.nextElementSibling as HTMLElement | null;
    if (nextAssistant?.classList.contains('assistant')) {
      const details = nextAssistant.querySelector<HTMLDetailsElement>('details.assistant-turn-details, details.assistant-detail');
      if (details) details.open = true;
    }
  }
}
// Expiry is wall-clock driven: a pending native request past its deadline must
// leave the answer queue even when no snapshot arrives in between.
let expiryClock: ReturnType<typeof setInterval> | undefined;
onMounted(() => {
  expiryClock = setInterval(() => {
    now.value = Date.now();
  }, 1000);
});
onUnmounted(() => {
  if (expiryClock) clearInterval(expiryClock);
});
const interactionLists = computed(() => splitInteractions(props.conversation.interactions, now.value));
const pendingInteractions = computed(() => interactionLists.value.pending);
const interactionCard = ref<InstanceType<typeof InteractionCard>>();
const interactionView = computed(() => pendingInteractions.value[0] ? interactionPresentation(pendingInteractions.value[0]) : undefined);
const interactionCollapsed = ref(false);
const userChoseChatOverride = ref(false);

watch(() => props.conversation.id, () => {
  interactionCollapsed.value = pendingInteractions.value[0] ? isInteractionCollapsed(pendingInteractions.value[0]) : false;
  userChoseChatOverride.value = false;
});

const shouldCollapseComposer = computed(() => {
  return pendingInteractions.value.length > 0 && !interactionCollapsed.value && !userChoseChatOverride.value;
});

watch(() => pendingInteractions.value.map(ix=>`${ix.id}:${ix.version}`).join(','), () => {
  // A new prompt must not remove the composer while the user is typing in it.
  userChoseChatOverride.value = document.activeElement === editor.value;
});
const historyInteractions = computed(() => interactionLists.value.history);
const interactionEntries = computed(() => {
  const byMessage = new Map<string, string>(), byRound = new Map<string, string>();
  for (const entry of rawChatEntries.value) {
    if (entry.role !== 'assistant') continue;
    for (const message of entry.updates ?? [entry.message]) byMessage.set(message.id, entry.id);
    const roundId = entry.round?.id ?? entry.userMessage?.id;
    if (roundId && !byRound.has(roundId)) byRound.set(roundId, entry.id);
  }
  return new Map((props.conversation.interactions ?? []).map(ix=>[ix.id,
    (ix.sourceMessageId ? byMessage.get(ix.sourceMessageId) : undefined) ?? (ix.roundId ? byRound.get(ix.roundId) : undefined)]));
});
function interactionEntryId(ix: InteractionRequest): string | undefined { return interactionEntries.value.get(ix.id); }
function entryInteractions(entry: ChatEntry, requests: InteractionRequest[]) {
  return requests.filter(ix=>interactionEntryId(ix) === entry.id);
}
const detachedHistory = computed(() => {
  // Filtering messages must not hide the only route to a saved answer.
  const visibleEntries = new Set(chatEntries.value.map(entry=>entry.id));
  return historyInteractions.value.filter(ix=>!visibleEntries.has(interactionEntryId(ix) ?? ''));
});
function retryInteraction(ix: InteractionRequest) {
  emit('retryInteraction', { conversationId: props.conversation.id, requestId: ix.id, requestVersion: ix.version });
}
async function openInteraction(requestId?: string) {
  userChoseChatOverride.value = false;
  await nextTick();
  if (interactionCard.value) {
    await interactionCard.value.openRequest(requestId);
    return;
  }
  // A saved but unconfirmed answer is handled in history, never resent by viewing it.
  const target = Array.from(messages.value?.querySelectorAll<HTMLDetailsElement>('details.interaction-history-card') ?? []).find(el=>
    requestId ? el.dataset.interactionId === requestId : !!el.querySelector('.uncertain, .not_sent, .recorded, .dispatching'));
  if (target) { target.open = true; target.scrollIntoView({ block: 'nearest' }); target.querySelector('summary')?.focus(); }
}
const messages = ref<HTMLElement>();
const userInteractedScroll = ref(false);
async function showLatestReply(messageID?: string) {
  await nextTick();
  userInteractedScroll.value = true;
  const replies = Array.from(messages.value?.querySelectorAll<HTMLElement>('.message.assistant') ?? []);
  const target = messageID
    ? Array.from(messages.value?.querySelectorAll<HTMLElement>('[data-message-id]') ?? []).find(
        (el) => el.dataset.messageId === messageID || el.dataset.messageId?.split(/\s+/).includes(messageID),
      )
    : undefined;
  const el = messageID ? target?.closest<HTMLElement>('.message.assistant') ?? target : replies.at(-1);
  if (!el || !messages.value) return;
  const detail = el.querySelector<HTMLDetailsElement>('details.assistant-turn-details, details.assistant-detail');
  if (detail) detail.open = true;
  messages.value.scrollTop += el.getBoundingClientRect().top - messages.value.getBoundingClientRect().top;
}

const editor = ref<HTMLTextAreaElement>();
const stopNotice = ref<HTMLElement>();
async function stopTurn(event: MouseEvent) {
  const hasFocus = document.activeElement === event.currentTarget;
  const id = props.conversation.id;
  emit("stopTurn");
  if (hasFocus) {
    await nextTick();
    if (props.visible && props.conversation.id === id && props.turnStop)
      stopNotice.value?.focus({ preventScroll: true });
  }
}
async function queryStop(event: MouseEvent) {
  const hasFocus = document.activeElement === event.currentTarget;
  emit("queryStop");
  if (hasFocus) {
    await nextTick();
    stopNotice.value?.focus({ preventScroll: true });
  }
}
async function focusReviewResult(roundId?: string) {
  chatFilter.value = 'all';
  selectedRoundId.value = '';
  userInteractedScroll.value = true;
  await nextTick();
  const root = messages.value;
  if (!root) return;
  const roundEl = roundId
    ? Array.from(root.querySelectorAll<HTMLElement>('[data-round-id]')).find(el => el.dataset.roundId === roundId)
    : undefined;
  const decision = (roundEl?.querySelector<HTMLElement>('.v3-decision-card'))
    ?? root.querySelector<HTMLElement>('.v3-decision-card');
  const target = decision ?? roundEl ?? Array.from(root.querySelectorAll<HTMLElement>('.message.assistant')).at(-1);
  if (target) {
    target.scrollIntoView({ behavior: 'auto', block: 'center' });
    if (decision) decision.focus({ preventScroll: true });
    else document.getElementById('chat-title')?.focus({ preventScroll: true });
  }
}
async function focusFailure(roundId?: string) {
  chatFilter.value = 'all';
  selectedRoundId.value = '';
  userInteractedScroll.value = true;
  await nextTick();
  const root = messages.value;
  if (!root) return;
  const roundEl = roundId
    ? Array.from(root.querySelectorAll<HTMLElement>('[data-round-id]')).find(el => el.dataset.roundId === roundId)
    : undefined;
  const notice = roundEl?.querySelector<HTMLElement>('.turn-notice')
    ?? Array.from(root.querySelectorAll<HTMLElement>('.turn-notice')).at(-1);
  const target = notice ?? roundEl ?? Array.from(root.querySelectorAll<HTMLElement>('.message')).at(-1);
  if (target) {
    target.scrollIntoView({ behavior: 'auto', block: 'center' });
    if (notice) notice.focus({ preventScroll: true });
    else document.getElementById('chat-title')?.focus({ preventScroll: true });
  }
}
const previewing = ref(false);
async function focusEditor(){previewing.value=false;await nextTick();editor.value?.focus()}
defineExpose({focusEditor,openInteraction,focusReviewResult,focusFailure});
watch(
  () => props.conversation.id,
  () => {
    previewing.value = false;
  },
);
watch(
  () => props.draft,
  (draft) => {
    if (!draft) previewing.value = false;
  },
);
async function togglePreview() {
  previewing.value = !previewing.value;
  if (!previewing.value) {
    await nextTick();
    editor.value?.focus();
  }
}
let renderedID = "";
watch(
  [() => props.conversation.id, () => props.visible],
  async ([id, visible], _previous, onCleanup) => {
    let current = true;
    onCleanup(() => { current = false; });
    // Initial mount, scope changes and reopening on mobile all start at the latest reply.
    await nextTick();
    if (!current) return;
    renderedID = id;
    if (messages.value && visible && messages.value.clientHeight > 0)
      messages.value.scrollTop = messages.value.scrollHeight;
  },
  { flush: "post", immediate: true },
);
watch(
  () => props.conversation.messages.map((m) => m.text).join("\n"),
  async () => {
    const id = props.conversation.id,
      el = messages.value;
    if (userInteractedScroll.value) {
      userInteractedScroll.value = false;
      return;
    }
    const bottom =
      props.visible &&
      id === renderedID &&
      el && el.clientHeight > 0 &&
      el.scrollHeight - el.scrollTop - el.clientHeight < 2;
    await nextTick();
    if (el && bottom && props.conversation.id === id && props.visible)
      el.scrollTop = el.scrollHeight;
  },
);
function keydown(event: KeyboardEvent) {
  const fromDraft = event.target === editor.value ||
    (event.target instanceof HTMLElement && event.target.classList.contains("draft-preview"));
  if (
    event.key === "Enter" &&
    (fromDraft || event.ctrlKey || event.metaKey) &&
    !event.shiftKey &&
    !event.isComposing && event.keyCode !== 229
  ) {
    event.preventDefault();
    if (!props.turnStop?.blocks) emit("send");
  }
}
const states: Record<string, string> = {
  idle: "就绪",
  starting: "启动中",
  running: "回复中",
  interrupted: "已中断",
  failed: "调用失败",
};
function deliveryLabel(message:Message){
 if(message.delivery==='uncertain')return message.role==='assistant'?'回复中断':'上次执行中断';
 if(message.role==='user'&&['accepted','complete'].includes(message.delivery))return '已发送';
 return deliveryLabels[message.delivery];
}
const deliveryLabels: Record<string, string> = {
  pending: "待接受",
  accepted: "已接受",
  complete: "轮次结束",
  failed: "失败",
  uncertain: "发送结果未知",
  not_sent: "未发送",
};
</script>
<template>
  <aside @paste="pasteFiles" @dragover.prevent @drop="dropFiles" class="chat" id="chat" aria-label="项目或任务聊天">
    <header class="chat-head" :title="'pi 会话：'+conversation.sessionId">
      <div class="row">
        <div>
          <h2 id="chat-title" tabindex="-1">
            {{
              task ? "任务对话 · " + task.title : "项目对话 · " + projectName
            }}
          </h2>
          <span v-if="task?.archived" class="chat-archived-badge">已归档</span>

          <button v-if="interactionView" class="chat-interaction-status" @click="openInteraction()"><InteractionIcon :kind="interactionView.kind" />{{ interactionView.label }}<span v-if="pendingInteractions.length > 1"> · {{ pendingInteractions.length }}</span></button>
        </div>
      </div>
      <div v-if="task" class="chat-actions">
        <button
          v-if="task.archived"
          type="button"
          class="chat-restore-task"
          :aria-label="'恢复任务 ' + task.title"
          :title="archiveUnknown === 'restore_task' ? '重试恢复（保留原操作标识）' : '恢复到日常看板'"
          :disabled="!online || archiving"
          @click="emit('restore')"
        >
          {{ archiving ? '恢复中…' : archiveUnknown === 'restore_task' ? '重试恢复' : '恢复到看板' }}
        </button>
        <button
          v-else-if="canArchive"
          type="button"
          class="chat-archive-task"
          aria-label="归档任务"
          :title="archiveUnknown === 'archive_task' ? '重试归档（保留原操作标识）' : '归档已完成任务'"
          :disabled="!online || archiving || turnStop?.blocks"
          @click="emit('archive')"
        >
          {{ archiving ? '归档中…' : archiveUnknown === 'archive_task' ? '重试归档' : '归档' }}
        </button>
        <button
          v-if="task.executionId && !deliveryActive"
          class="merge-task"
          aria-label="合并到主分支"
          :title="git?.reason || '合并到主分支'"
          :disabled="!online || pending || turnStop?.blocks || task.status === 'running'"
          @click="emit('merge')"
        >
          <MergeIcon />
        </button>
        <button class="return" @click="emit('project')">← 返回项目对话</button>
        <button
          v-if="['idle', 'failed', 'interrupted'].includes(taskStatus) && !deliveryActive"
          class="start-task"
          :aria-label="
            pending
              ? '启动中…'
              : taskStatus === 'failed'
                ? '重试开发'
                : taskStatus === 'interrupted' ? '继续开发' : '开始开发'
          "
          :title="
            pending
              ? '启动中…'
              : taskStatus === 'failed'
                ? '重试开发'
                : taskStatus === 'interrupted' ? '继续开发' : '开始开发'
          "
          :aria-busy="pending"
          :disabled="
            !online ||
            pending || turnStop?.blocks ||
            ['starting', 'running'].includes(
              conversation.runState,
            )
          "
          @click="emit('start')"
        >
          <TaskActionIcon :status="taskStatus" :pending="pending" />
        </button>
      </div>
    <div class="chat-filter-bar row between" role="toolbar" aria-label="聊天过滤">
      <div class="chat-filter-tabs">
        <button
          type="button"
          class="chat-filter-btn"
          :class="{ active: chatFilter === 'all' }"
          :aria-pressed="chatFilter === 'all'"
          @click="setChatFilter('all')"
        >
          全部
        </button>
        <button
          type="button"
          class="chat-filter-btn"
          :class="{ active: chatFilter === 'questions' }"
          :aria-pressed="chatFilter === 'questions'"
          @click="setChatFilter('questions')"
        >
          只看我的问题
        </button>
      </div>

    </div>
      <button class="chat-close" aria-label="收起聊天" title="收起聊天" autofocus @click="emit('close')">×</button>
    </header>
    <slot name="notice" />

    <div class="progress-panel">
      <DeliveryStatus
        v-if="delivery"
        :summary="delivery"
        :task-title="task?.title"
        :accepting="pending || !!turnStop?.blocks"
        :controlling="pending || !!turnStop?.blocks"
        @accept="s => emit('acceptDelivery', s)"
        @pause="s => emit('pauseDelivery', s)"
        @resume="s => emit('resumeDelivery', s)"
        @cancel="s => emit('cancelDelivery', s)"
        @extendBudget="s => emit('extendBudgetDelivery', s)"
      />
    </div>
    <nav v-if="roundOptions.length > 1" class="round-history-bar" aria-label="多轮记录导航">
      <div class="round-history-head">
        <span class="round-history-label">多轮记录 · {{ roundOptions.length }} 轮</span>
        <div class="round-history-chips" role="group" aria-label="选择轮次">
          <button
            v-for="(opt, idx) in roundOptions"
            :key="opt.id"
            type="button"
            class="round-history-chip"
            :class="{
              'is-latest': opt.id === latestRoundId,
              'is-active': selectedRoundId ? selectedRoundId === opt.id : opt.id === latestRoundId,
            }"
            :aria-pressed="selectedRoundId ? selectedRoundId === opt.id : opt.id === latestRoundId"
            :title="opt.label"
            @click="selectHistoryRound(opt.id)"
          >
            <span class="round-chip-tag">{{ opt.id === latestRoundId ? '当前' : '#' + (idx + 1) }}</span>
            <span v-if="opt.timeStr" class="round-chip-time">{{ opt.timeStr }}</span>
            <span class="round-chip-summary">{{ opt.requestSummary }}</span>
          </button>
        </div>
      </div>
      <div v-if="viewingHistoricalRound" class="round-history-active-banner" :class="{ 'is-live-result': selectedIsLiveDevelopmentResult }" role="status">
        <div class="round-banner-info">
          <strong>{{ selectedIsLiveDevelopmentResult ? '正在查看最新开发成果' : '正在查看历史轮次' }}</strong>
          <span v-if="selectedRoundOption?.timeStr" class="round-banner-time">{{ selectedRoundOption.timeStr }}</span>
          <span class="round-banner-note">{{ selectedIsLiveDevelopmentResult ? '后续仍有普通对话，操作可用性以当前实时状态为准' : '仅只读展示当轮记录与依据，不代表当前工作区' }}</span>
        </div>
        <button type="button" class="round-return-latest" @click="returnToLatest">{{ selectedIsLiveDevelopmentResult ? '返回最新对话' : '返回最新' }}</button>
      </div>
    </nav>
    <div
      class="messages"
      id="messages"
      ref="messages"
      aria-label="当前会话消息"
    >

      <article
        v-for="(entry, index) in chatEntries"
        :key="entry.id"
        class="message"
        :data-message-id="entry.updates?.length ? entry.updates.map(u => u.id).join(' ') : entry.message.id"
        :data-round-id="entry.round?.id"
        :class="[entry.role, { 'question-clickable': chatFilter === 'questions', 'is-selected-round': !!entry.round && selectedRoundId === entry.round.id }]"
        :data-delivery="entry.message.delivery"
        :tabindex="chatFilter === 'questions' ? 0 : undefined"
        :role="chatFilter === 'questions' ? 'button' : undefined"
        :aria-label="chatFilter === 'questions' ? '点击定位此问题：' + entry.message.text.slice(0, 30) : entry.role === 'user' ? '我的消息' : entry.role === 'assistant' ? 'pi 的回复' : '系统消息'"
        @click="chatFilter === 'questions' ? locateQuestion(entry.message.id) : undefined"
        @keydown="chatFilter === 'questions' ? onQuestionKeydown($event, entry.message.id) : undefined"
      >
        <div class="message-stack">
        <div v-if="entry.role === 'system' || chatFilter === 'questions'" class="message-meta">
          <strong v-if="entry.role === 'system'">系统</strong>
          <span v-if="chatFilter === 'questions'" class="jump-hint">点击定位至对话 ↗</span>
        </div>
        <AssistantReply
          v-if="entry.role === 'assistant' && (!entry.isPlaceholder || !entryInteractions(entry, pendingInteractions).length)"
          :quiet-placeholder="!!notices.get(entry.id)"
          :stop-pending="turnStop?.blocks && entry.round?.id === conversation.rounds?.at(-1)?.id"
          :entry="entry"
          :message="entry.message"
          :updates="entry.updates"
          :is-latest="index === chatEntries.length - 1"
          :is-multi-round="roundOptions.length > 1"
          :selected-round="!!entry.round && selectedRoundId === entry.round.id"
          :task="task"
          :conversation="conversation"
          :git="git"
          :execution="execution"
          :delivery="delivery"
          :online="online"
          :pending="pending"
          :preview="preview"
          @files="id => emit('files', id)"
          @preview="id => emit('previewResult', id)"
          @merge="emit('merge')"
          @complete="emit('complete')"
          @reply="showLatestReply"
        />
        <template v-else-if="entry.role !== 'assistant'"><MarkdownContent class="text" :text="entry.message.text" /><AttachmentList :items="entry.message.attachments??[]" :conversation-id="conversation.id" /></template>
        <button v-for="ix in entryInteractions(entry, pendingInteractions)" :key="ix.id" class="interaction-inline-prompt" @click="openInteraction(ix.id)"><InteractionIcon :kind="interactionPresentation(ix).kind" />{{ interactionPresentation(ix).heading }} · 打开处理</button>
        <InteractionHistory :requests="entryInteractions(entry, historyInteractions)" :now="now" :pending="pending || !!turnStop?.blocks" :online="online" @retry="retryInteraction" />
        <ChatFailure v-if="notices.get(entry.id)?.placement === entry.role" :key="conversation.id + ':' + entry.id" :failure="notices.get(entry.id)!" :can-retry="canRetry" @retry="emit('retryMessage', entry.message.id)" />
        <div v-if="entry.role !== 'assistant' && !notices.get(entry.id)" class="message-status"><span>{{ deliveryLabel(entry.message) }}</span></div>
        </div>
      </article>

      <div v-if="!conversation.messages.length" class="context-card">
        <strong>{{ task ? "开始这个任务的沟通" : "从一个想法开始" }}</strong>
        <p>
          {{
            task?.request ??
            "先讨论整个项目；需要独立推进的工作，可以创建为左侧的任务卡片。"
          }}
        </p>
        <button
          v-if="!task"
          class="quick-create"
          :disabled="!online"
          @click="emit('create')"
        >
          ＋ 创建任务卡片
        </button>
      </div>

      <!-- Legacy requests without a matching message remain readable, never reactivated. -->
      <InteractionHistory :requests="detachedHistory" :now="now" :pending="pending || !!turnStop?.blocks" :online="online" @retry="retryInteraction" />

      <!-- Interaction parse error if any -->
      <div v-if="conversation.rounds?.some(r => r.interactionError)" class="context-card" role="alert">
        <strong>交互解析提示</strong>
        <p>{{ conversation.rounds.find(r => r.interactionError)?.interactionError }}</p>
        <small>可直接在下方输入框中发送文字消息继续沟通。</small>
      </div>

      <!-- Interaction notice if any (e.g. unknown method / oversized content cancelled) -->
      <div
        v-for="round in (conversation.rounds || []).filter(r => r.interactionNotice)"
        :key="round.id + '-notice'"
        class="context-card"
        role="status"
      >
        <strong>交互能力说明</strong>
        <p>{{ round.interactionNotice }}</p>
      </div>

    </div>

    <!-- Active pending interaction card (non-modal local card inside chat panel) -->
    <InteractionCard
      v-if="pendingInteractions.length > 0"
      ref="interactionCard"
      :requests="pendingInteractions"
      :conversation-id="conversation.id"
      :pending="pending || !!turnStop?.blocks"
      :online="online"
      @collapse-change="val => interactionCollapsed = val"
      @submit="payload => emit('answerInteraction', payload)"
      @cancel="payload => emit('cancelInteraction', payload)"
      @retry="payload => emit('retryInteraction', payload)"
    />

    <SubagentBadge :runs="subagents ?? []" :online="online" @open="emit('subagents')" />
    <div v-show="turnStop" class="turn-stop-bar">
      <div ref="stopNotice" role="status" aria-label="停止当前轮状态" tabindex="-1">
        {{ turnStop?.text }}<template v-if="turnStop?.detail">：{{ turnStop.detail }}</template>
      </div>
      <button v-if="turnStop?.query" type="button" :disabled="!canQueryStop || turnStop.checking" @click="queryStop">
        查询停止回执
      </button>
    </div>
    <div v-if="shouldCollapseComposer" class="composer-collapsed-bar" role="status">
      <span>{{ interactionView?.label }}，不是开发完成</span>
      <button
        type="button"
        class="composer-expand-btn"
        @click="userChoseChatOverride = true"
      >
        发送其他消息 ↗
      </button>
      <StopTurnButton v-if="canStop" @click="stopTurn" />
    </div>

    <div v-else class="composer">
      <AttachmentList :items="attachments??[]" :conversation-id="conversation.id" editable @remove="emit('removeAttachment',$event)" />
      <p v-if="attachments?.length" class="attachment-draft-note">仅作为本次消息附件，不写入项目</p>
      <p v-if="uploading" role="status">正在上传附件，完成后可发送…</p>
      <input ref="attachmentInput" type="file" multiple hidden @change="acceptFiles(($event.target as HTMLInputElement).files);($event.target as HTMLInputElement).value=''" />
      <div class="editor" @keydown="keydown">
        <div
          v-if="previewing"
          class="draft-preview"
          aria-label="当前草稿预览"
          tabindex="0"
        >
          <MarkdownContent v-if="draft.trim()" :text="draft" />
          <span v-else class="draft-preview-empty">暂无内容可预览</span>
        </div>
        <textarea
          v-show="!previewing"
          id="draft"
          ref="editor"
          aria-label="当前会话草稿"
          :value="draft"
          maxlength="5000"
          :placeholder="
            task ? '补充这个任务的要求……' : '提出项目想法，或讨论接下来做什么……'
          "
          @input="emit('draft', ($event.target as HTMLTextAreaElement).value)"
        />
        <div class="row">
          <button type="button" class="composer-icon-btn" aria-label="添加附件" title="添加图片或文件，也可粘贴／拖入" :disabled="uploading||pending||!online" @click="attachmentInput?.click()"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48"/></svg></button>
          <button type="button" class="composer-icon-btn" aria-label="截图" title="截图（需要浏览器安全上下文）" :disabled="uploading||pending||!online" @click="emit('screenshot')"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2"/><circle cx="8.5" cy="9.5" r="1.5"/><path d="m21 15-5-5L5 20"/></svg></button>
        <button
          class="preview-toggle"
          :aria-label="previewing ? '返回编辑' : '预览 Markdown'"
          :title="previewing ? '返回编辑' : '预览 Markdown'"
          :aria-pressed="previewing"
          @click="togglePreview"
        >
          <svg
            v-if="!previewing"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="1.6"
            aria-hidden="true"
          >
            <path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12Z" />
            <circle cx="12" cy="12" r="3" />
          </svg>
          <svg
            v-else
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="1.6"
            stroke-linecap="round"
            stroke-linejoin="round"
            aria-hidden="true"
          >
            <path d="m16 3 5 5-12 12-6 1 1-6Z M13 6l5 5" />
          </svg>
        </button>
          <button type="button" class="model-picker" aria-label="选择会话模型" :title="conversation.profile.model ? `当前模型: ${conversation.profile.model}${conversation.pendingProfile ? ' (下一轮将变更为 ' + conversation.pendingProfile.model + ')' : ''}` : '选择当前会话的 pi 模型'" :disabled="pending || !online" @click="emit('model')">pi · {{ conversation.pendingProfile?.model ? `${conversation.pendingProfile.model} (待生效)` : (conversation.profile.model || '选择模型') }}</button
          >
          <StopTurnButton v-if="canStop" @click="stopTurn" />
          <button
            id="send"
            class="primary"
            :disabled="
              !online ||
              (!agentAvailable &&
                !isStartRequest(draft) &&
                !isMergeRequest(draft)) ||
              pending || uploading || turnStop?.blocks ||
              (['starting', 'running'].includes(
                conversation.runState,
              ) &&
                !isMergeRequest(draft)) ||
              (!draft.trim()&&!attachments?.length)
            "
            @click="emit('send')"
          >
            {{ pending ? "提交中…" : "发送 ↑" }}
          </button>
        </div>
      </div>

    </div>
  </aside>
</template>

<style scoped>
.attachment-draft-note{font-size:10px;color:var(--muted);margin:4px 0}
.chat-archived-badge{display:inline-flex;align-items:center;height:20px;margin-top:4px;padding:0 7px;border-radius:99px;background:var(--bg-subtle,#f4f5f7);color:var(--ink-muted,#64748b);font-size:11px;font-weight:550}
.chat-archive-task,.chat-restore-task{display:inline-flex;align-items:center;justify-content:center;min-height:28px;padding:0 10px;border:1px solid var(--line-input,#d5dce4);border-radius:6px;background:var(--bg-card,#fff);color:var(--ink-secondary,#334155);font-size:12px;font-weight:550;white-space:nowrap}
.chat-restore-task{border-color:var(--accent-bright,#0d9488);color:var(--accent,#0f766e);background:var(--accent-soft,#f0fdfa)}
.chat-archive-task:hover:not(:disabled){background:var(--bg-subtle,#f4f5f7);color:var(--ink-primary,#0f172a)}
.chat-restore-task:hover:not(:disabled){background:var(--accent-soft-2,#ccfbf1)}
.turn-stop-bar{display:flex;align-items:center;justify-content:space-between;gap:8px;padding:4px 19px 0;color:var(--muted);font-size:12px;flex-shrink:0}
.turn-stop-bar [role=status]{min-width:0;overflow-wrap:anywhere}
.turn-stop-bar button{font-size:inherit;flex-shrink:0}
.chat .editor .row>button.stop-turn-button:not(#send):hover,.stop-turn-button:hover{background:var(--theme-inset)}
@media(max-width:600px){
  .turn-stop-bar{padding-inline:13px}
  .chat-archive-task,.chat-restore-task{min-height:44px;padding:0 12px}
  .turn-stop-bar button,.chat .editor .row>button.stop-turn-button:not(#send),.composer-collapsed-bar .stop-turn-button{min-width:44px;min-height:44px}
}
</style>
