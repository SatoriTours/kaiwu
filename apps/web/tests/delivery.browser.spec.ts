import { clickInView, fillInChat, openChat } from './view-navigation';
import { test, expect, type Page, type APIRequestContext } from '@playwright/test';
import { randomUUID } from 'node:crypto';
import { resolve } from 'node:path';
import { mkdirSync } from 'node:fs';

const TOKEN='kaiwu-delivery-fixture-token-00000000';
const authHeaders={'X-Fixture-Token':TOKEN};
async function evidence(request:APIRequestContext){const r=await request.get('/__fixture/evidence',{headers:authHeaders});expect(r.ok()).toBeTruthy();return r.json()}
async function snapshot(request:APIRequestContext){const r=await request.get('/api/snapshot');expect(r.ok()).toBeTruthy();return (await r.json()).state}
async function post(request:APIRequestContext,path:string,body:any){const r=await request.post('/api/'+path,{data:body,headers:{'X-Kaiwu-Client':'web','Origin':'http://127.0.0.1:17332'}});expect(r.ok(),await r.text()).toBeTruthy();return r.json()}
async function login(page:Page){await page.goto('/');await page.getByLabel('本机访问令牌').fill(TOKEN);await clickInView(page, page.getByRole('button',{ includeHidden: true,name:'进入工作台',exact:true}));await expect(page.getByRole('button',{name:'当前项目',exact:true})).toBeVisible()}
async function configure(page:Page,manual=false){
 const info=await evidence(page.request),res=await page.request.get('/api/delivery/policy?projectId='+info.projectId);const {policy}=await res.json();
 Object.assign(policy,{enabled:true,requireAcceptance:manual,repository:{id:42,owner:'owner',name:'repo',url:'https://github.com/owner/repo.git',mainBranch:'main'},checks:[{id:'test',argv:['true'],dir:'.',timeoutSeconds:300}],taskWorkflows:[{id:1,jobs:['test']}],mainWorkflows:[{id:2,jobs:['test']}],maxRepairs:3,gitCredentialRef:'server_github_https',apiCredentialRef:'server_github_api',authorizationDigest:'fixture-explicit-scope',actor:'local-login',authorizedAt:new Date().toISOString(),revokedAt:'0001-01-01T00:00:00Z'});
 await post(page.request,'delivery/policy',{operationId:randomUUID(),expectedVersion:policy.version,policy});return info.projectId;
}
async function addTask(page:Page,request:string){
 await clickInView(page, page.locator('[data-action=new-task]'));
 const dialog=page.getByRole('dialog',{name:'创建任务卡片',exact:true});
 await dialog.locator('textarea[name=request]').fill(request);
 await clickInView(page,dialog.getByRole('button',{name:'创建',exact:true}));
 await expect(dialog).not.toBeVisible();
 const st=await snapshot(page.request);
 const task=Object.values(st.tasks).find((t:any)=>t.request===request) as any;
 expect(task,'完整需求保留且只创建一次').toBeTruthy();
 expect(Object.values(st.tasks).filter((t:any)=>t.request===request)).toHaveLength(1);
 await expect(page.locator('#chat-title')).toContainText(task.title);
 return task;
}
async function startTask(page:Page,task:any){
 await clickInView(page, page.locator('.task-card[data-taskid="'+task.id+'"]').getByRole('button',{ includeHidden: true,name:'开始开发',exact:true}));
}
async function phase(page:Page,task:any,wanted:string){
 await expect.poll(async()=> (await snapshot(page.request)).deliveries?.[task.id]?.phase,{timeout:30000}).toBe(wanted);
 return (await snapshot(page.request)).deliveries[task.id];
}
async function cleanup(page:Page){
 const st=await snapshot(page.request);
 for(const d of Object.values(st.deliveries??{}) as any[]){if(['succeeded','cancelled'].includes(d.phase))continue;await post(page.request,'delivery/control',{operationId:randomUUID(),deliveryId:d.id,action:'cancel',expectedVersion:d.version})}
 await page.request.post('/__fixture/ci',{headers:authHeaders,data:{holdMain:false}});
}

test.describe('真实 Go 服务的自动交付界面',()=>{
 test.beforeEach(async({page})=>{await login(page);await cleanup(page)});

 test('交付设置概览与向导、禁用启用、保存真实草稿重开核验及只读预检',async({page},testInfo)=>{
  await clickInView(page, page.getByRole('button',{ includeHidden: true,name:'当前项目',exact:true}));await clickInView(page, page.getByRole('menuitem',{ includeHidden: true,name:/交付设置/}));
  const dialog=page.getByRole('dialog',{name:/自动交付/});await expect(dialog).toBeVisible();

  // 1. 验证首屏：开窗即辨明“未启用 · 仅保存草稿”、暂未开放自动交付提示与禁用“启用自动交付”按钮
  await expect(dialog.locator('.delivery-policy-state')).toHaveText(/未启用.*仅保存草稿/);
  await expect(dialog).toContainText('当前版本暂未开放自动交付');
  const activateBtn = dialog.getByRole('button',{name:'启用自动交付',exact:true});
  await expect(activateBtn).toBeDisabled();
  if (process.env.KAIWU_DELIVERY_ARTIFACTS) {
    const dir = resolve(process.env.KAIWU_DELIVERY_ARTIFACTS);
    mkdirSync(dir, { recursive: true });
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.screenshot({ path: resolve(dir, 'delivery-overview-light-1440.png'), fullPage: true, animations: 'disabled' });
    await page.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
    await page.screenshot({ path: resolve(dir, 'delivery-overview-dark-1440.png'), fullPage: true, animations: 'disabled' });
    await page.evaluate(() => { document.documentElement.dataset.theme = 'light'; });
  }

  // 2. 验证概览精简：无旧四步流程图，包含简短用途说明
  await expect(dialog).toContainText('代码交付设置，不是网站部署');
  await expect(dialog.locator('.flow-steps')).toHaveCount(0);

  // 3. 验证交付方式单选切换
  const manualCard = dialog.locator('#modeCardManual');
  const autoCard = dialog.locator('#modeCardAuto');
  await clickInView(page, autoCard);
  await expect(autoCard).toHaveClass(/selected/);
  await clickInView(page, manualCard);
  await expect(manualCard).toHaveClass(/selected/);

  // 4. 打开向导调整目标仓库
  await clickInView(page, dialog.getByTestId('configure-repository'));
  await expect(dialog.getByTestId('wizard-view')).toBeVisible();
  await dialog.getByLabel('GitHub 仓库规范地址').fill('https://github.com/owner/repo.git');
  await dialog.getByLabel('目标主分支').fill('main');

  // 下一步：通过标准（验证 V3 令牌主按钮色，不使用旧 #2d453b）
  const nextBtnBg = await dialog.getByTestId('wizard-next').evaluate(el => getComputedStyle(el).backgroundColor);
  expect(nextBtnBg).not.toBe('rgb(45, 69, 59)');
  await clickInView(page, dialog.getByTestId('wizard-next'));
  await expect(dialog.getByText('本地检查命令')).toBeVisible();
  // 添加或修改本地检查
  const progInput = dialog.locator('#checkProgram_0');
  if (await progInput.count() === 0) {
    await clickInView(page, dialog.getByRole('button',{name:'+ 添加本地检查'}));
  }
  await dialog.locator('#checkProgram_0').fill('true');
  const definitions = dialog.getByLabel('保护检查定义文件（每行一个）');
  await definitions.fill('scripts/check.sh\napps/web/package.json');
  for (const width of [1440,360]) {
   await page.setViewportSize({width,height:900});
   await definitions.scrollIntoViewIfNeeded();
   await expect(definitions).toBeVisible();
   expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
   if (width === 360) {
     expect((await dialog.getByTestId('save-draft').boundingBox())!.height).toBeGreaterThanOrEqual(44);
   }
   await page.screenshot({path:testInfo.outputPath('check-definitions-'+width+'.png'),fullPage:true});
  }
  await page.setViewportSize({width:1440,height:900});
  // 如果有多余参数，清空或不添加参数
  const removeArgBtns = dialog.locator('.arg-row button');
  while (await removeArgBtns.count() > 0) {
    await clickInView(page, removeArgBtns.first());
  }

  // 下一步：失败处理与授权摘要
  await clickInView(page, dialog.getByTestId('wizard-next'));
  await expect(dialog.getByText('最大自动修复次数')).toBeVisible();
  const maxRepairsTrigger = dialog.locator('#maxRepairs');
  await clickInView(page, maxRepairsTrigger);
  await clickInView(page, dialog.locator('[role="option"]:has-text("3 次")'));
  // 验证授权风险提示包含任务/主分支推送
  await expect(dialog.locator('.auth-summary-card')).toContainText('任务分支或主分支推送均可能触发已有自动化构建或发包');
  await expect(dialog.locator('#authRepairTimes')).toHaveText('3');
  if (process.env.KAIWU_DELIVERY_ARTIFACTS) {
    const dir = resolve(process.env.KAIWU_DELIVERY_ARTIFACTS);
    mkdirSync(dir, { recursive: true });
    await page.screenshot({ path: resolve(dir, 'delivery-wizard-step3-light-1440.png'), fullPage: true });
    await page.setViewportSize({ width: 360, height: 800 });
    await page.screenshot({ path: resolve(dir, 'delivery-wizard-step3-light-360.png'), fullPage: true });
    await page.setViewportSize({ width: 1440, height: 900 });
  }

  // 完成调整返回概览
  await clickInView(page, dialog.getByTestId('wizard-finish'));
  await expect(dialog.getByTestId('wizard-view')).not.toBeVisible();
  await expect(dialog.getByTestId('overview')).toBeVisible();
  await expect(dialog.locator('#summaryRepoDetail')).toContainText('owner/repo · 主分支 main');

  // 5. 保存草稿
  await clickInView(page, dialog.getByRole('button',{ includeHidden: true,name:'保存草稿',exact:true}));
  await expect(dialog).not.toBeVisible();

  // 6. 重新打开核验草稿真实保留在 SQLite 中，验证 Go 后端读回数据规范性
  const evInfo = await evidence(page.request);
  const policyRes = await page.request.get('/api/delivery/policy?projectId=' + evInfo.projectId);
  expect(policyRes.ok()).toBeTruthy();
  const { policy: savedPolicy } = await policyRes.json();
  expect(savedPolicy).toBeDefined();
  expect(savedPolicy.enabled).toBe(false);
  expect(savedPolicy.authorizedAt).toBe('0001-01-01T00:00:00Z');
  expect(savedPolicy.checks.length).toBe(1);
  expect(savedPolicy.checks[0].argv).toEqual(['true']);
  expect(savedPolicy.checks[0].definitionPaths).toEqual(['scripts/check.sh','apps/web/package.json']);

  await clickInView(page, page.getByRole('button',{ includeHidden: true,name:'当前项目',exact:true}));
  await clickInView(page, page.getByRole('menuitem',{ includeHidden: true,name:/交付设置/}));
  const reopened=page.getByRole('dialog',{name:/自动交付/});
  await expect(reopened).toBeVisible();
  await expect(reopened.locator('#summaryRepoDetail')).toContainText('owner/repo · 主分支 main');

  // 6.1 验证清空仓库地址：清空 url/owner/name/id 但保留目标主分支
  await clickInView(page, reopened.getByTestId('configure-repository'));
  await reopened.getByLabel('GitHub 仓库规范地址').fill('');
  await clickInView(page, reopened.getByTestId('wizard-next')); // 进入 Step 2
  await expect(reopened.getByLabel('保护检查定义文件（每行一个）')).toHaveValue('scripts/check.sh\napps/web/package.json');
  await clickInView(page, reopened.getByRole('button', { includeHidden: true, name: '返回概览' })); // 返回概览，触发同步
  await expect(reopened.locator('#summaryRepoDetail')).toContainText('尚未配置 GitHub 仓库');

  // 恢复有效仓库以进行后续测试
  await clickInView(page, reopened.getByTestId('configure-repository'));
  await reopened.getByLabel('GitHub 仓库规范地址').fill('https://github.com/owner/repo.git');
  await clickInView(page, reopened.getByRole('button', { includeHidden: true, name: '返回概览' }));
  await expect(reopened.locator('#summaryRepoDetail')).toContainText('owner/repo · 主分支 main');

  // 7. 只读预检核验（明确检查的是已保存策略）
  await clickInView(page, reopened.locator('details.advanced-box summary'));
  const preflightBtn = reopened.getByRole('button',{name:'执行只读预检'});
  await expect(preflightBtn).toBeVisible();
  await clickInView(page, preflightBtn);
  await expect(reopened).toContainText(/预检/);

  // 8. 关闭弹窗
  await clickInView(page, reopened.getByRole('button',{ includeHidden: true,name:'取消'}));
  await expect(reopened).not.toBeVisible();
 });

 test('人工验收后真实推主分支；刷新和换卡不重发，保留原会话',async({page})=>{
  await configure(page,true);const task=await addTask(page,'人工验收-'+randomUUID().slice(0,6));await startTask(page,task);
  const d=await phase(page,task,'awaiting_acceptance');const before=await evidence(page.request);
  expect(before.refs).toContain(d.candidateSHA+' refs/heads/kaiwu/task-'+task.id);expect(before.refs).not.toContain(d.candidateSHA+' refs/heads/main');
  const panel=page.locator('.delivery-status-panel');await expect(panel).toContainText('待验收');
  await expect(page.locator('#chat').getByRole('button',{name:'合并到主分支',exact:true})).toHaveCount(0);
  await expect(page.locator('#chat').getByRole('button',{name:'确认完成',exact:true})).toHaveCount(0);
  await page.reload();await expect(panel).toContainText('待验收');expect((await evidence(page.request)).pushes.length).toBe(before.pushes.length);
  await clickInView(page, panel.getByRole('button',{ includeHidden: true,name:/验收.*交付|效果验收通过/}));const done=await phase(page,task,'succeeded');
  const after=await evidence(page.request);expect(after.refs).toContain(done.candidateSHA+' refs/heads/main');expect(after.pushes.length-before.pushes.length).toBe(1);
  await expect(panel).toContainText('技术交付');await expect(panel.locator('a[href^="https://github.com/owner/repo/actions/runs/"]')).not.toHaveCount(0);
 });

 for(const c of [{request:'修复一次 [fail-once]',phase:'succeeded',repairs:1},{request:'三次停止 [fail-always]',phase:'blocked',repairs:3},{request:'主 CI 修复 [main-fail]',phase:'succeeded',repairs:1}]){
  test(c.request+'：真实证据与修复预算，不伪造人工认可',async({page})=>{
   await configure(page,false);const task=await addTask(page,c.request+' '+randomUUID().slice(0,6));await startTask(page,task);const d=await phase(page,task,c.phase);expect(d.repairsUsed).toBe(c.repairs);
   await expect(page.locator('.delivery-status-panel')).toContainText(`${c.repairs}/3`);
   const st=await snapshot(page.request);expect(st.tasks[task.id].status).not.toBe('completed');
   if(c.phase==='succeeded'){expect((await evidence(page.request)).refs).toContain(d.candidateSHA+' refs/heads/main');await expect(page.locator('.delivery-status-panel')).toContainText('未人工验收')}
   else {await expect(page.locator('.task-card[data-taskid="'+task.id+'"]').locator('.task-delivery-badge')).toContainText(/受阻|需要处理/)}
  });
 }

 test('主 CI 等待隔离下一张卡片，服务器继续推进而非选择控制生命周期',async({page})=>{
  await configure(page,false);await page.request.post('/__fixture/ci',{headers:authHeaders,data:{holdMain:true}});
  const a=await addTask(page,'隔离 A '+randomUUID().slice(0,6));await startTask(page,a);await phase(page,a,'main_ci');
  const b=await addTask(page,'隔离 B '+randomUUID().slice(0,6));await startTask(page,b);await phase(page,b,'preparing_integration');
  const before=await evidence(page.request);await page.reload();await expect(page.locator('#chat-title')).toContainText(b.title);expect((await evidence(page.request)).pushes.length).toBe(before.pushes.length);
  await page.request.post('/__fixture/ci',{headers:authHeaders,data:{holdMain:false}});await phase(page,a,'succeeded');const d=await phase(page,b,'succeeded');expect((await evidence(page.request)).refs).toContain(d.candidateSHA+' refs/heads/main');
 });

 test('暂停后原会话修改候选，旧验收令牌失效',async({page})=>{
  await configure(page,true);const task=await addTask(page,'暂停重验 '+randomUUID().slice(0,6));await startTask(page,task);const old=await phase(page,task,'awaiting_acceptance');
  const panel=page.locator('.delivery-status-panel');await clickInView(page, panel.getByRole('button',{ includeHidden: true,name:'暂停',exact:true}));await phase(page,task,'paused');
  const before=await snapshot(page.request),session=before.conversations[task.conversationId].sessionId;
  await fillInChat(page, page.locator('#draft'), '补充效果 '+randomUUID().slice(0,6));await clickInView(page, page.locator('#send'));
  await expect.poll(async()=> (await snapshot(page.request)).conversations[task.conversationId].runState).toBe('idle');
  await clickInView(page, panel.getByRole('button',{ includeHidden: true,name:/恢复|继续交付/}));const fresh=await phase(page,task,'awaiting_acceptance');expect(fresh.candidateSHA).not.toBe(old.candidateSHA);
  const r=await page.request.post('/api/delivery/accept',{data:{operationId:randomUUID(),deliveryId:fresh.id,token:old.acceptanceToken,expectedVersion:fresh.version},headers:{'X-Kaiwu-Client':'web',Origin:'http://127.0.0.1:17332'}});expect(r.status()).toBe(409);expect((await snapshot(page.request)).conversations[task.conversationId].sessionId).toBe(session);
 });

 test('验收回执丢失后重连只读核查，不重发副作用',async({page})=>{
  const calls:any[]=[];let drop=false;
  await page.routeWebSocket('**/api/socket',client=>{const server=client.connectToServer(),methods=new Map<string,string>();client.onMessage(raw=>{const v=JSON.parse(String(raw));calls.push(v);methods.set(v.id,v.method);server.send(raw)});server.onMessage(raw=>{const v=JSON.parse(String(raw));if(v.type==='reply'&&methods.get(v.id)==='delivery/accept'&&drop){drop=false;void client.close({code:1012,reason:'lost receipt'});return}client.send(raw)})});
  await page.reload();await openChat(page);
  await expect(page.locator('#chat-title')).toBeVisible();await configure(page,true);const task=await addTask(page,'丢回执 '+randomUUID().slice(0,6));await startTask(page,task);await phase(page,task,'awaiting_acceptance');const before=await evidence(page.request);
  drop=true;await clickInView(page, page.locator('.delivery-status-panel').getByRole('button',{ includeHidden: true,name:/验收.*交付|效果验收通过/}));await phase(page,task,'succeeded');
  const accepted=calls.find(c=>c.method==='delivery/accept');await expect.poll(()=>calls.some(c=>c.method==='operations/'+accepted.body.operationId)).toBe(true);
  await page.reload();await expect(page.locator('.delivery-status-panel')).toContainText('技术交付');
  expect(calls.filter(c=>c.method==='delivery/accept')).toHaveLength(1);expect((await evidence(page.request)).pushes.length-before.pushes.length).toBe(1);
 });

 test('较早交付步骤按真实分页加载且不重复摘要',async({page})=>{
  await configure(page,true);const task=await addTask(page,'完整历史 '+randomUUID().slice(0,6));await startTask(page,task);await phase(page,task,'awaiting_acceptance');
  for(let i=0;i<25;i++){const d=(await snapshot(page.request)).deliveries[task.id];await post(page.request,'delivery/control',{operationId:randomUUID(),deliveryId:d.id,action:'extend_budget',expectedVersion:d.version})}
  const d=(await snapshot(page.request)).deliveries[task.id];expect(d.steps).toHaveLength(20);
  const all=await post(page.request,'delivery/steps',{deliveryId:d.id,after:0,limit:100});expect(all.items.length).toBeGreaterThan(20);
  const history=page.locator('.delivery-steps-history');await clickInView(page, history.locator('summary'));await expect(history.getByRole('button').first()).toBeVisible();await clickInView(page, history.getByRole('button', { includeHidden: true }).first());await expect(history.locator('li')).toHaveCount(all.items.length);
 });

 test('1440/768/360px 紧凑状态与详情收起、键盘菜单、下一轮模型',async({page})=>{
  await configure(page,true);
  // 已启用策略打开设置弹窗应一眼辨明“已启用 · 只读”，且禁用保存草稿与启用按钮
  await clickInView(page, page.getByRole('button',{ includeHidden: true,name:'当前项目',exact:true}));
  await clickInView(page, page.getByRole('menuitem',{ includeHidden: true,name:/交付设置/}));
  const roDialog=page.getByRole('dialog',{name:/自动交付/});
  await expect(roDialog.locator('.delivery-policy-state')).toHaveText(/已启用.*只读/);
  await expect(roDialog.getByTestId('save-draft')).toBeDisabled();
  await expect(roDialog.getByTestId('activate-delivery')).toBeDisabled();
  await clickInView(page, roDialog.getByRole('button',{ includeHidden: true,name:'取消'}));
  await expect(roDialog).not.toBeVisible();
  const task=await addTask(page,'响应式验收 '+randomUUID().slice(0,6));await startTask(page,task);await phase(page,task,'awaiting_acceptance');
  for(const width of [1440,768,360]){
   await page.setViewportSize({width,height:900});
   if(width<1024 && !await page.locator('#chat').isVisible())await clickInView(page, page.locator('.task-card[data-taskid="'+task.id+'"]'));
   await expect(page.locator('.delivery-status-panel')).toBeVisible();expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
   expect(await page.locator('.delivery-status-panel details[open]').count()).toBe(0);
   if((width===1440||width===360)&&process.env.KAIWU_DELIVERY_ARTIFACTS){const dir=resolve(process.env.KAIWU_DELIVERY_ARTIFACTS);mkdirSync(dir,{recursive:true});await page.screenshot({path:resolve(dir,width===1440?'automated-delivery-desktop.png':'automated-delivery-mobile.png'),fullPage:true})}
  }
  await page.setViewportSize({width:1440,height:900});await clickInView(page, page.getByRole('button',{ includeHidden: true,name:'选择会话模型',exact:true}));
  const dialog=page.locator('dialog:not(.chat-drawer)[open]');
  await clickInView(page, dialog.getByLabel('提供商',{exact:true}));
  await clickInView(page, dialog.locator('[role="option"]:has-text("fixture")'));
  await clickInView(page, dialog.getByLabel('模型',{exact:true}));
  await clickInView(page, dialog.locator('[role="option"]:has-text("another-test")'));
  await clickInView(page, dialog.getByRole('button',{ includeHidden: true,name:/下一轮使用/}));
  await expect(page.getByRole('button',{name:'选择会话模型',exact:true})).toContainText('待生效');const st=await snapshot(page.request);expect(st.conversations[task.conversationId].pendingProfile.model).toBe('another-test');expect(st.profile.model).toBe('isolated-test');
 });
});
