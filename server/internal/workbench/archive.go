package workbench

import "time"

// Called under the command lock: a delivery or conversation can change while
// the board's structureRevision stays the same. Archiving never confirms it.
func checkArchive(st State, t Task) error {
	c := st.Conversations[t.ConversationID]
	x, ok := st.Executions[t.ExecutionID]
	r := LatestDevelopmentRound(&c)
	if t.Status != "completed" || c.TaskID != t.ID || c.ProjectID != t.ProjectID || c.ID != t.ConversationID ||
		!ok || t.ExecutionID == "" || x.ID != t.ExecutionID || x.TaskID != t.ID || x.ConversationID != c.ID ||
		x.Phase != "confirmed" || r == nil || r.Phase != "confirmed" {
		return Conflict("只能归档已确认完成的任务")
	}
	// A disconnected idle CLI doesn't invalidate an already confirmed result.
	switch c.RunState {
	case "idle", "interrupted", "failed":
	default:
		return Conflict("会话仍在运行，暂不能归档")
	}
	if c.Stop.Blocks() {
		return Conflict("任务退出状态尚未确认，暂不能归档")
	}
	now := time.Now().UTC()
	for _, q := range c.Interactions {
		if q.Status == InteractionPending && !interactionExpiredAt(q, now) {
			return Conflict("还有待处理的问题，暂不能归档")
		}
		if q.Response != nil && (q.Status == InteractionAnswered || q.Status == InteractionCancelled) {
			switch q.Response.Delivery {
			case DeliveryRecorded, DeliveryDispatching, DeliveryNotSent:
				return Conflict("还有未送达的问题答复，暂不能归档")
			case DeliveryUncertain:
				roundID := q.Response.FollowUpRoundID
				if roundID == "" {
					roundID = q.RoundID
				}
				if !roundBeforeConfirmation(c.Rounds, roundID, r.ID) {
					return Conflict("本轮答复送达状态待核查，暂不能归档")
				}
			}
		}
	}
	if DeliveryActive(st.Deliveries[t.ID].Phase) {
		return Conflict("自动交付尚未结束，暂不能归档")
	}
	for _, op := range st.Merges {
		if op.TaskID == t.ID && (MergeActive(op.Phase) || op.Phase == "needs_check") {
			return Conflict("Git 操作尚未结束或需要核查，暂不能归档")
		}
	}
	for _, sub := range st.Subagents {
		if sub.TaskID == t.ID && (sub.Status == SubagentStatusRunning || sub.Status == SubagentStatusStarting) {
			return Conflict("子 Agent 仍在执行，暂不能归档")
		}
	}
	return nil
}

// An uncertain answer cannot be retried. A later explicit confirmation can
// settle the task, but an older confirmation cannot settle a newer answer.
func roundBeforeConfirmation(rounds []Round, id, confirmed string) bool {
	for _, round := range rounds {
		if round.ID == confirmed {
			break
		}
		if id != "" && round.ID == id {
			return true
		}
	}
	return false
}
