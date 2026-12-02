// Invoked only by TestBrowserWindowReopen. No routes or WebSockets are mocked.
import { chromium, expect, request } from '@playwright/test';
import { existsSync, readFileSync, statSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

const [origin, project, taskId, capture, barrier, profile] = process.argv.slice(2);
if (!/^http:\/\/127\.0\.0\.1:\d+$/.test(origin) || new URL(origin).port === '7331')
  throw new Error('requires the isolated Go fixture');
const launch = () => chromium.launchPersistentContext(profile, {
  baseURL: origin, headless: false, executablePath: process.env.CHROMIUM_BIN || '/usr/bin/chromium',
  args: ['--disable-background-networking'], viewport: { width: 1440, height: 900 },
});
const route = `/projects/${project}/tasks/${taskId}`;
const prompts = () => existsSync(capture) ? readFileSync(capture, 'utf8').trim().split('\n').map(line => JSON.parse(line)) : [];
let browser = await launch(), observer;
try {
  const login = await browser.request.post('/api/login', {
    headers: { Origin: origin, 'X-Kaiwu-Client': 'web' }, data: { token: 't'.repeat(32) },
  });
  expect(login.ok()).toBe(true);
  // Read-only HTTP observer; it never opens a page or a WebSocket.
  observer = await request.newContext({ baseURL: origin, storageState: await browser.storageState() });
  async function state() {
    const res = await observer.get('/api/snapshot');
    expect(res.ok()).toBe(true);
    const { state } = await res.json();
    const task = state.tasks[taskId], c = state.conversations[task.conversationId], x = state.executions[task.executionId];
    expect(c.rounds).toHaveLength(1);
    const [round] = c.rounds;
    return { status: task.status, phase: round.phase, tools: round.tools, identity: {
      task: task.id, conversation: c.id, session: c.sessionId, file: c.sessionFile,
      execution: x.id, worktree: x.workspace, round: round.id,
    }};
  }
  browser.setDefaultTimeout(6000);
  let page = browser.pages()[0];
  await page.goto(route);
  await page.locator('.chat-actions').getByRole('button', { name: '开始开发', exact: true }).click();
  await expect.poll(() => prompts().length).toBe(1);
  const before = await state();
  expect(before.phase).toBe('running');
  for (const id of Object.values(before.identity)) expect(id).toBeTruthy();
  const result = join(before.identity.worktree, 'kaiwu-fixture-result.txt');
  expect(existsSync(result)).toBe(false);
  const original = browser.browser();
  await browser.close(); // last window AND its Chromium process, not a reload
  expect(original.isConnected()).toBe(false);
  expect((await state()).phase).toBe('running');
  writeFileSync(barrier, 'release', { mode: 0o600 });
  await expect.poll(async () => (await state()).status).toBe('needs_confirmation');

  const offline = await state();
  expect(offline.identity).toEqual(before.identity);
  const fileIdentity = () => {
    const { ino, ctimeNs } = statSync(result, { bigint: true });
    return [ino, ctimeNs];
  };
  const written = fileIdentity();
  expect(readFileSync(result, 'utf8')).toBe(prompts()[0].message);

  browser = await launch(); // same disk profile; no second login or new prompt
  browser.setDefaultTimeout(6000);
  page = browser.pages()[0];
  await page.goto(route);
  await page.getByRole('button', { name: '确认任务完成', exact: true }).click();
  expect((await state()).status).toBe('needs_confirmation');
  await page.getByRole('dialog', { name: '标记任务完成' }).getByRole('button', { name: '标记完成', exact: true }).click();
  await expect.poll(async () => (await state()).status).toBe('completed');
  const after = await state();
  expect(after.identity).toEqual(before.identity);
  expect(after.phase).toBe('confirmed');
  const writes = after.tools.filter(t => t.name === 'write');
  expect(writes).toHaveLength(1);
  expect(writes[0]).toMatchObject({ failed: false });
  const trace = prompts();
  expect(trace).toHaveLength(1);
  expect(readFileSync(result, 'utf8')).toBe(trace[0].message);
  expect(fileIdentity()).toEqual(written); // a same-content rewrite is still a side effect
  console.log(JSON.stringify({ chromium: browser.browser().version(), headed: true, closedWhileRunning: true, offlineStatus: offline.status,
    confirmed: after.phase, prompts: trace.length, identity: after.identity, writes: writes.length }));
} finally {
  await browser.close();
  await observer?.dispose();
}
