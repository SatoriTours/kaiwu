import { test, expect } from "@playwright/test";
import { readFileSync, writeFileSync } from "node:fs";

// The Go webapi fixture allocates an isolated loopback listener, Git/SQLite
// and an actual Linux gate. This test only drives the real browser page and
// reads the fixture's prompt trace; no API or socket routes are mocked.
test("原生托管停止后新消息接回原 pi 会话与 worktree", async ({ page, baseURL }) => {
  const { KAIWU_STOP_NATIVE_PROJECT: project, KAIWU_STOP_NATIVE_TASK: task,
    KAIWU_STOP_NATIVE_CAPTURE: capture, KAIWU_STOP_NATIVE_BARRIER: barrier } = process.env;
  if (!baseURL || new URL(baseURL).hostname !== "127.0.0.1" || new URL(baseURL).port === "7331" || !project || !task || !capture || !barrier)
    throw new Error("requires the isolated Go native gate fixture");
  const auth = await page.request.post("/api/login", {
    headers: { Origin: baseURL, "X-Kaiwu-Client": "web" },
    data: { token: "t".repeat(32) },
  });
  expect(auth.ok()).toBe(true);
  const snapshot = async () => {
    const res = await page.request.get("/api/snapshot");
    expect(res.ok()).toBe(true);
    return (await res.json());
  };
  expect((await snapshot()).capabilities.stopTask).toBe(true);
  function prompts(): { message: string; pid: number }[] {
    try { return readFileSync(capture!, "utf8").trim().split("\n").filter(Boolean).map(line => JSON.parse(line)); }
    catch (e) { if ((e as NodeJS.ErrnoException).code === "ENOENT") return []; throw e; }
  }
  async function readTask() {
    const { state } = await snapshot();
    const t = state.tasks[task!];
    const c = state.conversations[t.conversationId];
    return { task: t, c, round: c.rounds?.at(-1), execution: state.executions?.[t.executionId] };
  }
  const identity = (s: Awaited<ReturnType<typeof readTask>>) => ({
    task: s.task.id, conversation: s.c.id, sessionId: s.c.sessionId, sessionFile: s.c.sessionFile,
    execution: s.execution.id, worktree: s.execution.workspace,
  });

  await page.goto(`/projects/${project}/tasks/${task}`);
  await page.locator(".chat-actions").getByRole("button", { name: "开始开发", exact: true }).click();
  await expect.poll(() => prompts().length, { timeout: 12000, intervals: [25, 50, 100] }).toBe(1);
  const before = await readTask();
  expect(before.round.phase).toBe("running");
  expect(before.c.stopAvailable).toBe(true);
  expect(identity(before).sessionFile).toBeTruthy();
  expect(identity(before).worktree).toBeTruthy();

  const editor = page.getByRole("textbox", { name: "当前会话草稿" });
  await editor.fill("只执行这条新的浏览器续接要求");
  await page.getByRole("button", { name: "停止当前轮", exact: true }).click();
  await expect(page.getByRole("status", { name: "停止当前轮状态" })).toContainText("已中断");
  const stopped = await readTask();
  expect(stopped.c.stop).toMatchObject({ phase: "stopped", roundId: before.round.id });
  expect(stopped.c.runState).toBe("interrupted");
  expect(stopped.round.phase).toBe("interrupted");
  expect(stopped.task.status).toBe("interrupted");
  expect(identity(stopped)).toEqual(identity(before));
  expect(prompts()).toHaveLength(1);
  await expect(editor).toHaveValue("只执行这条新的浏览器续接要求");

  writeFileSync(barrier, "release", { mode: 0o600 });
  await editor.press("Enter");
  await expect.poll(async () => (await readTask()).task.status).toBe("needs_confirmation");
  const next = await readTask();
  expect(identity(next)).toEqual(identity(before));
  expect(next.round.id).not.toBe(before.round.id);
  expect(prompts()).toHaveLength(2);
  expect(prompts()[1]!.message).toBe("只执行这条新的浏览器续接要求");
  expect(prompts()[1]!.pid).not.toBe(prompts()[0]!.pid);
  expect(readFileSync(`${identity(next).worktree}/kaiwu-fixture-result.txt`, "utf8")).toBe(prompts()[1]!.message);
});
