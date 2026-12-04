// Package otlpfixture is the anti-corruption layer for the Part II fixtures
// (fixtures/advanced and fixtures/advanced/variants): 72 hours of one-minute Prometheus
// counters, OTLP/JSON traces and logs, and change events from four sources. Vendor
// naming is translated here and only here (statement §19 ACL):
//
//   - http.status_code (Envoy) and http.response.status_code (stable semconv) -> StatusCode
//   - service.name resource attribute and the Service_Name log attribute -> Service
//   - OTLP span kind 2/3 -> SERVER/CLIENT
//   - git / gitops / k8s_audit / feature_flag records -> domain.ChangeEvent, with author,
//     merger, bot and service account kept apart
//
// Nothing is matched by record ID: a regenerated seed loads the same way.
package otlpfixture

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"chabagan/internal/core/advanced"
	"chabagan/internal/core/domain"
)

type rawFile struct {
	Scenario string `json:"scenario"`
	Title    string `json:"title"`
	Window   struct {
		Start       string `json:"start"`
		StepSeconds int    `json:"step_seconds"`
		Points      int    `json:"points"`
	} `json:"window"`
	Context struct {
		MeshMode     string                `json:"mesh_mode"`
		Protocol     string                `json:"protocol"`
		Controllers  []advanced.Controller `json:"controllers"`
		StatsMatcher struct {
			Inclusion []string `json:"inclusionRegexps"`
		} `json:"proxy_stats_matcher"`
	} `json:"context"`
	Notes    []string `json:"notes"`
	Counters []struct {
		Name   string            `json:"name"`
		Labels map[string]string `json:"labels"`
		Type   string            `json:"type"`
		Values []*float64        `json:"values"`
	} `json:"counters"`
	OTLP struct {
		Traces struct {
			ResourceSpans []struct {
				Resource   resource `json:"resource"`
				ScopeSpans []struct {
					Spans []struct {
						TraceID      string `json:"traceId"`
						SpanID       string `json:"spanId"`
						ParentSpanID string `json:"parentSpanId"`
						Name         string `json:"name"`
						Kind         int    `json:"kind"`
						Start        string `json:"startTimeUnixNano"`
						End          string `json:"endTimeUnixNano"`
						Status       struct {
							Code int `json:"code"`
						} `json:"status"`
						Attributes []attr `json:"attributes"`
					} `json:"spans"`
				} `json:"scopeSpans"`
			} `json:"resourceSpans"`
		} `json:"traces"`
		Logs struct {
			ResourceLogs []struct {
				Resource  resource `json:"resource"`
				ScopeLogs []struct {
					LogRecords []struct {
						Time       string `json:"timeUnixNano"`
						Severity   string `json:"severityText"`
						Body       value  `json:"body"`
						Attributes []attr `json:"attributes"`
						TraceID    string `json:"traceId"`
					} `json:"logRecords"`
				} `json:"scopeLogs"`
			} `json:"resourceLogs"`
		} `json:"logs"`
	} `json:"otlp"`
	Changes []map[string]any `json:"change_events"`
}

type resource struct {
	Attributes []attr `json:"attributes"`
}

type attr struct {
	Key   string `json:"key"`
	Value value  `json:"value"`
}

type value struct {
	String *string  `json:"stringValue"`
	Int    *string  `json:"intValue"`
	Double *float64 `json:"doubleValue"`
	Bool   *bool    `json:"boolValue"`
}

func (v value) text() string {
	switch {
	case v.String != nil:
		return *v.String
	case v.Int != nil:
		return *v.Int
	case v.Double != nil:
		return strconv.FormatFloat(*v.Double, 'f', -1, 64)
	case v.Bool != nil:
		return strconv.FormatBool(*v.Bool)
	}
	return ""
}

func attrs(as []attr) map[string]string {
	out := make(map[string]string, len(as))
	for _, a := range as {
		out[a.Key] = a.Value.text()
	}
	return out
}

// Set is every advanced scenario and variant in a folder.
type Set struct {
	Dir       string
	order     []string
	scenarios map[string]*advanced.Scenario
}

// IDs lists the loaded scenarios in index order, then the variants.
func (s *Set) IDs() []string { return append([]string(nil), s.order...) }

// Get returns one scenario.
func (s *Set) Get(id string) (*advanced.Scenario, bool) {
	sc, ok := s.scenarios[id]
	return sc, ok
}

// All returns every scenario in order.
func (s *Set) All() []*advanced.Scenario {
	out := make([]*advanced.Scenario, 0, len(s.order))
	for _, id := range s.order {
		out = append(out, s.scenarios[id])
	}
	return out
}

// Load reads dir/index.json and every file it lists, then dir/variants/*.json.
func Load(dir string) (*Set, error) {
	set := &Set{Dir: dir, scenarios: map[string]*advanced.Scenario{}}
	raw, err := os.ReadFile(filepath.Join(dir, "index.json")) //nolint:gosec // operator config (FIXTURES_DIR)
	if err != nil {
		return nil, fmt.Errorf("advanced fixtures: %w", err)
	}
	var idx struct {
		Scenarios []struct{ ID, File string } `json:"scenarios"`
	}
	if err := json.Unmarshal(raw, &idx); err != nil {
		return nil, fmt.Errorf("advanced fixtures: index.json: %w", err)
	}
	for _, e := range idx.Scenarios {
		sc, err := LoadFile(filepath.Join(dir, filepath.Base(e.File)), e.ID)
		if err != nil {
			return nil, err
		}
		set.add(sc)
	}
	variants, _ := filepath.Glob(filepath.Join(dir, "variants", "*.json"))
	sort.Strings(variants)
	for _, v := range variants {
		id := "variant:" + strings.TrimSuffix(filepath.Base(v), ".json")
		sc, err := LoadFile(v, id)
		if err != nil {
			return nil, err
		}
		sc.ID = id
		set.add(sc)
	}
	return set, nil
}

func (s *Set) add(sc *advanced.Scenario) {
	if _, dup := s.scenarios[sc.ID]; !dup {
		s.order = append(s.order, sc.ID)
	}
	s.scenarios[sc.ID] = sc
}

// LoadFile translates one fixture file.
func LoadFile(path, id string) (*advanced.Scenario, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // a file named by the operator's index.json
	if err != nil {
		return nil, fmt.Errorf("advanced fixtures: %w", err)
	}
	var f rawFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("advanced fixtures: %s: %w", filepath.Base(path), err)
	}
	if f.Scenario != "" && !strings.HasPrefix(id, "variant:") {
		id = f.Scenario
	}
	sc, err := translate(f, id)
	if err != nil {
		return nil, fmt.Errorf("advanced fixtures: %s: %w", filepath.Base(path), err)
	}
	return sc, nil
}

// Parse translates a document in the advanced-fixture format that did not come from a
// file: the live ingest path assembles one from pushed batches (adapters/telemetry/ingest).
// The id is kept as given.
func Parse(raw []byte, id string) (*advanced.Scenario, error) {
	var f rawFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, err
	}
	return translate(f, id)
}

// evidenceTag turns a scenario id into the prefix of its evidence IDs (MET-I-01,
// MET-http2-01, MET-LIVE-checkout-01).
func evidenceTag(id string) string {
	if t, ok := strings.CutPrefix(id, "live:"); ok {
		return "LIVE-" + t
	}
	return strings.TrimPrefix(id, "variant:")
}

func translate(f rawFile, id string) (*advanced.Scenario, error) {
	start, err := time.Parse(time.RFC3339, f.Window.Start)
	if err != nil {
		return nil, fmt.Errorf("window.start: %w", err)
	}
	step := time.Duration(f.Window.StepSeconds) * time.Second
	if step <= 0 {
		step = time.Minute
	}
	tag := evidenceTag(id)
	sc := &advanced.Scenario{ID: id, Title: f.Title, Start: start.UTC(), Step: step, Points: f.Window.Points, MeshMode: f.Context.MeshMode,
		Protocol: f.Context.Protocol, Controllers: f.Context.Controllers, StatsMatcher: f.Context.StatsMatcher.Inclusion, Notes: f.Notes}

	for i, c := range f.Counters {
		labels := domain.Labels{advanced.SeriesIDLabel: fmt.Sprintf("MET-%s-%02d", tag, i+1)}
		for k, v := range c.Labels {
			labels[k] = v
		}
		if c.Type == "gauge" {
			labels["metric_type"] = "gauge"
		}
		ser := domain.Series{Name: c.Name, Labels: labels, Samples: make([]domain.Sample, len(c.Values))}
		for j, v := range c.Values {
			ser.Samples[j] = domain.Sample{At: sc.Start.Add(time.Duration(j) * step), Value: v}
		}
		if sc.Points == 0 || len(c.Values) < sc.Points {
			sc.Points = len(c.Values)
		}
		sc.Series = append(sc.Series, ser)
	}

	n := 0
	for _, rs := range f.OTLP.Traces.ResourceSpans {
		svc := attrs(rs.Resource.Attributes)["service.name"]
		for _, ss := range rs.ScopeSpans {
			for _, sp := range ss.Spans {
				n++
				a := attrs(sp.Attributes)
				code := a["http.response.status_code"]
				if code == "" {
					code = a["http.status_code"] // Envoy's legacy name
				}
				status, _ := strconv.Atoi(code)
				kind := map[int]string{1: "INTERNAL", 2: "SERVER", 3: "CLIENT", 4: "PRODUCER", 5: "CONSUMER"}[sp.Kind]
				st, en := nanos(sp.Start), nanos(sp.End)
				sc.Spans = append(sc.Spans, domain.Span{ID: fmt.Sprintf("SPN-%s-%02d", tag, n), TraceID: sp.TraceID, SpanID: sp.SpanID,
					ParentSpanID: sp.ParentSpanID, Service: svc, Kind: kind, StatusCode: status, Start: st, Duration: en.Sub(st), Attributes: a})
			}
		}
	}

	n = 0
	for _, rl := range f.OTLP.Logs.ResourceLogs {
		svc := attrs(rl.Resource.Attributes)["service.name"]
		for _, sl := range rl.ScopeLogs {
			for _, r := range sl.LogRecords {
				n++
				a := attrs(r.Attributes)
				s := svc
				if s == "" {
					s = a["Service_Name"]
				}
				delete(a, "Service_Name")
				sc.Logs = append(sc.Logs, domain.LogLine{ID: fmt.Sprintf("LOG-%s-%02d", tag, n), At: nanos(r.Time), Service: s,
					Level: r.Severity, Message: r.Body.text(), TraceID: r.TraceID, Attributes: a})
			}
		}
	}

	for i, c := range f.Changes {
		sc.Changes = append(sc.Changes, change(fmt.Sprintf("CHG-%s-%02d", tag, i+1), c))
	}
	return sc, nil
}

func nanos(s string) time.Time {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(0, v).UTC()
}

func str(m map[string]any, k string) string {
	switch v := m[k].(type) {
	case string:
		return v
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}

// ActorKind separates humans, bots and service accounts (R10).
func ActorKind(who string) string {
	w := strings.ToLower(who)
	switch {
	case w == "" || w == "unknown":
		return "unknown"
	case strings.HasPrefix(w, "system:serviceaccount:"):
		return "service_account"
	case strings.Contains(w, "bot") || w == "auto-sync" || strings.Contains(w, "ci-"):
		return "bot"
	case strings.Contains(w, "@"):
		return "human"
	default:
		return "tool" // a console or team handle: a person acted, but not identifiably
	}
}

var kinds = map[string]string{"destinationrules": "DestinationRule", "virtualservices": "VirtualService", "deployments": "Deployment",
	"configmaps": "ConfigMap", "services": "Service", "peerauthentications": "PeerAuthentication"}

func change(id string, m map[string]any) domain.ChangeEvent {
	at, _ := time.Parse(time.RFC3339, str(m, "at"))
	at = at.UTC()
	src := domain.ChangeSource(str(m, "source"))
	c := domain.ChangeEvent{ID: id, Source: src, Message: str(m, "message"), Field: str(m, "field"),
		PreviousValue: str(m, "previous"), CurrentValue: str(m, "current"), ChangeRecord: str(m, "change_record")}
	switch src {
	case domain.ChangeSourceGit:
		c.Repository, c.Path, c.CommitSHA = str(m, "repo"), str(m, "path"), str(m, "sha")
		c.Author, c.MergedBy = str(m, "author"), str(m, "merged_by")
		c.Signed, _ = m["signed"].(bool)
		dir, file := filepath.Split(filepath.ToSlash(c.Path))
		c.ObjectKind = kinds[strings.Trim(dir, "/")]
		if c.ObjectKind == "" {
			c.ObjectKind = "File"
		}
		c.ObjectName = strings.TrimSuffix(file, filepath.Ext(file))
		c.CommittedAt, c.MergedAt = &at, &at
	case domain.ChangeSourceGitOps:
		c.ObjectKind, c.ObjectName = "Application", str(m, "app")
		c.CommitSHA, c.Author = str(m, "revision"), str(m, "initiated_by")
		c.Message = strings.TrimSpace(str(m, "controller") + " " + str(m, "event") + " " + str(m, "result"))
		c.SyncedAt = &at
	case domain.ChangeSourceK8sAudit:
		res := str(m, "resource")
		kind, name, _ := strings.Cut(res, "/")
		if k, ok := kinds[kind+"s"]; ok {
			kind = k
		}
		c.ObjectKind, c.ObjectName, c.Verb, c.Author = kind, name, str(m, "verb"), str(m, "user")
		c.Message = strings.TrimSpace(str(m, "verb") + " " + res + " " + str(m, "note"))
		c.CommittedAt = &at
	case domain.ChangeSourceFeatureFlag:
		c.ObjectKind, c.ObjectName, c.Field, c.Author = "FeatureFlag", str(m, "flag"), "state", str(m, "actor")
		c.Message = "flag " + str(m, "flag") + " via " + str(m, "provider")
		c.CommittedAt = &at
	default:
		c.CommittedAt = &at
	}
	c.ActorKind = ActorKind(c.Author)
	c.IsBot = c.ActorKind == "bot"
	c.IsEmergency = strings.HasPrefix(c.Message, "EMERGENCY-") || c.ChangeRecord != ""
	return c
}
