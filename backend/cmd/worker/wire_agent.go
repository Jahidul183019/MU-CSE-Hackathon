package main

// Owner: M3. Subscribe the agent to incident events (e.g. "incident.detected" starts
// a bounded agent run) and register agent jobs (approval-timeout scan, budgets).
// Handlers must be idempotent: delivery is at least once.

import (
	"context"
	"time"

	"chabagan/internal/core/approvals"
	"chabagan/internal/core/events"
	"chabagan/internal/platform/bootstrap"
	"chabagan/internal/worker"
)

func registerAgent(app *bootstrap.App, _ *events.Bus, sched *worker.Scheduler) {
	// R15: an approval request that times out escalates; it never auto-approves. The
	// leader scans every 30 s; the escalation pages the platform engineer through the
	// existing incident.escalated subscriber (wire_core.go).
	timeout := app.Cfg.Worker.ApprovalTimeout
	if timeout <= 0 {
		app.Log.Warn("approval timeout disabled (worker.approval_timeout = 0): unanswered approvals will wait indefinitely")
		return
	}
	esc := approvals.Escalator{Incidents: app.Incidents, Timeout: timeout, Now: app.Clock.Now}
	log := app.Log.With("component", "approval-timeout")
	sched.Register(worker.Job{Name: "approval-timeout", Every: 30 * time.Second, Run: func(ctx context.Context) error {
		done, err := esc.Run(ctx)
		for _, d := range done {
			log.Info("approval timed out: incident escalated", "incident", d.IncidentID, "waited", d.Waited.Truncate(time.Second), "timeout", timeout)
		}
		return err
	}})
	app.Log.Info("approval timeout armed", "timeout", timeout)
}
