package main

// Wires the core incident workflow (core/workflow) to its adapters: the fixture
// evidence source (anti-corruption layer), the simulated-cluster or Git-PR remediation
// adapter, the agent controls and the Reasoning adapter switch. Everything stateful
// lives in Postgres, so both API instances behave the same.

import (
	"context"
	"os"

	"chabagan/internal/adapters/reasoning/fault"
	"chabagan/internal/adapters/reasoning/rules"
	"chabagan/internal/adapters/reasoning/swap"
	"chabagan/internal/adapters/remediation/simcluster"
	"chabagan/internal/adapters/telemetry/fixture"
	"chabagan/internal/adapters/tracing"
	"chabagan/internal/core/agent"
	"chabagan/internal/core/ports"
	"chabagan/internal/core/workflow"
	httpapi "chabagan/internal/http"
	"chabagan/internal/platform/bootstrap"
)

func wireWorkflow(_ context.Context, app *bootstrap.App, deps httpapi.Deps) httpapi.WorkflowDeps {
	set, ok := deps.Detect.Scenarios.(*fixture.Set)
	if !ok || set == nil {
		app.Log.Warn("incident workflow disabled: fixture telemetry is not loaded")
		return httpapi.WorkflowDeps{}
	}
	mode := envOr("REMEDIATION_ADAPTER", "simcluster")
	out := httpapi.WorkflowDeps{Remediation: mode}

	an := deps.Agent.Logs
	if an != nil {
		options := map[string]ports.Reasoning{"rules": rules.New(), "fault": fault.New(deps.Detect.PlanFaults)}
		if recordedAdapter != nil {
			options["recorded"] = recordedAdapter
		}
		def := "recorded"
		if an.Primary != nil {
			options["live"], def = an.Primary, "live"
		}
		sw := swap.New(app.Store, options, envOr("REASONING_ADAPTER", def))
		// The analyzer's guardrails and fallbacks still wrap whatever is selected. R13: a span
		// per LLM call (a no-op wrapper returns the adapter unchanged when tracing is off).
		an.Primary = tracing.Reasoning(tracer, sw)
		for i := range an.Fallbacks {
			an.Fallbacks[i] = tracing.Reasoning(tracer, an.Fallbacks[i])
		}
		out.Adapters = sw
	}
	calibrator := &agent.Analyzer{Fallbacks: []ports.Reasoning{rules.New()}, PrimaryOff: "calibration"}
	out.Service = &workflow.Workflow{
		Incidents: deps.Incidents, Evidence: set, Scenarios: set, SLO: deps.Detect.SLO, Calibrator: calibrator,
		Remediation: tracing.Remediation(tracer, simcluster.New(app.Store, mode)), Control: app.Store, Seed: set.Seed, Now: deps.Detect.Now,
		Tracer: tracer,
	}
	if an != nil {
		out.Service.Logs = tracing.Logs(tracer, an) // a nil *Analyzer must stay a nil interface
	}
	app.Log.Info("incident workflow ready", "remediation", mode, "scenarios", len(set.Scenarios), "fixtures", os.Getenv("FIXTURES_DIR"))
	return out
}
