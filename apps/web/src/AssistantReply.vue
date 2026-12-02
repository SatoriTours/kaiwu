<script setup lang="ts">
import { computed, ref } from 'vue';
import type { Message, Task, GitStatus, Execution, DeliverySummary, ToolRecord, ReportCheck, Conversation } from './types.ts';
import type { ChatEntry } from './chat-messages.ts';
import MarkdownContent from './MarkdownContent.vue';
import { messageText, turnSummary, replySummary, replyLinks } from './chat-messages.ts';
import { taskState } from './task-state.ts';
import { gitStatusLabel } from './git.ts';
import { isDeliveryActive } from './delivery.ts';
import { isWebPreviewable } from './preview.ts';
import type { TaskPreview } from './types.ts';
import { formatRoundTime, livePreviewRoundId } from './result-history.ts';
import { createCompletionIntent } from './task-completion.ts';

const props = withDefaults(
  defineProps<{
    entry?: ChatEntry;
    quietPlaceholder?: boolean;
    stopPending?: boolean;
    message?: Message;
    updates?: Message[];
    isLatest?: boolean;
    isMultiRound?: boolean;
    selectedRound?: boolean;
    task?: Task;
    git?: GitStatus;
    execution?: Execution;
    delivery?: DeliverySummary;
    conversation?: Conversation;
    online?: boolean;
    pending?: boolean;
    preview?: TaskPreview;
  }>(),
  {
    isLatest: false,
    isMultiRound: false,
    selectedRound: false,
    online: true,
    pending: false,
  }
);

const emit = defineEmits<{
  preview: [roundId: string];
  files: [roundId: string];
  merge: [];
  complete: [];
  reply: [messageId: string];
}>();

const effectiveEntry = computed<ChatEntry>(() => {
  if (props.entry) return props.entry;
  const msg = props.message ?? { id: 'fallback', role: 'assistant', text: '', delivery: 'complete' };
  return {
    id: msg.id,
    role: 'assistant',
    message: msg,
    updates: props.updates ?? [msg],
  };
});

const summary = computed(() => {
  if (props.quietPlaceholder && props.entry?.isPlaceholder) return "";
  if (props.entry) {
    if (props.stopPending && !report.value?.summary && !messageText(props.entry.message).trim()) return "";
    return turnSummary(props.stopPending ? { ...props.entry, loading: false } : props.entry);
  }
  const summaryMsg = [...(props.updates ?? [])].reverse().find(
    m => messageText(m).trim() || (m.displayText !== undefined && m.text.includes('<kaiwu-report>'))
  ) ?? props.message;
  return summaryMsg ? replySummary(summaryMsg) : '无文字说明';
});

const loading = computed(() => !!effectiveEntry.value.loading && !props.stopPending);
const round = computed(() => effectiveEntry.value.round);
const report = computed(() => round.value?.report);

const liveRoundId = computed(() => livePreviewRoundId(props.task, props.conversation, props.execution));

const roundTools = computed<ToolRecord[]>(() => {
  if (round.value) {
    if (round.value.id?.startsWith('legacy:') && !round.value.tools?.length) {
      const rounds = props.conversation?.rounds ?? [];
      return rounds.at(-1)?.id === round.value.id ? (props.execution?.tools ?? []) : [];
    }
    return round.value.tools ?? [];
  }
  if (props.isLatest && !(props.conversation?.rounds?.length) && props.execution?.tools?.length) {
    return props.execution.tools;
  }
  return [];
});

const updatesList = computed(() => {
  if (effectiveEntry.value.updates?.length) return effectiveEntry.value.updates;
  if (props.updates?.length) return props.updates;
  if (props.message) return [props.message];
  return [];
});

const links = computed(() => {
  const set = new Set<string>();
  for (const u of updatesList.value) {
    for (const link of replyLinks(u)) {
      set.add(link);
      if (set.size >= 6) break;
    }
    if (set.size >= 6) break;
  }
  return [...set];
});

const deliveryActive = computed(() => (props.delivery ? isDeliveryActive(props.delivery.phase) : false));

const latestPresentation = computed(() => {
  if (!props.task) return undefined;
  return taskState(props.task, props.conversation, props.execution);
});

const currentResult = computed(() => {
  const id = liveRoundId.value;
  if (!id) return false;
  if (round.value) return !!round.value.id && round.value.id === id;
  return !!props.isLatest && id.startsWith('legacy:');
});
// A finished chat turn is not necessarily a development result (project chat
// and task discussion before development have no execution at all).
const historical = computed(() =>
  !!props.task?.executionId &&
  !!round.value?.id &&
  (round.value.phase === 'finished' || round.value.phase === 'confirmed') &&
  !currentResult.value
);
const isCurrentRound = computed(() => {
  const rounds = props.conversation?.rounds ?? [];
  if (round.value && rounds.length) return round.value.id === rounds.at(-1)?.id;
  return !!props.isLatest;
});
const roundTime = computed(() => formatRoundTime(round.value?.startedAt));
const historicalResultVisible = ref(false);
const hasDetails = computed(() => !!report.value || !!roundTools.value.length || !!round.value?.reportError || updatesList.value.length > 1);
const missingChecks = computed(() => (report.value?.checks ?? []).filter(c => c.claim !== 'not_run' && !roundTools.value.some(t => t.id === c.toolId && !!t.result)).length);
const evidencedChecks = computed(() => (report.value?.checks ?? []).filter(c => roundTools.value.some(t => t.id === c.toolId && !!t.result && !t.failed)).length);
const returnedToolCount = computed(() => roundTools.value.filter(t => !!t.result).length);
const failedToolCount = computed(() => roundTools.value.filter(t => !!t.failed).length);
const primaryTools = computed(() => roundTools.value.slice(0, 3));
const extraTools = computed(() => roundTools.value.slice(3));

const confirmable = computed(() => {
  if (!currentResult.value || !latestPresentation.value || !liveRoundId.value) return false;
  return (
    !deliveryActive.value &&
    latestPresentation.value.status !== 'waiting_user' &&
    !!latestPresentation.value.confirmRoundId &&
    latestPresentation.value.confirmRoundId === liveRoundId.value
  );
});

const completedConfirmed = computed(() => {
  if (!currentResult.value || !latestPresentation.value) return false;
  return latestPresentation.value.status === 'completed' && latestPresentation.value.resultConfirmed;
});

const completionEligible = computed(() => {
  if (!confirmable.value || !props.task) return false;
  return !!createCompletionIntent({
    task: props.task,
    conversation: props.conversation,
    execution: props.execution,
    delivery: props.delivery,
    online: props.online,
    pending: props.pending || !!props.stopPending,
  });
});

const canShowMergeAction = computed(() =>
  !!props.task?.executionId && !deliveryActive.value && props.git?.state !== 'merged'
);

const workspaceFact = computed(() => {
  const dirtyCount = Array.isArray(props.git?.dirtyFiles) ? props.git.dirtyFiles.length : 0;
  if (dirtyCount > 0) return `有 ${dirtyCount} 项未提交改动`;
  if (props.git?.state === 'ahead') return `任务分支领先 ${props.git.mainBranch || '主分支'}`;
  if (props.git?.state === 'merged') return `已合并至 ${props.git.mainBranch || '主分支'}`;
  if (props.git) return gitStatusLabel(props.git);
  if (report.value?.results?.length) return `AI 报告 ${report.value.results.length} 项成果`;
  return '待核对工作区改动';
});

const verificationFact = computed(() => {
  if (report.value?.checks?.length) {
    if (failedToolCount.value > 0) return `工具失败 ${failedToolCount.value} 项 · 需先复核`;
    if (missingChecks.value > 0) return `AI 报告 ${report.value.checks.length} 项 · ${evidencedChecks.value} 项有依据（${missingChecks.value} 项待核实）`;
    return `${evidencedChecks.value}/${report.value.checks.length} 项有本轮工具依据`;
  }
  if (roundTools.value.length > 0) {
    if (failedToolCount.value > 0) return `${returnedToolCount.value}/${roundTools.value.length} 项已返回 · ${failedToolCount.value} 项失败`;
    return `${returnedToolCount.value}/${roundTools.value.length} 项工具已返回 · 无验证报告`;
  }
  return '本轮无验证依据 · 确认不改写为通过';
});

const gitFact = computed(() => {
  if (!props.git) return '尚未读取 Git 状态';
  return props.git.mainBranch ? `${gitStatusLabel(props.git)} · ${props.git.mainBranch}` : gitStatusLabel(props.git);
});

function toolPreview(tool: ToolRecord): string {
  const raw = tool.input?.trim();
  if (!raw) return '';
  if (raw.startsWith('{')) {
    try {
      const parsed = JSON.parse(raw);
      const val = parsed?.command ?? parsed?.cmd ?? parsed?.path ?? parsed?.file_path ?? parsed?.file ?? parsed?.pattern;
      if (typeof val === 'string' && val.trim()) {
        const clean = val.replace(/\s+/g, ' ').trim();
        return clean.length > 64 ? clean.slice(0, 64) + '…' : clean;
      }
    } catch {
      // fall through
    }
  }
  const clean = raw.replace(/\s+/g, ' ').trim();
  return clean.length > 64 ? clean.slice(0, 64) + '…' : clean;
}

function toolStatusLabel(tool: ToolRecord): string {
  if (tool.failed) return '失败';
  if (tool.result) return '已返回';
  return loading.value ? '执行中' : '未收到回执';
}

const previewButtonLabel = computed(() => {
  if (props.preview && isWebPreviewable(props.preview)) {
    return '打开网页';
  }
  return '查看结果';
});

function claimLabel(claim?: string) {
  return (
    (
      {
        passed: 'AI 报告通过',
        failed: 'AI 报告失败',
        not_run: '未执行',
        unknown: '待核实',
      } as Record<string, string>
    )[claim ?? ''] ?? '待核实'
  );
}

function evidenceLabel(check: ReportCheck) {
  const tool = roundTools.value.find(t => check.toolId && t.id === check.toolId);
  if (!tool) return '缺少本轮依据';
  if (tool.failed) return '执行失败';
  if (tool.result) return tool.name === 'bash' ? '命令完成' : '工具已返回';
  return '执行中';
}
function onPreviewClick() {
  if (liveRoundId.value) {
    emit('preview', liveRoundId.value);
  }
}
</script>

<template>
  <div class="assistant-turn-container" :class="{ historical, 'is-current-round': isMultiRound && isCurrentRound, 'is-selected-round': selectedRound }">
    <div v-if="isMultiRound && round" class="round-turn-meta">
      <span class="round-pill" :class="isCurrentRound || currentResult ? 'current' : selectedRound ? 'selected' : 'historical'">
        {{ isCurrentRound ? '当前轮' : currentResult ? '最新开发成果' : selectedRound ? '已选历史轮' : '历史轮次' }}
      </span>
      <span v-if="roundTime" class="round-turn-time">{{ roundTime }}</span>
      <span v-if="round.phase === 'confirmed'" class="round-confirmed-tag">已确认</span>
    </div>
    <div class="message-bubble" :class="{'history-body':historical}">
      <MarkdownContent v-if="summary" class="assistant-summary-markdown" :text="summary" />
      <div v-if="links.length" class="reply-links" aria-label="结果链接">
        <small>结果链接</small>
        <a v-for="url in links" :key="url" :href="url" target="_blank" rel="noopener noreferrer">{{ url }}</a>
      </div>
      <p v-if="report?.checks?.length" class="verification-brief">
        {{ report.checks.length }} 项检查 · {{ evidencedChecks }} 项有执行依据
      </p>
      <p v-if="missingChecks" class="verification-warning">{{ missingChecks }} 项缺少本轮依据，待核实</p>

      <!-- V3 Direct Tool Evidence (latest eligible development result only) -->
      <section v-if="currentResult && !deliveryActive" class="v3-tool-evidence" aria-label="实际工具依据">
        <div class="v3-evidence-head">
          <div class="v3-evidence-title">
            <strong>实际工具依据</strong>
            <span class="v3-evidence-count">
              <template v-if="roundTools.length">共 {{ roundTools.length }} 项 · {{ returnedToolCount }} 已返回<template v-if="failedToolCount"> · {{ failedToolCount }} 失败</template></template>
              <template v-else>本轮未记录</template>
            </span>
          </div>
          <span class="v3-evidence-sep">与 AI 摘要独立</span>
        </div>
        <ul v-if="primaryTools.length" class="v3-tool-list">
          <li v-for="tool in primaryTools" :key="tool.id" class="v3-tool-row">
            <span class="v3-tool-name">{{ tool.name }}</span>
            <span v-if="toolPreview(tool)" class="v3-tool-cmd">{{ toolPreview(tool) }}</span>
            <span class="v3-tool-state" :class="{ failed: tool.failed, returned: !tool.failed && !!tool.result }">{{ toolStatusLabel(tool) }}</span>
          </li>
        </ul>
        <details v-if="extraTools.length" class="v3-tool-more">
          <summary>展开其余 {{ extraTools.length }} 项工具记录</summary>
          <ul class="v3-tool-list">
            <li v-for="tool in extraTools" :key="tool.id" class="v3-tool-row">
              <span class="v3-tool-name">{{ tool.name }}</span>
              <span v-if="toolPreview(tool)" class="v3-tool-cmd">{{ toolPreview(tool) }}</span>
              <span class="v3-tool-state" :class="{ failed: tool.failed, returned: !tool.failed && !!tool.result }">{{ toolStatusLabel(tool) }}</span>
            </li>
          </ul>
        </details>
        <p v-if="!roundTools.length" class="v3-tool-empty">本轮未记录到实际工具调用；AI 文字说明不自动等同于已执行修改或测试。</p>
      </section>

      <!-- V3 Decision Card (latest eligible development result awaiting acceptance only) -->
      <section v-if="confirmable" class="v3-decision-card" aria-label="成果验收决策" tabindex="-1">
        <div class="v3-decision-head">
          <strong>本轮成果待验收 · 有依据的下一步</strong>
          <span>确认完成与 Git 合并彼此独立</span>
        </div>
        <dl class="v3-decision-facts">
          <div class="v3-fact-cell">
            <dt>工作区变动</dt>
            <dd>{{ workspaceFact }}</dd>
          </div>
          <div class="v3-fact-cell">
            <dt>工具与验证</dt>
            <dd>{{ verificationFact }}</dd>
          </div>
          <div class="v3-fact-cell">
            <dt>Git 状态</dt>
            <dd>{{ gitFact }}</dd>
          </div>
        </dl>
        <div class="v3-decision-actions">
          <button
            type="button"
            class="primary v3-confirm-btn"
            :disabled="!completionEligible"
            @click.stop="emit('complete')"
          >
            确认任务完成
          </button>
          <button
            v-if="canShowMergeAction"
            type="button"
            class="v3-merge-btn"
            :disabled="!online || pending || stopPending || task?.status === 'running'"
            @click.stop="emit('merge')"
          >
            合并到主分支…
          </button>
        </div>
      </section>

      <div v-if="loading || hasDetails || currentResult || historical || round" class="reply-footer">
    <details v-if="loading || hasDetails || round" class="assistant-turn-details">
      <summary class="assistant-turn-summary" :aria-label="loading ? undefined : '执行详情'" :class="{'pending-line':loading}"><span v-if="loading" class="turn-spinner" aria-hidden="true"></span><span :role="loading ? 'status' : undefined">{{ loading ? (roundTools.length || report ? '正在开发…' : '正在回复…') : '执行详情' }}</span><svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6"><path d="m7 10 5 5 5-5"/></svg></summary>
      <div class="assistant-turn-body">
        <!-- 1. Report details (if round.report exists) -->
        <div v-if="report" class="round-report-section">
          <!-- 方案 Plan -->
          <details v-if="report.plan?.length" class="round-sub-details" open>
            <summary>方案 ({{ report.plan.length }})</summary>
            <ol class="plan-list">
              <li v-for="(p, i) in report.plan" :key="i">{{ p }}</li>
            </ol>
          </details>

          <!-- 成果 Results -->
          <details v-if="report.results?.length" class="round-sub-details" open>
            <summary>成果 ({{ report.results.length }})</summary>
            <div v-for="(res, i) in report.results" :key="i" class="feature-row">
              <span class="feature-check">✓</span>
              <span>{{ res }}</span>
            </div>
          </details>

          <!-- 验证 Checks -->
          <details v-if="report.checks?.length" class="round-sub-details" open>
            <summary>验证 ({{ report.checks.length }})</summary>
            <div v-for="(check, i) in report.checks" :key="i" class="check-row">
              <div class="row between">
                <span>{{ check.title }}</span>
                <small>{{ claimLabel(check.claim) }}</small>
              </div>
              <details v-if="check.toolId && roundTools.some(t => t.id === check.toolId)" class="check-evidence-details">
                <summary>{{ evidenceLabel(check) }} · 查看依据</summary>
                <template v-for="t in roundTools.filter(t => t.id === check.toolId)" :key="t.id">
                  <MarkdownContent v-if="t.input" :text="t.input" format="json" />
                  <MarkdownContent v-if="t.result" :text="t.result" format="json" />
                </template>
              </details>
              <p v-else class="check-missing">
                {{ check.claim === 'not_run' ? '未执行验证' : '缺少本轮执行依据，结果待核实' }}
              </p>
            </div>
          </details>

          <!-- 下一步 Next -->
          <div v-if="report.next?.length" class="progress-next">
            <small>下一步</small>
            <p v-for="(item, i) in report.next" :key="i">{{ item }}</p>
          </div>

          <!-- 问题与阻塞 Question & Blockers -->
          <div v-if="report.question || report.blockers?.length" class="progress-attention" role="status">
            <strong v-if="report.question">需要你决定：{{ report.question }}</strong>
            <p v-for="b in report.blockers ?? []" :key="b">{{ b }}</p>
          </div>
        </div>

        <!-- 2. Tool records (所有工具) -->
        <details v-if="roundTools.length" class="round-sub-details tools-details">
          <summary>工具执行记录 ({{ roundTools.length }})</summary>
          <ul class="tool-records">
            <li v-for="tool in roundTools" :key="tool.id">
              <details>
                <summary>
                  {{ tool.name }} · {{ tool.failed ? '失败' : tool.result ? '已返回' : loading ? '执行中' : '未收到结束回执' }}
                </summary>
                <MarkdownContent v-if="tool.input" :text="tool.input" format="json" />
                <MarkdownContent v-if="tool.result" :text="tool.result" format="json" />
              </details>
            </li>
          </ul>
        </details>

        <!-- 3. Original messages / updates / raw report (旧原文) -->
        <details v-if="updatesList.length" class="round-sub-details updates-details" :open="!report">
          <summary>对话原文与过程记录 ({{ updatesList.length }})</summary>
          <div v-for="(update, i) in updatesList" :key="update.id" class="progress-update" :data-message-id="update.id">
            <small v-if="updatesList.length > 1">第 {{ i + 1 }} 条更新</small>
            <MarkdownContent class="text" :text="messageText(update) || update.text" />
            <details v-if="update.displayText !== undefined || update.text.includes('<kaiwu-report>')" class="raw-report">
              <summary>原始回复与报告数据</summary>
              <MarkdownContent :text="update.text" />
            </details>
          </div>
        </details>

        <!-- 4. Report error if any -->
        <p v-if="round?.reportError" class="check-missing" role="status">{{ round.reportError }}</p>

      <dl v-if="round" class="reply-info"><dt>执行端</dt><dd>pi · {{task?'任务':'项目'}} Agent</dd><template v-if="roundTime"><dt>时间</dt><dd>{{roundTime}}</dd></template><dt>轮次</dt><dd>{{round.id}}</dd><dt v-if="conversation">会话</dt><dd v-if="conversation">{{conversation.sessionId}}</dd></dl>
      </div>
    </details>

    <!-- 6. Bottom action bar for latest round only -->
    <div v-if="confirmable || completedConfirmed" class="turn-result-actions" role="region" aria-label="成果验收与操作">
      <template v-if="confirmable">
        <div class="result-action-row">
          <button type="button" class="compact-btn" @click.stop="onPreviewClick">
            {{ previewButtonLabel }}
          </button>
          <button v-if="preview?.artifacts?.length && liveRoundId" type="button" class="compact-btn" :disabled="!online || pending" @click.stop="emit('files', liveRoundId)">文件产物（{{preview.artifacts.length}}）</button>

        </div>
      </template>
      <template v-else-if="completedConfirmed">
        <div class="completed-compact-bar">
          <div class="completed-compact-status">
            <span class="completed-badge">已完成</span>
            <span v-if="git?.state === 'merged'" class="merged-tag">已合并 · {{ git?.mainBranch || '主分支' }}</span>
            <span v-else-if="git && !deliveryActive" class="unmerged-label">{{ gitStatusLabel(git) }}<template v-if="git?.mainBranch"> · {{ git.mainBranch }}</template></span>
          </div>
          <div class="completed-compact-actions">
            <button type="button" class="compact-btn" @click.stop="onPreviewClick">
              {{ previewButtonLabel }}
            </button>
            <button v-if="preview?.artifacts?.length && liveRoundId" type="button" class="compact-btn" :disabled="!online || pending" @click.stop="emit('files', liveRoundId)">文件产物（{{preview.artifacts.length}}）</button>
          </div>
        </div>
      </template>
    </div>
    <div v-if="historical" class="historical-result-actions">
      <button type="button" class="compact-btn" :aria-expanded="historicalResultVisible" @click="historicalResultVisible = !historicalResultVisible">查看结果</button>
    </div>
      </div>
      <div v-if="historicalResultVisible && historical" class="historical-result">
        <div class="historical-result-head">
          <strong>历史结果记录</strong>
          <span v-if="roundTime" class="historical-result-time">{{ roundTime }}</span>
          <span class="historical-readonly-badge">只读</span>
        </div>
        <p>保留的是当轮回复与执行依据，历史网页效果未存档，不代表当前工作区。</p>
        <MarkdownContent :text="round?.report?.summary || summary" />
        <ul v-if="round?.report?.results?.length" class="historical-result-items">
          <li v-for="(item, idx) in round.report.results" :key="idx">{{ item }}</li>
        </ul>
        <details v-if="round?.tools?.length" class="historical-result-tools">
          <summary>本轮执行依据（{{ round.tools.length }} 项）</summary>
          <ul class="tool-records">
            <li v-for="tool in round.tools" :key="tool.id">
              <details>
                <summary>{{ tool.name }} · {{ tool.failed ? '失败' : tool.result ? '已返回' : '未收到结束回执' }}</summary>
                <MarkdownContent v-if="tool.input" :text="tool.input" format="json" />
                <MarkdownContent v-if="tool.result" :text="tool.result" format="json" />
              </details>
            </li>
          </ul>
        </details>
      </div>

    </div>
  </div>
</template>
