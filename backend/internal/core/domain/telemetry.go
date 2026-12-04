package domain

import "time"

// Telemetry types returned by the MetricsQuery, LogQuery and TraceQuery ports.
// Fixture adapters and live adapters (Prometheus, Loki, Tempo) return the same shapes.
// Vendor naming (for example http.status_code vs http.response.status_code) is
// normalised in each adapter's anti-corruption layer, never in the core.

// Labels are normalised metric or span labels.
type Labels map[string]string

// Sample is one point. A nil Value is a gap (no data), which is never zero.
type Sample struct {
	At    time.Time `json:"at"`
	Value *float64  `json:"value"`
}

// Series is a labelled time series.
type Series struct {
	Name    string   `json:"name"`
	Labels  Labels   `json:"labels"`
	Samples []Sample `json:"samples"`
}

// MetricQuery asks for a range of a series. Expr is PromQL for the live adapter and
// the adapter's filter language for fixtures.
type MetricQuery struct {
	Expr  string        `json:"expr"`
	Start time.Time     `json:"start"`
	End   time.Time     `json:"end"`
	Step  time.Duration `json:"step"`
}

// LogLine is one proxy or application log record. Message is untrusted text: it is
// never interpreted as an instruction (R16).
type LogLine struct {
	ID         string            `json:"id"`
	At         time.Time         `json:"at"`
	Service    string            `json:"service"`
	Level      string            `json:"level"`
	Message    string            `json:"message"`
	TraceID    string            `json:"trace_id,omitempty"`
	Attributes map[string]string `json:"attributes,omitempty"`
}

// LogQueryRequest is LogQL for the live adapter and a filter for fixtures.
type LogQueryRequest struct {
	Expr  string    `json:"expr"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Limit int       `json:"limit"`
}

// Span is one trace span. Kind is CLIENT or SERVER. A 503 on a CLIENT span means
// "my call was rejected", not "the callee crashed".
type Span struct {
	ID           string            `json:"id"`
	TraceID      string            `json:"trace_id"`
	SpanID       string            `json:"span_id"`
	ParentSpanID string            `json:"parent_span_id,omitempty"`
	Service      string            `json:"service"`
	Kind         string            `json:"kind"`
	StatusCode   int               `json:"status_code"`
	Start        time.Time         `json:"start"`
	Duration     time.Duration     `json:"duration"`
	Attributes   map[string]string `json:"attributes,omitempty"`
}

// SpanQuery is TraceQL for the live adapter and a filter for fixtures.
type SpanQuery struct {
	Expr  string    `json:"expr"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Limit int       `json:"limit"`
}

// ChangeSource is one of the four change feeds (R11).
type ChangeSource string

const (
	ChangeSourceGit         ChangeSource = "git"
	ChangeSourceGitOps      ChangeSource = "gitops"
	ChangeSourceK8sAudit    ChangeSource = "k8s_audit"
	ChangeSourceFeatureFlag ChangeSource = "feature_flag"
)

// ChangeEvent is one configuration change. Commit, merge and sync times are kept
// separate (errata #10). Message text is untrusted data.
type ChangeEvent struct {
	ID            string       `json:"id"`
	Source        ChangeSource `json:"source"`
	Repository    string       `json:"repository,omitempty"`
	ObjectKind    string       `json:"object_kind"`
	ObjectName    string       `json:"object_name"`
	Namespace     string       `json:"namespace,omitempty"`
	Path          string       `json:"path,omitempty"`
	Field         string       `json:"field,omitempty"`
	PreviousValue string       `json:"previous_value,omitempty"`
	CurrentValue  string       `json:"current_value,omitempty"`
	CommitSHA     string       `json:"commit_sha,omitempty"`
	Author        string       `json:"author,omitempty"`
	MergedBy      string       `json:"merged_by,omitempty"`
	IsBot         bool         `json:"is_bot"`
	Signed        bool         `json:"signed"`
	IsEmergency   bool         `json:"is_emergency"`
	ChangeRecord  string       `json:"change_record,omitempty"`
	Message       string       `json:"message,omitempty"`
	// Verb is the Kubernetes audit verb (get, patch, update…); read verbs change nothing.
	Verb string `json:"verb,omitempty"`
	// ActorKind separates who made the change (R10): human, bot, service_account or unknown.
	ActorKind   string     `json:"actor_kind,omitempty"`
	CommittedAt *time.Time `json:"committed_at,omitempty"`
	MergedAt    *time.Time `json:"merged_at,omitempty"`
	SyncedAt    *time.Time `json:"synced_at,omitempty"`
}

// LiveAt is when the change took effect: the latest of commit, merge and sync.
// The human-recency guard uses it, so it errs on the safe side (FR-R2).
// It reports false when the event carries no time at all.
func (c ChangeEvent) LiveAt() (time.Time, bool) {
	var live time.Time
	found := false
	for _, t := range []*time.Time{c.CommittedAt, c.MergedAt, c.SyncedAt} {
		if t != nil && (!found || t.After(live)) {
			live, found = *t, true
		}
	}
	return live, found
}

// ChangeFilter selects change events.
type ChangeFilter struct {
	Since      time.Time      `json:"since"`
	Until      time.Time      `json:"until"`
	ObjectKind string         `json:"object_kind,omitempty"`
	ObjectName string         `json:"object_name,omitempty"`
	Sources    []ChangeSource `json:"sources,omitempty"`
}
