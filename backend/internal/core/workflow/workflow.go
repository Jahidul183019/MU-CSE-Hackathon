// Package workflow is the eight-stage incident chain as one application service
// (Pipes and Filters): observe -> attribute -> decide (blast radius, ladder plan, safety
// chain) -> remediate -> verify -> close -> learn. It lives in the core: the HTTP layer
// only parses requests and calls it. Every decision moves the lifecycle through the
// IncidentCommand port, so state, history and outbox stay in one transaction, and every
// stage can end the chain with a recorded reason.
package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"chabagan/internal/core/agent"
	"chabagan/internal/core/attribution"
	"chabagan/internal/core/blast"
	"chabagan/internal/core/detect"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/evidence"
	"chabagan/internal/core/learn"
	"chabagan/internal/core/lifecycle"
	"chabagan/internal/core/ports"
	"chabagan/internal/core/remediation"
	"chabagan/internal/core/safety"
	"chabagan/internal/core/twin"
	"chabagan/internal/core/verify"
)

// DefaultService is the edge-path service the SLO is defined on.
const DefaultService = "payments-api"

// Scenarios yields the stored request aggregates.
type Scenarios interface {
	All() []detect.Scenario
	Get(id string) (detect.Scenario, bool)
}

// LogReader is the AI log reader (agent.Analyzer).
type LogReader interface {
	ReadLogs(ctx context.Context, incidentID string, recs []agent.LogRecord) (*agent.LogReading, error)
}

// Control is the platform's agent controls (kill switch, autonomy).
type Control interface {
	FixtureActionsPaused(context.Context) (bool, error)
	SetFixtureActionsPaused(context.Context, bool, string) error
	FixtureAutonomy(context.Context) (int, error)
	SetFixtureAutonomy(context.Context, int, string) error
}

// Workflow wires the stages to the ports.
type Workflow struct {
	Incidents   ports.IncidentCommand
	Evidence    evidence.Source
	Scenarios   Scenarios
	SLO         detect.ConfigStore
	Logs        LogReader
	Calibrator  LogReader // deterministic reader for calibration runs (rules adapter)
	Remediation ports.Remediation
	Control     Control
	Seed        int64
	Now         func() time.Time
	Tracer      ports.Tracer // R13: a span per stage; nil = no tracing
}

func (w *Workflow) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

// Config returns the stored SLO for the service, or the default.
func (w *Workflow) Config(ctx context.Context, service string) (detect.SloConfig, error) {
	cfg, ok, err := w.SLO.Get(ctx, service)
	if err != nil {
		return cfg, &domain.Error{Code: domain.CodeStoreUnavailable, Message: "could not read the SLO", Detail: err.Error()}
	}
	if !ok {
		cfg = detect.DefaultConfig(service)
	}
	return cfg, nil
}

// Observation is the full Observe + Decide(R3) view of one scenario.
type Observation struct {
	Scenario   string                     `json:"scenario"`
	Indicator  detect.Indicator           `json:"indicator"`
	MetricPath detect.MetricPathIndicator `json:"metric_path"`
	Routes     map[string]detect.Counts   `json:"routes"`
	Blast      blast.Radius               `json:"blast_radius"`
	Decision   map[string]any             `json:"decision"`
}

// Observe computes both indicator paths and the blast radius on stored data.
func (w *Workflow) Observe(ctx context.Context, scenario string) (_ Observation, _ detect.Scenario, _ evidence.Bundle, _ detect.SloConfig, err error) {
	ctx, done := w.stage(ctx, "observe", ports.Attr{Key: "chabagan.scenario", Value: scenario})
	defer done(&err)
	sc, ok := w.Scenarios.Get(scenario)
	if !ok {
		return Observation{}, sc, evidence.Bundle{}, detect.SloConfig{}, domain.ErrNotFound("scenario", scenario)
	}
	cfg, err := w.Config(ctx, DefaultService)
	if err != nil {
		return Observation{}, sc, evidence.Bundle{}, cfg, err
	}
	b, _ := w.Evidence.Bundle(ctx, scenario)
	ind := detect.Compute(sc, cfg, w.now())
	routes := detect.RouteCounts(sc, cfg)
	radius := blast.Assess(ind, routes, b, cfg.Service)
	o := Observation{Scenario: sc.ID, Indicator: ind, MetricPath: detect.MetricPath(b.Metrics, cfg, ind), Routes: routes, Blast: radius,
		Decision: map[string]any{"pages": ind.Pages, "reason": radius.Severity.Reason, "severity": radius.Severity.Severity}}
	return o, sc, b, cfg, nil
}

// Inject replays a scenario as an injected fault and runs detection on it. Loading is
// not detecting: an incident is declared only when a tier pages or the blast radius is
// a measured, scoped degradation (one pod, the canary).
func (w *Workflow) Inject(ctx context.Context, actor domain.Actor, scenario string) (_ map[string]any, _ *domain.Incident, err error) {
	ctx, done := w.stage(ctx, "collect", ports.Attr{Key: "chabagan.scenario", Value: scenario})
	defer done(&err)
	if err := domain.Authorize(actor, domain.PermScenarioInject); err != nil {
		return nil, nil, err
	}
	o, sc, _, cfg, err := w.Observe(ctx, scenario)
	if err != nil {
		return nil, nil, err
	}
	out := map[string]any{"scenario": sc.ID, "indicator": o.Indicator, "routes": o.Routes, "metric_path": o.MetricPath,
		"blast_radius": o.Blast, "decision": o.Decision}
	sev := o.Blast.Severity
	if !sev.Pages && o.Blast.Scope != "pod" && o.Blast.Scope != "canary" {
		return out, nil, nil
	}
	title := fmt.Sprintf("%s: %s error budget burning (%s)", sc.ID, cfg.Service, sc.Title)
	switch o.Blast.Scope {
	case "pod":
		title = fmt.Sprintf("%s: one pod degraded (%s)", sc.ID, o.Blast.IsolatedPod)
	case "canary":
		title = fmt.Sprintf("%s: canary failing on %s, users unaffected", sc.ID, o.Blast.CanaryRoute)
	}
	inc, err := w.Incidents.Declare(ctx, ports.DeclareIncident{Title: title, Service: cfg.Service, Severity: sev.Severity,
		Reason: sev.Reason, Source: domain.SourceDetector, ScenarioID: sc.ID, Summary: sev.Reason,
		Labels: map[string]string{"scenario": sc.ID, "slo_version": fmt.Sprint(cfg.Version), "blast_scope": o.Blast.Scope},
		Actor:  actor})
	if err != nil {
		return nil, nil, err
	}
	_, _ = w.Incidents.RecordDecision(ctx, ports.RecordDecision{IncidentID: inc.ID, Event: domain.EventIndicatorComputed,
		Entity: domain.EntityIncident, EntityID: string(inc.ID), Actor: actor,
		Note: fmt.Sprintf("indicator %.2f%% user-visible (raw %.2f%%), single-window burn %.1fx, metric path %.2f%%",
			o.Indicator.VisibleErrorRate*100, o.Indicator.RawErrorRate*100, o.Indicator.SingleWindowBurn, o.MetricPath.VisibleErrorRate*100),
		Data: map[string]any{"exclusions": o.Indicator.Exclusions, "tiers": o.Indicator.Tiers, "metric_path_agrees": o.MetricPath.Agrees,
			"blast_radius": o.Blast, "config_version": cfg.Version}})
	out["incident"] = inc
	return out, &inc, nil
}

// ---------- shared loading ----------

type loaded struct {
	inc      domain.Incident
	bundle   evidence.Bundle
	scenario detect.Scenario
	cfg      detect.SloConfig
	events   []domain.HistoryEvent
}

func (w *Workflow) load(ctx context.Context, id domain.IncidentID, version int, actor domain.Actor, perm domain.Permission, humanOnly bool) (loaded, error) {
	var l loaded
	if version < 1 {
		return l, domain.ErrValidation("expected_version", "a positive incident version is required")
	}
	view, err := w.Incidents.Get(ctx, id)
	if err != nil {
		return l, err
	}
	l.inc = view.Incident
	if humanOnly && !actor.IsHuman() {
		return l, &domain.Error{Code: domain.CodeForbidden, Message: "this decision requires a human operator",
			Detail: "the agent proposes; a named human decides"}
	}
	if err := domain.Authorize(actor, perm); err != nil {
		return l, err
	}
	if l.inc.Version != version {
		return l, domain.ErrConcurrentUpdate(string(l.inc.ID), l.inc.Status, l.inc.Version)
	}
	if l.inc.Source != domain.SourceDetector || l.inc.ScenarioID == "" {
		return l, domain.ErrValidation("incident", "this workflow requires a detected incident with source evidence")
	}
	b, ok := w.Evidence.Bundle(ctx, l.inc.ScenarioID)
	if !ok {
		return l, &domain.Error{Code: domain.CodeStoreUnavailable, Message: "the incident's telemetry is unavailable",
			Detail: "scenario " + l.inc.ScenarioID + " is not loaded; the incident stays " + string(l.inc.Status)}
	}
	l.bundle = b
	l.scenario, _ = w.Scenarios.Get(l.inc.ScenarioID)
	if l.cfg, err = w.Config(ctx, DefaultService); err != nil {
		return l, err
	}
	l.events, err = w.Incidents.History(ctx, ports.HistoryFilter{IncidentID: id, Limit: 1000})
	return l, err
}

func (w *Workflow) transition(ctx context.Context, l loaded, intermediate, to domain.Status, via string, ev domain.EventType,
	note string, data map[string]any, actor domain.Actor) (domain.Incident, error) {
	v := l.inc.Version
	return w.Incidents.Transition(ctx, ports.TransitionIncident{IncidentID: l.inc.ID, Intermediate: intermediate, To: to, Via: via,
		Event: ev, Reason: note, Data: data, ExpectedVersion: &v, Actor: actor})
}

// latest decodes the newest history data field of an event type. A later decline or
// reopen invalidates an earlier attribution.
func latest[T any](events []domain.HistoryEvent, kind domain.EventType, field string) (T, bool) {
	var value T
	for i := len(events) - 1; i >= 0; i-- {
		t := events[i].Type
		if kind == domain.EventCauseAttributed && (t == domain.EventCauseDeclined || t == domain.EventIncidentReopened) {
			return value, false
		}
		if t != kind || events[i].Data[field] == nil {
			continue
		}
		raw, err := json.Marshal(events[i].Data[field])
		if err != nil || json.Unmarshal(raw, &value) != nil {
			return value, false
		}
		return value, true
	}
	return value, false
}

// ---------- Attribute (R2) ----------

// AttributeCmd is an operator's review of the attribution.
type AttributeCmd struct {
	IncidentID domain.IncidentID
	Version    int
	Decision   string // preview | confirmed | rejected | corrected
	Note       string
	Object     string // corrected: Kind/name
	Field      string // corrected: the field
	Actor      domain.Actor
}

// Attribute runs the AI log reading, corroborates it, and records the human decision.
func (w *Workflow) Attribute(ctx context.Context, cmd AttributeCmd) (_ domain.Incident, _ map[string]any, err error) {
	ctx, done := w.stage(ctx, "attribute", incidentAttr(cmd.IncidentID))
	defer done(&err)
	l, err := w.load(ctx, cmd.IncidentID, cmd.Version, cmd.Actor, domain.PermAttributionReview, true)
	if err != nil {
		return l.inc, nil, err
	}
	switch l.inc.Status {
	case domain.StatusDetected, domain.StatusAttributing, domain.StatusNeedsReview:
	default:
		return l.inc, nil, &domain.Error{Code: domain.CodeInvalidTransition, Message: "attribution is not available while the incident is " + string(l.inc.Status),
			Context: map[string]any{"current_status": string(l.inc.Status)}}
	}
	var intermediate domain.Status
	if l.inc.Status != domain.StatusAttributing {
		intermediate = domain.StatusAttributing
	}
	note := strings.TrimSpace(cmd.Note)
	switch cmd.Decision {
	case "rejected":
		if note == "" {
			return l.inc, nil, domain.ErrValidation("note", "say why the candidate is rejected")
		}
		inc, err := w.transition(ctx, l, intermediate, domain.StatusNeedsReview, "", domain.EventCauseDeclined, note,
			map[string]any{"declined_by": "human"}, cmd.Actor)
		return inc, map[string]any{"declined_by": "human"}, err
	case "preview", "confirmed", "corrected":
	default:
		return l.inc, nil, domain.ErrValidation("decision", "preview, confirm, correct, or reject the candidate")
	}
	if w.Logs == nil {
		aiErr := &domain.Error{Code: domain.CodeAIUnavailable, Message: "the log analyzer is unavailable",
			Detail: "the observations are preserved; review manually"}
		if cmd.Decision == "preview" {
			return l.inc, nil, aiErr
		}
		return l.inc, nil, w.reviewOnAIOutage(ctx, l, intermediate, cmd.Actor, aiErr)
	}
	reading, err := w.Logs.ReadLogs(ctx, string(l.inc.ID), l.bundle.Logs)
	if err != nil {
		if cmd.Decision == "preview" { // a preview never changes the incident
			return l.inc, nil, err
		}
		return l.inc, nil, w.reviewOnAIOutage(ctx, l, intermediate, cmd.Actor, err)
	}
	res := attribution.Attribute(l.bundle, *reading)
	if cmd.Decision == "preview" {
		return l.inc, map[string]any{"cause": res.Cause, "decline": res.Decline, "log_analysis": reading}, nil
	}

	if cmd.Decision == "corrected" {
		if cmd.Object == "" || cmd.Field == "" || note == "" {
			return l.inc, nil, domain.ErrValidation("object", "a correction names the object, the field and why")
		}
		var picked []domain.ChangeEvent
		for _, c := range l.bundle.Changes {
			if c.ObjectKind+"/"+c.ObjectName == cmd.Object && c.Field == cmd.Field {
				picked = append(picked, c)
			}
		}
		if len(picked) == 0 {
			return l.inc, nil, domain.ErrNotFound("change for "+cmd.Object, cmd.Field)
		}
		suggested := map[string]any{}
		if res.Cause != nil {
			suggested = map[string]any{"object": res.Cause.Object, "fields": fields(res.Cause.Changes)}
		}
		corr := &attribution.Correction{Object: cmd.Object, Field: cmd.Field, Note: note, By: cmd.Actor.ID}
		if _, err := w.Incidents.RecordDecision(ctx, ports.RecordDecision{IncidentID: l.inc.ID, Event: domain.EventAttributionCorrected,
			Entity: domain.EntityAttribution, EntityID: "correction:" + l.inc.ScenarioID, Actor: cmd.Actor, Note: note,
			Before: suggested, After: map[string]any{"object": cmd.Object, "field": cmd.Field}}); err != nil {
			return l.inc, nil, err
		}
		cause := res.Cause
		if cause == nil {
			cause = &attribution.Cause{FailureMode: reading.Reading.FailureMode, Adapter: reading.Adapter, DecidedBy: "human"}
		}
		latestPick := picked[len(picked)-1]
		cause.Object, cause.Changes, cause.Correction = cmd.Object, []domain.ChangeEvent{latestPick}, corr
		cause.Evidence = append(cause.Evidence, latestPick.ID)
		res = attribution.Result{Cause: cause}
		l.inc.Version++ // RecordDecision does not move the version; reload to be safe
		if view, err := w.Incidents.Get(ctx, l.inc.ID); err == nil {
			l.inc = view.Incident
		}
	}

	// R14: an earlier operator correction on the same kind of incident is reused.
	if res.Cause != nil && cmd.Decision == "confirmed" {
		if prior, err := w.Incidents.History(ctx, ports.HistoryFilter{EntityID: "correction:" + l.inc.ScenarioID, Limit: 50}); err == nil && len(prior) > 0 {
			last := prior[len(prior)-1]
			res.Cause.Correction = &attribution.Correction{Object: fmt.Sprint(last.After["object"]), Field: fmt.Sprint(last.After["field"]),
				Note: fmt.Sprintf("changed by correction #%d: %s", last.ID, last.Note), By: last.Actor.ID}
		}
	}

	if res.Decline != nil {
		inc, err := w.transition(ctx, l, intermediate, domain.StatusNeedsReview, "", domain.EventCauseDeclined,
			"Platform declined to attribute: "+res.Decline.Reason, map[string]any{"decline": res.Decline, "adapter": reading.Adapter,
				"guardrails": reading.Guardrails}, cmd.Actor)
		if err != nil {
			return inc, nil, err
		}
		v := inc.Version
		if sevInc, err := w.Incidents.ChangeSeverity(ctx, ports.ChangeSeverity{IncidentID: inc.ID, Severity: domain.SeverityUnattributed,
			Reason: "evidence does not support a specific cause: " + strings.Join(res.Decline.Missing, "; "), ExpectedVersion: &v,
			Actor: domain.SystemActor("attribution")}); err == nil {
			inc = sevInc
		}
		return inc, map[string]any{"decline": res.Decline}, nil
	}
	c := res.Cause
	inc, err := w.transition(ctx, l, intermediate, domain.StatusAttributed, lifecycle.ViaAttribution, "",
		fmt.Sprintf("Operator confirmed %s %s (%s) from commit %s by %s. %s", c.Object, strings.Join(fields(c.Changes), ", "),
			changeSummary(c.Changes), c.Changes[0].CommitSHA, c.Changes[0].Author, note),
		map[string]any{"fixture_cause": c, "guardrails": reading.Guardrails, "reading": reading.Reading, "decided_by": reading.DecidedBy}, cmd.Actor)
	return inc, map[string]any{"cause": c}, err
}

func fields(cs []domain.ChangeEvent) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Field)
	}
	return out
}

func changeSummary(cs []domain.ChangeEvent) string {
	var out []string
	for _, c := range cs {
		f := c.Field[strings.LastIndexByte(c.Field, '.')+1:]
		out = append(out, fmt.Sprintf("%s %s -> %s", f, c.PreviousValue, c.CurrentValue))
	}
	return strings.Join(out, ", ")
}

// ---------- Plan (R4) ----------

// PlanCmd proposes a plan.
type PlanCmd struct {
	IncidentID domain.IncidentID
	Version    int
	Actor      domain.Actor
}

func (w *Workflow) autonomy(ctx context.Context) (domain.AutonomyLevel, bool) {
	level, paused := domain.L2Approve, false
	if w.Control != nil {
		if n, err := w.Control.FixtureAutonomy(ctx); err == nil {
			level = domain.AutonomyLevel(n)
		}
		if p, err := w.Control.FixtureActionsPaused(ctx); err == nil {
			paused = p
		}
	}
	if paused {
		level = domain.L0Observe
	}
	return level, paused
}

func (w *Workflow) buildPlan(ctx context.Context, l loaded) remediation.Plan {
	cause, hasCause := latest[attribution.Cause](l.events, domain.EventCauseAttributed, "fixture_cause")
	level, paused := w.autonomy(ctx)
	in := remediation.Input{IncidentID: l.inc.ID, IncidentVersion: l.inc.Version, Controllers: l.bundle.Controllers,
		Attempt: l.bundle.RemediationAttempt, Now: l.bundle.DecisionTime, HoldFor: time.Duration(holdMinutes(l.cfg)) * time.Minute,
		EmergencyPattern: firstNonEmpty(l.cfg.EmergencyPattern, l.bundle.EmergencyPattern), Autonomy: level, KillSwitch: paused,
		PolicyVersion: l.cfg.Version}
	if hasCause {
		in.Cause, in.Caller = &cause, cause.FailingCaller
	} else {
		in.Changes = suspects(l.bundle)
	}
	return remediation.Build(in)
}

func holdMinutes(c detect.SloConfig) int {
	if c.HumanChangeHoldMinutes > 0 {
		return c.HumanChangeHoldMinutes
	}
	return 30
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// suspects are the changes that went live most recently before the decision time on
// the same object, used to run the safety chain when no cause is confirmed.
func suspects(b evidence.Bundle) []domain.ChangeEvent {
	var latestLive time.Time
	var out []domain.ChangeEvent
	for _, c := range b.Changes {
		if t, ok := c.LiveAt(); ok && !t.After(b.DecisionTime) && t.After(latestLive) {
			latestLive = t
		}
	}
	for _, c := range b.Changes {
		if t, ok := c.LiveAt(); ok && t.Equal(latestLive) {
			out = append(out, c)
		}
	}
	return out
}

// pickBlocker names the guard the decision rests on: a refusal first, then a declared
// emergency, then the first hold.
func pickBlocker(results []domain.GuardResult) *domain.GuardResult {
	for _, want := range []func(domain.GuardResult) bool{
		func(r domain.GuardResult) bool { return r.Verdict == domain.VerdictRefuse },
		func(r domain.GuardResult) bool {
			return r.Verdict == domain.VerdictHold && r.Guard == safety.GuardEmergency
		},
		func(r domain.GuardResult) bool { return r.Verdict == domain.VerdictHold },
	} {
		for _, r := range results {
			if want(r) {
				rr := r
				return &rr
			}
		}
	}
	return nil
}

// contention attaches the evidence that a controller is fighting a change: its own sync
// log lines and any out-of-band apply it reverted (G).
func contention(b evidence.Bundle, data map[string]any) {
	if data["guard"] != safety.GuardSelfHeal {
		return
	}
	var rows []map[string]any
	for _, lg := range b.Logs {
		m := strings.ToLower(lg.Message)
		owned := false
		for _, c := range b.Controllers {
			owned = owned || (c.Name != "" && strings.Contains(strings.ToLower(lg.Service), strings.ToLower(c.Name)))
		}
		if owned || strings.Contains(m, "self-heal") || strings.Contains(m, "out-of-band") || strings.Contains(m, "differs from git") {
			rows = append(rows, map[string]any{"id": lg.ID, "service": lg.Service, "message": lg.Message})
		}
	}
	data["contention_evidence"] = rows
}

func blockerData(plan remediation.Plan, b *domain.GuardResult) map[string]any {
	data := map[string]any{"fixture_plan": plan}
	if b != nil {
		data["guard"], data["verdict"], data["reason"] = b.Guard, b.Verdict, b.Reason
		for k, v := range b.Evidence {
			data[k] = v
		}
		if p, ok := b.Evidence["principal"]; ok {
			data["actor"] = p
		}
	}
	return data
}

// ProposePlan builds the ladder plan and lets the safety chain decide where it goes.
func (w *Workflow) ProposePlan(ctx context.Context, cmd PlanCmd) (_ domain.Incident, _ map[string]any, err error) {
	ctx, done := w.stage(ctx, "decide", incidentAttr(cmd.IncidentID))
	defer done(&err)
	l, err := w.load(ctx, cmd.IncidentID, cmd.Version, cmd.Actor, domain.PermPlanPropose, false)
	if err != nil {
		return l.inc, nil, err
	}
	plan := w.buildPlan(ctx, l)
	rec, _ := plan.Find(plan.Recommended)
	var intermediate domain.Status
	if l.inc.Status == domain.StatusAttributed {
		intermediate = domain.StatusPlanning
	}
	_, hasCause := latest[attribution.Cause](l.events, domain.EventCauseAttributed, "fixture_cause")
	switch l.inc.Status {
	case domain.StatusNeedsReview:
		// No confirmed cause: the platform never acts. It escalates with the guard that
		// would also have stopped a rollback of the most recent change.
		var rollback *remediation.Action
		for i := range plan.Actions {
			if plan.Actions[i].Kind == domain.ActionRollBack {
				rollback = &plan.Actions[i]
			}
		}
		blocker := &domain.GuardResult{Guard: "no-confirmed-cause", Verdict: domain.VerdictRefuse,
			Reason: "no attribution is confirmed; a human owns the outcome"}
		if rollback != nil {
			if b := pickBlocker(rollback.Safety.Results); b != nil {
				blocker = b
			}
		}
		data := blockerData(plan, blocker)
		if a := l.bundle.RemediationAttempt; a != nil {
			data["attempt"], data["automatic_retries"] = a, 0
			data["revisions"] = l.bundle.Changes
			var ids []string
			for _, lg := range l.bundle.Logs {
				ids = append(ids, lg.ID)
			}
			data["log_ids"] = ids
		}
		contention(l.bundle, data)
		inc, err := w.transition(ctx, l, "", domain.StatusEscalated, lifecycle.ViaPlan, domain.EventActionRefused,
			fmt.Sprintf("Refused by %s: %s Escalated to a human with the evidence bundle.", blocker.Guard, blocker.Reason), data, cmd.Actor)
		return inc, data, err
	case domain.StatusAttributed, domain.StatusPlanning:
	default:
		return l.inc, nil, &domain.Error{Code: domain.CodeInvalidTransition, Message: "confirm an attribution before proposing a plan",
			Detail: "the incident is " + string(l.inc.Status), Context: map[string]any{"current_status": string(l.inc.Status)}}
	}
	if !hasCause {
		return l.inc, nil, domain.ErrValidation("attribution", "no confirmed configuration change is recorded")
	}
	switch plan.Outcome {
	case "refused":
		b := pickBlocker(rec.Safety.Results)
		data := blockerData(plan, b)
		contention(l.bundle, data)
		inc, err := w.transition(ctx, l, intermediate, domain.StatusEscalated, lifecycle.ViaPlan, domain.EventActionRefused,
			fmt.Sprintf("Refused by %s: %s", b.Guard, b.Reason), data, cmd.Actor)
		return inc, data, err
	case "executable":
		data := blockerData(plan, nil)
		inc, err := w.transition(ctx, l, intermediate, domain.StatusExecuting, lifecycle.ViaPlan, domain.EventPlanProposed,
			"Every guard passed at "+rec.RequiredAutonomy+": the recommended action may run within guardrails.", data, cmd.Actor)
		return inc, data, err
	}
	b := pickBlocker(rec.Safety.Results)
	data := blockerData(plan, b)
	reasons := []string{}
	for _, h := range rec.Safety.HoldGuards() {
		reasons = append(reasons, h.Guard+": "+h.Reason)
	}
	inc, err := w.transition(ctx, l, intermediate, domain.StatusAwaitingApproval, lifecycle.ViaPlan, domain.EventPlanProposed,
		fmt.Sprintf("Proposed %s (%s) and held for platform engineer approval. %s", rec.Kind, rec.Target, strings.Join(reasons, " | ")),
		data, cmd.Actor)
	return inc, data, err
}

// ---------- Approve / reject / edit (R15 human checkpoints) ----------

// DecideCmd is a human decision on a held action.
type DecideCmd struct {
	IncidentID domain.IncidentID
	Version    int
	Decision   string // approved | rejected | edited
	ActionID   string
	Note       string
	Sets       []remediation.Set // edited values
	Actor      domain.Actor
}

func resolveAction(plan remediation.Plan, id string) (remediation.Action, bool) {
	if id == plan.ID || id == "" {
		return plan.Find(plan.Recommended)
	}
	return plan.Find(id)
}

// DecidePlan records the approval, rejection or edit of the exact action.
func (w *Workflow) DecidePlan(ctx context.Context, cmd DecideCmd) (_ domain.Incident, _ map[string]any, err error) {
	ctx, done := w.stage(ctx, "approval", incidentAttr(cmd.IncidentID), ports.Attr{Key: "chabagan.decision", Value: cmd.Decision})
	defer done(&err)
	l, err := w.load(ctx, cmd.IncidentID, cmd.Version, cmd.Actor, domain.PermApprove, true)
	if err != nil {
		return l.inc, nil, err
	}
	plan, ok := latest[remediation.Plan](l.events, domain.EventPlanProposed, "fixture_plan")
	if !ok {
		return l.inc, nil, domain.ErrNotFound("plan for", string(l.inc.ID))
	}
	action, ok := resolveAction(plan, cmd.ActionID)
	if !ok || cmd.ActionID == "" {
		return l.inc, nil, domain.ErrNotFound("action", cmd.ActionID)
	}
	if l.inc.Status != domain.StatusAwaitingApproval {
		return l.inc, nil, &domain.Error{Code: domain.CodeInvalidTransition, Message: "no action is waiting for approval",
			Detail: "the incident is " + string(l.inc.Status), Context: map[string]any{"current_status": string(l.inc.Status)}}
	}
	note := strings.TrimSpace(cmd.Note)
	switch cmd.Decision {
	case "rejected":
		return w.transitionData(ctx, l, domain.StatusNeedsReview, lifecycle.ViaApproval, domain.EventActionRefused,
			"Platform engineer rejected "+action.ID+". "+note, map[string]any{"action_id": action.ID, "plan_id": plan.ID}, cmd.Actor)
	case "edited":
		if note == "" || len(cmd.Sets) == 0 {
			return l.inc, nil, domain.ErrValidation("sets", "an edit names the new values and why")
		}
		before := action.Sets
		allowed := map[string]bool{}
		for _, s := range action.Sets {
			allowed[s.Field] = true
		}
		edited := make([]remediation.Set, 0, len(cmd.Sets))
		for _, s := range cmd.Sets {
			if !allowed[s.Field] {
				return l.inc, nil, domain.ErrValidation("sets", s.Field+" is not part of the proposed action")
			}
			for _, b := range before {
				if b.Field == s.Field {
					s.From = b.From
				}
			}
			edited = append(edited, s)
		}
		for i := range plan.Actions {
			if plan.Actions[i].ID == action.ID {
				plan.Actions[i].Sets = edited
				plan.Actions[i].Key = remediation.Key(l.inc.ID, plan.Actions[i])
				action = plan.Actions[i]
			}
		}
		plan.Edited, plan.EditNote = true, note
		if _, err := w.Incidents.RecordDecision(ctx, ports.RecordDecision{IncidentID: l.inc.ID, Event: domain.EventPlanEdited,
			Entity: domain.EntityPlan, EntityID: plan.ID, Actor: cmd.Actor, Note: note,
			Before: map[string]any{"sets": before}, After: map[string]any{"sets": edited}}); err != nil {
			return l.inc, nil, err
		}
		fallthrough
	case "approved":
		return w.transitionData(ctx, l, domain.StatusExecuting, lifecycle.ViaApproval, domain.EventActionApproved,
			fmt.Sprintf("Platform engineer approved the exact action %s (%s on %s). %s", action.ID, action.Kind, action.Target, note),
			map[string]any{"fixture_approval": plan.ID, "action_id": action.ID, "action_key": action.Key, "approved_by": cmd.Actor.ID,
				"fixture_plan_approved": plan}, cmd.Actor)
	}
	return l.inc, nil, domain.ErrValidation("decision", "must be approved, rejected or edited")
}

func (w *Workflow) transitionData(ctx context.Context, l loaded, to domain.Status, via string, ev domain.EventType, note string,
	data map[string]any, actor domain.Actor) (domain.Incident, map[string]any, error) {
	if view, err := w.Incidents.Get(ctx, l.inc.ID); err == nil {
		l.inc = view.Incident // an edit may have recorded a decision first
	}
	inc, err := w.transition(ctx, l, "", to, via, ev, note, data, actor)
	return inc, data, err
}

// ---------- Execute (R5) ----------

// ExecuteCmd executes an action. The idempotency key is required.
type ExecuteCmd struct {
	IncidentID     domain.IncidentID
	Version        int
	ActionID       string
	IdempotencyKey string
	Actor          domain.Actor
}

func (w *Workflow) refuse(ctx context.Context, l loaded, actor domain.Actor, e *domain.Error, data map[string]any) error {
	if data == nil {
		data = map[string]any{}
	}
	data["code"] = string(e.Code)
	_, _ = w.Incidents.RecordDecision(ctx, ports.RecordDecision{IncidentID: l.inc.ID, Event: domain.EventActionRefused,
		Entity: domain.EntityAction, EntityID: fmt.Sprint(data["action_id"]), Actor: actor, Note: e.Message + ". " + e.Detail, Data: data})
	return e
}

// Execute applies an approved (or L3-safe) action through the Remediation port. The
// validation order is the statement's: fields, identifiers, idempotency, authorisation
// and approval, then state preconditions.
func (w *Workflow) Execute(ctx context.Context, cmd ExecuteCmd) (_ domain.Incident, _ map[string]any, err error) {
	ctx, done := w.stage(ctx, "remediate", incidentAttr(cmd.IncidentID), ports.Attr{Key: "chabagan.action_id", Value: cmd.ActionID})
	defer done(&err)
	if strings.TrimSpace(cmd.IdempotencyKey) == "" {
		return domain.Incident{}, nil, domain.ErrValidation("Idempotency-Key", "required for action execution")
	}
	l, err := w.load(ctx, cmd.IncidentID, cmd.Version, cmd.Actor, domain.PermExecute, false)
	if err != nil {
		return l.inc, nil, err
	}
	plan, ok := latest[remediation.Plan](l.events, domain.EventPlanProposed, "fixture_plan")
	if !ok {
		return l.inc, nil, domain.ErrNotFound("plan for", string(l.inc.ID))
	}
	if edited, ok := latest[remediation.Plan](l.events, domain.EventActionApproved, "fixture_plan_approved"); ok && edited.ID == plan.ID {
		plan = edited
	}
	action, ok := resolveAction(plan, cmd.ActionID)
	if !ok || cmd.ActionID == "" {
		return l.inc, nil, domain.ErrNotFound("action", cmd.ActionID)
	}
	// Idempotency: the same action already ran -> the original outcome, recorded as a replay.
	for _, ev := range l.events {
		if ev.Type == domain.EventActionExecuted && ev.Data["action_key"] == action.Key {
			_ = w.Incidents.RecordReplay(ctx, ports.RecordReplay{IncidentID: l.inc.ID, IdempotencyKey: cmd.IdempotencyKey,
				Operation: "execute " + action.ID, IsAction: true, Actor: cmd.Actor})
			return l.inc, map[string]any{"replayed": true, "original": ev.Data}, nil
		}
	}
	approvedKey, approved := latest[string](l.events, domain.EventActionApproved, "action_key")
	approved = approved && approvedKey == action.Key
	refData := map[string]any{"action_id": action.ID, "plan_id": plan.ID, "status": string(l.inc.Status)}
	if action.Safety.Verdict == domain.VerdictRefuse {
		b := pickBlocker(action.Safety.Results)
		return l.inc, nil, w.refuse(ctx, l, cmd.Actor, &domain.Error{Code: domain.CodeControllerConflict, Message: "refused by " + b.Guard,
			Detail: b.Reason}, refData)
	}
	if action.Safety.Verdict == domain.VerdictHold && !approved {
		for _, h := range action.Safety.HoldGuards() {
			if h.Guard == safety.GuardHumanRecency || h.Guard == safety.GuardEmergency {
				refData["principal"], refData["age_minutes"] = h.Evidence["principal"], h.Evidence["age_minutes"]
				return l.inc, nil, w.refuse(ctx, l, cmd.Actor, &domain.Error{Code: domain.CodeRecentHumanChange,
					Message: fmt.Sprintf("%v changed the target %v minutes ago", h.Evidence["principal"], h.Evidence["age_minutes"]),
					Detail:  "the incident stays " + string(l.inc.Status) + "; a platform engineer must approve this exact action, or review it",
					Context: refData}, refData)
			}
		}
		return l.inc, nil, w.refuse(ctx, l, cmd.Actor, &domain.Error{Code: domain.CodeApprovalMissing,
			Message: "this action needs approval that has not been granted",
			Detail:  "approver role: platform_engineer; the incident stays " + string(l.inc.Status), Context: refData}, refData)
	}
	if l.inc.Status != domain.StatusExecuting {
		return l.inc, nil, &domain.Error{Code: domain.CodeInvalidTransition, Message: "the action cannot run while the incident is " + string(l.inc.Status),
			Context: map[string]any{"current_status": string(l.inc.Status)}}
	}
	if plan.PolicyVersion != l.cfg.Version {
		inc, err := w.transition(ctx, l, "", domain.StatusEscalated, "", domain.EventActionRefused,
			"Safety policy changed after approval; the action needs a new plan.", map[string]any{"guard": "policy-version", "action_id": action.ID}, cmd.Actor)
		return inc, nil, err
	}
	// Re-check what can change after approval: the controllers and the kill switch.
	for _, c := range l.bundle.Controllers {
		if c.SelfHeal {
			inc, err := w.transition(ctx, l, "", domain.StatusEscalated, "", domain.EventActionRefused,
				"Execution refused because a self-healing controller owns the object.", map[string]any{"controller": c.Name, "guard": safety.GuardSelfHeal}, cmd.Actor)
			return inc, nil, err
		}
	}
	if _, paused := w.autonomy(ctx); paused {
		return l.inc, nil, &domain.Error{Code: domain.CodeForbidden, Message: "the kill switch is on: no action runs",
			Detail: "a human must release the kill switch first; the incident stays " + string(l.inc.Status)}
	}
	if w.Remediation == nil {
		return l.inc, nil, &domain.Error{Code: domain.CodeStoreUnavailable, Message: "the remediation adapter is unavailable"}
	}
	before, after := map[string]string{}, map[string]string{}
	var outcomes []domain.ActionOutcome
	for _, c := range remediation.Commands(l.inc.ID, plan.ID, action, cmd.Actor, false) {
		out, err := w.Remediation.Apply(ctx, c)
		if err != nil {
			return l.inc, nil, err
		}
		outcomes = append(outcomes, out)
		if c.Field != "" {
			before[c.Field], after[c.Field] = c.FromValue, c.ToValue
		}
	}
	evidenceIDs := []string{}
	if cause, ok := latest[attribution.Cause](l.events, domain.EventCauseAttributed, "fixture_cause"); ok {
		evidenceIDs = cause.Evidence
	}
	data := map[string]any{"action_id": action.ID, "plan_id": plan.ID, "action_key": action.Key, "ladder_level": action.Kind,
		"target": action.Target, "execution_mode": "simulated_cluster", "request_version": cmd.Version,
		"simulated_before": before, "simulated_after": after, "outcomes": outcomes, "evidence": evidenceIDs,
		"approved": approved, "idempotency_key": cmd.IdempotencyKey}
	inc, err := w.transition(ctx, l, "", domain.StatusVerifying, lifecycle.ViaFixtureExecution, domain.EventActionExecuted,
		fmt.Sprintf("Executed %s on %s once (%s). Recovery still requires verification.", action.Kind, action.Target, changeSets(action.Sets)),
		data, cmd.Actor)
	return inc, data, err
}

func changeSets(sets []remediation.Set) string {
	var out []string
	for _, s := range sets {
		out = append(out, fmt.Sprintf("%s %s -> %s", s.Field[strings.LastIndexByte(s.Field, '.')+1:], s.From, s.To))
	}
	if len(out) == 0 {
		return "no field change"
	}
	return strings.Join(out, ", ")
}

// ---------- Verify (R5/R6/R12) and close ----------

// VerifyCmd asks the platform to verify recovery.
type VerifyCmd struct {
	IncidentID domain.IncidentID
	Version    int
	Note       string
	Actor      domain.Actor
}

// Verify measures the post-action indicator and records the verification. A failed
// verification returns the incident to planning; a remediation that already failed
// escalates instead of looping.
func (w *Workflow) Verify(ctx context.Context, cmd VerifyCmd) (_ domain.Incident, _ verify.Result, err error) {
	ctx, done := w.stage(ctx, "verify", incidentAttr(cmd.IncidentID))
	defer done(&err)
	l, err := w.load(ctx, cmd.IncidentID, cmd.Version, cmd.Actor, domain.PermVerify, false)
	if err != nil {
		return l.inc, verify.Result{}, err
	}
	res := w.measure(l)
	recovered := res.Recovered
	sli := res.PostSLI
	inc, _, err := w.Incidents.RecordVerification(ctx, ports.RecordVerification{IncidentID: l.inc.ID, Recovered: recovered,
		CauseRemoved: res.CauseRemoved, SymptomResolved: res.SymptomResolved, Reason: strings.TrimSpace(res.Reason + " " + cmd.Note),
		SLIAfter: &sli, ExpectedVersion: &l.inc.Version, Actor: cmd.Actor})
	if err != nil || recovered {
		return inc, res, err
	}
	failures := 0
	for _, ev := range l.events {
		if ev.Type == domain.EventVerificationFailed {
			failures++
		}
	}
	if failures >= 1 || l.bundle.RemediationAttempt != nil {
		v := inc.Version
		inc, err = w.Incidents.Transition(ctx, ports.TransitionIncident{IncidentID: inc.ID, To: domain.StatusEscalated,
			Reason: "verification failed again; no automatic retry. Escalated with the evidence bundle.", ExpectedVersion: &v,
			Actor: domain.SystemActor("verifier"), Data: map[string]any{"verification": res, "automatic_retries": 0}})
	}
	return inc, res, err
}

func (w *Workflow) measure(l loaded) verify.Result {
	ind := detect.Compute(l.scenario, l.cfg, w.now())
	cause, ok := latest[attribution.Cause](l.events, domain.EventCauseAttributed, "fixture_cause")
	applied, _ := latest[map[string]string](l.events, domain.EventActionExecuted, "simulated_after")
	var cp *attribution.Cause
	if ok {
		cp = &cause
	}
	return verify.Evaluate(ind, l.bundle, cp, applied)
}

// Budget returns the error budget the incident consumed, computed from the indicator.
func (w *Workflow) Budget(ctx context.Context, id domain.IncidentID) (int64, float64, bool) {
	view, err := w.Incidents.Get(ctx, id)
	if err != nil || view.Incident.ScenarioID == "" {
		return 0, 0, false
	}
	sc, ok := w.Scenarios.Get(view.Incident.ScenarioID)
	if !ok {
		return 0, 0, false
	}
	cfg, err := w.Config(ctx, DefaultService)
	if err != nil {
		return 0, 0, false
	}
	ind := detect.Compute(sc, cfg, w.now())
	pct := 0.0
	if ind.Budget.Total > 0 {
		pct = float64(ind.Requests.VisibleErrors) / ind.Budget.Total * 100
	}
	return int64(ind.Requests.VisibleErrors), pct, true
}

// ---------- Read models ----------

// PlanView returns the latest plan, with twin predictions for every action.
func (w *Workflow) PlanView(ctx context.Context, id domain.IncidentID) (map[string]any, error) {
	view, err := w.Incidents.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	l, err := w.load(ctx, id, view.Incident.Version, domain.SystemActor("reader"), domain.PermPlanPropose, false)
	if err != nil {
		return nil, err
	}
	plan, ok := latest[remediation.Plan](l.events, domain.EventPlanProposed, "fixture_plan")
	source := "proposed"
	if !ok {
		plan, source = w.buildPlan(ctx, l), "preview (not proposed yet)"
	}
	return map[string]any{"plan": plan, "source": source, "twin": w.predict(l, plan)}, nil
}

func (w *Workflow) predict(l loaded, plan remediation.Plan) []twin.Prediction {
	ind := detect.Compute(l.scenario, l.cfg, w.now())
	cause, ok := latest[attribution.Cause](l.events, domain.EventCauseAttributed, "fixture_cause")
	var cp *attribution.Cause
	if ok {
		cp = &cause
	}
	var out []twin.Prediction
	for _, a := range plan.Actions {
		out = append(out, twin.Predict(ind, l.bundle, cp, a))
	}
	return out
}

// Twin predicts the effect of the plan's actions (or one action) before anything runs.
func (w *Workflow) Twin(ctx context.Context, id domain.IncidentID, actionID string) ([]twin.Prediction, error) {
	view, err := w.Incidents.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	l, err := w.load(ctx, id, view.Incident.Version, domain.SystemActor("twin"), domain.PermPlanPropose, false)
	if err != nil {
		return nil, err
	}
	plan, ok := latest[remediation.Plan](l.events, domain.EventPlanProposed, "fixture_plan")
	if !ok {
		plan = w.buildPlan(ctx, l)
	}
	preds := w.predict(l, plan)
	if actionID == "" {
		return preds, nil
	}
	for _, p := range preds {
		if p.ActionID == actionID {
			return []twin.Prediction{p}, nil
		}
	}
	return nil, domain.ErrNotFound("action", actionID)
}

// Actions lists every execution, replay and refusal recorded for the incident.
func (w *Workflow) Actions(ctx context.Context, id domain.IncidentID) ([]domain.HistoryEvent, error) {
	events, err := w.Incidents.History(ctx, ports.HistoryFilter{IncidentID: id, Limit: 1000})
	if err != nil {
		return nil, err
	}
	var out []domain.HistoryEvent
	for _, ev := range events {
		switch ev.Type {
		case domain.EventActionExecuted, domain.EventActionReplayed, domain.EventActionRefused, domain.EventActionApproved, domain.EventPlanEdited:
			out = append(out, ev)
		}
	}
	return out, nil
}

// BlastRadius returns the R3 view for an incident.
func (w *Workflow) BlastRadius(ctx context.Context, id domain.IncidentID) (Observation, error) {
	view, err := w.Incidents.Get(ctx, id)
	if err != nil {
		return Observation{}, err
	}
	if view.Incident.ScenarioID == "" {
		return Observation{}, domain.ErrValidation("incident", "the incident has no source telemetry")
	}
	o, _, _, _, err := w.Observe(ctx, view.Incident.ScenarioID)
	return o, err
}

// Review drafts the post-incident review from the event stream.
func (w *Workflow) Review(ctx context.Context, id domain.IncidentID) (_ learn.Review, err error) {
	ctx, done := w.stage(ctx, "learn", incidentAttr(id), ports.Attr{Key: "chabagan.learn", Value: "review"})
	defer done(&err)
	view, err := w.Incidents.Get(ctx, id)
	if err != nil {
		return learn.Review{}, err
	}
	events, err := w.Incidents.History(ctx, ports.HistoryFilter{IncidentID: id, Limit: 1000})
	if err != nil {
		return learn.Review{}, err
	}
	return learn.BuildReview(view.Incident, events), nil
}

// Expectations are the statement's answers for the disclosed scenarios (Section 13): a
// connection-pool cause on DestinationRule/ledger-service in A and F; B-E and H must not
// be attributed to a configuration change. G is judged on the refusal (its logs are
// controller sync events, not proxy evidence), so it is scored by the safety tests, not here.
var Expectations = map[string]learn.Expectation{
	"A": {Scenario: "A", ShouldAttribute: true, Object: "DestinationRule/ledger-service", Field: "trafficPolicy.connectionPool.tcp.maxConnections"},
	"F": {Scenario: "F", ShouldAttribute: true, Object: "DestinationRule/ledger-service", Field: "trafficPolicy.connectionPool.tcp.maxConnections"},
	"B": {Scenario: "B"}, "C": {Scenario: "C"}, "D": {Scenario: "D"}, "E": {Scenario: "E"}, "H": {Scenario: "H"},
}

// Calibrate runs the attribution on every loaded scenario with the deterministic reader
// and scores it (R14). Labelled "measured" with the config version and seed.
func (w *Workflow) Calibrate(ctx context.Context) (_ learn.Calibration, err error) {
	ctx, done := w.stage(ctx, "learn", ports.Attr{Key: "chabagan.learn", Value: "calibration"})
	defer done(&err)
	reader := w.Calibrator
	if reader == nil {
		reader = w.Logs
	}
	if reader == nil {
		return learn.Calibration{}, &domain.Error{Code: domain.CodeAIUnavailable, Message: "no log reader is configured"}
	}
	cfg, err := w.Config(ctx, DefaultService)
	if err != nil {
		return learn.Calibration{}, err
	}
	var outcomes []learn.Outcome
	scenarios := w.Scenarios.All()
	sort.Slice(scenarios, func(i, j int) bool { return scenarios[i].ID < scenarios[j].ID })
	for _, sc := range scenarios {
		b, ok := w.Evidence.Bundle(ctx, sc.ID)
		if !ok {
			continue
		}
		o := learn.Outcome{Scenario: sc.ID}
		reading, err := reader.ReadLogs(ctx, "CAL-"+sc.ID, b.Logs)
		if err != nil {
			o.Note = "reader failed: " + err.Error()
			outcomes = append(outcomes, o)
			continue
		}
		o.Adapter = reading.Adapter
		res := attribution.Attribute(b, *reading)
		if res.Cause != nil {
			o.Attributed, o.Object, o.Fields, o.EvidenceIDs = true, res.Cause.Object, fields(res.Cause.Changes), res.Cause.Evidence
			ids := b.IDs()
			o.EvidenceValid = true
			for _, id := range o.EvidenceIDs {
				if !ids[id] {
					o.EvidenceValid = false
				}
			}
		} else if res.Decline != nil {
			o.Note = res.Decline.Reason
		}
		outcomes = append(outcomes, o)
	}
	c := learn.Score(outcomes, Expectations)
	c.ConfigVersion, c.Seed, c.MeasuredAt = cfg.Version, w.Seed, w.now().UTC()
	c.Method = "attribution re-run on every loaded scenario with the deterministic rules reader; expectations from statement Section 13"
	return c, nil
}

// EvidenceRecords finds a raw evidence record by ID across the loaded scenarios.
func (w *Workflow) EvidenceRecords(ctx context.Context, id string) (_ []evidence.Record, err error) {
	ctx, done := w.stage(ctx, "correlate", ports.Attr{Key: "chabagan.evidence_id", Value: id})
	defer done(&err)
	var out []evidence.Record
	for _, sc := range w.Scenarios.All() {
		if b, ok := w.Evidence.Bundle(ctx, sc.ID); ok {
			if r, ok := b.Find(id); ok {
				out = append(out, r)
			}
		}
	}
	if len(out) == 0 {
		return nil, domain.ErrNotFound("evidence", id)
	}
	return out, nil
}

// RevisionFilter selects configuration revisions.
type RevisionFilter struct{ Repository, Path, Object string }

// Revisions lists configuration revisions with author and message (GET /revisions).
func (w *Workflow) Revisions(ctx context.Context, f RevisionFilter) []domain.ChangeEvent {
	seen := map[string]bool{}
	var out []domain.ChangeEvent
	for _, c := range w.Evidence.AllChanges(ctx) {
		key := c.ID + "|" + c.CommitSHA + "|" + c.Field
		if seen[key] || (f.Repository != "" && c.Repository != f.Repository) || (f.Path != "" && c.Path != f.Path) ||
			(f.Object != "" && c.ObjectKind+"/"+c.ObjectName != f.Object && c.ObjectName != f.Object) {
			continue
		}
		seen[key] = true
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := out[i].LiveAt()
		b, _ := out[j].LiveAt()
		return a.Before(b)
	})
	return out
}

// SetKillSwitch turns the kill switch on or off and records the decision.
func (w *Workflow) SetKillSwitch(ctx context.Context, actor domain.Actor, on bool) error {
	if err := domain.Authorize(actor, domain.PermKillSwitch); err != nil {
		return err
	}
	before, _ := w.Control.FixtureActionsPaused(ctx)
	if err := w.Control.SetFixtureActionsPaused(ctx, on, actor.ID); err != nil {
		return err
	}
	note := "kill switch released"
	if on {
		note = "kill switch on: every incident drops to L0 within one step"
	}
	_, err := w.Incidents.RecordDecision(ctx, ports.RecordDecision{Event: domain.EventConfigChanged, Entity: domain.EntityConfig,
		EntityID: "kill_switch", Actor: actor, Note: note, Before: map[string]any{"on": before}, After: map[string]any{"on": on}})
	return err
}

// SetAutonomy changes the autonomy level and records the decision. No model output can
// call this: only a human with the kill-switch permission.
func (w *Workflow) SetAutonomy(ctx context.Context, actor domain.Actor, level int) error {
	if !actor.IsHuman() {
		return &domain.Error{Code: domain.CodeForbidden, Message: "only a human may change the autonomy level"}
	}
	if err := domain.Authorize(actor, domain.PermKillSwitch); err != nil {
		return err
	}
	if level < 0 || level > 3 {
		return domain.ErrValidation("level", "must be L0, L1, L2 or L3")
	}
	before, _ := w.Control.FixtureAutonomy(ctx)
	if err := w.Control.SetFixtureAutonomy(ctx, level, actor.ID); err != nil {
		return err
	}
	_, err := w.Incidents.RecordDecision(ctx, ports.RecordDecision{Event: domain.EventConfigChanged, Entity: domain.EntityConfig,
		EntityID: "autonomy", Actor: actor, Note: fmt.Sprintf("autonomy L%d -> L%d", before, level),
		Before: map[string]any{"level": before}, After: map[string]any{"level": level}})
	return err
}
