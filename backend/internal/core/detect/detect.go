// Package detect is the OBSERVE stage (R1): the user-visible error rate measured at
// the edge, the three configurable exclusions, the error budget and the multi-window
// burn ladder. It is pure Go (hexagonal core): fixture loading lives in an adapter and
// the SLO configuration is stored by the caller, so a change to the objective
// recomputes from the stored aggregates without re-reading any data.
//
// The rules follow the statement: a canary request, a request shed by the mesh rate
// limiter (429, flag RL) and a retried attempt are not user-visible requests. Each
// exclusion is reported with what it removed and the error rate without it.
package detect

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"
)

// Exclusion rule IDs. The rule set is fixed by the statement; each can be switched off.
const (
	RuleCanary    = "canary-route"
	RuleRateLimit = "mesh-local-rate-limit"
	RuleRetry     = "retried-attempt"
)

// BucketSeconds is the width of the time series buckets.
const BucketSeconds = 10

// Row is one request observation from the fixtures.
type Row struct {
	Timestamp float64 // seconds since the window start
	Route     string
	Service   string
	Outcome   string // "success" or a failure outcome
	Attempt   int
	Canary    bool
	Rejected  bool // shed by the mesh rate limiter
	LatencyMS float64
}

// key packs the four facts that decide every count: canary, rejected, retry, failed.
type key uint8

const (
	kCanary key = 1 << iota
	kRejected
	kRetry
	kFailed
)

func keyOf(r Row) key {
	var k key
	if r.Canary {
		k |= kCanary
	}
	if r.Rejected {
		k |= kRejected
	}
	if r.Attempt > 1 {
		k |= kRetry
	}
	if r.Outcome != "success" {
		k |= kFailed
	}
	return k
}

// Groups counts requests by key. It is the only thing the computation needs, so an
// SLO edit is a pass over at most 16 numbers per bucket.
type Groups [16]int

// Window is the observed time window.
type Window struct {
	Start             string  `json:"start"`
	End               string  `json:"end"`
	RequestsPerSecond float64 `json:"requests_per_second"`
}

// ServiceRef is a service from the scenario's directory.
type ServiceRef struct {
	ID       string `json:"id"`
	Owner    string `json:"owner"`
	EdgePath bool   `json:"edge_path"`
}

// Latency holds user-visible latency percentiles (ms); nil when there is no data.
type Latency struct {
	P50 *float64 `json:"p50"`
	P95 *float64 `json:"p95"`
	P99 *float64 `json:"p99"`
}

type bucket struct {
	t      int
	groups Groups
}

// Scenario is one fixture window, reduced to aggregates.
type Scenario struct {
	ID          string
	Title       string
	Reading     string
	Corrections []string
	Window      Window
	Services    []ServiceRef
	RowCount    int
	groups      Groups
	byRoute     map[string]Groups
	buckets     []bucket
	Latency     Latency
	seconds     float64
}

// Aggregate reduces request rows to the counts the indicator needs.
func Aggregate(id, title, reading string, corrections []string, w Window, services []ServiceRef, rows []Row) (Scenario, error) {
	start, err := time.Parse(time.RFC3339, w.Start)
	if err != nil {
		return Scenario{}, fmt.Errorf("scenario %s: window start: %w", id, err)
	}
	end, err := time.Parse(time.RFC3339, w.End)
	if err != nil {
		return Scenario{}, fmt.Errorf("scenario %s: window end: %w", id, err)
	}
	if !end.After(start) {
		return Scenario{}, fmt.Errorf("scenario %s: window end is not after its start", id)
	}
	s := Scenario{ID: id, Title: title, Reading: reading, Corrections: corrections, Window: w, Services: services,
		RowCount: len(rows), byRoute: map[string]Groups{}, seconds: end.Sub(start).Seconds()}
	byBucket := map[int]*Groups{}
	var visibleLatency []float64
	for _, r := range rows {
		k := keyOf(r)
		s.groups[k]++
		g := s.byRoute[r.Route]
		g[k]++
		s.byRoute[r.Route] = g
		b := int(math.Floor(r.Timestamp/BucketSeconds)) * BucketSeconds
		if byBucket[b] == nil {
			byBucket[b] = &Groups{}
		}
		byBucket[b][k]++
		if !r.Canary && !r.Rejected && r.Attempt <= 1 {
			visibleLatency = append(visibleLatency, r.LatencyMS)
		}
	}
	for t, g := range byBucket {
		s.buckets = append(s.buckets, bucket{t: t, groups: *g})
	}
	sort.Slice(s.buckets, func(i, j int) bool { return s.buckets[i].t < s.buckets[j].t })
	sort.Float64s(visibleLatency)
	s.Latency = Latency{P50: percentile(visibleLatency, 50), P95: percentile(visibleLatency, 95), P99: percentile(visibleLatency, 99)}
	return s, nil
}

func percentile(sorted []float64, p float64) *float64 {
	if len(sorted) == 0 {
		return nil
	}
	i := int(math.Ceil(p/100*float64(len(sorted)))) - 1
	i = max(0, min(len(sorted)-1, i))
	v := sorted[i]
	return &v
}

// ---- configuration ----

// ExclusionRule is one configurable exclusion.
type ExclusionRule struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Match   string `json:"match"`
	Enabled bool   `json:"enabled"`
}

// Tier is one rung of the multi-window burn ladder.
type Tier struct {
	Tier         int     `json:"tier"`
	Long         string  `json:"long"`
	Short        string  `json:"short"`
	LongSeconds  float64 `json:"longSeconds"`
	ShortSeconds float64 `json:"shortSeconds"`
	Factor       float64 `json:"factor"`
}

// Burn policies for windows longer than the fixture.
const (
	PolicyAssumeHeld = "assume_held" // the observed rate held for the whole window (Appendix C)
	PolicyCleanPrior = "clean_prior" // the time before the fixture was error-free (Section 17)
)

// SloConfig is the stored, versioned SLO for one service. Field names match the UI.
type SloConfig struct {
	Service                string          `json:"service"`
	Objective              float64         `json:"objective"`
	WindowDays             float64         `json:"windowDays"`
	Exclusions             []ExclusionRule `json:"exclusions"`
	Ladder                 []Tier          `json:"ladder"`
	BurnPolicy             string          `json:"burnPolicy"`
	HumanChangeHoldMinutes int             `json:"humanChangeHoldMinutes"`
	EmergencyPattern       string          `json:"emergencyPattern"`
	Version                int             `json:"version"`
	UpdatedAt              string          `json:"updatedAt"`
	UpdatedBy              string          `json:"updatedBy"`
}

// DefaultConfig is 99.9% over 30 days with all three exclusions and the four-tier ladder.
func DefaultConfig(service string) SloConfig {
	return SloConfig{
		Service: service, Objective: 0.999, WindowDays: 30,
		Exclusions: []ExclusionRule{
			{ID: RuleCanary, Label: "Canary route", Match: "is_canary = true", Enabled: true},
			{ID: RuleRateLimit, Label: "Mesh local rate limit", Match: "mesh_rejected = true (429, flag RL)", Enabled: true},
			{ID: RuleRetry, Label: "Retried attempt", Match: "attempt_number > 1", Enabled: true},
		},
		Ladder: []Tier{
			{Tier: 1, Long: "1h", Short: "5m", LongSeconds: 3600, ShortSeconds: 300, Factor: 14.4},
			{Tier: 2, Long: "6h", Short: "30m", LongSeconds: 21600, ShortSeconds: 1800, Factor: 6},
			{Tier: 3, Long: "1d", Short: "2h", LongSeconds: 86400, ShortSeconds: 7200, Factor: 3},
			{Tier: 4, Long: "3d", Short: "6h", LongSeconds: 259200, ShortSeconds: 21600, Factor: 1},
		},
		BurnPolicy: PolicyAssumeHeld, HumanChangeHoldMinutes: 30, EmergencyPattern: "^EMERGENCY-",
		Version: 1, UpdatedBy: "default",
	}
}

// FieldError names the invalid field.
type FieldError struct{ Field, Reason string }

func (e *FieldError) Error() string { return e.Field + ": " + e.Reason }

// Validate checks every field a judge may edit.
func (c SloConfig) Validate() error {
	switch {
	case c.Service == "":
		return &FieldError{"service", "required"}
	case !(c.Objective > 0 && c.Objective < 1):
		return &FieldError{"objective", "must be between 0 and 1 (e.g. 0.999 for 99.9%)"}
	case !(c.WindowDays > 0 && c.WindowDays <= 366):
		return &FieldError{"windowDays", "must be between 1 and 366"}
	case c.BurnPolicy != PolicyAssumeHeld && c.BurnPolicy != PolicyCleanPrior:
		return &FieldError{"burnPolicy", "must be assume_held or clean_prior"}
	case len(c.Ladder) == 0:
		return &FieldError{"ladder", "needs at least one tier"}
	}
	known := map[string]bool{RuleCanary: true, RuleRateLimit: true, RuleRetry: true}
	for i, e := range c.Exclusions {
		if !known[e.ID] {
			return &FieldError{fmt.Sprintf("exclusions[%d].id", i), "unknown rule " + e.ID}
		}
	}
	for i, t := range c.Ladder {
		if !(t.Factor > 0) || !(t.LongSeconds > 0) || !(t.ShortSeconds > 0) || t.ShortSeconds > t.LongSeconds {
			return &FieldError{fmt.Sprintf("ladder[%d]", i), "factor and windows must be positive, short window no longer than long"}
		}
	}
	return nil
}

// ---- indicator ----

// Counts are request counts before and after the exclusions.
type Counts struct {
	Raw           int `json:"raw"`
	RawErrors     int `json:"rawErrors"`
	Visible       int `json:"visible"`
	VisibleErrors int `json:"visibleErrors"`
}

// ExclusionResult reports what one rule removed.
type ExclusionResult struct {
	RuleID           string  `json:"ruleId"`
	Label            string  `json:"label"`
	Match            string  `json:"match"`
	Enabled          bool    `json:"enabled"`
	Removed          int     `json:"removed"`
	ErrorRateWithout float64 `json:"errorRateWithout"`
}

// WindowBurn is one window of a tier.
type WindowBurn struct {
	Label     string  `json:"label"`
	Seconds   float64 `json:"seconds"`
	ErrorRate float64 `json:"errorRate"`
	Burn      float64 `json:"burn"`
}

// TierResult says whether a tier fires (both windows over the factor).
type TierResult struct {
	Tier   int        `json:"tier"`
	Factor float64    `json:"factor"`
	Long   WindowBurn `json:"long"`
	Short  WindowBurn `json:"short"`
	Fires  bool       `json:"fires"`
}

// Budget is the error budget for the SLO window.
type Budget struct {
	Total             float64 `json:"total"`
	Consumed          int     `json:"consumed"`
	ConsumedFraction  float64 `json:"consumedFraction"`
	RemainingFraction float64 `json:"remainingFraction"`
}

// CanaryHealth is reported separately: the canary is excluded, not ignored.
type CanaryHealth struct {
	Requests int `json:"requests"`
	Errors   int `json:"errors"`
}

// RetryAmplification compares attempts with user requests (scenario D).
type RetryAmplification struct {
	Attempts                 int     `json:"attempts"`
	Requests                 int     `json:"requests"`
	FailedAttemptRate        float64 `json:"failedAttemptRate"`
	AttemptsPerFailedRequest float64 `json:"attemptsPerFailedRequest"`
	LoadAmplification        float64 `json:"loadAmplification"`
}

// Point is one bucket of the time series.
type Point struct {
	T                int     `json:"t"`
	At               string  `json:"at"`
	VisibleErrorRate float64 `json:"visibleErrorRate"`
	RawErrorRate     float64 `json:"rawErrorRate"`
}

// WindowInfo is the observed window.
type WindowInfo struct {
	Start   string  `json:"start"`
	End     string  `json:"end"`
	Seconds float64 `json:"seconds"`
}

// Indicator is the full R1 result. Field names match the UI's Indicator type.
type Indicator struct {
	Scenario           string              `json:"scenario"`
	Service            string              `json:"service"`
	MeasuredAt         string              `json:"measuredAt"`
	Window             WindowInfo          `json:"window"`
	Objective          float64             `json:"objective"`
	AllowedErrorRate   float64             `json:"allowedErrorRate"`
	Requests           Counts              `json:"requests"`
	RawErrorRate       float64             `json:"rawErrorRate"`
	VisibleErrorRate   float64             `json:"visibleErrorRate"`
	SLI                float64             `json:"sli"`
	Exclusions         []ExclusionResult   `json:"exclusions"`
	SingleWindowBurn   float64             `json:"singleWindowBurn"`
	Tiers              []TierResult        `json:"tiers"`
	PageThreshold      float64             `json:"pageThreshold"`
	Pages              bool                `json:"pages"`
	BurnPolicy         string              `json:"burnPolicy"`
	Budget             Budget              `json:"budget"`
	CanaryHealth       *CanaryHealth       `json:"canaryHealth"`
	ShedRate           *float64            `json:"shedRate"`
	RetryAmplification *RetryAmplification `json:"retryAmplification"`
	Latency            Latency             `json:"latency"`
	Series             []Point             `json:"series"`
	ComputedAt         string              `json:"computedAt"`
	ConfigVersion      int                 `json:"configVersion"`
}

func rate(num, den float64) float64 {
	if den > 0 {
		return num / den
	}
	return 0
}

func (c SloConfig) enabled(id string) bool {
	for _, e := range c.Exclusions {
		if e.ID == id {
			return e.Enabled
		}
	}
	return false
}

func (c SloConfig) excluded(k key, off string) bool {
	on := func(id string) bool { return id != off && c.enabled(id) }
	return (on(RuleCanary) && k&kCanary != 0) || (on(RuleRateLimit) && k&kRejected != 0) || (on(RuleRetry) && k&kRetry != 0)
}

func tally(g Groups, c SloConfig, off string) Counts {
	var t Counts
	for i, n := range g {
		k := key(i)
		t.Raw += n
		if k&kFailed != 0 {
			t.RawErrors += n
		}
		if !c.excluded(k, off) {
			t.Visible += n
			if k&kFailed != 0 {
				t.VisibleErrors += n
			}
		}
	}
	return t
}

func (s Scenario) count(pred func(key) bool) int {
	sum := 0
	for i, n := range s.groups {
		if pred(key(i)) {
			sum += n
		}
	}
	return sum
}

// Compute measures the scenario against the configuration.
func Compute(s Scenario, c SloConfig, now time.Time) Indicator {
	t := tally(s.groups, c, "")
	allowed := 1 - c.Objective
	visibleRate := rate(float64(t.VisibleErrors), float64(t.Visible))

	ex := make([]ExclusionResult, 0, len(c.Exclusions))
	for _, rule := range c.Exclusions {
		var bit key
		switch rule.ID {
		case RuleCanary:
			bit = kCanary
		case RuleRateLimit:
			bit = kRejected
		default:
			bit = kRetry
		}
		without := tally(s.groups, c, rule.ID)
		ex = append(ex, ExclusionResult{RuleID: rule.ID, Label: rule.Label, Match: rule.Match, Enabled: rule.Enabled,
			Removed: s.count(func(k key) bool { return k&bit != 0 }), ErrorRateWithout: rate(float64(without.VisibleErrors), float64(without.Visible))})
	}

	// A window longer than the fixture needs an assumption about the time before it.
	windowRate := func(seconds float64) float64 {
		if c.BurnPolicy == PolicyAssumeHeld || seconds <= s.seconds {
			return visibleRate
		}
		return visibleRate * s.seconds / seconds
	}
	tiers := make([]TierResult, 0, len(c.Ladder))
	pages := false
	for _, tr := range c.Ladder {
		lr, sr := windowRate(tr.LongSeconds), windowRate(tr.ShortSeconds)
		res := TierResult{Tier: tr.Tier, Factor: tr.Factor,
			Long:  WindowBurn{Label: tr.Long, Seconds: tr.LongSeconds, ErrorRate: lr, Burn: rate(lr, allowed)},
			Short: WindowBurn{Label: tr.Short, Seconds: tr.ShortSeconds, ErrorRate: sr, Burn: rate(sr, allowed)}}
		res.Fires = res.Long.Burn >= tr.Factor && res.Short.Burn >= tr.Factor
		pages = pages || res.Fires
		tiers = append(tiers, res)
	}

	budgetTotal := allowed * s.Window.RequestsPerSecond * c.WindowDays * 86400
	canary := s.count(func(k key) bool { return k&kCanary != 0 })
	rejected := s.count(func(k key) bool { return k&kRejected != 0 })
	retries := s.count(func(k key) bool { return k&kRetry != 0 })
	failedOriginals := s.count(func(k key) bool { return k&kRetry == 0 && k&kFailed != 0 })
	failedAttempts := s.count(func(k key) bool { return k&kFailed != 0 })

	ind := Indicator{
		Scenario: s.ID, Service: c.Service, MeasuredAt: "gateway-edge",
		Window:    WindowInfo{Start: s.Window.Start, End: s.Window.End, Seconds: s.seconds},
		Objective: c.Objective, AllowedErrorRate: allowed, Requests: t,
		RawErrorRate: rate(float64(t.RawErrors), float64(t.Raw)), VisibleErrorRate: visibleRate, SLI: 1 - visibleRate,
		Exclusions: ex, SingleWindowBurn: rate(visibleRate, allowed), Tiers: tiers, Pages: pages, BurnPolicy: c.BurnPolicy,
		PageThreshold: 14.4,
		Budget: Budget{Total: budgetTotal, Consumed: t.VisibleErrors, ConsumedFraction: rate(float64(t.VisibleErrors), budgetTotal),
			RemainingFraction: math.Max(0, 1-rate(float64(t.VisibleErrors), budgetTotal))},
		Latency: s.Latency, ComputedAt: now.UTC().Format(time.RFC3339), ConfigVersion: c.Version,
	}
	if len(c.Ladder) > 0 {
		ind.PageThreshold = c.Ladder[0].Factor
	}
	if canary > 0 {
		ind.CanaryHealth = &CanaryHealth{Requests: canary, Errors: s.count(func(k key) bool { return k&kCanary != 0 && k&kFailed != 0 })}
	}
	if rejected > 0 {
		v := rate(float64(rejected), float64(t.Raw))
		ind.ShedRate = &v
	}
	if retries > 0 {
		ind.RetryAmplification = &RetryAmplification{Attempts: t.Raw, Requests: t.Raw - retries,
			FailedAttemptRate:        rate(float64(failedAttempts), float64(t.Raw)),
			AttemptsPerFailedRequest: rate(float64(failedAttempts), float64(failedOriginals)),
			LoadAmplification:        rate(float64(t.Raw), float64(t.Raw-retries))}
	}
	start, _ := time.Parse(time.RFC3339, s.Window.Start)
	for _, b := range s.buckets {
		bt := tally(b.groups, c, "")
		ind.Series = append(ind.Series, Point{T: b.t, At: start.Add(time.Duration(b.t) * time.Second).UTC().Format(time.RFC3339),
			VisibleErrorRate: rate(float64(bt.VisibleErrors), float64(bt.Visible)), RawErrorRate: rate(float64(bt.RawErrors), float64(bt.Raw))})
	}
	return ind
}

// RouteCounts returns the visible counts per route (for the observation view).
func RouteCounts(s Scenario, c SloConfig) map[string]Counts {
	out := make(map[string]Counts, len(s.byRoute))
	for r, g := range s.byRoute {
		out[r] = tally(g, c, "")
	}
	return out
}

// ConfigStore keeps the versioned SLO configuration (driven port).
type ConfigStore interface {
	// Get returns the stored config; ok is false when the service has none yet.
	Get(ctx context.Context, service string) (cfg SloConfig, ok bool, err error)
	// Put stores cfg when the stored version equals expected (0 = not stored yet)
	// and returns it with the next version. A mismatch is a CONCURRENT_UPDATE error.
	Put(ctx context.Context, cfg SloConfig, expected int) (SloConfig, error)
}
