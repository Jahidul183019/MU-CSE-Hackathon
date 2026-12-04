// Package selfobs_test checks R13: the platform's own SLO and its dead-man's switch.
package selfobs_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"chabagan/internal/core/selfobs"
)

func TestHealthyPlatformMeetsItsOwnSLO(t *testing.T) {
	r := selfobs.Evaluate(selfobs.Snapshot{Requests: 1000, ServerErrors: 2, Fast: 995, Timed: 1000,
		HeartbeatAge: 4 * time.Second, HeartbeatSeen: true}, selfobs.DefaultObjectives())
	if !r.Healthy || !r.Availability.Met || !r.Latency.Met || r.DeadMan.Firing || r.DeadMan.State != "alive" {
		t.Fatalf("expected healthy: %+v", r)
	}
	if r.Availability.BudgetRemaining <= 0 || r.Availability.BudgetRemaining >= 1 {
		t.Fatalf("2 errors in 1000 at 99.5%% spends part of the budget: %v", r.Availability.BudgetRemaining)
	}
}

func TestOwnErrorsBurnOwnBudget(t *testing.T) {
	r := selfobs.Evaluate(selfobs.Snapshot{Requests: 100, ServerErrors: 5, Fast: 100, Timed: 100, HeartbeatSeen: true},
		selfobs.DefaultObjectives())
	if r.Availability.Met || r.Healthy || r.Availability.BudgetRemaining >= 0 {
		t.Fatalf("5%% server errors overspend a 0.5%% budget: %+v", r.Availability)
	}
}

func TestDeadMansSwitchFiresWhenWorkerFallsSilent(t *testing.T) {
	o := selfobs.DefaultObjectives()
	cases := map[string]selfobs.Snapshot{
		"stale":      {HeartbeatSeen: true, HeartbeatAge: 2 * time.Minute},
		"never_seen": {},
		"unknown":    {HeartbeatErr: errors.New("store down")},
	}
	for state, snap := range cases {
		r := selfobs.Evaluate(snap, o)
		if !r.DeadMan.Firing || r.DeadMan.State != state || r.Healthy {
			t.Fatalf("%s: %+v", state, r.DeadMan)
		}
		if !strings.Contains(r.DeadMan.AlertRule, "absent(") {
			t.Fatal("the exported rule must also fire when the heartbeat metric disappears")
		}
	}
}

func TestNoTrafficIsNoDataNotPerfect(t *testing.T) {
	r := selfobs.Evaluate(selfobs.Snapshot{HeartbeatSeen: true}, selfobs.DefaultObjectives())
	if !r.Availability.NoData || r.Availability.Ratio != 0 {
		t.Fatalf("zero requests must be labelled no data: %+v", r.Availability)
	}
}

func TestOutboxBacklogIsAFinding(t *testing.T) {
	r := selfobs.Evaluate(selfobs.Snapshot{HeartbeatSeen: true, OutboxOldestSec: 600}, selfobs.DefaultObjectives())
	if r.Outbox.Met || r.Healthy {
		t.Fatalf("a 10-minute-old outbox message breaks freshness: %+v", r.Outbox)
	}
}
