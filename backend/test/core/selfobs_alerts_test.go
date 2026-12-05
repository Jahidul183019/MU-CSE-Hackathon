package core_test

// R13 / §14B: the three alerts fire on their condition and clear on their recovery
// condition, and each transition is kept as evidence.

import (
	"testing"
	"time"

	"chabagan/internal/core/selfobs"
)

func alertByName(t *testing.T, as []selfobs.AlertState, name string) selfobs.AlertState {
	t.Helper()
	for _, a := range as {
		if a.Name == name {
			return a
		}
	}
	t.Fatalf("alert %s missing", name)
	return selfobs.AlertState{}
}

func TestSelfAlertsFireAndClear(t *testing.T) {
	a := selfobs.NewAlerter()
	t0 := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	ok := selfobs.Signals{Objective: 0.995, OutboxMaxSec: 120}

	// Healthy start: nothing fires, every alert carries its definition.
	sig := ok
	sig.Requests = 1000
	as := a.Evaluate(t0, sig)
	if len(as) != 4 || as[0].Name != selfobs.AlertIndicatorBurn {
		t.Fatalf("want 4 alerts, §14B alert 1 (indicator_burn) first, got %d", len(as))
	}
	for _, x := range as {
		if x.Firing || x.Condition == "" || x.Window == "" || x.Recovery == "" || x.PromRule == "" {
			t.Fatalf("bad initial state: %+v", x)
		}
	}

	// 1. Burn: 10% of the next 200 requests fail = 20x burn, above 14.4x.
	sig.Requests, sig.ServerErrors = 1200, 20
	as = a.Evaluate(t0.Add(time.Minute), sig)
	if b := alertByName(t, as, selfobs.AlertBurn); !b.Firing || b.Since == nil {
		t.Fatalf("burn should fire: %+v", b)
	}
	// Recovery: once the failing minute leaves the 5-minute window, clean traffic clears it.
	sig.Requests = 5000
	a.Evaluate(t0.Add(7*time.Minute), sig)
	sig.Requests = 9000
	as = a.Evaluate(t0.Add(13*time.Minute), sig)
	b := alertByName(t, as, selfobs.AlertBurn)
	if b.Firing || len(b.Transitions) != 2 || b.Transitions[0].State != "firing" || b.Transitions[1].State != "cleared" {
		t.Fatalf("burn should have fired then cleared: %+v", b)
	}

	// 2. Worker stall: by the dead-man's switch, and by queue age alone.
	sig.DeadManFiring, sig.DeadManReason = true, "no worker has ever reported a heartbeat"
	if w := alertByName(t, a.Evaluate(t0.Add(14*time.Minute), sig), selfobs.AlertWorkerStall); !w.Firing {
		t.Fatalf("stall should fire on the dead-man: %+v", w)
	}
	sig.DeadManFiring, sig.OutboxOldestSec = false, 300
	if w := alertByName(t, a.Evaluate(t0.Add(15*time.Minute), sig), selfobs.AlertWorkerStall); !w.Firing {
		t.Fatalf("stall should keep firing on queue age: %+v", w)
	}
	sig.OutboxOldestSec = 5
	w := alertByName(t, a.Evaluate(t0.Add(16*time.Minute), sig), selfobs.AlertWorkerStall)
	if w.Firing || len(w.Transitions) != 2 {
		t.Fatalf("stall should clear: %+v", w)
	}

	// 3. Self-heal revert: a compensation fires it for 10 minutes, then it clears.
	a.RecordRevert(t0.Add(17 * time.Minute))
	if r := alertByName(t, a.Evaluate(t0.Add(18*time.Minute), sig), selfobs.AlertSelfHealRevert); !r.Firing {
		t.Fatalf("revert should fire: %+v", r)
	}
	r := alertByName(t, a.Evaluate(t0.Add(28*time.Minute), sig), selfobs.AlertSelfHealRevert)
	if r.Firing || len(r.Transitions) != 2 || r.Transitions[1].State != "cleared" {
		t.Fatalf("revert should clear after its window: %+v", r)
	}
}

// §14B alert 1: the monitored indicator crosses the page burn threshold. It fires while
// an open incident's indicator burns, keeps its state when the store cannot be read,
// and clears when no incident burns any more.
func TestIndicatorBurnAlertFiresAndClears(t *testing.T) {
	a := selfobs.NewAlerter()
	t0 := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	sig := selfobs.Signals{Objective: 0.995, OutboxMaxSec: 120}

	if b := alertByName(t, a.Evaluate(t0, sig), selfobs.AlertIndicatorBurn); b.Firing || b.Reason != "no incident source in this process" {
		t.Fatalf("no source: %+v", b)
	}
	sig.Indicator = &selfobs.IndicatorSignal{Burning: []string{"INC-1 payments-api: tier 1 burn 142.0x (1h) and 142.0x (5m) >= 14.4x"}}
	b := alertByName(t, a.Evaluate(t0.Add(time.Minute), sig), selfobs.AlertIndicatorBurn)
	if !b.Firing || b.Since == nil || len(b.Transitions) != 1 || b.Transitions[0].State != "firing" {
		t.Fatalf("should fire on a burning incident: %+v", b)
	}
	// Missing data is not a recovery: the alert keeps firing and says why.
	sig.Indicator = &selfobs.IndicatorSignal{Err: "connection refused"}
	b = alertByName(t, a.Evaluate(t0.Add(2*time.Minute), sig), selfobs.AlertIndicatorBurn)
	if !b.Firing || len(b.Transitions) != 1 {
		t.Fatalf("a store error must keep the state: %+v", b)
	}
	sig.Indicator = &selfobs.IndicatorSignal{Burning: []string{}}
	b = alertByName(t, a.Evaluate(t0.Add(3*time.Minute), sig), selfobs.AlertIndicatorBurn)
	if b.Firing || len(b.Transitions) != 2 || b.Transitions[1].State != "cleared" {
		t.Fatalf("should clear when nothing burns: %+v", b)
	}
}
