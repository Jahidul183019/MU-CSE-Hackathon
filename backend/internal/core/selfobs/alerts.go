package selfobs

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// The three alerts of statement §14B that R13 requires, each with a condition, an
// observation window, a recovery condition and evidence of firing and clearing (a
// transition log), plus the platform's own burn alert. Pure core: the HTTP adapter
// feeds it signals on every evaluation.
//
//	indicator_burn  §14B alert 1: a monitored service's user-visible indicator crosses the
//	                page burn threshold (a firing tier of the multi-window ladder) on an
//	                open incident, until recovery is verified or the incident is resolved
//	platform_burn   the platform's own availability burns its error budget at or above the
//	                page threshold (14.4x) over the last 5 minutes
//	worker_stall    the worker heartbeat is stale or missing, or the oldest queued action
//	                waits longer than the outbox age limit
//	selfheal_revert a self-healing saga compensated (reverted) a platform action in the
//	                last 10 minutes

// Alert names.
const (
	AlertIndicatorBurn  = "indicator_burn"
	AlertBurn           = "platform_burn"
	AlertWorkerStall    = "worker_stall"
	AlertSelfHealRevert = "selfheal_revert"
)

// PageBurn is the page threshold: 14.4x spends 2% of a 30-day budget in an hour.
const PageBurn = 14.4

const (
	burnWindow   = 5 * time.Minute
	revertWindow = 10 * time.Minute
	maxLog       = 20
)

// Signals are what one evaluation observed.
type Signals struct {
	Requests, ServerErrors float64 // cumulative, as in Snapshot
	Objective              float64 // availability objective
	DeadManFiring          bool
	DeadManReason          string
	OutboxOldestSec        float64
	OutboxMaxSec           float64
	// Indicator is the monitored services' burn (nil: no incident source in this process).
	Indicator *IndicatorSignal
}

// Transition is evidence of one alert firing or clearing.
type Transition struct {
	At     time.Time `json:"at"`
	State  string    `json:"state"` // firing or cleared
	Reason string    `json:"reason"`
}

// AlertState is one alert's definition and current state.
type AlertState struct {
	Name        string       `json:"name"`
	Condition   string       `json:"condition"`
	Window      string       `json:"window"`
	Recovery    string       `json:"recovery"`
	PromRule    string       `json:"prometheus_rule"`
	Firing      bool         `json:"firing"`
	Reason      string       `json:"reason"`
	Since       *time.Time   `json:"since,omitempty"`
	Transitions []Transition `json:"transitions"`
}

type sample struct {
	at       time.Time
	req, err float64
}

// Alerter evaluates the three alerts and keeps their transition logs (per instance).
type Alerter struct {
	mu      sync.Mutex
	samples []sample
	reverts []time.Time
	state   map[string]*AlertState
}

// NewAlerter returns the alerter with the three definitions.
func NewAlerter() *Alerter {
	a := &Alerter{state: map[string]*AlertState{}}
	for _, s := range []AlertState{
		{Name: AlertIndicatorBurn,
			Condition: fmt.Sprintf("an open incident's user-visible indicator (edge SLI, exclusions applied) crosses a page tier of the multi-window burn ladder (tier 1: %.1fx over 1h and 5m together)", PageBurn),
			Window:    "the ladder's long and short windows together: 1h/5m, 6h/30m, 1d/2h, 3d/6h",
			Recovery:  "no open incident still burning: recovery verified on the indicator, or the incident resolved",
			PromRule:  `max(chabagan_alert_firing{alert="indicator_burn"}) == 1`},
		{Name: AlertBurn,
			Condition: fmt.Sprintf("burn rate of the platform's own availability SLI >= %.1fx (error ratio / (1 - objective))", PageBurn),
			Window:    burnWindow.String(),
			Recovery:  fmt.Sprintf("burn rate over the same window falls below %.1fx, or the window has no traffic", PageBurn),
			PromRule:  fmt.Sprintf(`(sum(rate(chabagan_http_requests_total{code=~"5.."}[5m])) / sum(rate(chabagan_http_requests_total[5m]))) / (1 - 0.995) >= %.1f`, PageBurn)},
		{Name: AlertWorkerStall,
			Condition: "the worker heartbeat is older than its limit or absent, or the oldest pending action is older than the outbox limit",
			Window:    "heartbeat limit 30s; outbox age limit 2m",
			Recovery:  "a fresh heartbeat and the oldest pending action back under the outbox limit",
			PromRule:  `max(chabagan_deadman_firing) == 1 or max(chabagan_outbox_oldest_pending_seconds) > 120`},
		{Name: AlertSelfHealRevert,
			Condition: "a self-healing saga compensated (reverted) a platform action",
			Window:    revertWindow.String(),
			Recovery:  "no compensation in the last " + revertWindow.String(),
			PromRule:  `increase(chabagan_selfheal_reverts_total[10m]) > 0`},
	} {
		s.Transitions = []Transition{}
		a.state[s.Name] = &s
	}
	return a
}

// RecordRevert notes that a saga compensated a platform action.
func (a *Alerter) RecordRevert(at time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reverts = append(a.reverts, at)
}

// Evaluate updates every alert from the signals and returns their states.
func (a *Alerter) Evaluate(now time.Time, s Signals) []AlertState {
	a.mu.Lock()
	defer a.mu.Unlock()

	// burn over the window, from the oldest sample still inside it
	a.samples = append(a.samples, sample{now, s.Requests, s.ServerErrors})
	for len(a.samples) > 1 && now.Sub(a.samples[1].at) >= burnWindow {
		a.samples = a.samples[1:]
	}
	first := a.samples[0]
	dReq, dErr := s.Requests-first.req, s.ServerErrors-first.err
	burnFiring, burnReason := false, "no API traffic in the window"
	if dReq > 0 && s.Objective < 1 {
		burn := (dErr / dReq) / (1 - s.Objective)
		burnFiring = burn >= PageBurn
		burnReason = fmt.Sprintf("burn %.1fx over %s (%.0f of %.0f requests failed)", burn, now.Sub(first.at).Truncate(time.Second), dErr, dReq)
	}
	a.set(AlertBurn, now, burnFiring, burnReason)

	stall, why := s.DeadManFiring, s.DeadManReason
	if !stall && s.OutboxMaxSec > 0 && s.OutboxOldestSec > s.OutboxMaxSec {
		stall, why = true, fmt.Sprintf("oldest pending action waits %.0fs (limit %.0fs)", s.OutboxOldestSec, s.OutboxMaxSec)
	}
	if !stall {
		why = "worker heartbeat fresh and queue age within its limit"
	}
	a.set(AlertWorkerStall, now, stall, why)

	recent := a.reverts[:0]
	for _, t := range a.reverts {
		if now.Sub(t) < revertWindow {
			recent = append(recent, t)
		}
	}
	a.reverts = recent
	revReason := "no compensation in the last " + revertWindow.String()
	if len(recent) > 0 {
		revReason = fmt.Sprintf("%d platform action(s) reverted by saga compensation in the last %s", len(recent), revertWindow)
	}
	a.set(AlertSelfHealRevert, now, len(recent) > 0, revReason)

	switch ind := s.Indicator; {
	case ind == nil:
		a.set(AlertIndicatorBurn, now, false, "no incident source in this process")
	case ind.Err != "":
		a.state[AlertIndicatorBurn].Reason = "incident store unreadable, state kept: " + ind.Err // no transition on missing data
	case len(ind.Burning) > 0:
		shown := ind.Burning
		if len(shown) > 5 {
			shown = shown[:5]
		}
		a.set(AlertIndicatorBurn, now, true, fmt.Sprintf("%d open incident(s) above the page burn threshold: %s", len(ind.Burning), strings.Join(shown, "; ")))
	default:
		a.set(AlertIndicatorBurn, now, false, "no open incident's indicator is above the page burn threshold")
	}

	out := make([]AlertState, 0, 4)
	for _, n := range []string{AlertIndicatorBurn, AlertBurn, AlertWorkerStall, AlertSelfHealRevert} {
		st := *a.state[n]
		st.Transitions = append([]Transition{}, st.Transitions...)
		out = append(out, st)
	}
	return out
}

func (a *Alerter) set(name string, now time.Time, firing bool, reason string) {
	st := a.state[name]
	st.Reason = reason
	if firing == st.Firing {
		return
	}
	st.Firing = firing
	state := "cleared"
	if firing {
		state = "firing"
		t := now
		st.Since = &t
	} else {
		st.Since = nil
	}
	st.Transitions = append(st.Transitions, Transition{At: now.UTC(), State: state, Reason: reason})
	if len(st.Transitions) > maxLog {
		st.Transitions = st.Transitions[len(st.Transitions)-maxLog:]
	}
}
