import type { Conversation, Execution, Round, Task } from './types.ts';

/**
 * 与 Go workbench.LatestDevelopmentRound 对齐：
 * 返回会话中最后一个非普通问答（phase !== 'answered'）的开发轮次。
 * 若最后开发轮次为 interrupted/failed/running/awaiting_user，它会阻断更早轮次被提升为当前结果。
 */
export function latestDevelopmentRound(conversation?: Conversation): Round | undefined {
  const rounds = conversation?.rounds ?? [];
  for (let i = rounds.length - 1; i >= 0; i--) {
    const round = rounds[i];
    if (round && round.phase !== 'answered') {
      return round;
    }
  }
  return undefined;
}

/**
 * 返回可供 ResultPreview 结果导航列出的、已结束且具实名 id 的开发成果轮次。
 * 排除普通问答 (answered)、失败 (failed)、中断 (interrupted)、运行中 (running)、等待用户 (awaiting_user) 与缺失 id 的异常项。
 */
export function developmentResultRounds(conversation?: Conversation): Round[] {
  const rounds = conversation?.rounds ?? [];
  return rounds.filter(
    (round) => !!round?.id && (round.phase === 'finished' || round.phase === 'confirmed')
  );
}

/**
 * 与 Go preview.Manager.target 对齐：
 * 判定当前工作区实际预览 / 实时验收所绑定的唯一轮次 ID。
 * - 校验 task / conversation / execution 身份关联与执行结束状态（awaiting_review / confirmed）
 * - 无 rounds 时保留合法 legacy:`${execution.id}:${execution.finishedAt}` 路径
 * - 有 rounds 时仅当 LatestDevelopmentRound 存在、有实名 id 且为 finished/confirmed 时返回其 id
 * - 最新开发轮次若已中断/失败/运行中，绝不将更早的已完成轮次提升为当前工作区预览目标
 */
export function livePreviewRoundId(
  task?: Task,
  conversation?: Conversation,
  execution?: Execution
): string | undefined {
  if (!task || !conversation || !execution) return undefined;
  if (!task.executionId || execution.id !== task.executionId) return undefined;
  const execIdentity = execution as Execution & { taskId?: string; projectId?: string };
  if (task.id && execIdentity.taskId && execIdentity.taskId !== task.id) return undefined;
  if (task.projectId && execIdentity.projectId && execIdentity.projectId !== task.projectId) return undefined;
  if (task.id && conversation.taskId && conversation.taskId !== task.id) return undefined;
  if (task.projectId && conversation.projectId && conversation.projectId !== task.projectId) return undefined;
  if (task.conversationId && conversation.id && conversation.id !== task.conversationId) return undefined;
  if (execution.phase !== 'awaiting_review' && execution.phase !== 'confirmed') return undefined;

  const rounds = conversation.rounds ?? [];
  if (rounds.length === 0) {
    return execution.finishedAt ? `legacy:${execution.id}:${execution.finishedAt}` : undefined;
  }

  const latestDev = latestDevelopmentRound(conversation);
  if (!latestDev || !latestDev.id) return undefined;
  if (latestDev.phase !== 'finished' && latestDev.phase !== 'confirmed') return undefined;
  return latestDev.id;
}

/**
 * 格式化轮次时间为 MM/DD HH:mm
 */
export function formatRoundTime(dateStr?: string): string {
  if (!dateStr) return '';
  const d = new Date(dateStr);
  if (isNaN(d.getTime())) return '';
  const month = (d.getMonth() + 1).toString().padStart(2, '0');
  const day = d.getDate().toString().padStart(2, '0');
  const hours = d.getHours().toString().padStart(2, '0');
  const minutes = d.getMinutes().toString().padStart(2, '0');
  return `${month}/${day} ${hours}:${minutes}`;
}

/**
 * 剥离换行、多余空格并截断
 */
export function cleanTextSummary(text: string, maxLength = 36): string {
  if (!text) return '';
  let cleaned = text.trim();
  // 若包含序列化的 JSON 尝试提取 summary 或 request 字段
  if (cleaned.startsWith('{') && cleaned.endsWith('}')) {
    try {
      const parsed = JSON.parse(cleaned);
      if (typeof parsed?.request === 'string') cleaned = parsed.request;
      else if (typeof parsed?.summary === 'string') cleaned = parsed.summary;
    } catch {
      // 保持原样
    }
  }
  // 将换行符与连续空白压缩为空格
  cleaned = cleaned.replace(/[\r\n\t]+/g, ' ').replace(/\s{2,}/g, ' ').trim();
  if (cleaned.length <= maxLength) return cleaned;
  return cleaned.slice(0, maxLength) + '…';
}

/**
 * 获取对应轮次的用户请求摘要，诚实回退
 */
export function getRoundRequestSummary(round: Round, conversation?: Conversation): string {
  if (conversation?.messages && conversation.messages.length > 0) {
    // 轮次匹配对应用户输入消息（通过 round.id 或 index 对应）
    const matched = conversation.messages.find(m => m.id === round.id || (m.role === 'user' && m.id === (round as any).userMessageId));
    if (matched) {
      if (matched.displayText && matched.displayText.trim()) {
        return cleanTextSummary(matched.displayText);
      }
      if (matched.text && matched.text.trim()) {
        return cleanTextSummary(matched.text);
      }
    }
  }
  if (round.report?.summary && round.report.summary.trim()) {
    return cleanTextSummary(round.report.summary);
  }
  return '请求记录不可用';
}

export interface RoundOptionItem {
  id: string;
  label: string;
  timeStr: string;
  requestSummary: string;
}

/**
 * 生成不包含“第N轮”的往期下拉列表项
 */
export function getRoundOptions(rounds: Round[], conversation?: Conversation): RoundOptionItem[] {
  if (!rounds || rounds.length === 0) return [];
  return rounds.map((round) => {
    const timeStr = formatRoundTime(round.startedAt || (round as any).createdAt);
    const requestSummary = getRoundRequestSummary(round, conversation);
    const label = timeStr ? `${timeStr} · ${requestSummary}` : requestSummary;
    return {
      id: round.id,
      label,
      timeStr,
      requestSummary,
    };
  });
}

/**
 * 格式化 ResultPreview 标题，避免暴露“第N轮”
 */
export function formatResultHeading(
  round: Round,
  isLatest: boolean,
  conversation?: Conversation
): string {
  const timeStr = formatRoundTime(round.startedAt || (round as any).createdAt);
  const requestSummary = getRoundRequestSummary(round, conversation);
  const prefix = isLatest ? '最新结果' : '历史结果';
  const parts = [prefix];
  if (timeStr) parts.push(timeStr);
  if (requestSummary && requestSummary !== '请求记录不可用') parts.push(requestSummary);
  return parts.join(' · ');
}
