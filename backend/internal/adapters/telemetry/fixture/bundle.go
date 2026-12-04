package fixture

// Anti-corruption layer: the organiser's fixture records (mixed attribute names, string
// status codes, offset timestamps) become domain types here, and nowhere else. The core
// only ever sees evidence.Bundle.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/evidence"
)

type rawSpan struct {
	ID           string         `json:"id"`
	TraceID      string         `json:"trace_id"`
	SpanID       string         `json:"span_id"`
	ParentSpanID *string        `json:"parent_span_id"`
	Service      string         `json:"service"`
	Kind         string         `json:"span_kind"`
	Status       string         `json:"status_code"`
	Attributes   map[string]any `json:"attributes"`
}

type rawRevision struct {
	ID           string  `json:"id"`
	Repository   string  `json:"repository"`
	Path         string  `json:"path"`
	ObjectKind   string  `json:"object_kind"`
	ObjectName   string  `json:"object_name"`
	Field        string  `json:"field"`
	Previous     string  `json:"previous_value"`
	Current      string  `json:"current_value"`
	Commit       string  `json:"commit_sha"`
	Author       string  `json:"author"`
	MergedBy     string  `json:"merged_by"`
	Message      string  `json:"message"`
	Emergency    bool    `json:"is_emergency"`
	ChangeRecord string  `json:"change_record"`
	Source       string  `json:"source"`
	CommittedAt  *string `json:"committed_at"`
	MergedAt     *string `json:"merged_at"`
	SyncedAt     *string `json:"synced_at"`
}

type rawMetric struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Labels map[string]any `json:"labels"`
	Value  float64        `json:"value"`
}

func parseTime(s *string) *time.Time {
	if s == nil || *s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, *s)
	if err != nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func stringify(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d", int64(x))
		}
		return fmt.Sprintf("%g", x)
	case bool:
		return fmt.Sprintf("%t", x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// semconv normalises old and new OpenTelemetry attribute names to one key.
var semconv = map[string]string{"http.status_code": "http.response.status_code", "net.peer.name": "server.address"}

func toBundle(id string, f compactFile) evidence.Bundle {
	b := evidence.Bundle{Scenario: id, Services: f.Context.Services, Logs: f.Logs, Pods: f.Context.Pods,
		EmergencyPattern: f.Context.EmergencyPattern, CanaryRoutes: f.Context.CanaryRoutes}
	if t, err := time.Parse(time.RFC3339, f.Window.Start); err == nil {
		b.WindowStart = t.UTC()
	}
	if t, err := time.Parse(time.RFC3339, f.Window.End); err == nil {
		b.WindowEnd = t.UTC()
	}
	b.DecisionTime = b.WindowEnd
	if t := parseTime(&f.Context.DecisionTime); t != nil {
		b.DecisionTime = *t
	}
	var metrics []rawMetric
	_ = json.Unmarshal(f.Metrics, &metrics)
	for _, m := range metrics {
		labels := map[string]string{}
		for k, v := range m.Labels {
			labels[k] = stringify(v)
		}
		b.Metrics = append(b.Metrics, domain.MetricPoint{ID: m.ID, Name: m.Name, Labels: labels, Value: m.Value})
	}
	var spans []rawSpan
	_ = json.Unmarshal(f.Spans, &spans)
	for _, s := range spans {
		attrs := map[string]string{}
		for k, v := range s.Attributes {
			if n, ok := semconv[k]; ok {
				k = n
			}
			attrs[k] = stringify(v)
		}
		code := 0
		_, _ = fmt.Sscanf(attrs["http.response.status_code"], "%d", &code)
		parent := ""
		if s.ParentSpanID != nil {
			parent = *s.ParentSpanID
		}
		b.Spans = append(b.Spans, domain.Span{ID: s.ID, TraceID: s.TraceID, SpanID: s.SpanID, ParentSpanID: parent, Service: s.Service,
			Kind: strings.ToUpper(s.Kind), StatusCode: code, Attributes: attrs})
	}
	var revs []rawRevision
	_ = json.Unmarshal(f.Revisions, &revs)
	for _, r := range revs {
		src := domain.ChangeSource(r.Source)
		if src == "" {
			src = domain.ChangeSourceGit
		}
		b.Changes = append(b.Changes, domain.ChangeEvent{ID: r.ID, Source: src, Repository: r.Repository, Path: r.Path,
			ObjectKind: r.ObjectKind, ObjectName: r.ObjectName, Field: r.Field, PreviousValue: r.Previous, CurrentValue: r.Current,
			CommitSHA: r.Commit, Author: r.Author, MergedBy: r.MergedBy, IsEmergency: r.Emergency, ChangeRecord: r.ChangeRecord,
			Message: r.Message, CommittedAt: parseTime(r.CommittedAt), MergedAt: parseTime(r.MergedAt), SyncedAt: parseTime(r.SyncedAt)})
	}
	for _, c := range f.Context.Controllers {
		b.Controllers = append(b.Controllers, domain.Controller{Name: c.Name, Path: c.Path, AutoSync: c.AutoSync, SelfHeal: c.SelfHeal,
			RevertWithinSeconds: c.RevertWithinSeconds, SyncWindowDeny: c.SyncWindowDeny})
	}
	if a := f.Context.RemediationAttempt; a != nil {
		b.RemediationAttempt = &domain.RemediationAttempt{At: a.At, Action: a.Action, Target: a.Target, AppliedValue: a.AppliedValue, Note: a.Note}
	}
	return b
}

// Bundle returns the domain evidence for a scenario (evidence.Source).
func (s *Set) Bundle(_ context.Context, scenario string) (evidence.Bundle, bool) {
	b, ok := s.bundles[scenario]
	return b, ok
}

// AllChanges lists every configuration revision across the loaded scenarios.
func (s *Set) AllChanges(_ context.Context) []domain.ChangeEvent {
	var out []domain.ChangeEvent
	for _, sc := range s.Scenarios {
		out = append(out, s.bundles[sc.ID].Changes...)
	}
	return out
}
