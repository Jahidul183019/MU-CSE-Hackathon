// Package selfobs is R13: the platform applies its own method to itself. It has an
// availability and a latency SLO measured from its own request counters, and a
// dead-man's switch on the worker heartbeat, so the watcher is watched and a silent
// worker is an alert, never "no news". Pure core: the HTTP adapter feeds it counts.
package selfobs

import (
	"fmt"
	"time"
)

// Snapshot is what the platform measured about its own API since the process started.
type Snapshot struct {
	Requests        float64 // every API request served
	ServerErrors    float64 // 5xx answers (a 4xx is the caller's mistake, not ours)
	Fast            float64 // requests answered within LatencyThreshold
	Timed           float64 // requests with a latency observation
	HeartbeatAge    time.Duration
	HeartbeatSeen   bool
	HeartbeatErr    error
	OutboxPending   float64
	OutboxOldestSec float64
}

// Objectives are the platform's own targets (config, not code).
type Objectives struct {
	Availability     float64       `json:"availability"`
	Latency          float64       `json:"latency"`
	LatencyThreshold time.Duration `json:"-"`
	HeartbeatMaxAge  time.Duration `json:"-"`
	OutboxMaxAge     time.Duration `json:"-"`
}

// DefaultObjectives: 99.5% of API calls succeed, 99% answer within 500 ms, the worker
// beats at least every 30 s, and no outbox message waits more than 2 minutes.
func DefaultObjectives() Objectives {
	return Objectives{Availability: 0.995, Latency: 0.99, LatencyThreshold: 500 * time.Millisecond,
		HeartbeatMaxAge: 30 * time.Second, OutboxMaxAge: 2 * time.Minute}
}

// SLI is one measured indicator against its objective.
type SLI struct {
	Name       string  `json:"name"`
	Definition string  `json:"definition"`
	Good       float64 `json:"good"`
	Total      float64 `json:"total"`
	Ratio      float64 `json:"ratio"`
	Objective  float64 `json:"objective"`
	// BudgetRemaining is the share of the error budget not yet spent (1 = untouched, <0 = overspent).
	BudgetRemaining float64 `json:"budget_remaining"`
	Met             bool    `json:"met"`
	NoData          bool    `json:"no_data"`
}

// DeadMan is the switch on the worker: it fires when the heartbeat stops.
type DeadMan struct {
	Firing      bool    `json:"firing"`
	State       string  `json:"state"` // alive, stale, never_seen, unknown
	AgeSeconds  float64 `json:"age_seconds"`
	MaxSeconds  float64 `json:"max_seconds"`
	Reason      string  `json:"reason"`
	AlertRule   string  `json:"alert_rule"`
	Consequence string  `json:"consequence"`
}

// Report is the platform's view of itself.
type Report struct {
	Availability SLI     `json:"availability"`
	Latency      SLI     `json:"latency"`
	DeadMan      DeadMan `json:"dead_mans_switch"`
	Outbox       SLI     `json:"outbox_freshness"`
	// Alerts are the three §14B alerts with their definitions and firing/clearing evidence.
	Alerts   []AlertState `json:"alerts"`
	Healthy  bool         `json:"healthy"`
	Findings []string     `json:"findings"`
	Label    string       `json:"label"`
}

func sli(name, def string, good, total, objective float64) SLI {
	s := SLI{Name: name, Definition: def, Good: good, Total: total, Objective: objective}
	if total <= 0 {
		// no traffic is no data, never a perfect score
		s.NoData, s.Met, s.BudgetRemaining = true, true, 1
		return s
	}
	s.Ratio = good / total
	budget := 1 - objective
	if budget > 0 {
		s.BudgetRemaining = 1 - (1-s.Ratio)/budget
	}
	s.Met = s.Ratio >= objective
	return s
}

// Evaluate turns a snapshot into the platform's own SLO report.
func Evaluate(s Snapshot, o Objectives) Report {
	r := Report{Label: "measured: this process's own counters since start (per instance; Prometheus sums instances)"}
	r.Availability = sli("api_availability", "good = API answers that are not 5xx; total = every API request", s.Requests-s.ServerErrors, s.Requests, o.Availability)
	r.Latency = sli("api_latency", fmt.Sprintf("good = API answers within %s; total = every timed API request", o.LatencyThreshold), s.Fast, s.Timed, o.Latency)

	d := DeadMan{MaxSeconds: o.HeartbeatMaxAge.Seconds(),
		AlertRule:   fmt.Sprintf("time() - max(chabagan_worker_heartbeat_timestamp_seconds) > %.0f or absent(chabagan_worker_heartbeat_timestamp_seconds)", o.HeartbeatMaxAge.Seconds()),
		Consequence: "without a worker, approved actions are not executed and the outbox grows; the API keeps answering but marks readiness degraded"}
	switch {
	case s.HeartbeatErr != nil:
		d.Firing, d.State, d.Reason = true, "unknown", "the heartbeat could not be read: "+s.HeartbeatErr.Error()
	case !s.HeartbeatSeen:
		d.Firing, d.State, d.Reason = true, "never_seen", "no worker has ever reported a heartbeat"
	case s.HeartbeatAge > o.HeartbeatMaxAge:
		d.Firing, d.State, d.AgeSeconds = true, "stale", s.HeartbeatAge.Seconds()
		d.Reason = fmt.Sprintf("the last worker heartbeat is %s old (limit %s)", s.HeartbeatAge.Truncate(time.Second), o.HeartbeatMaxAge)
	default:
		d.State, d.AgeSeconds = "alive", s.HeartbeatAge.Seconds()
		d.Reason = fmt.Sprintf("worker heartbeat %s ago", s.HeartbeatAge.Truncate(time.Second))
	}
	r.DeadMan = d

	fresh := 1.0
	if s.OutboxOldestSec > o.OutboxMaxAge.Seconds() {
		fresh = 0
	}
	r.Outbox = sli("outbox_freshness", fmt.Sprintf("good = the oldest pending outbox message is younger than %s", o.OutboxMaxAge), fresh, 1, 1)

	for _, x := range []SLI{r.Availability, r.Latency, r.Outbox} {
		if !x.Met {
			r.Findings = append(r.Findings, fmt.Sprintf("%s at %.4f is below its objective %.4f", x.Name, x.Ratio, x.Objective))
		}
	}
	if d.Firing {
		r.Findings = append(r.Findings, "dead man's switch firing: "+d.Reason)
	}
	r.Healthy = len(r.Findings) == 0
	if r.Findings == nil {
		r.Findings = []string{}
	}
	return r
}
