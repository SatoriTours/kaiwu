import { test, expect, type BrowserContext, type Page } from '@playwright/test';
import { randomUUID } from 'node:crypto';
import { mkdirSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const TOKEN = 'kaiwu-browser-test-token-00000000';
const ORIGIN = 'http://127.0.0.1:17331';
const HEADERS = { Origin: ORIGIN, 'X-Kaiwu-Client': 'web' };
const ARTIFACTS = process.env.KAIWU_BOARD_UI_ARTIFACTS || '';

let authCookies: Awaited<ReturnType<BrowserContext['cookies']>> | undefined;

async function ensureAuth(page: Page) {
  if (authCookies) {
    await page.context().addCookies(authCookies);
    return;
  }
  await page.goto('/');
  const res = await page.request.post('/api/login', {
    headers: HEADERS,
    data: { token: TOKEN },
  });
  expect(res.ok(), await res.text()).toBe(true);
  authCookies = await page.context().cookies();
}

async function getSnapshot(page: Page) {
  const res = await page.request.get('/api/snapshot');
  expect(res.ok(), await res.text()).toBe(true);
  return (await res.json()).state;
}

async function runCommand(page: Page, body: Record<string, unknown>) {
  for (let i = 0; i < 5; i++) {
    const state = await getSnapshot(page);
    const res = await page.request.post('/api/commands', {
      headers: HEADERS,
      data: {
        ...body,
        operationId: randomUUID(),
        revision: state.revision,
        structureRevision: state.structureRevision ?? 0,
      },
    });
    if (res.status() === 409 && i < 4) continue;
    expect(res.ok(), await res.text()).toBe(true);
    return await res.json();
  }
  throw new Error('command retry exhausted');
}

function fixtureBasePath() {
  return readFileSync(
    resolve('../../.superpowers/sdd/2026-10-11-web-service/browser-project.txt'),
    'utf8',
  ).trim();
}

async function shot(page: Page, name: string) {
  if (!ARTIFACTS) return;
  mkdirSync(ARTIFACTS, { recursive: true });
  const vp = page.viewportSize();
  if (vp) await page.mouse.move(vp.width - 2, vp.height - 2);
  await page.screenshot({
    path: resolve(ARTIFACTS, name + '.png'),
    fullPage: true,
    animations: 'disabled',
  });
}

async function assertNoOverflow(page: Page) {
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
    'document must not overflow horizontally',
  ).toBe(true);
}

test('real server: archive eligibility, draft/history/topic preservation, cross-topic search & status filter, restore, and two-client live sync', async ({
  page,
  browser,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await ensureAuth(page);

  const projectId = (
    await runCommand(page, {
      type: 'add_project',
      name: '日常看板归档验收',
      path: fixtureBasePath() + '-board-wf-1-' + randomUUID(),
    })
  ).createdId as string;

  const topicFront = (
    await runCommand(page, { type: 'add_topic', projectId, name: '前端专题' })
  ).createdId as string;
  const topicBack = (
    await runCommand(page, { type: 'add_topic', projectId, name: '后端专题' })
  ).createdId as string;

  const tDone = (
    await runCommand(page, {
      type: 'add_task',
      projectId,
      topicId: topicFront,
      title: '登录状态持久化',
      request: '结构化登录恢复',
    })
  ).createdId as string;
  const tReview = (
    await runCommand(page, {
      type: 'add_task',
      projectId,
      topicId: topicBack,
      title: '导出报表接口',
      request: '结构化登录恢复',
    })
  ).createdId as string;
  const tIdle = (
    await runCommand(page, {
      type: 'add_task',
      projectId,
      topicId: topicBack,
      title: '暗色主题微调',
      request: '仅创建，不启动',
    })
  ).createdId as string;

  // Run real fake-pi development on tDone and tReview, then explicitly confirm tDone only.
  const startAndWait = async (taskId: string) => {
    const snap0 = await getSnapshot(page);
    const convId = snap0.tasks[taskId].conversationId;
    await runCommand(page, {
      type: 'start_task',
      projectId,
      taskId,
      conversationId: convId,
    });
    await expect
      .poll(async () => {
        const s = await getSnapshot(page);
        return [s.tasks[taskId].status, s.conversations[convId].runState];
      })
      .toEqual(['needs_confirmation', 'idle']);
    return convId as string;
  };

  const doneConvId = await startAndWait(tDone);
  await startAndWait(tReview);

  const snapBeforeConfirm = await getSnapshot(page);
  const doneRoundId = snapBeforeConfirm.conversations[doneConvId].rounds.at(-1).id as string;
  await runCommand(page, {
    type: 'confirm_result',
    projectId,
    taskId: tDone,
    conversationId: doneConvId,
    roundId: doneRoundId,
  });

  await page.goto('/projects/' + projectId);
  await expect(page.locator('.task-card')).toHaveCount(3);

  const doneCard = page.locator(`.task-card[data-taskid="${tDone}"]`);
  const reviewCard = page.locator(`.task-card[data-taskid="${tReview}"]`);
  const idleCard = page.locator(`.task-card[data-taskid="${tIdle}"]`);

  // Archive button MUST appear ONLY on archivable confirmed completed card.
  await expect(doneCard.locator('.archive-task')).toBeVisible();
  await expect(reviewCard.locator('.archive-task')).toHaveCount(0);
  await expect(idleCard.locator('.archive-task')).toHaveCount(0);

  // Also verify card menu item appears only for archivable card.
  await reviewCard.getByRole('button', { name: '任务操作', exact: true }).click();
  await expect(page.getByRole('menuitem', { name: '归档任务', exact: true })).toHaveCount(0);
  await page.keyboard.press('Escape');

  // Open tDone chat and leave an unsent draft to verify draft preservation across archive/restore.
  await doneCard.locator('.task-select').click();
  await expect(page.locator('#chat-title')).toContainText('登录状态持久化');
  await page.locator('#draft').fill('归档前保留的补充草稿');
  await page.getByRole('button', { name: '收起聊天', exact: true }).click();

  // Open a second authenticated client to verify live WebSocket sync.
  const ctx2 = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await ctx2.addCookies(authCookies!);
  const page2 = await ctx2.newPage();
  await page2.goto(ORIGIN + '/projects/' + projectId);
  await expect(page2.locator(`.task-card[data-taskid="${tDone}"]`)).toBeVisible();

  await shot(page, 'desktop-daily-light-1440');

  // Record authoritative state before archiving.
  const beforeArchive = await getSnapshot(page);
  const beforeSessionId = beforeArchive.conversations[doneConvId].sessionId;
  const beforeExecId = beforeArchive.tasks[tDone].executionId;

  // Archive tDone from page1.
  await doneCard.locator('.archive-task').click();

  // Daily view excludes archived card on BOTH clients via real WebSocket sync.
  await expect(page.locator(`.task-card[data-taskid="${tDone}"]`)).toHaveCount(0);
  await expect(page.locator('.task-card')).toHaveCount(2);
  await expect(page2.locator(`.task-card[data-taskid="${tDone}"]`)).toHaveCount(0);
  await expect(page2.locator('.task-card')).toHaveCount(2);
  await expect(page2.getByRole('button', { name: /已归档/ })).toContainText('1');

  // Backend preserved topicId, status, sessionId, executionId, rounds, worktree.
  const afterArchive = await getSnapshot(page);
  expect(afterArchive.tasks[tDone].archived).toBe(true);
  expect(afterArchive.tasks[tDone].topicId).toBe(topicFront);
  expect(afterArchive.tasks[tDone].status).toBe('completed');
  expect(afterArchive.tasks[tDone].executionId).toBe(beforeExecId);
  expect(afterArchive.conversations[doneConvId].sessionId).toBe(beforeSessionId);
  expect(afterArchive.conversations[doneConvId].rounds.length).toBe(
    beforeArchive.conversations[doneConvId].rounds.length,
  );

  // Daily view search & status filter (never leaks archived card).
  const searchBox = page.getByRole('searchbox', { name: '按标题搜索任务', exact: true });
  await searchBox.fill('登录');
  await expect(page.locator('.task-card')).toHaveCount(0);
  await expect(page.locator('.board-empty-panel')).toContainText('已归档任务');
  await searchBox.fill('报表');
  await expect(page.locator('.task-card')).toHaveCount(1);
  await expect(reviewCard).toBeVisible();
  await page.getByRole('button', { name: '清空标题搜索', exact: true }).click();
  await expect(page.locator('.task-card')).toHaveCount(2);

  // Filter by derived status.
  const statusTrigger = page.getByRole('combobox', { name: '按状态筛选任务', exact: true });
  await statusTrigger.click();
  await page.locator('[role="option"][data-value="needs_confirmation"]').click();
  await expect(page.locator('.task-card')).toHaveCount(1);
  await expect(reviewCard).toBeVisible();
  await page.getByRole('button', { name: '清除筛选', exact: true }).click();
  await expect(page.locator('.task-card')).toHaveCount(2);

  // Switch to Archive view, search, inspect original chat + draft, and capture screenshots.
  await page.getByRole('button', { name: /已归档/ }).click();
  await expect(page.locator('.archive-board')).toBeVisible();
  await expect(page.locator(`.archived-card[data-taskid="${tDone}"]`)).toBeVisible();
  await expect(page.locator(`.archived-card[data-taskid="${tDone}"] .archive-topic-tag`)).toContainText('前端专题');

  await searchBox.fill('登录');
  await expect(page.locator(`.archived-card[data-taskid="${tDone}"]`)).toBeVisible();
  await searchBox.fill('不存在的标题');
  await expect(page.locator('.archived-card')).toHaveCount(0);
  await page.locator('.board-empty-panel').getByRole('button', { name: '清除筛选', exact: true }).click();
  await expect(page.locator(`.archived-card[data-taskid="${tDone}"]`)).toBeVisible();

  await shot(page, 'desktop-archive-light-1440');
  await page.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
  await shot(page, 'desktop-archive-dark-1440');
  await page.evaluate(() => { document.documentElement.dataset.theme = 'light'; });

  // Open original chat from Archive view: messages, rounds, and draft MUST be preserved!
  await page.locator(`.archived-card[data-taskid="${tDone}"] .task-select`).click();
  await expect(page.locator('#chat-title')).toContainText('登录状态持久化');
  await expect(page.locator('.chat-archived-badge')).toHaveText('已归档');
  await expect(page.locator('#draft')).toHaveValue('归档前保留的补充草稿');
  await expect(page.locator('.assistant-summary-markdown')).toHaveCount(1);
  await page.getByRole('button', { name: '收起聊天', exact: true }).click();

  // Explicitly restore tDone from Archive view.
  await page.getByRole('button', { name: '恢复任务 登录状态持久化', exact: true }).click();
  await expect(page.locator('.archived-card')).toHaveCount(0);

  // Switch back to Daily view: tDone is back in its original topic column on BOTH clients!
  await page.getByRole('button', { name: '返回日常看板', exact: true }).first().click();
  await expect(
    page.locator(`.column[data-topicid="${topicFront}"] .task-card[data-taskid="${tDone}"]`),
  ).toBeVisible();
  await expect(
    page2.locator(`.column[data-topicid="${topicFront}"] .task-card[data-taskid="${tDone}"]`),
  ).toBeVisible();

  // Draft still intact after restore.
  await page.locator(`.task-card[data-taskid="${tDone}"] .task-select`).click();
  await expect(page.locator('#draft')).toHaveValue('归档前保留的补充草稿');

  await ctx2.close();
});

test('real server: unknown receipt never fakes success and preserves operationId on retry; offline disables actions; 409 rejection shows backend error.message', async ({
  page,
  context,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await ensureAuth(page);

  const projectId = (
    await runCommand(page, {
      type: 'add_project',
      name: '归档拒绝与重试验收',
      path: fixtureBasePath() + '-board-wf-2-' + randomUUID(),
    })
  ).createdId as string;

  const taskId = (
    await runCommand(page, {
      type: 'add_task',
      projectId,
      title: '回执未知与幂等重试',
      request: '结构化登录恢复',
    })
  ).createdId as string;

  const snap0 = await getSnapshot(page);
  const convId = snap0.tasks[taskId].conversationId as string;
  await runCommand(page, { type: 'start_task', projectId, taskId, conversationId: convId });
  await expect
    .poll(async () => {
      const s = await getSnapshot(page);
      return [s.tasks[taskId].status, s.conversations[convId].runState];
    })
    .toEqual(['needs_confirmation', 'idle']);
  const roundId = (await getSnapshot(page)).conversations[convId].rounds.at(-1).id as string;
  await runCommand(page, { type: 'confirm_result', projectId, taskId, conversationId: convId, roundId });

  const archiveFrames: Array<Record<string, any>> = [];
  let dropNextArchive = true;
  let holdServerPatches = false;

  await page.routeWebSocket('**/api/socket', (client) => {
    const server = client.connectToServer();
    client.onMessage((raw) => {
      const frame = JSON.parse(String(raw));
      if (frame.method === 'commands' && frame.body?.type === 'archive_task') {
        archiveFrames.push(frame.body);
        if (dropNextArchive) {
          dropNextArchive = false;
          // Simulate socket drop before ack without forwarding to server -> unknown receipt.
          client.close({ code: 1006, reason: 'simulated drop' });
          return;
        }
      }
      server.send(raw);
    });
    server.onMessage((raw) => {
      const frame = JSON.parse(String(raw));
      if (holdServerPatches && frame.type === 'patch') return;
      client.send(raw);
    });
  });

  await page.goto('/projects/' + projectId);
  const card = page.locator(`.task-card[data-taskid="${taskId}"]`);
  await expect(card.locator('.archive-task')).toBeVisible();

  // First click: receipt unknown -> MUST NOT fake archive, MUST retain operationId.
  await card.locator('.archive-task').click();
  await expect(page.locator('.global-error')).toBeVisible();
  await expect(card).toBeVisible();
  expect((await getSnapshot(page)).tasks[taskId].archived).toBe(false);

  // Wait for auto-reconnect (status online again), operation still pending with unknown receipt.
  await expect(page.locator('.connection')).toContainText('已连接');
  await expect(card.locator('.archive-task')).toHaveAttribute('title', /保留原操作标识/);

  // Retry same intent via card button: MUST reuse exact same operationId!
  await card.locator('.archive-task').click();
  await expect(card).toHaveCount(0);
  expect(archiveFrames.length).toBe(2);
  expect(archiveFrames[1]!.operationId).toBe(archiveFrames[0]!.operationId);
  expect(archiveFrames[1]!.archived).toBeUndefined();
  expect(archiveFrames[1]!.roundId).toBeUndefined();
  expect(typeof archiveFrames[1]!.structureRevision).toBe('number');
  expect((await getSnapshot(page)).tasks[taskId].archived).toBe(true);

  // Offline disables restore button (no optimistic/fake restore).
  await page.getByRole('button', { name: /已归档/ }).click();
  const restoreBtn = page.getByRole('button', { name: '恢复任务 回执未知与幂等重试', exact: true });
  await expect(restoreBtn).toBeVisible();
  await context.setOffline(true);
  await expect(restoreBtn).toBeDisabled();
  await context.setOffline(false);
  await expect(restoreBtn).toBeEnabled();

  // Restore back to daily view (fresh operationId).
  await restoreBtn.click();
  await expect(page.locator('.archived-card')).toHaveCount(0);
  await page.getByRole('button', { name: '返回日常看板', exact: true }).first().click();
  await expect(card.locator('.archive-task')).toBeVisible();

  // Trigger a real server 409 rejection: hold live patches, mutate structureRevision via REST,
  // then click archive with stale structureRevision -> real Go backend returns 409 + error.message.
  holdServerPatches = true;
  await runCommand(page, { type: 'add_topic', projectId, name: '并发新专题' });
  await card.locator('.archive-task').click();
  await expect(page.locator('.global-error')).toContainText('内容已变化，请刷新后重试');
  holdServerPatches = false;
  await expect(card).toBeVisible();
  expect((await getSnapshot(page)).tasks[taskId].archived).toBe(false);
});

test('cross-topic "需要我处理" covers waiting, review, failed, and archived-with-new-pending, jumps read-only, and isolates across projects', async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await ensureAuth(page);

  const projectA = (
    await runCommand(page, {
      type: 'add_project',
      name: '待处理项目A',
      path: fixtureBasePath() + '-board-wf-3a-' + randomUUID(),
    })
  ).createdId as string;
  const projectB = (
    await runCommand(page, {
      type: 'add_project',
      name: '待处理项目B',
      path: fixtureBasePath() + '-board-wf-3b-' + randomUUID(),
    })
  ).createdId as string;

  const topicFront = (
    await runCommand(page, { type: 'add_topic', projectId: projectA, name: '前端专题' })
  ).createdId as string;
  const topicBack = (
    await runCommand(page, { type: 'add_topic', projectId: projectA, name: '后端专题' })
  ).createdId as string;

  // 1) Archived task that later gets a REAL blocking interaction -> waiting_user while archived=true!
  const tWaitArchived = (
    await runCommand(page, {
      type: 'add_task',
      projectId: projectA,
      topicId: topicBack,
      title: '归档后再提问任务',
      request: '结构化登录恢复',
    })
  ).createdId as string;
  // 2) Real needs_confirmation task in topicBack.
  const tReview = (
    await runCommand(page, {
      type: 'add_task',
      projectId: projectA,
      topicId: topicBack,
      title: '待验收成果任务',
      request: '结构化登录恢复',
    })
  ).createdId as string;
  // 3) Failed task in topicFront (projectA) & failed task in projectB.
  const tFailA = (
    await runCommand(page, {
      type: 'add_task',
      projectId: projectA,
      topicId: topicFront,
      title: '调用限流失败任务',
      request: '失败测试',
    })
  ).createdId as string;
  const tFailB = (
    await runCommand(page, {
      type: 'add_task',
      projectId: projectB,
      title: '项目B独立失败任务',
      request: '项目B失败测试',
    })
  ).createdId as string;

  const s0 = await getSnapshot(page);
  const waitConvId = s0.tasks[tWaitArchived].conversationId as string;
  const reviewConvId = s0.tasks[tReview].conversationId as string;

  // Complete + confirm + archive tWaitArchived on real server.
  await runCommand(page, { type: 'start_task', projectId: projectA, taskId: tWaitArchived, conversationId: waitConvId });
  await expect
    .poll(async () => (await getSnapshot(page)).tasks[tWaitArchived].status)
    .toBe('needs_confirmation');
  const waitRoundId = (await getSnapshot(page)).conversations[waitConvId].rounds.at(-1).id as string;
  await runCommand(page, { type: 'confirm_result', projectId: projectA, taskId: tWaitArchived, conversationId: waitConvId, roundId: waitRoundId });
  await runCommand(page, { type: 'archive_task', projectId: projectA, taskId: tWaitArchived, conversationId: waitConvId });

  // Now send a real native-confirm trigger into the archived task's conversation -> real pending interaction while archived=true!
  await runCommand(page, {
    type: 'send_message',
    projectId: projectA,
    taskId: tWaitArchived,
    conversationId: waitConvId,
    text: '[ix-native-confirm] 归档任务新提问',
  });
  await expect
    .poll(async () => (await getSnapshot(page)).conversations[waitConvId].interactions?.some((ix: any) => ix.status === 'pending'))
    .toBe(true);

  // Start tReview -> real needs_confirmation.
  await runCommand(page, { type: 'start_task', projectId: projectA, taskId: tReview, conversationId: reviewConvId });
  await expect
    .poll(async () => {
      const s = await getSnapshot(page);
      return [s.tasks[tReview].status, s.conversations[reviewConvId].runState];
    })
    .toEqual(['needs_confirmation', 'idle']);

  // Project failed state for tFailA and tFailB cleanly (matching backend failure record shape).
  const injectFailures = (payload: any) => {
    const st = payload?.state;
    if (!st?.tasks) return;
    st.executions ??= {};
    for (const [id, msg] of [
      [tFailA, '模型调用失败；已有内容保留：429 速率限制'],
      [tFailB, '模型调用失败；已有内容保留：项目B 凭据失效'],
    ] as const) {
      const t = st.tasks[id];
      if (!t) continue;
      t.status = 'failed';
      t.executionId = 'exec-fail-' + id;
      const c = st.conversations[t.conversationId];
      if (c) {
        c.runState = 'failed';
        c.error = msg;
        c.messages = [{ id: 'rf-' + id, role: 'user', text: '开始开发', delivery: 'complete' }];
        c.rounds = [{
          id: 'rf-' + id,
          phase: 'failed',
          startedAt: '2026-12-03T01:00:00Z',
          finishedAt: '2026-12-03T01:01:00Z',
          failure: { kind: 'execution', detail: msg },
          tools: [],
        }];
      }
      st.executions[t.executionId] = {
        id: t.executionId,
        taskId: id,
        conversationId: t.conversationId,
        phase: 'failed',
        error: msg,
        tools: [],
      };
    }
  };

  let recordWrites = false;
  const writes: string[] = [];

  await page.route('**/api/snapshot', async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    injectFailures(body);
    await route.fulfill({ response: res, json: body });
  });
  await page.routeWebSocket('**/api/socket', (client) => {
    const server = client.connectToServer();
    client.onMessage((raw) => {
      const frame = JSON.parse(String(raw));
      if (recordWrites && frame.method === 'commands') writes.push(JSON.stringify(frame.body));
      server.send(raw);
    });
    server.onMessage((raw) => {
      const frame = JSON.parse(String(raw));
      if (frame.type === 'snapshot') injectFailures(frame);
      client.send(JSON.stringify(frame));
    });
  });

  await page.goto('/projects/' + projectA);
  // Daily view excludes tWaitArchived, shows tReview + tFailA.
  await expect(page.locator(`.task-card[data-taskid="${tWaitArchived}"]`)).toHaveCount(0);

  // "需要我处理" button shows 3 items (waiting archived + review + failed), isolated from Project B!
  const trigger = page.locator('.attention-trigger');
  await expect(trigger).toContainText('需要我处理');
  await expect(trigger.locator('.attention-count')).toHaveText('3');

  // Open via keyboard and verify order & badges & archived tag.
  await trigger.focus();
  await page.keyboard.press('Enter');
  const panel = page.getByRole('dialog', { name: '需要我处理列表', exact: true });
  await expect(panel).toBeVisible();
  const items = panel.locator('.attention-item');
  await expect(items).toHaveCount(3);
  await expect(items.nth(0)).toContainText('归档后再提问任务');
  await expect(items.nth(0)).toContainText('等待回复');
  await expect(items.nth(0)).toContainText('已归档');
  await expect(items.nth(1)).toContainText('待验收成果任务');
  await expect(items.nth(1)).toContainText('待验收');
  await expect(items.nth(2)).toContainText('调用限流失败任务');
  await expect(items.nth(2)).toContainText('执行失败');
  await expect(panel).not.toContainText('项目B独立失败任务');

  await shot(page, 'desktop-attention-light-1440');

  // Escape closes panel and restores focus to trigger.
  await page.keyboard.press('Escape');
  await expect(panel).toHaveCount(0);
  await expect(trigger).toBeFocused();

  // Click each item: jumps directly to question / decision card / error with ZERO writes!
  recordWrites = true;

  // 1) Waiting archived task -> opens InteractionCard directly!
  await trigger.click();
  await panel.locator(`.attention-item[data-taskid="${tWaitArchived}"]`).click();
  await expect(page.locator('#chat-title')).toContainText('归档后再提问任务');
  await expect(page.locator('.interaction-card')).toBeVisible();
  await page.getByRole('button', { name: '收起聊天', exact: true }).click();

  // 2) Review task -> jumps directly to V3 decision card without auto-confirming!
  await trigger.click();
  await panel.locator(`.attention-item[data-taskid="${tReview}"]`).click();
  await expect(page.locator('#chat-title')).toContainText('待验收成果任务');
  await expect(page.locator('.v3-decision-card')).toBeVisible();
  await expect(page.locator('.v3-decision-card')).toBeFocused();
  await page.getByRole('button', { name: '收起聊天', exact: true }).click();

  // 3) Failed task -> jumps directly to failure notice without auto-retrying!
  await trigger.click();
  await panel.locator(`.attention-item[data-taskid="${tFailA}"]`).click();
  await expect(page.locator('#chat-title')).toContainText('调用限流失败任务');
  await expect(page.locator('.turn-notice')).toBeVisible();
  await expect(page.locator('.turn-notice')).toBeFocused();
  await page.getByRole('button', { name: '收起聊天', exact: true }).click();

  expect(writes).toEqual([]);
  recordWrites = false;

  // Switch to Project B: search/scope reset and "需要我处理" isolates strictly to Project B!
  await page.getByRole('searchbox', { name: '按标题搜索任务', exact: true }).fill('报表');
  await page.getByRole('button', { name: '当前项目', exact: true }).click();
  await page.getByRole('menuitemradio', { name: '待处理项目B', exact: true }).click();
  await expect(page.getByRole('searchbox', { name: '按标题搜索任务', exact: true })).toHaveValue('');
  await expect(trigger.locator('.attention-count')).toHaveText('1');
  await trigger.click();
  await expect(panel.locator('.attention-item')).toHaveCount(1);
  await expect(panel.locator('.attention-item').first()).toContainText('项目B独立失败任务');
  await expect(panel).not.toContainText('待验收成果任务');
});

test('mobile 320/360/390 touch targets, cross-topic attention & search, keyboard focus, and light/dark screenshots', async ({
  page,
}) => {
  await ensureAuth(page);

  const projectId = (
    await runCommand(page, {
      type: 'add_project',
      name: '手机看板触控验收',
      path: fixtureBasePath() + '-board-wf-4-' + randomUUID(),
    })
  ).createdId as string;

  const topicA = (
    await runCommand(page, { type: 'add_topic', projectId, name: '专题甲' })
  ).createdId as string;
  const topicB = (
    await runCommand(page, { type: 'add_topic', projectId, name: '专题乙' })
  ).createdId as string;

  const tReviewB = (
    await runCommand(page, {
      type: 'add_task',
      projectId,
      topicId: topicB,
      title: '跨专题待验收卡片',
      request: '结构化登录恢复',
    })
  ).createdId as string;
  await runCommand(page, {
    type: 'add_task',
    projectId,
    topicId: topicA,
    title: '当前专题普通任务',
    request: '不启动',
  });

  const snap0 = await getSnapshot(page);
  const reviewConv = snap0.tasks[tReviewB].conversationId as string;
  await runCommand(page, { type: 'start_task', projectId, taskId: tReviewB, conversationId: reviewConv });
  await expect
    .poll(async () => (await getSnapshot(page)).tasks[tReviewB].status)
    .toBe('needs_confirmation');

  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/projects/' + projectId);

  // Switch mobileTopic to topicA (which has NO pending attention item).
  await page.getByRole('combobox', { name: '当前看板专题', exact: true }).click();
  await page.locator(`[role="option"][data-value="${topicA}"]`).click();

  // "需要我处理" MUST still include tReviewB from topicB (not limited to current mobile topic!).
  const trigger = page.locator('.attention-trigger');
  await expect(trigger.locator('.attention-count')).toHaveText('1');

  for (const width of [320, 360, 390]) {
    await page.setViewportSize({ width, height: 844 });
    await assertNoOverflow(page);
    for (const btn of await page.locator('.board-controls button:visible').all()) {
      const box = (await btn.boundingBox())!;
      expect(box.width, `button width at ${width}px`).toBeGreaterThanOrEqual(44);
      expect(box.height, `button height at ${width}px`).toBeGreaterThanOrEqual(44);
    }
  }

  await page.setViewportSize({ width: 390, height: 844 });
  await shot(page, 'mobile-daily-light-390');

  // Open "需要我处理" on mobile, check touch size & zero overflow, capture screenshot.
  await trigger.click();
  const panel = page.getByRole('dialog', { name: '需要我处理列表', exact: true });
  await expect(panel).toBeVisible();
  await expect(panel.locator('.attention-item')).toContainText('跨专题待验收卡片');
  const itemBox = (await panel.locator('.attention-item').first().boundingBox())!;
  expect(itemBox.height).toBeGreaterThanOrEqual(44);
  await assertNoOverflow(page);
  await shot(page, 'mobile-attention-light-390');
  await page.keyboard.press('Escape');
  await expect(trigger).toBeFocused();

  // Open mobile filter bar, search across topics for topicB's task while on topicA!
  await page.getByRole('button', { name: '搜索与筛选任务', exact: true }).click();
  const searchBox = page.getByRole('searchbox', { name: '按标题搜索任务', exact: true });
  await expect(searchBox).toBeFocused();
  await searchBox.fill('跨专题');
  await expect(page.locator(`.task-card[data-taskid="${tReviewB}"]`)).toBeVisible();
  await expect(page.locator(`.column[data-topicid="${topicB}"] .column-head`)).toBeVisible();
  await assertNoOverflow(page);
  await shot(page, 'mobile-filtered-light-390');

  // Clear filter -> confirm & archive tReviewB on real server -> inspect Archive view on 360px dark theme.
  await page.getByRole('button', { name: '清除', exact: true }).click();
  const reviewRound = (await getSnapshot(page)).conversations[reviewConv].rounds.at(-1).id as string;
  await runCommand(page, { type: 'confirm_result', projectId, taskId: tReviewB, conversationId: reviewConv, roundId: reviewRound });
  await runCommand(page, { type: 'archive_task', projectId, taskId: tReviewB, conversationId: reviewConv });

  await page.getByRole('button', { name: /已归档/ }).click();
  await page.setViewportSize({ width: 360, height: 800 });
  await page.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
  await expect(page.locator(`.archived-card[data-taskid="${tReviewB}"]`)).toBeVisible();
  const restoreBox = (await page.locator(`.archived-card[data-taskid="${tReviewB}"] .restore-task`).boundingBox())!;
  expect(restoreBox.height).toBeGreaterThanOrEqual(44);
  await assertNoOverflow(page);
  await shot(page, 'mobile-archive-dark-360');
});

test('real server: restore remains enabled under unconfirmed stop while archive stays blocked, without mutating running session', async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await ensureAuth(page);

  const projectId = (
    await runCommand(page, {
      type: 'add_project',
      name: '恢复停止隔离验收',
      path: fixtureBasePath() + '-board-wf-5-' + randomUUID(),
    })
  ).createdId as string;

  const tStopArch = (
    await runCommand(page, {
      type: 'add_task',
      projectId,
      title: '停止未确认的归档卡',
      request: '结构化登录恢复',
    })
  ).createdId as string;

  const s0 = await getSnapshot(page);
  const archConv = s0.tasks[tStopArch].conversationId as string;

  await runCommand(page, { type: 'start_task', projectId, taskId: tStopArch, conversationId: archConv });
  await expect.poll(async () => (await getSnapshot(page)).tasks[tStopArch].status).toBe('needs_confirmation');
  const confirmedRoundId = (await getSnapshot(page)).conversations[archConv].rounds.at(-1).id as string;
  await runCommand(page, { type: 'confirm_result', projectId, taskId: tStopArch, conversationId: archConv, roundId: confirmedRoundId });

  let overlayStopRoundId = confirmedRoundId;
  const applyStopUnknown = (payload: any) => {
    const convs = payload?.state?.conversations;
    if (!convs?.[archConv]) return;
    convs[archConv].stop = { roundId: overlayStopRoundId, phase: 'unknown', error: '尚不能确认停止' };
  };

  const sentTypes: string[] = [];
  await page.route('**/api/snapshot', async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    applyStopUnknown(body);
    await route.fulfill({ response: res, json: body });
  });
  await page.routeWebSocket('**/api/socket', (client) => {
    const server = client.connectToServer();
    client.onMessage((raw) => {
      const frame = JSON.parse(String(raw));
      if (frame.method === 'commands') sentTypes.push(frame.body?.type);
      server.send(raw);
    });
    server.onMessage((raw) => {
      const frame = JSON.parse(String(raw));
      if (frame.type === 'snapshot') applyStopUnknown(frame);
      client.send(JSON.stringify(frame));
    });
  });

  // Part A: while unarchived with unconfirmed stop, archive button MUST stay blocked/hidden.
  await page.goto('/projects/' + projectId);
  await expect(page.locator('.connection')).toContainText('已连接');
  await expect(page.locator(`.task-card[data-taskid="${tStopArch}"]`)).toBeVisible();
  await expect(page.locator(`.task-card[data-taskid="${tStopArch}"] .archive-task`)).toHaveCount(0);

  // Part B: archive via real server (server has no stop yet), then start real running turn ([ix-native-confirm]).
  await runCommand(page, { type: 'archive_task', projectId, taskId: tStopArch, conversationId: archConv });
  await runCommand(page, {
    type: 'send_message',
    projectId,
    taskId: tStopArch,
    conversationId: archConv,
    text: '[ix-native-confirm] 保持运行态',
  });
  await expect
    .poll(async () => {
      const s = await getSnapshot(page);
      return [
        s.conversations[archConv].runState,
        !!s.conversations[archConv].interactions?.some((ix: any) => ix.status === 'pending'),
      ];
    })
    .toEqual(['running', true]);

  const activeBefore = (await getSnapshot(page)).conversations[archConv];
  overlayStopRoundId = activeBefore.rounds.at(-1).id as string;

  await page.reload();
  await expect(page.locator('.connection')).toContainText('已连接');

  // Restore on board card, board menu, and chat header MUST remain enabled under unconfirmed stop!
  await page.getByRole('button', { name: /已归档/ }).click();
  const card = page.locator(`.archived-card[data-taskid="${tStopArch}"]`);
  const boardRestore = card.getByRole('button', { name: '恢复任务 停止未确认的归档卡', exact: true });
  await expect(boardRestore).toBeVisible();
  await expect(boardRestore).toBeEnabled();

  await card.getByRole('button', { name: '任务操作', exact: true }).click();
  await expect(page.getByRole('menuitem', { name: '恢复到看板', exact: true })).toBeEnabled();
  await page.keyboard.press('Escape');

  await card.locator('.task-select').click();
  const chatRestore = page.locator('.chat-restore-task');
  await expect(chatRestore).toBeVisible();
  await expect(chatRestore).toBeEnabled();

  // Execute real restore_task against Go server: only archived flips; session & running state untouched.
  await chatRestore.click();
  await expect.poll(async () => (await getSnapshot(page)).tasks[tStopArch].archived).toBe(false);
  expect(sentTypes).toEqual(['restore_task']);

  const after = await getSnapshot(page);
  expect(after.conversations[archConv].sessionId).toBe(activeBefore.sessionId);
  expect(after.conversations[archConv].runState).toBe('running');
  expect(after.conversations[archConv].interactions?.some((ix: any) => ix.status === 'pending')).toBe(true);
});

test('real server: reconcile separates lookup errors (403/401) from definitive write rejections (404) and client busy without duplicating writes', async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await ensureAuth(page);

  const projectId = (
    await runCommand(page, {
      type: 'add_project',
      name: '回执分流回归验收',
      path: fixtureBasePath() + '-board-wf-6-' + randomUUID(),
    })
  ).createdId as string;
  const taskId = (
    await runCommand(page, {
      type: 'add_task',
      projectId,
      title: '回执查询与写拒绝分离',
      request: '固定测试',
    })
  ).createdId as string;
  const convId = (await getSnapshot(page)).tasks[taskId].conversationId as string;

  const sentCommands: any[] = [];
  let dropNextSend = false;
  let nextLookupFault: { status: number; code: string; message: string } | null = null;
  let nextWriteFault: 'project-404' | 'client-busy' | null = null;
  let lookup404Count = 0;
  let realWrite404Message = '';

  await page.routeWebSocket('**/api/socket', (client) => {
    const server = client.connectToServer();
    const lookupIds = new Set<string>();
    let rewrite404ReqId = '';
    client.onMessage((raw) => {
      const msg = JSON.parse(String(raw));
      if (msg.method === 'commands' && msg.body?.type === 'send_message') {
        sentCommands.push(msg.body);
        if (dropNextSend) {
          dropNextSend = false;
          client.close({ code: 1006, reason: 'synthetic lost reply' });
          return;
        }
        if (nextWriteFault === 'client-busy') {
          nextWriteFault = null;
          client.send(
            JSON.stringify({
              type: 'reply',
              id: msg.id,
              status: 409,
              data: { error: { code: 'busy', message: '实时请求繁忙，请稍后重试' } },
            }),
          );
          return;
        }
        if (nextWriteFault === 'project-404') {
          nextWriteFault = null;
          rewrite404ReqId = msg.id;
          server.send(
            JSON.stringify({
              ...msg,
              body: { ...msg.body, projectId: 'missing-test-project' },
            }),
          );
          return;
        }
      }
      if (typeof msg.method === 'string' && msg.method.startsWith('operations/')) {
        if (nextLookupFault) {
          const fault = nextLookupFault;
          nextLookupFault = null;
          client.send(
            JSON.stringify({
              type: 'reply',
              id: msg.id,
              status: fault.status,
              data: { error: { code: fault.code, message: fault.message } },
            }),
          );
          return;
        }
        lookupIds.add(msg.id);
      }
      server.send(raw);
    });
    server.onMessage((raw) => {
      const msg = JSON.parse(String(raw));
      if (msg.type === 'reply' && lookupIds.has(msg.id) && msg.status === 404) {
        lookup404Count++;
      }
      if (msg.type === 'reply' && rewrite404ReqId && msg.id === rewrite404ReqId && msg.status === 404) {
        realWrite404Message = msg.data?.error?.message ?? '';
      }
      client.send(raw);
    });
  });

  await page.goto(`/projects/${projectId}/tasks/${taskId}`);
  const draft = page.locator('#draft');
  const confirmBtn = page.getByRole('button', { name: '确认上一操作', exact: true });

  // 1) Lookup 403 MUST NOT clear pending op; delayed original request settles cleanly with 1 copy.
  const text1 = '__CHAT_FOCUS_QA__ 仅允许发送一次的回执消息';
  dropNextSend = true;
  await draft.fill(text1);
  await draft.press('Control+Enter');
  await expect.poll(() => sentCommands.length).toBe(1);
  await expect(page.locator('.connection')).toContainText('已连接');
  await expect.poll(() => lookup404Count).toBeGreaterThan(0);
  await expect(confirmBtn).toBeEnabled();
  await expect(draft).toHaveValue(text1);
  const original1 = sentCommands[0]!;

  nextLookupFault = { status: 403, code: 'fixture_lookup_forbidden', message: '回执查询暂被拒绝' };
  await confirmBtn.click();
  await expect(page.locator('.global-error-text')).toContainText('回执查询暂被拒绝');
  await expect(confirmBtn).toBeVisible();
  expect(sentCommands).toHaveLength(1);

  // Delayed original request arrives at real Go -> commits once.
  const lateRes = await page.request.post('/api/commands', { headers: HEADERS, data: original1 });
  expect(lateRes.ok(), await lateRes.text()).toBe(true);
  await expect
    .poll(async () => {
      const c = (await getSnapshot(page)).conversations[convId];
      return [c.runState, c.messages.filter((m: any) => m.role === 'user' && m.text === text1).length];
    })
    .toEqual(['idle', 1]);

  // Clicking confirm finds real receipt (200), clears draft and pending op without re-sending.
  await confirmBtn.click();
  await expect(confirmBtn).toHaveCount(0);
  await expect(draft).toHaveValue('');
  expect(sentCommands).toHaveLength(1);
  expect(
    (await getSnapshot(page)).conversations[convId].messages.filter(
      (m: any) => m.role === 'user' && m.text === text1,
    ),
  ).toHaveLength(1);

  // 2) Client busy (409 code='busy') on write retry MUST preserve pending op & operationId; subsequent retry succeeds.
  const text2 = '__CHAT_FOCUS_QA__ 本地繁忙保留同标识';
  const beforeLookup2 = lookup404Count;
  dropNextSend = true;
  await draft.fill(text2);
  await draft.press('Control+Enter');
  await expect.poll(() => sentCommands.length).toBe(2);
  await expect.poll(() => lookup404Count).toBeGreaterThan(beforeLookup2);
  await expect(confirmBtn).toBeEnabled();
  const original2 = sentCommands[1]!;

  nextWriteFault = 'client-busy';
  await confirmBtn.click();
  await expect(page.locator('.global-error-text')).toContainText('实时请求繁忙');
  await expect(confirmBtn).toBeVisible();
  expect(sentCommands).toHaveLength(3);
  expect(sentCommands[2]!.operationId).toBe(original2.operationId);

  // Next explicit retry reuses the exact same operationId and commits cleanly.
  await confirmBtn.click();
  await expect(confirmBtn).toHaveCount(0);
  await expect(draft).toHaveValue('');
  expect(sentCommands).toHaveLength(4);
  expect(sentCommands[3]!.operationId).toBe(original2.operationId);
  await expect
    .poll(async () => (await getSnapshot(page)).conversations[convId].runState)
    .toBe('idle');

  // 3) Authoritative Go 404 on write retry clears pending op and shows actual Go rejection (NOT "暂无回执").
  const text3 = '__CHAT_FOCUS_QA__ 写命令明确404拒绝';
  const beforeLookup3 = lookup404Count;
  dropNextSend = true;
  await draft.fill(text3);
  await draft.press('Control+Enter');
  await expect.poll(() => sentCommands.length).toBe(5);
  await expect.poll(() => lookup404Count).toBeGreaterThan(beforeLookup3);
  await expect(confirmBtn).toBeEnabled();
  const original3 = sentCommands[4]!;

  nextWriteFault = 'project-404';
  await confirmBtn.click();
  await expect.poll(() => realWrite404Message).toBeTruthy();
  expect(sentCommands).toHaveLength(6);
  expect(sentCommands[5]!.operationId).toBe(original3.operationId);
  await expect(confirmBtn).toHaveCount(0);
  await expect(page.locator('.global-error-text')).toContainText(realWrite404Message);
  await expect(page.locator('.global-error-text')).not.toContainText('上一操作暂无回执');

  // 4) Lookup 401 exits cleanly to login without replaying across identities.
  const text4 = '__CHAT_FOCUS_QA__ 查询401退出不重放';
  const beforeLookup4 = lookup404Count;
  dropNextSend = true;
  await draft.fill(text4);
  await draft.press('Control+Enter');
  await expect.poll(() => sentCommands.length).toBe(7);
  await expect.poll(() => lookup404Count).toBeGreaterThan(beforeLookup4);
  await expect(confirmBtn).toBeEnabled();

  nextLookupFault = { status: 401, code: 'unauthorized', message: '登录已失效' };
  await confirmBtn.click();
  await expect(page.locator('#token')).toBeVisible();
  expect(sentCommands).toHaveLength(7);
});
