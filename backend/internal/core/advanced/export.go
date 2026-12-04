package advanced

import (
	"fmt"
	"strings"

	"chabagan/internal/core/detect"
)

// OpenSLO renders the saved SLO as an OpenSLO v1 document (R8 export). The ratio
// metric is the edge-path availability, with the configured exclusions stated.
func OpenSLO(c detect.SloConfig) string {
	var b strings.Builder
	var excl []string
	for _, e := range c.Exclusions {
		if e.Enabled {
			excl = append(excl, e.Match)
		}
	}
	fmt.Fprintf(&b, `apiVersion: openslo/v1
kind: SLO
metadata:
  name: %s-availability
  displayName: %s user-visible availability
  annotations:
    chabagan/version: "%d"
    chabagan/exclusions: %q
spec:
  service: %s
  description: Good user-visible requests over all user-visible requests at the edge.
  budgetingMethod: Occurrences
  timeWindow:
    - duration: %.0fd
      isRolling: true
  indicator:
    metadata:
      name: %s-edge-availability
    spec:
      ratioMetric:
        counter: true
        good:
          metricSource:
            type: Prometheus
            spec:
              query: sum(rate(istio_requests_total{reporter="destination",destination_service="%s",response_code!~"5.."}[{{.window}}]))
        total:
          metricSource:
            type: Prometheus
            spec:
              query: sum(rate(istio_requests_total{reporter="destination",destination_service="%s"}[{{.window}}]))
  objectives:
    - displayName: availability
      target: %g
  alertPolicies:
`, c.Service, c.Service, c.Version, strings.Join(excl, "; "), c.Service, c.WindowDays, c.Service, c.Service, c.Service, c.Objective)
	for _, t := range c.Ladder {
		action := "page"
		if t.Tier > 2 {
			action = "ticket"
		}
		fmt.Fprintf(&b, `    - kind: AlertPolicy
      metadata:
        name: %s-burn-tier-%d
      spec:
        description: %s when the %s and %s windows both burn faster than %gx
        conditions:
          - kind: AlertCondition
            spec:
              severity: %s
              condition:
                kind: burnrate
                op: gte
                threshold: %g
                lookbackWindow: %s
                alertAfter: %s
`, c.Service, t.Tier, action, t.Long, t.Short, t.Factor, action, t.Factor, t.Long, t.Short)
	}
	return b.String()
}

// PrometheusRules renders the same ladder as Prometheus recording and alerting rules.
func PrometheusRules(c detect.SloConfig) string {
	var b strings.Builder
	budget := 1 - c.Objective
	fmt.Fprintf(&b, "groups:\n  - name: %s-slo\n    rules:\n", c.Service)
	windows := map[string]bool{}
	for _, t := range c.Ladder {
		windows[t.Long], windows[t.Short] = true, true
	}
	for _, w := range []string{"5m", "30m", "1h", "2h", "6h", "1d", "3d"} {
		if !windows[w] {
			continue
		}
		fmt.Fprintf(&b, `      - record: slo:error_ratio:rate%s
        expr: |
          sum(rate(istio_requests_total{reporter="destination",destination_service="%s",response_code=~"5.."}[%s]))
          /
          sum(rate(istio_requests_total{reporter="destination",destination_service="%s"}[%s]))
        labels: {service: %s}
`, w, c.Service, w, c.Service, w, c.Service)
	}
	for _, t := range c.Ladder {
		sev := "page"
		if t.Tier > 2 {
			sev = "ticket"
		}
		fmt.Fprintf(&b, `      - alert: %sErrorBudgetBurnTier%d
        expr: slo:error_ratio:rate%s{service="%s"} > (%g * %g) and slo:error_ratio:rate%s{service="%s"} > (%g * %g)
        labels: {severity: %s, tier: "%d"}
        annotations:
          summary: %s burns its error budget faster than %gx on both the %s and %s windows
`, camel(c.Service), t.Tier, t.Long, c.Service, t.Factor, budget, t.Short, c.Service, t.Factor, budget,
			sev, t.Tier, c.Service, t.Factor, t.Long, t.Short)
	}
	fmt.Fprintf(&b, `      - alert: %sNoData
        expr: absent_over_time(istio_requests_total{reporter="destination",destination_service="%s"}[5m])
        labels: {severity: ticket}
        annotations:
          summary: no data for %s for 5 minutes; a gap is never read as zero errors
`, camel(c.Service), c.Service, c.Service)
	return b.String()
}

// camel turns "payments-api" into "PaymentsApi" for an alert name.
func camel(s string) string {
	var b strings.Builder
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' || r == '.' }) {
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return b.String()
}
