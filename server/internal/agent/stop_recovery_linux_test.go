package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SatoriTours/kaiwu/server/internal/workbench"
)

func TestRecoverStopsWithoutTrustedOwnership(t *testing.T) {
	for _, tc := range []struct {
		name, phase, wantPhase string
		failSave               bool
	}{
		{name: "stopping", phase: "stopping", wantPhase: "unknown"},
		{name: "unknown", phase: "unknown", wantPhase: "unknown"},
		{name: "sqlite write fails", phase: "stopping", wantPhase: "stopping", failSave: true},
		{name: "no stop intent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			m, _, _, repo := workspaceFixture(t)
			workspaceGit(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "fixture")
			s := m.store
			command := func(cmd workbench.Command) workbench.Receipt {
				t.Helper()
				cmd.Revision = s.Snapshot().Revision
				r, err := s.Command(cmd)
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			taskID := command(workbench.Command{OperationID: "create-recover-stop", Type: "add_task", ProjectID: "p", Request: "fixture"}).CreatedID
			c := s.Snapshot().Conversations[s.Snapshot().Tasks[taskID].ConversationID]
			profile := workbench.Profile{Provider: "fake", Model: "fake"}
			if err := s.Update(func(st *workbench.State) error {
				c.Profile = profile
				st.Conversations[c.ID] = c
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			start := command(workbench.Command{OperationID: "start-recover-stop", Type: "start_task", ProjectID: "p", TaskID: taskID, ConversationID: c.ID})
			st := s.Snapshot()
			task := st.Tasks[taskID]
			x, err := m.prepareWorkspace(ctx, task, st.Executions[task.ExecutionID])
			if err != nil {
				t.Fatal(err)
			}
			c = st.Conversations[c.ID]
			root, err := m.sessionRoot(c)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(root, 0700); err != nil {
				t.Fatal(err)
			}
			c.SessionFile = filepath.Join(root, "original.jsonl")
			session, err := json.Marshal(map[string]any{"type": "session", "version": 3, "id": c.SessionID})
			if err != nil {
				t.Fatal(err)
			}
			session = append(session, '\n')
			kept := filepath.Join(x.Workspace, "preserved.txt")
			for path, body := range map[string]string{c.SessionFile: string(session), kept: "keep existing work"} {
				if err := os.WriteFile(path, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			// Historical fixture: the durable round was active when the host
			// exited. No current lock or visible pi process group remains.
			c.RunState, c.Messages[0].Delivery = "running", "accepted"
			x.Phase = "running"
			if err := s.Update(func(st *workbench.State) error {
				st.Conversations[c.ID], st.Executions[x.ID] = c, x
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if tc.phase != "" {
				command(workbench.Command{OperationID: "stored-stop", Type: "stop_task", ProjectID: "p", TaskID: taskID, ConversationID: c.ID, RoundID: start.CreatedID})
				if tc.phase == "unknown" {
					if err := s.Update(func(st *workbench.State) error {
						return workbench.ResolveTurnStop(st, c.ID, start.CreatedID, "旧停止状态未知")
					}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := m.Close(); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			cfg := m.cfg
			cfg.Program, err = os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			capture := filepath.Join(t.TempDir(), "prompts.jsonl")
			cfg.BaseArgs = []string{"-test.run=^TestFakePi$", "--"}
			cfg.ExtraEnv = []string{"KAIWU_AGENT_HELPER=1", "KAIWU_AGENT_PROMPT_CAPTURE=" + capture, "GORACE=atexit_sleep_ms=0"}
			s, err = workbench.Open(filepath.Join(cfg.DataDir, "db"), profile)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if tc.failSave {
				s.SetPersistBarrier(func(workbench.State) error { return errors.New("injected recovery write failure") })
			}
			reopened := New(ctx, s, cfg)
			defer reopened.Close()
			after := s.Snapshot()
			got := after.Conversations[c.ID]
			if tc.phase != "" && (!got.Stop.Blocks() || got.Stop.RoundID != start.CreatedID || got.Stop.Phase != tc.wantPhase || (!tc.failSave && !strings.Contains(got.Stop.Error, "归属"))) {
				t.Fatalf("recovery did not preserve pending write protection: %+v", got.Stop)
			}
			if tc.phase == "" && (got.Stop != nil || got.RunState != "interrupted") {
				t.Fatalf("ordinary restart changed: stop=%+v run=%s", got.Stop, got.RunState)
			}
			if got.SessionFile != c.SessionFile || got.SessionID != c.SessionID || after.Executions[x.ID].Workspace != x.Workspace {
				t.Fatal("recovery changed session/worktree identity")
			}
			for path, want := range map[string]string{got.SessionFile: string(session), kept: "keep existing work"} {
				if body, err := os.ReadFile(path); err != nil || string(body) != want {
					t.Fatalf("changed preserved file %s: %q (%v)", path, body, err)
				}
			}
			for _, path := range []string{capture, filepath.Join(root, "execution.lock"), filepath.Join(filepath.Dir(x.Workspace), "execution.lock")} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("restart replayed a prompt or touched a lease: %s (%v)", path, err)
				}
			}
			if reopened.Count() != 0 || len(got.Messages) != 1 || got.Rounds[0].Phase == "finished" ||
				after.Tasks[taskID].Status == "needs_confirmation" || after.Executions[x.ID].FinishedAt != "" {
				t.Fatal("restart launched a process or manufactured a finished result")
			}
			send := workbench.Command{OperationID: "new-intent-after-restart", Type: "send_message", ProjectID: "p", TaskID: taskID, ConversationID: c.ID, Text: "only new intent"}
			if tc.phase != "" {
				// Restore writes so a broken guard would genuinely be able
				// to accept a new command in the failed-save case.
				s.SetPersistBarrier(nil)
				if _, err := s.Command(send); err == nil {
					t.Fatal("blocked round admitted another prompt")
				}
				if l, err := reopened.AcquireToolLease(ctx, "p", taskID); err == nil {
					_ = l.Release(true)
					t.Fatal("blocked round handed the worktree to another writer")
				}
				return
			}
			r := command(send)
			if err := reopened.Send(c.ID, r.CreatedID); err != nil {
				t.Fatal(err)
			}
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				if next := s.Snapshot().Conversations[c.ID]; next.RunState == "idle" {
					body, err := os.ReadFile(capture)
					if err != nil || strings.Count(string(body), "\n") != 1 || !strings.Contains(string(body), "only new intent") ||
						next.SessionFile != c.SessionFile || s.Snapshot().Executions[x.ID].Workspace != x.Workspace {
						t.Fatalf("ordinary restart did not resume original identity with only the new prompt: %q (%v)", body, err)
					}
					return
				}
			}
			t.Fatal("ordinary restart did not settle a new prompt")
		})
	}
}
