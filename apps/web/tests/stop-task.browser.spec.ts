import { expect, test, type Page, type WebSocketRoute } from "@playwright/test";
import { join } from "node:path";

const profile = { provider: "fixture", model: "isolated-test", thinking: "" };
const stamp = "2026-11-22T08:00:00Z";
function round(id: string, phase = "running") {
  return { id, phase, startedAt: stamp, tools: [], failure: undefined as {kind: string; detail: string} | undefined };
}
function conversation(id: string, taskId?: string) {
  return {
    id, taskId, projectId: "p", sessionId: "pi-" + id, profile,
    runState: "running", stopAvailable: false,
    stop: undefined as { phase: string; roundId: string; error?: string } | undefined,
    rounds: [round("old-" + id, "confirmed"), round("turn-" + id)],
    messages: [
      { id: "old-" + id, role: "user", text: "上一轮要求", delivery: "complete" },
      { id: "reply-" + id, role: "assistant", text: "上一轮已有结果", delivery: "complete" },
      { id: "turn-" + id, role: "user", text: "本轮正在执行的要求", delivery: "accepted" },
      { id: "active-" + id, role: "assistant", text: "", delivery: "pending" },
    ],
  };
}

type Request = { id: string; method: string; body: Record<string, string> };

// Real browser and workbench, simulated snapshot and socket replies. No stop
// or execution lifecycle is inferred from responses in this fixture.
async function simulate(page: Page, path = "/projects/p/tasks/a") {
  const a = conversation("ca", "a"), b = conversation("cb", "b"), project = conversation("cp");
  const snapshot = {
    type: "snapshot", streamId: "synthetic-stop-run", revision: 1,
    capabilities: { agent: true, stopTask: true },
    state: {
      revision: 1, structureRevision: 1, profile,
      projects: { p: { id: "p", name: "停止当前轮测试项目", path: "/tmp/synthetic-project", conversationId: "cp" } },
      topics: [{ id: "other", projectId: "p", name: "其他", protected: true }],
      tasks: Object.fromEntries([["a", "ca", "正在开发任务 A"], ["b", "cb", "独立任务 B"]].map(([id, conversationId, title]) =>
        [id, { id, conversationId, projectId: "p", topicId: "other", title, request: "测试需求", executionId: "exec-" + id, status: "running", profile }])),
      conversations: { ca: a, cb: b, cp: project },
      executions: {
        "exec-a": { id: "exec-a", workspace: "/tmp/synthetic-a", phase: "running", tools: [] },
        "exec-b": { id: "exec-b", workspace: "/tmp/synthetic-b", phase: "running", tools: [] },
      },
    },
  };
  a.stopAvailable = project.stopAvailable = true;
  let socket: WebSocketRoute | undefined;
  const requests: Request[] = [];
  const commands = () => requests.filter(r => r.method === "commands");
  const captures = () => commands().filter(r => r.body.type === "stop_task");
  const reads = () => requests.filter(r => r.method.startsWith("operations/"));
  function publish() {
    snapshot.revision = ++snapshot.state.revision;
    socket?.send(JSON.stringify(snapshot));
  }
  function reply(req: Request, status: number, data: object) {
    socket?.send(JSON.stringify({ type: "reply", id: req.id, status, data }));
  }
  function receipt(req: Request) {
    reply(req, 202, { type: "stop_task", revision: snapshot.revision, conversationId: "ca", roundId: "turn-ca" });
  }
  function stopped() {
    a.stop = { phase: "stopped", roundId: "turn-ca" };
    a.stopAvailable = false;
    a.runState = "interrupted";
    a.rounds[1]!.phase = "interrupted";
    a.rounds[1]!.failure = { kind: "interrupted", detail: "已停止当前轮；发送新消息可接回原会话，不会重发旧消息" };
    a.messages[2]!.delivery = "not_sent";
    a.messages[3]!.delivery = "uncertain";
    snapshot.state.tasks.a!.status = "interrupted";
    snapshot.state.executions["exec-a"].phase = "interrupted";
    publish();
  }
  await page.emulateMedia({ colorScheme: "light", reducedMotion: "reduce" });
  await page.route("**/api/snapshot", route => route.fulfill({ json: snapshot }));
  await page.route("**/api/session", route => route.fulfill({ json: { authenticated: true } }));
  await page.routeWebSocket("**/api/socket", client => {
    socket = client;
    client.onMessage(raw => {
      const req: Request = JSON.parse(String(raw));
      requests.push(req);
      if (req.method === "sync") publish();
      if (req.method !== "commands" && !req.method.startsWith("operations/")) reply(req, 200, {});
    });
  });
  await page.goto(path);
  await expect.poll(() => requests.some(r => r.method === "sync")).toBe(true);
  return { a, b, project, snapshot, publish, reply, receipt, stopped, captures, commands, reads, disconnect: () => socket!.close({ code: 1011 }) };
}

const stop = (page: Page) => page.getByRole("button", { name: "停止当前轮", exact: true });
const draft = (page: Page) => page.getByRole("textbox", { name: "当前会话草稿" });
const send = (page: Page) => page.locator("#send");
const checkReceipt = (page: Page) => page.getByRole("button", { name: "查询停止回执" });

test("任务停止入口只显示在双能力已确权的最后活动轮", async ({ page }) => {
  const f = await simulate(page);
  await expect(stop(page)).toBeVisible();
  await expect(stop(page)).toHaveAttribute("title", "停止当前轮");
  f.a.runState = "starting"; f.a.stopAvailable = false; f.publish();
  await expect(stop(page)).toHaveCount(0);
  f.a.stopAvailable = true; f.publish();
  await expect(stop(page)).toBeVisible();
  f.snapshot.capabilities.stopTask = false; f.publish();
  await expect(stop(page)).toHaveCount(0);
  f.snapshot.capabilities.stopTask = true; f.a.rounds.push(round("latest", "finished")); f.publish();
  await expect(stop(page)).toHaveCount(0);
  await page.getByRole("button", { name: /返回项目对话/ }).click();
  await expect(page.locator("#chat-title")).toContainText("项目对话");
  await expect(stop(page)).toHaveCount(0);
  expect(f.commands()).toHaveLength(0);
});

test("键盘与重复点击：202 不是已中断，草稿和旧结果保留，新消息是新意图", async ({ page }) => {
  const f = await simulate(page);
  await draft(page).fill("**下一轮草稿**");
  await page.getByRole("button", { name: "预览 Markdown" }).press("Enter");
  await expect(page.getByLabel("当前草稿预览")).toContainText("下一轮草稿");
  await stop(page).focus();
  await expect(stop(page)).toBeFocused();
  if (process.env.KAIWU_STOP_SHOTS) await page.screenshot({ path: join(process.env.KAIWU_STOP_SHOTS, "stop-ui-desktop-focus.png") });
  await stop(page).press("Enter");
  await expect(page.getByRole("status", { name: "停止当前轮状态" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect.poll(() => f.captures().length).toBe(1);
  const request = f.captures()[0]!;
  expect(request.body).toMatchObject({ projectId: "p", taskId: "a", conversationId: "ca", roundId: "turn-ca", operationId: expect.stringMatching(/^[a-f0-9]{32}$/) });
  f.receipt(request);
  await expect(page.getByRole("status", { name: "停止当前轮状态" }).filter({ hasText: "正在停止" })).toBeVisible();
  await expect(page.getByText(/^已中断/)).toHaveCount(0);
  await expect(send(page)).toBeDisabled();
  await expect(page.getByText(/^正在回复…$/)).toHaveCount(0);
  const history = page.getByRole("button", {name: "查看结果", exact: true});
  await history.click();
  await expect(page.locator(".historical-result")).toContainText("上一轮已有结果");
  await history.click();
  if (process.env.KAIWU_STOP_SHOTS) await page.screenshot({ path: join(process.env.KAIWU_STOP_SHOTS, "stop-ui-desktop-stopping.png") });
  f.a.stop = { phase: "stopping", roundId: "turn-ca" }; f.publish();
  await expect(send(page)).toBeDisabled();
  f.stopped();
  await expect(page.getByRole("status", { name: "停止当前轮状态" }).filter({ hasText: "已中断" })).toBeVisible();
  await expect(page.getByRole("button", { name: "标记任务完成" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "重试发送" })).toHaveCount(0);
  await history.click();
  await expect(page.locator(".historical-result")).toContainText("上一轮已有结果");
  await history.click();
  await expect(page.getByLabel("当前草稿预览")).toContainText("下一轮草稿");
  await page.getByRole("button", { name: "返回编辑" }).click();
  await expect(draft(page)).toHaveValue("**下一轮草稿**");
  await draft(page).press("Enter");
  await expect.poll(() => f.commands().length).toBe(2);
  const next = f.commands()[1]!;
  expect(next.body).toMatchObject({ type: "send_message", conversationId: "ca", taskId: "a", text: "**下一轮草稿**" });
  expect(next.body.operationId).not.toBe(request.body.operationId);
  f.reply(next, 202, { type: "send_message", revision: 4, conversationId: "ca" });
  await expect(draft(page)).toHaveValue("");
});

test("手机触控入口紧凑；服务端未知停止显示原因并阻止新写入", async ({ browser }) => {
  const page = await browser.newPage({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  try {
    const f = await simulate(page, "http://127.0.0.1:17445/projects/p/tasks/a");
    await expect(stop(page)).toBeVisible();
    expect((await stop(page).boundingBox())!.height).toBeGreaterThanOrEqual(44);
    await draft(page).fill("开始开发");
    if (process.env.KAIWU_STOP_SHOTS) await page.screenshot({ path: join(process.env.KAIWU_STOP_SHOTS, "stop-ui-mobile-entry.png") });
    await stop(page).tap();
    await expect.poll(() => f.captures().length).toBe(1);
    f.receipt(f.captures()[0]!);
    f.a.stop = { phase: "unknown", roundId: "turn-ca", error: "等待原进程组退出证明超时" };
    f.a.stopAvailable = false; f.publish();
    const notice = page.getByRole("status", { name: "停止当前轮状态" }).filter({ hasText: "尚不能确认停止" });
    await expect(notice).toContainText("等待原进程组退出证明超时");
    await expect(send(page)).toBeDisabled();
    await draft(page).press("Enter");
    await expect(draft(page)).toHaveValue("开始开发");
    await expect(page.getByRole("button", { name: "继续开发", exact: true })).toHaveCount(0);
    expect(f.commands()).toHaveLength(1);
    if (process.env.KAIWU_STOP_SHOTS) await page.screenshot({ path: join(process.env.KAIWU_STOP_SHOTS, "stop-ui-mobile-unknown.png") });
  } finally { await page.close(); }
});

test("切卡片后迟到 409 只归原轮；新轮不继承旧 pending 或错误", async ({ page }) => {
  const f = await simulate(page);
  await stop(page).click();
  await expect.poll(() => f.captures().length).toBe(1);
  await page.getByRole("button", { name: "收起聊天" }).click();
  await page.getByRole("button", { name: "选择任务 独立任务 B" }).click();
  await expect(page.locator("#chat-title")).toContainText("独立任务 B");
  f.reply(f.captures()[0]!, 409, { error: { code: "conflict", message: "该轮已结束或已切换，未停止其他轮次" } });
  await expect(page.getByText(/未停止其他轮次/)).toHaveCount(0);
  await expect(stop(page)).toHaveCount(0);
  await page.getByRole("button", { name: "收起聊天" }).click();
  await page.getByRole("button", { name: "选择任务 正在开发任务 A" }).click();
  await expect(page.getByText(/未停止其他轮次/)).toBeVisible();
  f.a.rounds.push(round("new-ca")); f.publish();
  await expect(page.getByText(/未停止其他轮次/)).toHaveCount(0);
  await expect(stop(page)).toBeVisible();
  await stop(page).click();
  await expect.poll(() => f.captures().length).toBe(2);
  expect(f.captures()[1]!.body.roundId).toBe("new-ca");
  expect(f.captures()[1]!.body.operationId).not.toBe(f.captures()[0]!.body.operationId);
});

test("断线、回执 404、刷新仅只读查询原 operationId，绝不重发", async ({ page }) => {
  const f = await simulate(page);
  await draft(page).fill("网络中断保留草稿");
  await stop(page).dblclick();
  await expect.poll(() => f.captures().length).toBe(1);
  const original = f.captures()[0]!;
  f.disconnect();
  await expect(page.getByText(/尚不能确认停止/)).toBeVisible();
  const method = "operations/" + original.body.operationId;
  await expect.poll(() => f.reads().at(-1)?.method, { timeout: 8000 }).toBe(method);
  f.reply(f.reads().at(-1)!, 404, { error: { code: "not_found", message: "目标不存在或不属于当前项目" } });
  await expect(page.getByText(/未找到停止回执/)).toBeVisible();
  await expect(draft(page)).toHaveValue("网络中断保留草稿");
  await expect(checkReceipt(page)).toBeEnabled();
  await checkReceipt(page).click();
  await expect.poll(() => f.reads().length).toBe(2);
  await page.reload();
  await expect.poll(() => f.reads().length).toBe(3);
  expect(f.reads().every(r => r.method === method)).toBe(true);
  f.receipt(f.reads().at(-1)!);
  await expect(page.getByText("正在停止当前轮…")).toBeVisible();
  expect(f.captures()).toHaveLength(1);
  f.stopped();
  await expect(page.getByRole("status", { name: "停止当前轮状态" }).filter({ hasText: "已中断" })).toBeVisible();
});

for (const failure of [
  { status: 404, code: "not_found", message: "目标不存在或不属于当前项目", shown: /目标不存在或不属于当前项目/ },
  { status: 409, code: "conflict", message: "当前轮尚无可信进程归属", shown: /尚无可信进程归属/ },
  { status: 503, code: "stop_task_unavailable", message: "当前服务不支持停止任务轮次", shown: /当前服务不支持停止任务轮次/ },
]) {
  test(`停止指令 ${failure.status} 显示实际拒绝原因，不冒充停止成功`, async ({ page }) => {
    const f = await simulate(page);
    await stop(page).click();
    await expect.poll(() => f.captures().length).toBe(1);
    f.reply(f.captures()[0]!, failure.status, { error: { code: failure.code, message: failure.message } });
    await expect(page.getByText(failure.shown)).toBeVisible();
    await expect(page.getByText(/未找到停止回执|^已中断/)).toHaveCount(0);
    expect(f.reads()).toHaveLength(0);
  });
}
