package workbench

import "time"

// TurnStop records acceptance separately from confirmed process cleanup.
type TurnStop struct {
	RoundID string `json:"roundId"`
	Phase   string `json:"phase"`
	Error   string `json:"error,omitempty"`
}

func (s *TurnStop) Blocks() bool { return s != nil && s.Phase != "stopped" }

func ActiveRoundID(c Conversation) string {
	if (c.RunState == "starting" || c.RunState == "running") && len(c.Rounds) != 0 {
		r := c.Rounds[len(c.Rounds)-1]
		if r.Phase == "running" {
			return r.ID
		}
	}
	return ""
}

func admitStop(st *State, cmd Command) (Receipt, error) {
	if cmd.ProjectID == "" || cmd.TaskID == "" || cmd.ConversationID == "" || cmd.RoundID == "" {
		return Receipt{}, Invalid("停止需要精确的项目、任务、会话和轮次")
	}
	t, ok := st.Tasks[cmd.TaskID]
	c := st.Conversations[cmd.ConversationID]
	if !ok || t.ProjectID != cmd.ProjectID || t.ConversationID != c.ID || c.TaskID != t.ID || c.ProjectID != t.ProjectID {
		return Receipt{}, Missing()
	}
	if TaskMerging(*st, t.ID) || DeliveryActive(st.Deliveries[t.ID].Phase) {
		return Receipt{}, Conflict("Git 或自动交付正在持有该任务，不能从聊天停止")
	}
	if ActiveRoundID(c) != cmd.RoundID {
		return Receipt{}, Conflict("该轮已结束或已切换，未停止其他轮次")
	}
	if c.Stop.Blocks() && c.Stop.Phase != "stopping" {
		return Receipt{}, Conflict(c.Stop.Error)
	}
	if !c.Stop.Blocks() {
		c.Stop = &TurnStop{RoundID: cmd.RoundID, Phase: "stopping"}
		st.Conversations[c.ID] = c
	}
	return Receipt{ConversationID: c.ID, RoundID: cmd.RoundID}, nil
}

// ResolveTurnStop changes only the admitted round; unknown keeps the active
// run state (and every existing writer gate) until ownership can be proven.
func ResolveTurnStop(st *State, id, roundID, problem string) error {
	c := st.Conversations[id]
	if !c.Stop.Blocks() || c.Stop.RoundID != roundID || ActiveRoundID(c) != roundID {
		return Conflict("停止目标已变化")
	}
	if problem != "" {
		c.StopAvailable = false
		c.Stop = &TurnStop{RoundID: roundID, Phase: "unknown", Error: problem}
		st.Conversations[id] = c
		return nil
	}
	const reason = "已停止当前轮；发送新消息可接回原会话，不会重发旧消息"
	starting := c.RunState == "starting"
	c.RunState, c.Error = "interrupted", reason
	c.StopAvailable = false
	c.Stop = &TurnStop{RoundID: roundID, Phase: "stopped"}
	active := false
	for i := range c.Messages {
		msg := &c.Messages[i]
		if msg.Role == "user" {
			active = msg.ID == roundID
		}
		if active && (msg.Delivery == "pending" || msg.Delivery == "accepted") {
			msg.Delivery = "uncertain"
			if starting && msg.Role == "user" {
				msg.Delivery = "not_sent"
			}
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	r := &c.Rounds[len(c.Rounds)-1]
	r.Phase, r.FinishedAt = "interrupted", now
	r.Failure = &RoundFailure{Kind: "interrupted", Detail: reason}
	st.Conversations[id] = c
	ExpireNativeInteractions(st, id, "当前轮已停止，原生请求已失效")
	SyncConversationInteractionsFromMessages(st, id)
	t := st.Tasks[c.TaskID]
	if x, ok := st.Executions[t.ExecutionID]; ok {
		t.Status = "interrupted"
		// The conversation keeps the previous finished round and the
		// execution keeps its summary/workspace; this stop is not a result.
		x.Phase, x.Error = "interrupted", reason
		x.FinishedAt = ""
		st.Executions[x.ID], st.Tasks[t.ID] = x, t
	}
	return nil
}
