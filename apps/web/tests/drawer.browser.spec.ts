import { test, expect, type Page } from '@playwright/test';
import { readFileSync, writeFileSync, existsSync, mkdirSync } from 'node:fs';
import { resolve } from 'node:path';
import { randomUUID } from 'node:crypto';
import { spawnSync } from 'node:child_process';

async function fixture(page: Page, request = '仅隔离协议验证') {
  const path = readFileSync(resolve('../../.superpowers/sdd/2026-10-11-web-service/browser-project.txt'), 'utf8');
  const cookieFile = resolve(path, '..', 'browser-session.json');
  if (existsSync(cookieFile)) {
    await page.context().addCookies(JSON.parse(readFileSync(cookieFile, 'utf8')));
  }
  await page.goto('/');
  const headers = { Origin: new URL(page.url()).origin, 'X-Kaiwu-Client': 'web' };
  if (!(await page.request.get('/api/session')).ok()) {
    const login = await page.request.post('/api/login', { headers, data: { token: 'kaiwu-browser-test-token-00000000' } });
    expect(login.ok(), await login.text()).toBe(true);
    writeFileSync(cookieFile, JSON.stringify(await page.context().cookies()));
  }
  const command = async (body: any) => {
    for (let attempt = 0; attempt < 4; attempt++) {
      const state = (await (await page.request.get('/api/snapshot')).json()).state;
      const r = await page.request.post('/api/commands', { headers, data: { ...body, operationId: randomUUID(), revision: state.revision } });
      if (r.status() === 409 && attempt < 3) continue;
      expect(r.ok(), await r.text()).toBe(true);
      return (await r.json()).createdId;
    }
    throw new Error('command retry exhausted');
  };
  const projectId = await command({ type: 'add_project', name: '抽屉验收', path: path + '-drawer-' + randomUUID() });
  const taskId = await command({ type: 'add_task', projectId, title: '独立聊天任务', request });
  const secondId = await command({ type: 'add_task', projectId, title: '另一个任务', request: '隔离上下文' });
  await page.goto('/projects/' + projectId);
  await expect(page.locator('.task-card')).toHaveCount(2);
  return { projectId, taskId, secondId };
}
async function shot(page: Page, name: string) {
  const path = process.env.KAIWU_DRAWER_ARTIFACTS;
  if (!path) return;
  mkdirSync(path, { recursive: true });
  // Capture the settled UI, not the first frame showing only the modal backdrop.
  await page.locator('.chat-drawer').evaluate(async el => {
    await Promise.allSettled(el.getAnimations().map(animation => animation.finished));
  });
  await page.screenshot({ path: resolve(path, name + '.png'), fullPage: true });
}
const drawer = (page: Page) => page.getByRole('dialog', { name: '聊天面板', exact: true });
const close = (page: Page) => page.getByRole('button', { name: '收起聊天', exact: true }).click();

test('desktop chat docks beside the board without scrim, allows direct card switching, and restores focus on close', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const { taskId, secondId } = await fixture(page);
  await expect(page.locator('#chat')).not.toBeVisible();
  await expect(page.locator('.board-bottom')).toHaveCount(0);
  await expect(page.getByText('专题组织任务 · 选择卡片沟通 · 点击开始开发执行任务',{exact:true})).toHaveCount(0);
  const board = await page.locator('.board-side').boundingBox();
  expect(board!.width).toBe(1440);
  // Columns hug their content instead of stretching full viewport height.
  const column = (await page.locator('.column').first().boundingBox())!;
  expect(column.height).toBeLessThan(board!.height - 100);
  await shot(page, 'board-light-desktop');

  const opener = page.getByRole('button', { name: '项目对话', exact: true });
  await opener.click();
  await expect(drawer(page)).toBeVisible();
  // Desktop board chat is docked (non-modal), occupies its own layout column without scrim.
  expect(await drawer(page).evaluate(el => el.matches(':modal'))).toBe(false);
  const box = (await drawer(page).boundingBox())!;
  expect(box.width).toBeGreaterThanOrEqual(420);
  expect(box.width).toBeLessThanOrEqual(540);
  expect(Math.round(box.x + box.width)).toBe(1440);
  const dockedBoard = (await page.locator('.board-side').boundingBox())!;
  expect(Math.round(dockedBoard.width + box.width)).toBe(1440);
  await expect(page.getByRole('button', { name: '收起聊天', exact: true })).toBeFocused();
  await shot(page, 'project-light-desktop');

  // Escape closes docked chat and returns focus to opener.
  await page.keyboard.press('Escape');
  await expect(drawer(page)).not.toBeVisible();
  await expect(opener).toBeFocused();

  // Direct card switching while docked chat is open (no scrim blocking board clicks).
  await opener.click();
  await expect(drawer(page)).toBeVisible();
  await expect(page.locator('#chat-title')).toContainText('项目对话');
  const firstCard = page.locator('.task-card[data-taskid="' + taskId + '"]');
  const secondCard = page.locator('.task-card[data-taskid="' + secondId + '"]');
  await firstCard.locator('.task-select').click();
  await expect(drawer(page)).toBeVisible();
  await expect(page.locator('#chat-title')).toContainText('独立聊天任务');
  await page.locator('#draft').fill('任务一草稿');
  await secondCard.locator('.task-select').click();
  await expect(drawer(page)).toBeVisible();
  await expect(page.locator('#chat-title')).toContainText('另一个任务');
  await expect(page.locator('#draft')).toHaveValue('');
  await firstCard.locator('.task-select').click();
  await expect(page.locator('#draft')).toHaveValue('任务一草稿');

  // Closing via Escape from inside chat restores focus to the visible active card trigger.
  await page.locator('#draft').focus();
  await page.keyboard.press('Escape');
  await expect(drawer(page)).not.toBeVisible();
  await expect(firstCard.locator('.task-select')).toBeFocused();

  // Reopen via opener and close via close button restores focus to opener.
  await opener.click();
  await expect(drawer(page)).toBeVisible();
  await close(page);
  await expect(drawer(page)).not.toBeVisible();
  await expect(opener).toBeFocused();
});

test('closing task chat preserves drafts, session identity and a running fakepi reply without lifecycle writes', async ({ page }) => {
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
  const { taskId, secondId } = await fixture(page);
  const card = page.locator('.task-card[data-taskid="' + taskId + '"]');
  await card.getByRole('button', { name: '选择任务 独立聊天任务', exact: true }).click();
  await expect(drawer(page)).toBeVisible();
  await page.locator('#draft').fill('__MARKDOWN_STREAM_FIXTURE__');
  await page.locator('#send').click();
  await expect(page.locator('#messages')).toContainText('流式格式');
  await page.locator('#draft').fill('关闭后保留的草稿');
  const snapshot = async () => (await (await page.request.get('/api/snapshot')).json()).state;
  const before = await snapshot(), task = before.tasks[taskId], original = before.conversations[task.conversationId];
  expect(original.runState).toBe('running');
  observing = true;
  page.on('request', r => { if (r.method() !== 'GET') writes.push(r.url()); });
  await close(page);
  await expect.poll(async () => (await snapshot()).conversations[task.conversationId].runState).toBe('idle');
  const finished = await snapshot();
  await card.click();
  await expect(page.locator('#draft')).toHaveValue('关闭后保留的草稿');
  await expect(page.locator('#messages')).toContainText('流式格式');
  await expect(page.locator('#messages')).toContainText('完成');
  await close(page);
  await page.locator('.task-card[data-taskid="' + secondId + '"]').click();
  await expect(page.locator('#draft')).toHaveValue('');
  await expect(page.locator('#messages')).not.toContainText('流式格式');
  await page.locator('#draft').fill('另一任务草稿');
  await close(page);
  await card.click();
  await expect(page.locator('#draft')).toHaveValue('关闭后保留的草稿');
  const after = await snapshot(), current = after.conversations[task.conversationId];
  expect(current.sessionId).toBe(original.sessionId);
  expect(current.sessionFile).toBe(original.sessionFile);
  expect(current.runState).toBe('idle');
  expect(current.messages).toEqual(finished.conversations[task.conversationId].messages);
  expect(after.revision).toBe(finished.revision);
  expect(writes).toEqual([]);
});

test('drawer switches cleanly between desktop docked and narrow modal across breakpoints without losing drafts or remounting, and nested dialogs close first', async ({ page }) => {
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
  const { taskId } = await fixture(page);
  await page.emulateMedia({ colorScheme: 'dark', reducedMotion: 'reduce' });
  await page.locator('.task-card[data-taskid="' + taskId + '"]').click();
  await expect(drawer(page)).toBeVisible();
  expect(await drawer(page).evaluate(el => getComputedStyle(el).transitionDuration)).toBe('0s');
  // Stamp the live ChatPanel DOM node to prove crossing breakpoints never unmounts it.
  await page.locator('#chat').evaluate(el => { (el as any).__kaiwuInstanceStamp = 'keep-alive-v3'; });
  await page.locator('#draft').fill('跨断点保留草稿');
  observing = true;
  page.on('request', r => { if (observing && r.method() !== 'GET') writes.push(r.url()); });

  for (const [width, height] of [[1440, 900], [768, 900], [390, 844], [360, 800], [320, 800]] as const) {
    await page.setViewportSize({ width, height });
    const isNarrow = width < 1024;
    await expect.poll(() => drawer(page).evaluate(el => el.matches(':modal'))).toBe(isNarrow);
    const box = (await drawer(page).boundingBox())!;
    if (width <= 760) expect(Math.round(box.width)).toBe(width);
    else {
      expect(box.width).toBeGreaterThanOrEqual(420);
      expect(box.width).toBeLessThanOrEqual(540);
    }
    expect(Math.round(box.x + box.width)).toBe(width);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await expect(page.locator('#draft')).toBeVisible();
    await expect(page.locator('#draft')).toHaveValue('跨断点保留草稿');
    expect(await page.locator('#chat').evaluate(el => (el as any).__kaiwuInstanceStamp)).toBe('keep-alive-v3');
    await shot(page, 'task-dark-' + width);
  }

  // On narrow modal (390px), Tab stays trapped inside the dialog and backdrop/outside cannot click board.
  await page.setViewportSize({ width: 390, height: 844 });
  await expect.poll(() => drawer(page).evaluate(el => el.matches(':modal'))).toBe(true);
  await page.getByRole('button', { name: '收起聊天', exact: true }).focus();
  await page.keyboard.press('Shift+Tab');
  expect(await drawer(page).evaluate(el => el.contains(document.activeElement))).toBe(true);

  // Resize back to desktop docked: still same ChatPanel instance and draft, zero lifecycle writes.
  await page.setViewportSize({ width: 1440, height: 900 });
  await expect.poll(() => drawer(page).evaluate(el => el.matches(':modal'))).toBe(false);
  await expect(page.locator('#draft')).toHaveValue('跨断点保留草稿');
  expect(await page.locator('#chat').evaluate(el => (el as any).__kaiwuInstanceStamp)).toBe('keep-alive-v3');
  expect(writes).toEqual([]);
  observing = false;

  // Nested ModelDialog closes first on Escape, leaving docked chat open; second Escape closes chat.
  await page.locator('.composer').getByRole('button', { name: /模型|pi/ }).click();
  const model = page.getByRole('dialog', { name: '选择会话模型', exact: true });
  await expect(model).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(model).not.toBeVisible();
  await expect(drawer(page)).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(drawer(page)).not.toBeVisible();
});

test('nested merge review dialog closes first on Escape while desktop docked chat stays open', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const { taskId } = await fixture(page, '结构化登录恢复');
  const card = page.locator('.task-card[data-taskid="' + taskId + '"]');
  await card.getByRole('button', { name: '开始开发', exact: true }).click();
  await expect(drawer(page)).toBeVisible();
  await expect(page.locator('.assistant-summary-markdown')).toContainText('登录恢复');
  await expect(card.locator('.task-status')).toHaveText('待验收');
  // Open merge review dialog directly while desktop chat is docked.
  await card.getByRole('button', { name: '合并到主分支', exact: true }).click();
  const mergeDialog = page.locator('dialog.merge-dialog[open]');
  await expect(mergeDialog).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(mergeDialog).not.toBeVisible();
  await expect(drawer(page)).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(drawer(page)).not.toBeVisible();
});


test('compact composer and uncluttered sender labels work in project and task chat', async ({ page }) => {
  const { taskId } = await fixture(page);
  for (const mode of ['project', 'task'] as const) {
    await page.setViewportSize({ width: mode === 'project' ? 1440 : 390, height: 844 });
    await page.emulateMedia({ colorScheme: mode === 'project' ? 'light' : 'dark', reducedMotion: 'reduce' });
    if (mode === 'project') await page.getByRole('button', { name: '项目对话', exact: true }).click();
    else await page.locator('.task-card[data-taskid="' + taskId + '"]').click();
    const input = page.locator('#draft');
    expect.soft((await input.boundingBox())!.height).toBeLessThanOrEqual(50);
    expect.soft((await page.locator('.editor').boundingBox())!.height).toBeLessThanOrEqual(112);
    await input.fill('首行');
    await input.press('Shift+Enter');
    await input.pressSequentially('second line');
    await expect(input).toHaveValue('首行\nsecond line');
    await input.fill(Array.from({ length: 10 }, (_, i) => 'line ' + i).join('\n'));
    expect(await input.evaluate(el => el.scrollHeight > el.clientHeight)).toBe(true);
    await page.getByRole('button', { name: '预览 Markdown', exact: true }).click();
    await expect(page.locator('.draft-preview')).toContainText('line 9');
    await page.getByRole('button', { name: '返回编辑', exact: true }).click();
    await expect(input).toBeFocused();
    await input.fill('__MARKDOWN_STREAM_FIXTURE__');
    await page.locator('#send').click();
    await expect(page.locator('#messages .message.assistant .assistant-summary-markdown')).toContainText('完成');
    await expect(page.locator('#messages .message.user .message-meta strong')).toHaveCount(0);
    await expect(page.locator('#messages .message-avatar')).toHaveCount(0);
    await expect(page.locator('#messages .message.assistant .message-meta strong')).toHaveCount(0);
    const info=page.locator('.reply-info'),toggle=page.locator('.assistant-turn-summary');
    await expect(info).toBeHidden();await toggle.click();
    await expect(info).toBeVisible();await expect(info).toContainText('pi · '+(mode==='project'?'项目':'任务')+' Agent');
    await toggle.click();await expect(info).toBeHidden();
    await expect(page.locator('#messages .message.user .message-status')).toContainText('已发送');
    await expect(page.locator('#messages .message.user')).toHaveAttribute('aria-label', '我的消息');
    await shot(page, 'compact-' + mode);
    await close(page);
  }
});

test('C cold chat uses readable unboxed replies and no redundant identity or instruction rows', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.emulateMedia({ colorScheme: 'dark', reducedMotion: 'reduce' });
  const { taskId } = await fixture(page);
  await page.locator('.task-card[data-taskid="' + taskId + '"] .task-select').click();
  await page.locator('#draft').fill('__MARKDOWN_STREAM_FIXTURE__');
  await page.locator('#send').click();
  await expect(page.locator('.assistant-summary-markdown')).toContainText('完成');
  expect.soft(await page.locator('#messages').evaluate(el => getComputedStyle(el).backgroundColor)).toBe('rgb(15, 20, 27)');
  expect.soft(await page.locator('.message.user .text').evaluate(el => getComputedStyle(el).backgroundColor)).toBe('rgb(31, 43, 58)');
  expect.soft(await page.locator('.editor').evaluate(el => getComputedStyle(el).backgroundColor)).toBe('rgb(20, 28, 38)');
  const prose = page.locator('.assistant-summary-markdown .markdown-body');
  expect.soft(await prose.evaluate(el => getComputedStyle(el).fontSize)).toBe('14.5px');
  expect.soft(await prose.evaluate(el => parseFloat(getComputedStyle(el).lineHeight))).toBeCloseTo(24.36, 1);
  expect.soft(await prose.evaluate(el => getComputedStyle(el).letterSpacing)).toBe('normal');
  expect.soft(await page.locator('.message-bubble').evaluate(el => getComputedStyle(el).borderTopWidth)).toBe('0px');
  expect.soft(await page.locator('.message.assistant .message-meta strong').count()).toBe(0);
  expect.soft(await page.locator('.message.assistant .message-status').count()).toBe(0);
  expect.soft(await page.locator('.context-label,.composer-tip').count()).toBe(0);
  expect.soft(await page.locator('#draft').evaluate(el=>getComputedStyle(el).backgroundColor)).toBe('rgba(0, 0, 0, 0)');
  const tools=page.locator('.editor .row');const plus=await tools.getByRole('button',{name:'添加附件',exact:true}).boundingBox();const capture=await tools.getByRole('button',{name:'截图',exact:true}).boundingBox();
  expect.soft(capture!.x-(plus!.x+plus!.width)).toBeLessThanOrEqual(8);
  expect.soft((await page.locator('.chat-filter-bar').boundingBox())!.width).toBeLessThan(160);
  await expect.soft(page.locator('.chat-head').getByRole('button', { name: '只看我的问题', exact: true })).toBeVisible();
  await expect.soft(page.locator('.editor').getByRole('button', { name: '预览 Markdown', exact: true })).toBeVisible();
  await expect.soft(page.getByRole('button', { name: '确认完成', exact: true })).toHaveCount(0);
  await shot(page, 'cold-task-desktop');
  await page.setViewportSize({ width: 390, height: 844 });
  expect.soft(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await shot(page, 'cold-task-mobile');
  await close(page);
});

test('optional card completion confirms only the ended task and leaves readable history and Git untouched', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'dark', reducedMotion: 'reduce' });
  await page.setViewportSize({ width: 1440, height: 900 });
  const { taskId, secondId } = await fixture(page, '结构化登录恢复');
  const card = page.locator('.task-card[data-taskid="' + taskId + '"]');
  await card.getByRole('button', { name: '开始开发', exact: true }).click();
  await expect(page.locator('.assistant-summary-markdown')).toContainText('登录恢复');
  await expect(page.getByRole('button', { name: '确认完成', exact: true })).toHaveCount(0);
  const snapshot = async () => (await (await page.request.get('/api/snapshot')).json()).state;
  const before = await snapshot();
  const priorRound = before.conversations[before.tasks[taskId].conversationId].rounds.at(-1).id;
  const workspace=before.executions[before.tasks[taskId].executionId].workspace;
  const gitProof=()=>[['rev-parse','--verify','HEAD'],['status','--porcelain']].map(args=>{const r=spawnSync('git',['-C',workspace,...args],{encoding:'utf8',timeout:5000});if(r.error)throw r.error;return {code:r.status,output:r.stdout}});
  const priorGit=gitProof();
  await close(page);
  // Inspect the real menu/dialog at the first card on desktop and phone.
  for(const width of [1440,390]){
    await page.setViewportSize({width,height:844});
    await card.getByRole('button',{name:'任务操作',exact:true}).click();
    const menu=page.getByRole('menu',{name:'任务操作',exact:true});await expect(menu).toBeVisible();
    const b=(await menu.boundingBox())!;expect(b.x).toBeGreaterThanOrEqual(0);expect(b.y).toBeGreaterThanOrEqual(0);expect(b.x+b.width).toBeLessThanOrEqual(width);expect(b.y+b.height).toBeLessThanOrEqual(844);
    await shot(page,'completion-menu-'+width);
    await menu.getByRole('menuitem',{name:'标记任务完成',exact:true}).click();
    const confirm=page.getByRole('dialog',{name:'标记任务完成',exact:true});await expect(confirm).toBeVisible();
    expect.soft(await confirm.evaluate(el=>getComputedStyle(el).backgroundColor)).toBe('rgb(26, 35, 47)');
    await shot(page,'completion-dialog-'+width);
    await confirm.getByRole('button',{name:'取消',exact:true}).click();
    expect((await snapshot()).tasks[taskId].status).toBe('needs_confirmation');
  }
  await page.setViewportSize({width:1440,height:900});
  await card.getByRole('button', { name: '任务操作', exact: true }).click();
  await page.getByRole('menuitem', { name: '标记任务完成', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: '标记任务完成', exact: true });
  await expect(dialog).toContainText('不会运行测试、提交、合并、推送或部署');
  await dialog.getByRole('button', { name: '取消', exact: true }).click();
  expect((await snapshot()).tasks[taskId].status).toBe('needs_confirmation');
  await card.getByRole('button', { name: '任务操作', exact: true }).click();
  await page.getByRole('menuitem', { name: '标记任务完成', exact: true }).click();
  await dialog.getByRole('button', { name: '标记完成', exact: true }).click();
  await expect(card.locator('.task-status')).toHaveText('已完成');
  await expect(drawer(page)).not.toBeVisible();
  const after = await snapshot();
  expect(after.tasks[secondId].status).toBe('idle');
  expect(after.conversations[after.tasks[taskId].conversationId].rounds.at(-1).id).toBe(priorRound);
  expect(after.conversations[after.tasks[taskId].conversationId].rounds.at(-1).phase).toBe('confirmed');
  expect(gitProof()).toEqual(priorGit);
  await card.locator('.task-select').click();
  await page.locator('#draft').fill('结构化登录恢复：第二轮改进');
  await page.locator('#send').click();
  await expect(page.locator('.assistant-summary-markdown')).toHaveCount(2);
  const history = page.locator('.assistant-turn-container.historical');
  await expect(history.locator('.assistant-summary-markdown')).toBeVisible();
  await expect(history).not.toContainText('上一轮结果');
  await expect(page.locator('.message.assistant .message-status')).toHaveCount(0);
  await shot(page, 'cold-readable-history');
});

async function settleResize(page: Page, width: number, height = 900) {
  await page.setViewportSize({ width, height });
  await expect.poll(() => page.evaluate(() => innerWidth)).toBe(width);
  await page.evaluate(() => new Promise<void>(r => requestAnimationFrame(() => requestAnimationFrame(() => r()))));
}

async function inspectDrawerState(page: Page, otherTaskId: string) {
  return page.locator('.chat-drawer').evaluate((el, id) => {
    const target = document.querySelector(`.task-card[data-taskid="${id}"] .task-select`) as HTMLElement | null;
    target?.focus();
    return {
      open: (el as HTMLDialogElement).open,
      modal: el.matches(':modal'),
      css: el.className,
      boardCanFocus: !!target && document.activeElement === target,
      activeTag: document.activeElement?.tagName ?? '',
    };
  }, otherTaskId);
}

test('nested model dialog defers drawer mode switch across breakpoints, rapid resizes, and cancel/Escape close', async ({ page }) => {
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
  await page.setViewportSize({ width: 1024, height: 900 });
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const { taskId, secondId } = await fixture(page);
  const firstCard = page.locator('.task-card[data-taskid="' + taskId + '"]');
  const secondCard = page.locator('.task-card[data-taskid="' + secondId + '"]');
  const modelDialog = page.getByRole('dialog', { name: '选择会话模型', exact: true });

  await firstCard.locator('.task-select').click();
  await expect(drawer(page)).toBeVisible();
  expect(await drawer(page).evaluate(el => el.matches(':modal'))).toBe(false);
  await page.locator('#chat').evaluate(el => { (el as any).__kaiwuInstanceStamp = 'keep-nested-model'; });
  await page.locator('#draft').fill('模型弹窗跨断点草稿');
  observing = true;
  page.on('request', r => { if (observing && r.method() !== 'GET') writes.push(r.url()); });

  // 1) Desktop -> Narrow (1024 -> 1023) while ModelDialog is open, closed via Escape.
  await page.locator('.composer').getByRole('button', { name: /模型|pi/ }).click();
  await expect(modelDialog).toBeVisible();
  await settleResize(page, 1023, 900);
  await expect(modelDialog).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(modelDialog).not.toBeVisible();
  await expect(drawer(page)).toBeVisible();
  const s1023 = await inspectDrawerState(page, secondId);
  expect(s1023.modal, JSON.stringify(s1023)).toBe(true);
  expect(s1023.css).toContain('is-modal');
  expect(s1023.boardCanFocus).toBe(false);
  await expect(page.locator('#draft')).toHaveValue('模型弹窗跨断点草稿');
  expect(await page.locator('#chat').evaluate(el => (el as any).__kaiwuInstanceStamp)).toBe('keep-nested-model');
  await page.getByRole('button', { name: '收起聊天', exact: true }).focus();
  await page.keyboard.press('Shift+Tab');
  expect(await drawer(page).evaluate(el => el.contains(document.activeElement))).toBe(true);

  // 2) Narrow -> Desktop (1023 -> 1024) while ModelDialog is open, closed via Escape.
  await page.locator('.composer').getByRole('button', { name: /模型|pi/ }).click();
  await expect(modelDialog).toBeVisible();
  await settleResize(page, 1024, 900);
  await expect(modelDialog).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(modelDialog).not.toBeVisible();
  await expect(drawer(page)).toBeVisible();
  const s1024 = await inspectDrawerState(page, secondId);
  expect(s1024.modal, JSON.stringify(s1024)).toBe(false);
  expect(s1024.css).toContain('is-docked');
  expect(s1024.boardCanFocus).toBe(true);
  await secondCard.locator('.task-select').click();
  await expect(page.locator('#chat-title')).toContainText('另一个任务');
  await firstCard.locator('.task-select').click();
  await expect(page.locator('#draft')).toHaveValue('模型弹窗跨断点草稿');
  expect(await page.locator('#chat').evaluate(el => (el as any).__kaiwuInstanceStamp)).toBe('keep-nested-model');

  // 3) Desktop -> Mobile (1024 -> 390) while ModelDialog is open, closed via Escape.
  await page.locator('.composer').getByRole('button', { name: /模型|pi/ }).click();
  await expect(modelDialog).toBeVisible();
  await settleResize(page, 390, 844);
  await expect(modelDialog).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(modelDialog).not.toBeVisible();
  await expect(drawer(page)).toBeVisible();
  const s390 = await inspectDrawerState(page, secondId);
  expect(s390.modal, JSON.stringify(s390)).toBe(true);
  expect(s390.css).toContain('is-modal');
  expect(s390.boardCanFocus).toBe(false);
  await page.locator('#draft').focus();
  await page.keyboard.press('Escape');
  await expect(drawer(page)).not.toBeVisible();

  // 4) Rapid repeated resize & Cancel button in both directions (plus return-to-origin no-op).
  await settleResize(page, 360, 800);
  await firstCard.locator('.task-select').click();
  await expect(drawer(page)).toBeVisible();
  expect(await drawer(page).evaluate(el => el.matches(':modal'))).toBe(true);
  await page.locator('.composer').getByRole('button', { name: /模型|pi/ }).click();
  await expect(modelDialog).toBeVisible();
  await settleResize(page, 1024, 900);
  await settleResize(page, 1023, 900);
  await settleResize(page, 1024, 900);
  await modelDialog.getByRole('button', { name: '取消', exact: true }).click();
  await expect(modelDialog).not.toBeVisible();
  const sRapidDesk = await inspectDrawerState(page, secondId);
  expect(sRapidDesk.modal, JSON.stringify(sRapidDesk)).toBe(false);
  expect(sRapidDesk.css).toContain('is-docked');
  expect(sRapidDesk.boardCanFocus).toBe(true);

  await page.locator('.composer').getByRole('button', { name: /模型|pi/ }).click();
  await expect(modelDialog).toBeVisible();
  await settleResize(page, 1023, 900);
  await settleResize(page, 1024, 900);
  await page.keyboard.press('Escape');
  await expect(modelDialog).not.toBeVisible();
  const sOrigin = await inspectDrawerState(page, secondId);
  expect(sOrigin.modal, JSON.stringify(sOrigin)).toBe(false);
  expect(sOrigin.css).toContain('is-docked');

  await page.locator('.composer').getByRole('button', { name: /模型|pi/ }).click();
  await expect(modelDialog).toBeVisible();
  await settleResize(page, 1023, 900);
  await settleResize(page, 1024, 900);
  await settleResize(page, 390, 844);
  await modelDialog.getByRole('button', { name: '取消', exact: true }).click();
  await expect(modelDialog).not.toBeVisible();
  const sRapidMob = await inspectDrawerState(page, secondId);
  expect(sRapidMob.modal, JSON.stringify(sRapidMob)).toBe(true);
  expect(sRapidMob.css).toContain('is-modal');
  expect(sRapidMob.boardCanFocus).toBe(false);

  await expect(page.locator('#draft')).toHaveValue('模型弹窗跨断点草稿');
  expect(await page.locator('#chat').evaluate(el => (el as any).__kaiwuInstanceStamp)).toBe('keep-nested-model');
  expect(writes).toEqual([]);

  // Escape on narrow 390/360 closes modal drawer and restores focus to visible card trigger.
  await page.locator('#draft').focus();
  await page.keyboard.press('Escape');
  await expect(drawer(page)).not.toBeVisible();
  await expect(firstCard.locator('.task-select')).toBeFocused();
});

test('nested merge review dialog defers drawer mode switch across 1024/1023/390 in both directions without breaking Escape or session', async ({ page }) => {
  await page.setViewportSize({ width: 1024, height: 900 });
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const { taskId, secondId } = await fixture(page, '结构化登录恢复');
  const firstCard = page.locator('.task-card[data-taskid="' + taskId + '"]');
  const secondCard = page.locator('.task-card[data-taskid="' + secondId + '"]');
  const mergeDialog = page.locator('dialog.merge-dialog[open]');

  await firstCard.getByRole('button', { name: '开始开发', exact: true }).click();
  await expect(drawer(page)).toBeVisible();
  await expect(page.locator('.assistant-summary-markdown')).toContainText('登录恢复');
  await expect(firstCard.locator('.task-status')).toHaveText('待验收');
  const snapshot = async () => (await (await page.request.get('/api/snapshot')).json()).state;
  const before = await snapshot();
  const original = before.conversations[before.tasks[taskId].conversationId];

  await page.locator('#chat').evaluate(el => { (el as any).__kaiwuInstanceStamp = 'keep-nested-merge'; });
  await page.locator('#draft').fill('合并弹窗跨断点草稿');

  // 1) Desktop -> Narrow (1024 -> 1023), close via Escape.
  await page.locator('#chat').getByRole('button', { name: '合并到主分支', exact: true }).click();
  await expect(mergeDialog).toBeVisible();
  await settleResize(page, 1023, 900);
  await expect(mergeDialog).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(mergeDialog).not.toBeVisible();
  await expect(drawer(page)).toBeVisible();
  const m1023 = await inspectDrawerState(page, secondId);
  expect(m1023.modal, JSON.stringify(m1023)).toBe(true);
  expect(m1023.css).toContain('is-modal');
  expect(m1023.boardCanFocus).toBe(false);

  // 2) Narrow -> Desktop (1023 -> 1024), close via Escape.
  await page.locator('#chat').getByRole('button', { name: '合并到主分支', exact: true }).click();
  await expect(mergeDialog).toBeVisible();
  await settleResize(page, 1024, 900);
  await expect(mergeDialog).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(mergeDialog).not.toBeVisible();
  await expect(drawer(page)).toBeVisible();
  const m1024 = await inspectDrawerState(page, secondId);
  expect(m1024.modal, JSON.stringify(m1024)).toBe(false);
  expect(m1024.css).toContain('is-docked');
  expect(m1024.boardCanFocus).toBe(true);
  await secondCard.locator('.task-select').click();
  await expect(page.locator('#chat-title')).toContainText('另一个任务');
  await firstCard.locator('.task-select').click();
  await expect(page.locator('#draft')).toHaveValue('合并弹窗跨断点草稿');

  // 3) Desktop -> Mobile (1024 -> 390), close via Escape.
  await page.locator('#chat').getByRole('button', { name: '合并到主分支', exact: true }).click();
  await expect(mergeDialog).toBeVisible();
  await settleResize(page, 390, 844);
  await expect(mergeDialog).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(mergeDialog).not.toBeVisible();
  await expect(drawer(page)).toBeVisible();
  const m390 = await inspectDrawerState(page, secondId);
  expect(m390.modal, JSON.stringify(m390)).toBe(true);
  expect(m390.css).toContain('is-modal');
  expect(m390.boardCanFocus).toBe(false);

  // 4) Rapid resize (390 -> 1024 -> 1023 -> 1024), close via Cancel button.
  await page.locator('#chat').getByRole('button', { name: '合并到主分支', exact: true }).click();
  await expect(mergeDialog).toBeVisible();
  await settleResize(page, 1024, 900);
  await settleResize(page, 1023, 900);
  await settleResize(page, 1024, 900);
  await mergeDialog.getByRole('button', { name: '取消', exact: true }).click();
  await expect(mergeDialog).not.toBeVisible();
  const mRapid = await inspectDrawerState(page, secondId);
  expect(mRapid.modal, JSON.stringify(mRapid)).toBe(false);
  expect(mRapid.css).toContain('is-docked');
  expect(mRapid.boardCanFocus).toBe(true);

  await expect(page.locator('#draft')).toHaveValue('合并弹窗跨断点草稿');
  expect(await page.locator('#chat').evaluate(el => (el as any).__kaiwuInstanceStamp)).toBe('keep-nested-merge');
  const after = await snapshot();
  const current = after.conversations[after.tasks[taskId].conversationId];
  expect(current.sessionId).toBe(original.sessionId);
  expect(current.sessionFile).toBe(original.sessionFile);
});

test('narrow-to-desktop resize with open nested model/merge dialogs preserves Escape and downgrades drawer only after nested closes', async ({ page }) => {
  await page.setViewportSize({ width: 1023, height: 900 });
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const { taskId, secondId } = await fixture(page, '结构化登录恢复');
  const firstCard = page.locator('.task-card[data-taskid="' + taskId + '"]');
  const secondCard = page.locator('.task-card[data-taskid="' + secondId + '"]');
  const modelDialog = page.locator('dialog[aria-labelledby="model-dialog-title"][open]');
  const mergeDialog = page.locator('dialog.merge-dialog[open]');

  // Start task so both ModelDialog and MergeDialog can be exercised cleanly.
  await firstCard.getByRole('button', { name: '开始开发', exact: true }).click();
  await expect(drawer(page)).toBeVisible();
  await expect(page.locator('.assistant-summary-markdown')).toContainText('登录恢复');
  expect(await drawer(page).evaluate(el => el.matches(':modal'))).toBe(true);
  await page.locator('#chat').evaluate(el => { (el as any).__kaiwuInstanceStamp = 'keep-reverse-resize'; });
  await page.locator('#draft').fill('反向断点草稿');

  // 1) ModelDialog at 1023 -> 1024, verify drawer stays modal until nested closes, then Escape closes nested and downgrades drawer.
  await page.locator('.composer').getByRole('button', { name: /模型|pi/ }).click();
  await expect(modelDialog).toBeVisible();
  await settleResize(page, 1024, 900);
  const diagModel = await page.evaluate(() => {
    const d = document.querySelector('.chat-drawer') as HTMLDialogElement | null;
    const n = document.querySelector('dialog:not(.chat-drawer)[open]') as HTMLDialogElement | null;
    const a = document.activeElement as HTMLElement | null;
    return {
      drawerOpen: !!d?.open,
      drawerModal: !!d?.matches(':modal'),
      drawerClass: d?.className ?? '',
      nestedOpen: !!n?.open,
      nestedModal: !!n?.matches(':modal'),
      activeInsideNested: !!(n && a && n.contains(a)),
      activeTag: a?.tagName ?? '',
    };
  });
  await page.keyboard.press('Escape');
  await expect(modelDialog, 'after 1023->1024 diag=' + JSON.stringify(diagModel)).not.toBeVisible();
  await expect(drawer(page)).toBeVisible();
  const afterModel = await inspectDrawerState(page, secondId);
  expect(afterModel.modal, JSON.stringify(afterModel)).toBe(false);
  expect(afterModel.css).toContain('is-docked');
  expect(afterModel.boardCanFocus).toBe(true);
  await secondCard.locator('.task-select').click();
  await expect(page.locator('#chat-title')).toContainText('另一个任务');
  await firstCard.locator('.task-select').click();
  await expect(page.locator('#draft')).toHaveValue('反向断点草稿');

  // 2) MergeDialog at 1023 -> 1024, Escape closes nested and downgrades drawer.
  await settleResize(page, 1023, 900);
  expect(await drawer(page).evaluate(el => el.matches(':modal'))).toBe(true);
  await page.locator('#chat').getByRole('button', { name: '合并到主分支', exact: true }).click();
  await expect(mergeDialog).toBeVisible();
  await settleResize(page, 1024, 900);
  const diagMerge = await page.evaluate(() => {
    const d = document.querySelector('.chat-drawer') as HTMLDialogElement | null;
    const n = document.querySelector('dialog.merge-dialog[open]') as HTMLDialogElement | null;
    const a = document.activeElement as HTMLElement | null;
    return {
      drawerModal: !!d?.matches(':modal'),
      nestedModal: !!n?.matches(':modal'),
      activeInsideNested: !!(n && a && n.contains(a)),
      activeTag: a?.tagName ?? '',
    };
  });
  await page.keyboard.press('Escape');
  await expect(mergeDialog, 'after 1023->1024 merge diag=' + JSON.stringify(diagMerge)).not.toBeVisible();
  await expect(drawer(page)).toBeVisible();
  const afterMerge = await inspectDrawerState(page, secondId);
  expect(afterMerge.modal, JSON.stringify(afterMerge)).toBe(false);
  expect(afterMerge.css).toContain('is-docked');
  expect(afterMerge.boardCanFocus).toBe(true);
  expect(await page.locator('#chat').evaluate(el => (el as any).__kaiwuInstanceStamp)).toBe('keep-reverse-resize');
  await expect(page.locator('#draft')).toHaveValue('反向断点草稿');
});
