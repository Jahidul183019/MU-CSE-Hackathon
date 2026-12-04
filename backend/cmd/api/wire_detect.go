package main

// Owner: M2 (Anomaly Detection & Data). Builds the R1 detection services: the fixture
// scenarios (FIXTURES_DIR, default fixtures/corrected) and the versioned SLO store.

import (
	"context"
	"os"
	"time"

	"chabagan/internal/adapters/store/postgres"
	"chabagan/internal/adapters/telemetry/fixture"
	httpapi "chabagan/internal/http"
	"chabagan/internal/platform/bootstrap"
)

func wireDetect(_ context.Context, app *bootstrap.App) httpapi.DetectDeps {
	dir := os.Getenv("FIXTURES_DIR")
	if dir == "" {
		dir = "fixtures/corrected"
	}
	deps := httpapi.DetectDeps{SLO: postgres.NewSLOStore(app.Pool), Now: time.Now}
	start := time.Now()
	set, err := fixture.Load(dir)
	if err != nil {
		app.Log.Warn("detection fixtures not loaded; R1 endpoints answer 503", "dir", dir, "err", err)
		deps.LoadErr = err
		return deps
	}
	deps.Scenarios = set
	deps.FixtureEvidence = set.Evidence
	if logs, changes, faults, err := fixture.CheckpointInputs(dir); err == nil {
		deps.InjectionLogs, deps.InjectionChanges, deps.PlanFaults = logs, changes, faults
	} else {
		app.Log.Warn("guardrail demo fixtures not loaded", "err", err)
	}
	app.Log.Info("detection fixtures loaded", "dir", dir, "scenarios", len(set.Scenarios), "seed", set.Seed,
		"ms", time.Since(start).Milliseconds())
	return deps
}
