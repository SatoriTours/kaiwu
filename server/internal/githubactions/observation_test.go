package githubactions

import (
	"net/http"
	"strings"
	"testing"

	"github.com/SatoriTours/kaiwu/server/internal/workbench"
)

func TestObserveRevalidatedWorkflowDoesNotHideOtherRuns(t *testing.T) {
	k := key(workbench.DeliveryWorkflow{ID: 11}, workbench.DeliveryWorkflow{ID: 12})
	const created = "2026-10-17T10:00:00Z"
	round := 0
	client := clientFor(&fakeTransport{respondFor: func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "/11/runs") {
			if round > 0 {
				if req.Header.Get("If-None-Match") != `"success"` {
					t.Error("missing validator")
				}
				return respond(304, nil, ""), nil
			}
			return respond(200, map[string]string{"ETag": `"success"`}, runsPage(runJSON(900, 1, testBranch, testSHA, "push", "completed", "success", created))), nil
		}
		status, conclusion := "completed", "success"
		if round == 0 {
			status, conclusion = "in_progress", ""
		}
		if round == 2 {
			conclusion = "failure"
		}
		run := runJSON(901, round+1, testBranch, testSHA, "push", status, conclusion, created)
		return respond(200, nil, runsPage(strings.Replace(run, `"workflow_id":11`, `"workflow_id":12`, 1))), nil
	}})
	for _, want := range []string{StateWaiting, StatePassed, StateFailed} {
		got, err := client.Observe(t.Context(), k)
		if err != nil || got.State != want || len(got.Runs) != 2 || got.Runs[1].Attempt != round+1 {
			t.Fatalf("round %d want %s with both workflows, got %+v %v", round, want, got, err)
		}
		round++
	}
}

func TestObserveRevalidatedPagesRetainLinks(t *testing.T) {
	// Both run and job first pages are unchanged. The required job on the
	// second page changes while neither 304 response supplies a Link header.
	round := 0
	c := clientFor(&fakeTransport{respondFor: func(req *http.Request) (*http.Response, error) {
		isRun := strings.HasSuffix(req.URL.Path, "/runs")
		if req.URL.Query().Get("page") == "1" {
			if round > 0 {
				return respond(304, nil, ""), nil
			}
			body := jobsJSON()
			if isRun {
				body = runsPage()
			}
			return respond(200, map[string]string{"ETag": `"first"`, "Link": `<?page=2>; rel="next"`}, strings.Replace(body, `"total_count":0`, `"total_count":1`, 1)), nil
		}
		if isRun {
			return respond(200, nil, runsPage(runJSON(900, 1, testBranch, testSHA, "push", "completed", "success", "2026-10-17T10:00:00Z"))), nil
		}
		conclusion := "success"
		if round > 0 {
			conclusion = "skipped"
		}
		return respond(200, nil, jobsJSON(jobJSON(5001, "required-job", "completed", conclusion))), nil
	}})
	for _, want := range []string{StatePassed, StateBlocked} {
		got, err := c.Observe(t.Context(), key(requiredJobWorkflow()...))
		if err != nil || got.State != want || (round > 0 && got.Code != "required_job_skipped") {
			t.Fatalf("round %d: %+v %v", round, got, err)
		}
		round++
	}
}

func TestObserveRequiresCompleteMatchingEvidence(t *testing.T) {
	const created = "2026-10-17T10:00:00Z"
	run := runJSON(900, 1, testBranch, testSHA, "push", "completed", "success", created)
	job := jobJSON(5001, "required-job", "completed", "success")
	for name, tc := range map[string]struct{ runs, jobs string }{
		"wrong workflow":     {runsPage(strings.Replace(run, `"workflow_id":11`, `"workflow_id":12`, 1)), jobsJSON(job)},
		"wrong repository":   {runsPage(strings.Replace(run, `"id":900`, `"repository":{"id":999},"id":900`, 1)), jobsJSON(job)},
		"missing attempt":    {runsPage(strings.Replace(run, `"run_attempt":1`, `"run_attempt":0`, 1)), jobsJSON(job)},
		"missing runs":       {strings.Replace(runsPage(run), `"total_count":1`, `"total_count":2`, 1), jobsJSON(job)},
		"missing jobs":       {runsPage(run), strings.Replace(jobsJSON(job), `"total_count":1`, `"total_count":2`, 1)},
		"wrong run":          {runsPage(run), jobsJSON(strings.Replace(job, `"run_id":900`, `"run_id":901`, 1))},
		"missing sha":        {runsPage(run), jobsJSON(strings.Replace(job, testSHA, "", 1))},
		"pending job":        {runsPage(run), jobsJSON(strings.Replace(job, "completed", "queued", 1))},
		"duplicate name":     {runsPage(run), jobsJSON(jobJSON(5000, "required-job", "completed", "skipped"), job)},
		"pending conclusion": {runsPage(strings.Replace(run, "success", "", 1)), jobsJSON(job)},
		"new attempt":        {runsPage(run, runJSON(900, 2, testBranch, testSHA, "push", "in_progress", "", created)), jobsJSON(job)},
	} {
		t.Run(name, func(t *testing.T) {
			c := clientFor(&fakeTransport{routes: []fakeRoute{
				{path: "/repos/owner/repo/actions/workflows/11/runs", resp: canned(200, nil, tc.runs)},
				{path: "/repos/owner/repo/actions/runs/900/attempts/1/jobs", resp: canned(200, nil, tc.jobs)},
			}})
			got, err := c.Observe(t.Context(), key(requiredJobWorkflow()...))
			if err != nil || got.State == StatePassed {
				t.Fatalf("gate %+v, err %v", got, err)
			}
		})
	}
}

func TestFailureRequiresMatchingCompletedJob(t *testing.T) {
	k := key(requiredJobWorkflow()...)
	run := runJSON(900, 1, testBranch, testSHA, "push", "completed", "success", "2026-10-17T10:00:00Z")
	c := clientFor(&fakeTransport{routes: []fakeRoute{
		{path: "/repos/owner/repo/actions/workflows/11/runs", resp: canned(200, nil, runsPage(run))},
		{path: "/repos/owner/repo/actions/runs/900/attempts/1/jobs", resp: canned(200, nil, jobsJSON(jobJSON(5000, "other", "completed", "failure"), jobJSON(5001, "required-job", "completed", "failure")))},
		{path: "/repos/owner/repo/actions/jobs/5001/logs", resp: canned(200, nil, "feature.go:9:7: undefined: value")},
	}})
	obs, err := c.Observe(t.Context(), k)
	if err != nil || obs.State != StateFailed {
		t.Fatalf("obs %+v err %v", obs, err)
	}
	ev, err := c.Failure(t.Context(), k, obs)
	if err != nil || !ev.Repairable || !strings.Contains(ev.Summary, "feature.go") {
		t.Fatalf("evidence %+v err %v", ev, err)
	}
	k.SHA = testOtherSHA
	if _, err := c.Failure(t.Context(), k, obs); err == nil {
		t.Fatal("cross-candidate observation accepted")
	}
}
