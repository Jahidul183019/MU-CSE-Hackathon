package main

// Part II evaluator inputs: the advanced fixtures (scenarios I-Q and the variants),
// translated by the OTLP anti-corruption layer. ADVANCED_FIXTURES_DIR overrides the
// default, which sits next to FIXTURES_DIR.

import (
	"os"
	"path/filepath"
	"time"

	"chabagan/internal/adapters/telemetry/otlpfixture"
	httpapi "chabagan/internal/http"
	"chabagan/internal/platform/bootstrap"
)

func wireAdvanced(app *bootstrap.App) *httpapi.AdvancedDeps {
	dir := os.Getenv("ADVANCED_FIXTURES_DIR")
	if dir == "" {
		base := os.Getenv("FIXTURES_DIR")
		if base == "" {
			base = "fixtures/corrected"
		}
		dir = filepath.Join(filepath.Dir(filepath.Clean(base)), "advanced")
	}
	start := time.Now()
	set, err := otlpfixture.Load(dir)
	if err != nil {
		app.Log.Warn("advanced fixtures not loaded; /api/advanced answers 503", "dir", dir, "err", err)
		d := &httpapi.AdvancedDeps{LoadErr: err}
		wireIngest(app, d) // live input still works without the seed fixtures
		return d
	}
	app.Log.Info("advanced fixtures loaded", "dir", dir, "scenarios", len(set.IDs()), "ms", time.Since(start).Milliseconds())
	d := &httpapi.AdvancedDeps{Scenarios: set}
	wireGit(d)
	wireIngest(app, d)
	return d
}
