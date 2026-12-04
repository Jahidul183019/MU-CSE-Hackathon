package main

// Owner: M2 (Anomaly Detection & Data). Build your services from app (app.Store,
// app.Pool, app.Clock, app.Cfg, app.Log) and return them in httpapi.DetectDeps.
// Add a readiness check by appending to the deps in a later wire step if you need one.

import (
	"context"

	httpapi "chabagan/internal/http"
	"chabagan/internal/platform/bootstrap"
)

func wireDetect(_ context.Context, _ *bootstrap.App) httpapi.DetectDeps {
	return httpapi.DetectDeps{}
}
