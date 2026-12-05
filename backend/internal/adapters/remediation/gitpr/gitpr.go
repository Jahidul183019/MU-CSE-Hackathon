// Package gitpr is the simulated Git host for the R11 revert saga: branches, commits,
// pull requests, CI, merge and the GitOps sync, all in memory and labelled simulated.
// It is idempotent on the branch name (opening the same revert twice gives the same
// PR); WithFailure fails one step of one saga so the compensations can be shown.
package gitpr

import (
	"context"
	"crypto/sha1" //nolint:gosec // G505: git object ids are SHA-1 by definition; used as ids, not for security
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// Host implements ports.GitHost in memory.
type Host struct {
	mu      sync.Mutex
	now     func() time.Time
	nextPR  int
	branch  map[string]bool
	prs     map[int]*domain.PRState
	byHead  map[string]int
	reverts []string
	// BaseURL forms PR links.
	BaseURL string
}

// New returns an empty simulated host.
func New(now func() time.Time) *Host {
	if now == nil {
		now = time.Now
	}
	return &Host{now: now, nextPR: 100, branch: map[string]bool{}, prs: map[int]*domain.PRState{}, byHead: map[string]int{},
		BaseURL: "https://git.simulated.local"}
}

func sha(parts ...string) string {
	x := sha1.New() //nolint:gosec // G401: a git-style commit id, not a security use
	for _, p := range parts {
		x.Write([]byte(p))
		x.Write([]byte{0})
	}
	return hex.EncodeToString(x.Sum(nil))
}

func (h *Host) CreateBranch(_ context.Context, repo, branch, base string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.branch[repo+"#"+branch] = true
	return nil
}

func (h *Host) DeleteBranch(_ context.Context, repo, branch string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.branch, repo+"#"+branch)
	return nil
}

func (h *Host) CommitPatch(_ context.Context, pr domain.RevertPR) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.branch[pr.Repository+"#"+pr.Branch] {
		return "", fmt.Errorf("branch %s does not exist", pr.Branch)
	}
	return sha(pr.Repository, pr.Branch, pr.Patch), nil
}

func (h *Host) OpenPR(_ context.Context, pr domain.RevertPR) (domain.PRState, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	key := pr.Repository + "#" + pr.Branch
	if n, ok := h.byHead[key]; ok && h.prs[n].State == "open" {
		return *h.prs[n], nil // idempotent: same branch, same PR
	}
	h.nextPR++
	st := &domain.PRState{Number: h.nextPR, URL: fmt.Sprintf("%s/%s/pull/%d", h.BaseURL, pr.Repository, h.nextPR),
		State: "open", HeadSHA: sha(pr.Repository, pr.Branch, pr.Patch), CI: "pending", Simulated: true}
	h.prs[st.Number], h.byHead[key] = st, st.Number
	return *st, nil
}

func (h *Host) ClosePR(_ context.Context, _ string, number int) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if p, ok := h.prs[number]; ok && p.State == "open" {
		p.State = "closed"
	}
	return nil
}

func (h *Host) CIStatus(_ context.Context, _ string, number int) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.prs[number]
	if !ok {
		return "", fmt.Errorf("PR #%d not found", number)
	}
	p.CI = "passed"
	return p.CI, nil
}

func (h *Host) Merge(_ context.Context, _ string, number int) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.prs[number]
	if !ok || p.State == "closed" {
		return "", fmt.Errorf("PR #%d is not open", number)
	}
	if p.State == "merged" {
		return p.MergeSHA, nil
	}
	p.State, p.MergeSHA = "merged", sha("merge", p.HeadSHA)
	return p.MergeSHA, nil
}

func (h *Host) RevertMerge(_ context.Context, repo, mergeSHA string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reverts = append(h.reverts, mergeSHA)
	return sha("revert", repo, mergeSHA), nil
}

func (h *Host) WaitSynced(ctx context.Context, _ string, mergeSHA string, _ time.Duration) (time.Time, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return time.Time{}, err
	}
	return h.now().UTC(), nil
}

// PR returns a pull request's current state (for tests and the UI).
func (h *Host) PR(number int) (domain.PRState, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.prs[number]
	if !ok {
		return domain.PRState{}, false
	}
	return *p, true
}

// BranchExists reports whether a branch is present.
func (h *Host) BranchExists(repo, branch string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.branch[repo+"#"+branch]
}

// Reverted lists merge commits that were reverted by a compensation.
func (h *Host) Reverted() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.reverts...)
}

// failing is the same host, failing once at one step for this saga only.
type failing struct {
	*Host
	step string
	used bool
}

func (f *failing) check(step string) error {
	if !f.used && f.step == step {
		f.used = true
		return fmt.Errorf("simulated failure at %s", step)
	}
	return nil
}

// WithFailure returns a view of the host that fails once at the named step, without
// changing the shared host for other callers.
func (h *Host) WithFailure(step string) ports.GitHost { return &failing{Host: h, step: step} }

func (f *failing) CreateBranch(ctx context.Context, repo, branch, base string) error {
	if err := f.check("create_branch"); err != nil {
		return err
	}
	return f.Host.CreateBranch(ctx, repo, branch, base)
}
func (f *failing) DeleteBranch(ctx context.Context, repo, branch string) error {
	if err := f.check("delete_branch"); err != nil {
		return err
	}
	return f.Host.DeleteBranch(ctx, repo, branch)
}
func (f *failing) CommitPatch(ctx context.Context, pr domain.RevertPR) (string, error) {
	if err := f.check("commit"); err != nil {
		return "", err
	}
	return f.Host.CommitPatch(ctx, pr)
}
func (f *failing) OpenPR(ctx context.Context, pr domain.RevertPR) (domain.PRState, error) {
	if err := f.check("open_pr"); err != nil {
		return domain.PRState{}, err
	}
	return f.Host.OpenPR(ctx, pr)
}
func (f *failing) ClosePR(ctx context.Context, repo string, n int) error {
	if err := f.check("close_pr"); err != nil {
		return err
	}
	return f.Host.ClosePR(ctx, repo, n)
}
func (f *failing) CIStatus(ctx context.Context, repo string, n int) (string, error) {
	if f.check("ci") != nil {
		f.mu.Lock()
		if p, ok := f.prs[n]; ok {
			p.CI = "failed"
		}
		f.mu.Unlock()
		return "failed", nil
	}
	return f.Host.CIStatus(ctx, repo, n)
}
func (f *failing) Merge(ctx context.Context, repo string, n int) (string, error) {
	if err := f.check("merge"); err != nil {
		return "", err
	}
	return f.Host.Merge(ctx, repo, n)
}
func (f *failing) RevertMerge(ctx context.Context, repo, sha string) (string, error) {
	if err := f.check("revert_merge"); err != nil {
		return "", err
	}
	return f.Host.RevertMerge(ctx, repo, sha)
}
func (f *failing) WaitSynced(ctx context.Context, repo, sha string, d time.Duration) (time.Time, error) {
	if err := f.check("sync"); err != nil {
		return time.Time{}, fmt.Errorf("GitOps controller did not apply %s: %w", sha, err)
	}
	return f.Host.WaitSynced(ctx, repo, sha, d)
}
