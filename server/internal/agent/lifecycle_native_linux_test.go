package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"

	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/SatoriTours/kaiwu/server/internal/executionenv"
	"github.com/SatoriTours/kaiwu/server/internal/pirpc"
	"github.com/SatoriTours/kaiwu/server/internal/workbench"
)

func TestMain(m *testing.M) {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	if handled, err := executionenv.HandleLifecycleGate(ctx, os.Args[1:]); handled {
		cancel()
		if err != nil {
			if filepath.Base(os.Args[0]) == "hold-rejected-gate" {
				// Test-only anchor: report that real gate authorization was
				// rejected, then keep this kernel group present until release.
				d := filepath.Dir(os.Args[0])
				_ = os.WriteFile(filepath.Join(d, "no-grant"), []byte("closed"), 0600)
				for until := time.Now().Add(13 * time.Second); time.Now().Before(until); {
					if _, e := os.Stat(filepath.Join(d, "exit-rejected-gate")); e == nil {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	cancel()
	os.Exit(m.Run())
}

func TestNativeManagedStopAndContinue(t *testing.T) {
	fake := os.Getenv("KAIWU_STOP_NATIVE_FAKE")
	if fake == "" {
		t.Skip("explicit temporary native systemd fixture not configured")
	}
	if !filepath.IsAbs(fake) || !executionenv.TaskUnitSupported() {
		t.Fatal("native task runtime not supported or fixture misconfigured")
	}
	m, _, _, repo := workspaceFixture(t)
	workspaceGit(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "fixture")
	root := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	capture, gate := filepath.Join(root, "captured"), filepath.Join(root, "release")
	m.cfg.Program, m.cfg.LifecycleHelper = fake, exe
	m.cfg.ExtraEnv = []string{"KAIWU_AGENT_PROMPT_CAPTURE=" + capture, "KAIWU_AGENT_BARRIER=" + gate}
	m.cfg.LifecycleRuntimeMax = 70 * time.Second
	m.cfg.lifecycleTrace = func(i executionenv.Identity) {
		t.Logf("new task test resource: BootID=%s RunID=%s unit=%s RuntimeMax=70s", i.BootID, i.RunID, i.Unit)
	}
	store := m.store
	command := func(c workbench.Command) workbench.Receipt {
		t.Helper()
		c.Revision = store.Snapshot().Revision
		r, err := store.Command(c)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	task := command(workbench.Command{Type: "add_task", OperationID: "native-stop-task", ProjectID: "p", Request: "isolated first request"}).CreatedID
	cID := store.Snapshot().Tasks[task].ConversationID
	if err := store.Update(func(st *workbench.State) error {
		c := st.Conversations[cID]
		c.Profile = workbench.Profile{Provider: "fake", Model: "fake"}
		st.Conversations[cID] = c
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	first := command(workbench.Command{Type: "start_task", OperationID: "native-stop-start", ProjectID: "p", TaskID: task, ConversationID: cID})
	if err := m.Send(cID, first.CreatedID); err != nil {
		t.Fatal(err)
	}
	wait := func(name string, pred func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if pred() {
				return
			}
		}
		st := store.Snapshot()
		c := st.Conversations[cID]
		writer, _ := store.LifecycleWriterForConversation(context.Background(), cID)
		t.Fatalf("waiting %s: state=%s error=%q writer=%+v", name, c.RunState, c.Error, writer)
	}
	prompts := func() string { b, _ := os.ReadFile(capture); return string(b) }
	wait("active managed prompt", func() bool {
		return store.Snapshot().Conversations[cID].StopAvailable && strings.Count(prompts(), "\n") == 1
	})
	st := store.Snapshot()
	session := st.Conversations[cID]
	workspace := st.Executions[st.Tasks[task].ExecutionID].Workspace
	run, err := store.LifecycleWriterForConversation(context.Background(), cID)
	if err != nil || run == nil || run.Phase != "commit-intent" {
		t.Fatalf("missing trusted writer: %+v %v", run, err)
	}
	t.Logf("first confirmed binding: %+v", run.Binding)
	if record := os.Getenv("KAIWU_STOP_NATIVE_CRASH_RECORD"); record != "" {
		state, err := json.Marshal(nativeCrashState{DataDir: m.cfg.DataDir, TaskID: task, ConversationID: cID, RoundID: first.CreatedID, Capture: capture, Gate: gate})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(record, state, 0600); err != nil {
			t.Fatal(err)
		}
		os.Exit(70) // intentionally bypass Manager/Store defer: crash window
	}

	stop := workbench.Command{Type: "stop_task", OperationID: "native-stop", ProjectID: "p", TaskID: task, ConversationID: cID, RoundID: first.CreatedID}
	receipt, err := m.StopTask(stop)
	if err != nil || receipt.Type != "stop_task" {
		t.Fatalf("stop receipt %+v %v", receipt, err)
	}
	wait("verified original unit exit", func() bool {
		c := store.Snapshot().Conversations[cID]
		return c.RunState == "interrupted" && m.Count() == 0
	})
	if run, err := store.LifecycleWriterForConversation(context.Background(), cID); err != nil || run != nil {
		t.Fatalf("verified stop left an active writer: %+v %v", run, err)
	}
	finished := store.Snapshot()
	if finished.Tasks[task].Status != "interrupted" || finished.Conversations[cID].Rounds[0].Phase != "interrupted" {
		t.Fatalf("stop became a completed result: %+v", finished.Tasks[task])
	}
	if err := os.WriteFile(gate, []byte("released"), 0600); err != nil {
		t.Fatal(err)
	}
	next := command(workbench.Command{Type: "send_message", OperationID: "resume-native-stop", ProjectID: "p", TaskID: task, ConversationID: cID, Text: "isolated second request"})
	if err := m.Send(cID, next.CreatedID); err != nil {
		t.Fatal(err)
	}
	wait("new managed round reaches review", func() bool { return store.Snapshot().Tasks[task].Status == "needs_confirmation" })
	final := store.Snapshot()
	c := final.Conversations[cID]
	if c.SessionID != session.SessionID || c.SessionFile != session.SessionFile || final.Executions[final.Tasks[task].ExecutionID].Workspace != workspace {
		t.Fatal("continuation did not retain original session/worktree")
	}
	if body, lines := prompts(), strings.Split(strings.TrimSuffix(prompts(), "\n"), "\n"); len(lines) != 2 || !strings.Contains(lines[0], "isolated first request") || !strings.Contains(lines[1], "isolated second request") {
		t.Fatalf("old or new command was not dispatched exactly once: %q", body)
	}
	// A new request reuses the managed resident instance. Direct pi death
	// produces EOF, but releases the writer only after the independent watch.
	drop := command(workbench.Command{Type: "send_message", OperationID: "native-pi-eof", ProjectID: "p", TaskID: task, ConversationID: cID, Text: "__DISCONNECT_FIXTURE__"})
	if err := m.Send(cID, drop.CreatedID); err != nil {
		t.Fatal(err)
	}
	wait("verified exit after direct pi death", func() bool {
		c := store.Snapshot().Conversations[cID]
		return c.RunState == "interrupted" && m.Count() == 0
	})
	if r, err := store.LifecycleWriterForConversation(context.Background(), cID); err != nil || r != nil {
		t.Fatalf("direct pi death left an unverified owner: %+v %v", r, err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestNativePiBashUsesManagedExitWitness(t *testing.T) {
	pi := os.Getenv("KAIWU_STOP_NATIVE_PI")
	if pi == "" {
		t.Skip("explicit temporary native pi fixture not configured")
	}
	if !filepath.IsAbs(pi) || !executionenv.TaskUnitSupported() {
		t.Fatal("native task runtime not supported or fixture misconfigured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	d := t.TempDir()
	home := filepath.Join(d, "home")
	piDir := filepath.Join(d, "pi")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(piDir, 0700); err != nil {
		t.Fatal(err)
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	id := hex.EncodeToString(random[:])
	boot, err := executionenv.LifecycleBootID()
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	i := executionenv.Identity{RunID: id, BootID: boot, Unit: "kaiwu-exec-" + id + ".service"}
	l, err := executionenv.PrepareTaskLaunch(i, "real-native-rpc-bash", exe, 60*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("new native pi test resource: BootID=%s RunID=%s unit=%s RuntimeMax=60s", i.BootID, i.RunID, i.Unit)
	defer l.CloseListener()
	s := executionenv.GateSpec{Program: pi, Dir: d, Args: []string{"--offline", "--mode", "rpc", "--no-session", "--no-extensions", "--no-mcp", "--no-skills", "--no-context-files", "--no-approve"}, Env: []string{"HOME=" + home, "PI_CODING_AGENT_DIR=" + piDir, "PATH=" + os.Getenv("PATH")}}
	c, err := pirpc.StartWithStartupContext(ctx, ctx, pirpc.LaunchSpec{Program: "/usr/bin/systemd-run", Args: l.Args, Dir: d, Env: lifecycleProxyEnvironment()}, pirpc.Options{
		OnStarted: func(int) error {
			return l.Connect(ctx, s, func(b executionenv.CgroupBinding) error {
				t.Logf("native pi original binding: %+v", b)
				return nil
			}, func(_ string, send func() error) error { return send() })
		},
	})
	defer func() {
		finish, done := context.WithTimeout(context.Background(), 8*time.Second)
		defer done()
		if l.Watch != nil {
			_, _ = l.Watch.Stop(finish, func(ctx context.Context) error { return executionenv.StopTaskUnit(ctx, l.Binding) })
			l.Watch.Close()
		}
		if c != nil {
			_ = c.Close(finish)
		}
	}()
	if err != nil {
		t.Fatal(err)
	}
	cmd := map[string]any{"command": `exec /bin/sh -c 'printf "%s" "$$" > bash.pid; while :; do printf x >> heartbeat; /bin/sleep .1; done'`, "excludeFromContext": true}
	raw, err := json.Marshal(cmd)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_, _ = c.Call(ctx, pirpc.Command{Type: "bash", Params: raw})
		close(done)
	}()
	var tool int
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		b, _ := os.ReadFile(filepath.Join(d, "bash.pid"))
		tool, _ = strconv.Atoi(string(b))
		if tool > 0 {
			break
		}
	}
	if tool == 0 {
		t.Fatal("real direct Bash did not start")
	}
	pgid, err := syscall.Getpgid(tool)
	cg, e := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", tool))
	if err != nil || e != nil || pgid != tool || strings.TrimSpace(string(cg)) != "0::"+l.Binding.Identity.ControlGroup {
		t.Fatalf("native Bash was not detached within the exact unit: pid=%d pgid=%d %q (%v %v)", tool, pgid, cg, err, e)
	}
	proof, err := l.Watch.Stop(ctx, func(ctx context.Context) error { return executionenv.StopTaskUnit(ctx, l.Binding) })
	if err != nil || !proof.ValidFor(l.Binding) {
		t.Fatalf("no trusted exit proof for native Bash: %+v %v", proof, err)
	}
	t.Logf("real pi Bash pid/pgid=%d unit exit proof wd=%d event=%x", tool, proof.Watch, proof.Event)
	l.Watch.Close()
	l.Watch = nil
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("RPC Bash did not detach after group stop")
	}
	a, err := os.ReadFile(filepath.Join(d, "heartbeat"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	b, e := os.ReadFile(filepath.Join(d, "heartbeat"))
	if e != nil || len(a) == 0 || string(a) != string(b) {
		t.Fatal("native tool wrote after the verified group exit")
	}
}

type nativeCrashState struct {
	DataDir, TaskID, ConversationID, RoundID, Capture, Gate string
}

func TestNativeManagedHostCrashRequiresNewIntent(t *testing.T) {
	fake := os.Getenv("KAIWU_STOP_NATIVE_FAKE")
	if fake == "" {
		t.Skip("explicit temporary native systemd fixture not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 22*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	record := filepath.Join(root, "crash.json")
	child := exec.CommandContext(ctx, exe, "-test.run=^TestNativeManagedStopAndContinue$", "-test.v")
	child.Env = append(os.Environ(), "TMPDIR="+root, "KAIWU_STOP_NATIVE_CRASH_RECORD="+record)
	out, err := child.CombinedOutput()
	t.Logf("crashed host: %s", out)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 70 {
		t.Fatalf("host did not reach crash window: %v", err)
	}
	body, err := os.ReadFile(record)
	var known nativeCrashState
	if err != nil || json.Unmarshal(body, &known) != nil {
		t.Fatal("missing synthetic crash record", err)
	}
	s, err := workbench.Open(filepath.Join(known.DataDir, "db"), workbench.Profile{Provider: "fake", Model: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg := Config{Program: fake, DataDir: known.DataDir, LifecycleHelper: exe,
		ExtraEnv: []string{"KAIWU_AGENT_PROMPT_CAPTURE=" + known.Capture, "KAIWU_AGENT_BARRIER=" + known.Gate}, LifecycleRuntimeMax: 70 * time.Second,
		lifecycleTrace: func(i executionenv.Identity) {
			t.Logf("new post-crash resource BootID=%s RunID=%s unit=%s RuntimeMax=70s", i.BootID, i.RunID, i.Unit)
		},
	}
	m := New(ctx, s, cfg)
	defer m.Close()
	old := s.Snapshot().Conversations[known.ConversationID]
	if m.Count() != 0 || old.RunState != "interrupted" || old.StopAvailable {
		t.Fatalf("reopen revived old work: instances=%d state=%s stop=%t", m.Count(), old.RunState, old.StopAvailable)
	}
	if l, err := m.AcquirePreviewLease(ctx, known.TaskID); err == nil {
		_ = l.Release(true)
		t.Fatal("preview took old writer's workspace before explicit intent")
	}
	if err := m.RecoverLifecycleForIntent(workbench.Command{Type: "start_task", OperationID: "native-stop-start", ProjectID: "p", TaskID: known.TaskID, ConversationID: known.ConversationID}); err != nil {
		t.Fatal(err)
	}
	if r, e := s.LifecycleWriterForConversation(ctx, known.ConversationID); e != nil || r == nil {
		t.Fatalf("receipt replay cleared old writer: %v %v", r, e)
	}
	fresh := workbench.Command{Type: "send_message", OperationID: "post-crash-new-intent", ProjectID: "p", TaskID: known.TaskID, ConversationID: known.ConversationID, Text: "new after crash"}
	if err := m.RecoverLifecycleForIntent(fresh); err != nil {
		t.Fatalf("precise old unit could not be cleaned: %v", err)
	}
	if r, e := s.LifecycleWriterForConversation(ctx, known.ConversationID); e != nil || r != nil {
		t.Fatalf("verified old writer not released: %v %v", r, e)
	}
	if err := os.WriteFile(known.Gate, []byte("release"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := s.Command(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Send(known.ConversationID, r.CreatedID); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(7 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if s.Snapshot().Tasks[known.TaskID].Status == "needs_confirmation" {
			current := s.Snapshot().Conversations[known.ConversationID]
			if current.SessionFile != old.SessionFile || current.SessionID != old.SessionID || current.Rounds[0].Phase != "interrupted" {
				t.Fatal("post-crash continuation changed identity or old result")
			}
			body, err := os.ReadFile(known.Capture)
			if err != nil || strings.Count(string(body), "\n") != 2 || strings.Count(string(body), "new after crash") != 1 {
				t.Fatalf("old prompt replayed or new prompt lost: %q %v", body, err)
			}
			if err := m.Close(); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("after-crash new work did not settle")
}

func TestNativeStopBeforeGrantAwaitsOriginalGroupRemoval(t *testing.T) {
	fake := os.Getenv("KAIWU_STOP_NATIVE_FAKE")
	if fake == "" {
		t.Skip("explicit temporary native systemd fixture not configured")
	}
	if !filepath.IsAbs(fake) || !executionenv.TaskUnitSupported() {
		t.Fatal("native runtime not supported")
	}
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "late native deletion", true: "no deletion before deadline"}[missing], func(t *testing.T) {
			m, _, _, repo := workspaceFixture(t)
			workspaceGit(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "fixture")
			root := t.TempDir()
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			helper := filepath.Join(root, "hold-rejected-gate")
			if err := os.Symlink(self, helper); err != nil {
				t.Fatal(err)
			}
			ready, grant := make(chan struct{}), make(chan struct{})
			var onceReady, onceGrant sync.Once
			unblock := func() { onceGrant.Do(func() { close(grant) }) }
			exits := filepath.Join(root, "exit-rejected-gate")
			release := func() { _ = os.WriteFile(exits, []byte("done"), 0600) }
			t.Cleanup(func() { unblock(); release() })
			capture := filepath.Join(root, "captured")
			m.cfg.Program, m.cfg.LifecycleHelper = fake, helper
			m.cfg.LifecycleRuntimeMax = 40 * time.Second
			m.cfg.ExtraEnv = []string{"KAIWU_AGENT_PROMPT_CAPTURE=" + capture}
			m.cfg.lifecycleBeforeGrant = func() { onceReady.Do(func() { close(ready) }); <-grant }
			m.cfg.lifecycleTrace = func(i executionenv.Identity) {
				t.Logf("isolated resource: unit=%s boot=%s RuntimeMax=40s", i.Unit, i.BootID)
			}
			var firstUnit string
			var firstStopCalls atomic.Int32
			called := make(chan error, 1)
			callbackErr := errors.New("original unit no longer active")
			m.cfg.lifecycleStopUnit = func(ctx context.Context, b executionenv.CgroupBinding) error {
				if b.Identity.Unit != firstUnit {
					return executionenv.StopTaskUnit(ctx, b)
				}
				if firstStopCalls.Add(1) == 1 {
					var err error
					for until := time.Now().Add(time.Second); time.Now().Before(until) && ctx.Err() == nil; time.Sleep(time.Millisecond) {
						_, err = os.Stat(filepath.Join(root, "no-grant"))
						if !os.IsNotExist(err) {
							break
						}
					}
					called <- err
				}
				return callbackErr
			}
			s := m.store
			command := func(c workbench.Command) workbench.Receipt {
				t.Helper()
				c.Revision = s.Snapshot().Revision
				r, err := s.Command(c)
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			task := command(workbench.Command{Type: "add_task", OperationID: "stop-race-task", ProjectID: "p", Request: "first must not launch"}).CreatedID
			cID := s.Snapshot().Tasks[task].ConversationID
			profile := workbench.Profile{Provider: "fake", Model: "fake"}
			if err := s.Update(func(st *workbench.State) error {
				c := st.Conversations[cID]
				c.Profile = profile
				st.Conversations[cID] = c
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			first := command(workbench.Command{Type: "start_task", OperationID: "stop-race-start", ProjectID: "p", TaskID: task, ConversationID: cID})
			if err := m.Send(cID, first.CreatedID); err != nil {
				t.Fatal(err)
			}
			select {
			case <-ready:
			case <-time.After(5 * time.Second):
				t.Fatal("native bound gate did not reach grant")
			}
			ctx := context.Background()
			before := s.Snapshot()
			conv := before.Conversations[cID]
			x := before.Executions[before.Tasks[task].ExecutionID]
			r, err := s.LifecycleWriterForConversation(ctx, cID)
			if err != nil || r == nil || r.Phase != "bound" || !conv.StopAvailable || conv.RunState != "starting" {
				t.Fatalf("expected bound watch and starting round: writer=%+v state=%s cap=%t err=%v", r, conv.RunState, conv.StopAvailable, err)
			}
			firstUnit = r.Binding.Identity.Unit
			m.mu.Lock()
			entry := m.instances[cID]
			m.mu.Unlock()
			if entry == nil || entry.lifecycle.launch.Watch == nil {
				t.Fatal("native witness was not armed")
			}
			sessionRoot, err := m.sessionRoot(conv)
			if err != nil {
				t.Fatal(err)
			}
			session := filepath.Join(sessionRoot, "stop-race-original.jsonl")
			writeFixtureSession(conv.SessionID, session)
			body, err := os.ReadFile(session)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Update(func(st *workbench.State) error {
				c := st.Conversations[cID]
				c.SessionFile = session
				st.Conversations[cID] = c
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			canary := filepath.Join(x.Workspace, "user-note.txt")
			if err := os.WriteFile(canary, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			stop := workbench.Command{Type: "stop_task", OperationID: "stop-before-grant", ProjectID: "p", TaskID: task, ConversationID: cID, RoundID: first.CreatedID}
			if accepted, err := m.StopTask(stop); err != nil || accepted.Type != "stop_task" {
				t.Fatalf("stop not accepted: %+v %v", accepted, err)
			}
			unblock()
			select {
			case err := <-called:
				if err != nil {
					t.Fatalf("mock stop check reached before real gate refused authorization: %v", err)
				}
			case <-time.After(4 * time.Second):
				t.Fatal("first drain did not reach mock non-active unit check")
			}
			if _, err := os.Stat(capture); !os.IsNotExist(err) {
				t.Fatalf("gate sent a prompt before grant: %v", err)
			}
			if _, err := os.Stat(filepath.Join(root, "no-grant")); err != nil {
				t.Fatal(err)
			}
			if r, err := s.LifecycleWriterForConversation(ctx, cID); err != nil || r == nil || r.Phase != "bound" || r.SpecDigest != "" {
				t.Fatalf("stop-winning round persisted a launch authorization: %+v %v", r, err)
			}
			t.Logf("bound run %s: gate denied grant; first drain empty; callback returned non-active error", firstUnit)
			if !missing {
				release()
			}
			want := "stopped"
			if missing {
				want = "unknown"
			}
			wait := func(label string, pred func() bool) {
				t.Helper()
				for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
					if pred() {
						return
					}
				}
				c := s.Snapshot().Conversations[cID]
				t.Fatalf("%s: run=%q stop=%+v", label, c.RunState, c.Stop)
			}
			wait("settle "+want, func() bool { c := s.Snapshot().Conversations[cID]; return c.Stop != nil && c.Stop.Phase == want })
			t.Logf("bound run %s: durable stop phase=%s; callback calls=%d; no first prompt", firstUnit, want, firstStopCalls.Load())
			if _, err := os.Stat(capture); !os.IsNotExist(err) {
				t.Fatalf("stopped startup sent a prompt: %v", err)
			}
			if got := firstStopCalls.Load(); got != 1 {
				t.Fatalf("stop check was issued %d times", got)
			}
			out := s.Snapshot()
			c := out.Conversations[cID]
			if c.SessionID != conv.SessionID || c.SessionFile != session || out.Executions[x.ID].Workspace != x.Workspace {
				t.Fatal("stop replaced original worktree/session")
			}
			for path, want := range map[string]string{session: string(body), canary: "keep"} {
				got, err := os.ReadFile(path)
				if err != nil || string(got) != want {
					t.Fatalf("stop changed %s: %q (%v)", path, got, err)
				}
			}
			write := workbench.Command{Type: "send_message", OperationID: "new-intent-after-startup-stop", ProjectID: "p", TaskID: task, ConversationID: cID, Text: "new intent only"}
			if missing {
				if !c.Stop.Blocks() || c.RunState == "interrupted" || !strings.Contains(c.Stop.Error, "超时") {
					t.Fatalf("missing proof released the round: %+v", c.Stop)
				}
				if _, err := s.Command(write); err == nil {
					t.Fatal("workbench admitted a new writer without deletion")
				}
				if l, err := m.AcquirePreviewLease(ctx, task); err == nil {
					_ = l.Release(true)
					t.Fatal("preview bypassed unknown writer")
				}
				release()
				return
			}
			if c.RunState != "interrupted" || c.Messages[0].Delivery != "not_sent" || c.Rounds[0].Phase != "interrupted" {
				t.Fatalf("incorrect persisted startup stop: %+v", c)
			}
			if r, err := s.LifecycleWriterForConversation(ctx, cID); err != nil || r != nil {
				t.Fatalf("confirmed exit did not release durable writer: %+v %v", r, err)
			}
			next := command(write)
			if err := m.Send(cID, next.CreatedID); err != nil {
				t.Fatal(err)
			}
			wait("new intent completes", func() bool { return s.Snapshot().Tasks[task].Status == "needs_confirmation" })
			buf, err := os.ReadFile(capture)
			c = s.Snapshot().Conversations[cID]
			if err != nil || strings.Count(string(buf), "\n") != 1 || !strings.Contains(string(buf), "new intent only") || c.SessionFile != session || c.SessionID != conv.SessionID {
				t.Fatalf("new intent replayed or replaced session: %q, %v", buf, err)
			}
		})
	}
}
