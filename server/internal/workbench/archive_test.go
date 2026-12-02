package workbench

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

func archiveCommand(s *Store, typ string) Command {
	return Command{Type: typ, OperationID: "op-" + typ, ProjectID: "p", TaskID: "t", Revision: s.Snapshot().Revision}
}

func confirmArchiveFixture(t *testing.T, s *Store) {
	t.Helper()
	cmd := archiveCommand(s, "confirm_result")
	cmd.ConversationID = "c"
	cmd.RoundID = "r1"
	if _, err := s.Command(cmd); err != nil {
		t.Fatal(err)
	}
}

// Exercise a previously persisted state body with no archived property.
func TestArchiveLegacyStateAndDurableReplay(t *testing.T) {
	s := ackFixture(t)
	if err := s.Update(func(st *State) error {
		c := st.Conversations["c"]
		p := st.Projects["p"]
		p.StorageMode = "legacy"
		st.Projects["p"] = p
		c.SessionID = "same-session"
		c.SessionFile = "history"
		c.RunState = "interrupted"
		c.Messages = []Message{{ID: "prompt", Role: "user", Text: "original", Delivery: "complete"}}
		st.Conversations["c"] = c
		x := st.Executions["x"]
		x.Branch = "feature"
		x.Workspace = "worktree"
		st.Executions["x"] = x
		st.TaskGit["t"] = GitStatus{TaskID: "t", State: "unmerged", CanMerge: true}
		st.Topics = []Topic{{ID: "topic", ProjectID: "p", Name: "original"}}
		task := st.Tasks["t"]
		task.TopicID = "topic"
		st.Tasks["t"] = task
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	confirmArchiveFixture(t, s)
	// Tool-free chat after a confirmation must not make the accepted result disappear.
	if err := s.Update(func(st *State) error {
		c := st.Conversations["c"]
		c.Rounds = append(c.Rounds, Round{ID: "chat", Phase: "answered"})
		st.Conversations["c"] = c
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	before := s.Snapshot()
	if _, err := s.db.Exec("UPDATE state SET body=json_remove(body,'$.tasks.t.archived') WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.dataDir, "db")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopen := func() *Store {
		t.Helper()
		db, err := Open(path, Profile{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	s = reopen()
	check := func(st State, want bool) {
		t.Helper()
		task := jsonValue(st.Tasks["t"]).(map[string]any)
		if got := task["archived"]; got != want {
			t.Fatalf("archived=%v, want %t (explicit boolean)", got, want)
		}
		expected := jsonValue(before).(map[string]any)
		expected["tasks"].(map[string]any)["t"].(map[string]any)["archived"] = want
		got := jsonValue(st).(map[string]any)
		for _, key := range []string{"revision", "structureRevision"} {
			delete(got, key)
			delete(expected, key)
		}
		if !reflect.DeepEqual(got, expected) {
			t.Fatal("archive/restore changed more than the presentation flag", got)
		}
	}
	check(s.Snapshot(), false)
	archive := archiveCommand(s, "archive_task")
	receipt, err := s.Command(archive)
	if err != nil {
		t.Fatal(err)
	}
	check(s.Snapshot(), true)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = reopen()
	check(s.Snapshot(), true)
	restore := archiveCommand(s, "restore_task")
	if _, err := s.Command(restore); err != nil {
		t.Fatal(err)
	}
	check(s.Snapshot(), false)
	rev := s.Snapshot().Revision
	if replay, err := s.Command(archive); err != nil || !replay.Replay || replay.Revision != receipt.Revision || s.Snapshot().Revision != rev {
		t.Fatalf("old receipt changed restored state: %+v %v", replay, err)
	}
	check(s.Snapshot(), false)
	restore.OperationID = archive.OperationID
	if _, err := s.Command(restore); err == nil {
		t.Fatal("operation ID reused with a different intent")
	}
}

func TestArchiveAdmissionChecksLiveTask(t *testing.T) {
	for _, name := range []string{"cross project", "restore cross project", "unconfirmed", "missing confirmation", "wrong execution", "new failed round", "pending optional question", "answer not sent", "uncertain later chat", "delivery acceptance", "merge active", "merge needs check", "stop unresolved", "conversation starting", "subagent running"} {
		t.Run(name, func(t *testing.T) {
			s := ackFixture(t)
			if name != "unconfirmed" {
				confirmArchiveFixture(t, s)
			}
			cmd := archiveCommand(s, "archive_task")
			initial := s.Snapshot()
			cmd.StructureRevision = &initial.StructureRevision
			if err := s.Update(func(st *State) error {
				c := st.Conversations["c"]
				switch name {
				case "cross project", "restore cross project":
					st.Projects["other"] = Project{ID: "other"}
					cmd.ProjectID = "other"
					if name == "restore cross project" {
						cmd.Type = "restore_task"
					}
				case "missing confirmation":
					c.Rounds = nil
				case "wrong execution":
					x := st.Executions["x"]
					x.TaskID = "other"
					st.Executions["x"] = x
				case "new failed round":
					c.Rounds = append(c.Rounds, Round{ID: "new", Phase: "failed"})
				case "pending optional question":
					c.Interactions = []InteractionRequest{{ID: "q", Status: InteractionPending}}
				case "answer not sent":
					c.Interactions = []InteractionRequest{{ID: "q", Status: InteractionAnswered, Response: &InteractionResponse{Delivery: DeliveryNotSent}}}
				case "uncertain later chat":
					c.Rounds = append(c.Rounds, Round{ID: "chat", Phase: "answered"})
					c.Interactions = []InteractionRequest{{ID: "q", RoundID: "chat", Status: InteractionAnswered, Response: &InteractionResponse{Delivery: DeliveryUncertain}}}
				case "delivery acceptance":
					st.Deliveries["t"] = DeliverySummary{Phase: "awaiting_acceptance"}
				case "merge active", "merge needs check":
					phase := "committing"
					if name == "merge needs check" {
						phase = "needs_check"
					}
					st.Merges["op"] = MergeOperation{TaskID: "t", Phase: phase}
				case "stop unresolved":
					c.Stop = &TurnStop{Phase: "unknown"}
				case "conversation starting":
					c.RunState = "starting"
				case "subagent running":
					st.Subagents["child"] = SubagentSummary{TaskID: "t", Status: SubagentStatusRunning}
				}
				st.Conversations["c"] = c
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			before := s.Snapshot()
			_, err := s.Command(cmd)
			var domain *Error
			want := "conflict"
			if cmd.ProjectID == "other" {
				want = "not_found"
			}
			if !errors.As(err, &domain) || domain.Code != want {
				t.Fatalf("wanted %s, got %v", want, err)
			}
			if !reflect.DeepEqual(s.Snapshot(), before) {
				t.Fatal("refused archive mutated state")
			}
		})
	}
}

func TestArchiveRejectsMismatchedIdentityWithoutWriting(t *testing.T) {
	for _, tc := range []struct{ name, command, code string }{
		{"task key on archive", "archive_task", "not_found"},
		{"task key on restore", "restore_task", "not_found"},
		{"project key", "restore_task", "not_found"},
		{"execution key", "archive_task", "conflict"},
		{"missing execution", "archive_task", "conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := ackFixture(t)
			confirmArchiveFixture(t, s)
			if err := s.Update(func(st *State) error {
				switch tc.name {
				case "task key on archive", "task key on restore":
					task, conv, x := st.Tasks["t"], st.Conversations["c"], st.Executions["x"]
					task.ID, conv.TaskID, x.TaskID = "neighbor", "neighbor", "neighbor"
					task.Archived = tc.command == "restore_task"
					st.Tasks["t"], st.Conversations["c"], st.Executions["x"] = task, conv, x
					st.Projects["other"] = Project{ID: "other"}
					st.Tasks["neighbor"] = Task{ID: "neighbor", ProjectID: "other", Title: "keep"}
				case "project key":
					st.Projects["p"] = Project{ID: "other"}
				case "execution key":
					x := st.Executions["x"]
					x.ID = "different"
					st.Executions["x"] = x
				case "missing execution":
					delete(st.Executions, "x")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			before := s.Snapshot()
			cmd := archiveCommand(s, tc.command)
			_, err := s.Command(cmd)
			var domain *Error
			if !errors.As(err, &domain) || domain.Code != tc.code {
				t.Errorf("wanted %s, got %v", tc.code, err)
			}
			if !reflect.DeepEqual(before, s.Snapshot()) {
				t.Error("refusal changed a record or revision")
			}
			_, err = s.Operation(cmd.OperationID)
			if !errors.As(err, &domain) || domain.Code != "not_found" {
				t.Errorf("expected no saved receipt, got %v", err)
			}
		})
	}
}
