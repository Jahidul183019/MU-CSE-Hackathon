// Package saga_test checks R11: the Git revert runs as a Saga, every failure is
// compensated in reverse, and the PR changes one field only.
package saga_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"chabagan/internal/adapters/remediation/gitpr"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/saga"
)

func cause() domain.ChangeEvent {
	return domain.ChangeEvent{ID: "CHG-1", Source: domain.ChangeSourceGit, Repository: "infra-mesh",
		ObjectKind: "DestinationRule", ObjectName: "ledger-service", Path: "destinationrules/ledger-service.yaml",
		Field: "trafficPolicy.connectionPool.http.http1MaxPendingRequests", PreviousValue: "1024", CurrentValue: "10",
		CommitSHA: "a1b2c3d4e5f6", Author: "dev@example"}
}

func TestRunCompensatesDoneStepsInReverse(t *testing.T) {
	var order []string
	step := func(name string, fail bool) saga.Step {
		return saga.Step{Name: name,
			Do: func(context.Context) (string, error) {
				if fail {
					return "", errors.New("boom")
				}
				order = append(order, "do:"+name)
				return "", nil
			},
			Compensate: func(context.Context) (string, error) { order = append(order, "undo:"+name); return "", nil }}
	}
	r := saga.Run(context.Background(), []saga.Step{step("a", false), step("b", false), step("c", true)}, nil)
	if r.Status != saga.Compensated || r.FailedStep != "c" {
		t.Fatalf("result %+v", r)
	}
	if got := strings.Join(order, ","); got != "do:a,do:b,undo:b,undo:a" {
		t.Fatalf("compensation order = %s", got)
	}
}

func TestFailedUndoIsReportedNotHidden(t *testing.T) {
	r := saga.Run(context.Background(), []saga.Step{
		{Name: "a", Do: func(context.Context) (string, error) { return "", nil },
			Compensate: func(context.Context) (string, error) { return "", errors.New("cannot undo") }},
		{Name: "b", Do: func(context.Context) (string, error) { return "", errors.New("boom") }},
	}, nil)
	if r.Status != saga.CompensationFailed {
		t.Fatalf("an undo failure must escalate: %+v", r)
	}
}

func TestBuildRevertPRIsFieldLevel(t *testing.T) {
	pr, err := saga.BuildRevertPR(cause(), "INC-7")
	if err != nil {
		t.Fatal(err)
	}
	if pr.GoodValue != "1024" || pr.BadValue != "10" || !strings.HasPrefix(pr.Branch, "ops-ai/inc-7/") {
		t.Fatalf("pr %+v", pr)
	}
	minus, plus := 0, 0
	for _, l := range strings.Split(pr.Patch, "\n") {
		switch {
		case strings.HasPrefix(l, "---"), strings.HasPrefix(l, "+++"):
		case strings.HasPrefix(l, "-"):
			minus++
		case strings.HasPrefix(l, "+"):
			plus++
		}
	}
	if minus != 1 || plus != 1 || !strings.Contains(pr.Patch, "+        http1MaxPendingRequests: 1024") {
		t.Fatalf("one field changed, nothing else:\n%s", pr.Patch)
	}
	for _, bad := range []domain.ChangeEvent{
		func() domain.ChangeEvent { c := cause(); c.Source = domain.ChangeSourceFeatureFlag; return c }(),
		func() domain.ChangeEvent { c := cause(); c.PreviousValue = ""; return c }(),
	} {
		if _, err := saga.BuildRevertPR(bad, "INC-7"); err == nil {
			t.Fatalf("not revertible through Git: %+v", bad)
		}
	}
}

func TestGitSagaHappyPathMergesAndSyncs(t *testing.T) {
	host := gitpr.New(func() time.Time { return time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC) })
	pr, _ := saga.BuildRevertPR(cause(), "INC-7")
	steps, st := saga.RevertSteps(host, pr, saga.Options{Merge: true})
	r := saga.Run(context.Background(), steps, nil)
	if r.Status != saga.Completed || st.State != "merged" || st.SyncedAt == nil || st.CI != "passed" {
		t.Fatalf("result %+v state %+v", r, st)
	}
	// Opening the same revert again gives the same PR (idempotent on the branch).
	again, _ := saga.RevertSteps(host, pr, saga.Options{Merge: false})
	r2 := saga.Run(context.Background(), again, nil)
	if r2.Status != saga.Stopped && r2.Status != saga.Compensated {
		t.Fatalf("second run: %+v", r2)
	}
}

func TestGitSagaWithoutApprovalStopsAtOpenPR(t *testing.T) {
	host := gitpr.New(nil)
	pr, _ := saga.BuildRevertPR(cause(), "INC-8")
	steps, st := saga.RevertSteps(host, pr, saga.Options{Merge: false})
	r := saga.Run(context.Background(), steps, nil)
	if r.Status != saga.Stopped || st.State != "open" || st.MergeSHA != "" {
		t.Fatalf("the agent proposes, a human merges: %+v %+v", r, st)
	}
	if !host.BranchExists(pr.Repository, pr.Branch) {
		t.Fatal("a stopped saga keeps its PR for review")
	}
}

func TestGitSagaSyncFailureRevertsMergeClosesPRDeletesBranch(t *testing.T) {
	host := gitpr.New(nil)
	pr, _ := saga.BuildRevertPR(cause(), "INC-9")
	steps, st := saga.RevertSteps(host.WithFailure("sync"), pr, saga.Options{Merge: true})
	r := saga.Run(context.Background(), steps, nil)
	if r.Status != saga.Compensated || r.FailedStep != "gitops_sync" {
		t.Fatalf("result %+v", r)
	}
	var undone []string
	for _, e := range r.Log {
		if e.Phase == "compensate" && e.Status == "ok" {
			undone = append(undone, e.Step)
		}
	}
	if strings.Join(undone, ",") != "merge,open_pull_request,create_branch" {
		t.Fatalf("undo in reverse: %v", undone)
	}
	if len(host.Reverted()) != 1 || host.BranchExists(pr.Repository, pr.Branch) {
		t.Fatal("the merge must be reverted and the branch deleted")
	}
	if p, _ := host.PR(st.Number); p.State != "merged" {
		t.Fatalf("a merged PR stays merged; its effect is undone by a revert commit: %s", p.State)
	}
	if st.State != "merged, reverted" {
		t.Fatalf("the reported state must show the revert: %q", st.State)
	}
}

func TestGitSagaCIFailureClosesPR(t *testing.T) {
	host := gitpr.New(nil)
	pr, _ := saga.BuildRevertPR(cause(), "INC-10")
	steps, st := saga.RevertSteps(host.WithFailure("ci"), pr, saga.Options{Merge: true})
	r := saga.Run(context.Background(), steps, nil)
	if r.Status != saga.Compensated || r.FailedStep != "ci_checks" {
		t.Fatalf("result %+v", r)
	}
	if p, _ := host.PR(st.Number); p.State != "closed" || host.BranchExists(pr.Repository, pr.Branch) {
		t.Fatalf("a red PR is closed and its branch deleted: %+v", p)
	}
	if st.State != "closed" {
		t.Fatalf("the reported state must match the host: %q", st.State)
	}
}
