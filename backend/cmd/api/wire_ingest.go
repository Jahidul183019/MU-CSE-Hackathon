package main

import (
	"os"

	"chabagan/internal/adapters/store/postgres"
	"chabagan/internal/adapters/telemetry/ingest"
	"chabagan/internal/core/ports"
	httpapi "chabagan/internal/http"
	"chabagan/internal/platform/bootstrap"
)

// wireIngest enables live data input (/api/ingest). Batches live in the shared store,
// so both API instances analyse the same datasets. INGEST_ENABLED=false turns it off.
func wireIngest(app *bootstrap.App, d *httpapi.AdvancedDeps) {
	if os.Getenv("INGEST_ENABLED") == "false" {
		app.Log.Info("live ingest disabled (INGEST_ENABLED=false)")
		return
	}
	var store ports.TelemetryIngest = ingest.NewMemoryStore()
	if app.Pool != nil {
		store = postgres.NewIngestStore(app.Pool)
	}
	d.Live = &ingest.Source{Store: store}
	d.OTLPToken = os.Getenv("OTLP_INGEST_TOKEN") // R7: the Collector's otlphttp exporter sends it as X-OTLP-Token
	app.Log.Info("live ingest enabled", "store", map[bool]string{true: "postgres", false: "memory"}[app.Pool != nil])
}
