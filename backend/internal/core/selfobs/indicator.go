package selfobs

import (
	"encoding/json"
	"fmt"

	"chabagan/internal/core/domain"
)

// IndicatorSignal feeds the indicator_burn alert (§14B alert 1: "the indicator crosses
// the page burn threshold"): the open incidents whose monitored, user-visible indicator
// crossed a page tier of the burn ladder when the detector computed it.
type IndicatorSignal struct {
	Burning []string // one line per incident, e.g. "INC-7 payments-api: tier 1 burn 142.0x / 142.0x >= 14.4x"
	Err     string   // the incident store could not be read: the alert keeps its state
}

// tierRecord mirrors the recorded detect.TierResult (decoded from JSON so it works for
// both the in-memory and the Postgres history).
type tierRecord struct {
	Tier   int     `json:"tier"`
	Factor float64 `json:"factor"`
	Fires  bool    `json:"fires"`
	Long   struct {
		Label string  `json:"label"`
		Burn  float64 `json:"burn"`
	} `json:"long"`
	Short struct {
		Label string  `json:"label"`
		Burn  float64 `json:"burn"`
	} `json:"short"`
}

// IndicatorBurning reports whether an incident's monitored indicator is still above the
// page burn threshold: its latest indicator_computed record has a firing tier, no
// recovery was verified after it, and the incident is not resolved. detail names the
// tier and both windows' burn for the alert's reason.
func IndicatorBurning(inc domain.Incident, events []domain.HistoryEvent) (burning bool, detail string) {
	if inc.Status == domain.StatusResolved {
		return false, ""
	}
	latest := -1
	for i, ev := range events {
		if ev.Type == domain.EventIndicatorComputed {
			latest = i
		}
	}
	if latest < 0 {
		return false, ""
	}
	for _, ev := range events[latest+1:] {
		if ev.Type == domain.EventRecoveryVerified {
			return false, ""
		}
	}
	raw, err := json.Marshal(events[latest].Data["tiers"])
	if err != nil {
		return false, ""
	}
	var tiers []tierRecord
	if json.Unmarshal(raw, &tiers) != nil {
		return false, ""
	}
	for _, t := range tiers {
		if t.Fires {
			return true, fmt.Sprintf("%s %s: tier %d burn %.1fx (%s) and %.1fx (%s) >= %.1fx", inc.ID, inc.Service,
				t.Tier, t.Long.Burn, t.Long.Label, t.Short.Burn, t.Short.Label, t.Factor)
		}
	}
	return false, ""
}
