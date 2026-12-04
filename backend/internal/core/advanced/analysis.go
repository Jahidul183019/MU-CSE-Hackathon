package advanced

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"chabagan/internal/core/domain"
)

// Mechanisms a failure class can point to (response_flags x reporter, Appendix B).
const (
	MechPoolOverflow   = "pool_overflow"       // UO at the caller: client-side connection-pool breaker
	MechNoHealthy      = "no_healthy_upstream" // UH: every endpoint ejected by outlier detection
	MechConnectFailure = "connect_failure"     // UF
	MechRetryExhausted = "retry_exhausted"     // URX
	MechDeadline       = "deadline"            // UT / 504
	MechRateLimited    = "rate_limited"        // RL / 429
	MechUpstreamApp    = "upstream_app_error"  // '-' and both reporters agree: the callee answered 5xx
	MechLatency        = "latency_degradation" // no errors, the latency SLI burns
	MechNone           = "none"
)

// Verdicts.
const (
	VerdictAttributed        = "attributed"
	VerdictOutsideMesh       = "cause_outside_mesh"
	VerdictInsufficient      = "insufficient_evidence"
	VerdictMetastable        = "cause_removed_symptom_persists"
	VerdictLatencyOnly       = "latency_only"
	VerdictNoActiveBurn      = "no_active_burn"
	minFailuresForMechanism  = 10
	baselineMultiplierForHot = 3
)

// Class is one failure class: a series of 5xx/429 by reporter and response flag.
type Class struct {
	SeriesID   string  `json:"series_id"`
	Reporter   string  `json:"reporter"`
	Flag       string  `json:"response_flags"`
	Code       string  `json:"response_code"`
	Caller     string  `json:"caller,omitempty"`
	Callee     string  `json:"callee"`
	Failures   float64 `json:"failures"`
	BaselineHr float64 `json:"baseline_per_hour"`
	Mechanism  string  `json:"mechanism"`
	Meaning    string  `json:"meaning"`
}

// SpanEvidence is what the traces say (R9).
type SpanEvidence struct {
	Total          int            `json:"total"`
	ClientFailures int            `json:"client_failures"`
	OrphanClient   []string       `json:"orphan_client_span_ids"`
	FlagsOnClient  map[string]int `json:"flags_on_failing_client_spans"`
	Note           string         `json:"note"`
}

// Candidate is one ranked change.
type Candidate struct {
	ChangeID   string   `json:"change_id"`
	Source     string   `json:"source"`
	Object     string   `json:"object"`
	Field      string   `json:"field,omitempty"`
	From       string   `json:"from,omitempty"`
	To         string   `json:"to,omitempty"`
	At         string   `json:"live_at"`
	Score      float64  `json:"score"`
	Mechanism  bool     `json:"mechanism_match"`
	OnPath     bool     `json:"on_dependency_path"`
	Authorship string   `json:"authorship"`
	Reasons    []string `json:"reasons"`
}

// Ruled is a change that was considered and excluded, with the reason.
type Ruled struct {
	ChangeID string `json:"change_id"`
	Source   string `json:"source"`
	Object   string `json:"object"`
	Reason   string `json:"reason"`
}

// SourceSearched lists every change source and what it returned (statement K).
type SourceSearched struct {
	Source   string `json:"source"`
	Events   int    `json:"events"`
	Relevant int    `json:"relevant"`
}

// AlertGroup folds an alert storm into one incident (statement O).
type AlertGroup struct {
	Services      []string `json:"services"`
	WithinSeconds int      `json:"within_seconds"`
	Incidents     int      `json:"incidents"`
	Note          string   `json:"note"`
}

// Recommendation is the next step, already classified for the safety chain.
type Recommendation struct {
	Action   string `json:"action"`
	Autonomy string `json:"required_autonomy"`
	Verdict  string `json:"verdict"`
	Reason   string `json:"reason"`
}

// Analysis is the full Part II result for one scenario.
type Analysis struct {
	Scenario       Summary          `json:"scenario"`
	Observation    Observation      `json:"observation"`
	Classes        []Class          `json:"failure_classes"`
	Mechanism      string           `json:"mechanism"`
	MechanismNote  string           `json:"mechanism_note"`
	Caller         string           `json:"caller"`
	Callee         string           `json:"callee,omitempty"`
	ProxyStats     map[string]any   `json:"proxy_stats"`
	Spans          SpanEvidence     `json:"spans"`
	Candidates     []Candidate      `json:"candidates"`
	RuledOut       []Ruled          `json:"ruled_out"`
	Sources        []SourceSearched `json:"sources_searched"`
	Gaps           []string         `json:"gaps"`
	Verdict        string           `json:"verdict"`
	Summary        string           `json:"summary"`
	Discriminator  string           `json:"discriminator,omitempty"`
	Question       string           `json:"question,omitempty"`
	Grouping       *AlertGroup      `json:"grouping,omitempty"`
	Recommendation *Recommendation  `json:"recommendation,omitempty"`
	LatentRisks    []Candidate      `json:"latent_risks,omitempty"`
	Severity       string           `json:"severity"`
	SeverityReason string           `json:"severity_reason"`
	Evidence       []string         `json:"evidence_ids"`
	DecidedBy      string           `json:"decided_by"`
}

func mechanismOf(reporter, flag, code string) (string, string) {
	switch {
	case flag == "UO":
		return MechPoolOverflow, "the caller's own sidecar rejected the call: connection-pool breaker toward the callee (client-side, per caller pod)"
	case flag == "UH":
		return MechNoHealthy, "no healthy upstream: the caller's outlier detection ejected every endpoint"
	case flag == "UF":
		return MechConnectFailure, "upstream connection failure"
	case flag == "URX":
		return MechRetryExhausted, "retry attempts exhausted (the retry policy, not the first failure)"
	case flag == "UT" || code == "504":
		return MechDeadline, "request deadline exceeded (504, flag UT)"
	case flag == "RL" || code == "429":
		return MechRateLimited, "shed by the mesh's local rate limit (429, flag RL); a real user failure, reported as shed rate"
	case flag == "-" || flag == "":
		return MechUpstreamApp, "no proxy flag: the response came from the application itself"
	}
	return MechNone, "unrecognised flag " + flag
}

// calleeOf reads the callee from a series (destination_service, or the Envoy cluster name).
func calleeOf(l domain.Labels) string {
	if v := l["destination_service"]; v != "" {
		return v
	}
	if c := l["cluster"]; c != "" {
		parts := strings.Split(c, "|")
		host := parts[len(parts)-1]
		return strings.SplitN(host, ".", 2)[0]
	}
	return ""
}

func token(svc string) string { return strings.TrimSuffix(svc, "-service") }

// Analyze runs Observe, classifies the failures, ranks the changes and decides.
func Analyze(s *Scenario, cfg Config) Analysis {
	o := Observe(s, cfg)
	a := Analysis{Scenario: s.Summarize(), Observation: o, Caller: cfg.Service, DecidedBy: "code (deterministic, mechanism-first)",
		ProxyStats: map[string]any{}}
	n := s.Points
	from := n - 60
	if o.Onset != nil && o.OnsetIndex < from {
		from = o.OnsetIndex
	}

	// 1. Classify every 5xx/429 series by reporter x response_flags (R10).
	for _, ser := range s.Series {
		if ser.Name != "istio_requests_total" || ser.Labels["pod"] != "" || ser.Labels["route"] != "" {
			continue
		}
		code := ser.Labels["response_code"]
		if !(strings.HasPrefix(code, "5") || code == "429") {
			continue
		}
		in := Increase(ser, false)
		f, _ := in.Sum(from, n)
		baseSum, _ := in.Sum(0, n-61)
		baseHr := baseSum / (float64(n-61) / 60)
		hours := float64(n-from) / 60
		if f < minFailuresForMechanism || f < baseHr*hours*baselineMultiplierForHot {
			continue // quiet, or at its normal background rate
		}
		mech, meaning := mechanismOf(ser.Labels["reporter"], ser.Labels["response_flags"], code)
		a.Classes = append(a.Classes, Class{SeriesID: ser.Labels[SeriesIDLabel], Reporter: ser.Labels["reporter"], Flag: ser.Labels["response_flags"],
			Code: code, Caller: ser.Labels["source_workload"], Callee: calleeOf(ser.Labels), Failures: f, BaselineHr: round(baseHr, 1),
			Mechanism: mech, Meaning: meaning})
	}
	sort.Slice(a.Classes, func(i, j int) bool { return a.Classes[i].Failures > a.Classes[j].Failures })

	// 2. The dominant mechanism. '-' only counts as an upstream application error when
	// both reporters agree; otherwise it stays unclassified.
	a.Mechanism = MechNone
	byMech := map[string]float64{}
	destAgrees := map[string]bool{}
	for _, c := range a.Classes {
		if c.Reporter == "destination" && c.Callee != cfg.Service {
			destAgrees[c.Callee] = true
		}
	}
	for _, c := range a.Classes {
		if c.Reporter != "source" {
			continue
		}
		m := c.Mechanism
		if m == MechUpstreamApp && !destAgrees[c.Callee] {
			m = MechNone
		}
		byMech[m] += c.Failures
		if a.Callee == "" || byMech[m] >= byMech[a.Mechanism] {
			a.Callee = c.Callee
		}
		if byMech[m] >= byMech[a.Mechanism] {
			a.Mechanism = m
		}
	}
	if a.Mechanism == MechNone && !o.Availability.Pages && o.Latency.Pages {
		a.Mechanism = MechLatency
	}
	if a.Callee == "" && a.Mechanism != MechNone {
		// no failing dependency series: the constrained callee is the cluster the proxy stats watch
		for _, ser := range s.Series {
			if strings.HasPrefix(ser.Name, "envoy_cluster_") {
				if c := calleeOf(ser.Labels); c != "" {
					a.Callee = c
					break
				}
			}
		}
	}

	// 3. Envoy cluster stats corroborate (or are missing: a gap, never a guess).
	stats := map[string]string{"envoy_cluster_upstream_rq_pending_overflow": "503s from the pending-request breaker (counts the UO responses)",
		"envoy_cluster_upstream_cx_overflow":               "connection-limit overflow (fires first and only queues)",
		"envoy_cluster_outlier_detection_ejections_active": "endpoints currently ejected"}
	for name, meaning := range stats {
		sel := s.selectSeries(name, map[string]string{}, strings.Contains(name, "ejections_active"))
		if sel.empty() {
			a.Gaps = append(a.Gaps, fmt.Sprintf("proxy stat %s is not exported (proxyStatsMatcher); classification relies on response_flags", name))
			continue
		}
		v, _ := sel.sum(from, n)
		a.ProxyStats[name] = map[string]any{"value": v, "meaning": meaning, "series_ids": sel.ids}
		if v > 0 {
			a.Evidence = append(a.Evidence, sel.ids...)
		}
	}
	for _, c := range a.Classes {
		a.Evidence = append(a.Evidence, c.SeriesID)
	}

	// 4. Spans: failing CLIENT spans and orphan CLIENT spans (R9).
	a.Spans = spanEvidence(s)
	if a.Spans.Total == 0 {
		a.Gaps = append(a.Gaps, "no traces in the window (sampled out): the caller/callee split cannot be confirmed from spans")
	}

	// 5. Rank the changes by mechanism, then path, then recency.
	ref := s.End()
	if o.Onset != nil {
		ref = *o.Onset
	}
	rankChanges(s, &a, ref)

	// 6. Decide.
	decide(s, &a, cfg)
	a.Evidence = dedupe(a.Evidence)
	return a
}

func spanEvidence(s *Scenario) SpanEvidence {
	ev := SpanEvidence{Total: len(s.Spans), FlagsOnClient: map[string]int{}}
	servers := map[string]bool{} // traceID|service of SERVER spans
	for _, sp := range s.Spans {
		if sp.Kind == "SERVER" {
			servers[sp.TraceID+"|"+sp.Service] = true
		}
	}
	for _, sp := range s.Spans {
		if sp.Kind != "CLIENT" || sp.StatusCode < 500 {
			continue
		}
		ev.ClientFailures++
		ev.FlagsOnClient[sp.Attributes["response_flags"]]++
		callee := sp.Attributes["server.address"]
		if callee != "" && !servers[sp.TraceID+"|"+callee] {
			ev.OrphanClient = append(ev.OrphanClient, sp.ID)
		}
	}
	switch {
	case ev.Total == 0:
		ev.Note = "no spans available"
	case len(ev.OrphanClient) > 0:
		ev.Note = fmt.Sprintf("%d failing CLIENT spans have no matching SERVER span: the call was rejected before it reached the callee", len(ev.OrphanClient))
	case ev.ClientFailures > 0:
		ev.Note = "failing CLIENT spans have a matching SERVER span: the callee received the call and failed it"
	default:
		ev.Note = "no failing CLIENT spans"
	}
	return ev
}

func authorship(c domain.ChangeEvent) string {
	who := c.Author
	if who == "" {
		who = "unknown"
	}
	out := fmt.Sprintf("author %s (%s)", who, c.ActorKind)
	if c.MergedBy != "" && c.MergedBy != c.Author {
		out += ", merged by " + c.MergedBy
	}
	return out
}

func liveAt(c domain.ChangeEvent) time.Time {
	t, _ := c.LiveAt()
	return t
}

func isRevert(c domain.ChangeEvent, all []domain.ChangeEvent) bool {
	if strings.HasPrefix(strings.ToLower(c.Message), "revert") {
		return true
	}
	for _, o := range all {
		if o.ID != c.ID && o.ObjectName == c.ObjectName && o.Field == c.Field && o.Field != "" &&
			o.PreviousValue == c.CurrentValue && o.CurrentValue == c.PreviousValue && liveAt(o).Before(liveAt(c)) {
			return true
		}
	}
	return false
}

func mechanismMatches(mech string, c domain.ChangeEvent) bool {
	mesh := c.ObjectKind == "DestinationRule" || c.ObjectKind == "VirtualService"
	switch mech {
	case MechPoolOverflow:
		return mesh && strings.Contains(c.Field, "connectionPool")
	case MechNoHealthy:
		return mesh && strings.Contains(c.Field, "outlierDetection")
	case MechUpstreamApp, MechDeadline:
		return !mesh && c.Verb != "get"
	case MechLatency:
		// queueing (a tighter pool) or fewer endpoints (ejection) slow requests before any 503
		return mesh && (strings.Contains(c.Field, "connectionPool") || strings.Contains(c.Field, "outlierDetection"))
	}
	return false
}

// breakerOf names the Envoy overflow counter of the circuit breaker each connectionPool
// field sets. weight: the pending/active breakers answer the UO 503s themselves; the
// connection breaker fires first and only queues, so it is weaker evidence.
var breakerOf = []struct {
	field, counter string
	weight         float64
}{
	{"http1MaxPendingRequests", "envoy_cluster_upstream_rq_pending_overflow", 1},
	{"http2MaxRequests", "envoy_cluster_upstream_rq_active_overflow", 1},
	{"maxConnections", "envoy_cluster_upstream_cx_overflow", 0.5},
}

// trippedBreaker says whether the breaker a change sets measurably overflowed in the window,
// so a commit that touches several limits at once is attributed to the one that tripped, by
// measurement and never by the order the change records arrived in.
func trippedBreaker(s *Scenario, field string) (counter string, rose float64, weight float64) {
	for _, b := range breakerOf {
		if strings.HasSuffix(field, b.field) {
			sel := s.selectSeries(b.counter, map[string]string{}, false)
			if sel.empty() {
				return b.counter, 0, 0
			}
			v, _ := sel.sum(0, s.Points)
			if v > 0 {
				return b.counter, v, b.weight
			}
			return b.counter, 0, 0
		}
	}
	return "", 0, 0
}

// raisesLimit reports a numeric connectionPool change that kept or raised the limit. Only a
// decrease can produce an overflow or queueing (as latentRisks and Part I attribution assume).
func raisesLimit(c domain.ChangeEvent) bool {
	if !strings.Contains(c.Field, "connectionPool") {
		return false
	}
	var p, q float64
	if _, err := fmt.Sscan(c.PreviousValue, &p); err != nil {
		return false
	}
	if _, err := fmt.Sscan(c.CurrentValue, &q); err != nil {
		return false
	}
	return q >= p
}

// failureCodes names the status codes the callee answered itself, e.g. "500" or "500/503".
func failureCodes(a *Analysis) string {
	seen := map[string]bool{}
	var out []string
	for _, c := range a.Classes {
		if c.Mechanism == MechUpstreamApp && c.Code != "" && !seen[c.Code] {
			seen[c.Code] = true
			out = append(out, c.Code)
		}
	}
	sort.Strings(out)
	if len(out) == 0 {
		return "5xx"
	}
	return strings.Join(out, "/")
}

func rankChanges(s *Scenario, a *Analysis, ref time.Time) {
	callee := a.Callee
	counts := map[string]*SourceSearched{}
	for _, src := range []string{"git", "gitops", "k8s_audit", "feature_flag"} {
		counts[src] = &SourceSearched{Source: src}
	}
	onPath := func(name string) bool {
		if name == "" {
			return false
		}
		if callee != "" && strings.Contains(name, token(callee)) {
			return true
		}
		return false
	}
	for _, c := range s.Changes {
		src := string(c.Source)
		if counts[src] == nil {
			counts[src] = &SourceSearched{Source: src}
		}
		counts[src].Events++
		obj := c.ObjectKind + "/" + c.ObjectName
		rule := func(reason string) {
			a.RuledOut = append(a.RuledOut, Ruled{ChangeID: c.ID, Source: src, Object: obj, Reason: reason})
		}
		live := liveAt(c)
		switch {
		case c.CommitSHA == "unknown" || strings.Contains(c.Path, "history rewritten"):
			a.Gaps = append(a.Gaps, fmt.Sprintf("%s: Git history rewritten at %s (force-push); the change's object, field and values are unavailable", c.ID, live.Format(time.RFC3339)))
			continue
		case strings.Contains(c.Author, "cha-bagan-ops"):
			rule("made by this platform's own identity (a remediation it applied), not a cause")
			continue
		case c.Verb == "get" || c.Verb == "list" || c.Verb == "watch":
			rule(fmt.Sprintf("read-only %s by %s: changes nothing", c.Verb, c.Author))
			continue
		case c.Source == domain.ChangeSourceGitOps && c.Field == "":
			if onPath(c.ObjectName) || c.ObjectName == token(a.Caller) || strings.Contains(c.ObjectName, token(a.Caller)) {
				if a.Mechanism == MechPoolOverflow {
					rule("sync of an application on the path, but the failures carry UO at the caller's sidecar: an application regression would show 503 at both reporters")
					continue
				}
			} else {
				rule("sync of application " + c.ObjectName + ", which is not on the failing dependency path")
				continue
			}
		}
		if isRevert(c, s.Changes) {
			rule("a revert (remediation), not a cause")
			continue
		}
		if !onPath(c.ObjectName) {
			reason := c.ObjectName + " is not on the failing path (" + a.Caller + " -> " + callee + ")"
			if callee != "" && strings.Contains(c.ObjectName, "fx-rates") {
				reason += "; a look-alike service name is not the constrained callee"
			}
			if callee == "" {
				reason = "no failing dependency path was measured"
			}
			rule(reason)
			continue
		}
		if live.After(ref.Add(2 * time.Minute)) {
			rule(fmt.Sprintf("went live at %s, after the failure began at %s", live.Format("15:04"), ref.Format("15:04")))
			continue
		}
		counts[src].Relevant++
		mm := mechanismMatches(a.Mechanism, c)
		if !mm && a.Mechanism != MechNone {
			rule(fmt.Sprintf("on the path, but a change to %s cannot produce %s", nonEmpty(c.Field, c.ObjectKind), a.Mechanism))
			continue
		}
		if (a.Mechanism == MechPoolOverflow || a.Mechanism == MechLatency) && raisesLimit(c) {
			// More capacity cannot overflow or queue; reverting it would cut capacity mid-incident.
			rule(fmt.Sprintf("%s went %s -> %s: not a decrease, so it cannot cause an overflow", c.Field, c.PreviousValue, c.CurrentValue))
			continue
		}
		age := ref.Sub(live)
		score := 2.0
		reasons := []string{"on the dependency path " + a.Caller + " -> " + callee}
		if mm {
			score += 4
			reasons = append([]string{"mechanism: " + a.Mechanism + " is produced by a change to " + nonEmpty(c.Field, c.ObjectKind)}, reasons...)
		}
		if a.Mechanism == MechPoolOverflow || a.Mechanism == MechLatency {
			if counter, rose, w := trippedBreaker(s, c.Field); w > 0 {
				score += w
				reasons = append(reasons, fmt.Sprintf("measured: %s rose by %.0f, the breaker this field sets tripped", counter, rose))
			}
		}
		score += 1 / (1 + age.Hours()) // recency only breaks ties
		reasons = append(reasons, fmt.Sprintf("live %s before the onset (recency only breaks ties)", age.Round(time.Minute)))
		if c.Source != domain.ChangeSourceGit {
			reasons = append(reasons, "found outside Git, in the "+src+" source")
		}
		a.Candidates = append(a.Candidates, Candidate{ChangeID: c.ID, Source: src, Object: obj, Field: c.Field, From: c.PreviousValue,
			To: c.CurrentValue, At: live.Format(time.RFC3339), Score: round(score, 3), Mechanism: mm, OnPath: true,
			Authorship: authorship(c), Reasons: reasons})
	}
	// Equal scores are ordered by content, never by the order the change records arrived in.
	sort.SliceStable(a.Candidates, func(i, j int) bool {
		x, y := a.Candidates[i], a.Candidates[j]
		if x.Score != y.Score {
			return x.Score > y.Score
		}
		if x.At != y.At {
			return x.At > y.At
		}
		if x.Object != y.Object {
			return x.Object < y.Object
		}
		return x.Field < y.Field
	})
	for _, src := range []string{"git", "gitops", "k8s_audit", "feature_flag"} {
		a.Sources = append(a.Sources, *counts[src])
	}
}

// describe says what a change did, for any of the four sources.
func describe(c Candidate) string {
	switch {
	case c.Field != "" && (c.From != "" || c.To != ""):
		return fmt.Sprintf("%s %s %s -> %s", c.Object, c.Field, nonEmpty(c.From, "?"), nonEmpty(c.To, "?"))
	case c.Field != "":
		return c.Object + " " + c.Field + " changed"
	default:
		return c.Object + " modified"
	}
}

func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func decide(s *Scenario, a *Analysis, cfg Config) {
	o := a.Observation
	// Severity from measured impact.
	switch {
	case o.Availability.Pages:
		a.Severity, a.SeverityReason = "SEV-1", fmt.Sprintf("availability tier %d fires on both windows", o.Availability.FiringTier)
	case o.Latency.Pages:
		a.Severity, a.SeverityReason = "SEV-2", fmt.Sprintf("latency tier %d fires on %s only; availability is inside its objective", o.Latency.FiringTier, cfg.LatencyRoute)
	default:
		a.Severity, a.SeverityReason = "SEV-3", "no tier fires"
		for _, m := range o.Merchants {
			if m.Alert {
				a.Severity, a.SeverityReason = "SEV-2", "merchant "+m.Merchant+" failing inside a healthy aggregate"
			}
		}
	}

	// Alert storm: many services alerting within a minute fold into one incident.
	if g := alertGroup(s); g != nil {
		a.Grouping = g
	}

	// Metastable: the cause was reverted and synced, the mechanism stopped, the symptom did not.
	if rev, ok := revertAfterOnset(s, a); ok {
		pend := s.selectSeries("envoy_cluster_upstream_rq_pending_overflow", map[string]string{}, false)
		uo := s.selectSeries("istio_requests_total", map[string]string{"reporter": "source", "response_flags": "UO"}, false)
		plain := s.selectSeries("istio_requests_total", map[string]string{"reporter": "source", "response_code": "5xx", "response_flags": "-"}, false)
		idx := int(rev.Sub(s.Start) / s.Step)
		after := idx + 2
		pv, _ := pend.sum(after, s.Points)
		uv, _ := uo.sum(after, s.Points)
		sv, _ := plain.sum(after, s.Points)
		if pv+uv == 0 && sv > 0 {
			a.Verdict = VerdictMetastable
			a.Summary = fmt.Sprintf("Cause removed, symptom persists: the revert went live at %s and the overflow counters fell to 0, but %.0f plain 503s followed (retries keep %s saturated). A metastable retry storm: another revert or a loop would not help.",
				rev.Format("15:04"), sv, a.Callee)
			a.Recommendation = &Recommendation{Action: "shed load: lower the retry budget on " + a.Caller + " -> " + a.Callee + " and rate-limit new work until the queue drains",
				Autonomy: "L2", Verdict: "HOLD", Reason: "not idempotent in effect and user-visible; held for a named human; the agent does not loop"}
			a.Discriminator = "pending-overflow 0 after the revert (cause removed) while 503 at both reporters continue (symptom persists)"
			a.Evidence = append(a.Evidence, pend.ids...)
			a.Evidence = append(a.Evidence, plain.ids...)
			return
		}
	}

	switch {
	case a.Mechanism == MechLatency:
		a.Verdict = VerdictLatencyOnly
		a.Summary = fmt.Sprintf("Gray failure: the latency SLI fires on %s while availability does not; the blast radius is that route only, and nothing is paged on availability.", cfg.LatencyRoute)
		if len(a.Candidates) > 0 && a.Candidates[0].Mechanism {
			a.Summary += " Most likely change: " + describe(a.Candidates[0]) + " (" + a.Candidates[0].Authorship + ")."
			a.Evidence = append(a.Evidence, a.Candidates[0].ChangeID)
		} else {
			a.Summary += " No change event on the path explains it: slow upstream pods with green probes are the working hypothesis (asked, not asserted)."
			a.Question = "Are some " + nonEmpty(a.Callee, "upstream") + " pods slow while their probes stay green?"
		}
		return
	case a.Mechanism == MechNone && !o.Availability.Pages:
		a.Verdict = VerdictNoActiveBurn
		a.Summary = "No SLO tier fires on the aggregate: nothing platform-wide is burning."
		for _, m := range o.Merchants {
			if m.Alert {
				a.Summary += " Merchant " + m.Merchant + " fails inside that healthy aggregate: " + m.Reason + "."
			}
		}
		a.LatentRisks = latentRisks(s)
		if len(a.LatentRisks) > 0 {
			a.Summary += " Latent risk: " + describe(a.LatentRisks[0]) + "; a limit like this binds only at peak traffic, so it is ranked by mechanism, not recency."
		}
		return
	case a.Mechanism == MechUpstreamApp && len(a.Candidates) == 0:
		a.Verdict = VerdictOutsideMesh
		a.Summary = fmt.Sprintf("Cause outside the mesh: genuine %ss at both reporters, no overflow and no ejection, so the mesh configuration is exonerated. Upstream dependency named: %s. No change in any of the four sources explains it.", failureCodes(a), a.Callee)
		a.Discriminator = "flag '-' at reporter=source and reporter=destination (the callee answered 5xx itself) vs UO only at the caller for a pool breaker"
		a.Question = "Is " + a.Callee + "'s own dependency (for example its database pool) saturated?"
		return
	}
	if len(a.Candidates) == 0 || !a.Candidates[0].Mechanism {
		a.Verdict = VerdictInsufficient
		a.Summary = "Insufficient evidence: the mechanism is " + a.Mechanism + " toward " + nonEmpty(a.Callee, "an upstream") + ", but no change that can produce it is visible."
		if len(a.Gaps) > 0 {
			a.Summary += " Missing: " + strings.Join(a.Gaps, "; ")
		}
		a.Question = "Which change touched " + nonEmpty(a.Callee, "the upstream") + "'s traffic policy around the onset? The record is incomplete."
		return
	}
	top := a.Candidates[0]
	a.Verdict = VerdictAttributed
	a.Summary = fmt.Sprintf("%s (%s, %s) explains %s toward %s.", describe(top), top.Source, top.Authorship, a.Mechanism, a.Callee)
	if len(a.Candidates) > 1 {
		a.Summary += fmt.Sprintf(" %d candidates ranked; the first wins on mechanism, not recency.", len(a.Candidates))
	}
	switch a.Mechanism {
	case MechPoolOverflow:
		a.Discriminator = "UO at reporter=source (the caller's sidecar) names the connection-pool breaker; an application regression would show 503 at both reporters with flag '-'"
	case MechUpstreamApp:
		a.Discriminator = "503 at both reporters with flag '-': the callee failed the call itself, so a mesh traffic-policy change cannot be the cause"
	}
	if a.Grouping != nil {
		a.Summary += fmt.Sprintf(" %d services alerted within %ds: one incident, one upstream cause.", len(a.Grouping.Services), a.Grouping.WithinSeconds)
	}
	a.Evidence = append(a.Evidence, top.ChangeID)
}

func revertAfterOnset(s *Scenario, a *Analysis) (time.Time, bool) {
	for _, c := range s.Changes {
		if isRevert(c, s.Changes) && c.Source == domain.ChangeSourceGit {
			t := liveAt(c)
			// the revert counts once a GitOps sync confirms it
			for _, g := range s.Changes {
				if g.Source == domain.ChangeSourceGitOps && !liveAt(g).Before(t) && liveAt(g).Sub(t) <= 10*time.Minute {
					return liveAt(g), true
				}
			}
		}
	}
	return time.Time{}, false
}

func latentRisks(s *Scenario) []Candidate {
	var out []Candidate
	for _, c := range s.Changes {
		if !strings.Contains(c.Field, "connectionPool") || c.PreviousValue == "" || c.CurrentValue == "" {
			continue
		}
		var p, q float64
		if _, err := fmt.Sscan(c.PreviousValue, &p); err != nil {
			continue
		}
		if _, err := fmt.Sscan(c.CurrentValue, &q); err != nil || q >= p {
			continue
		}
		out = append(out, Candidate{ChangeID: c.ID, Source: string(c.Source), Object: c.ObjectKind + "/" + c.ObjectName, Field: c.Field,
			From: c.PreviousValue, To: c.CurrentValue, At: liveAt(c).Format(time.RFC3339), Mechanism: true, Authorship: authorship(c),
			Reasons: []string{fmt.Sprintf("capacity lowered to %.0f%% of its previous value", q/p*100)}})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At > out[j].At })
	return out
}

func alertGroup(s *Scenario) *AlertGroup {
	first := map[string]time.Time{}
	for _, l := range s.Logs {
		if !strings.Contains(strings.ToUpper(l.Message), "ALERT") || !strings.Contains(strings.ToLower(l.Message), "firing") {
			continue
		}
		if t, ok := first[l.Service]; !ok || l.At.Before(t) {
			first[l.Service] = l.At
		}
	}
	if len(first) < 5 {
		return nil
	}
	var svcs []string
	var lo, hi time.Time
	for svc, t := range first {
		svcs = append(svcs, svc)
		if lo.IsZero() || t.Before(lo) {
			lo = t
		}
		if t.After(hi) {
			hi = t
		}
	}
	sort.Strings(svcs)
	return &AlertGroup{Services: svcs, WithinSeconds: int(hi.Sub(lo).Seconds()), Incidents: 1,
		Note: "alerts are symptoms grouped under one incident; paging each service would page " + fmt.Sprint(len(svcs)) + " teams for one cause"}
}

func dedupe(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if x != "" && !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}
