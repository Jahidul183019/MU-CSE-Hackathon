package httpapi

// Owner: M2 (Anomaly Detection & Data). M1 created this file at H2 so M2 never has
// to edit router.go. Replace each notYet handler with the real one, and add the
// services you need to DetectDeps (wire them in cmd/api/wire_detect.go).
// Use s.mutating(api) for every POST/PUT/PATCH so auth, rate limit and idempotency apply.

import "github.com/go-chi/chi/v5"

// DetectDeps holds M2's services (detection engine, SLO config, fixture ingest, twin).
type DetectDeps struct{}

func (s *server) mountDetect(api chi.Router) {
	api.Get("/services", s.notYet("GET /services", "M2", "checkpoint 1"))
	api.Get("/slo", s.notYet("GET /slo", "M2", "checkpoint 1"))
	api.Get("/slo/{service}", s.notYet("GET /slo/{service}", "M2", "checkpoint 1"))
	api.Get("/observations", s.notYet("GET /observations", "M2", "checkpoint 1"))
	api.Get("/scenarios", s.notYet("GET /scenarios", "M2", "checkpoint 1"))

	m := s.mutating(api)
	m.Put("/slo/{service}", s.notYet("PUT /slo/{service}", "M2", "checkpoint 1"))
	m.Post("/scenarios/{id}/inject", s.notYet("POST /scenarios/{id}/inject", "M2", "checkpoint 1"))
	m.Post("/incidents/{id}/attribution", s.notYet("POST /incidents/{id}/attribution", "M2 + M3", "checkpoint 2"))
	m.Post("/twin/simulate", s.notYet("POST /twin/simulate", "M2", "P1"))
}
