// Package attribution names the control-plane object, field and change that caused a
// fault, or declines to (R2). The AI reads the unstructured proxy logs into a failure
// mode; this package then corroborates that reading with a metric series, a trace span
// and a configuration change, by mechanism, never by service-name similarity. When the
// evidence does not support one object, field and value, it declines and says what is
// missing.
package attribution

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"chabagan/internal/core/agent"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/evidence"
)

// LookbackWindow is how far before the first failure a change may have gone live.
const LookbackWindow = 30 * time.Minute

// fieldCounters maps a connection-pool field to the Envoy counter its exhaustion raises.
var fieldCounters = map[string]string{
	"maxConnections":          "envoy_cluster_upstream_cx_overflow",
	"http1MaxPendingRequests": "envoy_cluster_upstream_rq_pending_overflow",
	"http2MaxRequests":        "envoy_cluster_upstream_rq_active_overflow",
}

// Cause is a confirmed attribution. The JSON shape keeps the keys the operator console
// reads (changes, evidence, adapter) and adds the rest of R2.
type Cause struct {
	Object               string               `json:"object"` // Kind/name
	Changes              []domain.ChangeEvent `json:"changes"`
	Evidence             []string             `json:"evidence"`
	EvidenceRefs         []domain.EvidenceRef `json:"evidence_refs"`
	DistinguishingMetric string               `json:"distinguishing_metric"`
	LeadingIndicator     string               `json:"leading_indicator,omitempty"`
	FailureMode          agent.FailureMode    `json:"failure_mode"`
	FailingCaller        string               `json:"failing_caller"`
	ConstrainedCallee    string               `json:"constrained_callee"`
	RuledOut             []string             `json:"ruled_out"`
	SourcesSearched      []string             `json:"sources_searched"`
	Unknowns             []string             `json:"unknowns"`
	Adapter              string               `json:"adapter"`
	DecidedBy            string               `json:"decided_by"`
	Correction           *Correction          `json:"correction,omitempty"`
}

// Decline is the platform's refusal to attribute, with what is missing.
type Decline struct {
	Reason          string   `json:"reason"`
	Missing         []string `json:"missing"`
	Question        string   `json:"question"`
	CorrelatedWith  []string `json:"correlated_with,omitempty"`
	SourcesSearched []string `json:"sources_searched"`
	Adapter         string   `json:"adapter"`
}

// Correction is an operator's correction of a suggested cause (stored and reused, R14).
type Correction struct {
	Object string `json:"object"`
	Field  string `json:"field"`
	Note   string `json:"note"`
	By     string `json:"by"`
}

// Result is either a Cause or a Decline.
type Result struct {
	Cause   *Cause   `json:"cause,omitempty"`
	Decline *Decline `json:"decline,omitempty"`
}

// Attribute corroborates the AI's log reading against the bundle.
func Attribute(b evidence.Bundle, reading agent.LogReading) Result {
	sources := sourcesSearched(b)
	decline := func(reason string, missing []string, question string) Result {
		return Result{Decline: &Decline{Reason: reason, Missing: missing, Question: question, SourcesSearched: sources,
			Adapter: reading.Adapter, CorrelatedWith: correlatedChanges(b)}}
	}
	r := reading.Reading
	if reading.NeedsReview {
		return decline("the log reading needs human review: "+strings.Join(reading.ReviewReasons, "; "),
			[]string{"an unambiguous failure-mode reading of the proxy logs"},
			"Which failure mode do the proxy logs show (pool overflow, ejection, timeout or a genuine upstream error)?")
	}
	if r.FailureMode != agent.ModePoolOverflow || r.ConstrainedCallee == "" {
		return decline(fmt.Sprintf("failure mode %q is not one a configuration change in the change sources explains", r.FailureMode),
			[]string{"a connection-pool overflow (flag UO) reported by the caller's sidecar"},
			"Is there a change outside the mesh configuration (database pool, feature flag, deployment) to review?")
	}
	cited := map[string]bool{}
	for _, id := range r.EvidenceIDs {
		cited[id] = true
	}
	var missing []string
	for _, log := range b.Logs {
		if !cited[log.ID] || log.TraceID == "" || log.UpstreamCluster == "" || log.Reporter != "source" ||
			log.ResponseFlags != "UO" || log.Service != r.FailingCaller {
			continue
		}
		at, err := time.Parse(time.RFC3339, log.Timestamp)
		if err != nil {
			continue
		}
		callee := evidence.UpstreamName(log.UpstreamCluster)
		metricID, counter := "", ""
		for _, name := range []string{"envoy_cluster_upstream_rq_pending_overflow", "envoy_cluster_upstream_cx_overflow"} {
			for _, m := range b.Metrics {
				if m.Name == name && m.Value > 0 && m.Labels["cluster"] == log.UpstreamCluster && m.Labels["reporter"] != "destination" {
					metricID, counter = m.ID, name
					break
				}
			}
			if metricID != "" {
				break
			}
		}
		spanID := ""
		for _, sp := range b.Spans {
			if sp.TraceID == log.TraceID && sp.Service == log.Service && sp.Attributes["upstream_cluster"] == log.UpstreamCluster &&
				sp.Attributes["response_flags"] == "UO" {
				spanID = sp.ID
				break
			}
		}
		if metricID == "" {
			missing = append(missing, "an overflow counter for cluster "+log.UpstreamCluster)
		}
		if spanID == "" {
			missing = append(missing, "a CLIENT span with flag UO in trace "+log.TraceID)
		}
		if metricID == "" || spanID == "" {
			continue
		}
		changes, ruled := candidateChanges(b, callee, at)
		if changes == nil {
			missing = append(missing, "one commit to rank first: two competing pool changes on DestinationRule/"+callee)
			continue
		}
		if len(changes) == 0 {
			missing = append(missing, fmt.Sprintf("a connection-pool decrease on DestinationRule/%s live within %s before %s",
				callee, LookbackWindow, at.UTC().Format(time.RFC3339)))
			continue
		}
		cause := &Cause{
			Object: changes[0].ObjectKind + "/" + changes[0].ObjectName, Changes: changes,
			Evidence: []string{log.ID, metricID, spanID},
			EvidenceRefs: []domain.EvidenceRef{
				{ID: metricID, Kind: "metric", Note: counter},
				{ID: log.ID, Kind: "log", Note: "caller sidecar, flag UO"},
				{ID: spanID, Kind: "span", Note: "CLIENT span rejected by the caller's sidecar"},
				{ID: changes[0].ID, Kind: "revision", Note: "commit " + changes[0].CommitSHA},
			},
			DistinguishingMetric: counter, FailureMode: r.FailureMode, FailingCaller: r.FailingCaller, ConstrainedCallee: callee,
			SourcesSearched: sources, Adapter: reading.Adapter, DecidedBy: reading.DecidedBy, Unknowns: r.Unknowns,
		}
		if counter == "envoy_cluster_upstream_rq_pending_overflow" {
			if v, _ := b.Metric("envoy_cluster_upstream_cx_overflow", map[string]string{"cluster": log.UpstreamCluster}); v > 0 {
				cause.LeadingIndicator = "envoy_cluster_upstream_cx_overflow"
			}
		}
		cause.RuledOut = append(ruledOut(b, r.FailingCaller, callee), ruled...)
		return Result{Cause: cause}
	}
	if len(missing) == 0 {
		missing = []string{"a caller-side log line with flag UO that the reading cites"}
	}
	return decline("the evidence does not support one object, field and value", dedupe(missing),
		"Which change should be reviewed? No single connection-pool change is corroborated by a metric, a log and a span.")
}

// candidateChanges returns the connection-pool decreases on the callee's DestinationRule
// that went live inside the lookback window before at. Every candidate must come from
// one commit on one path; two competing commits are not resolved automatically (nil).
// It also returns the changes it ruled out, with the reason.
func candidateChanges(b evidence.Bundle, callee string, at time.Time) ([]domain.ChangeEvent, []string) {
	var out []domain.ChangeEvent
	var ruled []string
	seen := map[string]bool{}
	for _, c := range b.Changes {
		if c.ObjectKind != "DestinationRule" || c.ObjectName != callee {
			continue
		}
		live, ok := c.LiveAt()
		prev, perr := strconv.Atoi(c.PreviousValue)
		next, nerr := strconv.Atoi(c.CurrentValue)
		field := c.Field[strings.LastIndexByte(c.Field, '.')+1:]
		switch {
		case !ok:
			ruled = append(ruled, c.ID+": no commit, merge or sync time recorded")
			continue
		case !strings.HasPrefix(c.Field, "trafficPolicy.connectionPool.") || fieldCounters[field] == "":
			ruled = append(ruled, c.ID+": "+c.Field+" is not a connection-pool limit")
			continue
		case perr != nil || nerr != nil || next >= prev:
			ruled = append(ruled, fmt.Sprintf("%s: %s %s -> %s is not a decrease, so it cannot cause an overflow", c.ID, field, c.PreviousValue, c.CurrentValue))
			continue
		case at.Sub(live) < 0 || at.Sub(live) > LookbackWindow:
			ruled = append(ruled, fmt.Sprintf("%s: went live %s before the first failure, outside the %s lookback", c.ID, at.Sub(live).Round(time.Minute), LookbackWindow))
			continue
		}
		if seen[c.Field] || len(out) > 0 && (c.CommitSHA != out[0].CommitSHA || c.Path != out[0].Path) {
			return nil, ruled
		}
		seen[c.Field] = true
		out = append(out, c)
	}
	if out == nil {
		return []domain.ChangeEvent{}, ruled
	}
	return out, ruled
}

// ruledOut lists the alternatives the evidence excludes.
func ruledOut(b evidence.Bundle, caller, callee string) []string {
	var out []string
	if ready, ids := b.Metric("kube_deployment_status_replicas_ready", map[string]string{"deployment": callee}); len(ids) > 0 && ready > 0 {
		out = append(out, fmt.Sprintf("%s pod failure: %.0f replicas Ready (%s)", callee, ready, strings.Join(ids, ",")))
	}
	for _, l := range b.Logs {
		if l.Service == callee && l.Reporter == "destination" && (l.ResponseFlags == "-" || l.ResponseFlags == "") {
			out = append(out, fmt.Sprintf("%s returning errors: its own access log %s shows requests served", callee, l.ID))
			break
		}
	}
	timeouts := false
	for _, l := range b.Logs {
		if l.ResponseFlags == "UT" {
			timeouts = true
		}
	}
	if !timeouts {
		out = append(out, "deadline exceeded: no UT (504) flag in the proxy logs")
	}
	out = append(out, fmt.Sprintf("restarting or scaling %s: it is the reporting caller; a 503 with flag UO is its own sidecar refusing the call", caller))
	return out
}

func sourcesSearched(b evidence.Bundle) []string {
	set := map[string]bool{}
	for _, c := range b.Changes {
		src := string(c.Source)
		if src == "" {
			src = string(domain.ChangeSourceGit)
		}
		set[src] = true
	}
	set["metrics"], set["logs"], set["traces"] = true, true, true
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func correlatedChanges(b evidence.Bundle) []string {
	var out []string
	for _, c := range b.Changes {
		out = append(out, fmt.Sprintf("%s %s/%s %s %s -> %s (correlated in time, not corroborated)", c.ID, c.ObjectKind, c.ObjectName, c.Field, c.PreviousValue, c.CurrentValue))
	}
	return out
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
