// Package obs sets up the platform's own observability (R13): structured JSON logs
// and Prometheus metrics. Every log line carries the instance, so failover between
// api-1 and api-2 is visible.
package obs

import (
	"log/slog"
	"os"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// NewLogger returns a JSON slog logger at the given level, tagged with service and instance.
func NewLogger(level, service, instance string) *slog.Logger {
	var lv slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	h := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lv})
	return slog.New(h).With("service", service, "instance", instance)
}

// Metrics holds the platform's own metrics.
type Metrics struct {
	Registry        *prometheus.Registry
	HTTPRequests    *prometheus.CounterVec
	HTTPDuration    *prometheus.HistogramVec
	Replays         prometheus.Counter
	RateLimited     prometheus.Counter
	OutboxProcessed *prometheus.CounterVec
	OutboxPending   prometheus.Gauge
	OutboxOldest    prometheus.Gauge
	IsLeader        prometheus.Gauge
	// R13 dead-man's switch: the freshest worker heartbeat (unix seconds) and 1 while it fires.
	WorkerHeartbeat prometheus.Gauge
	DeadMan         prometheus.Gauge
	// R13 §14B alerts: saga compensations (self-heal reverts) and 1 per alert while it fires.
	SelfHealReverts prometheus.Counter
	AlertFiring     *prometheus.GaugeVec
}

// NewMetrics registers the platform's collectors on a fresh registry.
func NewMetrics(instance string) *Metrics {
	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	labels := prometheus.Labels{"instance_id": instance}
	m := &Metrics{
		Registry: reg,
		HTTPRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "chabagan_http_requests_total", Help: "HTTP requests by route pattern, method and status.", ConstLabels: labels,
		}, []string{"route", "method", "status"}),
		HTTPDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "chabagan_http_request_duration_seconds", Help: "HTTP latency by route pattern.", ConstLabels: labels,
			Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5},
		}, []string{"route", "method"}),
		Replays: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "chabagan_idempotent_replays_total", Help: "Duplicate submissions answered from the idempotency store.", ConstLabels: labels,
		}),
		RateLimited: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "chabagan_rate_limited_total", Help: "Requests refused with 429 RATE_LIMITED.", ConstLabels: labels,
		}),
		OutboxProcessed: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "chabagan_outbox_processed_total", Help: "Outbox messages handled, by topic and result.", ConstLabels: labels,
		}, []string{"topic", "result"}),
		OutboxPending: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "chabagan_outbox_pending", Help: "Outbox messages waiting for a worker.", ConstLabels: labels,
		}),
		OutboxOldest: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "chabagan_outbox_oldest_pending_seconds", Help: "Age of the oldest pending outbox message.", ConstLabels: labels,
		}),
		IsLeader: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "chabagan_scheduler_leader", Help: "1 if this worker holds the scheduler lease.", ConstLabels: labels,
		}),
		WorkerHeartbeat: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "chabagan_worker_heartbeat_timestamp_seconds", Help: "Unix time of the freshest worker heartbeat seen by this instance.", ConstLabels: labels,
		}),
		DeadMan: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "chabagan_deadman_firing", Help: "1 while the worker dead-man's switch fires (heartbeat stale or missing).", ConstLabels: labels,
		}),
		SelfHealReverts: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "chabagan_selfheal_reverts_total", Help: "Platform actions reverted by saga compensation (the self-heal revert alert's source).", ConstLabels: labels,
		}),
		AlertFiring: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "chabagan_alert_firing", Help: "1 while the named R13 alert fires (platform_burn, worker_stall, selfheal_revert).", ConstLabels: labels,
		}, []string{"alert"}),
	}
	reg.MustRegister(m.HTTPRequests, m.HTTPDuration, m.Replays, m.RateLimited, m.OutboxProcessed, m.OutboxPending, m.OutboxOldest, m.IsLeader,
		m.WorkerHeartbeat, m.DeadMan, m.SelfHealReverts, m.AlertFiring)
	return m
}
