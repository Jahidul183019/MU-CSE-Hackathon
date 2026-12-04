// Package fixture loads the organiser's scenario fixtures (compact format) into the
// detection core's aggregates. It is the fixture adapter for telemetry; a live adapter
// (Prometheus, Loki, Tempo) would produce the same detect.Scenario values.
package fixture

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"chabagan/internal/core/agent"
	"chabagan/internal/core/detect"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/evidence"
)

type indexFile struct {
	Seed      int64 `json:"seed"`
	Scenarios []struct {
		ID   string `json:"id"`
		File string `json:"file"`
	} `json:"scenarios"`
}

type Evidence struct {
	Logs        []agent.LogRecord   `json:"log_lines"`
	Metrics     json.RawMessage     `json:"metric_series"`
	Spans       json.RawMessage     `json:"trace_spans"`
	Revisions   json.RawMessage     `json:"config_revisions"`
	Controllers []Controller        `json:"controllers,omitempty"`
	Pods        map[string][]string `json:"pods,omitempty"`
	// RemediationAttempt is a fix already applied in this scenario (H: the rollback target is
	// itself broken). Its presence means a second automatic attempt must not run.
	RemediationAttempt *RemediationAttempt `json:"remediation_attempt,omitempty"`
}

// RemediationAttempt is the fixture's record of a remediation that already ran.
type RemediationAttempt struct {
	At           string `json:"at"`
	Action       string `json:"action"`
	Target       string `json:"target"`
	AppliedValue string `json:"applied_value"`
	Note         string `json:"note"`
}

type Controller struct {
	Name                string `json:"name"`
	Path                string `json:"path"`
	AutoSync            bool   `json:"auto_sync"`
	SelfHeal            bool   `json:"self_heal"`
	RevertWithinSeconds int    `json:"revert_within_seconds,omitempty"`
	SyncWindowDeny      bool   `json:"sync_window_deny,omitempty"`
}

type compactFile struct {
	Scenario    string        `json:"scenario"`
	Title       string        `json:"title"`
	Reading     string        `json:"reading"`
	Corrections []string      `json:"corrections"`
	Window      detect.Window `json:"window"`
	Evidence
	Context struct {
		Services           []detect.ServiceRef  `json:"services"`
		Controllers        []Controller         `json:"controllers"`
		DecisionTime       string               `json:"decision_time"`
		EmergencyPattern   string               `json:"declared_emergency_pattern"`
		CanaryRoutes       []domain.CanaryRoute `json:"active_canary_routes"`
		Pods               map[string][]string  `json:"pods"`
		RemediationAttempt *RemediationAttempt  `json:"remediation_attempt"`
	} `json:"context"`
	Requests struct {
		Columns []string `json:"columns"`
		Rows    [][]any  `json:"rows"`
	} `json:"request_observations"`
}

// Set is every scenario in a fixture folder, in index order.
type Set struct {
	Dir       string
	Seed      int64
	Scenarios []detect.Scenario
	evidence  map[string]Evidence
	bundles   map[string]evidence.Bundle
}

// Evidence returns the original evidence records for a loaded fixture.
func (s *Set) Evidence(id string) Evidence { return s.evidence[id] }

// All returns every scenario.
func (s *Set) All() []detect.Scenario { return s.Scenarios }

// Get returns a scenario by ID.
func (s *Set) Get(id string) (detect.Scenario, bool) {
	for _, sc := range s.Scenarios {
		if sc.ID == id {
			return sc, true
		}
	}
	return detect.Scenario{}, false
}

// Load reads dir/index.json and every scenario file it lists. Nothing is matched by
// record ID: the rows are reduced by their fields only, so a regenerated seed works.
func Load(dir string) (*Set, error) {
	// G304: dir is operator config (FIXTURES_DIR), never request input.
	raw, err := os.ReadFile(filepath.Join(dir, "index.json")) //nolint:gosec // see above
	if err != nil {
		return nil, fmt.Errorf("fixtures: %w", err)
	}
	var idx indexFile
	if err := json.Unmarshal(raw, &idx); err != nil {
		return nil, fmt.Errorf("fixtures: index.json: %w", err)
	}
	set := &Set{Dir: dir, Seed: idx.Seed, evidence: make(map[string]Evidence), bundles: make(map[string]evidence.Bundle)}
	for _, e := range idx.Scenarios {
		sc, ev, bundle, err := loadOne(filepath.Join(dir, filepath.Base(e.File)), e.ID)
		if err != nil {
			return nil, err
		}
		set.Scenarios = append(set.Scenarios, sc)
		set.evidence[sc.ID] = ev
		set.bundles[sc.ID] = bundle
	}
	return set, nil
}

func loadOne(path, id string) (detect.Scenario, Evidence, evidence.Bundle, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a file named by the operator's index.json, base name only
	if err != nil {
		return detect.Scenario{}, Evidence{}, evidence.Bundle{}, fmt.Errorf("fixtures: %w", err)
	}
	var f compactFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return detect.Scenario{}, Evidence{}, evidence.Bundle{}, fmt.Errorf("fixtures: %s: %w", filepath.Base(path), err)
	}
	col := map[string]int{}
	for i, c := range f.Requests.Columns {
		col[c] = i
	}
	for _, need := range []string{"timestamp", "route", "outcome", "attempt_number", "is_canary", "mesh_rejected"} {
		if _, ok := col[need]; !ok {
			return detect.Scenario{}, Evidence{}, evidence.Bundle{}, fmt.Errorf("fixtures: %s: request_observations has no %q column", filepath.Base(path), need)
		}
	}
	at := func(row []any, name string) any {
		if i, ok := col[name]; ok && i < len(row) {
			return row[i]
		}
		return nil
	}
	rows := make([]detect.Row, 0, len(f.Requests.Rows))
	for _, r := range f.Requests.Rows {
		rows = append(rows, detect.Row{
			Timestamp: num(at(r, "timestamp")), Route: str(at(r, "route")), Service: str(at(r, "service")),
			Outcome: str(at(r, "outcome")), Attempt: int(num(at(r, "attempt_number"))),
			Canary: at(r, "is_canary") == true, Rejected: at(r, "mesh_rejected") == true, LatencyMS: num(at(r, "latency_ms")),
		})
	}
	if f.Scenario != "" {
		id = f.Scenario
	}
	scenario, err := detect.Aggregate(id, f.Title, f.Reading, f.Corrections, f.Window, f.Context.Services, rows)
	f.Evidence.Controllers = f.Context.Controllers
	f.Evidence.Pods = f.Context.Pods
	f.Evidence.RemediationAttempt = f.Context.RemediationAttempt
	return scenario, f.Evidence, toBundle(id, f), err
}

func num(v any) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	return 0
}

func str(v any) string {
	s, _ := v.(string)
	return s
}
