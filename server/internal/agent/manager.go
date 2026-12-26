// Package agent owns independent pi instances for the server lifetime.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/SatoriTours/kaiwu/server/internal/pirpc"
	"github.com/SatoriTours/kaiwu/server/internal/projecttools"
	"github.com/SatoriTours/kaiwu/server/internal/workbench"
	"path/filepath"
	"sync"
	"time"
)

type instance struct {
	lifecycle             *lifecycleRuntime
	stopping              bool
	cancelRun             context.CancelFunc
	runDone               chan struct{}
	client                *pirpc.Client
	busy, dead            bool
	messageID, responseID string
	lastResponseID        string
	responseSequence      int
	lastError             bool
	lastErrorDetail       string
	acknowledged, settled bool
	runID                 string
	generation            int
	workspace             string
	consumerDone          chan struct{}
	lease                 *executionLease
}
type Manager struct {
	terminalMu       sync.Mutex
	terminalGroups   map[string]*terminalLeaseGroup
	previewStop      func(context.Context, string) error
	mu               sync.Mutex
	ctx              context.Context
	cancel           context.CancelFunc
	store            *workbench.Store
	cfg              Config
	instances        map[string]*instance
	seen             map[string]bool
	previews         map[string]workbench.MergePreview
	reviews          map[string]workbench.MergeReview
	reserved         map[string]bool
	deliveryReserved map[string]bool
	deliverySlots    map[string]bool
	refreshes        map[string]bool
	gitSlots         chan struct{}
	projectGates     map[string]chan struct{}
	closed           bool
	wg               sync.WaitGroup
}

func New(ctx context.Context, store *workbench.Store, cfg Config) *Manager {
	owned, cancel := context.WithCancel(ctx)
	m := &Manager{ctx: owned, cancel: cancel, store: store, cfg: cfg, instances: map[string]*instance{}, seen: map[string]bool{}, previews: map[string]workbench.MergePreview{}, reviews: map[string]workbench.MergeReview{}, reserved: map[string]bool{}, deliveryReserved: map[string]bool{}, refreshes: map[string]bool{}, gitSlots: make(chan struct{}, 2)}
	m.recoverStops()
	return m
}
func (m *Manager) Count() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.instances) }
func (m *Manager) Send(conversationID, messageID string) error {
	return m.begin(conversationID, messageID)
}
func (m *Manager) Resume(conversationID string) error { return m.begin(conversationID, "") }
func (m *Manager) begin(conversationID, messageID string) error {
	// Store admission publishes starting before this call. A concurrent preview
	// sees that state and cannot start while this callback drains its process.
	if c := m.store.Snapshot().Conversations[conversationID]; c.RunState == "starting" && !c.Stop.Blocks() && (messageID == "" || workbench.ActiveRoundID(c) == messageID) {
		if e := m.stopTaskPreview(m.ctx, c.TaskID); e != nil {
			return e
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errors.New("manager closed")
	}
	if messageID != "" && m.seen[messageID] {
		return nil
	}
	c, ok := m.store.Snapshot().Conversations[conversationID]
	if !ok || c.RunState != "starting" || c.Stop.Blocks() || (messageID != "" && workbench.ActiveRoundID(c) != messageID) || m.reserved[c.TaskID] || m.reserved["project:"+c.ProjectID] || workbench.TaskMerging(m.store.Snapshot(), c.TaskID) {
		return workbench.Conflict("会话不能启动")
	}
	entry := m.instances[conversationID]
	if entry != nil && entry.dead {
		if entry.lifecycle != nil {
			return workbench.Conflict(stopUnproven)
		}
		if entry.client != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			result, e := entry.client.Wait(ctx)
			cancel()
			if e != nil || !result.Reaped || result.CleanupError != nil {
				return errors.New("previous process cleanup unconfirmed")
			}
		}
		if entry.lease != nil {
			_ = entry.lease.release(true)
			entry.lease = nil
		}
		delete(m.instances, conversationID)
		entry = nil
	}
	if entry == nil {
		if !m.sessionAvailable(conversationID) {
			return errors.New("session capacity reached")
		}
		entry = &instance{}
		m.instances[conversationID] = entry
	}
	if entry.busy {
		return workbench.Conflict("会话忙碌")
	}
	entry.busy = true
	entry.messageID = messageID
	entry.responseID = ""
	entry.lastResponseID = ""
	entry.responseSequence = 0
	entry.lastError = false
	entry.lastErrorDetail = ""
	entry.acknowledged = false
	entry.settled = false
	if messageID != "" {
		m.seen[messageID] = true
	}
	m.wg.Add(1)
	runCtx, cancel := context.WithCancel(m.ctx)
	done := make(chan struct{})
	entry.cancelRun, entry.runDone = cancel, done
	go func() {
		defer m.wg.Done()
		defer close(done)
		defer cancel()
		m.run(runCtx, c, entry, messageID)
	}()
	return nil
}
func (m *Manager) run(ctx context.Context, c workbench.Conversation, entry *instance, messageID string) {
	if ctx.Err() != nil {
		return
	}
	_, previousExecution, _ := executionFor(m.store.Snapshot(), c.ID)
	pending := c.PendingProfile
	// An explicit next-round model request applies here, at the round
	// boundary: recycle the settled instance first, never interrupt a
	// running request, never silently fall back to the old model.
	if pending != nil && messageID != "" {
		if e := m.recycleForModel(c, entry, true); e != nil {
			m.failed(c.ID, "模型切换失败，本轮请求未发送："+e.Error(), false)
			m.release(c.ID, entry, false)
			return
		}
	}
	if e := m.prepareDevelopment(c, entry, messageID == ""); e != nil {
		m.failed(c.ID, e.Error(), false)
		m.release(c.ID, entry, false)
		return
	}
	m.mu.Lock()
	client := entry.client
	m.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if client == nil {
		if pending != nil && messageID != "" {
			local := *pending
			c.Profile = local
		}
		spec, e := m.launch(c)
		if e != nil {
			m.failed(c.ID, "无法准备原会话目录或工作区；未创建替代上下文", false)
			m.release(c.ID, entry, true)
			return
		}
		if spec.OwnProcessGroup {
			m.mu.Lock()
			if entry.lease == nil {
				// A read-only task chat has no worktree yet, but still
				// needs durable process ownership for targeted stop.
				entry.lease, e = m.acquireTaskLease(filepath.Join(spec.Dir, "session"))
			}
			m.mu.Unlock()
			if e != nil {
				m.failed(c.ID, "无法取得原任务会话的进程归属", false)
				m.release(c.ID, entry, true)
				return
			}
		}
		opts := pirpc.Options{MaxRecordBytes: 40 << 20, MaxWriteBytes: 48 << 20, MaxEventBytes: 64 << 20}
		if entry.lease != nil {
			// Record the real child identity at spawn time. Handshake failures then
			// release against a known pid instead of an unattributable window.
			lease := entry.lease
			opts.OnStarted = lease.started
		}
		proxy := spec
		if m.cfg.LifecycleHelper != "" {
			r, launchSpec, err := m.newLifecycleLaunch(ctx, c, entry, spec)
			if err != nil {
				m.failed(c.ID, "任务托管启动未确认，未发送请求："+err.Error(), false)
				m.release(c.ID, entry, true)
				return
			}
			if r != nil {
				m.mu.Lock()
				entry.lifecycle = r
				m.mu.Unlock()
				opts.OnStarted = func(_ int) error { return r.connect(ctx, m, entry, spec) }
				proxy = launchSpec
			}
		}
		client, e = pirpc.StartWithStartupContext(m.ctx, ctx, proxy, opts)
		m.mu.Lock()
		entry.client = client
		// A fresh process invalidates every earlier native waiter in this
		// conversation; the run token is what a late answer is checked against.
		entry.runID = newRunToken()
		entry.generation++
		m.mu.Unlock()
		if e != nil {
			const notice = "pi 启动或协议握手失败，请检查配置后恢复"
			if client != nil || entry.lifecycle != nil {
				m.stopFailed(c.ID, entry, client, notice, false)
			} else {
				m.failed(c.ID, notice, false)
				m.release(c.ID, entry, true)
			}
			return
		}
		m.monitorLifecycle(c.ID, entry, client)
		response, e := client.Call(ctx, pirpc.Command{Type: "get_state"})
		var state struct {
			SessionID    string `json:"sessionId"`
			SessionFile  string `json:"sessionFile"`
			IsStreaming  bool   `json:"isStreaming"`
			IsCompacting bool   `json:"isCompacting"`
			Pending      int    `json:"pendingMessageCount"`
			Model        *struct {
				ID       string `json:"id"`
				Provider string `json:"provider"`
			} `json:"model"`
		}
		restoring := c.SessionFile != "" && (hasHistory(c) || fileExists(c.SessionFile))
		if e != nil || json.Unmarshal(response.Data, &state) != nil || state.SessionID != c.SessionID || state.IsStreaming || state.IsCompacting || state.Pending != 0 || m.validateLocation(c, state.SessionFile) != nil || ((restoring || fileExists(state.SessionFile)) && m.validateSession(c, state.SessionFile) != nil) || (restoring && state.SessionFile != c.SessionFile) {
			m.stopFailed(c.ID, entry, client, "原会话文件或握手不匹配；未创建替代上下文", true)
			return
		}
		// When the launched process reports an actual model/provider, it must
		// match the requested profile before this request is allowed to send.
		// A mismatch can never be silently downgraded to the old model.
		if pending != nil && messageID != "" {
			honest := state.Model != nil && state.Model.ID == c.Profile.Model && state.Model.Provider == c.Profile.Provider
			if !honest {
				m.stopFailed(c.ID, entry, client, "实际模型未报告或与请求不符；本轮请求未发送，模型切换请求保留", false)
				return
			}
		}
		if e = m.store.Update(func(st *workbench.State) error {
			v := st.Conversations[c.ID]
			v.SessionFile = state.SessionFile
			if pending != nil && messageID != "" {
				newProfile := *pending
				v.Profile = newProfile
				v.PendingProfile = nil
			}
			st.Conversations[c.ID] = v
			return nil
		}); e != nil {
			m.stopFailed(c.ID, entry, client, "无法保存会话身份", true)
			return
		}
		m.mu.Lock()
		entry.consumerDone = make(chan struct{})
		m.mu.Unlock()
		m.wg.Add(1)
		go m.consume(c.ID, entry, client)
	}
	if messageID == "" {
		m.mu.Lock()
		_ = m.store.Update(func(st *workbench.State) error {
			v := st.Conversations[c.ID]
			v.RunState = "idle"
			v.Error = ""
			st.Conversations[c.ID] = v
			restoreExecution(st, c.ID, previousExecution)
			return nil
		})
		entry.busy = false
		m.mu.Unlock()
		return
	}
	var text string
	var attachments []workbench.Attachment
	for _, message := range c.Messages {
		if message.ID == messageID {
			text = message.Text
			attachments = message.Attachments
		}
	}
	if c.TaskID != "" && workbench.IsStartRequest(text) {
		task := m.store.Snapshot().Tasks[c.TaskID]
		text = "开始开发当前任务。请先核对当前独立工作区已有修改，再继续实施；完成后说明修改和实际验证结果。不要自动提交、合并或推送。\n任务：" + task.Title + "\n要求：" + task.Request
	}
	layout, layoutErr := m.projectLayout(c.ProjectID)
	if layoutErr != nil {
		m.stopFailed(c.ID, entry, client, "项目材料归属不可用，消息未发送", false)
		return
	}
	params, attachmentErr := attachmentPrompt(projecttools.Attachments{Dir: layout.Attachments}, c.ID, text, attachments)
	if attachmentErr != nil {
		m.stopFailed(c.ID, entry, client, "附件不可用，消息未发送；请重新选择附件", false)
		return
	}
	if ctx.Err() != nil {
		return
	}
	if e := m.store.Update(func(st *workbench.State) error {
		v := st.Conversations[c.ID]
		if v.Stop.Blocks() {
			return context.Canceled
		}
		v.RunState = "running"
		// A new round replaces the previous failure: keeping its reason would
		// show a stale cause next to a request that is running now.
		v.Error = ""
		st.Conversations[c.ID] = v
		setExecutionPhase(st, c.ID, "running", "")
		return nil
	}); e != nil {
		if !errors.Is(e, context.Canceled) {
			m.stopFailed(c.ID, entry, client, "无法保存发送状态", false)
		}
		return
	}
	response, e := client.Call(ctx, pirpc.Command{Type: "prompt", Params: params})
	if e != nil {
		var rpc *pirpc.Error
		uncertain := errors.As(e, &rpc) && rpc.Delivery == pirpc.Uncertain
		m.stopFailed(c.ID, entry, client, "消息未能确认完成；请检查后明确恢复，不会自动重发", uncertain)
		return
	}
	var result struct {
		Disposition string `json:"disposition"`
	}
	_ = json.Unmarshal(response.Data, &result)
	m.mu.Lock()
	if entry.stopping {
		m.mu.Unlock()
		return
	}
	entry.acknowledged = true
	if result.Disposition == "handled" {
		entry.settled = true
	}
	e = m.store.Update(func(st *workbench.State) error {
		v := st.Conversations[c.ID]
		for i := range v.Messages {
			if v.Messages[i].ID == messageID && v.Messages[i].Delivery == "pending" {
				v.Messages[i].Delivery = "accepted"
			}
		}
		st.Conversations[c.ID] = v
		workbench.SyncConversationInteractionsFromMessages(st, c.ID)
		return nil
	})
	if e == nil && entry.settled {
		e = m.finishLocked(c.ID, entry)
	}
	m.mu.Unlock()
	if e != nil {
		m.stopFailed(c.ID, entry, client, "无法保存轮次状态，请检查存储后恢复", true)
		return
	}
	m.flushSettledInteractionAnswers(c.ID)
}

// Caller holds mu. A settled event alone cannot release an unacknowledged prompt.
func (m *Manager) finishLocked(id string, entry *instance) error {
	if entry.stopping || !entry.acknowledged || !entry.settled || !entry.busy {
		return nil
	}
	if entry.lastError {
		m.failed(id, failureMessage(entry.lastErrorDetail), false)
		entry.busy = false
		return nil
	}
	responseID := entry.responseID
	if responseID == "" {
		responseID = entry.lastResponseID
	}
	roundID := entry.messageID
	e := m.store.Update(func(st *workbench.State) error {
		c := st.Conversations[id]
		if c.RunState == "running" {
			c.RunState = "idle"
			for i := range c.Messages {
				if c.Messages[i].ID == entry.messageID || c.Messages[i].ID == entry.responseID {
					c.Messages[i].Delivery = "complete"
				}
			}
		}
		for i := range c.Messages {
			if c.Messages[i].ID == responseID {
				c.Messages[i].Kind = "summary"
				c.Messages[i].Delivery = "complete"
			}
		}
		st.Conversations[id] = c
		// The interaction decision happens at this exact boundary: a valid
		// block turns the round into a waiting state, never into a result.
		waiting := settleRoundInteraction(st, id, roundID, responseID)
		now := time.Now().UTC().Format(time.RFC3339)
		workbench.UpdateRound(st, id, roundID, func(r *workbench.Round) {
			if waiting {
				r.Phase = "awaiting_user"
			} else {
				r.Phase = "finished"
			}
			r.FinishedAt = now
		})
		// A settled run has no live extension waiter left: a dialog that was
		// never answered upstream must not keep blocking the task.
		workbench.ExpireNativeInteractions(st, id, "本轮已结束，原生等待请求已失效；请让 AI 重新发起")
		if waiting {
			awaitUser(st, id)
		} else {
			settleExecution(st, id, responseID, false)
		}
		return nil
	})
	if e == nil {
		entry.busy = false
	}
	return e
}
func (m *Manager) stopFailed(id string, entry *instance, client *pirpc.Client, message string, uncertain bool) {
	m.mu.Lock()
	if m.instances[id] != entry || entry.client != client || entry.dead || entry.stopping {
		m.mu.Unlock()
		return
	}
	entry.dead = true
	entry.runID = ""
	lifecycle := entry.lifecycle
	m.mu.Unlock()
	if lifecycle != nil {
		m.cleanupLifecycleForFailure(id, entry, client, message)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	_ = client.Close(ctx)
	result, waitErr := client.Wait(ctx)
	cancel()
	m.mu.Lock()
	if entry.stopping {
		m.mu.Unlock()
		return
	}
	if entry.lease != nil {
		_ = entry.lease.release(waitErr == nil && result.Reaped && result.CleanupError == nil)
		entry.lease = nil
	}
	entry.busy = false
	m.failed(id, message, uncertain)
	m.mu.Unlock()
}
func (m *Manager) release(id string, entry *instance, dead bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry.stopping || entry.lifecycle != nil {
		return
	}
	entry.busy = false
	entry.dead = entry.dead || dead
	if entry.lease != nil && (entry.client == nil || entry.lease.unused()) {
		_ = entry.lease.release(false)
		entry.lease = nil
	}
	if entry.client == nil {
		entry.runID = ""
		delete(m.instances, id)
	}
}
func (m *Manager) failed(id, message string, uncertain bool) {
	_ = m.store.Update(func(st *workbench.State) error {
		c := st.Conversations[id]
		if c.Stop.Blocks() {
			return context.Canceled
		}
		_, result, hasExecution := executionFor(*st, id)
		preserveResult := (uncertain && c.RunState == "idle") || (hasExecution && (result.Phase == "awaiting_review" || result.Phase == "confirmed"))
		c.RunState = "failed"
		c.StopAvailable = false
		if uncertain {
			c.RunState = "interrupted"
		}
		c.Error = message
		for i := range c.Messages {
			if c.Messages[i].Delivery == "pending" || c.Messages[i].Delivery == "accepted" {
				c.Messages[i].Delivery = "failed"
				if uncertain {
					c.Messages[i].Delivery = "uncertain"
				}
			}
		}
		phase := "failed"
		if uncertain {
			phase = "interrupted"
		}
		for i := range c.Rounds {
			if c.Rounds[i].Phase == "running" {
				c.Rounds[i].Failure = roundFailure(message, uncertain)
				c.Rounds[i].Phase = phase
				c.Rounds[i].FinishedAt = time.Now().UTC().Format(time.RFC3339)
			}
		}
		st.Conversations[id] = c
		// A failed run leaves no live pi extension waiter: pending native
		// dialogs expire instead of accepting a late answer for a new process.
		workbench.ExpireNativeInteractions(st, id, "原 pi 会话已结束或中断，原生请求失效；请让 AI 重新发起")
		workbench.SyncConversationInteractionsFromMessages(st, id)
		if !preserveResult {
			setExecutionPhase(st, id, phase, message)
		}
		return nil
	})
}
func (m *Manager) Close() error {
	m.mu.Lock()
	m.closed = true
	conversations := make([]string, 0, len(m.instances))
	for id := range m.instances {
		conversations = append(conversations, id)
	}
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
	defer func() {
		// Native waiters do not survive this process: expire them so a later
		// service instance never accepts a stale answer.
		if len(conversations) > 0 {
			_ = m.store.Update(func(st *workbench.State) error {
				for _, id := range conversations {
					workbench.ExpireNativeInteractions(st, id, "服务已关闭，原生请求失效")
				}
				return nil
			})
		}
	}()
	m.mu.Lock()
	owned := make(map[string]*instance)
	for id, entry := range m.instances {
		if entry.lifecycle != nil {
			owned[id] = entry
		}
	}
	m.mu.Unlock()
	var all error
	for id, entry := range owned {
		if e := m.finishLifecycleProcess(context.Background(), id, entry, entry.client, ""); e != nil {
			all = errors.Join(all, e)
		}
		entry.lifecycle.closeWitness()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, entry := range m.instances {
		if entry.lifecycle != nil {
			// Do not discard the durable writer claim when cleanup is unknown.
			if entry.lease != nil {
				all = errors.Join(all, entry.lease.release(false))
			}
			delete(m.instances, id)
			continue
		}
		confirmed := false
		if entry.client != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			result, e := entry.client.Wait(ctx)
			cancel()
			all = errors.Join(all, e, result.CleanupError)
			if !result.Reaped {
				all = errors.Join(all, errors.New("pi process not reaped"))
				continue
			}
			confirmed = e == nil && result.CleanupError == nil
		}
		if entry.lease != nil {
			all = errors.Join(all, entry.lease.release(confirmed))
			entry.lease = nil
		}
		delete(m.instances, id)
	}
	return all
}
