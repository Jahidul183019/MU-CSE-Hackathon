package httpapi

// R13: the platform's own SLO and the dead-man's switch on the worker, measured from
// this process's Prometheus registry. GET /api/platform/slo is the readable view;
// /metrics carries the same counters for Prometheus.

import (
	"context"
	"net/http"
	"strings"
	"time"

	dto "github.com/prometheus/client_model/go"

	"chabagan/internal/core/selfobs"
)

// PlatformDeps feeds the self-observation. Heartbeat reports the freshest worker beat.
type PlatformDeps struct {
	Heartbeat  func(ctx context.Context) (time.Duration, bool, error)
	Objectives *selfobs.Objectives
}

func (s *server) objectives() selfobs.Objectives {
	if s.Platform.Objectives != nil {
		return *s.Platform.Objectives
	}
	return selfobs.DefaultObjectives()
}

// evaluateSelf measures the process, reads the worker heartbeat and updates the
// dead-man gauges, so /metrics and /api/platform/slo always agree.
func (s *server) evaluateSelf(ctx context.Context) selfobs.Report {
	o := s.objectives()
	snap := s.selfSnapshot(o.LatencyThreshold)
	if s.Platform.Heartbeat != nil {
		hctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		snap.HeartbeatAge, snap.HeartbeatSeen, snap.HeartbeatErr = s.Platform.Heartbeat(hctx)
		cancel()
		if snap.HeartbeatSeen && snap.HeartbeatErr == nil && s.Metrics != nil && s.Metrics.WorkerHeartbeat != nil {
			s.Metrics.WorkerHeartbeat.Set(float64(time.Now().Add(-snap.HeartbeatAge).Unix()))
		}
	} else {
		snap.HeartbeatErr = errNoHeartbeatSource
	}
	rep := selfobs.Evaluate(snap, o)
	if s.alerts != nil {
		rep.Alerts = s.alerts.Evaluate(time.Now(), selfobs.Signals{Requests: snap.Requests, ServerErrors: snap.ServerErrors,
			Objective: o.Availability, DeadManFiring: rep.DeadMan.Firing, DeadManReason: rep.DeadMan.Reason,
			OutboxOldestSec: snap.OutboxOldestSec, OutboxMaxSec: o.OutboxMaxAge.Seconds(), Indicator: s.indicatorSignal(ctx)})
		for _, a := range rep.Alerts {
			v := 0.0
			if a.Firing {
				v = 1
				// The dead-man finding already covers a stall, and a monitored service burning
				// its budget is the incident's problem, not a sign the platform is unhealthy.
				if a.Name != selfobs.AlertWorkerStall && a.Name != selfobs.AlertIndicatorBurn {
					rep.Findings = append(rep.Findings, "alert "+a.Name+" firing: "+a.Reason)
				}
			}
			if s.Metrics != nil && s.Metrics.AlertFiring != nil {
				s.Metrics.AlertFiring.WithLabelValues(a.Name).Set(v)
			}
		}
		rep.Healthy = len(rep.Findings) == 0
	}
	if s.Metrics != nil && s.Metrics.DeadMan != nil {
		v := 0.0
		if rep.DeadMan.Firing {
			v = 1
		}
		s.Metrics.DeadMan.Set(v)
	}
	return rep
}

func (s *server) platformSLO(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"instance": s.Instance, "version": s.Version, "report": s.evaluateSelf(r.Context())})
}

// refreshDeadMan updates the dead-man gauges before Prometheus reads the registry.
func (s *server) refreshDeadMan(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Platform.Heartbeat != nil {
			s.evaluateSelf(r.Context())
		}
		next.ServeHTTP(w, r)
	})
}

type heartbeatErr string

func (e heartbeatErr) Error() string { return string(e) }

const errNoHeartbeatSource = heartbeatErr("no heartbeat source is wired in this process")

// selfSnapshot reads the API's own request counters from the registry. Ops endpoints
// (health, readiness, metrics) are excluded: they are probes, not user traffic.
func (s *server) selfSnapshot(threshold time.Duration) selfobs.Snapshot {
	var snap selfobs.Snapshot
	if s.Metrics == nil || s.Metrics.Registry == nil {
		return snap
	}
	families, err := s.Metrics.Registry.Gather()
	if err != nil {
		return snap
	}
	for _, f := range families {
		switch f.GetName() {
		case "chabagan_http_requests_total":
			for _, m := range f.GetMetric() {
				if probe(label(m, "route")) {
					continue
				}
				v := m.GetCounter().GetValue()
				snap.Requests += v
				if strings.HasPrefix(label(m, "status"), "5") {
					snap.ServerErrors += v
				}
			}
		case "chabagan_http_request_duration_seconds":
			for _, m := range f.GetMetric() {
				if probe(label(m, "route")) {
					continue
				}
				h := m.GetHistogram()
				snap.Timed += float64(h.GetSampleCount())
				for _, b := range h.GetBucket() {
					if b.GetUpperBound() <= threshold.Seconds()+1e-9 && b.GetUpperBound() >= threshold.Seconds()-1e-9 {
						snap.Fast += float64(b.GetCumulativeCount())
					}
				}
			}
		case "chabagan_outbox_pending":
			for _, m := range f.GetMetric() {
				snap.OutboxPending += m.GetGauge().GetValue()
			}
		case "chabagan_outbox_oldest_pending_seconds":
			for _, m := range f.GetMetric() {
				if v := m.GetGauge().GetValue(); v > snap.OutboxOldestSec {
					snap.OutboxOldestSec = v
				}
			}
		}
	}
	return snap
}

func label(m *dto.Metric, name string) string {
	for _, l := range m.GetLabel() {
		if l.GetName() == name {
			return l.GetValue()
		}
	}
	return ""
}

func probe(route string) bool {
	return strings.Contains(route, "healthz") || strings.Contains(route, "readyz") || strings.Contains(route, "/metrics") || strings.HasSuffix(route, "/platform/slo")
}
