package httpapi

import (
	"context"
	"net/http"
	"time"
)

// ReadinessCheck is one dependency reported by /readyz. Only Critical checks fail
// readiness. The store is critical: without it nginx must route around this instance.
// LLM, worker and telemetry are reported but never fail readiness, because an LLM
// outage must not take the API down (plan section 7.3).
type ReadinessCheck struct {
	Name     string
	Critical bool
	Check    func(ctx context.Context) (map[string]any, error)
}

func (s *server) healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "instance": s.Instance, "version": s.Version})
}

type checkResult struct {
	OK       bool           `json:"ok"`
	Critical bool           `json:"critical"`
	Details  map[string]any `json:"details,omitempty"`
	Error    string         `json:"error,omitempty"`
}

func (s *server) readyz(w http.ResponseWriter, r *http.Request) {
	ready := true
	results := make(map[string]checkResult, len(s.Readiness))
	for _, c := range s.Readiness {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		details, err := c.Check(ctx)
		cancel()
		res := checkResult{OK: err == nil, Critical: c.Critical, Details: details}
		if err != nil {
			res.Error = err.Error()
			if c.Critical {
				ready = false
			}
		}
		results[c.Name] = res
	}
	status, code := "ready", http.StatusOK
	if !ready {
		status, code = "not_ready", http.StatusServiceUnavailable
	}
	writeJSON(w, code, map[string]any{"status": status, "instance": s.Instance, "version": s.Version, "checks": results})
}
