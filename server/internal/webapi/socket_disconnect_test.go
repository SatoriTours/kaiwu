package webapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SatoriTours/kaiwu/server/internal/agent"
	"github.com/SatoriTours/kaiwu/server/internal/workbench"
	"github.com/coder/websocket"
)

// commandedStatus is the set of socket reply statuses the product returns for
// an accepted command. Anything else, including an empty body or an undecodable
// payload, is a failure for the caller.
func commandedStatus(status int, payload map[string]any) error {
	if status != 200 && status != 202 {
		return fmt.Errorf("socket reply status %d: %v", status, payload)
	}
	if payload == nil {
		return errors.New("socket reply carried no payload")
	}
	return nil
}

// runIdentity is the stable server-side identity a reconnecting client must
// read back over the socket. Mismatched fields are an error, never a warning.
type runIdentity struct {
	Task         string
	Conversation string
	Execution    string
	SessionID    string
	SessionFile  string
	Workspace    string
	Status       string
}

func (want runIdentity) check(got runIdentity) error {
	for _, field := range []struct{ name, want, got string }{
		{"task", want.Task, got.Task},
		{"conversation", want.Conversation, got.Conversation},
		{"execution", want.Execution, got.Execution},
		{"sessionId", want.SessionID, got.SessionID},
		{"sessionFile", want.SessionFile, got.SessionFile},
		{"workspace", want.Workspace, got.Workspace},
	} {
		if field.want != field.got {
			return fmt.Errorf("%s identity changed: want %q got %q", field.name, field.want, field.got)
		}
	}
	return nil
}

func snapshotMap(t *testing.T, state workbench.State) map[string]any {
	t.Helper()
	body, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}

func identityFromState(t *testing.T, state map[string]any, taskID string) runIdentity {
	t.Helper()
	tasks, ok := state["tasks"].(map[string]any)
	if !ok {
		t.Fatal("state carries no tasks map")
	}
	task, ok := tasks[taskID].(map[string]any)
	if !ok {
		t.Fatalf("state carries no task %s", taskID)
	}
	conversationID := fmt.Sprint(task["conversationId"])
	executions, _ := state["executions"].(map[string]any)
	execution, ok := executions[fmt.Sprint(task["executionId"])].(map[string]any)
	if !ok {
		t.Fatal("state carries no execution for the task")
	}
	conversations, _ := state["conversations"].(map[string]any)
	conversation, ok := conversations[conversationID].(map[string]any)
	if !ok {
		t.Fatal("state carries no conversation for the task")
	}
	return runIdentity{
		Task:         taskID,
		Conversation: conversationID,
		Execution:    fmt.Sprint(task["executionId"]),
		SessionID:    fmt.Sprint(conversation["sessionId"]),
		SessionFile:  fmt.Sprint(conversation["sessionFile"]),
		Workspace:    fmt.Sprint(execution["workspace"]),
		Status:       fmt.Sprint(task["status"]),
	}
}

// socketFixture runs the real HTTP/WebSocket surface against an isolated
// SQLite store, a temporary Git repository and the controlled fake pi binary.
type socketFixture struct {
	server       *httptest.Server
	store        *workbench.Store
	manager      *agent.Manager
	headers      http.Header
	client       *http.Client
	repo         string
	capture      string
	barrier      string
	program      string
	project      string
	task         string
	conversation string
}

func newSocketFixture(t *testing.T, barrier bool) *socketFixture {
	return newSocketFixtureWithLifecycle(t, barrier, "")
}

func newSocketFixtureWithLifecycle(t *testing.T, barrier bool, helper string) *socketFixture {
	t.Helper()
	root := t.TempDir()
	program := filepath.Join(root, "fakepi")
	build := exec.Command("go", "build", "-o", program, "../agent/testdata/fakepi")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fakepi: %v %s", err, out)
	}
	repo := filepath.Join(root, "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	gitEnv := append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = gitEnv
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-b", "main", "--template=")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "README.md")
	git("commit", "-q", "-m", "baseline")

	store, err := workbench.Open(filepath.Join(root, "db"), workbench.Profile{Provider: "fake", Model: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	// Cleanups run LIFO: barrier release first, then the agent, then the
	// server and finally the store, so no helper outlives its store.
	t.Cleanup(func() { store.Close() })
	capture := filepath.Join(root, "prompts.log")
	f := &socketFixture{store: store, client: &http.Client{Timeout: 10 * time.Second}, repo: repo, capture: capture, program: program}
	owner, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	cfg := Config{Context: owner, Token: strings.Repeat("t", 32), AgentAvailable: true, Assets: os.DirFS("../../../apps/web/dist")}
	var handler http.Handler
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	t.Cleanup(f.server.Close)
	cfg.Host = strings.TrimPrefix(f.server.URL, "http://")
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		t.Fatal(err)
	}
	env := []string{"KAIWU_AGENT_PROMPT_CAPTURE=" + capture}
	if barrier {
		f.barrier = filepath.Join(root, "release")
		env = append(env, "KAIWU_AGENT_BARRIER="+f.barrier)
	}
	f.manager = agent.New(owner, store, agent.Config{Program: program, DataDir: dataDir, ExtraEnv: env, LifecycleHelper: helper, LifecycleRuntimeMax: 70 * time.Second})
	t.Cleanup(func() { f.manager.Close() })
	if f.barrier != "" {
		// Registered after the manager so it is released before the agent
		// closes, even when the test fails early.
		t.Cleanup(func() { _ = os.WriteFile(f.barrier, []byte("release"), 0600) })
	}
	handler = New(cfg, store, f.manager)

	request, _ := http.NewRequest("POST", f.server.URL+"/api/login", strings.NewReader(`{"token":"`+cfg.Token+`"}`))
	request.Header.Set("Origin", f.server.URL)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Kaiwu-Client", "web")
	resp, err := f.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("login: %d", resp.StatusCode)
	}
	f.headers = http.Header{"Origin": {f.server.URL}, "Cookie": {resp.Cookies()[0].String()}}
	return f
}

func (f *socketFixture) dial(t *testing.T) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, strings.Replace(f.server.URL, "http:", "ws:", 1)+"/api/socket", &websocket.DialOptions{HTTPHeader: f.headers})
	if err != nil {
		t.Fatalf("dial socket: %v", err)
	}
	conn.SetReadLimit(8 << 20)
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

// tryCall sends one real socket command and returns its payload, reporting a
// non-success status or an undecodable payload as an error so callers cannot
// treat a failed command as data.
func (f *socketFixture) tryCall(t *testing.T, conn *websocket.Conn, id, method string, body map[string]any) (map[string]any, error) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	out, err := json.Marshal(map[string]any{"id": id, "method": method, "body": json.RawMessage(raw)})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, out); err != nil {
		return nil, fmt.Errorf("write %s: %w", id, err)
	}
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return nil, fmt.Errorf("read reply %s: %w", id, err)
		}
		var frame struct {
			Type   string          `json:"type"`
			ID     string          `json:"id"`
			Status int             `json:"status"`
			Data   json.RawMessage `json:"data"`
		}
		if json.Unmarshal(data, &frame) != nil || frame.Type != "reply" || frame.ID != id {
			continue
		}
		var payload map[string]any
		if len(frame.Data) > 0 {
			if err := json.Unmarshal(frame.Data, &payload); err != nil {
				return nil, fmt.Errorf("reply %s payload is not an object: %w (%s)", id, err, frame.Data)
			}
		}
		if err := commandedStatus(frame.Status, payload); err != nil {
			return nil, fmt.Errorf("reply %s: %w", id, err)
		}
		return payload, nil
	}
}

// call is the fatal wrapper used by the success-path tests.
func (f *socketFixture) call(t *testing.T, conn *websocket.Conn, id, method string, body map[string]any) map[string]any {
	t.Helper()
	payload, err := f.tryCall(t, conn, id, method, body)
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func (f *socketFixture) command(t *testing.T, conn *websocket.Conn, id string, body map[string]any) map[string]any {
	t.Helper()
	body["revision"] = f.store.Snapshot().Revision
	return f.call(t, conn, id, "commands", body)
}

func (f *socketFixture) createTask(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	project := f.command(t, conn, "fixture-project", map[string]any{"operationId": "fixture-project", "type": "add_project", "name": "断连验证", "path": f.repo})
	if project["type"] != "add_project" || project["createdId"] == "" {
		t.Fatalf("unexpected project receipt: %v", project)
	}
	f.project = fmt.Sprint(project["createdId"])
	task := f.command(t, conn, "fixture-task", map[string]any{"operationId": "fixture-task", "type": "add_task", "projectId": f.project, "title": "断连验证任务", "request": "实现固定文件"})
	if task["type"] != "add_task" || task["createdId"] == "" {
		t.Fatalf("unexpected task receipt: %v", task)
	}
	f.task = fmt.Sprint(task["createdId"])
	snapshot := f.store.Snapshot()
	f.conversation = snapshot.Tasks[f.task].ConversationID
	_ = f.store.Update(func(st *workbench.State) error {
		c := st.Conversations[f.conversation]
		c.Profile = workbench.Profile{Provider: "fake", Model: "fake"}
		st.Conversations[f.conversation] = c
		return nil
	})
}

func (f *socketFixture) waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (f *socketFixture) prompts(t *testing.T) int {
	t.Helper()
	body, err := os.ReadFile(f.capture)
	if err != nil {
		return 0
	}
	return strings.Count(string(body), "\n")
}

// snapshotOverSocket reads the reconnecting client's snapshot from the socket
// itself. A sync ACK alone is not a snapshot: the protocol sends the state as a
// plain "snapshot" frame or as ordered snapshot_start/chunk/end frames.
func (f *socketFixture) snapshotOverSocket(t *testing.T, conn *websocket.Conn) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	raw, _ := json.Marshal(map[string]any{"after": 0})
	frame, _ := json.Marshal(map[string]any{"id": "identity-sync", "method": "sync", "body": json.RawMessage(raw)})
	if err := conn.Write(ctx, websocket.MessageText, frame); err != nil {
		t.Fatalf("write sync: %v", err)
	}
	var chunks strings.Builder
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read sync frame: %v", err)
		}
		var v map[string]any
		if err := json.Unmarshal(data, &v); err != nil {
			t.Fatalf("sync frame is not JSON: %v", err)
		}
		switch v["type"] {
		case "snapshot":
			state, ok := v["state"].(map[string]any)
			if !ok {
				t.Fatal("snapshot frame carried no state")
			}
			return state
		case "snapshot_start":
			chunks.Reset()
		case "snapshot_chunk":
			chunk, ok := v["data"].(string)
			if !ok {
				t.Fatal("snapshot chunk carried no data")
			}
			chunks.WriteString(chunk)
		case "snapshot_end":
			var decoded map[string]any
			if err := json.Unmarshal([]byte(chunks.String()), &decoded); err != nil {
				t.Fatalf("chunked snapshot is invalid: %v", err)
			}
			state, ok := decoded["state"].(map[string]any)
			if !ok {
				t.Fatal("chunked snapshot carried no state")
			}
			return state
		case "reply":
			if fmt.Sprint(v["id"]) == "identity-sync" {
				t.Fatalf("sync acknowledged without any snapshot state: %v", v)
			}
		}
	}
}

// TestSocketDisconnectWhileRunningKeepsExecution closes the real WebSocket while
// the helper is parked at its barrier: the execution must keep running, finish,
// and the reconnecting client must read the same identity over the socket.
func TestSocketDisconnectWhileRunningKeepsExecution(t *testing.T) {
	f := newSocketFixture(t, true)
	conn := f.dial(t)
	f.createTask(t, conn)

	receipt := f.command(t, conn, "start-barrier", map[string]any{"operationId": "start-barrier", "type": "start_task", "projectId": f.project, "taskId": f.task, "conversationId": f.conversation})
	if receipt["type"] != "start_task" || fmt.Sprint(receipt["conversationId"]) != f.conversation {
		t.Fatalf("unexpected start receipt: %v", receipt)
	}
	f.waitFor(t, "helper prompt", func() bool { return f.prompts(t) >= 1 })
	f.waitFor(t, "running state", func() bool { return f.store.Snapshot().Conversations[f.conversation].RunState == "running" })
	if f.manager.Count() != 1 {
		t.Fatalf("expected one live session, got %d", f.manager.Count())
	}
	running := f.store.Snapshot()
	before := identityFromState(t, snapshotMap(t, running), f.task)

	if err := conn.Close(websocket.StatusNormalClosure, "client tab closed"); err != nil {
		t.Fatalf("close socket: %v", err)
	}
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); {
		if state := f.store.Snapshot().Conversations[f.conversation].RunState; state != "running" {
			t.Fatalf("run changed to %q after disconnect", state)
		}
		time.Sleep(20 * time.Millisecond)
	}

	if err := os.WriteFile(f.barrier, []byte("release"), 0600); err != nil {
		t.Fatal(err)
	}
	f.waitFor(t, "review state", func() bool {
		state := f.store.Snapshot()
		return state.Conversations[f.conversation].RunState == "idle" && state.Tasks[f.task].Status == "needs_confirmation"
	})
	finished := f.store.Snapshot()
	x := finished.Executions[finished.Tasks[f.task].ExecutionID]
	if x.Phase != "awaiting_review" || x.Summary == "" || len(x.Tools) == 0 {
		t.Fatalf("missing truthful result after disconnect: %q %q %d", x.Phase, x.Summary, len(x.Tools))
	}
	if _, err := os.Stat(filepath.Join(x.Workspace, "kaiwu-fixture-result.txt")); err != nil {
		t.Fatalf("worktree artefact missing: %v", err)
	}
	if got := f.prompts(t); got != 1 {
		t.Fatalf("helper received %d prompts, want 1", got)
	}

	fresh := f.dial(t)
	got := identityFromState(t, f.snapshotOverSocket(t, fresh), f.task)
	if err := before.check(got); err != nil {
		t.Fatal(err)
	}
	if got.Status != "needs_confirmation" || got.Execution != before.Execution {
		t.Fatalf("reconnected identity is stale: %+v", got)
	}
}

// TestSocketLostReplyReplaysOneCommand drops the reply frame after the server
// accepted the command, then replays the same operationId on a new connection.
// The persisted receipt must match and exactly one prompt and one file side
// effect may exist.
func TestSocketLostReplyReplaysOneCommand(t *testing.T) {
	f := newSocketFixture(t, false)
	conn := f.dial(t)
	f.createTask(t, conn)

	payload := map[string]any{"operationId": "lost-reply-start", "type": "start_task", "projectId": f.project, "taskId": f.task, "conversationId": f.conversation, "revision": f.store.Snapshot().Revision}
	raw, _ := json.Marshal(payload)
	frame, _ := json.Marshal(map[string]any{"id": "lost-reply", "method": "commands", "body": json.RawMessage(raw)})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := conn.Write(ctx, websocket.MessageText, frame); err != nil {
		cancel()
		t.Fatal(err)
	}
	cancel()
	// The prompt proves the server accepted and dispatched the command; the
	// reply frame itself is never read, exactly like a dropped response.
	f.waitFor(t, "accepted prompt", func() bool { return f.prompts(t) >= 1 })
	if err := conn.Close(websocket.StatusGoingAway, "reply lost"); err != nil {
		t.Fatalf("close socket: %v", err)
	}
	persisted, err := f.store.Operation("lost-reply-start")
	if err != nil {
		t.Fatalf("persisted receipt missing: %v", err)
	}
	if persisted.Type != "start_task" || persisted.CreatedID == "" || persisted.ConversationID != f.conversation {
		t.Fatalf("unexpected persisted receipt: %+v", persisted)
	}

	fresh := f.dial(t)
	replay := f.call(t, fresh, "lost-reply-2", "commands", payload)
	if fmt.Sprint(replay["type"]) != persisted.Type || fmt.Sprint(replay["createdId"]) != persisted.CreatedID || fmt.Sprint(replay["conversationId"]) != persisted.ConversationID {
		t.Fatalf("replay receipt differs from the persisted one: %v vs %+v", replay, persisted)
	}
	f.waitFor(t, "review state", func() bool {
		state := f.store.Snapshot()
		return state.Conversations[f.conversation].RunState == "idle" && state.Tasks[f.task].Status == "needs_confirmation"
	})
	state := f.store.Snapshot()
	x := state.Executions[state.Tasks[f.task].ExecutionID]
	if got := f.prompts(t); got != 1 {
		t.Fatalf("helper received %d prompts, want 1", got)
	}
	users := 0
	for _, message := range state.Conversations[f.conversation].Messages {
		if message.Role == "user" {
			users++
		}
	}
	if users != 1 {
		t.Fatalf("conversation has %d user messages, want 1", users)
	}
	body, err := os.ReadFile(filepath.Join(x.Workspace, "kaiwu-fixture-result.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(body), "实现固定文件") != 1 {
		t.Fatalf("worktree side effect repeated: %q", body)
	}

	// The reconnected client also reads the same identity over the socket.
	got := identityFromState(t, f.snapshotOverSocket(t, fresh), f.task)
	want := identityFromState(t, snapshotMap(t, state), f.task)
	if err := want.check(got); err != nil {
		t.Fatal(err)
	}
}

// TestCommandedStatusAndIdentityRejectMismatch is the negative control: a 4xx
// reply and a changed identity must both fail, so the assertions above cannot
// pass on a silently failed command.
func TestCommandedStatusAndIdentityRejectMismatch(t *testing.T) {
	// A real socket command with a stale revision is rejected by the product with
	// a 4xx; tryCall must report that as an error, so the success-path tests can
	// never pass on a silently failed command.
	f := newSocketFixture(t, false)
	conn := f.dial(t)
	f.createTask(t, conn)
	if _, err := f.tryCall(t, conn, "stale-command", "commands", map[string]any{"operationId": "stale-command", "type": "add_task", "projectId": f.project, "title": "过期修订", "request": "不应创建"}); err == nil {
		t.Fatal("4xx reply accepted as success")
	}
	if err := commandedStatus(409, map[string]any{"error": "conflict"}); err == nil {
		t.Fatal("4xx reply accepted as success")
	}
	if err := commandedStatus(500, nil); err == nil {
		t.Fatal("status without payload accepted")
	}
	if err := commandedStatus(200, nil); err == nil {
		t.Fatal("missing payload accepted")
	}
	if err := commandedStatus(200, map[string]any{"type": "start_task"}); err != nil {
		t.Fatalf("valid reply rejected: %v", err)
	}
	want := runIdentity{Task: "t", Conversation: "c", Execution: "e", SessionID: "s", SessionFile: "f", Workspace: "w", Status: "needs_confirmation"}
	if err := want.check(want); err != nil {
		t.Fatalf("identical identity rejected: %v", err)
	}
	mismatch := want
	mismatch.Execution = "other"
	if err := want.check(mismatch); err == nil {
		t.Fatal("changed execution accepted")
	}
	mismatch = want
	mismatch.SessionID = "other"
	if err := want.check(mismatch); err == nil {
		t.Fatal("changed session accepted")
	}
}

// Opt in after building the Web UI; the browser only visits this test's
// ephemeral loopback origin, with a new persistent profile inside t.TempDir.
func TestBrowserWindowReopen(t *testing.T) {
	if os.Getenv("KAIWU_TEST_BROWSER_REOPEN") != "1" {
		t.Skip("requires built Web assets, Playwright and Chromium")
	}
	f := newSocketFixture(t, true)
	conn := f.dial(t)
	f.createTask(t, conn)
	if err := conn.Close(websocket.StatusNormalClosure, "fixture setup complete"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "tests/task-window-reopen.mjs", f.server.URL, f.project, f.task, f.capture, f.barrier, t.TempDir())
	cmd.Dir = "../../../apps/web"
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}
