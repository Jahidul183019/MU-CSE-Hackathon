package advanced

import (
	"strings"

	"chabagan/internal/core/domain"
)

// Increments is a cumulative counter turned into per-step increases.
type Increments struct {
	Values []*float64 `json:"-"`      // nil = no data at that step (never zero)
	Resets []int      `json:"resets"` // steps where the counter went down (pod restart)
	Gaps   []int      `json:"gaps"`   // steps with no sample (scrape gap)
}

// Increase converts a cumulative counter into per-step increases, the way Prometheus'
// increase() does: a drop is a reset, so the increase is the new value; a missing sample
// is a gap, and the next real sample is measured from the last real value. A gauge keeps
// its value.
func Increase(s domain.Series, gauge bool) Increments {
	out := Increments{Values: make([]*float64, len(s.Samples))}
	var prev *float64
	for i, smp := range s.Samples {
		if smp.Value == nil {
			out.Gaps = append(out.Gaps, i)
			continue
		}
		v := *smp.Value
		if gauge {
			x := v
			out.Values[i] = &x
			prev = smp.Value
			continue
		}
		var d float64
		switch {
		case prev == nil:
			d = 0 // the first point has no rate
		case v >= *prev:
			d = v - *prev
		default:
			d = v // reset: the counter restarted from zero
			out.Resets = append(out.Resets, i)
		}
		out.Values[i] = &d
		prev = smp.Value
	}
	return out
}

// Sum adds the increases in [from, to) and counts the steps with no data.
func (in Increments) Sum(from, to int) (sum float64, missing int) {
	if from < 0 {
		from = 0
	}
	if to > len(in.Values) {
		to = len(in.Values)
	}
	for i := from; i < to; i++ {
		if in.Values[i] == nil {
			missing++
			continue
		}
		sum += *in.Values[i]
	}
	return sum, missing
}

// At returns the increase at step i (0 when there is no data).
func (in Increments) At(i int) (float64, bool) {
	if i < 0 || i >= len(in.Values) || in.Values[i] == nil {
		return 0, false
	}
	return *in.Values[i], true
}

// Matches reports whether a series has every wanted label. A wanted value of "*" means
// "present"; "!" means "absent"; a value ending in "x" (like "5xx") matches a prefix.
func Matches(l domain.Labels, want map[string]string) bool {
	for k, w := range want {
		v, ok := l[k]
		switch {
		case w == "!":
			if ok {
				return false
			}
		case w == "*":
			if !ok {
				return false
			}
		case strings.HasSuffix(w, "xx") && len(w) == 3:
			if !ok || !strings.HasPrefix(v, w[:1]) {
				return false
			}
		default:
			if v != w {
				return false
			}
		}
	}
	return true
}

// selection is a set of series summed together per step.
type selection struct {
	ids  []string
	incs []Increments
}

func (s *Scenario) selectSeries(name string, want map[string]string, gauge bool) selection {
	var out selection
	for _, ser := range s.Series {
		if ser.Name != name || !Matches(ser.Labels, want) {
			continue
		}
		out.ids = append(out.ids, ser.Labels[SeriesIDLabel])
		out.incs = append(out.incs, Increase(ser, gauge))
	}
	return out
}

// at sums the selection at step i; ok is false when every member has no data there.
func (sel selection) at(i int) (float64, bool) {
	var sum float64
	any := false
	for _, in := range sel.incs {
		if v, ok := in.At(i); ok {
			sum += v
			any = true
		}
	}
	return sum, any
}

// sum adds the selection over [from, to); missing counts steps where no member had data.
func (sel selection) sum(from, to int) (float64, int) {
	var total float64
	missing := 0
	for i := from; i < to; i++ {
		v, ok := sel.at(i)
		if !ok {
			missing++
			continue
		}
		total += v
	}
	return total, missing
}

func (sel selection) empty() bool { return len(sel.incs) == 0 }
