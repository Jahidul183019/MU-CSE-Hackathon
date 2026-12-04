package main

// Owner: M2. Subscribe detection work to events, and register periodic jobs
// (e.g. burn-ladder evaluation, verification ticks) with sched.Register.
// Handlers must be idempotent: delivery is at least once.

import (
	"chabagan/internal/core/events"
	"chabagan/internal/platform/bootstrap"
	"chabagan/internal/worker"
)

func registerDetect(_ *bootstrap.App, _ *events.Bus, _ *worker.Scheduler) {}
