package main

// R13: the platform's own traces. Opt-in: set OTEL_EXPORTER_OTLP_ENDPOINT (for example
// http://localhost:4318, the Collector in stack/) and every API request, workflow stage,
// tool call and LLM call becomes a span. Unset, tracer stays a no-op and nothing changes.

import (
	"context"
	"time"

	"chabagan/internal/adapters/tracing"
	"chabagan/internal/core/ports"
	"chabagan/internal/platform/bootstrap"
)

// tracer is set once in run(), before the wire_* functions read it.
var tracer ports.Tracer = ports.NoopTracer{}

// startTracing installs the exporter from the environment and returns the flush func.
func startTracing(app *bootstrap.App) func() {
	t, closeFn := tracing.FromEnv("chabagan-api", app.Cfg.Instance, app.Cfg.Version, app.Log)
	tracer = t
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		closeFn(ctx)
	}
}
