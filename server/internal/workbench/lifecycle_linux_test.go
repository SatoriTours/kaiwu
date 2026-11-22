package workbench

import (
	"context"
	"encoding/binary"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SatoriTours/kaiwu/server/internal/executionenv"
	"golang.org/x/sys/unix"
)

func TestLifecycleWriterJournalFailsClosed(t *testing.T) {
	ctx := context.Background()
	db := filepath.Join(t.TempDir(), "test.sqlite")
	profile := Profile{Provider: "fake", Model: "fake"}
	s, err := Open(db, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	round, c, task, p, x, lock := seedLifecycleRun(t, s)
	run := strings.Repeat("a", 32)
	boot := "12345678-1234-1234-1234-123456789abc"
	r := LifecycleWriter{RunID: run, BootID: boot, RoundID: round, Owner: executionenv.Owner{ProjectID: p, TaskID: task, ConversationID: c, ExecutionID: x}, Lock: lock}
	if err = s.ReserveLifecycleWriter(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(db, profile)
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []LifecycleLock{lock, {Path: lock.Path, Device: 17, Inode: 41}, {Path: lock.Path + "-alias", Device: 17, Inode: 32}} {
		if err := s.CheckLifecycleWriter(ctx, check); err == nil {
			t.Fatalf("released a durable claim after host restart: %+v", check)
		}
	}
	state, err := s.LifecycleWriterForConversation(ctx, c)
	if err != nil || state == nil || state.RunID != run || state.Phase != "reserved" {
		t.Fatalf("reopen lost writer %+v %v", state, err)
	}
	if err := s.FinishLifecycleWriter(ctx, run, round, executionenv.CgroupExitReceipt{}); err == nil {
		t.Fatal("released worktree without trusted group-exit evidence")
	}
}

func TestLifecycleCommitRejectedAfterStopWins(t *testing.T) {
	// The Store transaction is the observable linearization point independent
	// from an RPC/transport receipt. A durable stop must beat a late grant.
	s, e := Open(filepath.Join(t.TempDir(), "db"), Profile{Provider: "fake", Model: "fake"})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	round, conv, task, project, execution, lock := seedLifecycleRun(t, s)
	id := executionenv.Identity{RunID: strings.Repeat("b", 32), BootID: "12345678-1234-1234-1234-123456789abc", Unit: "kaiwu-exec-" + strings.Repeat("b", 32) + ".service", InvocationID: strings.Repeat("c", 32)}
	id.ControlGroup = "/user.slice/" + id.Unit
	r := LifecycleWriter{RunID: id.RunID, BootID: id.BootID, RoundID: round, Owner: executionenv.Owner{ProjectID: project, TaskID: task, ConversationID: conv, ExecutionID: execution}, Lock: lock}
	ctx := context.Background()
	if e = s.ReserveLifecycleWriter(ctx, r); e != nil {
		t.Fatal(e)
	}
	bind := executionenv.CgroupBinding{Identity: id, Parent: executionenv.CgroupNode{Device: 1, Inode: 3}, Group: executionenv.CgroupNode{Device: 1, Inode: 4}}
	if e = s.BindLifecycleWriter(ctx, r.RunID, round, bind); e != nil {
		t.Fatal(e)
	}
	_, e = s.Command(Command{Type: "stop_task", OperationID: "test-stop-before-grant", ProjectID: project, TaskID: task, ConversationID: conv, RoundID: round})
	if e != nil {
		t.Fatal(e)
	}
	if !errors.Is(s.CommitLifecycleWriter(ctx, r.RunID, round, strings.Repeat("d", 64)), executionenv.ErrConflict) {
		t.Fatal("stopped round admitted a launch grant")
	}
}

func seedLifecycleRun(t *testing.T, s *Store) (round, c, task, p, x string, lock LifecycleLock) {
	t.Helper()
	command := func(cmd Command) Receipt {
		t.Helper()
		cmd.Revision = s.Snapshot().Revision
		r, e := s.Command(cmd)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	p = command(Command{Type: "add_project", OperationID: "journal-project", Name: "fixture", Path: filepath.Join(t.TempDir(), "repo")}).CreatedID
	task = command(Command{Type: "add_task", OperationID: "journal-task", ProjectID: p, Request: "fixture"}).CreatedID
	c = s.Snapshot().Tasks[task].ConversationID
	round = command(Command{Type: "start_task", OperationID: "journal-start", ProjectID: p, TaskID: task, ConversationID: c}).CreatedID
	x = s.Snapshot().Tasks[task].ExecutionID
	ws := filepath.Join(t.TempDir(), "worktree")
	if err := s.Update(func(st *State) error {
		v := st.Executions[x]
		v.Workspace = ws
		st.Executions[x] = v
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	lock = LifecycleLock{Path: filepath.Join(filepath.Dir(ws), "execution.lock"), Device: 17, Inode: 32}
	return
}

func TestLifecycleGrantLostAckAndExitWriteFailure(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "db"), Profile{Provider: "fake", Model: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	round, c, task, p, x, lock := seedLifecycleRun(t, s)
	i := executionenv.Identity{RunID: strings.Repeat("a", 32), BootID: "12345678-1234-1234-1234-123456789abc", InvocationID: strings.Repeat("b", 32)}
	i.Unit = "kaiwu-exec-" + i.RunID + ".service"
	i.ControlGroup = "/user.slice/" + i.Unit
	r := LifecycleWriter{RunID: i.RunID, BootID: i.BootID, RoundID: round, Owner: executionenv.Owner{ProjectID: p, TaskID: task, ConversationID: c, ExecutionID: x}, Lock: lock}
	if err := s.ReserveLifecycleWriter(ctx, r); err != nil {
		t.Fatal(err)
	}
	b := executionenv.CgroupBinding{Identity: i, Parent: executionenv.CgroupNode{Device: 1, Inode: 1}, Group: executionenv.CgroupNode{Device: 1, Inode: 2}}
	if err := s.BindLifecycleWriter(ctx, i.RunID, round, b); err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("f", 64)
	if err := s.CommitLifecycleWriter(ctx, i.RunID, round, digest); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(s.CommitLifecycleWriter(ctx, i.RunID, round, digest), executionenv.ErrConflict) {
		t.Fatal("missing ACK allowed a second authorization")
	}
	if _, err := s.Command(Command{Type: "stop_task", OperationID: "test-stop-after-grant", ProjectID: p, TaskID: task, ConversationID: c, RoundID: round}); err != nil {
		t.Fatal(err)
	}
	size := (len(i.Unit) + 1 + 3) &^ 3
	raw := make([]byte, 16+size)
	binary.NativeEndian.PutUint32(raw, 3)
	binary.NativeEndian.PutUint32(raw[4:], unix.IN_DELETE|unix.IN_ISDIR)
	binary.NativeEndian.PutUint32(raw[12:], uint32(size))
	copy(raw[16:], i.Unit)
	receipt := executionenv.CgroupExitReceipt{Binding: b, Watch: 3, Event: raw}
	s.SetPersistBarrier(func(State) error { return errors.New("injected stop persistence failure") })
	if err := s.FinishLifecycleWriter(ctx, i.RunID, round, receipt); err == nil {
		t.Fatal("exit write reported success despite SQLite barrier")
	}
	if err := s.CheckLifecycleWriter(ctx, lock); err == nil || !s.Snapshot().Conversations[c].Stop.Blocks() {
		t.Fatal("exit write failure released durable writer or stop state")
	}
	s.SetPersistBarrier(nil)
	if err := s.FinishLifecycleWriter(ctx, i.RunID, round, receipt); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckLifecycleWriter(ctx, lock); err != nil || s.Snapshot().Conversations[c].RunState != "interrupted" {
		t.Fatalf("verified exit did not publish state and release journal: %v", err)
	}
}
