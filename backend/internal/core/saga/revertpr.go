package saga

import (
	"context"
	"fmt"
	"strings"
	"time"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// BuildRevertPR turns an attributed Git change into a field-level revert: the one field
// goes back to its previous value. It refuses what a Git PR cannot undo.
func BuildRevertPR(c domain.ChangeEvent, ref string) (domain.RevertPR, error) {
	switch {
	case c.Source != domain.ChangeSourceGit:
		return domain.RevertPR{}, fmt.Errorf("the change came from %s, not Git: a Git PR would not undo it (revert it at its source)", c.Source)
	case c.Field == "" || c.PreviousValue == "":
		return domain.RevertPR{}, fmt.Errorf("the change has no field-level previous value: a field-level revert cannot be built, and a whole-commit revert is never proposed")
	case c.Path == "":
		return domain.RevertPR{}, fmt.Errorf("the change names no file path in the repository")
	}
	object := c.ObjectKind + "/" + c.ObjectName
	leaf := c.Field
	if i := strings.LastIndex(leaf, "."); i >= 0 {
		leaf = leaf[i+1:]
	}
	indent := strings.Repeat("  ", strings.Count(c.Field, ".")+1)
	branch := "ops-ai/" + sanitize(ref) + "/revert-" + sanitize(leaf)
	repo := c.Repository
	if repo == "" {
		repo = "infra-mesh"
	}
	pr := domain.RevertPR{
		Repository: repo, BaseRef: "main", Branch: branch, Path: c.Path, Object: object, Field: c.Field,
		BadValue: c.CurrentValue, GoodValue: c.PreviousValue, CauseSHA: c.CommitSHA,
		Title:  fmt.Sprintf("revert(%s): %s %s back to %s", c.ObjectName, leaf, c.CurrentValue, c.PreviousValue),
		Labels: []string{"ops-ai", "field-level-revert", "needs-human-review"},
		Meta:   map[string]string{"incident_ref": ref, "change_id": c.ID},
	}
	pr.Patch = fmt.Sprintf("--- a/%s\n+++ b/%s\n@@ %s @@\n-%s%s: %s\n+%s%s: %s\n", c.Path, c.Path, c.Field, indent, leaf, c.CurrentValue, indent, leaf, c.PreviousValue)
	pr.Body = fmt.Sprintf("Field-level revert proposed by CHA-BAGAN OPS AI for %s.\n\n"+
		"* Object: %s (%s)\n* Field: %s\n* Change: %s -> %s in %s by %s\n* This PR: %s -> %s, one field only; every other change in %s stays.\n\n"+
		"Evidence and the ruled-out alternatives are in the incident history. Merge needs a human review.",
		ref, object, c.Path, c.Field, c.PreviousValue, c.CurrentValue, short(c.CommitSHA), nonEmpty(c.Author, "unknown"),
		c.CurrentValue, c.PreviousValue, short(c.CommitSHA))
	return pr, nil
}

// Options control the Git saga.
type Options struct {
	// Merge lets the saga merge after CI passes. Without it the saga stops at an open,
	// reviewable PR (the agent proposes; a human merges).
	Merge bool
	// SyncTimeout bounds the wait for the GitOps controller to apply the merge.
	SyncTimeout time.Duration
}

// RevertSteps is the Git saga for one revert PR:
// branch -> commit -> open PR -> CI -> merge -> GitOps sync, each with its undo.
func RevertSteps(host ports.GitHost, pr domain.RevertPR, opt Options) ([]Step, *domain.PRState) {
	st := &domain.PRState{}
	return []Step{
		{
			Name: "create_branch",
			Do: func(ctx context.Context) (string, error) {
				return "branch " + pr.Branch + " from " + pr.BaseRef, host.CreateBranch(ctx, pr.Repository, pr.Branch, pr.BaseRef)
			},
			Compensate: func(ctx context.Context) (string, error) {
				return "deleted branch " + pr.Branch, host.DeleteBranch(ctx, pr.Repository, pr.Branch)
			},
		},
		{
			Name: "commit_field_patch",
			Do: func(ctx context.Context) (string, error) {
				sha, err := host.CommitPatch(ctx, pr)
				st.HeadSHA = sha
				return "committed " + pr.Field + " = " + pr.GoodValue + " as " + short(sha), err
			},
			// the commit lives only on the branch; deleting the branch undoes it
		},
		{
			Name: "open_pull_request",
			Do: func(ctx context.Context) (string, error) {
				s, err := host.OpenPR(ctx, pr)
				if err == nil {
					*st = mergeState(*st, s)
				}
				return fmt.Sprintf("opened PR #%d %s", s.Number, s.URL), err
			},
			Compensate: func(ctx context.Context) (string, error) {
				err := host.ClosePR(ctx, pr.Repository, st.Number)
				if err == nil && st.State == "open" {
					st.State = "closed" // a merged PR stays merged; its revert is recorded by the merge undo
				}
				return fmt.Sprintf("closed PR #%d unmerged", st.Number), err
			},
		},
		{
			Name: "ci_checks",
			Do: func(ctx context.Context) (string, error) {
				ci, err := host.CIStatus(ctx, pr.Repository, st.Number)
				st.CI = ci
				if err != nil {
					return "", err
				}
				if ci != "passed" {
					return "", fmt.Errorf("CI %s on PR #%d", ci, st.Number)
				}
				if !opt.Merge {
					return "CI passed", ErrStop{Reason: "PR is open and green; merging needs a human with approval rights"}
				}
				return "CI passed", nil
			},
		},
		{
			Name: "merge",
			Do: func(ctx context.Context) (string, error) {
				sha, err := host.Merge(ctx, pr.Repository, st.Number)
				st.MergeSHA, st.State = sha, "merged"
				return "merged as " + short(sha), err
			},
			Compensate: func(ctx context.Context) (string, error) {
				sha, err := host.RevertMerge(ctx, pr.Repository, st.MergeSHA)
				if err == nil {
					st.State = "merged, reverted"
				}
				return "reverted merge " + short(st.MergeSHA) + " with " + short(sha), err
			},
		},
		{
			Name: "gitops_sync",
			Do: func(ctx context.Context) (string, error) {
				timeout := opt.SyncTimeout
				if timeout <= 0 {
					timeout = 2 * time.Minute
				}
				at, err := host.WaitSynced(ctx, pr.Repository, st.MergeSHA, timeout)
				if err != nil {
					return "", err
				}
				st.SyncedAt = &at
				return "GitOps controller applied " + short(st.MergeSHA) + " at " + at.Format(time.RFC3339), nil
			},
		},
	}, st
}

func mergeState(cur, s domain.PRState) domain.PRState {
	s.HeadSHA = nonEmpty(s.HeadSHA, cur.HeadSHA)
	return s
}

func sanitize(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

func short(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return nonEmpty(sha, "?")
}
