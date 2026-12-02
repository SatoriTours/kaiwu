import type {
  Conversation,
  DeliverySummary,
  Execution,
  MergeOperation,
  Round,
  SubagentSummary,
  Task,
  Topic,
} from "./types.ts";
import { taskState } from "./task-state.ts";
import { latestDevelopmentRound } from "./result-history.ts";
import {
  getPendingInteractions,
  interactionPresentation,
  isExpired,
} from "./interaction.ts";
import { isDeliveryActive } from "./delivery.ts";
import { mergeFinished } from "./merge.ts";
import { APIError } from "./api.ts";
import { failureView } from "./failure.ts";
import { groupChatMessages } from "./chat-messages.ts";

export type BoardScope = "active" | "archived";

export type BoardStatusFilter =
  | "all"
  | "waiting_user"
  | "needs_confirmation"
  | "running"
  | "failed"
  | "interrupted"
  | "idle"
  | "completed";

export const BOARD_STATUS_OPTIONS: ReadonlyArray<{
  value: BoardStatusFilter;
  label: string;
}> = [
  { value: "all", label: "全部状态" },
  { value: "waiting_user", label: "等待回复" },
  { value: "needs_confirmation", label: "待验收" },
  { value: "running", label: "执行中" },
  { value: "failed", label: "执行失败" },
  { value: "interrupted", label: "已中断" },
  { value: "idle", label: "未开始" },
  { value: "completed", label: "已完成" },
];

export interface BoardStateContext {
  conversations: Record<string, Conversation>;
  executions?: Record<string, Execution>;
  deliveries?: Record<string, DeliverySummary>;
  merges?: Record<string, MergeOperation>;
  subagents?: Record<string, SubagentSummary>;
  stopBlocked?: Record<string, boolean>;
}

export type AttentionKind = "waiting" | "review" | "failed";

export interface AttentionItem {
  task: Task;
  kind: AttentionKind;
  badge: string;
  reason: string;
  topicName: string;
  archived: boolean;
  interactionId?: string;
  roundId?: string;
}

function roundBeforeConfirmation(
  rounds: Round[] | undefined,
  id: string,
  confirmed: string,
): boolean {
  if (!id || !rounds?.length) return false;
  for (const round of rounds) {
    if (round.id === confirmed) break;
    if (round.id === id) return true;
  }
  return false;
}

/**
 * Mirrors server/internal/workbench/archive.go checkArchive strictly.
 * Returns true ONLY for unarchived, explicitly confirmed completed tasks
 * with no running session, blocking stop, pending/undelivered/unsettled
 * interaction, active delivery, active/needs_check merge, or active subagent.
 */
export function canArchiveTask(
  task: Task | undefined,
  ctx: BoardStateContext,
  now = Date.now(),
): boolean {
  if (!task || task.archived) return false;
  if (task.status !== "completed") return false;
  if (!task.executionId) return false;

  const conversation = ctx.conversations[task.conversationId];
  const execution = ctx.executions?.[task.executionId];
  if (!conversation || !execution) return false;

  if (
    conversation.id !== task.conversationId ||
    conversation.projectId !== task.projectId ||
    conversation.taskId !== task.id
  ) {
    return false;
  }
  if (
    execution.id !== task.executionId ||
    (execution.taskId !== undefined && execution.taskId !== task.id) ||
    (execution.conversationId !== undefined &&
      execution.conversationId !== conversation.id) ||
    execution.phase !== "confirmed"
  ) {
    return false;
  }

  const latest = latestDevelopmentRound(conversation);
  if (!latest || latest.phase !== "confirmed") return false;

  if (!["idle", "interrupted", "failed"].includes(conversation.runState)) {
    return false;
  }

  if (
    conversation.stop?.phase === "stopping" ||
    conversation.stop?.phase === "unknown" ||
    ctx.stopBlocked?.[conversation.id]
  ) {
    return false;
  }

  for (const q of conversation.interactions ?? []) {
    if (q.status === "pending" && !isExpired(q.expiresAt, now)) {
      return false;
    }
    if (
      q.response &&
      (q.status === "answered" || q.status === "cancelled")
    ) {
      if (
        q.response.delivery === "recorded" ||
        q.response.delivery === "dispatching" ||
        q.response.delivery === "not_sent"
      ) {
        return false;
      }
      if (q.response.delivery === "uncertain") {
        const roundId = q.response.followUpRoundId || q.roundId || "";
        if (!roundBeforeConfirmation(conversation.rounds, roundId, latest.id)) {
          return false;
        }
      }
    }
  }

  if (isDeliveryActive(ctx.deliveries?.[task.id]?.phase)) {
    return false;
  }

  for (const op of Object.values(ctx.merges ?? {})) {
    if (
      op.taskId === task.id &&
      (!mergeFinished(op.phase) || op.phase === "needs_check")
    ) {
      return false;
    }
  }

  for (const sub of Object.values(ctx.subagents ?? {})) {
    if (
      sub.taskId === task.id &&
      (sub.status === "running" || sub.status === "starting")
    ) {
      return false;
    }
  }

  return true;
}

function truncateText(text: string, max = 56): string {
  const clean = text.replace(/\s+/g, " ").trim();
  if (!clean) return "";
  const points = Array.from(clean);
  return points.length > max ? points.slice(0, max - 1).join("") + "…" : clean;
}

function failedReason(
  conversation: Conversation | undefined,
  execution: Execution | undefined,
): { reason: string; roundId?: string } {
  if (conversation) {
    const entries = groupChatMessages(conversation.messages, {
      runState: conversation.runState,
      taskStatus: "failed",
      rounds: conversation.rounds,
    });
    for (let i = entries.length - 1; i >= 0; i--) {
      const entry = entries[i]!;
      const view = failureView(conversation, execution, entry);
      if (view) {
        return {
          reason: truncateText(view.text || view.detail || "执行失败，请查看详情"),
          roundId: entry.round?.id,
        };
      }
    }
    const failedRound = [...(conversation.rounds ?? [])]
      .reverse()
      .find((r) => r.phase === "failed" || !!r.failure);
    if (failedRound) {
      const text =
        failedRound.failure?.detail ||
        conversation.error ||
        execution?.error ||
        "执行失败，请查看详情";
      return { reason: truncateText(text), roundId: failedRound.id };
    }
  }
  const fallback = conversation?.error || execution?.error || "执行失败，请查看详情";
  return { reason: truncateText(fallback) };
}

const ATTENTION_PRIORITY: Record<AttentionKind, number> = {
  waiting: 0,
  review: 1,
  failed: 2,
};

/**
 * Computes actionable "需要我处理" items for a single project.
 * Traverses ALL tasks of the project across all topics, INCLUDING archived
 * tasks that later gained a new waiting/review/failed condition.
 */
export function collectAttentionItems(
  projectId: string,
  tasks: Task[],
  topics: Topic[],
  ctx: BoardStateContext,
  now = Date.now(),
): AttentionItem[] {
  if (!projectId) return [];
  const topicNames = new Map(topics.map((t) => [t.id, t.name]));
  const items: AttentionItem[] = [];

  for (const task of tasks) {
    if (task.projectId !== projectId) continue;
    const conversation = ctx.conversations[task.conversationId];
    const execution = task.executionId
      ? ctx.executions?.[task.executionId]
      : undefined;
    const state = taskState(task, conversation, execution, undefined, now);
    const activePending = getPendingInteractions(conversation?.interactions, now);
    const topicName = topicNames.get(task.topicId) ?? "其他";

    if (state.status === "waiting_user" || activePending.length > 0) {
      const first = activePending[0];
      if (first) {
        const view = interactionPresentation(first);
        const title =
          first.title && first.title !== "请补充信息"
            ? truncateText(first.title, 44)
            : "";
        const countSuffix =
          activePending.length > 1 ? `（共 ${activePending.length} 项）` : "";
        items.push({
          task,
          kind: "waiting",
          badge: "等待回复",
          reason: title
            ? `${view.label} · ${title}${countSuffix}`
            : `${view.label}${countSuffix}`,
          topicName,
          archived: !!task.archived,
          interactionId: first.id,
          roundId: first.roundId,
        });
      } else {
        items.push({
          task,
          kind: "waiting",
          badge: "等待回复",
          reason: state.label || "等待你的回复",
          topicName,
          archived: !!task.archived,
        });
      }
      continue;
    }

    if (state.status === "needs_confirmation" && state.confirmRoundId) {
      const summary = state.summary ? truncateText(state.summary, 48) : "";
      items.push({
        task,
        kind: "review",
        badge: "待验收",
        reason: summary || "最新开发成果待确认验收",
        topicName,
        archived: !!task.archived,
        roundId: state.confirmRoundId,
      });
      continue;
    }

    if (state.status === "failed") {
      const info = failedReason(conversation, execution);
      items.push({
        task,
        kind: "failed",
        badge: "执行失败",
        reason: info.reason,
        topicName,
        archived: !!task.archived,
        roundId: info.roundId,
      });
    }
  }

  return items.sort(
    (a, b) => ATTENTION_PRIORITY[a.kind] - ATTENTION_PRIORITY[b.kind],
  );
}

/**
 * Filters a project's tasks by board scope (active vs archived),
 * case-insensitive title substring, and current derived status.
 */
export function filterBoardTasks(
  tasks: Task[],
  ctx: BoardStateContext,
  options: {
    scope: BoardScope;
    query: string;
    status: BoardStatusFilter;
    now?: number;
  },
): Task[] {
  const now = options.now ?? Date.now();
  const normalizedQuery = options.query.trim().toLowerCase();
  const wantArchived = options.scope === "archived";

  return tasks.filter((task) => {
    if (Boolean(task.archived) !== wantArchived) return false;
    if (
      normalizedQuery &&
      !task.title.toLowerCase().includes(normalizedQuery)
    ) {
      return false;
    }
    if (options.status !== "all") {
      const conversation = ctx.conversations[task.conversationId];
      const execution = task.executionId
        ? ctx.executions?.[task.executionId]
        : undefined;
      const state = taskState(task, conversation, execution, undefined, now);
      if (options.status === "waiting_user") {
        const hasPending =
          getPendingInteractions(conversation?.interactions, now).length > 0;
        if (state.status !== "waiting_user" && !hasPending) return false;
      } else if (state.status !== options.status) {
        return false;
      }
    }
    return true;
  });
}

/**
 * True ONLY when a write command itself received an authoritative business
 * rejection from the server (e.g. 400 invalid, 403 forbidden, 404 not_found,
 * 409 conflict, 422 unprocessable).
 * Excludes local client/transport errors (status 0, code "busy"/"offline"/"unknown_result"),
 * transient statuses (408, 429, 5xx), auth expiry (401, handled by clearIdentity),
 * and special resumable server codes ("project_creation_incomplete").
 * Never call this on read-only receipt lookup failures.
 */
export function isDefinitiveWriteRejection(error: unknown): boolean {
  if (!(error instanceof APIError)) return false;
  if (error.status < 400 || error.status >= 500) return false;
  if (error.status === 401 || error.status === 408 || error.status === 429) {
    return false;
  }
  if (
    error.code === "busy" ||
    error.code === "offline" ||
    error.code === "unknown_result" ||
    error.code === "project_creation_incomplete"
  ) {
    return false;
  }
  return true;
}
