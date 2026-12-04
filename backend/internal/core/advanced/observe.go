package advanced

import (
	"fmt"
	"math"
	"sort"
	"time"

	"chabagan/internal/core/detect"
)

// Config is the R8 evaluation policy. Every value is configuration, not code.
type Config struct {
	Service            string        `json:"service"`
	Objective          float64       `json:"objective"`
	Ladder             []detect.Tier `json:"ladder"`
	LatencyRoute       string        `json:"latency_route"`
	LatencyBucket      string        `json:"latency_bucket_le"` // the "fast enough" bucket, in ms
	LatencyObjective   float64       `json:"latency_objective"`
	MinEventsPerHour   float64       `json:"min_events_per_hour"` // low-traffic guard
	MerchantAlertRatio float64       `json:"merchant_alert_ratio"`
	SLOVersion         int           `json:"slo_version"`
}

// DefaultConfig derives the R8 policy from the saved SLO config (objective and ladder).
func DefaultConfig(slo detect.SloConfig) Config {
	return Config{Service: slo.Service, Objective: slo.Objective, Ladder: slo.Ladder, LatencyRoute: "/v1/payments/charge",
		LatencyBucket: "300", LatencyObjective: 0.99, MinEventsPerHour: 100, MerchantAlertRatio: 0.5, SLOVersion: slo.Version}
}

// WindowRate is the burn over one window ending at the evaluation point.
type WindowRate struct {
	Window    string  `json:"window"`
	Minutes   int     `json:"minutes"`
	Good      float64 `json:"good"`
	Total     float64 `json:"total"`
	ErrorRate float64 `json:"error_rate"`
	Burn      float64 `json:"burn"`
	NoData    int     `json:"no_data_minutes"`
	// Coverage is the share of the window the data actually spans. Below 1 the window
	// is insufficient: it is reported, never fired on (a 6 h upload cannot burn a 3 d tier).
	Coverage     float64 `json:"coverage"`
	Insufficient bool    `json:"insufficient_window,omitempty"`
}

// TierBurn is one tier of the two-window ladder on real data.
type TierBurn struct {
	Tier   int        `json:"tier"`
	Factor float64    `json:"factor"`
	Long   WindowRate `json:"long"`
	Short  WindowRate `json:"short"`
	Fires  bool       `json:"fires"`
	Action string     `json:"action,omitempty"` // page (tiers 1-2) or ticket (tiers 3-4)
}

// SLIReport is one indicator evaluated over the ladder.
type SLIReport struct {
	Name       string     `json:"name"`
	Definition string     `json:"definition"`
	Objective  float64    `json:"objective"`
	Tiers      []TierBurn `json:"tiers"`
	Pages      bool       `json:"pages"`
	Tickets    bool       `json:"tickets"`
	FiringTier int        `json:"firing_tier,omitempty"`
	FastBurn   *TierBurn  `json:"fast_burn,omitempty"`
	Assumption string     `json:"assumption,omitempty"`
	EvidenceID []string   `json:"evidence_ids"`
}

// MerchantSLI is the availability of one merchant (a slice the aggregate can hide).
type MerchantSLI struct {
	Merchant    string  `json:"merchant"`
	Good        float64 `json:"good"`
	Total       float64 `json:"total"`
	FailureRate float64 `json:"failure_rate"`
	Alert       bool    `json:"alert"`
	Reason      string  `json:"reason"`
}

// LowTraffic is a route whose volume is too low to page on.
type LowTraffic struct {
	Route       string  `json:"route"`
	RequestsPer float64 `json:"requests_last_hour"`
	Failures    float64 `json:"failures_last_hour"`
	Guarded     bool    `json:"guarded"`
	Reason      string  `json:"reason"`
}

// Gap is a stretch with no data. A gap is never read as "zero errors".
type Gap struct {
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Minutes int       `json:"minutes"`
	Alert   string    `json:"alert"`
}

// Reset is a counter reset that was handled (not read as a negative rate).
type Reset struct {
	At       time.Time `json:"at"`
	SeriesID string    `json:"series_id"`
	Labels   string    `json:"labels"`
}

// Methods compares the two budgeting methods over the last hour (Strategy, R8).
type Methods struct {
	Occurrences float64 `json:"occurrences_sli"`
	Timeslices  float64 `json:"timeslices_sli"`
	GoodMinutes int     `json:"good_minutes"`
	Minutes     int     `json:"minutes"`
	Note        string  `json:"note"`
}

// Observation is the R8 result for one scenario.
type Observation struct {
	Service      string        `json:"service"`
	Window       ObsWindow     `json:"window"`
	Availability SLIReport     `json:"availability"`
	Latency      SLIReport     `json:"latency"`
	Merchants    []MerchantSLI `json:"merchants"`
	LowTraffic   []LowTraffic  `json:"low_traffic"`
	NoData       []Gap         `json:"no_data"`
	Resets       []Reset       `json:"counter_resets"`
	Methods      Methods       `json:"methods"`
	Onset        *time.Time    `json:"onset,omitempty"`
	OnsetIndex   int           `json:"-"`
	PeakFactor   float64       `json:"traffic_at_onset_vs_median,omitempty"`
	Config       Config        `json:"config"`
}

// ObsWindow is the evaluated range.
type ObsWindow struct {
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	Points      int       `json:"points"`
	StepSeconds int       `json:"step_seconds"`
}

func ratio(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

func round(x float64, p int) float64 {
	f := math.Pow(10, float64(p))
	return math.Round(x*f) / f
}

// availability selections: user requests seen by the service's own sidecar, plus the
// failures of its dependency calls (payments-api has no fallback, so a failed ledger
// call fails the user's request; the assumption is stated in the report).
// HasSLI reports whether svc served any request in the window, as its own sidecar reports it.
// Without that there is no SLI: never "healthy" from silence.
func (s *Scenario) HasSLI(svc string) bool {
	_, served, _ := s.availability(svc)
	v, _ := served.sum(0, s.Points)
	return v > 0
}

func (s *Scenario) availability(svc string) (good, served, depFail selection) {
	good = s.selectSeries("istio_requests_total", map[string]string{"reporter": "destination", "destination_service": svc,
		"response_code": "2xx", "pod": "!", "route": "!"}, false)
	served = s.selectSeries("istio_requests_total", map[string]string{"reporter": "destination", "destination_service": svc,
		"pod": "!", "route": "!"}, false)
	depFail = s.selectSeries("istio_requests_total", map[string]string{"reporter": "source", "source_workload": svc,
		"response_code": "5xx"}, false)
	return
}

func windowRate(name string, minutes, end int, gt func(from, to int) (float64, float64, int), objective float64) WindowRate {
	from := end - minutes
	cov := 1.0
	if from < 0 {
		cov = float64(end) / float64(minutes)
		from = 0
	}
	g, total, missing := gt(from, end)
	er := ratio(total-g, total)
	return WindowRate{Window: name, Minutes: minutes, Good: round(g, 0), Total: round(total, 0), ErrorRate: round(er, 6),
		Burn: round(er/(1-objective), 2), NoData: missing, Coverage: round(cov, 3), Insufficient: cov < 1}
}

// evaluate runs the four tiers on real windows. Tiers 1-2 page; tiers 3-4 open a ticket
// (errata #11). A fast-burn pair (30m and 5m over the tier-1 factor) also pages: it
// catches a degradation that began inside the last hour, which the 1h window dilutes.
func evaluate(name, def string, cfg []detect.Tier, objective float64, end int, gt func(from, to int) (float64, float64, int)) SLIReport {
	r := SLIReport{Name: name, Definition: def, Objective: objective}
	for _, t := range cfg {
		l := windowRate(t.Long, int(t.LongSeconds/60), end, gt, objective)
		sh := windowRate(t.Short, int(t.ShortSeconds/60), end, gt, objective)
		tb := TierBurn{Tier: t.Tier, Factor: t.Factor, Long: l, Short: sh, Fires: l.Burn >= t.Factor && sh.Burn >= t.Factor && l.Total > 0 && sh.Total > 0 && !l.Insufficient && !sh.Insufficient}
		if tb.Fires {
			tb.Action = "ticket"
			if t.Tier <= 2 {
				tb.Action = "page"
			}
			if r.FiringTier == 0 {
				r.FiringTier = t.Tier
			}
			r.Pages = r.Pages || tb.Action == "page"
			r.Tickets = r.Tickets || tb.Action == "ticket"
		}
		r.Tiers = append(r.Tiers, tb)
	}
	if len(cfg) > 0 {
		f := cfg[0].Factor
		fb := TierBurn{Tier: 0, Factor: f, Long: windowRate("30m", 30, end, gt, objective), Short: windowRate("5m", 5, end, gt, objective)}
		fb.Fires = fb.Long.Burn >= f && fb.Short.Burn >= f && fb.Long.Total > 0 && !fb.Long.Insufficient
		if fb.Fires {
			fb.Action = "page"
			r.Pages = true
			if r.FiringTier == 0 || r.FiringTier > 2 {
				r.FiringTier = 1
			}
		}
		r.FastBurn = &fb
	}
	return r
}

// Observe evaluates the scenario at its last point.
func Observe(s *Scenario, cfg Config) Observation {
	n := s.Points
	o := Observation{Service: cfg.Service, Config: cfg, Window: ObsWindow{Start: s.Start, End: s.End(), Points: n, StepSeconds: int(s.Step.Seconds())}}

	good, served, dep := s.availability(cfg.Service)
	avail := func(from, to int) (float64, float64, int) {
		g, m := good.sum(from, to)
		sv, _ := served.sum(from, to)
		d, _ := dep.sum(from, to)
		return g, sv + d, m
	}
	o.Availability = evaluate("availability", fmt.Sprintf("good = 2xx reported by %s's own sidecar; total = every request it served + every failed dependency call it made", cfg.Service),
		cfg.Ladder, cfg.Objective, n, avail)
	o.Availability.Assumption = "a failed dependency call fails the user's request (no fallback on the payment path)"
	o.Availability.EvidenceID = append(append(append([]string{}, good.ids...), served.ids...), dep.ids...)

	// Latency SLI on one route: fast enough = inside the configured bucket.
	fast := s.selectSeries("istio_request_duration_milliseconds_bucket", map[string]string{"destination_service": cfg.Service, "route": cfg.LatencyRoute, "le": cfg.LatencyBucket}, false)
	all := s.selectSeries("istio_request_duration_milliseconds_bucket", map[string]string{"destination_service": cfg.Service, "route": cfg.LatencyRoute, "le": "+Inf"}, false)
	lat := func(from, to int) (float64, float64, int) {
		f, m := fast.sum(from, to)
		a, _ := all.sum(from, to)
		return f, a, m
	}
	o.Latency = evaluate("latency", fmt.Sprintf("good = %s requests answered within %sms (histogram bucket le=%s); total = every request on the route", cfg.LatencyRoute, cfg.LatencyBucket, cfg.LatencyBucket),
		cfg.Ladder, cfg.LatencyObjective, n, lat)
	o.Latency.EvidenceID = append(append([]string{}, fast.ids...), all.ids...)

	o.Merchants = merchants(s, cfg, n)
	o.LowTraffic = lowTraffic(s, cfg, n)
	o.NoData, o.Resets = gapsAndResets(s)
	o.Methods = methods(n, cfg.Objective, avail)
	o.Onset, o.OnsetIndex, o.PeakFactor = onset(s, good, served, dep)
	return o
}

func merchants(s *Scenario, cfg Config, n int) []MerchantSLI {
	byM := map[string][2]selection{}
	for _, ser := range s.Series {
		if ser.Name != "payments_requests_total" {
			continue
		}
		m := ser.Labels["merchant"]
		if _, ok := byM[m]; !ok {
			byM[m] = [2]selection{
				s.selectSeries("payments_requests_total", map[string]string{"merchant": m, "outcome": "success"}, false),
				s.selectSeries("payments_requests_total", map[string]string{"merchant": m}, false),
			}
		}
	}
	var out []MerchantSLI
	for m, sel := range byM {
		g, _ := sel[0].sum(n-60, n)
		t, _ := sel[1].sum(n-60, n)
		fr := ratio(t-g, t)
		alert := t > 0 && fr >= cfg.MerchantAlertRatio
		reason := fmt.Sprintf("%.0f of %.0f requests failed in the last hour", t-g, t)
		if alert {
			reason += fmt.Sprintf("; merchant %s is failing inside an aggregate that can still look healthy", m)
		}
		out = append(out, MerchantSLI{Merchant: m, Good: g, Total: t, FailureRate: round(fr, 4), Alert: alert, Reason: reason})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Merchant < out[j].Merchant })
	return out
}

func lowTraffic(s *Scenario, cfg Config, n int) []LowTraffic {
	routes := map[string]bool{}
	for _, ser := range s.Series {
		if ser.Name == "istio_requests_total" && ser.Labels["route"] != "" {
			routes[ser.Labels["route"]] = true
		}
	}
	var out []LowTraffic
	for r := range routes {
		all := s.selectSeries("istio_requests_total", map[string]string{"route": r}, false)
		bad := s.selectSeries("istio_requests_total", map[string]string{"route": r, "response_code": "5xx"}, false)
		t, _ := all.sum(n-60, n)
		b, _ := bad.sum(n-60, n)
		g := t < cfg.MinEventsPerHour
		reason := fmt.Sprintf("%.0f requests in the last hour", t)
		if g {
			reason += fmt.Sprintf(": below the %.0f-event minimum, so a single failure cannot page (%.0f failed); reported, not paged", cfg.MinEventsPerHour, b)
		}
		out = append(out, LowTraffic{Route: r, RequestsPer: t, Failures: b, Guarded: g, Reason: reason})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Route < out[j].Route })
	return out
}

func gapsAndResets(s *Scenario) ([]Gap, []Reset) {
	gapSteps := map[int]bool{}
	var resets []Reset
	for _, ser := range s.Series {
		in := Increase(ser, ser.Labels["metric_type"] == "gauge")
		for _, g := range in.Gaps {
			gapSteps[g] = true
		}
		for _, r := range in.Resets {
			resets = append(resets, Reset{At: s.At(r), SeriesID: ser.Labels[SeriesIDLabel], Labels: labelString(ser.Labels)})
		}
	}
	var steps []int
	for k := range gapSteps {
		steps = append(steps, k)
	}
	sort.Ints(steps)
	var gaps []Gap
	for i := 0; i < len(steps); {
		j := i
		for j+1 < len(steps) && steps[j+1] == steps[j]+1 {
			j++
		}
		gaps = append(gaps, Gap{From: s.At(steps[i]), To: s.At(steps[j]), Minutes: j - i + 1,
			Alert: "no-data alert fired: the gap is not read as zero errors, and windows that span it report their missing minutes"})
		i = j + 1
	}
	return gaps, resets
}

func labelString(l map[string]string) string {
	keys := make([]string, 0, len(l))
	for k := range l {
		if k != SeriesIDLabel {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	out := ""
	for i, k := range keys {
		if i > 0 {
			out += ","
		}
		out += k + "=" + l[k]
	}
	return out
}

func methods(n int, objective float64, gt func(from, to int) (float64, float64, int)) Methods {
	g, t, _ := gt(n-60, n)
	goodMin, mins := 0, 0
	for i := n - 60; i < n; i++ {
		mg, mt, miss := gt(i, i+1)
		if miss > 0 || mt == 0 {
			continue
		}
		mins++
		if mg/mt >= objective {
			goodMin++
		}
	}
	return Methods{Occurrences: round(ratio(g, t), 6), Timeslices: round(ratio(float64(goodMin), float64(mins)), 4), GoodMinutes: goodMin, Minutes: mins,
		Note: "Occurrences weighs every request; Timeslices counts good minutes, so a short sharp outage costs more under Timeslices"}
}

// onset is the first minute of the last sustained burst of failures (three minutes in a
// row above ten times the baseline failure ratio). The traffic factor shows whether the
// failure began at peak (a limit that binds only under load, scenario J).
func onset(s *Scenario, good, served, dep selection) (*time.Time, int, float64) {
	n := s.Points
	badAt := func(i int) (float64, float64) {
		g, _ := good.at(i)
		sv, _ := served.at(i)
		d, _ := dep.at(i)
		return sv + d - g, sv + d
	}
	// baseline: the median failure ratio over the first 60 hours
	var base []float64
	for i := 1; i < n && i < 60*60; i++ {
		b, t := badAt(i)
		if t > 0 {
			base = append(base, b/t)
		}
	}
	sort.Float64s(base)
	med := 0.0
	if len(base) > 0 {
		med = base[len(base)/2]
	}
	thr := math.Max(med*10, 0.005)
	idx := -1
	for i := n - 1; i >= 2; i-- {
		hot := true
		for k := 0; k < 3; k++ {
			b, t := badAt(i - k)
			if t == 0 || b/t < thr {
				hot = false
				break
			}
		}
		if hot {
			idx = i - 2
			// walk back to the start of this burst
			for idx > 0 {
				b, t := badAt(idx - 1)
				if t == 0 || b/t < thr {
					break
				}
				idx--
			}
			break
		}
	}
	if idx < 0 {
		return nil, -1, 0
	}
	at := s.At(idx)
	var traffic []float64
	for i := 1; i < n; i++ {
		_, t := badAt(i)
		if t > 0 {
			traffic = append(traffic, t)
		}
	}
	sort.Float64s(traffic)
	_, t := badAt(idx)
	pf := 0.0
	if len(traffic) > 0 && traffic[len(traffic)/2] > 0 {
		pf = round(t/traffic[len(traffic)/2], 2)
	}
	return &at, idx, pf
}
