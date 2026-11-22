import type { Conversation } from "./types.ts";

export interface StopOperation {
  projectId: string;
  taskId: string;
  conversationId: string;
  roundId: string;
  operationId: string;
  phase: "sending" | "accepted" | "unknown" | "rejected";
  error?: string;
  checking?: boolean;
}
export interface TurnStopView {
  text: string;
  detail?: string;
  blocks?: boolean;
  query?: boolean;
  checking?: boolean;
}

export function activeRound(c?: Conversation) {
  const latest = c?.rounds?.at(-1);
  return (c?.runState === "starting" || c?.runState === "running") && latest?.phase === "running" ? latest.id : undefined;
}

export function turnStopView(c?: Conversation, op?: StopOperation): TurnStopView | undefined {
  if (!c?.taskId) return;
  const latest = c.rounds?.at(-1);
  const stop = c.stop;
  const local = op?.roundId === latest?.id && op?.taskId === c.taskId && op?.projectId === c.projectId ? op : undefined;
  const canQuery = local?.phase === "unknown" ? { query: true, checking: local.checking } : {};
  if (stop?.phase === "stopping") return { text: "正在停止当前轮…", detail: canQuery.query ? local?.error : undefined, blocks: true, ...canQuery };
  if (stop?.phase === "unknown") return {
    text: "尚不能确认停止",
    detail: [stop.error, canQuery.query ? local?.error : undefined].filter(Boolean).join("；"),
    blocks: true, ...canQuery,
  };
  if (stop?.phase === "stopped" && stop.roundId === latest?.id && c.runState === "interrupted")
    return { text: "已中断 · 发送新消息可接回原会话" };
  if (local?.phase === "rejected") return { text: "未能停止当前轮", detail: local.error };
  if (local && activeRound(c) === local.roundId) {
    return local.phase === "unknown"
      ? { text: "尚不能确认停止", detail: local.error, blocks: true, ...canQuery }
      : { text: "正在停止当前轮…", blocks: true };
  }
}

const storageKey = "kaiwu-stop-operations";
export function loadStopOperations(): Map<string, StopOperation> {
  const operations = new Map<string, StopOperation>();
  try {
    for (const data of JSON.parse(sessionStorage.getItem(storageKey) ?? "[]")) {
      const { projectId, taskId, conversationId, roundId, operationId } = data;
      if ([projectId, taskId, conversationId, roundId].every(v => typeof v === "string" && v) &&
          typeof operationId === "string" && /^[a-f0-9]{32}$/.test(operationId))
        operations.set(conversationId, { projectId, taskId, conversationId, roundId, operationId, phase: "unknown" });
    }
  } catch { /* Storage is best-effort; authoritative snapshot is always read. */ }
  return operations;
}
export function saveStopOperations(operations: Map<string, StopOperation>) {
  // Save only lookup identifiers, never the draft or stop payload for replay.
  const lookups = [...operations.values()].filter(op => op.phase !== "rejected").map(
    ({ projectId, taskId, conversationId, roundId, operationId }) => ({ projectId, taskId, conversationId, roundId, operationId }),
  );
  try {
    if (lookups.length) sessionStorage.setItem(storageKey, JSON.stringify(lookups));
    else sessionStorage.removeItem(storageKey);
  } catch { /* Some browsers deny session storage. */ }
}
