import { test, expect, type Page } from '@playwright/test';
import { readFileSync, mkdirSync } from 'node:fs';
import { randomUUID } from 'node:crypto';
import { resolve } from 'node:path';
import { clickInView } from './view-navigation';

const LOOP = 'http://127.0.0.1:17331';
const HEADERS = { Origin: LOOP, 'X-Kaiwu-Client': 'web' };

const snap = async (page: Page) => (await (await page.request.get('/api/snapshot')).json()).state;

async function cmd(page: Page, body: Record<string, unknown>) {
  for (let i = 0; i < 4; i++) {
    const r = await page.request.post('/api/commands', {
      headers: HEADERS,
      data: { ...body, operationId: randomUUID(), revision: (await snap(page)).revision },
    });
    if (r.status() === 409 && i < 3) continue;
    expect(r.ok(), await r.text()).toBeTruthy();
    return (await r.json()).createdId as string;
  }
  throw new Error('command retry exhausted');
}

async function setup(page: Page) {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto('/');
  expect((await page.request.post('/api/login', { headers: HEADERS, data: { token: 'kaiwu-browser-test-token-00000000' } })).ok()).toBeTruthy();
  const root = readFileSync(resolve('../../.superpowers/sdd/2026-10-11-web-service/browser-project.txt'), 'utf8');
  return cmd(page, { type: 'add_project', name: 'V3 复验修复', path: root + '-rework-' + randomUUID() });
}

async function shot(page: Page, name: string) {
  const dir = process.env.KAIWU_REWORK_ARTIFACTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: resolve(dir, name + '.png'), fullPage: true, animations: 'disabled' });
}

async function hookSocket(page: Page, fn: (req: any, respond: (r: any) => void) => boolean) {
  await page.routeWebSocket('**/api/socket', client => {
    const back = client.connectToServer();
    client.onMessage(raw => {
      const m = JSON.parse(String(raw));
      if (!fn(m, x => client.send(JSON.stringify({ type: 'reply', id: m.id, ...x })))) back.send(raw);
    });
    back.onMessage(raw => client.send(raw));
  });
}

test('1 & 5: mixed dev + ordinary Q&A rounds keep ResultPreview bound to latest dev round and show V3 tool evidence & decision actions only on latest eligible dev turn', async ({ page }) => {
  let watching = false;
  const previewCalls: string[] = [];
  const commandCalls: string[] = [];
  await hookSocket(page, m => {
    if (watching && /^previews\//.test(m.method ?? '')) previewCalls.push(m.method + ':' + JSON.stringify(m.body ?? {}));
    if (watching && m.method === 'commands') commandCalls.push(JSON.stringify(m.body ?? {}));
    return false;
  });

  const projectId = await setup(page);
  const taskId = await cmd(page, { type: 'add_task', projectId, title: '混合轮次与成果决策', request: '第一轮：基础实现' });
  const convId = (await snap(page)).tasks[taskId].conversationId;
  await page.goto('/projects/' + projectId);

  const card = page.locator('.task-card[data-taskid="' + taskId + '"]');
  const conv = async () => (await snap(page)).conversations[convId];
  const waitRounds = async (n: number) => {
    await expect.poll(async () => { const c = await conv(); return [c.rounds?.length, c.runState]; }).toEqual([n, 'idle']);
  };

  // Round 1 (finished dev), Round 2 (finished dev with structured report + tools), Round 3 & 4 (ordinary answered Q&A).
  await card.getByRole('button', { name: '开始开发', exact: true }).click();
  await waitRounds(1);
  await page.locator('#draft').fill('第二轮开发：结构化登录恢复');
  await page.locator('#send').click();
  await waitRounds(2);
  await page.locator('#draft').fill('__CHAT_FOCUS_QA__ 第三轮只问答');
  await page.locator('#send').click();
  await waitRounds(3);
  await cmd(page, { type: 'send_message', projectId, taskId, conversationId: convId, text: '__CHAT_FOCUS_QA__ 第四轮只问答' });
  await waitRounds(4);

  const state = await conv();
  expect(state.rounds.map((r: any) => r.phase)).toEqual(['finished', 'finished', 'answered', 'answered']);
  const ids = state.rounds.map((r: any) => r.id);
  const turn = (n: number) => page.locator('[data-round-id="' + ids[n] + '"] .assistant-turn-container');

  // ChatPanel general round index still lists all 4 chat rounds.
  await expect(page.locator('.round-history-chip')).toHaveCount(4);

  // Item 5: Latest eligible dev round (Round 2) shows direct V3 tool evidence & decision card; Q&A and older dev round do NOT.
  await expect(turn(1).locator('.v3-tool-evidence')).toBeVisible();
  await expect(turn(1).locator('.v3-tool-evidence')).toContainText('实际工具依据');
  await expect(turn(1).locator('.v3-decision-card')).toBeVisible();
  await expect(turn(1).locator('.v3-decision-card')).toContainText('本轮成果待验收');
  await expect(turn(1).locator('.v3-decision-card')).not.toContainText('[object Object]');
  await expect(turn(1).locator('.v3-decision-card').getByRole('button', { name: '确认任务完成', exact: true })).toBeVisible();
  await expect(turn(1).locator('.v3-decision-card').getByRole('button', { name: '合并到主分支…', exact: true })).toBeVisible();
  for (const idx of [0, 2, 3]) {
    await expect(turn(idx).locator('.v3-tool-evidence')).toHaveCount(0);
    await expect(turn(idx).locator('.v3-decision-card')).toHaveCount(0);
  }
  await expect(turn(2).locator('.turn-result-actions,.historical-result-actions')).toHaveCount(0);
  await expect(turn(3).locator('.turn-result-actions,.historical-result-actions')).toHaveCount(0);

  await turn(1).locator('.v3-decision-card').scrollIntoViewIfNeeded();
  await shot(page, 'v3-decision-light-1440');
  await page.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
  await shot(page, 'v3-decision-dark-1440');
  await page.setViewportSize({ width: 390, height: 844 });
  await turn(1).locator('.v3-decision-card').scrollIntoViewIfNeeded();
  expect((await turn(1).locator('.v3-decision-card').getByRole('button', { name: '确认任务完成', exact: true }).boundingBox())!.height).toBeGreaterThanOrEqual(44);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await shot(page, 'v3-decision-dark-390');
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.evaluate(() => { document.documentElement.dataset.theme = 'light'; });

  // Clicking "确认任务完成" opens explicit CompleteTaskDialog without sending confirm_result directly.
  watching = true;
  await turn(1).locator('.v3-decision-card').getByRole('button', { name: '确认任务完成', exact: true }).click();
  const completeDialog = page.getByRole('dialog', { name: '标记任务完成', exact: true });
  await expect(completeDialog).toBeVisible();
  expect(commandCalls).toEqual([]);
  await completeDialog.getByRole('button', { name: '取消', exact: true }).click();
  await expect(completeDialog).not.toBeVisible();

  // Clicking "合并到主分支…" opens local MergeDialog review without directly merging/pushing.
  await turn(1).locator('.v3-decision-card').getByRole('button', { name: '合并到主分支…', exact: true }).click();
  const mergeDialog = page.locator('dialog.merge-dialog[open]');
  await expect(mergeDialog).toBeVisible();
  expect(commandCalls).toEqual([]);
  await page.keyboard.press('Escape');
  await expect(mergeDialog).not.toBeVisible();
  watching = false;

  // Item 1: ResultPreview opened from Round 2 is Latest (NOT historical), lists ONLY the 2 dev results (excludes Q&A #3/#4).
  await turn(1).locator('.turn-result-actions button').click();
  const pane = page.getByRole('region', { name: '任务成果与效果' });
  await expect(pane).toBeVisible();
  await expect(pane.locator('.result-round-badge')).toContainText('最新');
  await expect(pane.locator('.result-round-badge')).not.toContainText('历史');
  await expect(pane.locator('.result-round-chip')).toHaveCount(2);

  // Switch to Round 1 (historical) -> zero preview calls, read-only; then "返回最新结果" returns to Round 2 (NOT Q&A #4!).
  watching = true;
  await pane.locator('.result-round-chip').first().click();
  await expect(pane.locator('.result-round-badge')).toContainText('历史');
  await expect(pane.locator('.artifact-list,.preview-surface,.preview-start-btn')).toHaveCount(0);
  expect(previewCalls).toEqual([]);

  await pane.getByRole('button', { name: '返回最新结果', exact: true }).click();
  await expect(pane.locator('.result-round-badge')).toContainText('最新');
  await expect(pane.locator('.result-output')).toContainText('刷新自动恢复');
  // Any preview status call must target Round 2 (ids[1]), NEVER Q&A Round 4 (ids[3]).
  expect(previewCalls.some(c => c.includes(ids[3]))).toBe(false);
  await shot(page, 'result-preview-latest-dev-1440');
});

test('2 & 3: DeliverySettings enabled read-only shows accurate full policy without draft banner, and missing enabled fails closed', async ({ page }) => {
  let mode: 'real' | 'enabled' | 'unknown' | 'error' = 'real';
  let policy: any;
  const writes: any[] = [];
  await hookSocket(page, (m, respond) => {
    if (m.method === 'delivery/policy') writes.push(m.body);
    if (!m.method?.startsWith('delivery/policy?')) return false;
    if (mode === 'error') { respond({ status: 503, data: { error: { code: 'unavailable', message: '合成读取失败' } } }); return true; }
    if (mode === 'unknown') { respond({ status: 200, data: { policy: { projectId: policy.projectId } } }); return true; }
    if (mode === 'enabled') { respond({ status: 200, data: { policy } }); return true; }
    return false;
  });

  const projectId = await setup(page);
  await page.goto('/projects/' + projectId);
  const real = (await (await page.request.get('/api/delivery/policy?projectId=' + projectId)).json()).policy;
  policy = {
    ...real,
    enabled: true,
    version: 9,
    allowCreateMain: true,
    triggerSeconds: 420,
    ciSeconds: 2400,
    activeSeconds: 5400,
    repository: { id: 42, owner: 'owner', name: 'repo', url: 'https://github.com/owner/repo.git', mainBranch: 'main' },
    checks: [{ id: 'chk-1', argv: ['npm', 'test'], dir: 'apps/web', timeoutSeconds: 420, definitionPaths: ['apps/web/package.json'] }],
    taskWorkflows: [{ id: 341, jobs: ['unit-checks'] }],
    mainWorkflows: [{ id: 842, jobs: ['main-checks'] }],
    gitCredentialRef: 'server_github_https',
    apiCredentialRef: 'server_github_api',
    authorizedAt: '2026-12-02T07:00:00Z',
    revokedAt: '0001-01-01T00:00:00Z',
    authorizationDigest: '0123456789abcdef',
    actor: 'synthetic-local-user',
    rawToken: 'SHOULD_NOT_RENDER_SECRET',
  };

  const dialog = page.getByRole('dialog', { name: /自动交付/ });
  const openDelivery = async () => {
    await clickInView(page, page.getByRole('button', { name: '当前项目', exact: true }));
    await clickInView(page, page.getByRole('menuitem', { name: /交付设置/ }));
    await expect(dialog).toBeVisible();
  };
  const closeDelivery = async () => {
    await dialog.getByRole('button', { name: '取消', exact: true }).click();
    await expect(dialog).not.toBeVisible();
  };

  // Item 2: Enabled read-only accurate full view.
  mode = 'enabled';
  await openDelivery();
  await expect(dialog.locator('.delivery-policy-state')).toHaveText('已启用 · 只读');
  await expect(dialog).not.toContainText('可先保存配置草稿');
  for (const id of ['configure-repository', 'configure-checks', 'configure-repair', 'save-draft', 'activate-delivery']) {
    await expect(dialog.getByTestId(id)).toBeDisabled();
  }
  await dialog.locator('.advanced-box summary').click();
  const bodyText = await dialog.locator('.overview-view').innerText();
  expect(bodyText).not.toContain('SHOULD_NOT_RENDER_SECRET');
  expect(bodyText).not.toContain('否 (默认保护已有主分支，不自动新建)');
  expect(bodyText).toContain('是');
  expect(bodyText).toContain('420 秒 (7 分钟)');
  expect(bodyText).toContain('2400 秒 (40 分钟)');
  expect(bodyText).toContain('5400 秒 (1 小时 30 分钟)');
  expect(bodyText).not.toContain('2 小时');
  expect(bodyText).toContain('unit-checks');
  expect(bodyText).toContain('main-checks');
  expect(bodyText).toContain('npm test');
  expect(bodyText).toContain('apps/web/package.json');
  expect(bodyText).toContain('server_github_https / server_github_api');
  await dialog.locator('.advanced-content').scrollIntoViewIfNeeded();
  await shot(page, 'delivery-enabled-readonly-1440');
  await page.setViewportSize({ width: 390, height: 844 });
  await dialog.locator('.advanced-content').scrollIntoViewIfNeeded();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await shot(page, 'delivery-enabled-readonly-390');
  await page.setViewportSize({ width: 1440, height: 900 });
  await closeDelivery();

  // Item 3: Missing enabled fails closed (never shows "未启用", cannot edit or save, offers retry).
  mode = 'unknown';
  await openDelivery();
  const unknownBadge = (await dialog.locator('.delivery-policy-state').textContent())?.trim() ?? '';
  expect(unknownBadge).not.toContain('未启用');
  await expect(dialog.getByTestId('save-draft')).toBeDisabled();
  await expect(dialog.getByTestId('activate-delivery')).toBeDisabled();
  await expect(dialog.getByRole('button', { name: '重试读取', exact: true })).toBeVisible();
  expect(writes).toEqual([]);
  await closeDelivery();
});

test('4 & 1-interrupted: missing timestamp never renders Invalid Date, and interrupted latest dev round demotes older finished round to read-only', async ({ page }) => {
  const projectId = await setup(page);
  const taskId = await cmd(page, { type: 'add_task', projectId, title: '缺时间与中断防越权', request: '第一轮基础开发' });
  const convId = (await snap(page)).tasks[taskId].conversationId;
  const conv = async () => (await snap(page)).conversations[convId];
  await page.goto('/projects/' + projectId);

  const card = page.locator('.task-card[data-taskid="' + taskId + '"]');
  await card.getByRole('button', { name: '开始开发', exact: true }).click();
  await expect.poll(async () => (await conv()).rounds?.[0]?.phase).toBe('finished');
  await page.locator('#draft').fill('结构化登录恢复：第二轮');
  await page.locator('#send').click();
  await expect.poll(async () => (await conv()).rounds?.[1]?.phase).toBe('finished');
  const ids = (await conv()).rounds.map((r: any) => r.id);

  // Strip startedAt/report/tools on Round 1 in browser snapshot to simulate incomplete restored record.
  const stripRound0 = (frame: any) => {
    const c = frame?.state?.conversations?.[convId] ?? frame?.changes?.conversations?.[convId] ?? frame?.conversations?.[convId];
    const old = c?.rounds?.[0];
    if (old) { delete old.startedAt; delete old.report; old.tools = null; }
    return frame;
  };
  await page.route('**/api/snapshot', async route => {
    const resp = await route.fetch();
    const json = stripRound0(await resp.json());
    await route.fulfill({ response: resp, json });
  });
  await page.routeWebSocket('**/api/socket', client => {
    const back = client.connectToServer();
    let parts: string[] = [];
    client.onMessage(raw => back.send(raw));
    back.onMessage(raw => {
      const f = JSON.parse(String(raw));
      if (f.type === 'snapshot_start') { parts = []; return; }
      if (f.type === 'snapshot_chunk') { parts.push(f.data); return; }
      if (f.type === 'snapshot_end') { client.send(JSON.stringify(stripRound0(JSON.parse(parts.join(''))))); return; }
      client.send(JSON.stringify(stripRound0(f)));
    });
  });

  await page.reload();
  await card.locator('.task-select').click();
  await expect(page.locator('.round-history-chip')).toHaveCount(2);
  await page.locator('.round-history-chip').first().click();

  const oldTurn = page.locator('[data-round-id="' + ids[0] + '"] .assistant-turn-container');
  await oldTurn.getByLabel('执行详情', { exact: true }).click();
  const detailText = await oldTurn.locator('.reply-info').innerText();
  expect(detailText).not.toContain('Invalid Date');

  // Now interrupt Round 3 with real fake-pi disconnect fixture -> Round 2 must NOT keep live decision/result actions.
  await page.getByRole('button', { name: '返回最新', exact: true }).click();
  await page.locator('#draft').fill('__DISCONNECT_FIXTURE__');
  await page.locator('#send').click();
  await expect.poll(async () => (await conv()).rounds?.[2]?.phase).toBe('interrupted');
  const interruptedId = (await conv()).rounds[2].id;
  await expect(card).toContainText('已中断');
  await expect(page.locator('[data-round-id="' + interruptedId + '"] .v3-decision-card')).toHaveCount(0);
  await expect(page.locator('[data-round-id="' + ids[1] + '"] .v3-decision-card')).toHaveCount(0);
  await expect(page.locator('[data-round-id="' + ids[1] + '"] .turn-result-actions')).toHaveCount(0);
});

test('banner semantics distinguish live development result (followed by Q&A) vs truly historical round without conflicting read-only claim', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const writeCalls: string[] = [];
  let watching = false;
  await page.routeWebSocket('**/api/socket', client => {
    const server = client.connectToServer();
    client.onMessage(raw => {
      const f = JSON.parse(String(raw));
      if (watching && (f.method === 'commands' || f.method === 'git/merge')) {
        writeCalls.push(`${f.method}:${f.body?.type ?? ''}`);
      }
      server.send(raw);
    });
    server.onMessage(raw => client.send(raw));
  });

  const projectId = await setup(page);
  const taskId = await cmd(page, { type: 'add_task', projectId, title: '横幅语义区分验证', request: '基础开发' });
  const convId = (await snap(page)).tasks[taskId].conversationId;
  const conv = async () => (await snap(page)).conversations[convId];

  await page.goto('/projects/' + projectId);
  const card = page.locator('.task-card[data-taskid="' + taskId + '"]');
  await card.getByRole('button', { name: '开始开发', exact: true }).click();
  await expect.poll(async () => (await conv()).rounds?.[0]?.phase).toBe('finished');

  // Round 2: second dev round; Round 3: ordinary Q&A after dev finished.
  await cmd(page, { type: 'send_message', projectId, taskId, conversationId: convId, text: '第二轮开发：结构化登录恢复' });
  await expect.poll(async () => (await conv()).rounds?.[1]?.phase).toBe('finished');
  await cmd(page, { type: 'send_message', projectId, taskId, conversationId: convId, text: '__CHAT_FOCUS_QA__ 后续普通问答' });
  await expect.poll(async () => (await conv()).rounds?.[2]?.phase).toBe('answered');

  const state = await conv();
  expect(state.rounds.map((r: any) => r.phase)).toEqual(['finished', 'finished', 'answered']);
  const ids = state.rounds.map((r: any) => r.id);
  const chips = page.locator('.round-history-chip');
  await expect(chips).toHaveCount(3);

  const banner = page.locator('.round-history-active-banner');
  const dev2Turn = page.locator('[data-round-id="' + ids[1] + '"] .assistant-turn-container');
  const dev1Turn = page.locator('[data-round-id="' + ids[0] + '"] .assistant-turn-container');

  // Case A: Selecting latest live development result (Round 2, while Round 3 is ordinary Q&A).
  await chips.nth(1).click();
  await expect(banner).toBeVisible();
  await expect(banner).toContainText('正在查看最新开发成果');
  await expect(banner).not.toContainText('正在查看历史轮次');
  await expect(banner).not.toContainText('仅只读展示');
  await expect(banner).not.toContainText('不代表当前工作区');
  await expect(banner.getByRole('button', { name: '返回最新对话', exact: true })).toBeVisible();

  // Review modals remain accessible for Round 2 without executing writes.
  watching = true;
  await dev2Turn.locator('.v3-confirm-btn').click();
  const confirmDialog = page.getByRole('dialog', { name: '标记任务完成', exact: true });
  await expect(confirmDialog).toBeVisible();
  await confirmDialog.getByRole('button', { name: '取消', exact: true }).click();
  await expect(confirmDialog).not.toBeVisible();

  await dev2Turn.locator('.v3-merge-btn').click();
  const mergeDialog = page.locator('dialog.merge-dialog[open]');
  await expect(mergeDialog).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(mergeDialog).not.toBeVisible();
  expect(writeCalls).toEqual([]);
  watching = false;
  await shot(page, 'banner-live-dev-selected-1440');

  // Case B: Selecting truly older development round (Round 1) keeps historical read-only banner and no live actions.
  await chips.nth(0).click();
  await expect(banner).toBeVisible();
  await expect(banner).toContainText('正在查看历史轮次');
  await expect(banner).toContainText('仅只读展示当轮记录与依据，不代表当前工作区');
  await expect(banner).not.toContainText('正在查看最新开发成果');
  await expect(banner.getByRole('button', { name: '返回最新', exact: true })).toBeVisible();
  await expect(dev1Turn.locator('.v3-decision-card,.v3-confirm-btn,.v3-merge-btn')).toHaveCount(0);
  await shot(page, 'banner-historical-selected-1440');

  // Return via "返回最新对话" from live dev result selection dismisses banner.
  await chips.nth(1).click();
  await expect(banner).toContainText('正在查看最新开发成果');
  await banner.getByRole('button', { name: '返回最新对话', exact: true }).click();
  await expect(banner).toHaveCount(0);

  // Case C: If a later dev round interrupts, selecting Round 2 must automatically revert to historical read-only banner.
  await page.locator('#draft').fill('__DISCONNECT_FIXTURE__');
  await page.locator('#send').click();
  await expect.poll(async () => (await conv()).rounds?.[3]?.phase).toBe('interrupted');
  await chips.nth(1).click();
  await expect(banner).toContainText('正在查看历史轮次');
  await expect(banner).toContainText('仅只读展示当轮记录与依据，不代表当前工作区');
  await expect(banner).not.toContainText('正在查看最新开发成果');
  await expect(dev2Turn.locator('.v3-decision-card,.v3-confirm-btn,.v3-merge-btn')).toHaveCount(0);
});
