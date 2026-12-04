package httpapi

import (
	"net/http"
	"strings"
	"testing"

	"chabagan/internal/adapters/remediation/gitpr"
	"chabagan/internal/core/ports"
)

func withGit(t *testing.T) func(*Deps) {
	adv := withAdvanced(t)
	return func(d *Deps) {
		adv(d)
		host := gitpr.New(nil)
		d.Advanced.Git = host
		d.Advanced.FailingGit = func(step string) ports.GitHost { return host.WithFailure(step) }
	}
}

func TestRevertPRSaga(t *testing.T) {
	h := newHarness(t, withGit(t))
	// Platform engineer: approval rights, so the saga merges and waits for the sync.
	r := h.do(http.MethodPost, "/api/advanced/scenarios/I/revert-pr", "platform-demo", "k-rev-1", "")
	sg, _ := r.body["saga"].(map[string]any)
	if r.status != http.StatusCreated || sg["status"] != "completed" {
		t.Fatalf("I revert: %d %v", r.status, r.body)
	}
	pr, _ := r.body["pull_request"].(map[string]any)
	if pr["good_value"] != "1024" || !strings.Contains(pr["patch"].(string), "http1MaxPendingRequests") {
		t.Fatalf("field-level PR: %v", pr)
	}
	// The agent may propose but not merge: the saga stops at an open PR.
	r = h.do(http.MethodPost, "/api/advanced/scenarios/Q/revert-pr", "auto-agent", "k-rev-2", "")
	sg, _ = r.body["saga"].(map[string]any)
	if r.status != http.StatusCreated || sg["status"] != "stopped" || r.body["merge_allowed"] != false {
		t.Fatalf("agent revert: %d %v", r.status, r.body)
	}
	// A failure after merge is compensated in reverse.
	r = h.do(http.MethodPost, "/api/advanced/scenarios/O/revert-pr", "platform-demo", "k-rev-3", `{"fail_at":"sync"}`)
	sg, _ = r.body["saga"].(map[string]any)
	if r.status != http.StatusConflict || sg["status"] != "compensated" {
		t.Fatalf("compensated revert: %d %v", r.status, r.body)
	}
	// Nothing to revert: metastable M (cause already gone), outside-mesh L, flag-based K.
	for id, code := range map[string]string{"M": "NOT_REVERTIBLE", "L": "NOT_REVERTIBLE", "K": "NOT_REVERTIBLE", "P": "NOT_REVERTIBLE"} {
		r = h.do(http.MethodPost, "/api/advanced/scenarios/"+id+"/revert-pr", "platform-demo", "k-rev-"+id, "")
		if r.status != http.StatusConflict || r.body["error"] != code {
			t.Fatalf("%s: %d %v", id, r.status, r.body)
		}
	}
	if r = h.do(http.MethodPost, "/api/advanced/scenarios/I/revert-pr", "platform-demo", "k-rev-bad", `{"fail_at":"moon"}`); r.status != http.StatusUnprocessableEntity {
		t.Fatalf("bad fail_at: %d", r.status)
	}
}
