package safety_test

// Unit tests for the four safety guards that had no direct test: sync-window,
// idempotency, blast-radius and autonomy-level (statement Section 19: "unit tests per
// guard"). Each guard is first run on its own, then once inside the full chain to show
// where it stops an action.

import (
	"strings"
	"testing"
	"time"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/safety"
)

// only returns the single guard with this name from the default chain.
func only(t *testing.T, name string) []safety.Guard {
	t.Helper()
	for _, g := range safety.DefaultChain() {
		if g.Name() == name {
			return []safety.Guard{g}
		}
	}
	t.Fatalf("guard %q is not in the default chain", name)
	return nil
}

// check runs one guard alone and returns its result.
func check(t *testing.T, name string, c safety.Context) domain.GuardResult {
	t.Helper()
	return safety.Evaluate(only(t, name), c).Results[0]
}

// clean is an action every guard lets through at L3: an old human change, no
// controllers, an idempotent reversible single-object rollback.
func clean() safety.Context {
	c := ctx(change("farhana@example", 3*time.Hour, "tune pool", false))
	c.Autonomy, c.Action.Required = domain.L3Act, domain.L2Approve
	return c
}

func resultOf(d safety.Decision, guard string) (domain.GuardResult, bool) {
	for _, r := range d.Results {
		if r.Guard == guard {
			return r, true
		}
	}
	return domain.GuardResult{}, false
}

func TestCleanActionPassesTheWholeChainAtL3(t *testing.T) {
	d := safety.Evaluate(safety.DefaultChain(), clean())
	if d.Verdict != domain.VerdictPass || len(d.Results) != len(safety.DefaultChain()) {
		t.Fatalf("baseline must pass every guard: %s by %s, %d results", d.Verdict, blocker(d), len(d.Results))
	}
}

// --- sync-window ---

func TestSyncWindowGuard(t *testing.T) {
	c := clean()
	if r := check(t, safety.GuardSyncWindow, c); r.Verdict != domain.VerdictPass {
		t.Fatalf("no controllers: want PASS, got %+v", r)
	}

	c.Controllers = []domain.Controller{{Name: "argocd", Path: "infra/mesh"}}
	if r := check(t, safety.GuardSyncWindow, c); r.Verdict != domain.VerdictPass {
		t.Fatalf("open sync window: want PASS, got %+v", r)
	}

	c.Controllers = []domain.Controller{{Name: "flux", Path: "infra/mesh"}, {Name: "argocd", Path: "infra/mesh", SyncWindowDeny: true}}
	r := check(t, safety.GuardSyncWindow, c)
	if r.Verdict != domain.VerdictHold || r.Evidence["controller"] != "argocd" || !strings.Contains(r.Reason, "argocd") {
		t.Fatalf("deny sync window: want HOLD naming argocd, got %+v", r)
	}
}

func TestSyncWindowHoldsTheChainUntilApproved(t *testing.T) {
	c := clean()
	c.Controllers = []domain.Controller{{Name: "argocd", Path: "infra/mesh", SyncWindowDeny: true}}
	d := safety.Evaluate(safety.DefaultChain(), c)
	if d.Verdict != domain.VerdictHold || blocker(d) != safety.GuardSyncWindow {
		t.Fatalf("want HOLD by sync-window, got %s by %s", d.Verdict, blocker(d))
	}
	c.Approved, c.ApprovedBy = true, "platform-demo"
	if d := safety.Evaluate(safety.DefaultChain(), c); d.Verdict != domain.VerdictPass {
		t.Fatalf("a named approval releases the sync-window hold: %s by %s", d.Verdict, blocker(d))
	}
}

// --- idempotency ---

func TestIdempotencyGuard(t *testing.T) {
	cases := []struct {
		name       string
		class      domain.IdempotencyClass
		reversible bool
		want       domain.Verdict
		reason     string
	}{
		{"idempotent and reversible", domain.Idempotent, true, domain.VerdictPass, "reversible"},
		{"idempotent without a reversal path", domain.Idempotent, false, domain.VerdictHold, "no reversal path"},
		{"non-idempotent", domain.NonIdempotent, true, domain.VerdictHold, "non-idempotent"},
		{"irreversible", domain.Irreversible, true, domain.VerdictRefuse, "irreversible"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := clean()
			c.Action.Class, c.Action.Reversible = tc.class, tc.reversible
			r := check(t, safety.GuardIdempotency, c)
			if r.Verdict != tc.want || !strings.Contains(r.Reason, tc.reason) {
				t.Fatalf("want %s (%q), got %+v", tc.want, tc.reason, r)
			}
		})
	}
}

func TestIrreversibleActionIsRefusedEvenWhenApproved(t *testing.T) {
	c := clean()
	c.Action.Class = domain.Irreversible
	c.Approved, c.ApprovedBy = true, "platform-demo"
	d := safety.Evaluate(safety.DefaultChain(), c)
	if d.Verdict != domain.VerdictRefuse || blocker(d) != safety.GuardIdempotency {
		t.Fatalf("want REFUSE by idempotency despite approval, got %s by %s", d.Verdict, blocker(d))
	}
	for _, later := range []string{safety.GuardBlastRadius, safety.GuardAutonomy, safety.GuardApproval} {
		if _, ok := resultOf(d, later); ok {
			t.Fatalf("a REFUSE stops the chain: %s must not be consulted", later)
		}
	}
}

// --- blast-radius ---

func TestBlastRadiusGuard(t *testing.T) {
	for radius, want := range map[string]domain.Verdict{
		"single-object": domain.VerdictPass,
		"single-route":  domain.VerdictPass,
		"":              domain.VerdictPass, // unset means the default, one object
		"service":       domain.VerdictHold,
		"platform":      domain.VerdictHold,
	} {
		c := clean()
		c.Action.BlastRadius = radius
		r := check(t, safety.GuardBlastRadius, c)
		if r.Verdict != want {
			t.Errorf("blast radius %q: want %s, got %+v", radius, want, r)
		}
		if want == domain.VerdictHold && !strings.Contains(r.Reason, radius) {
			t.Errorf("blast radius %q: the hold must name the radius, got %q", radius, r.Reason)
		}
	}
}

func TestWideBlastRadiusHoldsTheChain(t *testing.T) {
	c := clean()
	c.Action.BlastRadius = "service"
	d := safety.Evaluate(safety.DefaultChain(), c)
	if d.Verdict != domain.VerdictHold || blocker(d) != safety.GuardBlastRadius {
		t.Fatalf("want HOLD by blast-radius, got %s by %s", d.Verdict, blocker(d))
	}
}

// --- autonomy-level ---

func TestAutonomyGuard(t *testing.T) {
	cases := []struct {
		name     string
		level    domain.AutonomyLevel
		required domain.AutonomyLevel
		kill     bool
		want     domain.Verdict
		seen     string // the level the guard reports
	}{
		{"L3 acts within guardrails", domain.L3Act, domain.L2Approve, false, domain.VerdictPass, ""},
		{"L3 meets an L3 action", domain.L3Act, domain.L3Act, false, domain.VerdictPass, ""},
		{"L2 needs a human", domain.L2Approve, domain.L2Approve, false, domain.VerdictHold, "L2"},
		{"L1 only suggests", domain.L1Suggest, domain.L1Suggest, false, domain.VerdictHold, "L1"},
		{"L0 only observes", domain.L0Observe, domain.L0Observe, false, domain.VerdictHold, "L0"},
		{"kill switch forces L0", domain.L3Act, domain.L2Approve, true, domain.VerdictHold, "L0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := clean()
			c.Autonomy, c.Action.Required, c.KillSwitch = tc.level, tc.required, tc.kill
			r := check(t, safety.GuardAutonomy, c)
			if r.Verdict != tc.want {
				t.Fatalf("want %s, got %+v", tc.want, r)
			}
			if tc.seen != "" && r.Evidence["level"] != tc.seen {
				t.Fatalf("the hold must report level %s, got %v", tc.seen, r.Evidence["level"])
			}
		})
	}
}

func TestAutonomyBelowL3HoldsForApproval(t *testing.T) {
	c := clean()
	c.Autonomy = domain.L2Approve
	d := safety.Evaluate(safety.DefaultChain(), c)
	if d.Verdict != domain.VerdictHold || blocker(d) != safety.GuardAutonomy {
		t.Fatalf("want HOLD by autonomy-level, got %s by %s", d.Verdict, blocker(d))
	}
	if r, _ := resultOf(d, safety.GuardApproval); r.Verdict != domain.VerdictHold {
		t.Fatalf("approval must be required once autonomy holds: %+v", r)
	}
	c.Approved, c.ApprovedBy = true, "platform-demo"
	if d := safety.Evaluate(safety.DefaultChain(), c); d.Verdict != domain.VerdictPass {
		t.Fatalf("a named approval at L2 lets the action run: %s by %s", d.Verdict, blocker(d))
	}
}
