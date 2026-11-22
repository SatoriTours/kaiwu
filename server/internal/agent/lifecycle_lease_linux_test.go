package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/SatoriTours/kaiwu/server/internal/executionenv"
	"github.com/SatoriTours/kaiwu/server/internal/workbench"
)

func TestLifecycleJournalProtectsPreviewAndToolsAfterFlockDisappears(t *testing.T) {
	ctx := context.Background()
	m, _, _, repo := workspaceFixture(t)
	workspaceGit(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "fixture")
	s := m.store
	cmd := func(c workbench.Command) workbench.Receipt {
		t.Helper()
		c.Revision = s.Snapshot().Revision
		r, e := s.Command(c)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	tID := cmd(workbench.Command{Type: "add_task", OperationID: "journal-lock-task", ProjectID: "p", Request: "fixture"}).CreatedID
	cID := s.Snapshot().Tasks[tID].ConversationID
	profile := workbench.Profile{Provider: "fake", Model: "fake"}
	if err := s.Update(func(st *workbench.State) error {
		c := st.Conversations[cID]
		c.Profile = profile
		st.Conversations[cID] = c
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	receipt := cmd(workbench.Command{Type: "start_task", OperationID: "journal-lock-start", ProjectID: "p", TaskID: tID, ConversationID: cID})
	st := s.Snapshot()
	task := st.Tasks[tID]
	x, err := m.prepareWorkspace(ctx, task, st.Executions[task.ExecutionID])
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Update(func(st *workbench.State) error { st.Executions[x.ID] = x; return nil }); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(x.Workspace), "execution.lock")
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	var info syscall.Stat_t
	if err = syscall.Fstat(int(f.Fd()), &info); err != nil {
		t.Fatal(err)
	}
	r := workbench.LifecycleWriter{RunID: strings.Repeat("e", 32), BootID: "12345678-1234-1234-1234-123456789abc", RoundID: receipt.CreatedID, Owner: executionenv.Owner{ProjectID: "p", TaskID: tID, ConversationID: cID, ExecutionID: x.ID}, Lock: workbench.LifecycleLock{Path: path, Device: uint64(info.Dev), Inode: info.Ino}}
	if err = s.ReserveLifecycleWriter(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if err = m.Close(); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = workbench.Open(filepath.Join(m.cfg.DataDir, "db"), profile)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	reopened := New(ctx, s, m.cfg) // no lifecycle opt-in; old writer must still block
	defer reopened.Close()
	if s.Snapshot().Conversations[cID].RunState != "interrupted" {
		t.Fatal("fixture did not enter restart state")
	}
	if l, e := reopened.AcquirePreviewLease(ctx, tID); e == nil {
		_ = l.Release(true)
		t.Fatal("preview acquired exited host's flock")
	}
	if l, e := reopened.AcquireToolLease(ctx, "p", tID); e == nil {
		_ = l.Release(true)
		t.Fatal("project tool acquired exited host's flock")
	}
	if _, e := os.Stat(filepath.Join(filepath.Dir(path), "process-owner.json")); !os.IsNotExist(e) {
		t.Fatalf("refused writers changed legacy marker: %v", e)
	}
}
