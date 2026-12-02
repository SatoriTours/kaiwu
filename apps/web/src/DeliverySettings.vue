<script setup lang="ts">
import { ref, computed, watch, onMounted } from 'vue';
import { api } from './api.ts';
import type { Project, ProjectDeliveryPolicy, PreflightReport } from './types.ts';
import { defaultPolicyDraft, validatePolicyDraft, isZeroTime, type PolicyDraft } from './delivery.ts';
import { createOperationID } from './workbench.ts';
import {
  parseArgsString,
  formatArgsString,
  checksToUI,
  uiToChecks,
  generateNextCheckId,
  parseGitHubRepo,
  isEquivalentRepo,
  formatDurationSeconds,
  classifyDeliveryPolicyResponse,
  type CheckItemUI,
} from './delivery-settings.ts';
import CustomSelect from './CustomSelect.vue';

const props = defineProps<{
  project: Project;
  saving: boolean;
  error: string;
}>();

const emit = defineEmits<{
  close: [];
  save: [draft: PolicyDraft, operationId: string];
}>();

const dialog = ref<HTMLDialogElement>();
type PolicyLoadStatus = 'loading' | 'error' | 'unknown' | 'draft' | 'enabled_readonly';
const policyStatus = ref<PolicyLoadStatus>('loading');
const loading = computed(() => policyStatus.value === 'loading');
const loadError = ref('');
const preflightLoading = ref(false);
const preflightReport = ref<PreflightReport | null>(null);
const localError = ref('');

// 视图控制：0 为概览，1 为向导第1步（目标仓库），2 为向导第2步（通过标准），3 为向导第3步（失败处理与授权）
const activeStep = ref<number>(0);

// 策略是否已启用（保护只读模式）与是否允许草稿编辑
const isExistingEnabled = computed(() => policyStatus.value === 'enabled_readonly');
const canEditDraft = computed(() => policyStatus.value === 'draft');
const isBlockedReadState = computed(() => policyStatus.value === 'error' || policyStatus.value === 'unknown');

// Policy draft state (即使保存失败，用户输入仍然保留)
const draft = ref<PolicyDraft>(defaultPolicyDraft(props.project.id));

// 加载时记录的原始仓库信息（用于规范等价比对，判定是否保留原 ID）
const loadedRepo = ref<{ id: number; url: string; owner: string; name: string }>({
  id: 0,
  url: '',
  owner: '',
  name: '',
});

// 本地检查逐项 UI 模型
const checkItems = ref<CheckItemUI[]>([]);

// GitHub 仓库输入缓存（用于向导实时输入）
const repoUrlInput = ref('');
const mainBranchInput = ref(props.project.mainBranchOverride || props.project.defaultBranch || 'main');

// 交付方式：'manual' (人工先看效果再合并) 或 'auto' (直接自动合并)
const deliveryMode = computed({
  get: () => (draft.value.requireAcceptance ? 'manual' : 'auto'),
  set: (v: 'manual' | 'auto') => {
    draft.value.requireAcceptance = (v === 'manual');
  },
});

// 解析出的仓库 owner / name
const parsedRepo = computed(() => {
  return parseGitHubRepo(repoUrlInput.value);
});

// 概览摘要展示（以当前输入优先，若清空则显示未配置）
const summaryRepoText = computed(() => {
  const url = repoUrlInput.value.trim();
  const branch = mainBranchInput.value.trim() || props.project.mainBranchOverride || props.project.defaultBranch || 'main';
  if (!url) {
    return '尚未配置 GitHub 仓库';
  }
  const parsed = parsedRepo.value;
  if (!parsed.owner && !parsed.name) {
    return `仓库地址未识别 · 主分支 ${branch}`;
  }
  return `${parsed.owner}/${parsed.name} · 主分支 ${branch}`;
});

const summaryChecksText = computed(() => {
  const checks = checkItems.value.filter((c) => c.program.trim() !== '');
  let localPart = '未配置本地检查';
  if (checks.length > 0) {
    const first = checks[0];
    const fullCmd = [first.program, ...first.args].join(' ');
    localPart = `本地：${fullCmd}${checks.length > 1 ? ` 等 ${checks.length} 项` : ''}`;
  }
  const taskWfCount = draft.value.taskWorkflows?.length ?? 0;
  const mainWfCount = draft.value.mainWorkflows?.length ?? 0;
  let ciPart = 'CI：未配置 Actions';
  if (taskWfCount > 0 || mainWfCount > 0) {
    const wfParts: string[] = [];
    if (taskWfCount > 0) wfParts.push(`任务分支 ${taskWfCount} 项`);
    if (mainWfCount > 0) wfParts.push(`主分支 ${mainWfCount} 项`);
    ciPart = `CI：${wfParts.join(' · ')}`;
  }
  return `${localPart} · ${ciPart}`;
});

const summaryRepairsText = computed(() => {
  const maxRepairs = draft.value.maxRepairs > 0 ? draft.value.maxRepairs : 3;
  return `最多自动修复 ${maxRepairs} 次 · 任务活跃超时 ${formatDurationSeconds(draft.value.activeSeconds)}`;
});

const policyState = computed(() => {
  if (policyStatus.value === 'loading') return { kind: 'loading', label: '加载中' };
  if (policyStatus.value === 'error') return { kind: 'error', label: '读取失败' };
  if (policyStatus.value === 'unknown') return { kind: 'unknown', label: '状态未知 · 已保护' };
  if (policyStatus.value === 'enabled_readonly') return { kind: 'enabled_readonly', label: '已启用 · 只读' };
  return { kind: 'draft_only', label: '未启用 · 仅保存草稿' };
});

const allowCreateMainText = computed(() =>
  draft.value.allowCreateMain
    ? '是 (允许自动创建远程主分支)'
    : '否 (默认保护已有主分支，不自动新建)'
);

const credentialSummaryText = computed(() => {
  const refs = [draft.value.gitCredentialRef, draft.value.apiCredentialRef].filter(Boolean);
  return refs.length ? `服务端受控凭据（${refs.join(' / ')}）` : '服务端受控凭据 (未检查)';
});

const authorizationSummaryText = computed(() => {
  if (draft.value.authorizedAt && !isZeroTime(draft.value.authorizedAt)) {
    const parsed = new Date(draft.value.authorizedAt);
    const time = Number.isNaN(parsed.getTime()) ? '' : parsed.toLocaleString();
    const digest = draft.value.authorizationDigest ? draft.value.authorizationDigest.slice(0, 12) : '';
    const detail = [time, digest].filter(Boolean).join(' · ');
    return detail ? `已授权快照（${detail}）` : '已授权快照';
  }
  return '未授权（仅草稿，不会触发推送或 worker）';
});

const footerHintText = computed(() => {
  if (isExistingEnabled.value) return '已启用策略仅供只读查阅，不会改写配置或启动交付';
  if (canEditDraft.value) return '草稿只保存设置，不会启动交付';
  return '策略状态未确认，已禁用编辑与草稿保存';
});

async function loadPolicy() {
  const currentProjectId = props.project.id;
  policyStatus.value = 'loading';
  loadError.value = '';
  localError.value = '';
  activeStep.value = 0;
  try {
    const res = await api<{ policy?: ProjectDeliveryPolicy }>('delivery/policy?projectId=' + encodeURIComponent(currentProjectId));
    if (props.project.id !== currentProjectId) return;
    const classified = classifyDeliveryPolicyResponse(res);
    if (classified.status === 'unknown') {
      policyStatus.value = 'unknown';
      loadError.value = classified.reason;
      return;
    }

    const p = classified.policy;
    const isRevoked = !!p.revokedAt && !isZeroTime(p.revokedAt);
    const hasValidAuth = !!p.authorizedAt && !isZeroTime(p.authorizedAt);
    policyStatus.value = classified.status;
    draft.value = {
      projectId: p.projectId || currentProjectId,
      version: typeof p.version === 'number' ? p.version : 0,
      enabled: p.enabled === true,
      authorized: false, // 无论是新开还是重新配置，启用/修改授权 scope 必须真实显式确认勾选
      requireAcceptance: p.requireAcceptance !== false,
      allowCreateMain: p.allowCreateMain === true,
      repository: {
        id: p.repository?.id || 0,
        owner: p.repository?.owner || '',
        name: p.repository?.name || '',
        url: p.repository?.url || '',
        mainBranch: p.repository?.mainBranch || props.project.mainBranchOverride || props.project.defaultBranch || 'main',
      },
      checks: Array.isArray(p.checks) ? p.checks : [],
      taskWorkflows: Array.isArray(p.taskWorkflows) ? p.taskWorkflows : [],
      mainWorkflows: Array.isArray(p.mainWorkflows) ? p.mainWorkflows : [],
      maxRepairs: typeof p.maxRepairs === 'number' && p.maxRepairs > 0 ? p.maxRepairs : 3,
      activeSeconds: typeof p.activeSeconds === 'number' && p.activeSeconds > 0 ? p.activeSeconds : 3600,
      triggerSeconds: typeof p.triggerSeconds === 'number' && p.triggerSeconds > 0 ? p.triggerSeconds : 300,
      ciSeconds: typeof p.ciSeconds === 'number' && p.ciSeconds > 0 ? p.ciSeconds : 1800,
      gitCredentialRef: p.gitCredentialRef || 'server_github_https',
      apiCredentialRef: p.apiCredentialRef || 'server_github_api',
      authorizationDigest: p.authorizationDigest || '',
      actor: p.actor || 'kaiwu_web',
      authorizedAt: hasValidAuth ? p.authorizedAt : '',
      revokedAt: isRevoked ? p.revokedAt : undefined,
    };

    loadedRepo.value = {
      id: p.repository?.id || 0,
      url: p.repository?.url || '',
      owner: p.repository?.owner || '',
      name: p.repository?.name || '',
    };

    repoUrlInput.value = p.repository?.url || '';
    mainBranchInput.value = p.repository?.mainBranch || props.project.mainBranchOverride || props.project.defaultBranch || 'main';
    checkItems.value = checksToUI(p.checks);
  } catch (e) {
    if (props.project.id === currentProjectId) {
      policyStatus.value = 'error';
      loadError.value = e instanceof Error ? e.message : '加载交付配置失败';
    }
  }
}

async function runPreflight() {
  const currentProjectId = props.project.id;
  preflightLoading.value = true;
  preflightReport.value = null;
  localError.value = '';
  try {
    const rep = await api<any>('delivery/preflight', {
      projectId: currentProjectId,
    });
    if (props.project.id !== currentProjectId) return;
    preflightReport.value = {
      ready: rep.ready ?? rep.Ready ?? false,
      fingerprint: rep.fingerprint ?? rep.Fingerprint ?? '',
      blockers: rep.blockers ?? rep.Blockers ?? [],
    };
  } catch (e) {
    if (props.project.id === currentProjectId) {
      localError.value = e instanceof Error ? e.message : '只读预检失败';
    }
  } finally {
    if (props.project.id === currentProjectId) {
      preflightLoading.value = false;
    }
  }
}

function openWizard(step: number) {
  if (!canEditDraft.value) return;
  activeStep.value = step;
  localError.value = '';
}

function exitWizard() {
  syncWizardStepToDraft();
  activeStep.value = 0;
  localError.value = '';
}

function addCheck() {
  const nextId = generateNextCheckId(checkItems.value);
  checkItems.value.push({
    id: nextId,
    program: '',
    args: [],
    dir: '.',
    timeoutSeconds: 300,
  });
}

function removeCheck(idx: number) {
  checkItems.value.splice(idx, 1);
}

function addArg(check: CheckItemUI) {
  check.args.push('');
}

function removeArg(check: CheckItemUI, argIdx: number) {
  check.args.splice(argIdx, 1);
}

function syncWizardStepToDraft() {
  const rawUrl = repoUrlInput.value.trim();
  const targetBranch = mainBranchInput.value.trim() || props.project.mainBranchOverride || props.project.defaultBranch || 'main';

  if (!rawUrl) {
    // 仓库地址清空：真正清空 url, owner, name, id，保留目标主分支
    draft.value.repository.url = '';
    draft.value.repository.owner = '';
    draft.value.repository.name = '';
    draft.value.repository.id = 0;
    draft.value.repository.mainBranch = targetBranch;
  } else {
    draft.value.repository.url = rawUrl;
    const parsed = parseGitHubRepo(rawUrl);
    draft.value.repository.owner = parsed.owner || '';
    draft.value.repository.name = parsed.name || '';
    draft.value.repository.mainBranch = targetBranch;

    // 检查是否与原加载仓库等价（https 带/不带 .git，或者对应 SSH）
    if (loadedRepo.value.id > 0 && isEquivalentRepo(rawUrl, loadedRepo.value.url)) {
      draft.value.repository.id = loadedRepo.value.id;
    } else {
      // 仓库身份变更：清零旧 ID
      draft.value.repository.id = 0;
    }
  }

  // 同步 Step 2 检查项
  draft.value.checks = uiToChecks(checkItems.value);
}

function handleSaveDraft() {
  localError.value = '';

  if (!canEditDraft.value) {
    localError.value = isExistingEnabled.value
      ? '当前版本不支持在线直接修改已启用的交付策略；请先在服务端或联系管理员重置'
      : '交付策略状态未知或尚未成功加载，已按保护模式禁止保存草稿';
    return;
  }

  syncWizardStepToDraft();

  // 严格确保草稿为未启用、未授权状态
  draft.value.enabled = false;
  draft.value.authorized = false;

  const valErr = validatePolicyDraft(draft.value);
  if (valErr) {
    localError.value = valErr;
    return;
  }

  const opId = createOperationID();
  emit('save', draft.value, opId);
}

watch(() => props.project.id, () => {
  void loadPolicy();
});

onMounted(() => {
  dialog.value?.showModal();
  void loadPolicy();
});
</script>

<template>
  <dialog
    ref="dialog"
    class="delivery-modal-dialog"
    aria-labelledby="modalTitle"
    data-testid="delivery-design-dialog"
    @cancel.prevent="!saving && emit('close')"
  >
    <div class="delivery-modal">

      <!-- 固定顶部 Header -->
      <div class="modal-header">
        <div class="title-group">
          <h2 id="modalTitle">自动交付</h2>
          <span class="project-badge">{{ project.name }} · 交付设置</span>
          <span class="delivery-policy-state" :data-policy-state="policyState.kind">
            <span class="policy-state-dot" aria-hidden="true"></span>{{ policyState.label }}
          </span>
        </div>
        <button
          type="button"
          class="btn-close"
          :disabled="saving"
          @click="emit('close')"
          aria-label="关闭面板"
          title="关闭"
        >
          &times;
        </button>
      </div>

      <!-- 单一滚动 Body -->
      <div class="modal-body">

        <div v-if="loading" class="entry"><p>正在加载交付设置…</p></div>
        <div v-else-if="isBlockedReadState" class="error-box policy-blocked-box" role="alert">
          <div class="policy-blocked-copy">
            <strong>{{ policyStatus === 'unknown' ? '无法确认交付策略状态（已保护）' : '读取交付配置失败' }}</strong>
            <p>{{ loadError }}</p>
          </div>
          <button type="button" class="btn-secondary btn-sm" @click="loadPolicy">重试读取</button>
        </div>

        <!-- ================= 概览视图 (Overview) ================= -->
        <div v-else-if="activeStep === 0" class="overview-view" data-testid="overview">

          <!-- 简短用途说明（无四步流程图） -->
          <section class="purpose-box" aria-label="用途说明">
            <p class="purpose-lead">开发完成后，自动运行检查、推送至 GitHub 并由独立 CI 验证，按需合并入主分支。</p>
            <p class="purpose-note">这是代码交付设置，不是网站部署。</p>
          </section>

          <!-- 版本开放状态通知条（仅未启用草稿模式显示） -->
          <div v-if="canEditDraft" class="notice-banner" role="status">
            <span class="notice-icon">
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <circle cx="12" cy="12" r="10"></circle>
                <line x1="12" y1="8" x2="12" y2="12"></line>
                <line x1="12" y1="16" x2="12.01" y2="16"></line>
              </svg>
            </span>
            <span>当前版本暂未开放自动交付。可先保存配置草稿，项目仍可正常开发。</span>
          </div>

          <!-- 已启用只读警告 -->
          <div v-if="isExistingEnabled" class="alert-banner" role="alert">
            <span>本项目已在服务端启用自动交付。当前界面暂不支持直接改写已启用策略，以下完整配置仅供只读查阅。</span>
          </div>

          <!-- 常用：交付方式两项单选 -->
          <section aria-labelledby="deliveryModeTitle">
            <div id="deliveryModeTitle" class="section-title">
              <span>交付方式</span>
            </div>
            <div class="delivery-mode-group" role="radiogroup" aria-labelledby="deliveryModeTitle">
              <label
                class="mode-card"
                :class="{ selected: deliveryMode === 'manual' }"
                id="modeCardManual"
              >
                <input
                  type="radio"
                  name="deliveryMode"
                  value="manual"
                  v-model="deliveryMode"
                  :disabled="saving || isExistingEnabled"
                  class="mode-radio"
                />
                <div class="mode-content">
                  <div class="mode-headline">
                    <span>我先查看效果，再合并</span>
                    <span class="badge-recommend">推荐</span>
                  </div>
                  <div class="mode-desc">任务与 CI 检查通过后，由你在工作台中点击验收确认，再触发主分支合并与推送。</div>
                </div>
              </label>

              <label
                class="mode-card"
                :class="{ selected: deliveryMode === 'auto' }"
                id="modeCardAuto"
              >
                <input
                  type="radio"
                  name="deliveryMode"
                  value="auto"
                  v-model="deliveryMode"
                  :disabled="saving || isExistingEnabled"
                  class="mode-radio"
                />
                <div class="mode-content">
                  <div class="mode-headline">
                    <span>检查通过后直接合并</span>
                  </div>
                  <div class="mode-desc">所有本地与远程 CI 检查绿色通过后自动推入主分支；注：自动合并跳过人工点击，不代表已进行人工视觉验收。</div>
                </div>
              </label>
            </div>
          </section>

          <!-- 交付设置三行摘要 -->
          <section aria-labelledby="checklistTitle">
            <div id="checklistTitle" class="section-title">
              <span>交付设置</span>
              <span class="section-subtitle">{{ isExistingEnabled ? '已启用策略不可编辑，可在下方展开完整只读明细' : '点击右侧“调整”可分步修改' }}</span>
            </div>
            <div class="checklist-card">
              <!-- 目标仓库行 -->
              <div class="check-row">
                <div class="check-left">
                  <div class="check-icon-box">
                    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                      <path d="M9 19c-5 1.5-5-2.5-7-3m14 6v-3.87a3.37 3.37 0 0 0-.94-2.61c3.14-.35 6.44-1.54 6.44-7A5.44 5.44 0 0 0 20 4.77 5.07 5.07 0 0 0 19.91 1S18.73.65 16 2.48a13.38 13.38 0 0 0-7 0C6.27.65 5.09 1 5.09 1A5.07 5.07 0 0 0 5 4.77a5.44 5.44 0 0 0-1.5 3.78c0 5.42 3.3 6.61 6.44 7A3.37 3.37 0 0 0 9 18.13V22"></path>
                    </svg>
                  </div>
                  <div class="check-info">
                    <div class="check-title">
                      <span>目标仓库</span>
                    </div>
                    <div class="check-detail" id="summaryRepoDetail">{{ summaryRepoText }}</div>
                  </div>
                </div>
                <button
                  type="button"
                  class="btn-text"
                  :disabled="isExistingEnabled"
                  @click="openWizard(1)"
                  data-testid="configure-repository"
                >
                  调整
                </button>
              </div>

              <!-- 通过标准行 -->
              <div class="check-row">
                <div class="check-left">
                  <div class="check-icon-box">
                    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                      <polyline points="9 11 12 14 22 4"></polyline>
                      <path d="M21 12v7a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h11"></path>
                    </svg>
                  </div>
                  <div class="check-info">
                    <div class="check-title">
                      <span>通过标准</span>
                    </div>
                    <div class="check-detail" id="summaryCheckDetail">{{ summaryChecksText }}</div>
                  </div>
                </div>
                <button
                  type="button"
                  class="btn-text"
                  :disabled="isExistingEnabled"
                  @click="openWizard(2)"
                  data-testid="configure-checks"
                >
                  配置
                </button>
              </div>

              <!-- 失败处理行 -->
              <div class="check-row">
                <div class="check-left">
                  <div class="check-icon-box">
                    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                      <path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z"></path>
                    </svg>
                  </div>
                  <div class="check-info">
                    <div class="check-title">失败处理</div>
                    <div class="check-detail" id="summaryRepairDetail">{{ summaryRepairsText }}</div>
                  </div>
                </div>
                <button
                  type="button"
                  class="btn-text"
                  :disabled="isExistingEnabled"
                  @click="openWizard(3)"
                  data-testid="configure-repair"
                >
                  调整
                </button>
              </div>
            </div>
          </section>

          <!-- 高级设置折叠 (默认收起，展开后呈现完整只读参数与预检) -->
          <details class="advanced-box">
            <summary>
              <span>高级技术参数与只读预检 (非必需)</span>
              <span class="collapse-icon">▼ 展开</span>
            </summary>
            <div class="advanced-content">
              <div class="adv-grid">
                <div class="adv-item">
                  <label>允许自动创建远程主分支</label>
                  <div class="adv-val">{{ allowCreateMainText }}</div>
                </div>
                <div class="adv-item">
                  <label>任务活跃超时</label>
                  <div class="adv-val">{{ formatDurationSeconds(draft.activeSeconds) }}</div>
                </div>
                <div class="adv-item">
                  <label>CI 触发等待超时</label>
                  <div class="adv-val">{{ formatDurationSeconds(draft.triggerSeconds) }}</div>
                </div>
                <div class="adv-item">
                  <label>CI 排队与运行最长等待</label>
                  <div class="adv-val">{{ formatDurationSeconds(draft.ciSeconds) }}</div>
                </div>
                <div class="adv-item">
                  <label>GitHub 凭据绑定状态</label>
                  <div class="adv-val">{{ credentialSummaryText }}</div>
                </div>
                <div class="adv-item adv-item-full">
                  <label>授权快照边界</label>
                  <div class="adv-val">{{ authorizationSummaryText }}</div>
                </div>

                <!-- 完整本地检查只读明细 -->
                <div class="adv-item adv-item-full">
                  <label>本地检查明细</label>
                  <ul v-if="draft.checks.length" class="readonly-detail-list">
                    <li v-for="(chk, idx) in draft.checks" :key="chk.id || idx" class="readonly-detail-item">
                      <div class="readonly-detail-head">
                        <strong>{{ chk.id || `check-${idx + 1}` }}</strong>
                        <code>{{ [chk.argv?.[0], ...((chk.argv ?? []).slice(1))].filter(Boolean).join(' ') }}</code>
                      </div>
                      <div class="readonly-detail-meta">
                        <span>目录：<code>{{ chk.dir || '.' }}</code></span>
                        <span>超时：{{ formatDurationSeconds(chk.timeoutSeconds) }}</span>
                        <span v-if="chk.definitionPaths?.length">保护定义：<code>{{ chk.definitionPaths.join(', ') }}</code></span>
                      </div>
                    </li>
                  </ul>
                  <div v-else class="adv-val">未配置本地检查</div>
                </div>

                <!-- 任务分支 Workflow 明细 -->
                <div class="adv-item">
                  <label>任务分支 Workflow</label>
                  <ul v-if="draft.taskWorkflows.length" class="readonly-detail-list">
                    <li v-for="(wf, idx) in draft.taskWorkflows" :key="wf.id + '-' + idx" class="readonly-detail-item">
                      <code>Workflow #{{ wf.id }}</code>
                      <span v-if="wf.jobs?.length" class="readonly-wf-jobs">jobs: {{ wf.jobs.join(', ') }}</span>
                    </li>
                  </ul>
                  <div v-else class="adv-val">未配置</div>
                </div>

                <!-- 主分支 Workflow 明细 -->
                <div class="adv-item">
                  <label>主分支 Workflow</label>
                  <ul v-if="draft.mainWorkflows.length" class="readonly-detail-list">
                    <li v-for="(wf, idx) in draft.mainWorkflows" :key="wf.id + '-' + idx" class="readonly-detail-item">
                      <code>Workflow #{{ wf.id }}</code>
                      <span v-if="wf.jobs?.length" class="readonly-wf-jobs">jobs: {{ wf.jobs.join(', ') }}</span>
                    </li>
                  </ul>
                  <div v-else class="adv-val">未配置</div>
                </div>
              </div>

              <!-- 只读预检区域 -->
              <div class="preflight-section">
                <div class="preflight-header">
                  <div>
                    <strong>只读预检</strong>
                    <span class="preflight-tip">（核对已保存至后端的交付配置，不验证当前未保存草稿）</span>
                  </div>
                  <button
                    type="button"
                    class="btn-secondary btn-sm"
                    :disabled="preflightLoading || saving"
                    @click="runPreflight"
                  >
                    {{ preflightLoading ? '预检核查中…' : '执行只读预检' }}
                  </button>
                </div>
                <div v-if="preflightReport" class="preflight-box">
                  <p :class="preflightReport.ready ? 'ready' : 'blocked'">
                    {{ preflightReport.ready ? '✓ 预检通过，已保存策略具备自动交付就绪状态' : '✕ 预检发现阻碍，请核查已保存配置：' }}
                  </p>
                  <ul v-if="preflightReport.blockers && preflightReport.blockers.length" class="blockers-list">
                    <li v-for="(b, i) in preflightReport.blockers" :key="i">{{ b }}</li>
                  </ul>
                </div>
              </div>

            </div>
          </details>

        </div>

        <!-- ================= 3步配置向导 (Wizard) ================= -->
        <div v-else class="wizard-view" data-testid="wizard-view">

          <!-- 向导导航头 -->
          <div class="wizard-nav">
            <div class="wizard-steps-indicator">
              <div class="wstep" :class="{ current: activeStep === 1, done: activeStep > 1 }">
                <span class="wstep-num">1</span>
                <span class="wstep-title">目标仓库</span>
              </div>
              <span class="wstep-sep">/</span>
              <div class="wstep" :class="{ current: activeStep === 2, done: activeStep > 2 }">
                <span class="wstep-num">2</span>
                <span class="wstep-title">通过标准</span>
              </div>
              <span class="wstep-sep">/</span>
              <div class="wstep" :class="{ current: activeStep === 3 }">
                <span class="wstep-num">3</span>
                <span class="wstep-title">失败处理</span>
              </div>
            </div>
            <button type="button" class="btn-text" @click="exitWizard">返回概览</button>
          </div>

          <!-- Step 1: 目标仓库 -->
          <div v-if="activeStep === 1" class="wizard-panel">
            <div class="form-group">
              <label for="repoUrlInput">
                <span>GitHub 仓库规范地址</span>
                <span class="hint">例如 https://github.com/owner/repo.git</span>
              </label>
              <input
                id="repoUrlInput"
                type="text"
                v-model="repoUrlInput"
                placeholder="https://github.com/owner/repo.git"
              />
              <div class="form-tip">提示：仅支持受信任的公共或自有 GitHub 规范地址，禁止附带任何账号密码令牌。</div>
            </div>

            <div class="parsed-repo-box">
              <div class="parsed-repo-row">
                <span>解析 Owner:</span>
                <span class="parsed-repo-val">{{ parsedRepo.owner || '—' }}</span>
              </div>
              <div class="parsed-repo-row">
                <span>解析 Name:</span>
                <span class="parsed-repo-val">{{ parsedRepo.name || '—' }}</span>
              </div>
            </div>

            <div class="form-group">
              <label for="branchOverride">
                <span>目标主分支</span>
                <span class="hint">当前项目默认分支为 {{ project.mainBranchOverride || project.defaultBranch || 'main' }}</span>
              </label>
              <input
                id="branchOverride"
                type="text"
                v-model="mainBranchInput"
                placeholder="例如 main"
              />
            </div>

            <div class="wizard-actions">
              <span></span>
              <button
                type="button"
                class="btn-primary"
                @click="openWizard(2)"
                data-testid="wizard-next"
              >
                下一步：配置通过标准 →
              </button>
            </div>
          </div>

          <!-- Step 2: 通过标准 -->
          <div v-if="activeStep === 2" class="wizard-panel">
            <div class="form-group">
              <div class="row between items-center">
                <label>
                  <span>本地检查命令 (argv 数组逐项安全传参，不使用 shell 拼接)</span>
                </label>
                <button type="button" class="btn-secondary btn-sm" @click="addCheck">+ 添加本地检查</button>
              </div>

              <div v-if="checkItems.length === 0" class="empty-hint">
                尚未配置任何本地检查。若启用自动交付至少需要配置 1 项。
              </div>

              <div v-for="(check, idx) in checkItems" :key="check.id" class="check-edit-card">
                <div class="check-edit-header">
                  <strong>检查项 #{{ idx + 1 }} ({{ check.id }})</strong>
                  <button type="button" class="btn-danger-text" @click="removeCheck(idx)">删除</button>
                </div>
                <div class="check-edit-fields">
                  <div class="form-group">
                    <label :for="'checkProgram_' + idx">程序/可执行文件</label>
                    <input
                      :id="'checkProgram_' + idx"
                      type="text"
                      v-model="check.program"
                      placeholder="例如 go 或 npm"
                    />
                  </div>

                  <div class="form-group">
                    <label :for="'checkDefinitions_' + idx">保护检查定义文件（每行一个）</label>
                    <textarea
                      :id="'checkDefinitions_' + idx"
                      v-model="check.definitionPathsText"
                      rows="3"
                      placeholder="scripts/check.sh&#10;apps/web/package.json"
                    ></textarea>
                    <span class="hint">相对项目根目录，不是命令工作目录。请列出脚本及间接配置依赖；仅支持主分支已跟踪的普通文件，内容或权限变化会停止交付。.github 始终保护；留空不额外保护本地定义，也不会自动分析命令依赖。</span>
                  </div>

                  <!-- 逐项编辑参数 -->
                  <div class="args-section">
                    <div class="args-header">
                      <span class="args-label">命令参数 (逐项输入，支持任意空格/引号/制表符)</span>
                      <button type="button" class="btn-text btn-sm" @click="addArg(check)">+ 添加参数</button>
                    </div>

                    <div v-if="check.args.length === 0" class="args-empty">
                      无附加参数（仅执行该程序）
                    </div>

                    <div v-for="(arg, aIdx) in check.args" :key="aIdx" class="arg-row">
                      <span class="arg-idx">[{{ aIdx + 1 }}]</span>
                      <input
                        :id="'checkArg_' + idx + '_' + aIdx"
                        type="text"
                        v-model="check.args[aIdx]"
                        class="arg-input"
                        placeholder="例如 test、./... 或带空格/引号内容"
                      />
                      <button
                        type="button"
                        class="btn-danger-text btn-sm"
                        @click="removeArg(check, aIdx)"
                        title="删除该参数"
                      >
                        ✕
                      </button>
                    </div>
                  </div>
                </div>
              </div>
            </div>

            <div class="form-group">
              <label>
                <span>远程 GitHub Actions Workflow</span>
                <span class="hint">当前服务器元数据发现能力尚未开放，无法在线枚举 actions/workflows；已有配置将完整保留。</span>
              </label>
              <div class="notice-box-subtle">
                <p>暂无法在线自动获取云端 workflow 列表。现有任务将保留后端已存储的关联校验。</p>
              </div>
            </div>

            <div class="wizard-actions">
              <button
                type="button"
                class="btn-secondary"
                @click="openWizard(1)"
                data-testid="wizard-back"
              >
                ← 上一步
              </button>
              <button
                type="button"
                class="btn-primary"
                @click="openWizard(3)"
                data-testid="wizard-next"
              >
                下一步：失败处理与授权 →
              </button>
            </div>
          </div>

          <!-- Step 3: 失败处理与明确授权 -->
          <div v-if="activeStep === 3" class="wizard-panel">
            <div class="form-group">
              <label for="maxRepairs">最大自动修复次数</label>
              <CustomSelect
                id="maxRepairs"
                v-model.number="draft.maxRepairs"
                :options="[
                  { value: 1, label: '1 次 (严格控制额度)' },
                  { value: 3, label: '3 次 (推荐，兼顾成功率)' },
                  { value: 5, label: '5 次' },
                ]"
                aria-label="最大自动修复次数"
              />
            </div>

            <!-- 具体授权与风险提示摘要卡片 -->
            <div class="auth-summary-card">
              <h4>授权风险与执行确认</h4>
              <ul class="auth-item-list">
                <li class="auth-item">
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polyline points="20 6 9 17 4 12"></polyline></svg>
                  <span>仅授权操作指定仓库：<strong id="authRepoName">{{ (parsedRepo.owner && parsedRepo.name) ? `${parsedRepo.owner}/${parsedRepo.name}` : (draft.repository.owner && draft.repository.name ? `${draft.repository.owner}/${draft.repository.name}` : '未指定仓库') }}</strong></span>
                </li>
                <li class="auth-item">
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polyline points="20 6 9 17 4 12"></polyline></svg>
                  <span>任务分支命名为 <code>kaiwu/task-*</code>，本地检查通过后先上传用于 CI 运行</span>
                </li>
                <li class="auth-item">
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polyline points="20 6 9 17 4 12"></polyline></svg>
                  <span>交付目标主分支为 <code id="authMainBranch">{{ mainBranchInput || 'main' }}</code>；若已配置持续部署，<strong>任务分支或主分支推送均可能触发已有自动化构建或发包</strong></span>
                </li>
                <li class="auth-item">
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polyline points="20 6 9 17 4 12"></polyline></svg>
                  <span>执行过程遇到故障时，最多自动修复 <span id="authRepairTimes">{{ draft.maxRepairs || 3 }}</span> 次，防止无休止消耗额度</span>
                </li>
              </ul>
            </div>

            <div class="wizard-actions">
              <button
                type="button"
                class="btn-secondary"
                @click="openWizard(2)"
                data-testid="wizard-back"
              >
                ← 上一步
              </button>
              <button
                type="button"
                class="btn-primary"
                @click="exitWizard"
                data-testid="wizard-finish"
              >
                完成调整并返回概览
              </button>
            </div>
          </div>

        </div>

        <p v-if="localError || error" class="error-msg" role="alert">{{ localError || error }}</p>

      </div>

      <!-- 固定底部 Footer -->
      <div class="modal-footer">
        <div class="footer-left">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <circle cx="12" cy="12" r="10"></circle>
            <line x1="12" y1="16" x2="12" y2="12"></line>
            <line x1="12" y1="8" x2="12.01" y2="8"></line>
          </svg>
          <span>{{ footerHintText }}</span>
        </div>
        <div class="footer-actions">
          <button
            type="button"
            class="btn-secondary"
            :disabled="saving"
            @click="emit('close')"
          >
            取消
          </button>
          <button
            type="button"
            class="btn-secondary"
            :disabled="saving || !canEditDraft"
            @click="handleSaveDraft"
            data-testid="save-draft"
          >
            {{ saving ? '保存中…' : '保存草稿' }}
          </button>
          <button
            type="button"
            class="btn-primary"
            disabled
            title="当前版本暂未开放自动交付"
            data-testid="activate-delivery"
          >
            启用自动交付
          </button>
        </div>
      </div>

    </div>
  </dialog>
</template>

<style scoped>
/* V3 Automated Delivery Settings: approved v2 information architecture + V3 clean paper / slate dark tokens */
.delivery-modal-dialog {
  padding: 0 !important;
  border: none !important;
  background: transparent !important;
  max-width: 760px;
  width: min(760px, calc(100vw - 32px));
  height: 85dvh;
  max-height: 85dvh;
  overflow: hidden !important;
  box-shadow: none !important;
}
.delivery-modal-dialog::backdrop {
  background: var(--theme-backdrop, rgba(15, 23, 42, 0.34));
  backdrop-filter: blur(2px);
}

.delivery-modal {
  width: 100%;
  height: 100%;
  max-height: 100%;
  background: var(--bg-canvas, #ffffff);
  border: 1px solid var(--line-column, #e5e8ec);
  border-radius: 14px;
  box-shadow: var(--shadow-modal, 0 20px 44px -12px rgba(15, 23, 42, 0.22));
  display: flex;
  flex-direction: column;
  overflow: hidden;
  position: relative;
  font-family: inherit;
  color: var(--ink-primary, #0f172a);
}

/* 固定 Header */
.modal-header {
  padding: 14px 20px;
  border-bottom: 1px solid var(--line-hairline, #eceef1);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  background: var(--bg-canvas, #ffffff);
  flex-shrink: 0;
}
.title-group {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  min-width: 0;
}
.modal-header h2 {
  font-size: 16px;
  font-weight: 650;
  margin: 0;
  color: var(--ink-primary, #0f172a);
}
.project-badge {
  font-size: 12px;
  padding: 2px 8px;
  background: var(--bg-subtle, #f4f5f7);
  color: var(--ink-secondary, #334155);
  border: 1px solid var(--line-hairline, #eceef1);
  border-radius: 6px;
}
.delivery-policy-state {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12px;
  font-weight: 600;
  padding: 2px 9px;
  border-radius: 99px;
  background: var(--bg-subtle, #f4f5f7);
  color: var(--ink-secondary, #334155);
  border: 1px solid var(--line-column, #e5e8ec);
}
.policy-state-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--st-idle-dot, #94a3b8);
}
.delivery-policy-state[data-policy-state="draft_only"] {
  background: var(--st-wait-bg, #fef3c7);
  color: var(--st-wait-text, #b45309);
  border-color: rgba(245, 158, 11, 0.35);
}
.delivery-policy-state[data-policy-state="draft_only"] .policy-state-dot {
  background: var(--st-wait-dot, #d97706);
}
.delivery-policy-state[data-policy-state="enabled_readonly"] {
  background: var(--st-review-bg, #ecfdf5);
  color: var(--st-review-text, #0f766e);
  border-color: var(--theme-teal-border, #99f6e4);
}
.delivery-policy-state[data-policy-state="enabled_readonly"] .policy-state-dot {
  background: var(--st-review-dot, #0d9488);
}
.delivery-policy-state[data-policy-state="error"],
.delivery-policy-state[data-policy-state="unknown"] {
  background: var(--st-fail-bg, #fef2f2);
  color: var(--st-fail-text, #b91c1c);
  border-color: var(--theme-danger-border, #fecaca);
}
.delivery-policy-state[data-policy-state="error"] .policy-state-dot,
.delivery-policy-state[data-policy-state="unknown"] .policy-state-dot {
  background: var(--st-fail-dot, #dc2626);
}
.btn-close {
  background: transparent;
  border: 0;
  width: 32px;
  height: 32px;
  min-height: 32px;
  font-size: 20px;
  line-height: 1;
  color: var(--ink-muted, #64748b);
  cursor: pointer;
  padding: 0;
  border-radius: 6px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}
.btn-close:hover {
  background: var(--bg-subtle, #f4f5f7);
  color: var(--ink-primary, #0f172a);
}

/* 单一滚动 Body */
.modal-body {
  padding: 16px 20px 20px;
  overflow-y: auto;
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 14px;
  background: var(--bg-tray, #f7f7f5);
  min-height: 0;
  scrollbar-width: thin;
}
.overview-view {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

/* 用途说明 */
.purpose-box {
  background: var(--bg-card, #ffffff);
  border: 1px solid var(--line-hairline, #eceef1);
  border-radius: 10px;
  padding: 12px 14px;
}
.purpose-lead {
  font-size: 13.5px;
  font-weight: 500;
  color: var(--ink-primary, #0f172a);
  margin: 0 0 4px;
  line-height: 1.55;
}
.purpose-note {
  font-size: 12px;
  color: var(--ink-muted, #64748b);
  margin: 0;
}

/* 通知条 */
.notice-banner {
  background: var(--st-wait-bg, #fef3c7);
  border: 1px solid rgba(245, 158, 11, 0.35);
  border-radius: 8px;
  padding: 10px 12px;
  font-size: 12.5px;
  color: var(--st-wait-text, #b45309);
  display: flex;
  align-items: center;
  gap: 10px;
  line-height: 1.5;
}
.notice-icon {
  display: flex;
  align-items: center;
  flex-shrink: 0;
}
.alert-banner {
  background: var(--st-fail-bg, #fef2f2);
  border: 1px solid var(--theme-danger-border, #fecaca);
  border-radius: 8px;
  padding: 10px 12px;
  font-size: 12.5px;
  color: var(--st-fail-text, #b91c1c);
  line-height: 1.5;
}

/* 交付方式单选组 */
.section-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary, #0f172a);
  margin-bottom: 8px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.section-subtitle {
  font-weight: 400;
  color: var(--ink-muted, #64748b);
  font-size: 12px;
}
.delivery-mode-group {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.mode-card {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 12px 14px;
  border: 1px solid var(--line-card, rgba(15, 23, 42, 0.08));
  border-radius: 10px;
  background: var(--bg-card, #ffffff);
  cursor: pointer;
  transition: border-color 120ms ease;
}
.mode-card:hover {
  border-color: var(--line-card-hover, #cbd5e1);
}
.mode-card.selected {
  border-color: var(--accent-bright, #0d9488);
  background: var(--bg-card-selected, #f2fbf9);
}
.mode-card input[type="radio"].mode-radio {
  width: 16px !important;
  min-width: 16px !important;
  max-width: 16px !important;
  height: 16px !important;
  margin-top: 3px !important;
  cursor: pointer;
  accent-color: var(--accent, #0f766e);
  flex-shrink: 0;
}
.mode-content {
  flex: 1;
  min-width: 0;
}
.mode-headline {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ink-primary, #0f172a);
  margin-bottom: 3px;
}
.badge-recommend {
  font-size: 11.5px;
  font-weight: 600;
  background: var(--accent-soft, #f0fdfa);
  color: var(--accent, #0f766e);
  padding: 1px 7px;
  border-radius: 99px;
}
.mode-desc {
  font-size: 12.5px;
  color: var(--ink-muted, #64748b);
  line-height: 1.5;
}

/* 交付设置三行摘要 */
.checklist-card {
  background: var(--bg-card, #ffffff);
  border: 1px solid var(--line-card, rgba(15, 23, 42, 0.08));
  border-radius: 10px;
  overflow: hidden;
}
.check-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 11px 14px;
  border-bottom: 1px solid var(--line-hairline, #eceef1);
}
.check-row:last-child {
  border-bottom: none;
}
.check-left {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  flex: 1;
}
.check-icon-box {
  width: 32px;
  height: 32px;
  border-radius: 8px;
  background: var(--bg-subtle, #f4f5f7);
  color: var(--ink-secondary, #334155);
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}
.check-info {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}
.check-title {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ink-primary, #0f172a);
}
.check-detail {
  font-size: 12px;
  color: var(--ink-muted, #64748b);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

/* 高级设置折叠 */
details.advanced-box {
  border: 1px solid var(--line-column, #e5e8ec);
  border-radius: 10px;
  background: var(--bg-card, #ffffff);
  overflow: hidden;
}
details.advanced-box summary {
  padding: 10px 14px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-secondary, #334155);
  cursor: pointer;
  user-select: none;
  list-style: none;
  display: flex;
  align-items: center;
  justify-content: space-between;
}
details.advanced-box summary::-webkit-details-marker {
  display: none;
}
details.advanced-box summary:hover {
  background: var(--bg-subtle, #f4f5f7);
  color: var(--ink-primary, #0f172a);
}
.collapse-icon {
  font-size: 12px;
  font-weight: 400;
  color: var(--ink-muted, #64748b);
}
.advanced-content {
  padding: 12px 14px 14px;
  border-top: 1px solid var(--line-hairline, #eceef1);
  background: var(--bg-card, #ffffff);
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.adv-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}
.adv-item {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}
.adv-item-full {
  grid-column: 1 / -1;
}
.adv-item label {
  color: var(--ink-muted, #64748b);
  font-size: 12px;
  font-weight: 500;
}
.adv-item .adv-val {
  font-size: 12.5px;
  color: var(--ink-primary, #0f172a);
  padding: 6px 9px;
  background: var(--bg-tray, #f7f7f5);
  border: 1px solid var(--line-hairline, #eceef1);
  border-radius: 6px;
  overflow-wrap: anywhere;
}

/* 只读预检区域 */
.preflight-section {
  border-top: 1px solid var(--line-hairline, #eceef1);
  padding-top: 12px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.preflight-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
}
.preflight-tip {
  font-size: 12px;
  color: var(--ink-muted, #64748b);
  font-weight: 400;
}
.preflight-box {
  margin-top: 2px;
  padding: 10px 12px;
  background: var(--bg-tray, #f7f7f5);
  border: 1px solid var(--line-hairline, #eceef1);
  border-radius: 8px;
  font-size: 12.5px;
}
.preflight-box p.ready {
  color: var(--st-done-text, #15803d);
  margin: 0;
  font-weight: 550;
}
.preflight-box p.blocked {
  color: var(--st-fail-text, #b91c1c);
  margin: 0;
  font-weight: 550;
}
.blockers-list {
  margin: 6px 0 0 18px;
  padding: 0;
  color: var(--st-fail-text, #b91c1c);
  line-height: 1.55;
}

/* 向导视图 */
.wizard-view {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.wizard-nav {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  border-bottom: 1px solid var(--line-hairline, #eceef1);
  padding-bottom: 10px;
}
.wizard-steps-indicator {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.wstep {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  color: var(--ink-muted, #64748b);
}
.wstep.current {
  color: var(--ink-primary, #0f172a);
  font-weight: 600;
}
.wstep.done {
  color: var(--accent, #0f766e);
}
.wstep-num {
  width: 22px;
  height: 22px;
  border-radius: 50%;
  background: var(--bg-subtle, #f4f5f7);
  color: var(--ink-muted, #64748b);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 12px;
  font-weight: 600;
  flex-shrink: 0;
}
.wstep.current .wstep-num {
  background: var(--theme-primary, #0f766e);
  color: var(--theme-primary-ink, #ffffff);
}
.wstep.done .wstep-num {
  background: var(--accent-soft, #f0fdfa);
  color: var(--accent, #0f766e);
}
.wstep-sep {
  color: var(--line-strong, #94a3b8);
}
.wizard-panel {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.form-group {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.form-group label {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary, #0f172a);
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 4px;
}
.form-group .hint {
  font-weight: 400;
  color: var(--ink-muted, #64748b);
  font-size: 12px;
  line-height: 1.5;
}
.form-group input[type="text"],
.form-group textarea,
.form-group select {
  padding: 8px 11px;
  border: 1px solid var(--line-input, #d5dce4);
  border-radius: 7px;
  font-size: 13.5px;
  background: var(--bg-canvas, #ffffff);
  color: var(--ink-primary, #0f172a);
}
.form-group textarea {
  resize: vertical;
  min-width: 0;
}
.form-group input[type="text"]:focus,
.form-group textarea:focus,
.form-group select:focus {
  outline: none;
  border-color: var(--accent-bright, #0d9488);
  box-shadow: 0 0 0 3px var(--accent-ring, rgba(13, 148, 136, 0.14));
}
.form-tip {
  font-size: 12px;
  color: var(--ink-muted, #64748b);
  line-height: 1.5;
}

.parsed-repo-box {
  background: var(--bg-card, #ffffff);
  border: 1px solid var(--line-hairline, #eceef1);
  border-radius: 8px;
  padding: 9px 12px;
  display: flex;
  flex-wrap: wrap;
  gap: 12px 20px;
  font-size: 12.5px;
  color: var(--ink-muted, #64748b);
}
.parsed-repo-row {
  display: flex;
  gap: 6px;
}
.parsed-repo-val {
  font-family: var(--font-mono, monospace);
  font-weight: 600;
  color: var(--ink-primary, #0f172a);
}

.check-edit-card {
  background: var(--bg-card, #ffffff);
  border: 1px solid var(--line-column, #e5e8ec);
  border-radius: 10px;
  padding: 12px 14px;
  margin-top: 6px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.check-edit-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 13px;
  color: var(--ink-primary, #0f172a);
}
.check-edit-fields {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.args-section {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 9px 11px;
  background: var(--bg-tray, #f7f7f5);
  border: 1px solid var(--line-hairline, #eceef1);
  border-radius: 8px;
}
.args-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 6px;
}
.args-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--ink-secondary, #334155);
}
.args-empty {
  font-size: 12px;
  color: var(--ink-muted, #64748b);
  padding: 2px 0;
}
.arg-row {
  display: flex;
  align-items: center;
  gap: 8px;
}
.arg-idx {
  font-size: 12px;
  color: var(--ink-muted, #64748b);
  font-family: var(--font-mono, monospace);
  width: 26px;
  text-align: right;
  flex-shrink: 0;
}
.arg-input {
  flex: 1;
  padding: 6px 9px !important;
  font-size: 12.5px !important;
  font-family: var(--font-mono, monospace);
}

.notice-box-subtle {
  background: var(--bg-card, #ffffff);
  border: 1px solid var(--line-hairline, #eceef1);
  border-radius: 8px;
  padding: 9px 12px;
  font-size: 12.5px;
  color: var(--ink-muted, #64748b);
}
.notice-box-subtle p {
  margin: 0;
  line-height: 1.5;
}
.empty-hint {
  font-size: 12.5px;
  color: var(--ink-muted, #64748b);
  padding: 8px 0;
}

/* 授权卡片 */
.auth-summary-card {
  background: var(--bg-card, #ffffff);
  border: 1px solid var(--line-column, #e5e8ec);
  border-left: 3px solid var(--accent-bright, #0d9488);
  border-radius: 10px;
  padding: 13px 14px;
}
.auth-summary-card h4 {
  margin: 0 0 8px;
  font-size: 13.5px;
  font-weight: 650;
  color: var(--ink-primary, #0f172a);
}
.auth-item-list {
  list-style: none;
  padding: 0;
  margin: 0;
  display: flex;
  flex-direction: column;
  gap: 7px;
}
.auth-item {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  font-size: 12.5px;
  color: var(--ink-secondary, #334155);
  line-height: 1.5;
}
.auth-item svg {
  color: var(--accent, #0f766e);
  margin-top: 3px;
  flex-shrink: 0;
}
.auth-item code {
  font-family: var(--font-mono, monospace);
  background: var(--bg-code, #f6f8fa);
  padding: 1px 5px;
  border-radius: 4px;
  color: var(--ink-primary, #0f172a);
}

.wizard-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-top: 4px;
  padding-top: 12px;
  border-top: 1px solid var(--line-hairline, #eceef1);
}

/* 底部 Footer */
.modal-footer {
  padding: 12px 20px;
  border-top: 1px solid var(--line-hairline, #eceef1);
  background: var(--bg-canvas, #ffffff);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-shrink: 0;
}
.footer-left {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--ink-muted, #64748b);
}
.footer-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

/* 按钮通用：V3 青绿主按钮 + 细线次按钮 */
button {
  font-family: inherit;
  cursor: pointer;
  border-radius: 7px;
  font-size: 13px;
  font-weight: 550;
  transition: border-color 120ms ease;
}
.btn-primary {
  background: var(--theme-primary, #0f766e);
  color: var(--theme-primary-ink, #ffffff);
  border: 1px solid transparent;
  padding: 7px 14px;
  min-height: 34px;
}
.btn-primary:hover:not(:disabled) {
  background: var(--theme-primary-hover, #115e59);
}
.btn-primary:disabled {
  background: var(--bg-muted, #eef0f3);
  border-color: var(--line-column, #e5e8ec);
  color: var(--ink-faint, #94a3b8);
  cursor: not-allowed;
  opacity: 0.85;
}
.btn-secondary {
  background: var(--bg-canvas, #ffffff);
  color: var(--ink-primary, #0f172a);
  border: 1px solid var(--line-input, #d5dce4);
  padding: 7px 14px;
  min-height: 34px;
}
.btn-secondary:hover:not(:disabled) {
  background: var(--bg-subtle, #f4f5f7);
}
.btn-text {
  background: transparent;
  color: var(--accent, #0f766e);
  border: 0;
  padding: 5px 10px;
  min-height: 30px;
  font-weight: 600;
  flex-shrink: 0;
}
.btn-text:hover:not(:disabled) {
  background: var(--accent-soft, #f0fdfa);
}
.btn-danger-text {
  background: transparent;
  color: var(--st-fail-text, #b91c1c);
  border: 0;
  font-size: 12px;
  padding: 4px 8px;
  min-height: 28px;
}
.btn-danger-text:hover:not(:disabled) {
  background: var(--st-fail-bg, #fef2f2);
}
.btn-sm {
  padding: 4px 10px;
  min-height: 28px;
  font-size: 12px;
}

.error-msg {
  color: var(--st-fail-text, #b91c1c);
  font-size: 12.5px;
  margin: 4px 0 0;
}
.error-box {
  background: var(--st-fail-bg, #fef2f2);
  border: 1px solid var(--theme-danger-border, #fecaca);
  color: var(--st-fail-text, #b91c1c);
  padding: 10px 12px;
  border-radius: 8px;
  font-size: 12.5px;
}
.policy-blocked-box {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
}
.policy-blocked-copy {
  flex: 1;
  min-width: 200px;
}
.policy-blocked-copy p {
  margin: 4px 0 0;
  line-height: 1.5;
}
.readonly-detail-list {
  list-style: none;
  margin: 4px 0 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.readonly-detail-item {
  padding: 6px 8px;
  border-radius: 6px;
  background: var(--bg-card, #ffffff);
  border: 1px solid var(--line-hairline, #eceef1);
  font-size: 12px;
  color: var(--ink-primary, #0f172a);
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.readonly-detail-head {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 6px;
}
.readonly-detail-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 12px;
  font-size: 11.5px;
  color: var(--ink-muted, #64748b);
}
.readonly-detail-item code {
  font-family: var(--font-mono, monospace);
  font-size: 11.5px;
  background: var(--bg-code, #f6f8fa);
  padding: 1px 5px;
  border-radius: 4px;
  color: var(--ink-primary, #0f172a);
  overflow-wrap: anywhere;
}
.readonly-wf-jobs {
  font-size: 11.5px;
  color: var(--ink-muted, #64748b);
  overflow-wrap: anywhere;
}

/* 响应式断点支持 (390x844 & 360x800 移动端无横向溢出，主要触控 44px) */
@media (max-width: 640px) {
  .delivery-modal-dialog {
    width: 100vw !important;
    max-width: 100vw !important;
    height: 100dvh !important;
    max-height: 100dvh !important;
    border-radius: 0 !important;
  }
  .delivery-modal {
    max-width: 100%;
    height: 100dvh;
    max-height: 100dvh;
    border-radius: 0;
    border: none;
  }
  .modal-header {
    padding: 10px 14px;
  }
  .btn-close {
    width: 44px;
    height: 44px;
    min-height: 44px;
  }
  .modal-body {
    padding: 12px 14px 18px;
  }
  .check-row .btn-text,
  .wizard-actions button {
    min-height: 44px;
    padding: 6px 12px;
  }
  .modal-footer {
    padding: 10px 14px 14px;
    flex-direction: column;
    align-items: stretch;
    gap: 8px;
  }
  .footer-left {
    justify-content: center;
    order: 2;
    font-size: 12px;
  }
  .footer-actions {
    width: 100%;
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 8px;
    order: 1;
  }
  .footer-actions button {
    min-height: 44px;
    width: 100%;
  }
  .footer-actions button:last-child {
    grid-column: 1 / -1;
  }
  .adv-grid {
    grid-template-columns: 1fr;
  }
  .wstep-title {
    display: none;
  }
}
</style>
