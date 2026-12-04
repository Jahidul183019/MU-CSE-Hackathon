// Package ingest is the live telemetry adapter: real clients push metrics, OTLP traces,
// OTLP logs and change events per named dataset (POST /api/ingest/...). Batches are
// validated here, stored verbatim (ports.TelemetryIngest), and on read assembled into
// the advanced-fixture document shape, which the otlpfixture anti-corruption layer
// translates. Seed data and real data therefore share one translation path, which is
// what lets the seed verdicts serve as the oracle for real input.
//
// Handling rules (each one tested in backend/test/ingest):
//   - Samples are placed on the dataset's step grid; a missing step is nil (no data, never 0).
//   - Out-of-order samples are sorted; a repeated (series, step) keeps the last write.
//   - The same series sent in several batches is merged by time, not duplicated.
//   - A replayed batch (same Idempotency-Key) is stored once.
//   - Changes, spans and logs are ordered by time, so arrival order does not matter.
//   - Text (log bodies, commit messages) is carried as data and never interpreted.
package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"chabagan/internal/adapters/telemetry/otlpfixture"
	"chabagan/internal/core/advanced"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// Prefix marks a live dataset among the scenario IDs.
const Prefix = "live:"

// ---- payload shapes ----

// Series is one metric series. Either Values (on a grid from Start every StepSeconds,
// null = no data) or Samples (timestamped points) is set.
type Series struct {
	Name        string            `json:"name"`
	Labels      map[string]string `json:"labels"`
	Type        string            `json:"type,omitempty"` // counter (default) or gauge
	Start       string            `json:"start,omitempty"`
	StepSeconds int               `json:"step_seconds,omitempty"`
	Values      []*float64        `json:"values,omitempty"`
	Samples     []Sample          `json:"samples,omitempty"`
}

// Sample is one point. T is RFC 3339 or unix time (seconds, or milliseconds above 1e12).
type Sample struct {
	T json.RawMessage `json:"t"`
	V *float64        `json:"v"`
}

type metricsBody struct {
	Series []Series `json:"series"`
}

type tracesBody struct {
	ResourceSpans []json.RawMessage `json:"resourceSpans"`
}

type logsBody struct {
	ResourceLogs []json.RawMessage `json:"resourceLogs"`
}

type changesBody struct {
	Changes []map[string]any `json:"changes"`
}

// bundle is the advanced-fixture document (also what Assemble produces).
type bundle struct {
	Scenario string `json:"scenario,omitempty"`
	Title    string `json:"title"`
	Window   struct {
		Start       string `json:"start"`
		StepSeconds int    `json:"step_seconds"`
		Points      int    `json:"points"`
	} `json:"window"`
	Context  json.RawMessage `json:"context,omitempty"`
	Notes    []string        `json:"notes,omitempty"`
	Counters []counter       `json:"counters"`
	OTLP     struct {
		Traces tracesBody `json:"traces"`
		Logs   logsBody   `json:"logs"`
	} `json:"otlp"`
	Changes []map[string]any `json:"change_events"`
}

type counter struct {
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels"`
	Type   string            `json:"type,omitempty"`
	Values []*float64        `json:"values"`
}

// ---- validation ----

// Bounds that keep one dataset evaluable in bounded memory: timestamps outside
// [MinTime, MaxTime) are refused, and a dataset keeps at most MaxWindow of the most
// recent data (the longest burn window is 3 days).
var (
	MinTime = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	MaxTime = time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
)

// MaxWindow is the longest span of metric data one dataset assembles.
const MaxWindow = 7 * 24 * time.Hour

func invalid(field, problem string) error { return domain.ErrValidation(field, problem) }

func inRange(t time.Time) error {
	if t.Before(MinTime) || !t.Before(MaxTime) {
		return fmt.Errorf("must be between %s and %s", MinTime.Format("2006-01-02"), MaxTime.Format("2006-01-02"))
	}
	return nil
}

// checkValue refuses a negative counter value: counters only grow (a reset is a drop
// to a smaller non-negative value). Gauges may be negative.
func checkValue(field, typ string, v *float64) error {
	if v == nil {
		return nil
	}
	if math.IsNaN(*v) || math.IsInf(*v, 0) {
		return invalid(field, "must be a finite number or null")
	}
	if typ != "gauge" && *v < 0 {
		return invalid(field, "a counter cannot be negative (send type \"gauge\" for a value that can go down)")
	}
	return nil
}

// Validate checks one batch before it is stored and returns what it carries. A batch
// that fails is rejected whole: nothing partial is stored. Beyond the shape checks, the
// batch is translated on its own through the same anti-corruption layer the dataset
// will use, so a batch the platform cannot read is refused now instead of being
// stored and making the whole (append-only) dataset unreadable later.
func Validate(kind string, body []byte) (map[string]int, error) {
	counts, err := validateShape(kind, body)
	if err != nil {
		return nil, err
	}
	trial := domain.IngestDataset{ID: "validate", StepSeconds: 60}
	if _, _, err := Assemble(trial, []domain.IngestBatch{{Kind: kind, Body: body}}); err != nil {
		return nil, translationError(err)
	}
	return counts, nil
}

var structField = regexp.MustCompile(`Go struct field [^ ]*?\.?((?:otlp|counters|window|change_events|context)[^ ]*) of type (\w+)`)

// translationError names the offending field of a batch the parser could not read.
func translationError(err error) error {
	msg := err.Error()
	if m := structField.FindStringSubmatch(msg); m != nil {
		field := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(m[1], "otlp.traces."), "otlp.logs."), "counters.")
		return invalid(field, "must be "+m[2]+" (OTLP/JSON: enums as integers, times as decimal strings of unix nanoseconds)")
	}
	return invalid("body", "cannot be translated: "+msg)
}

func validateShape(kind string, body []byte) (map[string]int, error) {
	switch kind {
	case domain.IngestMetrics:
		var b metricsBody
		if err := strictDecode(body, &b); err != nil {
			return nil, err
		}
		if len(b.Series) == 0 {
			return nil, invalid("series", "must hold at least one series")
		}
		points := 0
		for i, s := range b.Series {
			f := fmt.Sprintf("series[%d]", i)
			if strings.TrimSpace(s.Name) == "" {
				return nil, invalid(f+".name", "is required")
			}
			if s.Type != "" && s.Type != "counter" && s.Type != "gauge" {
				return nil, invalid(f+".type", "must be counter or gauge")
			}
			switch {
			case len(s.Values) > 0 && len(s.Samples) > 0:
				return nil, invalid(f, "send values (on a grid) or samples (timestamped), not both")
			case len(s.Values) > 0:
				t0, err := time.Parse(time.RFC3339, s.Start)
				if err != nil {
					return nil, invalid(f+".start", "must be an RFC 3339 time when values are sent")
				}
				if err := inRange(t0); err != nil {
					return nil, invalid(f+".start", err.Error())
				}
				if s.StepSeconds != 0 && (s.StepSeconds < 10 || s.StepSeconds > 3600) {
					return nil, invalid(f+".step_seconds", "between 10 and 3600")
				}
				for j, v := range s.Values {
					if err := checkValue(fmt.Sprintf("%s.values[%d]", f, j), s.Type, v); err != nil {
						return nil, err
					}
				}
				points += len(s.Values)
			case len(s.Samples) > 0:
				for j, p := range s.Samples {
					t, err := sampleTime(p.T)
					if err == nil {
						err = inRange(t)
					}
					if err != nil {
						return nil, invalid(fmt.Sprintf("%s.samples[%d].t", f, j), err.Error())
					}
					if err := checkValue(fmt.Sprintf("%s.samples[%d].v", f, j), s.Type, p.V); err != nil {
						return nil, err
					}
				}
				points += len(s.Samples)
			default:
				return nil, invalid(f, "needs values or samples")
			}
		}
		return map[string]int{"series": len(b.Series), "points": points}, nil
	case domain.IngestTraces:
		var b tracesBody
		if err := strictDecode(body, &b); err != nil {
			return nil, err
		}
		if len(b.ResourceSpans) == 0 {
			return nil, invalid("resourceSpans", "must hold at least one resource (OTLP/JSON traces)")
		}
		n, err := countOTLP(b.ResourceSpans, "scopeSpans", "spans")
		return map[string]int{"resources": len(b.ResourceSpans), "spans": n}, err
	case domain.IngestLogs:
		var b logsBody
		if err := strictDecode(body, &b); err != nil {
			return nil, err
		}
		if len(b.ResourceLogs) == 0 {
			return nil, invalid("resourceLogs", "must hold at least one resource (OTLP/JSON logs)")
		}
		n, err := countOTLP(b.ResourceLogs, "scopeLogs", "logRecords")
		return map[string]int{"resources": len(b.ResourceLogs), "logs": n}, err
	case domain.IngestChanges:
		var b changesBody
		if err := strictDecode(body, &b); err != nil {
			return nil, err
		}
		if len(b.Changes) == 0 {
			return nil, invalid("changes", "must hold at least one change event")
		}
		for i, c := range b.Changes {
			src, _ := c["source"].(string)
			switch domain.ChangeSource(src) {
			case domain.ChangeSourceGit, domain.ChangeSourceGitOps, domain.ChangeSourceK8sAudit, domain.ChangeSourceFeatureFlag:
			default:
				return nil, invalid(fmt.Sprintf("changes[%d].source", i), "must be git, gitops, k8s_audit or feature_flag")
			}
			at, _ := c["at"].(string)
			if _, err := time.Parse(time.RFC3339, at); err != nil {
				return nil, invalid(fmt.Sprintf("changes[%d].at", i), "must be an RFC 3339 time")
			}
		}
		return map[string]int{"changes": len(b.Changes)}, nil
	case domain.IngestBundle:
		var b bundle
		if err := json.Unmarshal(body, &b); err != nil {
			return nil, invalid("body", "must be an advanced-fixture document: "+err.Error())
		}
		t0, err := time.Parse(time.RFC3339, b.Window.Start)
		if err != nil {
			return nil, invalid("window.start", "must be an RFC 3339 time")
		}
		if err := inRange(t0); err != nil {
			return nil, invalid("window.start", err.Error())
		}
		if b.Window.StepSeconds != 0 && (b.Window.StepSeconds < 10 || b.Window.StepSeconds > 3600) {
			return nil, invalid("window.step_seconds", "between 10 and 3600")
		}
		for i, c := range b.Counters {
			for j, v := range c.Values {
				if err := checkValue(fmt.Sprintf("counters[%d].values[%d]", i, j), c.Type, v); err != nil {
					return nil, err
				}
			}
		}
		spans, _ := countOTLP(b.OTLP.Traces.ResourceSpans, "scopeSpans", "spans")
		logs, _ := countOTLP(b.OTLP.Logs.ResourceLogs, "scopeLogs", "logRecords")
		return map[string]int{"series": len(b.Counters), "spans": spans, "logs": logs, "changes": len(b.Changes)}, nil
	}
	return nil, invalid("kind", "must be metrics, traces, logs, changes or bundle")
}

func strictDecode(body []byte, dst any) error {
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var te *json.UnmarshalTypeError
		if ok := asTypeErr(err, &te); ok {
			if te.Field == "" {
				return invalid("body", "must be a JSON object")
			}
			return invalid(te.Field, "must be "+te.Type.String())
		}
		if f, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
			return invalid(strings.Trim(f, `"`), "is not a field of this payload")
		}
		return invalid("body", "malformed JSON: "+err.Error())
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return invalid("body", "must be a single JSON object (found data after it)")
	}
	return nil
}

func asTypeErr(err error, te **json.UnmarshalTypeError) bool {
	t, ok := err.(*json.UnmarshalTypeError)
	if ok {
		*te = t
	}
	return ok
}

func countOTLP(resources []json.RawMessage, scopeKey, itemKey string) (int, error) {
	n := 0
	for i, r := range resources {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(r, &m); err != nil {
			return 0, invalid(fmt.Sprintf("resource[%d]", i), "must be an object")
		}
		var scopes []map[string]json.RawMessage
		if raw, ok := m[scopeKey]; ok {
			if err := json.Unmarshal(raw, &scopes); err != nil {
				return 0, invalid(fmt.Sprintf("resource[%d].%s", i, scopeKey), "must be an array")
			}
		}
		for _, sc := range scopes {
			var items []json.RawMessage
			_ = json.Unmarshal(sc[itemKey], &items)
			n += len(items)
		}
	}
	return n, nil
}

func sampleTime(raw json.RawMessage) (time.Time, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t.UTC(), nil
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return unix(f), nil
		}
		return time.Time{}, fmt.Errorf("must be RFC 3339 or unix time")
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil || f <= 0 {
		return time.Time{}, fmt.Errorf("must be RFC 3339 or unix time")
	}
	return unix(f), nil
}

func unix(f float64) time.Time {
	if f > 1e12 { // milliseconds
		return time.UnixMilli(int64(f)).UTC()
	}
	sec, frac := math.Modf(f)
	return time.Unix(int64(sec), int64(frac*1e9)).UTC()
}

// ---- assembly ----

// Assemble turns a dataset's batches into the advanced-fixture document and translates
// it through the same anti-corruption layer as the seed fixtures.
func Assemble(d domain.IngestDataset, batches []domain.IngestBatch) (*advanced.Scenario, Report, error) {
	step := time.Duration(d.StepSeconds) * time.Second
	if step <= 0 {
		step = time.Minute
	}
	var doc bundle
	doc.Title = nonEmpty(d.Title, "live dataset "+d.ID)
	type key struct{ name, labels string }
	type acc struct {
		s      counter
		points map[int64]*float64 // unix seconds -> value (last write wins)
	}
	series := map[key]*acc{}
	var order []key
	var rep Report
	put := func(name string, labels map[string]string, typ string, t time.Time, v *float64) {
		k := key{name, canonical(labels)}
		a, ok := series[k]
		if !ok {
			a = &acc{s: counter{Name: name, Labels: labels, Type: typ}, points: map[int64]*float64{}}
			series[k] = a
			order = append(order, k)
		}
		if _, dup := a.points[t.Unix()]; dup {
			rep.Overwritten++
		}
		a.points[t.Unix()] = v
	}
	var start time.Time
	if d.Start != nil {
		start = d.Start.UTC()
	}
	consider := func(t time.Time) {
		if d.Start == nil && (start.IsZero() || t.Before(start)) {
			start = t
		}
	}
	var changes []map[string]any
	for _, b := range batches {
		switch b.Kind {
		case domain.IngestMetrics:
			var m metricsBody
			if err := json.Unmarshal(b.Body, &m); err != nil {
				return nil, rep, fmt.Errorf("batch %d: %w", b.Seq, err)
			}
			for _, s := range m.Series {
				if len(s.Values) > 0 {
					t0, _ := time.Parse(time.RFC3339, s.Start)
					st := time.Duration(s.StepSeconds) * time.Second
					if st <= 0 {
						st = step
					}
					consider(t0.UTC())
					for j, v := range s.Values {
						put(s.Name, s.Labels, s.Type, t0.UTC().Add(time.Duration(j)*st), v)
					}
				} else {
					for _, p := range s.Samples {
						t, _ := sampleTime(p.T)
						consider(t)
						put(s.Name, s.Labels, s.Type, t, p.V)
					}
				}
			}
		case domain.IngestTraces:
			var t tracesBody
			_ = json.Unmarshal(b.Body, &t)
			doc.OTLP.Traces.ResourceSpans = append(doc.OTLP.Traces.ResourceSpans, t.ResourceSpans...)
		case domain.IngestLogs:
			var l logsBody
			_ = json.Unmarshal(b.Body, &l)
			doc.OTLP.Logs.ResourceLogs = append(doc.OTLP.Logs.ResourceLogs, l.ResourceLogs...)
		case domain.IngestChanges:
			var c changesBody
			_ = json.Unmarshal(b.Body, &c)
			changes = append(changes, c.Changes...)
		case domain.IngestBundle:
			var f bundle
			if err := json.Unmarshal(b.Body, &f); err != nil {
				return nil, rep, fmt.Errorf("batch %d: %w", b.Seq, err)
			}
			t0, _ := time.Parse(time.RFC3339, f.Window.Start)
			st := time.Duration(f.Window.StepSeconds) * time.Second
			if st <= 0 {
				st = step
			}
			consider(t0.UTC())
			for _, c := range f.Counters {
				for j, v := range c.Values {
					put(c.Name, c.Labels, c.Type, t0.UTC().Add(time.Duration(j)*st), v)
				}
			}
			doc.OTLP.Traces.ResourceSpans = append(doc.OTLP.Traces.ResourceSpans, f.OTLP.Traces.ResourceSpans...)
			doc.OTLP.Logs.ResourceLogs = append(doc.OTLP.Logs.ResourceLogs, f.OTLP.Logs.ResourceLogs...)
			changes = append(changes, f.Changes...)
			if len(f.Context) > 0 {
				doc.Context = f.Context
			}
			doc.Notes = append(doc.Notes, f.Notes...)
			if d.Title == "" && f.Title != "" {
				doc.Title = f.Title
			}
		}
	}
	if start.IsZero() {
		start = time.Now().UTC().Truncate(step)
		rep.Warnings = append(rep.Warnings, "no metric samples: the window cannot be evaluated (traces, logs and changes are still correlated)")
	}
	start = start.Truncate(step)

	// Bounded window: keep at most MaxWindow ending at the latest sample. Older samples
	// (and any before an explicit dataset start) are dropped and counted, never placed.
	var latest int64
	for _, k := range order {
		for ts := range series[k].points {
			if ts > latest {
				latest = ts
			}
		}
	}
	if len(order) > 0 {
		if earliest := time.Unix(latest, 0).UTC().Add(-MaxWindow + step).Truncate(step); earliest.After(start) {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("metric data spans more than %s: only the most recent %s (from %s) is evaluated",
				MaxWindow, MaxWindow, earliest.Format(time.RFC3339)))
			start = earliest
		}
	}

	// Grid: every series covers [start, last sample]; steps without a sample are nil.
	points := 0
	if len(order) > 0 && latest >= start.Unix() {
		points = int(time.Unix(latest, 0).Sub(start)/step) + 1
	}
	sort.SliceStable(order, func(i, j int) bool {
		if order[i].name != order[j].name {
			return order[i].name < order[j].name
		}
		return order[i].labels < order[j].labels
	})
	for _, k := range order {
		a := series[k]
		vals := make([]*float64, points)
		// In time order, so two samples snapped onto one step resolve the same way every time (the later wins).
		stamps := make([]int64, 0, len(a.points))
		for ts := range a.points {
			stamps = append(stamps, ts)
		}
		sort.Slice(stamps, func(i, j int) bool { return stamps[i] < stamps[j] })
		for _, ts := range stamps {
			v := a.points[ts]
			off := time.Unix(ts, 0).Sub(start)
			if off < -step/2 {
				rep.OutsideWindow++
				continue
			}
			if off%step != 0 {
				rep.OffGrid++
				off = off.Round(step)
			}
			i := int(off / step)
			if i < 0 {
				i = 0
			}
			if i >= points {
				i = points - 1
			}
			vals[i] = v
		}
		a.s.Values = vals
		doc.Counters = append(doc.Counters, a.s)
	}
	for _, c := range doc.Counters {
		for _, v := range c.Values {
			if v == nil {
				rep.NoDataSteps++
			}
		}
	}

	// A client retry without an Idempotency-Key resends identical OTLP resources: keep one.
	doc.OTLP.Traces.ResourceSpans = uniqueRaw(doc.OTLP.Traces.ResourceSpans, &rep.DuplicateResources)
	doc.OTLP.Logs.ResourceLogs = uniqueRaw(doc.OTLP.Logs.ResourceLogs, &rep.DuplicateResources)

	// Changes: ordered by time, duplicates (identical records) dropped.
	seen := map[string]bool{}
	var uniq []map[string]any
	for _, c := range changes {
		raw, _ := json.Marshal(c)
		if seen[string(raw)] {
			rep.DuplicateChanges++
			continue
		}
		seen[string(raw)] = true
		uniq = append(uniq, c)
	}
	// By instant, not as text: "2026-12-05T03:29:00+06:00" (21:29Z on the 4th) sorts after
	// "2026-12-04T22:00:00Z" as text. Equal instants take a content order, so the order the
	// records arrived in never decides anything.
	at := func(c map[string]any) time.Time {
		s, _ := c["at"].(string)
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return time.Time{}
		}
		return t
	}
	sort.SliceStable(uniq, func(i, j int) bool {
		ti, tj := at(uniq[i]), at(uniq[j])
		if !ti.Equal(tj) {
			return ti.Before(tj)
		}
		ri, _ := json.Marshal(uniq[i])
		rj, _ := json.Marshal(uniq[j])
		return string(ri) < string(rj)
	})
	doc.Changes = uniq

	doc.Window.Start = start.Format(time.RFC3339)
	doc.Window.StepSeconds = int(step / time.Second)
	doc.Window.Points = points
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, rep, err
	}
	sc, err := otlpfixture.Parse(raw, Prefix+d.ID)
	if err != nil {
		return nil, rep, err
	}
	rep.Series, rep.Points, rep.Spans, rep.Logs, rep.Changes = len(sc.Series), sc.Points, len(sc.Spans), len(sc.Logs), len(sc.Changes)
	rep.Start, rep.End = sc.Start, sc.End()
	rep.Hours = float64(sc.Points) * step.Hours()
	if rep.Hours < 72 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%.1f h of data: burn windows longer than that report insufficient_window instead of firing", rep.Hours))
	}
	return sc, rep, nil
}

// Report says what an assembled dataset holds and how it was handled.
type Report struct {
	Series      int       `json:"series"`
	Points      int       `json:"points_per_series"`
	Hours       float64   `json:"hours"`
	Spans       int       `json:"spans"`
	Logs        int       `json:"logs"`
	Changes     int       `json:"changes"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	NoDataSteps int       `json:"no_data_steps"`
	Overwritten int       `json:"overwritten_samples"`
	OffGrid     int       `json:"off_grid_samples_snapped"`
	// OutsideWindow counts samples before the dataset start or older than MaxWindow.
	OutsideWindow    int `json:"samples_outside_window_dropped"`
	DuplicateChanges int `json:"duplicate_changes_dropped"`
	// DuplicateResources counts identical OTLP resource blocks (spans or logs) sent twice.
	DuplicateResources int      `json:"duplicate_otlp_resources_dropped"`
	Warnings           []string `json:"warnings"`
}

func uniqueRaw(in []json.RawMessage, dropped *int) []json.RawMessage {
	seen := map[string]bool{}
	out := in[:0:0]
	for _, r := range in {
		k := string(r)
		if seen[k] {
			*dropped++
			continue
		}
		seen[k] = true
		out = append(out, r)
	}
	return out
}

func canonical(l map[string]string) string {
	keys := make([]string, 0, len(l))
	for k := range l {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k + "=" + l[k] + ",")
	}
	return b.String()
}

func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// ---- source ----

// Source exposes every ingested dataset as scenario "live:<id>", assembled on read and
// cached per dataset version.
type Source struct {
	Store ports.TelemetryIngest
	mu    sync.Mutex
	cache map[string]cached
	order []string // insertion order, to bound the cache
}

// maxAssembled bounds the assembled datasets kept in memory per API instance (each holds
// its series, spans, logs and changes); the oldest is dropped first.
const maxAssembled = 32

type cached struct {
	version int
	sc      *advanced.Scenario
	rep     Report
	err     error
}

// IDs lists the live datasets.
func (s *Source) IDs() []string {
	ds, err := s.Store.Datasets(context.Background())
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(ds))
	for _, d := range ds {
		out = append(out, Prefix+d.ID)
	}
	return out
}

// Get assembles one dataset.
func (s *Source) Get(id string) (*advanced.Scenario, bool) {
	sc, _, err := s.Load(context.Background(), strings.TrimPrefix(id, Prefix))
	return sc, err == nil && sc != nil
}

// Version reports a dataset's version (for cache keys upstream).
func (s *Source) Version(id string) int {
	d, ok, err := s.Store.Dataset(context.Background(), strings.TrimPrefix(id, Prefix))
	if err != nil || !ok {
		return -1
	}
	return d.Version
}

// Load assembles a dataset and reports how it was handled.
func (s *Source) Load(ctx context.Context, id string) (*advanced.Scenario, Report, error) {
	d, ok, err := s.Store.Dataset(ctx, id)
	if err != nil {
		return nil, Report{}, err
	}
	if !ok {
		return nil, Report{}, domain.ErrNotFound("dataset", id)
	}
	s.mu.Lock()
	if c, ok := s.cache[id]; ok && c.version == d.Version {
		s.mu.Unlock()
		return c.sc, c.rep, c.err
	}
	s.mu.Unlock()
	batches, err := s.Store.Batches(ctx, id)
	if err != nil {
		return nil, Report{}, err
	}
	sc, rep, err := Assemble(d, batches)
	s.mu.Lock()
	if s.cache == nil {
		s.cache = map[string]cached{}
	}
	if _, ok := s.cache[id]; !ok {
		s.order = append(s.order, id)
		for len(s.order) > maxAssembled {
			delete(s.cache, s.order[0])
			s.order = s.order[1:]
		}
	}
	s.cache[id] = cached{version: d.Version, sc: sc, rep: rep, err: err}
	s.mu.Unlock()
	return sc, rep, err
}

// ---- in-memory store (tests, and runs without Postgres) ----

// MemoryStore implements ports.TelemetryIngest in process.
type MemoryStore struct {
	mu       sync.Mutex
	datasets map[string]*domain.IngestDataset
	order    []string
	batches  map[string][]domain.IngestBatch
	keys     map[string]bool
	seq      int64
}

// NewMemoryStore returns an empty store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{datasets: map[string]*domain.IngestDataset{}, batches: map[string][]domain.IngestBatch{}, keys: map[string]bool{}}
}

func (m *MemoryStore) CreateDataset(_ context.Context, d domain.IngestDataset) (domain.IngestDataset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur, ok := m.datasets[d.ID]; ok {
		return *cur, nil
	}
	d.CreatedAt = time.Now().UTC()
	m.datasets[d.ID] = &d
	m.order = append(m.order, d.ID)
	return d, nil
}

func (m *MemoryStore) Dataset(_ context.Context, id string) (domain.IngestDataset, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.datasets[id]
	if !ok {
		return domain.IngestDataset{}, false, nil
	}
	return *d, true, nil
}

func (m *MemoryStore) Datasets(_ context.Context) ([]domain.IngestDataset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.IngestDataset, 0, len(m.order))
	for _, id := range m.order {
		out = append(out, *m.datasets[id])
	}
	return out, nil
}

func (m *MemoryStore) AppendBatch(_ context.Context, b domain.IngestBatch) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.datasets[b.Dataset]
	if !ok {
		return false, domain.ErrNotFound("dataset", b.Dataset)
	}
	if b.IdempotencyKey != "" {
		k := b.Dataset + "|" + b.IdempotencyKey
		if m.keys[k] {
			return false, nil
		}
		m.keys[k] = true
	}
	m.seq++
	b.Seq, b.ReceivedAt = m.seq, time.Now().UTC()
	m.batches[b.Dataset] = append(m.batches[b.Dataset], b)
	d.Version++
	return true, nil
}

func (m *MemoryStore) Batches(_ context.Context, id string) ([]domain.IngestBatch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]domain.IngestBatch(nil), m.batches[id]...), nil
}
