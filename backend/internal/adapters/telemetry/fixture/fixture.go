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
)

type indexFile struct {
	Seed      int64 `json:"seed"`
	Scenarios []struct {
		ID   string `json:"id"`
		File string `json:"file"`
	} `json:"scenarios"`
}

type compactFile struct {
	Scenario    string            `json:"scenario"`
	Title       string            `json:"title"`
	Reading     string            `json:"reading"`
	Corrections []string          `json:"corrections"`
	Window      detect.Window     `json:"window"`
	LogLines    []agent.LogRecord `json:"log_lines"`
	Context     struct {
		Services []detect.ServiceRef `json:"services"`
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
	logs      map[string][]agent.LogRecord
}

// Logs returns the fixture's original proxy log evidence.
func (s *Set) Logs(id string) []agent.LogRecord { return s.logs[id] }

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
	set := &Set{Dir: dir, Seed: idx.Seed, logs: make(map[string][]agent.LogRecord)}
	for _, e := range idx.Scenarios {
		sc, logs, err := loadOne(filepath.Join(dir, filepath.Base(e.File)), e.ID)
		if err != nil {
			return nil, err
		}
		set.Scenarios = append(set.Scenarios, sc)
		set.logs[sc.ID] = logs
	}
	return set, nil
}

func loadOne(path, id string) (detect.Scenario, []agent.LogRecord, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a file named by the operator's index.json, base name only
	if err != nil {
		return detect.Scenario{}, nil, fmt.Errorf("fixtures: %w", err)
	}
	var f compactFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return detect.Scenario{}, nil, fmt.Errorf("fixtures: %s: %w", filepath.Base(path), err)
	}
	col := map[string]int{}
	for i, c := range f.Requests.Columns {
		col[c] = i
	}
	for _, need := range []string{"timestamp", "route", "outcome", "attempt_number", "is_canary", "mesh_rejected"} {
		if _, ok := col[need]; !ok {
			return detect.Scenario{}, nil, fmt.Errorf("fixtures: %s: request_observations has no %q column", filepath.Base(path), need)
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
	return scenario, f.LogLines, err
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
