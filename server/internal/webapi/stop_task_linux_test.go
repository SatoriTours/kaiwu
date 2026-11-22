package webapi

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestSocketStopTaskUnavailableWithoutTrustedWriterOwnership(t *testing.T) {
	f := newSocketFixture(t, true)
	conn := f.dial(t)
	f.createTask(t, conn)
	f.command(t, conn, "start", map[string]any{"operationId": "start-test-stop", "type": "start_task", "projectId": f.project, "taskId": f.task, "conversationId": f.conversation})
	f.waitFor(t, "active prompt", func() bool { return f.prompts(t) == 1 })
	c := f.store.Snapshot().Conversations[f.conversation]
	id := c.Rounds[len(c.Rounds)-1].ID
	_, err := f.tryCall(t, conn, "stop", "commands", map[string]any{"operationId": "unsafe-to-stop", "type": "stop_task", "projectId": f.project, "taskId": f.task, "conversationId": f.conversation, "roundId": id})
	if err == nil || !strings.Contains(err.Error(), "503") || !strings.Contains(err.Error(), "stop_task_unavailable") {
		t.Fatalf("expected unavailable without trusted tool ownership, got %v", err)
	}
	if _, err := f.tryCall(t, conn, "lookup", "operations/unsafe-to-stop", nil); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("unsafe stop must not be persisted: %v", err)
	}
	if err := os.WriteFile(f.barrier, []byte("release"), 0600); err != nil {
		t.Fatal(err)
	}
	f.waitFor(t, "unchanged active round to settle", func() bool { return f.store.Snapshot().Tasks[f.task].Status == "needs_confirmation" })
	got := f.store.Snapshot().Conversations[f.conversation]
	if got.Rounds[len(got.Rounds)-1].ID != id || f.prompts(t) != 1 {
		t.Fatal("refused command changed the round")
	}
}

// The opt-in fixture uses the actual user manager, never an injected mock
// capability. It is separate from the no-listener temporary .91 combination.
func TestSocketManagedStopDroppedReceiptAndOriginalContext(t *testing.T) {
	helper := os.Getenv("KAIWU_STOP_LOCAL_GATE_HELPER")
	if helper == "" {
		t.Skip("explicit local managed-loopback fixture not configured")
	}
	f := newSocketFixtureWithLifecycle(t, true, helper)
	conn := f.dial(t)
	f.createTask(t, conn)
	f.command(t, conn, "managed-start", map[string]any{"type": "start_task", "operationId": "managed-ws-start", "projectId": f.project, "taskId": f.task, "conversationId": f.conversation})
	f.waitFor(t, "native stop capability and prompt", func() bool {
		return f.prompts(t) == 1 && f.store.Snapshot().Conversations[f.conversation].StopAvailable
	})
	st := f.store.Snapshot()
	c := st.Conversations[f.conversation]
	old := c.Rounds[len(c.Rounds)-1].ID
	want := identityFromState(t, snapshotMap(t, st), f.task)
	payload := map[string]any{"type": "stop_task", "operationId": "managed-ws-stop", "projectId": f.project, "taskId": "different-task", "conversationId": f.conversation, "roundId": old}
	if _, err := f.tryCall(t, conn, "other", "commands", payload); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("cross-task stop accepted or wrong error: %v", err)
	}
	payload["taskId"] = f.task
	frame, err := json.Marshal(map[string]any{"id": "drop-receipt", "method": "commands", "body": payload})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, frame); err != nil {
		t.Fatal(err)
	}
	f.waitFor(t, "stop receipt persisted", func() bool { _, err := f.store.Operation("managed-ws-stop"); return err == nil })
	_ = conn.CloseNow() // deliberately discard, then query the durable receipt
	fresh := f.dial(t)
	receipt := f.call(t, fresh, "lookup", "operations/managed-ws-stop", nil)
	replay := f.call(t, fresh, "replay-original", "commands", payload)
	if receipt["type"] != "stop_task" || receipt["roundId"] != old || !reflect.DeepEqual(receipt, replay) {
		t.Fatalf("lost/replayed receipt changed: %+v / %+v", receipt, replay)
	}
	f.waitFor(t, "interrupted by native group proof", func() bool {
		c := f.store.Snapshot().Conversations[f.conversation]
		return c.Stop != nil && c.Stop.Phase == "stopped" && c.RunState == "interrupted" && f.manager.Count() == 0
	})
	f.command(t, fresh, "managed-continue", map[string]any{"type": "send_message", "operationId": "managed-ws-continue", "projectId": f.project, "taskId": f.task, "conversationId": f.conversation, "text": "本次仅执行新要求"})
	f.waitFor(t, "new managed prompt", func() bool { return f.prompts(t) == 2 })
	payload["operationId"] = "managed-ws-stale"
	if _, err := f.tryCall(t, fresh, "late-old", "commands", payload); err == nil || !strings.Contains(err.Error(), "409") {
		t.Fatalf("old stop must not target new run: %v", err)
	}
	if err := os.WriteFile(f.barrier, []byte("release"), 0600); err != nil {
		t.Fatal(err)
	}
	f.waitFor(t, "new managed prompt finishes", func() bool { return f.store.Snapshot().Tasks[f.task].Status == "needs_confirmation" })
	if err := want.check(identityFromState(t, f.snapshotOverSocket(t, fresh), f.task)); err != nil {
		t.Fatal(err)
	}
	if f.prompts(t) != 2 {
		t.Fatal("stop replay sent an extra prompt")
	}
}
