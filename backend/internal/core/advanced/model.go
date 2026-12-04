// Package advanced is the Part II evaluator for scenarios I-R (statement §18, §21):
//
//   - R8 Observe: 72 hours of one-minute counters, all four burn tiers on real windows,
//     counter resets, scrape gaps reported as no-data, a latency SLI, a per-merchant SLI,
//     a low-traffic guard, Occurrences vs Timeslices.
//   - R9 Correlate: spans joined by trace, orphan CLIENT spans used as evidence, every
//     missing signal reported as a gap.
//   - R10 Attribute: every 5xx/429 classified by response_flags x reporter, change events
//     from four sources, candidates ranked by mechanism, then path, then recency, with
//     author, merger, bot and service account kept apart.
//   - R12 Verify: "cause removed, symptom persists" (metastable storm) detected.
//
// The input is already translated to domain types by an anti-corruption layer
// (adapters/telemetry/otlpfixture); nothing here knows a vendor format.
package advanced

import (
	"time"

	"chabagan/internal/core/domain"
)

// Controller is a GitOps controller that owns a path.
type Controller struct {
	Name     string `json:"name"`
	App      string `json:"app,omitempty"`
	Path     string `json:"path,omitempty"`
	AutoSync bool   `json:"auto_sync"`
	SelfHeal bool   `json:"self_heal"`
}

// Scenario is one advanced fixture in domain terms.
type Scenario struct {
	ID           string               `json:"id"`
	Title        string               `json:"title"`
	Start        time.Time            `json:"start"`
	Step         time.Duration        `json:"step"`
	Points       int                  `json:"points"`
	MeshMode     string               `json:"mesh_mode"`
	Protocol     string               `json:"protocol"`
	Controllers  []Controller         `json:"controllers"`
	StatsMatcher []string             `json:"stats_matcher"`
	Notes        []string             `json:"notes"`
	Series       []domain.Series      `json:"-"`
	Spans        []domain.Span        `json:"-"`
	Logs         []domain.LogLine     `json:"-"`
	Changes      []domain.ChangeEvent `json:"-"`
}

// SeriesIDLabel carries the evidence ID of a series (MET-<scenario>-<n>).
const SeriesIDLabel = "series_id"

// End is the time of the last point.
func (s Scenario) End() time.Time { return s.Start.Add(time.Duration(s.Points-1) * s.Step) }

// At is the time of point i.
func (s Scenario) At(i int) time.Time { return s.Start.Add(time.Duration(i) * s.Step) }

// Summary is the list view of a scenario.
type Summary struct {
	ID       string         `json:"id"`
	Title    string         `json:"title"`
	Start    time.Time      `json:"start"`
	End      time.Time      `json:"end"`
	Points   int            `json:"points"`
	Counts   map[string]int `json:"counts"`
	Sources  []string       `json:"change_sources"`
	MeshMode string         `json:"mesh_mode"`
}

// Summarize returns the list view.
func (s Scenario) Summarize() Summary {
	seen := map[string]bool{}
	var sources []string
	for _, c := range s.Changes {
		if !seen[string(c.Source)] {
			seen[string(c.Source)] = true
			sources = append(sources, string(c.Source))
		}
	}
	return Summary{ID: s.ID, Title: s.Title, Start: s.Start, End: s.End(), Points: s.Points, MeshMode: s.MeshMode, Sources: sources,
		Counts: map[string]int{"series": len(s.Series), "spans": len(s.Spans), "logs": len(s.Logs), "change_events": len(s.Changes)}}
}
