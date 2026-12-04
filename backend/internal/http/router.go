// Package httpapi is the HTTP driving adapter. It translates requests into
// IncidentCommand calls and domain errors into the statement's error body.
// (Directory internal/http, package httpapi, to avoid shadowing net/http.)
//
// Ownership (no shared hot files): M1 owns router.go and routes_incidents.go;
// M2 owns routes_detect.go; M3 owns routes_agent.go. Each owner adds routes only
// in their own file. router.go mounts each area once.
package httpapi

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
	"chabagan/internal/platform/idempotency"
	"chabagan/internal/platform/obs"
)

// Limits are the edge's protective bounds (all from config).
type Limits struct {
	MaxBodyBytes      int64
	HandlerTimeout    time.Duration
	MutatingPerSecond float64
	Burst             int
	IdemWait          time.Duration
	IdemStale         time.Duration
}

// Deps is everything the HTTP adapter needs. The composition root (cmd/api) builds it.
type Deps struct {
	Incidents   ports.IncidentCommand
	Idempotency idempotency.Store
	Auth        *Auth
	Readiness   []ReadinessCheck
	Metrics     *obs.Metrics
	Log         *slog.Logger
	Instance    string
	Version     string
	Limits      Limits
	// CORSOrigins lists browser origins allowed to call the API cross-origin (cors.go).
	CORSOrigins []string

	Detect DetectDeps // M2: declared in routes_detect.go, wired in cmd/api/wire_detect.go
	Agent  AgentDeps  // M3: declared in routes_agent.go, wired in cmd/api/wire_agent.go
	// Workflow is the core incident chain (core/workflow), wired in cmd/api.
	Workflow WorkflowDeps
	// Advanced is the Part II evaluator (routes_advanced.go), wired in cmd/api/wire_advanced.go.
	Advanced *AdvancedDeps
	// Platform feeds R13 self-observation (routes_platform.go).
	Platform PlatformDeps
	// Lab feeds the concurrency lab (routes_lab.go).
	Lab LabDeps
}

type server struct {
	Deps
	limiter *limiter
}

// NewRouter builds the HTTP handler.
func NewRouter(d Deps) http.Handler {
	s := &server{Deps: d, limiter: newLimiter(d.Limits.MutatingPerSecond, d.Limits.Burst)}

	r := chi.NewRouter()
	r.Use(s.cors, s.requestMeta, s.recoverer, s.observe)
	r.NotFound(s.routeNotFound)
	r.MethodNotAllowed(s.methodNotAllowed)

	// Ops endpoints at the root, for container health checks and Prometheus.
	r.Get("/healthz", s.healthz)
	r.Get("/readyz", s.readyz)
	// Each scrape refreshes the dead-man gauges first, so the exported alert never reads a stale value.
	r.Method(http.MethodGet, "/metrics", s.refreshDeadMan(promhttp.HandlerFor(d.Metrics.Registry, promhttp.HandlerOpts{})))

	r.Route("/api", func(api chi.Router) {
		api.Use(s.timeout, s.limitBody, s.identify)
		api.NotFound(s.routeNotFound)
		api.MethodNotAllowed(s.methodNotAllowed)
		api.Get("/healthz", s.healthz)
		api.Get("/readyz", s.readyz)

		s.mountAuth(api)                        // auth.go (M1)
		s.mountIncidents(api)                   // routes_incidents.go (M1)
		s.mountDetect(api)                      // routes_detect.go (M2)
		s.mountAgent(api)                       // routes_agent.go (M3)
		s.mountAdvanced(api)                    // routes_advanced.go (Part II: R8-R10, scenarios I-Q)
		api.Get("/platform/slo", s.platformSLO) // routes_platform.go (R13: own SLO + dead-man's switch)
		s.mountIngest(api)                      // routes_ingest.go (live data input, predictions, compare)
		// routes_lab.go: streamed, so signed-in + rate limited but not wrapped by the Idempotency-Key middleware.
		api.With(s.requireUser, s.rateLimit).Post("/lab/concurrency", s.runConcurrencyLab)
	})
	return r
}

// mutating returns a router whose routes need a signed-in user, are rate limited per
// user, and honour the Idempotency-Key header (a replay is recorded on the incident).
// Every owner uses it for POST/PUT/PATCH/DELETE routes.
func (s *server) mutating(r chi.Router) chi.Router {
	return r.With(s.requireUser, s.rateLimit, s.idempotent)
}

// notYet answers routes that are in the API contract but not built yet, so the
// frontend can integrate against the final shape today.
func (s *server) notYet(route, owner, eta string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.fail(w, r, &domain.Error{
			Code:    domain.CodeNotImplemented,
			Message: route + " is part of the API contract and is being built",
			Detail:  "owner " + owner + ", planned for " + eta,
			Context: map[string]any{"route": route, "owner": owner, "eta": eta},
		})
	}
}

func (s *server) routeNotFound(w http.ResponseWriter, r *http.Request) {
	s.fail(w, r, &domain.Error{Code: domain.CodeNotFound, Message: "no route " + r.Method + " " + r.URL.Path,
		Detail: "see api/openapi.yaml for the available endpoints"})
}

func (s *server) methodNotAllowed(w http.ResponseWriter, r *http.Request) {
	s.fail(w, r, &domain.Error{Code: domain.CodeBadRequest, Message: r.Method + " is not allowed on " + r.URL.Path,
		Detail: "see api/openapi.yaml for the methods this route accepts"})
}
