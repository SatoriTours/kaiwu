package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/SatoriTours/kaiwu/server/internal/executionenv"
	"github.com/SatoriTours/kaiwu/server/internal/pirpc"
	"github.com/SatoriTours/kaiwu/server/internal/workbench"
)

type lifecycleRuntime struct {
	mu       sync.Mutex
	launch   *executionenv.TaskLaunch
	writer   workbench.LifecycleWriter
	proven   bool
	bound    atomic.Bool
	stopUnit func(context.Context, executionenv.CgroupBinding) error
}

func (m *Manager) newLifecycleLaunch(ctx context.Context, c workbench.Conversation, entry *instance, spec pirpc.LaunchSpec) (*lifecycleRuntime, pirpc.LaunchSpec, error) {
	_, x, ok := executionFor(m.store.Snapshot(), c.ID)
	if m.cfg.LifecycleHelper == "" || !ok || x.Workspace == "" || entry.messageID == "" {
		return nil, spec, nil
	}
	if !executionenv.TaskUnitSupported() || entry.lease == nil {
		return nil, spec, executionenv.ErrUnavailable
	}
	boot, err := executionenv.LifecycleBootID()
	if err != nil {
		return nil, spec, err
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, spec, executionenv.ErrUnavailable
	}
	run := hex.EncodeToString(random[:])
	i := executionenv.Identity{RunID: run, BootID: boot, Unit: "kaiwu-exec-" + run + ".service"}
	l, err := executionenv.PrepareTaskLaunch(i, entry.messageID, m.cfg.LifecycleHelper, m.cfg.LifecycleRuntimeMax)
	if err != nil {
		return nil, spec, err
	}
	fail := true
	defer func() {
		if fail {
			l.CloseListener()
		}
	}()
	key, err := entry.lease.lifecycleLock(filepath.Dir(x.Workspace))
	if err != nil {
		return nil, spec, err
	}
	r := workbench.LifecycleWriter{RunID: run, BootID: boot, RoundID: entry.messageID, Owner: executionenv.Owner{ProjectID: c.ProjectID, TaskID: c.TaskID, ConversationID: c.ID, ExecutionID: x.ID}, Lock: key}
	if trace := m.cfg.lifecycleTrace; trace != nil {
		trace(i) // isolation tests retain exact resource identities
	}
	if err := m.store.ReserveLifecycleWriter(ctx, r); err != nil {
		return nil, spec, err
	}
	// The durable cgroup claim replaces, rather than masquerades as, the
	// legacy pending PGID marker. The original flock remains held.
	if err := entry.lease.noProcess(); err != nil {
		return nil, spec, err
	}
	proxy := pirpc.LaunchSpec{Program: "/usr/bin/systemd-run", Args: l.Args, Dir: spec.Dir, Env: lifecycleProxyEnvironment()}
	fail = false
	stopUnit := m.cfg.lifecycleStopUnit
	if stopUnit == nil {
		stopUnit = executionenv.StopTaskUnit
	}
	return &lifecycleRuntime{launch: l, writer: r, stopUnit: stopUnit}, proxy, nil
}
func lifecycleProxyEnvironment() []string {
	env := []string{"PATH=/usr/bin:/bin"}
	for _, k := range []string{"HOME", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func (r *lifecycleRuntime) connect(ctx context.Context, m *Manager, entry *instance, spec pirpc.LaunchSpec) error {
	defer r.launch.CloseListener()
	return r.launch.Connect(ctx, executionenv.GateSpec{Program: spec.Program, Dir: spec.Dir, Args: spec.Args, Env: spec.Env}, func(b executionenv.CgroupBinding) error {
		if err := m.store.BindLifecycleWriter(ctx, r.writer.RunID, r.writer.RoundID, b); err != nil {
			return err
		}
		r.bound.Store(true)
		return m.store.Update(func(st *workbench.State) error {
			c := st.Conversations[r.writer.Owner.ConversationID]
			if workbench.ActiveRoundID(c) != r.writer.RoundID || c.Stop.Blocks() {
				return workbench.Conflict("任务轮次已变化")
			}
			c.StopAvailable = true
			st.Conversations[c.ID] = c
			return nil
		})
	}, func(digest string, send func() error) error {
		if before := m.cfg.lifecycleBeforeGrant; before != nil {
			before()
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if ctx.Err() != nil || m.closed || entry.stopping || entry.dead {
			return executionenv.ErrConflict
		}
		if err := m.store.CommitLifecycleWriter(ctx, r.writer.RunID, r.writer.RoundID, digest); err != nil {
			return err
		}
		return send()
	})
}

func (r *lifecycleRuntime) stop(ctx context.Context, commit func(executionenv.CgroupExitReceipt) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.proven {
		return nil
	}
	r.launch.CloseListener()
	w := r.launch.Watch
	if w == nil {
		return executionenv.ErrUnavailable
	}
	proof, err := w.Stop(ctx, func(ctx context.Context) error {
		return r.stopUnit(ctx, r.launch.Binding)
	})
	if err != nil {
		return err
	}
	if err := commit(proof); err != nil {
		return err
	}
	r.proven = true
	r.bound.Store(false)
	r.launch.CloseControl()
	w.Close()
	return nil
}

func (r *lifecycleRuntime) closeWitness() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.launch.CloseListener()
	r.launch.CloseControl()
	if r.launch.Watch != nil {
		r.launch.Watch.Close()
	}
}

func (m *Manager) finishLifecycleProcess(parent context.Context, id string, entry *instance, client *pirpc.Client, round string) error {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	r := entry.lifecycle
	if err := r.stop(ctx, func(proof executionenv.CgroupExitReceipt) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		proofRound := round
		if proofRound == "" {
			proofRound = r.writer.RoundID
		}
		if err := m.store.FinishLifecycleWriter(ctx, r.writer.RunID, proofRound, proof); err != nil {
			return err
		}
		if entry.lease != nil {
			if err := entry.lease.releaseStopped(); err != nil {
				return err
			}
			entry.lease = nil
		}
		if round != "" && m.instances[id] == entry {
			delete(m.instances, id)
		}
		return nil
	}); err != nil {
		return err
	}
	if client != nil {
		// Drain the transport separately: its PID and return code are not
		// attributed writes, and do not replace the unit exit observation.
		_ = client.Close(ctx)
		_, _ = client.Wait(ctx)
	}
	return nil
}

func (m *Manager) cleanupLifecycleForFailure(id string, entry *instance, client *pirpc.Client, detail string) {
	err := m.finishLifecycleProcess(context.Background(), id, entry, client, "")
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry.stopping || m.instances[id] != entry {
		return
	}
	if err != nil {
		// Keep the durable journal and lock. A later approved stop can only
		// reobserve the original unit with a valid witness.
		detail = stopUnproven
	}
	m.failed(id, detail, true)
	if err == nil && m.instances[id] == entry {
		delete(m.instances, id)
	}
}

func (m *Manager) lifecycleAvailable() bool { return executionenv.TaskUnitSupported() }

func (m *Manager) lifecycleCapable(entry *instance) bool {
	return entry != nil && entry.lifecycle != nil && entry.lifecycle.bound.Load()
}

// RecoverLifecycleForIntent runs only for a new authenticated user turn. Boot
// never starts or signals a previous unit, and missing proof is not absence.
func (m *Manager) RecoverLifecycleForIntent(cmd workbench.Command) error {
	if cmd.Type == "send_message" && ((strings.TrimSpace(cmd.Text) == "" && len(cmd.Attachments) == 0) || utf8.RuneCountInString(cmd.Text) > 5000 || !utf8.ValidString(cmd.Text)) {
		return workbench.Invalid("消息为空或过长")
	}
	if len(cmd.OperationID) < 3 || len(cmd.OperationID) > 100 {
		return workbench.Invalid("操作标识无效")
	}
	if _, err := m.store.Operation(cmd.OperationID); err == nil {
		return nil // a replay only queries its original receipt
	} else if !isWorkbenchMissing(err) {
		return err
	}
	ctx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
	defer cancel()
	m.mu.Lock()
	st := m.store.Snapshot()
	t, found := st.Tasks[cmd.TaskID]
	conv := st.Conversations[cmd.ConversationID]
	if conv.ID == "" && found && cmd.Type == "start_task" {
		conv = st.Conversations[t.ConversationID]
	}
	if conv.TaskID == "" || conv.ProjectID != cmd.ProjectID || (cmd.TaskID != "" && conv.TaskID != cmd.TaskID) {
		m.mu.Unlock()
		return nil // ordinary admission returns the precise validation error
	}
	if m.instances[conv.ID] != nil {
		m.mu.Unlock()
		return nil
	}
	r, err := m.store.LifecycleWriterForConversation(ctx, conv.ID)
	if err != nil || r == nil {
		m.mu.Unlock()
		return err
	}
	if m.closed || !m.lifecycleAvailable() || r.Binding.Identity.InvocationID == "" ||
		m.reserved[conv.TaskID] || m.reserved["project:"+conv.ProjectID] || m.deliveryReserved[conv.TaskID] ||
		workbench.TaskMerging(st, conv.TaskID) || workbench.DeliveryActive(st.Deliveries[conv.TaskID].Phase) {
		m.mu.Unlock()
		return workbench.Conflict(stopUnproven)
	}
	if err := m.store.ValidateLifecycleIntent(cmd, conv.ID); err != nil {
		m.mu.Unlock()
		return err
	}
	m.reserved[conv.TaskID] = true
	m.wg.Add(1)
	m.mu.Unlock()
	defer m.wg.Done()
	defer func() { m.mu.Lock(); delete(m.reserved, conv.TaskID); m.mu.Unlock() }()
	parent := filepath.Dir(r.Lock.Path)
	l, err := openLeaseChecked(parent, "execution.lock", "process-owner.json", false, func(f *os.File) error {
		key, e := lifecycleFileKey(f, parent)
		if e != nil || key != r.Lock {
			return workbench.Conflict(stopUnproven)
		}
		saved, e := m.store.LifecycleWriterForConversation(ctx, conv.ID)
		if e != nil || saved == nil || saved.RunID != r.RunID || saved.Binding != r.Binding {
			return workbench.Conflict(stopUnproven)
		}
		return nil
	})
	if err != nil {
		return workbench.Conflict(stopUnproven)
	}
	defer l.file.Close()
	proof, err := executionenv.ObserveCgroupRemoval(ctx, r.Binding, func(ctx context.Context) error {
		return executionenv.StopTaskUnit(ctx, r.Binding)
	})
	if err != nil {
		return workbench.Conflict(stopUnproven)
	}
	round := r.RoundID
	if conv.Stop.Blocks() {
		round = conv.Stop.RoundID
	}
	if err := m.store.FinishLifecycleWriter(ctx, r.RunID, round, proof); err != nil {
		return workbench.Conflict(stopPersistFailed)
	}
	return nil
}

func isWorkbenchMissing(err error) bool {
	var e *workbench.Error
	return errors.As(err, &e) && e.Code == "not_found"
}

func (m *Manager) monitorLifecycle(id string, entry *instance, client *pirpc.Client) {
	r := entry.lifecycle
	if r == nil || r.launch.PiExit == nil {
		return
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		select {
		case <-m.ctx.Done():
		case result := <-r.launch.PiExit:
			detail := "受管 pi 控制连接已断开，正在核对原组退出"
			if result == executionenv.GatePiExited {
				detail = "受管 pi 直接进程已退出，正在核对原组退出"
			}
			m.stopFailed(id, entry, client, detail, true)
		}
	}()
}
