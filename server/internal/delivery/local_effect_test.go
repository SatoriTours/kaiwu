package delivery

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SatoriTours/kaiwu/server/internal/githubactions"
	"github.com/SatoriTours/kaiwu/server/internal/gitops"
	"github.com/SatoriTours/kaiwu/server/internal/workbench"
)

type limitedPort struct {
	*fakeAgentPort
	available bool
}

func (p *limitedPort) ReserveDeliverySession(string) (func(), bool) { return func() {}, p.available }
func TestDeliveryReservesCapacityBeforeCharging(t *testing.T) {
	for _, action := range []string{"initial", "repair"} {
		t.Run(action, func(t *testing.T) {
			m := newMachineWithStartup(t, true, func(p *workbench.ProjectDeliveryPolicy) { p.ActiveSeconds = 30 }, false)
			manager := m.manager
			port := &limitedPort{fakeAgentPort: m.agent}
			manager.cfg.Agent = port
			d := *m.mustDelivery()
			if action == "repair" {
				port.available = true
				m.finishRound(happyReport())
				m.ci.setOpen(false, true, false, false)
				m.ci.setFailedJob(true, "--- FAIL: TestBroken")
				for i := 0; i < 8 && d.Phase != "task_ci"; i++ {
					d, _ = manager.step(d)
				}
				if d.Phase != "task_ci" {
					t.Fatalf("fixture %s/%s", d.Phase, d.BlockCode)
				}
				port.available = false
			}
			d, _ = manager.step(d)
			if d.WaitingCode != "session_capacity" || d.RepairsUsed != 0 || m.agent.repairsCount() != 0 {
				t.Fatalf("no slot: phase=%s waiting=%s charged=%d", d.Phase, d.WaitingCode, d.RepairsUsed)
			}
			m.clock.advance(2 * time.Minute)
			d, _ = manager.step(d)
			if d.WaitingCode != "session_capacity" || d.RepairsUsed != 0 {
				t.Fatal("capacity wait expired or charged")
			}
			port.available = true
			for i := 0; i < 3 && d.WaitingCode != ""; i++ {
				d, _ = manager.step(d)
			}
			if action == "initial" {
				if d.Phase != "developing" {
					d, _ = manager.step(d)
				}
				if d.Phase != "developing" || len(m.agent.sent()) != 1 {
					t.Fatalf("capacity release %s sends %d", d.Phase, len(m.agent.sent()))
				}
			} else {
				if d.Phase != "repairing" {
					d, _ = manager.step(d)
				}
				if d.Phase != "repairing" || m.agent.repairsCount() != 1 || d.RepairsUsed != 1 {
					t.Fatalf("capacity release %s repairs %d %s", d.Phase, m.agent.repairsCount(), d.BlockCode)
				}
			}
		})
	}
}
func TestUnresolvedEffectSurvivesPause(t *testing.T) {
	m, manager, d := recoveryStageFixture(t)
	d.Phase = "local_checking"
	step := workbench.DeliveryStep{ID: "uncertain", Kind: "local_checks", Phase: "running", InputFingerprint: d.CandidateSHA, DeliveryID: d.ID}
	d, e := m.store.AdvanceDelivery(d.ID, d.Version, d, &step)
	if e != nil {
		t.Fatal(e)
	}
	if e = manager.recoverOne(context.Background(), d); e != nil {
		t.Fatal(e)
	}
	d = *m.mustDelivery()
	if d.Phase != "needs_check" {
		t.Fatal(d.Phase)
	}
	if _, err := manager.Control(context.Background(), "pause-needs-check", d.ID, "pause", d.Version); err == nil {
		t.Fatal("pause bypassed needs_check")
	}
}

func TestLocalBlockedReasonOverridesSource(t *testing.T) {
	for _, reason := range []string{"Permission denied (publickey)", "no credential", "timed out", "conflict", "rate limit", "requires approval", "cancelled"} {
		ev := CheckEvidence{Summary: "--- FAIL: TestCheckout\n" + reason}
		if ok, _ := ClassifyFailure(githubactions.FailureEvidence{Code: "failure"}, &ev); ok {
			t.Errorf("local %q classified as repairable", reason)
		}
	}
}

func TestChecksPersistUnresolvedIntent(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "start")
	release := filepath.Join(t.TempDir(), "release")
	m := newMachineWithPolicy(t, true, func(p *workbench.ProjectDeliveryPolicy) {
		p.Checks[0].Argv = []string{"/bin/sh", "-c", `touch "$1"; for i in $(seq 1 200); do test ! -f "$2" || exit 0; sleep 0.02; done; exit 2`, "fixture", marker, release}
	})
	m.finishRound(happyReport())
	m.waitPhase(t, "local_checking")
	end := time.Now().Add(6 * time.Second)
	for {
		if _, e := os.Stat(marker); e == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("check never entered")
		}
		time.Sleep(5 * time.Millisecond)
	}
	d := *m.mustDelivery()
	if _, e := m.manager.Control(context.Background(), "pause-live", d.ID, "pause", d.Version); e != nil {
		t.Fatal(e)
	}
	paused := m.mustDelivery()
	if _, e := m.manager.Control(context.Background(), "resume-live", d.ID, "resume", paused.Version); e == nil {
		t.Error("resumed while command outcome unknown")
	}
	writeFile(t, release, "done")
	if e := m.manager.Recover(context.Background()); e != nil {
		t.Fatal(e)
	}
	if got := m.mustDelivery(); got.Phase != "needs_check" || m.remote.pushCount() != 0 {
		t.Fatalf("unknown local effect recovered as %s instead of needs_check", got.Phase)
	}
}

func TestDeliveryDeadlineDuringRemoteCall(t *testing.T) {
	for _, at := range []string{"ci", "remote"} {
		for _, budget := range []string{"active", "ci"} {
			t.Run(at+"-"+budget, func(t *testing.T) {
				m, manager, d := recoveryStageFixture(t)
				d.Phase = "main_ci"
				d.CIDeadline = m.clock.Now().Add(time.Hour)
				d.IdleSince = time.Time{}
				d.WaitExcludedMillis = 0
				d.ActiveSince = m.clock.Now()
				if budget == "active" {
					d.ActiveLimitSeconds = 1
				} else {
					d.CIDeadline = m.clock.Now().Add(time.Second)
				}
				d.LocalMainSHA = d.CandidateSHA
				m.remote.inject(d.CandidateSHA, "refs/heads/main")
				d, err := m.store.AdvanceDelivery(d.ID, d.Version, d, nil)
				if err != nil {
					t.Fatal(err)
				}
				manager.lastCI = map[string]string{}
				if at == "ci" {
					tr := m.ci.transport(m.store, d.ID, m.taskID)
					manager.cfg.Actions, err = githubactions.NewClient(githubactions.ClientConfig{
						HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
							m.clock.advance(2 * time.Second)
							return tr.RoundTrip(r)
						})},
						Token: func(context.Context, string) (string, error) { return "fake", nil },
					})
					if err != nil {
						t.Fatal(err)
					}
				} else {
					tr := m.remote.transport(m.store, m.taskID)
					manager.cfg.Remote = gitops.NewRemoteRunner(gitops.RemoteConfig{Transport: gitops.RemoteTransportFunc(func(ctx context.Context, dir string, target gitops.RemoteTarget, args []string, ref string, lease gitops.ProcessLease) (string, error) {
						m.clock.advance(2 * time.Second)
						return tr(ctx, dir, target, args, ref, lease)
					})})
				}
				out, _ := manager.step(d)
				if out.Phase != "blocked" || !out.HoldsTurn {
					t.Fatalf("expired during %s: %s %s holdsTurn=%v", at, out.Phase, out.BlockCode, out.HoldsTurn)
				}
			})
		}
	}
}
