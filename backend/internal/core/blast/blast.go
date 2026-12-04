// Package blast measures the blast radius of a detected fault and sets its severity
// (R3). Severity comes from measured user-visible impact and the burn rate, never from
// how many error lines a service logged. The set of affected services is never widened
// to services that merely share a namespace, a team or a reverse dependency.
package blast

import (
	"encoding/json"
	"fmt"
	"sort"

	"chabagan/internal/core/detect"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/evidence"
)

// AffectedService is one service in the blast radius, with why it is in it.
type AffectedService struct {
	Service  string `json:"service"`
	Owner    string `json:"owner"`
	EdgePath bool   `json:"edge_path"`
	Role     string `json:"role"` // edge | reporting-caller | constrained-upstream | pod
	Evidence string `json:"evidence"`
}

// AffectedRoute is one route with its user-visible counts.
type AffectedRoute struct {
	Route            string  `json:"route"`
	VisibleRequests  int     `json:"visible_requests"`
	VisibleErrors    int     `json:"visible_errors"`
	VisibleErrorRate float64 `json:"visible_error_rate"`
}

// Amplification is the retry amplification with the counters it came from.
type Amplification struct {
	UpstreamRqTotal  float64  `json:"upstream_rq_total"`
	UpstreamRqRetry  float64  `json:"upstream_rq_retry"`
	FailedAttempts   int      `json:"failed_attempts"`
	FailedRequests   int      `json:"failed_requests"`
	AttemptsPerFail  float64  `json:"attempts_per_failed_request"`
	LoadFactor       float64  `json:"load_amplification"`
	CounterSeriesIDs []string `json:"counter_series_ids,omitempty"`
}

// Radius is the R3 result.
type Radius struct {
	Scope                string                  `json:"scope"` // edge-path | canary | pod | route | internal | none
	Services             []AffectedService       `json:"services"`
	Routes               []AffectedRoute         `json:"routes"`
	Journeys             []string                `json:"journeys"`
	UserVisibleRequests  int                     `json:"user_visible_requests"`
	UserVisibleErrors    int                     `json:"user_visible_errors"`
	UserVisibleErrorRate float64                 `json:"user_visible_error_rate"`
	InternalErrorRate    float64                 `json:"internal_error_rate"`
	Amplification        *Amplification          `json:"amplification,omitempty"`
	IsolatedPod          string                  `json:"isolated_pod,omitempty"`
	CanaryRoute          string                  `json:"canary_route,omitempty"`
	NotAffected          []string                `json:"not_affected"`
	Severity             domain.SeverityDecision `json:"severity"`
}

// Assess computes the blast radius and the severity decision.
func Assess(ind detect.Indicator, routes map[string]detect.Counts, b evidence.Bundle, service string) Radius {
	r := Radius{Scope: "none", UserVisibleRequests: ind.Requests.Visible, UserVisibleErrors: ind.Requests.VisibleErrors,
		UserVisibleErrorRate: ind.VisibleErrorRate, InternalErrorRate: ind.RawErrorRate, NotAffected: []string{}}

	names := make([]string, 0, len(routes))
	for name := range routes {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		c := routes[name]
		r.Routes = append(r.Routes, AffectedRoute{Route: name, VisibleRequests: c.Visible, VisibleErrors: c.VisibleErrors,
			VisibleErrorRate: ratio(float64(c.VisibleErrors), float64(c.Visible))})
		if c.VisibleErrors > 0 {
			r.Journeys = append(r.Journeys, name)
		}
	}

	in := map[string]bool{}
	add := func(svc, role, ev string) {
		if svc == "" || in[svc] {
			return
		}
		in[svc] = true
		edge := false
		for _, s := range b.Services {
			if s.ID == svc {
				edge = s.EdgePath
			}
		}
		r.Services = append(r.Services, AffectedService{Service: svc, Owner: b.Owner(svc), EdgePath: edge, Role: role, Evidence: ev})
	}
	if ind.Requests.VisibleErrors > 0 {
		add("gateway-edge", "edge", "user-visible failures measured at the edge")
		add(service, "reporting-caller", fmt.Sprintf("%d user-visible failures", ind.Requests.VisibleErrors))
	}
	// The constrained upstream comes from the caller's own sidecar logs (cluster label).
	for _, l := range b.Logs {
		if l.Reporter == "source" && l.UpstreamCluster != "" && l.ResponseFlags != "" && l.ResponseFlags != "-" {
			add(evidence.UpstreamName(l.UpstreamCluster), "constrained-upstream", l.ID+" flag "+l.ResponseFlags)
		}
	}

	if ind.RetryAmplification != nil {
		total, tids := b.Metric("envoy_cluster_upstream_rq_total", nil)
		retry, rids := b.Metric("envoy_cluster_upstream_rq_retry", nil)
		amp := ind.RetryAmplification
		r.Amplification = &Amplification{UpstreamRqTotal: total, UpstreamRqRetry: retry,
			FailedAttempts: int(amp.FailedAttemptRate*float64(amp.Attempts) + 0.5), FailedRequests: ind.Requests.VisibleErrors,
			AttemptsPerFail: amp.AttemptsPerFailedRequest, LoadFactor: amp.LoadAmplification, CounterSeriesIDs: append(tids, rids...)}
	}

	if pod := IsolatedPod(b, service); pod != "" && !ind.Pages {
		r.IsolatedPod = pod
		r.Scope = "pod"
		r.Services = []AffectedService{{Service: service, Owner: b.Owner(service), EdgePath: true, Role: "pod",
			Evidence: "only pod " + pod + " is not ready (CrashLoopBackOff); the service is not the cause"}}
	}
	if r.Scope == "none" && ind.CanaryHealth != nil && ind.CanaryHealth.Errors > 0 && !ind.Pages {
		r.Scope = "canary"
		for _, cr := range b.CanaryRoutes {
			r.CanaryRoute = cr.Route + " (" + cr.Subset + ")"
		}
		if r.CanaryRoute == "" {
			r.CanaryRoute = "subset (route not named in the evidence)"
		}
	}
	if r.Scope == "none" && ind.Requests.VisibleErrors > 0 {
		r.Scope = "edge-path"
	}
	for _, s := range b.Services {
		if !in[s.ID] && r.Scope != "pod" {
			r.NotAffected = append(r.NotAffected, s.ID)
		}
	}
	sort.Strings(r.NotAffected)
	r.Severity = Severity(ind, r)
	return r
}

// Severity applies the statement's policy (Section 3).
func Severity(ind detect.Indicator, r Radius) domain.SeverityDecision {
	for _, t := range ind.Tiers {
		if t.Fires {
			return domain.SeverityDecision{Severity: domain.SeveritySEV1, Pages: true, Reason: fmt.Sprintf(
				"tier %d fired: %.1fx over %s and %.1fx over %s, page threshold %.1fx; %d/%d user-visible failures",
				t.Tier, t.Long.Burn, t.Long.Label, t.Short.Burn, t.Short.Label, t.Factor, ind.Requests.VisibleErrors, ind.Requests.Visible)}
		}
	}
	switch r.Scope {
	case "pod":
		return domain.SeverityDecision{Severity: domain.SeveritySEV2, Reason: fmt.Sprintf(
			"no page: crash-loop confined to pod %s; %d of %d user-visible requests failed (%.1fx burn)",
			r.IsolatedPod, ind.Requests.VisibleErrors, ind.Requests.Visible, ind.SingleWindowBurn)}
	case "canary":
		return domain.SeverityDecision{Severity: domain.SeveritySEV2, Reason: fmt.Sprintf(
			"no page: degradation confined to the canary on %s (%d/%d canary requests failed, excluded at the edge); user-visible %.2f%% = %.1fx burn",
			r.CanaryRoute, ind.CanaryHealth.Errors, ind.CanaryHealth.Requests, ind.VisibleErrorRate*100, ind.SingleWindowBurn)}
	}
	if ind.Requests.RawErrors > 0 {
		return domain.SeverityDecision{Severity: domain.SeveritySEV3, Reason: fmt.Sprintf(
			"anomaly with no paging user-visible impact: %.2f%% visible (%.1fx burn), below every tier",
			ind.VisibleErrorRate*100, ind.SingleWindowBurn)}
	}
	return domain.SeverityDecision{Severity: domain.SeveritySEV3, Reason: "no measured user-visible impact"}
}

// IsolatedPod returns the single non-ready, crash-looping pod of service, or "".
// It needs three independent signals to agree: replica counts, pod readiness and the
// CrashLoopBackOff log line.
func IsolatedPod(b evidence.Bundle, service string) string {
	expected, ok1 := single(b, "kube_deployment_spec_replicas", map[string]string{"deployment": service})
	ready, ok2 := single(b, "kube_deployment_status_replicas_ready", map[string]string{"deployment": service})
	if !ok1 || !ok2 || ready < 1 || expected-ready != 1 {
		return ""
	}
	nonready := map[string]bool{}
	for _, m := range b.Metrics {
		if m.Name == "kube_pod_status_ready" && m.Value == 0 {
			nonready[m.Labels["pod"]] = true
		}
	}
	crashed := ""
	for _, l := range b.Logs {
		if l.Service != service {
			continue
		}
		var entry struct {
			Pod    string `json:"pod"`
			Reason string `json:"reason"`
		}
		if json.Unmarshal([]byte(l.Message), &entry) != nil || entry.Pod == "" || !nonready[entry.Pod] || entry.Reason != "CrashLoopBackOff" {
			continue
		}
		for _, pod := range b.Pods[service] {
			if pod != entry.Pod {
				continue
			}
			if crashed != "" && crashed != pod {
				return ""
			}
			crashed = pod
		}
	}
	return crashed
}

func single(b evidence.Bundle, name string, labels map[string]string) (float64, bool) {
	v, ids := b.Metric(name, labels)
	return v, len(ids) == 1
}

func ratio(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}
