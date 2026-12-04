package detect

import (
	"fmt"
	"math"

	"chabagan/internal/core/domain"
)

// MetricPathIndicator is the user-visible indicator computed from the metric series
// alone (Appendix A.3: the second, independent path). The same configured exclusions
// are applied through the series labels: rollout=canary and status=429 are removed.
type MetricPathIndicator struct {
	Available        bool             `json:"available"`
	Source           string           `json:"source"` // http_requests_total / http_requests_errors_total at gateway-edge
	Total            float64          `json:"total"`
	Errors           float64          `json:"errors"`
	RawTotal         float64          `json:"rawTotal"`
	RawErrors        float64          `json:"rawErrors"`
	VisibleTotal     float64          `json:"visibleTotal"`
	VisibleErrors    float64          `json:"visibleErrors"`
	VisibleErrorRate float64          `json:"visibleErrorRate"`
	RawErrorRate     float64          `json:"rawErrorRate"`
	Burn             float64          `json:"burn"`
	Removed          map[string]int64 `json:"removed"` // rule ID -> requests removed on this path
	SeriesIDs        []string         `json:"seriesIds"`
	RequestPathRate  float64          `json:"requestPathRate"`
	Agrees           bool             `json:"agrees"`
	Mismatch         string           `json:"mismatch,omitempty"`
}

const (
	metricTotal  = "http_requests_total"
	metricErrors = "http_requests_errors_total"
)

// MetricPath computes the indicator from the metric series. requestPath is the
// request-path indicator for the same window, so the two can be compared; any
// difference above 0.05 percentage points is labelled as a mismatch.
func MetricPath(points []domain.MetricPoint, c SloConfig, requestPath Indicator) MetricPathIndicator {
	out := MetricPathIndicator{Source: "gateway-edge " + metricTotal + " / " + metricErrors, Removed: map[string]int64{}}
	var edge []domain.MetricPoint
	for _, p := range points {
		if (p.Name == metricTotal || p.Name == metricErrors) && p.Labels["source"] == "gateway-edge" {
			edge = append(edge, p)
		}
	}
	if len(edge) == 0 {
		out.Mismatch = "no edge request counters in the metric series"
		return out
	}
	out.Available = true

	// A series without a rollout or status split is the unfiltered total. When split
	// series exist for a dimension, they are used instead, so nothing is counted twice.
	splitRollout := false
	for _, p := range edge {
		if p.Labels["rollout"] != "" {
			splitRollout = true
		}
	}
	var canaryReq, canaryErr, shed float64
	for _, p := range edge {
		out.SeriesIDs = append(out.SeriesIDs, p.ID)
		rollout, status := p.Labels["rollout"], p.Labels["status"]
		switch p.Name {
		case metricTotal:
			if rollout == "" && splitRollout {
				out.RawTotal = math.Max(out.RawTotal, p.Value) // unfiltered total, shown for comparison
				continue
			}
			if rollout == "canary" {
				canaryReq += p.Value
			}
			out.Total += p.Value
		case metricErrors:
			if rollout == "" && splitRollout {
				out.RawErrors = math.Max(out.RawErrors, p.Value)
				continue
			}
			if rollout == "canary" {
				canaryErr += p.Value
			}
			if status == "429" {
				shed += p.Value
			}
			out.Errors += p.Value
		}
	}
	if out.RawTotal == 0 {
		out.RawTotal = out.Total
	}
	if out.RawErrors == 0 {
		out.RawErrors = out.Errors
	}
	out.VisibleTotal, out.VisibleErrors = out.Total, out.Errors
	if c.enabled(RuleCanary) && canaryReq > 0 {
		out.VisibleTotal -= canaryReq
		out.VisibleErrors -= canaryErr
		out.Removed[RuleCanary] = int64(canaryReq)
	}
	if c.enabled(RuleRateLimit) && shed > 0 {
		// A shed request is rejected before the application sees it: out of both the
		// numerator and the denominator.
		out.VisibleTotal -= shed
		out.VisibleErrors -= shed
		out.Removed[RuleRateLimit] = int64(shed)
	}
	// Retried attempts never reach the edge counters: the edge counts each user request once.
	out.Removed[RuleRetry] = 0
	out.VisibleErrorRate = rate(out.VisibleErrors, out.VisibleTotal)
	out.RawErrorRate = rate(out.RawErrors, out.RawTotal)
	out.Burn = rate(out.VisibleErrorRate, 1-c.Objective)
	out.RequestPathRate = requestPath.VisibleErrorRate
	diff := math.Abs(out.VisibleErrorRate - requestPath.VisibleErrorRate)
	out.Agrees = diff <= 0.0005
	if !out.Agrees {
		out.Mismatch = fmt.Sprintf("metric path %.2f%% vs request path %.2f%%: review the exclusion labels",
			out.VisibleErrorRate*100, requestPath.VisibleErrorRate*100)
	}
	return out
}
