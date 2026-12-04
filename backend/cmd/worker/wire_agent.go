package main

// Owner: M3. Subscribe the agent to incident events (e.g. "incident.detected" starts
// a bounded agent run) and register agent jobs (approval-timeout scan, budgets).
// Handlers must be idempotent: delivery is at least once.

import (
	"chabagan/internal/core/events"
	"chabagan/internal/platform/bootstrap"
	"chabagan/internal/worker"
)

func registerAgent(_ *bootstrap.App, _ *events.Bus, _ *worker.Scheduler) {}
