package agent

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/SatoriTours/kaiwu/server/internal/workbench"
)

const stopUnproven = "停止未确认：无法核实原执行者已退出，工作区仍受保护；请检查服务和执行归属"
const stopPersistFailed = "停止状态未能保存；工作区仍受保护，请检查服务存储"

// SupportsTaskStop stays disabled until the runtime can prove ownership and
// exit of pi's native Bash, which uses a separate Linux process group.
func (m *Manager) SupportsTaskStop() bool {
	return m.cfg.LifecycleHelper != "" && m.lifecycleAvailable()
}

func (m *Manager) StopTask(cmd workbench.Command) (workbench.Receipt, error) {
	if !m.SupportsTaskStop() {
		return workbench.Receipt{}, workbench.Conflict("当前服务不能核实任务工具退出，不支持停止任务")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.store.Snapshot().Conversations[cmd.ConversationID]
	entry := m.instances[cmd.ConversationID]
	receipt, err := m.store.PreparedCommand(cmd, func() error {
		if m.closed || !m.lifecycleCapable(entry) {
			return workbench.Conflict("该任务没有已核实的受管运行，不能安全停止")
		}
		if m.reserved[cmd.TaskID] || m.reserved["project:"+cmd.ProjectID] || m.deliveryReserved[cmd.TaskID] {
			return workbench.Conflict("任务工作区正被保留，未停止其他执行者")
		}
		return nil
	})
	if err != nil || receipt.Replay || entry.stopping {
		return receipt, err
	}
	entry.stopping, entry.dead, entry.runID = true, true, ""
	if entry.cancelRun != nil {
		entry.cancelRun()
	}
	m.wg.Add(1)
	go m.stopTurn(c.ID, cmd.RoundID, entry, entry.runDone)
	return receipt, nil
}

func (m *Manager) stopTurn(id, round string, entry *instance, runDone <-chan struct{}) {
	defer m.wg.Done()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	problem := stopUnproven
	if waitStop(ctx, runDone) {
		m.mu.Lock()
		client := entry.client
		m.mu.Unlock()
		err := m.finishLifecycleProcess(ctx, id, entry, client, round)
		if err == nil {
			m.mu.Lock()
			if m.instances[id] == entry {
				delete(m.instances, id)
			}
			m.mu.Unlock()
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			problem = "停止未确认：等待原任务进程组退出凭证超时，工作区仍受保护"
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resolveStop(id, round, problem)
}

func waitStop(ctx context.Context, done <-chan struct{}) bool {
	if done == nil {
		return true
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// Caller serializes with dispatch and completion. If persistence is down,
// the durable stopping intent remains the gate; a restart can recheck it.
func (m *Manager) resolveStop(convID, roundID, problem string) {
	save := func(problem string) error {
		return m.store.Update(func(st *workbench.State) error {
			return workbench.ResolveTurnStop(st, convID, roundID, problem)
		})
	}
	if err := save(problem); err != nil {
		slog.Warn("could not persist task stop outcome")
		_ = save(stopPersistFailed)
	}
}

// A vacant pi PGID or lease cannot prove the original tool writers exited.
// Until restart has trusted writer evidence, preserve the stop's write gate.
func (m *Manager) recoverStops() {
	for _, c := range m.store.Snapshot().Conversations {
		if !c.Stop.Blocks() {
			continue
		}
		m.resolveStop(c.ID, c.Stop.RoundID, "停止未确认：服务重启后无法核实原工具进程归属及退出，工作区仍受保护")
	}
}
