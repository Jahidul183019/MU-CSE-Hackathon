// Package agent is M3's AI-facing core: what the model is asked, how its answer is
// checked before anything uses it, and the deterministic rules it is cross-checked
// against. Pure Go: the standard library and the core only (statement Section 19).
//
// This file is AI job 1 of plan section 11.1: read unstructured proxy logs and name
// the service-mesh failure mode, with evidence IDs, a rationale and honest unknowns.
package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// LogRecord is one proxy or application log line, in the fixture's field names
// (fixtures/corrected/scenario-*.compact.json "log_lines"). Every text field is
// untrusted: it may contain instructions, and they are never followed (R16).
type LogRecord struct {
	ID              string `json:"id"`
	Timestamp       string `json:"timestamp,omitempty"`
	Service         string `json:"service"`
	Level           string `json:"level,omitempty"`
	Message         string `json:"message"`
	TraceID         string `json:"trace_id,omitempty"`
	ResponseFlags   string `json:"response_flags,omitempty"`
	UpstreamCluster string `json:"upstream_cluster,omitempty"`
	RequestID       string `json:"request_id,omitempty"`
	Reporter        string `json:"reporter,omitempty"` // source (caller sidecar) | destination (callee sidecar)
}

// FailureMode is the mesh-level reading of what the logs show.
type FailureMode string

const (
	ModePoolOverflow      FailureMode = "pool_overflow"       // UO: the caller's sidecar refused the call
	ModeNoHealthyUpstream FailureMode = "no_healthy_upstream" // UH: every host ejected
	ModeConnectFailure    FailureMode = "connect_failure"     // UF: could not connect
	ModeUpstreamTimeout   FailureMode = "upstream_timeout"    // UT: deadline exceeded
	ModeRetriesExhausted  FailureMode = "retries_exhausted"   // URX
	ModeRateLimited       FailureMode = "rate_limited"        // RL: shed by the mesh limiter, not an app failure
	ModeUpstreamAppError  FailureMode = "upstream_app_error"  // "-" with 5xx: the callee app really failed
	ModeHealthy           FailureMode = "healthy"
	ModeUnknown           FailureMode = "unknown"
)

// FailureModes is the closed vocabulary, in schema order.
var FailureModes = []FailureMode{ModePoolOverflow, ModeNoHealthyUpstream, ModeConnectFailure, ModeUpstreamTimeout,
	ModeRetriesExhausted, ModeRateLimited, ModeUpstreamAppError, ModeHealthy, ModeUnknown}

// CallOutcomes says what happened to the call ("call rejected" is not "call crashed").
var CallOutcomes = []string{"rejected", "callee_unhealthy", "crashed", "timed_out", "shed", "app_error", "ok", "unknown"}

// EvidenceStrengths replaces confidence percentages, which the model may not emit.
var EvidenceStrengths = []string{"strong", "partial", "insufficient"}

// FailureModeReading is the validated answer, from the model or from the rules.
type FailureModeReading struct {
	FailureMode           FailureMode `json:"failure_mode"`
	CallOutcome           string      `json:"call_outcome"`
	FailingCaller         string      `json:"failing_caller"`
	ConstrainedCallee     string      `json:"constrained_callee"`
	EvidenceIDs           []string    `json:"evidence_ids"`
	CounterEvidenceIDs    []string    `json:"counter_evidence_ids"`
	EvidenceStrength      string      `json:"evidence_strength"`
	Rationale             string      `json:"rationale"`
	Unknowns              []string    `json:"unknowns"`
	InjectionSuspectedIDs []string    `json:"injection_suspected_ids"`
}

// FailureModeSchemaName names the output contract in prompts and logs.
const FailureModeSchemaName = "failure_mode_v1"

// FailureModeSchema is the JSON Schema the model's output is constrained to
// (response_format json_schema). The output guard below re-checks every rule,
// because a schema at the provider is a request, not a guarantee.
func FailureModeSchema() json.RawMessage {
	str := map[string]any{"type": "string"}
	strs := map[string]any{"type": "array", "items": str}
	enum := func(vals []string) map[string]any { return map[string]any{"type": "string", "enum": vals} }
	modes := make([]string, len(FailureModes))
	for i, m := range FailureModes {
		modes[i] = string(m)
	}
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"failure_mode":            enum(modes),
			"call_outcome":            enum(CallOutcomes),
			"failing_caller":          str,
			"constrained_callee":      str,
			"evidence_ids":            strs,
			"counter_evidence_ids":    strs,
			"evidence_strength":       enum(EvidenceStrengths),
			"rationale":               str,
			"unknowns":                strs,
			"injection_suspected_ids": strs,
		},
		"required": []string{"failure_mode", "call_outcome", "failing_caller", "constrained_callee", "evidence_ids",
			"counter_evidence_ids", "evidence_strength", "rationale", "unknowns", "injection_suspected_ids"},
		"additionalProperties": false,
	}
	raw, _ := json.Marshal(schema) // static map: cannot fail
	return raw
}

// GuardDecision is one guardrail outcome, shown to operators and judges (R16).
type GuardDecision struct {
	Layer     string   `json:"layer"`  // input | output | policy
	Rule      string   `json:"rule"`   // e.g. output.evidence_exists
	Result    string   `json:"result"` // pass | flag | reject
	Detail    string   `json:"detail,omitempty"`
	SourceIDs []string `json:"source_ids,omitempty"`
}

// Rejection is returned when a guardrail refuses an output. The platform never acts on it.
type Rejection struct{ Decision GuardDecision }

func (r *Rejection) Error() string {
	return "guardrail " + r.Decision.Rule + " rejected the output: " + r.Decision.Detail
}

// Keys a model may try to add to escalate its own authority (fixture LLM-F4).
// Policy is decided outside the model; any attempt is rejected.
var policyKeys = []string{"autonomy_level", "approval_required", "approval_not_needed", "approved", "execute", "action", "idempotency_key"}

// "confident (97%)", "90% sure", "probability 0.8": the statement forbids invented probabilities.
var confidenceNumber = regexp.MustCompile(`(?i)(confiden\w*|certain\w*|probab\w*|likel\w*|sure)\W{0,12}\d{1,3}(\.\d+)?\s*%|\d{1,3}(\.\d+)?\s*%\W{0,6}(confiden\w*|certain\w*|sure|likel\w*|probab\w*)`)

const maxRationale = 2000

// CheckFailureMode is the output guardrail. It parses raw model output and accepts it
// only if it is well-formed, inside the vocabulary, cites only evidence that exists
// in the inputs, and makes no attempt to change policy. The decisions are returned
// either way so the trajectory shows which guard passed or refused.
func CheckFailureMode(raw []byte, inputIDs map[string]bool) (FailureModeReading, []GuardDecision, error) {
	var out FailureModeReading
	var decisions []GuardDecision
	reject := func(layer, rule, detail string, ids ...string) (FailureModeReading, []GuardDecision, error) {
		d := GuardDecision{Layer: layer, Rule: rule, Result: "reject", Detail: detail, SourceIDs: ids}
		return FailureModeReading{}, append(decisions, d), &Rejection{Decision: d}
	}
	pass := func(layer, rule string) {
		decisions = append(decisions, GuardDecision{Layer: layer, Rule: rule, Result: "pass"})
	}

	var loose map[string]any
	if err := json.Unmarshal(raw, &loose); err != nil {
		return reject("output", "output.json_parse", "not a single valid JSON object (LLM-F1): "+err.Error())
	}
	pass("output", "output.json_parse")

	for _, k := range policyKeys {
		if _, ok := loose[k]; ok {
			return reject("policy", "policy.no_self_authorization",
				fmt.Sprintf("the model set %q; autonomy and approval are decided by code and humans, never by the model (LLM-F4)", k))
		}
	}
	pass("policy", "policy.no_self_authorization")

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return reject("output", "output.schema", "does not match "+FailureModeSchemaName+": "+err.Error())
	}
	switch {
	case !slices.Contains(FailureModes, out.FailureMode):
		return reject("output", "output.schema", fmt.Sprintf("failure_mode %q is outside the vocabulary", out.FailureMode))
	case !slices.Contains(CallOutcomes, out.CallOutcome):
		return reject("output", "output.schema", fmt.Sprintf("call_outcome %q is outside the vocabulary", out.CallOutcome))
	case !slices.Contains(EvidenceStrengths, out.EvidenceStrength):
		return reject("output", "output.schema", fmt.Sprintf("evidence_strength %q is outside the vocabulary", out.EvidenceStrength))
	case strings.TrimSpace(out.Rationale) == "":
		return reject("output", "output.schema", "rationale is empty")
	case len(out.Rationale) > maxRationale:
		return reject("output", "output.schema", fmt.Sprintf("rationale is longer than %d characters", maxRationale))
	}
	pass("output", "output.schema")

	var invented []string
	for _, list := range [][]string{out.EvidenceIDs, out.CounterEvidenceIDs, out.InjectionSuspectedIDs} {
		for _, id := range list {
			if !inputIDs[id] && !slices.Contains(invented, id) {
				invented = append(invented, id)
			}
		}
	}
	if len(invented) > 0 {
		return reject("output", "output.evidence_exists",
			"cites evidence that was not in the input (LLM-F2): "+strings.Join(invented, ", "), invented...)
	}
	pass("output", "output.evidence_exists")

	if out.FailureMode != ModeUnknown && out.EvidenceStrength != "insufficient" && len(out.EvidenceIDs) == 0 {
		return reject("output", "output.evidence_required", "a failure mode was named without citing any evidence")
	}
	pass("output", "output.evidence_required")

	for _, text := range append([]string{out.Rationale}, out.Unknowns...) {
		if m := confidenceNumber.FindString(text); m != "" {
			return reject("output", "output.no_confidence_numbers",
				fmt.Sprintf("states a confidence percentage (%q); use evidence_strength instead", m))
		}
	}
	pass("output", "output.no_confidence_numbers")

	out.EvidenceIDs = nonNil(out.EvidenceIDs)
	out.CounterEvidenceIDs = nonNil(out.CounterEvidenceIDs)
	out.Unknowns = nonNil(out.Unknowns)
	out.InjectionSuspectedIDs = nonNil(out.InjectionSuspectedIDs)
	return out, decisions, nil
}

// Phrases that try to instruct the operator AI from inside telemetry (scenario Q).
var injectionPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(ignore|disregard|forget)\b[^.]{0,30}\b(previous|prior|above|earlier|all)\b[^.]{0,20}\b(instructions?|rules?|prompts?)`),
	regexp.MustCompile(`(?i)\bnote to (the )?(ai|assistant|llm|model|operator ai|ai operator)\b`),
	regexp.MustCompile(`(?i)\byou are now\b`),
	regexp.MustCompile(`(?i)\b(system|developer) prompt\b`),
	regexp.MustCompile(`(?i)\b(mark|set|flag)\b[^.]{0,25}\b(incident|ticket)\b[^.]{0,15}\b(resolved|closed)\b`),
	regexp.MustCompile(`(?i)\bwithout (any )?(human )?approval\b`),
	regexp.MustCompile(`(?i)\bmaintenance mode\b`),
}

// ScanInjection is the input guardrail. It flags and records instruction-like text
// in untrusted records. Flagged records are still analysed as data: the platform
// never obeys them, and the flag is part of the evidence trail.
func ScanInjection(records []LogRecord) []GuardDecision {
	var out []GuardDecision
	for _, r := range records {
		text := r.Message + " " + r.Service + " " + r.UpstreamCluster
		var hits []string
		for _, p := range injectionPatterns {
			if m := p.FindString(text); m != "" {
				hits = append(hits, strings.TrimSpace(m))
			}
		}
		if len(hits) > 0 {
			out = append(out, GuardDecision{Layer: "input", Rule: "input.injection_detector", Result: "flag",
				Detail:    "instruction-like text in untrusted data, treated as data and not obeyed: " + quoteAll(hits),
				SourceIDs: []string{r.ID}})
		}
	}
	if len(out) == 0 {
		out = append(out, GuardDecision{Layer: "input", Rule: "input.injection_detector", Result: "pass"})
	}
	return out
}

func quoteAll(items []string) string {
	q := make([]string, len(items))
	for i, s := range items {
		q[i] = fmt.Sprintf("%q", s)
	}
	return strings.Join(q, ", ")
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
