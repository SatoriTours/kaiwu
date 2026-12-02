import test from "node:test";
import assert from "node:assert/strict";
import type {
  Conversation,
  Execution,
  InteractionRequest,
  Task,
  Topic,
} from "../src/types.ts";
import { APIError } from "../src/api.ts";
import {
  canArchiveTask,
  collectAttentionItems,
  filterBoardTasks,
  isDefinitiveWriteRejection,
  type BoardStateContext,
} from "../src/board-workflow.ts";

const profile = { provider: "fixture", model: "isolated-test", thinking: "" };

function makeCompletedTask(overrides: {
  task?: Partial<Task>;
  conversation?: Partial<Conversation>;
  execution?: Partial<Execution>;
  ctx?: Partial<BoardStateContext>;
} = {}): { task: Task; ctx: BoardStateContext } {
  const task: Task = {
    id: "t1",
    projectId: "p1",
    topicId: "top1",
    title: "登录状态持久化",
    request: "实现 30 天记住登录",
    status: "completed",
    conversationId: "c1",
    executionId: "x1",
    archived: false,
    profile,
    ...overrides.task,
  };
  const conversation: Conversation = {
    id: task.conversationId,
    projectId: task.projectId,
    taskId: task.id,
    sessionId: "kaiwu_" + task.conversationId,
    runState: "idle",
    profile,
    messages: [{ id: "r1", role: "user", text: "开始开发", delivery: "complete" }],
    rounds: [{ id: "r1", phase: "confirmed", startedAt: "2026-12-03T01:00:00Z", finishedAt: "2026-12-03T01:02:00Z", tools: [] }],
    interactions: [],
    ...overrides.conversation,
  };
  const execution: Execution = {
    id: task.executionId || "x1",
    taskId: task.id,
    conversationId: conversation.id,
    phase: "confirmed",
    finishedAt: "2026-12-03T01:02:00Z",
    tools: [],
    ...overrides.execution,
  };
  const ctx: BoardStateContext = {
    conversations: { [conversation.id]: conversation },
    executions: task.executionId ? { [execution.id]: execution } : {},
    deliveries: {},
    merges: {},
    subagents: {},
    stopBlocked: {},
    ...overrides.ctx,
  };
  return { task, ctx };
}

test("canArchiveTask allows confirmed completed task including after ordinary Q&A or idle CLI disconnect", () => {
  const { task, ctx } = makeCompletedTask({
    conversation: {
      runState: "interrupted",
      rounds: [
        { id: "r1", phase: "confirmed", startedAt: "2026-12-03T01:00:00Z", finishedAt: "2026-12-03T01:02:00Z", tools: [] },
        { id: "r2", phase: "answered", startedAt: "2026-12-03T01:05:00Z", finishedAt: "2026-12-03T01:06:00Z", tools: [] },
      ],
    },
  });
  assert.equal(canArchiveTask(task, ctx), true);
});

test("canArchiveTask rejects archived, unconfirmed, running, stopping, pending/undelivered interaction, active delivery, merge, and running subagent", () => {
  // Already archived
  let f = makeCompletedTask({ task: { archived: true } });
  assert.equal(canArchiveTask(f.task, f.ctx), false);

  // Not completed / not confirmed
  f = makeCompletedTask({ task: { status: "needs_confirmation" } });
  assert.equal(canArchiveTask(f.task, f.ctx), false);
  f = makeCompletedTask({ execution: { phase: "awaiting_review" } });
  assert.equal(canArchiveTask(f.task, f.ctx), false);
  f = makeCompletedTask({
    conversation: { rounds: [{ id: "r1", phase: "finished", startedAt: "2026-12-03T01:00:00Z", tools: [] }] },
  });
  assert.equal(canArchiveTask(f.task, f.ctx), false);

  // Running session
  f = makeCompletedTask({ conversation: { runState: "running" } });
  assert.equal(canArchiveTask(f.task, f.ctx), false);

  // Stopping / unknown stop
  f = makeCompletedTask({ conversation: { stop: { roundId: "r1", phase: "stopping" } } });
  assert.equal(canArchiveTask(f.task, f.ctx), false);
  f = makeCompletedTask({ ctx: { stopBlocked: { c1: true } } });
  assert.equal(canArchiveTask(f.task, f.ctx), false);

  // Unexpired pending interaction
  const now = Date.parse("2026-12-03T02:00:00Z");
  const pendingIx: InteractionRequest = {
    schemaVersion: 1,
    id: "ix1",
    version: 1,
    projectId: "p1",
    conversationId: "c1",
    taskId: "t1",
    roundId: "r2",
    source: "assistant_question",
    title: "确认端口",
    fields: [{ id: "f1", type: "confirm", label: "继续", required: true }],
    blocking: true,
    allowCancel: true,
    status: "pending",
    createdAt: "2026-12-03T01:55:00Z",
    expiresAt: "2026-12-03T02:05:00Z",
  };
  f = makeCompletedTask({ conversation: { interactions: [pendingIx] } });
  assert.equal(canArchiveTask(f.task, f.ctx, now), false);

  // Expired pending interaction does NOT block archive
  const expiredIx: InteractionRequest = { ...pendingIx, expiresAt: "2026-12-03T01:59:00Z" };
  f = makeCompletedTask({ conversation: { interactions: [expiredIx] } });
  assert.equal(canArchiveTask(f.task, f.ctx, now), true);

  // Undelivered response blocks
  f = makeCompletedTask({
    conversation: {
      interactions: [{
        ...pendingIx,
        status: "answered",
        response: { operationId: "op1", mode: "form", delivery: "not_sent" },
      }],
    },
  });
  assert.equal(canArchiveTask(f.task, f.ctx, now), false);

  // Uncertain response AFTER confirmation blocks; BEFORE confirmation allowed
  const rounds = [
    { id: "r0", phase: "answered", startedAt: "2026-12-03T00:50:00Z", tools: [] },
    { id: "r1", phase: "confirmed", startedAt: "2026-12-03T01:00:00Z", tools: [] },
    { id: "r2", phase: "answered", startedAt: "2026-12-03T01:10:00Z", tools: [] },
  ];
  f = makeCompletedTask({
    conversation: {
      rounds,
      interactions: [{
        ...pendingIx,
        roundId: "r2",
        status: "answered",
        response: { operationId: "op2", mode: "form", delivery: "uncertain", followUpRoundId: "r2" },
      }],
    },
  });
  assert.equal(canArchiveTask(f.task, f.ctx, now), false);

  f = makeCompletedTask({
    conversation: {
      rounds,
      interactions: [{
        ...pendingIx,
        roundId: "r0",
        status: "answered",
        response: { operationId: "op0", mode: "form", delivery: "uncertain", followUpRoundId: "r0" },
      }],
    },
  });
  assert.equal(canArchiveTask(f.task, f.ctx, now), true);

  // Active delivery (including paused) blocks
  f = makeCompletedTask({
    ctx: {
      deliveries: { t1: { id: "d1", projectId: "p1", taskId: "t1", phase: "paused", version: 1, cycle: 1, requireAcceptance: false, repairsUsed: 0, repairsLimit: 1, holdsTurn: false, steps: [], ci: [] } },
    },
  });
  assert.equal(canArchiveTask(f.task, f.ctx), false);

  // Active or needs_check merge blocks; succeeded merge allows
  f = makeCompletedTask({
    ctx: {
      merges: {
        m1: {
          id: "m1", projectId: "p1", taskId: "t1", phase: "needs_check",
          startedAt: "2026-12-03T01:05:00Z", taskAfterSHA: "a", mainAfterSHA: "b",
          preview: {} as any,
        },
      },
    },
  });
  assert.equal(canArchiveTask(f.task, f.ctx), false);
  f = makeCompletedTask({
    ctx: {
      merges: {
        m1: {
          id: "m1", projectId: "p1", taskId: "t1", phase: "succeeded",
          startedAt: "2026-12-03T01:05:00Z", taskAfterSHA: "a", mainAfterSHA: "b",
          preview: {} as any,
        },
      },
    },
  });
  assert.equal(canArchiveTask(f.task, f.ctx), true);

  // Running subagent blocks
  f = makeCompletedTask({
    ctx: {
      subagents: {
        s1: {
          id: "s1", projectId: "p1", conversationId: "c1", taskId: "t1", roundId: "r1",
          parentSessionId: "s", title: "测试", taskSummary: "跑测", status: "running",
          profile, startedAt: "2026-12-03T01:05:00Z", updatedAt: "2026-12-03T01:05:00Z",
          version: 1, truncated: false,
        },
      },
    },
  });
  assert.equal(canArchiveTask(f.task, f.ctx), false);
});

test("collectAttentionItems isolates by project, orders waiting > review > failed, and includes archived tasks with new pending attention", () => {
  const now = Date.parse("2026-12-03T02:00:00Z");
  const topics: Topic[] = [
    { id: "top1", projectId: "p1", name: "前端", protected: false },
    { id: "top2", projectId: "p1", name: "后端", protected: false },
    { id: "top_other", projectId: "p2", name: "其他项目专题", protected: true },
  ];

  const tFail: Task = {
    id: "t-fail", projectId: "p1", topicId: "top1", title: "失败任务", request: "r",
    status: "failed", conversationId: "c-fail", executionId: "x-fail", archived: false, profile,
  };
  const tReview: Task = {
    id: "t-review", projectId: "p1", topicId: "top2", title: "待验收任务", request: "r",
    status: "needs_confirmation", conversationId: "c-review", executionId: "x-review", archived: false, profile,
  };
  const tWaitArchived: Task = {
    id: "t-wait-arch", projectId: "p1", topicId: "top2", title: "归档后新增提问", request: "r",
    status: "waiting_user", conversationId: "c-wait-arch", executionId: "x-wait-arch", archived: true, profile,
  };
  const tDoneArchived: Task = {
    id: "t-done-arch", projectId: "p1", topicId: "top1", title: "已完成归档", request: "r",
    status: "completed", conversationId: "c-done-arch", executionId: "x-done-arch", archived: true, profile,
  };
  const tOtherProject: Task = {
    id: "t-p2", projectId: "p2", topicId: "top_other", title: "另一项目失败", request: "r",
    status: "failed", conversationId: "c-p2", executionId: "x-p2", archived: false, profile,
  };

  const ctx: BoardStateContext = {
    conversations: {
      "c-fail": {
        id: "c-fail", projectId: "p1", taskId: "t-fail", sessionId: "s1", runState: "failed",
        error: "模型调用失败；已有内容保留：429 速率限制", profile,
        messages: [{ id: "rf1", role: "user", text: "开发", delivery: "complete" }],
        rounds: [{ id: "rf1", phase: "failed", startedAt: "2026-12-03T01:00:00Z", failure: { kind: "execution", detail: "429 rate limit" }, tools: [] }],
      },
      "c-review": {
        id: "c-review", projectId: "p1", taskId: "t-review", sessionId: "s2", runState: "idle", profile,
        messages: [
          { id: "rr1", role: "user", text: "开发", delivery: "complete" },
          { id: "ma1", role: "assistant", text: "已完成界面改版", delivery: "complete" },
        ],
        rounds: [{ id: "rr1", phase: "finished", startedAt: "2026-12-03T01:00:00Z", finishedAt: "2026-12-03T01:02:00Z", tools: [] }],
      },
      "c-wait-arch": {
        id: "c-wait-arch", projectId: "p1", taskId: "t-wait-arch", sessionId: "s3", runState: "idle", profile,
        messages: [],
        rounds: [{ id: "rw1", phase: "awaiting_user", startedAt: "2026-12-03T01:50:00Z", tools: [] }],
        interactions: [{
          schemaVersion: 1, id: "ix-arch", version: 1, projectId: "p1", conversationId: "c-wait-arch",
          taskId: "t-wait-arch", roundId: "rw1", source: "assistant_question", title: "确认数据库迁移",
          fields: [{ id: "ok", type: "confirm", label: "允许迁移", required: true }],
          blocking: true, allowCancel: true, status: "pending", createdAt: "2026-12-03T01:55:00Z",
        }],
      },
      "c-done-arch": {
        id: "c-done-arch", projectId: "p1", taskId: "t-done-arch", sessionId: "s4", runState: "failed", profile,
        messages: [],
        rounds: [{ id: "rd1", phase: "confirmed", startedAt: "2026-12-03T01:00:00Z", tools: [] }],
      },
      "c-p2": {
        id: "c-p2", projectId: "p2", taskId: "t-p2", sessionId: "s5", runState: "failed",
        error: "other project error", profile, messages: [], rounds: [],
      },
    },
    executions: {
      "x-fail": { id: "x-fail", taskId: "t-fail", conversationId: "c-fail", phase: "failed", tools: [] },
      "x-review": { id: "x-review", taskId: "t-review", conversationId: "c-review", phase: "awaiting_review", finishedAt: "2026-12-03T01:02:00Z", tools: [] },
      "x-wait-arch": { id: "x-wait-arch", taskId: "t-wait-arch", conversationId: "c-wait-arch", phase: "awaiting_user", tools: [] },
      "x-done-arch": { id: "x-done-arch", taskId: "t-done-arch", conversationId: "c-done-arch", phase: "confirmed", tools: [] },
      "x-p2": { id: "x-p2", taskId: "t-p2", conversationId: "c-p2", phase: "failed", tools: [] },
    },
  };

  const items = collectAttentionItems(
    "p1",
    [tFail, tReview, tWaitArchived, tDoneArchived, tOtherProject],
    topics,
    ctx,
    now,
  );
  assert.deepEqual(
    items.map((i) => ({ id: i.task.id, kind: i.kind, archived: i.archived, topicName: i.topicName })),
    [
      { id: "t-wait-arch", kind: "waiting", archived: true, topicName: "后端" },
      { id: "t-review", kind: "review", archived: false, topicName: "后端" },
      { id: "t-fail", kind: "failed", archived: false, topicName: "前端" },
    ],
  );
  assert.equal(items[0]!.interactionId, "ix-arch");
  assert.match(items[0]!.reason, /确认数据库迁移/);
  assert.equal(items[1]!.roundId, "rr1");
  assert.equal(items[2]!.roundId, "rf1");

  const p2Items = collectAttentionItems(
    "p2",
    [tFail, tReview, tWaitArchived, tDoneArchived, tOtherProject],
    topics,
    ctx,
    now,
  );
  assert.deepEqual(p2Items.map((i) => i.task.id), ["t-p2"]);
});

test("filterBoardTasks excludes archived in active scope, searches title case-insensitively, and filters by derived status", () => {
  const { task: doneActive, ctx: ctx1 } = makeCompletedTask({
    task: { id: "t1", title: "OAuth 登录优化", archived: false },
  });
  const { task: doneArchived, ctx: ctx2 } = makeCompletedTask({
    task: { id: "t2", title: "oauth 历史归档", conversationId: "c2", executionId: "x2", archived: true },
  });
  const idleTask: Task = {
    id: "t3", projectId: "p1", topicId: "top2", title: "搜索框样式", request: "r",
    status: "idle", conversationId: "c3", archived: false, profile,
  };
  const ctx: BoardStateContext = {
    conversations: {
      ...ctx1.conversations,
      ...ctx2.conversations,
      c3: { id: "c3", projectId: "p1", taskId: "t3", sessionId: "s3", runState: "idle", profile, messages: [] },
    },
    executions: { ...ctx1.executions, ...ctx2.executions },
  };
  const all = [doneActive, doneArchived, idleTask];

  assert.deepEqual(
    filterBoardTasks(all, ctx, { scope: "active", query: "", status: "all" }).map((t) => t.id),
    ["t1", "t3"],
  );
  assert.deepEqual(
    filterBoardTasks(all, ctx, { scope: "active", query: "  oauth ", status: "all" }).map((t) => t.id),
    ["t1"],
  );
  assert.deepEqual(
    filterBoardTasks(all, ctx, { scope: "archived", query: "OAUTH", status: "completed" }).map((t) => t.id),
    ["t2"],
  );
  assert.deepEqual(
    filterBoardTasks(all, ctx, { scope: "active", query: "", status: "idle" }).map((t) => t.id),
    ["t3"],
  );
});

test("isDefinitiveWriteRejection accepts authoritative 4xx write rejections and rejects client busy, transient, auth, and resumable errors", () => {
  assert.equal(isDefinitiveWriteRejection(new APIError(400, "invalid", "参数无效")), true);
  assert.equal(isDefinitiveWriteRejection(new APIError(403, "forbidden", "无权操作")), true);
  assert.equal(isDefinitiveWriteRejection(new APIError(404, "not_found", "目标不存在或不属于当前项目")), true);
  assert.equal(isDefinitiveWriteRejection(new APIError(409, "conflict", "内容已变化，请刷新后重试")), true);
  assert.equal(isDefinitiveWriteRejection(new APIError(422, "unprocessable", "状态不匹配")), true);

  assert.equal(isDefinitiveWriteRejection(new APIError(409, "busy", "实时请求繁忙，请稍后重试")), false);
  assert.equal(isDefinitiveWriteRejection(new APIError(409, "project_creation_incomplete", "项目创建未完成")), false);
  assert.equal(isDefinitiveWriteRejection(new APIError(401, "unauthorized", "登录已失效")), false);
  assert.equal(isDefinitiveWriteRejection(new APIError(408, "timeout", "请求超时")), false);
  assert.equal(isDefinitiveWriteRejection(new APIError(429, "rate_limited", "请求过于频繁")), false);
  assert.equal(isDefinitiveWriteRejection(new APIError(500, "internal", "服务错误")), false);
  assert.equal(isDefinitiveWriteRejection(new APIError(502, "bad_gateway", "网关错误")), false);
  assert.equal(isDefinitiveWriteRejection(new APIError(0, "offline", "连接中断")), false);
  assert.equal(isDefinitiveWriteRejection(new APIError(0, "unknown_result", "结果未知")), false);
  assert.equal(isDefinitiveWriteRejection(new Error("plain error")), false);
});
