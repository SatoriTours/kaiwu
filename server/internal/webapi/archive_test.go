package webapi

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/SatoriTours/kaiwu/server/internal/workbench"
)

func TestArchiveSocketSnapshotAndLivePatch(t *testing.T) {
	api := newSubagentAPI(t)
	if err := api.store.Update(func(st *workbench.State) error {
		task := st.Tasks[api.task]
		task.Status = "needs_confirmation"
		task.ExecutionID = "x"
		st.Tasks[task.ID] = task
		c := st.Conversations[api.conversation]
		c.RunState = "idle"
		r := &c.Rounds[len(c.Rounds)-1]
		r.Phase = "finished"
		r.FinishedAt = "2026-10-24T10:00:00Z"
		st.Conversations[c.ID] = c
		st.Executions["x"] = workbench.Execution{ID: "x", ConversationID: c.ID, TaskID: task.ID, Phase: "awaiting_review", FinishedAt: r.FinishedAt}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	writer := api.socket(t)
	run := func(typ string) {
		t.Helper()
		cmd := workbench.Command{OperationID: "socket-" + typ, ProjectID: api.project, TaskID: api.task, Type: typ, Revision: api.store.Snapshot().Revision}
		if typ == "confirm_result" {
			cmd.ConversationID = api.conversation
			cmd.RoundID = api.round
		}
		socketSend(t, writer, typ, "commands", cmd)
		if reply := socketReadReply(t, writer, typ); reply["status"] != float64(200) {
			t.Fatal(reply)
		}
	}
	run("confirm_result")
	observer := api.socket(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	read := func() map[string]any {
		t.Helper()
		_, body, err := observer.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err = json.Unmarshal(body, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	snapshot := func(archived bool) {
		t.Helper()
		socketSend(t, observer, "sync", "sync", map[string]int{"after": 0})
		msg := read()
		if msg["type"] != "snapshot" {
			t.Fatal(msg)
		}
		task := msg["state"].(map[string]any)["tasks"].(map[string]any)[api.task].(map[string]any)
		if task["archived"] != archived || task["conversationId"] != api.conversation || task["status"] != "completed" {
			t.Fatal(task)
		}
		if reply := socketReadReply(t, observer, "sync"); reply["status"] != float64(200) {
			t.Fatal(reply)
		}
	}
	snapshot(false)
	for _, typ := range []string{"archive_task", "restore_task"} {
		run(typ)
		msg := read()
		if msg["type"] != "patch" {
			t.Fatal(msg)
		}
		found := false
		for _, raw := range msg["ops"].([]any) {
			op := raw.(map[string]any)
			if reflect.DeepEqual(op["path"], []any{"tasks", api.task, "archived"}) && op["value"] == (typ == "archive_task") {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s not synchronized: %#v", typ, msg)
		}
		snapshot(typ == "archive_task")
	}
}
