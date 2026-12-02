import { test, expect, type Page } from '@playwright/test';
import { readFileSync, mkdirSync } from 'node:fs';
import { resolve } from 'node:path';
import { randomUUID } from 'node:crypto';

async function shot(page: Page, name: string) {
  const dir = process.env.KAIWU_V3_COMPLETION_ARTIFACTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: resolve(dir, name + '.png'), fullPage: true, animations: 'disabled' });
}

async function loginApi(page: Page) {
  await page.goto('/');
  const headers = { Origin: new URL(page.url()).origin, 'X-Kaiwu-Client': 'web' };
  const r = await page.request.post('/api/login', { headers, data: { token: 'kaiwu-browser-test-token-00000000' } });
  expect(r.ok(), await r.text()).toBe(true);
  return headers;
}

test('V3 brand mark, login, empty project state, and topbar/mobile/composer SVG icons', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto('/');
  await expect(page.locator('.login-page .mark svg.brand-svg')).toBeVisible();
  expect(await page.locator('.login-page .mark').innerText()).toBe('');
  await shot(page, 'login-light-1440');
  await page.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
  await shot(page, 'login-dark-1440');
  await page.evaluate(() => { document.documentElement.dataset.theme = 'light'; });

  const headers = await loginApi(page);
  await page.goto('/');
  await expect(page.locator('.top .logo svg.brand-svg')).toBeVisible();
  expect(await page.locator('.top .logo').innerText()).toBe('');
  await expect(page.locator('.no-project-card')).toBeVisible();
  await shot(page, 'empty-project-light-1440');

  // Create a project + task to inspect desktop/mobile topbar & mobile switch icons.
  const path = readFileSync(resolve('../../.superpowers/sdd/2026-10-11-web-service/browser-project.txt'), 'utf8');
  const command = async (body: Record<string, unknown>) => {
    for (let attempt = 0; attempt < 4; attempt++) {
      const state = (await (await page.request.get('/api/snapshot')).json()).state;
      const r = await page.request.post('/api/commands', { headers, data: { ...body, operationId: randomUUID(), revision: state.revision } });
      if (r.status() === 409 && attempt < 3) continue;
      expect(r.ok(), await r.text()).toBe(true);
      return (await r.json()).createdId as string;
    }
    throw new Error('command retry exhausted');
  };
  const projectId = await command({ type: 'add_project', name: 'V3 收尾验收', path: path + '-v3-comp-' + randomUUID() });
  const taskId = await command({ type: 'add_task', projectId, title: '多轮历史与顶栏精修', request: '结构化登录恢复' });
  await page.goto('/projects/' + projectId);
  await expect(page.locator('.task-card')).toHaveCount(1);
  await expect(page.locator('.project-chat-top svg')).toBeVisible();
  await expect(page.locator('.pi-settings-entry svg')).toBeVisible();
  await shot(page, 'board-topbar-light-1440');
  await page.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
  await shot(page, 'board-topbar-dark-1440');
  await page.evaluate(() => { document.documentElement.dataset.theme = 'light'; });

  // Mobile 390px topbar & switch icons (no raw ▦/◌).
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.locator('.mobile-switch button svg')).toHaveCount(2);
  expect(await page.locator('.mobile-switch').innerText()).not.toMatch(/[▦◌]/);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await shot(page, 'board-mobile-light-390');
  await page.setViewportSize({ width: 360, height: 800 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await shot(page, 'board-mobile-light-360');
  void taskId;
});

test('multi-round history index navigates read-only rounds, preserves draft/session, and switches historical results in ResultPreview', async ({ page }) => {
  const writes: string[] = [];
  let observing = false;
  await page.routeWebSocket('**/api/socket', client => {
    const server = client.connectToServer();
    client.onMessage(raw => {
      const frame = JSON.parse(String(raw));
      if (observing && (frame.method === 'commands' || /^(git|previews)\//.test(frame.method ?? ''))) writes.push(frame.method);
      server.send(raw);
    });
    server.onMessage(raw => client.send(raw));
  });

  await page.setViewportSize({ width: 1440, height: 900 });
  const headers = await loginApi(page);
  const path = readFileSync(resolve('../../.superpowers/sdd/2026-10-11-web-service/browser-project.txt'), 'utf8');
  const command = async (body: Record<string, unknown>) => {
    for (let attempt = 0; attempt < 4; attempt++) {
      const state = (await (await page.request.get('/api/snapshot')).json()).state;
      const r = await page.request.post('/api/commands', { headers, data: { ...body, operationId: randomUUID(), revision: state.revision } });
      if (r.status() === 409 && attempt < 3) continue;
      expect(r.ok(), await r.text()).toBe(true);
      return (await r.json()).createdId as string;
    }
    throw new Error('command retry exhausted');
  };
  const projectId = await command({ type: 'add_project', name: '多轮历史验收', path: path + '-history-' + randomUUID() });
  const taskId = await command({ type: 'add_task', projectId, title: '多轮结果与依据核查', request: '结构化登录恢复' });
  await page.goto('/projects/' + projectId);

  const card = page.locator('.task-card[data-taskid="' + taskId + '"]');
  await card.getByRole('button', { name: '开始开发', exact: true }).click();
  await expect(page.getByRole('dialog', { name: '聊天面板', exact: true })).toBeVisible();
  await expect(page.locator('.assistant-summary-markdown')).toHaveCount(1);
  await expect(page.locator('.composer').getByRole('button', { name: '添加附件', exact: true }).locator('svg')).toBeVisible();
  await expect(page.locator('.composer').getByRole('button', { name: '截图', exact: true }).locator('svg')).toBeVisible();

  const snapshot = async () => (await (await page.request.get('/api/snapshot')).json()).state;
  const firstSnap = await snapshot();
  const convId = firstSnap.tasks[taskId].conversationId;
  await expect.poll(async () => (await snapshot()).conversations[convId].runState).toBe('idle');

  await page.locator('#draft').fill('结构化登录恢复：第二轮改进');
  await page.locator('#send').click();
  await expect(page.locator('.assistant-summary-markdown')).toHaveCount(2);
  await expect.poll(async () => (await snapshot()).conversations[convId].runState).toBe('idle');

  await page.locator('#draft').fill('保留中的第三轮草稿');
  const beforeSnap = await snapshot();
  observing = true;
  page.on('request', r => { if (observing && r.method() !== 'GET') writes.push(r.url()); });

  const historyBar = page.locator('.round-history-bar');
  await expect(historyBar).toBeVisible();
  const chips = historyBar.locator('.round-history-chip');
  await expect(chips).toHaveCount(2);
  await expect(page.locator('.assistant-turn-container.is-current-round')).toHaveCount(1);

  // Select historical round #1.
  await chips.first().click();
  await expect(chips.first()).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.round-history-active-banner')).toBeVisible();
  await expect(page.locator('.round-history-active-banner')).toContainText('正在查看历史轮次');
  await expect(page.locator('.assistant-turn-container.historical.is-selected-round')).toHaveCount(1);

  const olderTurn = page.locator('.assistant-turn-container.historical').first();
  await olderTurn.locator('.historical-result-actions button').click();
  await expect(olderTurn.locator('.historical-result')).toContainText('历史网页效果未存档');
  await shot(page, 'history-selected-light-1440');

  await page.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
  await shot(page, 'history-selected-dark-1440');

  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect((await page.locator('.round-return-latest').boundingBox())!.height).toBeGreaterThanOrEqual(44);
  await shot(page, 'history-selected-dark-390');
  await page.evaluate(() => { document.documentElement.dataset.theme = 'light'; });
  await page.setViewportSize({ width: 1440, height: 900 });

  // One-step return to latest.
  await page.locator('.round-history-active-banner').getByRole('button', { name: '返回最新', exact: true }).click();
  await expect(page.locator('.round-history-active-banner')).toHaveCount(0);
  await expect(page.locator('.assistant-turn-container.historical.is-selected-round')).toHaveCount(0);
  await expect(page.locator('#draft')).toHaveValue('保留中的第三轮草稿');
  expect(writes).toEqual([]);
  const afterSnap = await snapshot();
  expect(afterSnap.conversations[convId].sessionId).toBe(beforeSnap.conversations[convId].sessionId);
  expect(afterSnap.tasks[taskId].status).toBe(beforeSnap.tasks[taskId].status);

  // Open ResultPreview and verify historical round switch stays read-only with one-step return to latest.
  observing = false;
  await page.locator('.turn-result-actions button', { hasText: /查看结果|打开网页/ }).click();
  await expect(page.locator('.result-pane')).toBeVisible();
  await expect(page.locator('.result-round-bar')).toBeVisible();
  await page.locator('.result-round-bar .result-round-chip').first().click();
  await expect(page.locator('.result-round-badge.is-historical')).toBeVisible();
  await expect(page.locator('.preview-warning').first()).toContainText('历史成果记录');
  await shot(page, 'result-preview-historical-light-1440');
  await page.locator('.result-return-latest').click();
  await expect(page.locator('.result-round-badge.is-latest')).toBeVisible();
});
