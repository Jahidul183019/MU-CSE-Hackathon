package httpapi

// Live data input: real clients push telemetry and change events per named dataset;
// each dataset is analysed as scenario "live:<id>" by the same evaluator as the seed
// fixtures, and can be compared field by field with a seed scenario's prediction.

import (
	"errors"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"chabagan/internal/adapters/telemetry/ingest"
	"chabagan/internal/core/advanced"
	"chabagan/internal/core/agent"
	"chabagan/internal/core/domain"
)

// IngestMaxBodyBytes caps one pushed batch (the global API cap is smaller).
const IngestMaxBodyBytes = 16 << 20

var (
	datasetID   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)
	serviceName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,62}$`)
)

const maxTitle = 200

func (s *server) mountIngest(api chi.Router) {
	api.Get("/ingest/datasets", s.listDatasets)
	api.Get("/ingest/datasets/{id}", s.getDataset)
	api.Get("/ingest/datasets/{id}/compare", s.compareDataset)
	api.Get("/predictions", s.predictions)
	api.Group(func(m chi.Router) {
		m = s.mutating(m)
		m.Post("/ingest/datasets", s.createDataset)
		m.Post("/ingest/datasets/{id}/{kind}", s.pushBatch)
	})
}

func (s *server) ingestReady(w http.ResponseWriter, r *http.Request) bool {
	if s.Advanced == nil || s.Advanced.Live == nil || s.Advanced.Live.Store == nil {
		s.fail(w, r, &domain.Error{Code: domain.CodeStoreUnavailable, Message: "live ingest is not enabled",
			Detail: "INGEST_ENABLED is false or the ingest store is not wired"})
		return false
	}
	return true
}

type createDatasetRequest struct {
	ID          string     `json:"id"`
	Title       string     `json:"title"`
	Service     string     `json:"service"`
	StartText   *string    `json:"start,omitempty"`
	StepSeconds int        `json:"step_seconds,omitempty"`
	Start       *time.Time `json:"-"`
}

func (s *server) createDataset(w http.ResponseWriter, r *http.Request) {
	if !s.ingestReady(w, r) {
		return
	}
	actor := actorFrom(r.Context())
	if err := domain.Authorize(actor, domain.PermScenarioInject); err != nil {
		s.fail(w, r, err)
		return
	}
	var req createDatasetRequest
	if err := decode(r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if req.StartText != nil {
		t, err := time.Parse(time.RFC3339, *req.StartText)
		if err != nil {
			s.fail(w, r, domain.ErrValidation("start", "must be an RFC 3339 time such as 2026-12-05T00:00:00Z (or leave it out to infer it from the data)"))
			return
		}
		req.Start = &t
	}
	switch {
	case !datasetID.MatchString(req.ID):
		s.fail(w, r, domain.ErrValidation("id", "lowercase letters, digits and '-', 1-48 characters"))
		return
	case req.StepSeconds != 0 && (req.StepSeconds < 10 || req.StepSeconds > 3600):
		s.fail(w, r, domain.ErrValidation("step_seconds", "between 10 and 3600 (the SLO windows assume 60)"))
		return
	case len([]rune(req.Title)) > maxTitle:
		s.fail(w, r, domain.ErrValidation("title", "at most 200 characters"))
		return
	case req.Service != "" && !serviceName.MatchString(req.Service):
		s.fail(w, r, domain.ErrValidation("service", "a Kubernetes-style service name: lowercase letters, digits, '-' and '.', 1-63 characters"))
		return
	case req.Start != nil && (req.Start.Before(ingest.MinTime) || !req.Start.Before(ingest.MaxTime)):
		s.fail(w, r, domain.ErrValidation("start", "must be between 2000-01-01 and 2100-01-01"))
		return
	}
	if req.Service == "" {
		req.Service = DefaultService
	}
	if req.StepSeconds == 0 {
		req.StepSeconds = 60
	}
	if req.Start != nil {
		t := req.Start.UTC()
		req.Start = &t
	}
	// Creating an existing dataset again is safe: the same settings return it (200,
	// created=false); different settings are a conflict, never a silent change.
	if cur, ok, err := s.Advanced.Live.Store.Dataset(r.Context(), req.ID); err != nil {
		s.fail(w, r, err)
		return
	} else if ok {
		if field := datasetConflict(cur, req); field != "" {
			s.fail(w, r, &domain.Error{Code: domain.CodeConflict, Message: "dataset " + req.ID + " already exists with a different " + field,
				Detail: "datasets are append-only: use a new id for different settings", Context: map[string]any{"field": field, "dataset": cur}})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"dataset": cur, "created": false, "scenario_id": ingest.Prefix + cur.ID, "links": datasetLinks(cur.ID)})
		return
	}
	d, err := s.Advanced.Live.Store.CreateDataset(r.Context(), domain.IngestDataset{ID: req.ID, Title: req.Title, Service: req.Service,
		Start: req.Start, StepSeconds: req.StepSeconds, CreatedBy: actor.ID})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"dataset": d, "created": true, "scenario_id": ingest.Prefix + d.ID, "links": datasetLinks(d.ID)})
}

// datasetConflict names the first setting a repeated create asks to change.
func datasetConflict(cur domain.IngestDataset, req createDatasetRequest) string {
	switch {
	case req.Service != cur.Service:
		return "service"
	case req.StepSeconds != cur.StepSeconds:
		return "step_seconds"
	case req.Start != nil && (cur.Start == nil || !req.Start.Equal(*cur.Start)):
		return "start"
	case req.Title != "" && req.Title != cur.Title:
		return "title"
	}
	return ""
}

func datasetLinks(id string) map[string]string {
	base := "/api/ingest/datasets/" + id
	return map[string]string{
		"metrics": base + "/metrics", "traces": base + "/traces", "logs": base + "/logs", "changes": base + "/changes",
		"bundle": base + "/bundle", "status": base, "analysis": "/api/advanced/scenarios/" + ingest.Prefix + id,
		"compare": base + "/compare?expect=I",
	}
}

func (s *server) listDatasets(w http.ResponseWriter, r *http.Request) {
	if !s.ingestReady(w, r) {
		return
	}
	ds, err := s.Advanced.Live.Store.Datasets(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if ds == nil {
		ds = []domain.IngestDataset{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": ds})
}

func (s *server) getDataset(w http.ResponseWriter, r *http.Request) {
	if !s.ingestReady(w, r) {
		return
	}
	id := chi.URLParam(r, "id")
	d, ok, err := s.Advanced.Live.Store.Dataset(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !ok {
		s.fail(w, r, domain.ErrNotFound("dataset", id))
		return
	}
	batches, err := s.Advanced.Live.Store.Batches(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if batches == nil {
		batches = []domain.IngestBatch{}
	}
	out := map[string]any{"dataset": d, "batches": batches, "links": datasetLinks(id)}
	if len(batches) > 0 {
		_, rep, err := s.Advanced.Live.Load(r.Context(), id)
		if err != nil {
			out["assembly_error"] = err.Error()
		} else {
			out["handling"] = rep
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) pushBatch(w http.ResponseWriter, r *http.Request) {
	if !s.ingestReady(w, r) {
		return
	}
	actor := actorFrom(r.Context())
	if err := domain.Authorize(actor, domain.PermScenarioInject); err != nil {
		s.fail(w, r, err)
		return
	}
	id, kind := chi.URLParam(r, "id"), chi.URLParam(r, "kind")
	if _, ok, err := s.Advanced.Live.Store.Dataset(r.Context(), id); err != nil || !ok {
		if err == nil {
			err = domain.ErrNotFound("dataset", id)
		}
		s.fail(w, r, err)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			s.fail(w, r, &domain.Error{Code: domain.CodeBadRequest, Message: "batch exceeds 16 MiB", Detail: "split it into smaller batches"})
			return
		}
		s.fail(w, r, &domain.Error{Code: domain.CodeBadRequest, Message: "could not read the body", Detail: err.Error()})
		return
	}
	counts, err := ingest.Validate(kind, body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	stored, err := s.Advanced.Live.Store.AppendBatch(r.Context(), domain.IngestBatch{Dataset: id, Kind: kind, Body: body, Counts: counts,
		Actor: actor.ID, IdempotencyKey: key})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, _, _ := s.Advanced.Live.Store.Dataset(r.Context(), id)
	writeJSON(w, http.StatusAccepted, map[string]any{"dataset": id, "kind": kind, "counts": counts, "stored": stored,
		"replay": !stored, "version": d.Version, "analysis": "/api/advanced/scenarios/" + ingest.Prefix + id})
}

// prediction is what the evaluator concluded on one seed scenario: the oracle a live
// dataset carrying the same signals must reproduce.
type prediction struct {
	ID             string   `json:"id"`
	Verdict        string   `json:"verdict"`
	Mechanism      string   `json:"mechanism"`
	Severity       string   `json:"severity"`
	Callee         string   `json:"callee,omitempty"`
	TopObject      string   `json:"top_object,omitempty"`
	TopField       string   `json:"top_field,omitempty"`
	TopChange      string   `json:"top_change,omitempty"`
	TopSource      string   `json:"top_source,omitempty"`
	RuledOut       []string `json:"ruled_out_objects"`
	Gaps           int      `json:"gaps"`
	AvailPages     bool     `json:"availability_pages"`
	LatencyPages   bool     `json:"latency_pages"`
	FiringTier     int      `json:"firing_tier"`
	NoData         int      `json:"no_data_alerts"`
	Resets         int      `json:"counter_resets"`
	MerchantAlerts []string `json:"merchant_alerts"`
	Recommendation string   `json:"recommendation,omitempty"`
}

func predict(id string, a advanced.Analysis) prediction {
	p := prediction{ID: id, Verdict: a.Verdict, Mechanism: a.Mechanism, Severity: a.Severity, Callee: a.Callee, Gaps: len(a.Gaps),
		AvailPages: a.Observation.Availability.Pages, LatencyPages: a.Observation.Latency.Pages, FiringTier: a.Observation.Availability.FiringTier,
		NoData: len(a.Observation.NoData), Resets: len(a.Observation.Resets), RuledOut: []string{}, MerchantAlerts: []string{}}
	if len(a.Candidates) > 0 {
		c := a.Candidates[0]
		p.TopObject, p.TopField, p.TopChange, p.TopSource = c.Object, c.Field, c.From+" -> "+c.To, c.Source
	}
	seen := map[string]bool{}
	for _, r := range a.RuledOut {
		if !seen[r.Object] {
			seen[r.Object] = true
			p.RuledOut = append(p.RuledOut, r.Object)
		}
	}
	sort.Strings(p.RuledOut)
	for _, m := range a.Observation.Merchants {
		if m.Alert {
			p.MerchantAlerts = append(p.MerchantAlerts, m.Merchant)
		}
	}
	if a.Recommendation != nil {
		p.Recommendation = a.Recommendation.Verdict
	}
	return p
}

// predictions lists the evaluator's conclusion on every seed scenario and variant.
func (s *server) predictions(w http.ResponseWriter, r *http.Request) {
	if !s.advancedReady(w, r) {
		return
	}
	items := []prediction{}
	for _, id := range s.Advanced.Scenarios.IDs() {
		a, err := s.analysis(r, id)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		items = append(items, predict(id, a))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items,
		"label": "measured on fixtures/advanced: the expected outcome for live data carrying the same signals (organiser ground truth is withheld)"})
}

type fieldDiff struct {
	Field     string `json:"field"`
	Predicted any    `json:"predicted"`
	Live      any    `json:"live"`
}

// compareDataset checks a live dataset against a seed scenario's prediction.
func (s *server) compareDataset(w http.ResponseWriter, r *http.Request) {
	if !s.ingestReady(w, r) || !s.advancedReady(w, r) {
		return
	}
	id := chi.URLParam(r, "id")
	expect := r.URL.Query().Get("expect")
	if expect == "" {
		s.fail(w, r, domain.ErrValidation("expect", "name the seed scenario to compare with, e.g. ?expect=I"))
		return
	}
	want, err := s.analysis(r, expect)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	got, err := s.analysis(r, ingest.Prefix+id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pw, pg := predict(expect, want), predict(ingest.Prefix+id, got)
	var diffs []fieldDiff
	check := func(field string, a, b any) {
		if !equal(a, b) {
			diffs = append(diffs, fieldDiff{Field: field, Predicted: a, Live: b})
		}
	}
	check("verdict", pw.Verdict, pg.Verdict)
	check("mechanism", pw.Mechanism, pg.Mechanism)
	check("severity", pw.Severity, pg.Severity)
	check("callee", pw.Callee, pg.Callee)
	check("top_object", pw.TopObject, pg.TopObject)
	check("top_field", pw.TopField, pg.TopField)
	check("top_change", pw.TopChange, pg.TopChange)
	check("top_source", pw.TopSource, pg.TopSource)
	check("ruled_out_objects", strings.Join(pw.RuledOut, ","), strings.Join(pg.RuledOut, ","))
	check("gaps", pw.Gaps, pg.Gaps)
	check("availability_pages", pw.AvailPages, pg.AvailPages)
	check("latency_pages", pw.LatencyPages, pg.LatencyPages)
	check("firing_tier", pw.FiringTier, pg.FiringTier)
	check("no_data_alerts", pw.NoData, pg.NoData)
	check("counter_resets", pw.Resets, pg.Resets)
	check("merchant_alerts", strings.Join(pw.MerchantAlerts, ","), strings.Join(pg.MerchantAlerts, ","))
	check("recommendation", pw.Recommendation, pg.Recommendation)
	result := "MATCH"
	if len(diffs) > 0 {
		result = "DIFF"
	}
	if diffs == nil {
		diffs = []fieldDiff{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": result, "expected": pw, "live": pg, "differences": diffs, "fields_compared": 17})
}

func equal(a, b any) bool { return a == b }

// ---- AI reading on any scenario (seed or live) ----

// aiCheck is the LLM's independent reading of the scenario's logs, set beside the
// deterministic mechanism. The mechanism always decides; disagreement asks a human.
type aiCheck struct {
	Agreement string            `json:"agreement"` // agree, disagree, not_applicable, unavailable
	Expected  string            `json:"expected_mode"`
	Reading   *agent.LogReading `json:"reading,omitempty"`
	Reason    string            `json:"reason"`
	Records   int               `json:"records_sent"`
}

var mechToMode = map[string]agent.FailureMode{
	advanced.MechPoolOverflow: agent.ModePoolOverflow, advanced.MechNoHealthy: agent.ModeNoHealthyUpstream,
	advanced.MechUpstreamApp: agent.ModeUpstreamAppError, "connect_failure": agent.ModeConnectFailure,
	"retry_exhausted": agent.ModeRetriesExhausted, "deadline": agent.ModeUpstreamTimeout, "rate_limited": agent.ModeRateLimited,
}

func (s *server) aiReading(r *http.Request, sc *advanced.Scenario, a advanced.Analysis) aiCheck {
	want, mapped := mechToMode[a.Mechanism]
	out := aiCheck{Expected: string(want)}
	if s.Agent.Logs == nil {
		out.Agreement, out.Reason = "unavailable", "the AI log reader is not wired; the deterministic verdict stands"
		return out
	}
	// Failing lines first (WARN/ERROR), newest first, within the reader's record limit.
	logs := append([]domain.LogLine(nil), sc.Logs...)
	sort.SliceStable(logs, func(i, j int) bool {
		wi, wj := logs[i].Level != "INFO" && logs[i].Level != "", logs[j].Level != "INFO" && logs[j].Level != ""
		if wi != wj {
			return wi
		}
		return logs[i].At.After(logs[j].At)
	})
	var recs []agent.LogRecord
	for _, l := range logs {
		if len(recs) >= agent.MaxRecords {
			break
		}
		msg := l.Message
		if len(msg) > 8000 {
			msg = msg[:8000]
		}
		if strings.TrimSpace(msg) == "" {
			continue
		}
		recs = append(recs, agent.LogRecord{ID: l.ID, Timestamp: l.At.Format(time.RFC3339), Service: l.Service, Level: l.Level, Message: msg,
			TraceID: l.TraceID, ResponseFlags: l.Attributes["response_flags"], UpstreamCluster: l.Attributes["upstream_cluster"],
			RequestID: l.Attributes["x-request-id"], Reporter: l.Attributes["reporter"]})
	}
	out.Records = len(recs)
	if len(recs) == 0 {
		out.Agreement, out.Reason = "not_applicable", "the scenario carries no log lines to read"
		return out
	}
	reading, err := s.Agent.Logs.ReadLogs(r.Context(), "", recs)
	if err != nil {
		out.Agreement, out.Reason = "unavailable", "AI reading failed ("+err.Error()+"); the deterministic verdict stands"
		return out
	}
	out.Reading = reading
	got := reading.Reading.FailureMode
	switch {
	case !mapped:
		out.Agreement = "not_applicable"
		out.Reason = "the mechanism (" + a.Mechanism + ") is not a log-visible failure mode; the AI reading (" + string(got) + ") is shown as context only"
	case got == want:
		out.Agreement, out.Reason = "agree", "the AI reading of the logs matches the mechanism measured from response_flags x reporter"
	default:
		out.Agreement = "disagree"
		out.Reason = "the AI read " + string(got) + " but the counters show " + string(want) + ": the measured mechanism decides; a human reviews the disagreement"
	}
	return out
}
