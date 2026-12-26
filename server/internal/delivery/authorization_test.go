package delivery

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SatoriTours/kaiwu/server/internal/agent"
	"github.com/SatoriTours/kaiwu/server/internal/githubactions"
	"github.com/SatoriTours/kaiwu/server/internal/workbench"
)

func TestDeliveryAcceptRejectsChangedEvidence(t *testing.T) {
	for _, which := range []string{"tree", "remote", "round", "policy"} {
		t.Run(which, func(t *testing.T) {
			m, manager, d := recoveryStageFixture(t)
			switch which {
			case "tree":
				writeFile(t, filepath.Join(m.tree, "feature.txt"), "changed after approval preview")
			case "remote":
				m.remote.inject(strings.Repeat("a", 40), "refs/heads/main")
			case "round":
				if err := m.store.Update(func(st *workbench.State) error {
					c := st.Conversations["c"]
					c.Rounds = append(c.Rounds, workbench.Round{ID: "later", Phase: "finished"})
					st.Conversations["c"] = c
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			case "policy":
				p := d.Policy
				p.Enabled = false
				if _, err := m.store.SaveDeliveryPolicy("disable", p.Version, p); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := manager.Accept(context.Background(), "accept-changed", d.ID, d.AcceptanceToken, d.Version); err == nil {
				t.Fatal("accepted a changed candidate")
			}
			fresh := m.mustDelivery()
			if fresh.AcceptedSHA != "" || fresh.AcceptanceToken != "" || fresh.Phase != "blocked" {
				t.Fatalf("stale grant remains: %s %s", fresh.Phase, fresh.BlockCode)
			}
		})
	}
}

func TestDeliveryStopsBeforeCommitAfterPause(t *testing.T) {
	m, manager, d := recoveryStageFixture(t)
	d.Phase = "local_checking"
	d, err := m.store.AdvanceDelivery(d.ID, d.Version, d, nil)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(m.tree, "feature.txt"), "dirty")
	if _, err := m.store.ControlDelivery("pause", d.ID, "pause", "", d.Version); err != nil {
		t.Fatal(err)
	}
	before := headOf(t, m.tree)
	manager.leases = map[string]agent.DeliveryLease{}
	manager.step(d)
	if after := headOf(t, m.tree); after != before {
		t.Fatal("stale worker committed after pause")
	}
}

func TestCIWaitPolicies(t *testing.T) {
	for _, which := range []string{"transport", "trigger"} {
		t.Run(which, func(t *testing.T) {
			m, manager, d := recoveryStageFixture(t)
			d.Phase = "task_ci"
			d.CIDeadline = m.clock.Now().Add(time.Hour)
			d.TriggerDeadline = m.clock.Now().Add(-time.Minute)
			calls := 0
			client, err := githubactions.NewClient(githubactions.ClientConfig{Token: func(context.Context, string) (string, error) { return "fake", nil }, HTTP: &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
				calls++
				if which == "transport" {
					return respond(503, nil, ""), nil
				}
				return respond(200, nil, `{"total_count":0,"workflow_runs":[]}`), nil
			})}})
			if err != nil {
				t.Fatal(err)
			}
			manager.cfg.Actions = client
			d, err = m.store.AdvanceDelivery(d.ID, d.Version, d, nil)
			if err != nil {
				t.Fatal(err)
			}
			out, _ := manager.stageTaskCI(d)
			if which == "trigger" {
				if out.Phase != "blocked" || out.BlockCode != "ci_trigger_deadline" {
					t.Fatalf("missing workflow: %s %s", out.Phase, out.BlockCode)
				}
				return
			}
			if out.Phase != "task_ci" {
				t.Fatalf("transient failure became terminal: %s", out.BlockCode)
			}
			manager.stageTaskCI(*m.mustDelivery())
			if calls != 1 {
				t.Fatalf("retry ignored backoff, calls=%d", calls)
			}
		})
	}
}

func TestPausedPushCannotResumeDuringRecovery(t *testing.T) {
	m, manager, d := recoveryStageFixture(t)
	d.Phase = "paused"
	intent := workbench.DeliveryStep{ID: "before-pause", Kind: "push_task", DeliveryID: d.ID, InputFingerprint: d.CandidateSHA, Phase: "running", StartedAt: m.clock.Now()}
	d, err := m.store.AdvanceDelivery(d.ID, d.Version, d, &intent)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.recoverOne(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if got := m.mustDelivery(); got.Phase != "paused" {
		t.Fatalf("recovery promoted paused delivery to %s", got.Phase)
	}
}

func TestCIPassCannotExceedActiveBudget(t *testing.T) {
	m, manager, d := recoveryStageFixture(t)
	d.Phase = "task_ci"
	d.ActiveSince = m.clock.Now().Add(-2 * time.Hour)
	d.CIDeadline = m.clock.Now().Add(time.Hour)
	d, err := m.store.AdvanceDelivery(d.ID, d.Version, d, nil)
	if err != nil {
		t.Fatal(err)
	}
	manager.lastCI = map[string]string{}
	out, _ := manager.step(d)
	if out.Phase != "blocked" || out.BlockCode != "repair_deadline" {
		t.Fatalf("active budget ignored: %s %s", out.Phase, out.BlockCode)
	}
}

func TestLocalUnknownFailureIsNotSourceEvidence(t *testing.T) {
	for _, ev := range []CheckEvidence{{Summary: "runner unavailable"}, {Summary: "--- FAIL: TestExample", Truncated: true}} {
		if ok, _ := ClassifyFailure(githubactions.FailureEvidence{Code: "failure"}, &ev); ok {
			t.Fatal("unknown or truncated local log charged to model")
		}
	}
}

func TestDeliveryRevokedDuringCheckCannotCommit(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "started")
	release := filepath.Join(t.TempDir(), "release")
	m := newMachineWithPolicy(t, true, func(p *workbench.ProjectDeliveryPolicy) {
		p.Checks[0].Argv = []string{"/bin/sh", "-c", `touch "$1"; for i in $(seq 1 150); do test ! -f "$2" || exit 0; sleep 0.02; done; exit 2`, "fixture", marker, release}
	})
	before := headOf(t, m.tree)
	m.finishRound(happyReport())
	m.waitPhase(t, "local_checking")
	end := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("check never ran")
		}
		time.Sleep(5 * time.Millisecond)
	}
	p := m.mustDelivery().Policy
	p.Enabled = false
	if _, err := m.store.SaveDeliveryPolicy("disable-during-check", p.Version, p); err != nil {
		t.Fatal(err)
	}
	writeFile(t, release, "ok")
	m.waitPhase(t, "blocked")
	if headOf(t, m.tree) != before || m.remote.pushCount() != 0 {
		t.Fatal("revoked delivery committed or pushed")
	}
}
