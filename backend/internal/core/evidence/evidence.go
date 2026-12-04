// Package evidence holds the telemetry an incident is analysed on, in domain types.
// Telemetry adapters (fixture today; Prometheus, Loki and Tempo later) fill a Bundle
// through their anti-corruption layer, so no core package ever parses vendor formats.
package evidence

import (
	"context"
	"sort"
	"strings"
	"time"

	"chabagan/internal/core/agent"
	"chabagan/internal/core/detect"
	"chabagan/internal/core/domain"
)

// Bundle is everything observed for one injected scenario.
type Bundle struct {
	Scenario           string                     `json:"scenario"`
	WindowStart        time.Time                  `json:"window_start"`
	WindowEnd          time.Time                  `json:"window_end"`
	DecisionTime       time.Time                  `json:"decision_time"` // the clock the safety guards use
	Services           []detect.ServiceRef        `json:"services"`
	Logs               []agent.LogRecord          `json:"logs"`
	Metrics            []domain.MetricPoint       `json:"metrics"`
	Spans              []domain.Span              `json:"spans"`
	Changes            []domain.ChangeEvent       `json:"changes"`
	Controllers        []domain.Controller        `json:"controllers"`
	Pods               map[string][]string        `json:"pods,omitempty"`
	CanaryRoutes       []domain.CanaryRoute       `json:"canary_routes,omitempty"`
	RemediationAttempt *domain.RemediationAttempt `json:"remediation_attempt,omitempty"`
	EmergencyPattern   string                     `json:"emergency_pattern,omitempty"`
}

// Source is the driven port that yields evidence bundles for an incident's scenario.
type Source interface {
	Bundle(ctx context.Context, scenario string) (Bundle, bool)
	// AllChanges lists every change event the change sources hold (GET /revisions).
	AllChanges(ctx context.Context) []domain.ChangeEvent
}

// Record is one raw evidence record, returned by GET /evidence/{id}.
type Record struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Scenario string `json:"scenario"`
	Value    any    `json:"value"`
}

// Find returns the record with the given ID, if the bundle holds it. Unknown IDs are
// never mapped to a valid one (statement Section 8).
func (b Bundle) Find(id string) (Record, bool) {
	for _, m := range b.Metrics {
		if m.ID == id {
			return Record{ID: id, Kind: "metric", Scenario: b.Scenario, Value: m}, true
		}
	}
	for _, l := range b.Logs {
		if l.ID == id {
			return Record{ID: id, Kind: "log", Scenario: b.Scenario, Value: l}, true
		}
	}
	for _, s := range b.Spans {
		if s.ID == id {
			return Record{ID: id, Kind: "span", Scenario: b.Scenario, Value: s}, true
		}
	}
	for _, c := range b.Changes {
		if c.ID == id {
			return Record{ID: id, Kind: "revision", Scenario: b.Scenario, Value: c}, true
		}
	}
	return Record{}, false
}

// IDs is the set of every record ID in the bundle (the output guard's reference set).
func (b Bundle) IDs() map[string]bool {
	out := map[string]bool{}
	for _, m := range b.Metrics {
		out[m.ID] = true
	}
	for _, l := range b.Logs {
		out[l.ID] = true
	}
	for _, s := range b.Spans {
		out[s.ID] = true
	}
	for _, c := range b.Changes {
		out[c.ID] = true
	}
	return out
}

// Metric returns the summed value of every series with the name whose labels contain
// all of want, and the IDs that contributed.
func (b Bundle) Metric(name string, want map[string]string) (float64, []string) {
	total, ids := 0.0, []string(nil)
	for _, m := range b.Metrics {
		if m.Name != name || !hasLabels(m.Labels, want) {
			continue
		}
		total += m.Value
		ids = append(ids, m.ID)
	}
	return total, ids
}

// HasMetric reports whether any series with the name exists.
func (b Bundle) HasMetric(name string) bool {
	for _, m := range b.Metrics {
		if m.Name == name {
			return true
		}
	}
	return false
}

func hasLabels(have, want map[string]string) bool {
	for k, v := range want {
		if have[k] != v {
			return false
		}
	}
	return true
}

// UpstreamName turns an Envoy cluster name such as
// "outbound|8080||ledger-service.payments.svc.cluster.local" into "ledger-service".
// The resolution goes through the cluster label, never through name similarity.
func UpstreamName(cluster string) string {
	parts := strings.Split(cluster, "|")
	host := parts[len(parts)-1]
	if i := strings.IndexByte(host, '.'); i >= 0 {
		host = host[:i]
	}
	return host
}

// EdgeServices returns the services on the edge request path, sorted.
func (b Bundle) EdgeServices() []string {
	var out []string
	for _, s := range b.Services {
		if s.EdgePath {
			out = append(out, s.ID)
		}
	}
	sort.Strings(out)
	return out
}

// Owner returns the owning team of a service, or "" when unknown.
func (b Bundle) Owner(service string) string {
	for _, s := range b.Services {
		if s.ID == service {
			return s.Owner
		}
	}
	return ""
}
