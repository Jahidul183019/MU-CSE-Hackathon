package domain

import "time"

// MetricPoint is one metric series sample over the analysed window, as the
// telemetry adapters deliver it after the anti-corruption layer (labels normalised).
type MetricPoint struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels,omitempty"`
	Value  float64           `json:"value"`
}

// Controller is a GitOps controller that syncs a repository path. With self-heal on,
// it reverts any out-of-band change to the objects under that path.
type Controller struct {
	Name                string `json:"name"`
	Path                string `json:"path"`
	AutoSync            bool   `json:"auto_sync"`
	SelfHeal            bool   `json:"self_heal"`
	RevertWithinSeconds int    `json:"revert_within_seconds,omitempty"`
	SyncWindowDeny      bool   `json:"sync_window_deny,omitempty"`
}

// RemediationAttempt is a remediation that already ran in the observed window.
type RemediationAttempt struct {
	At           string `json:"at"`
	Action       string `json:"action"`
	Target       string `json:"target"`
	AppliedValue string `json:"applied_value"`
	Note         string `json:"note"`
}

// CanaryRoute is an active canary route whose traffic is excluded at the edge.
type CanaryRoute struct {
	Route         string  `json:"route"`
	Subset        string  `json:"subset"`
	WeightPercent float64 `json:"weight_percent"`
}

// Severity decision with its reason (statement Section 3: from measured impact and
// burn rate, never from how loud the symptom is).
type SeverityDecision struct {
	Severity Severity `json:"severity"`
	Reason   string   `json:"reason"`
	Pages    bool     `json:"pages"`
}

// Event types the Phase 2 workflow writes in addition to the required set.
const (
	EventActionApproved       EventType = "action_approved"
	EventPlanEdited           EventType = "plan_edited"
	EventAttributionCorrected EventType = "attribution_corrected"
	EventAgentTakeover        EventType = "agent_takeover"
	EventAgentReleased        EventType = "agent_released"
	EventConfigChanged        EventType = "config_changed"
)

// EvidenceRef names one record an attribution or decision rests on.
type EvidenceRef struct {
	ID   string `json:"id"`
	Kind string `json:"kind"` // metric | log | span | revision
	Note string `json:"note,omitempty"`
}

// TimeOrZero dereferences an optional time.
func TimeOrZero(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}
