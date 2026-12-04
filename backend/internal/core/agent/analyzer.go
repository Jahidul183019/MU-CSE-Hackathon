package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// Input bounds: protect latency, cost and the prompt.
const (
	MaxRecords       = 50
	maxMessageBytes  = 8 << 10
	maxIDLen         = 64
	minRepairBudget  = 5 * time.Second // a repair attempt is made only if this much time remains
	defaultLogBudget = 20 * time.Second
)

// Analyzer runs AI job 1 (log -> failure mode) with every guardrail around it.
//
// Order: input guard -> live model (Primary) -> output guard -> one repair attempt
// with the rejection reason -> Fallbacks in order (recorded answers, then rules).
// Every answer, whoever produced it, passes the same output guard and is
// cross-checked against the flag table. Disagreement goes to a human.
type Analyzer struct {
	Primary    ports.Reasoning   // the live model; nil when DEMO_MODE is on or no key is configured
	PrimaryOff string            // why Primary is nil: demo_mode | not_configured
	Fallbacks  []ports.Reasoning // tried in order when the primary is off, fails or is rejected
	Budget     time.Duration     // the most time the primary may take, repair included
}

// LogReading is the API answer: the reading plus everything needed to trust it.
type LogReading struct {
	Task          string             `json:"task"`
	IncidentID    string             `json:"incident_id,omitempty"`
	InputDigest   string             `json:"input_digest"`
	Records       int                `json:"records"`
	Reading       FailureModeReading `json:"reading"`
	DecidedBy     string             `json:"decided_by"` // ai | rules
	Adapter       string             `json:"adapter"`    // claude | recorded | rules
	Model         string             `json:"model,omitempty"`
	NeedsReview   bool               `json:"needs_review"`
	ReviewReasons []string           `json:"review_reasons"`
	CrossCheck    CrossCheck         `json:"cross_check"`
	Fallback      *Fallback          `json:"fallback,omitempty"`
	Guardrails    []GuardDecision    `json:"guardrails"`
	Attempts      int                `json:"model_attempts"`
	TokensUsed    int                `json:"tokens_used"`
	Cached        bool               `json:"cached"`
	Timing        Timing             `json:"timing"`
}

// CrossCheck compares the answer with the deterministic flag table.
type CrossCheck struct {
	FlagTableMode FailureMode `json:"flag_table_mode"`
	Agrees        bool        `json:"agrees"`
}

// Fallback says why the live model did not decide (shown as the "AI unavailable" banner).
type Fallback struct {
	From   string `json:"from"`
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
}

// Timing is measured per request (labelled "measured" wherever it is reported).
type Timing struct {
	TotalMS int64 `json:"total_ms"`
	ModelMS int64 `json:"model_ms"`
}

// BuildLogRequest turns records into a Reasoning request. Each record becomes one
// untrusted block, serialised compactly (fewer input tokens, lower latency).
func BuildLogRequest(incidentID string, recs []LogRecord) domain.ReasoningRequest {
	in := make([]domain.UntrustedText, len(recs))
	for i, r := range recs {
		raw, _ := json.Marshal(r) // plain struct of strings: cannot fail
		in[i] = domain.UntrustedText{SourceID: r.ID, Text: string(raw)}
	}
	return domain.ReasoningRequest{Task: domain.TaskLogFailureMode, IncidentID: domain.IncidentID(incidentID),
		Inputs: in, Schema: FailureModeSchemaName, MaxTokens: 2048}
}

// RequestKey is a stable digest of what the model is asked (task, schema, inputs).
// It keys the response cache and the recorded DEMO_MODE answers.
func RequestKey(req domain.ReasoningRequest) string {
	h := sha256.New()
	h.Write([]byte(string(req.Task) + "\x00" + req.Schema + "\x00"))
	for _, in := range req.Inputs {
		h.Write([]byte(in.SourceID + "\x00" + in.Text + "\x00"))
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// ValidateRecords checks the request fields before any model is called.
func ValidateRecords(recs []LogRecord) error {
	if len(recs) == 0 {
		return domain.ErrValidation("logs", "send at least one log record")
	}
	if len(recs) > MaxRecords {
		return domain.ErrValidation("logs", "at most "+strconv.Itoa(MaxRecords)+" records per request")
	}
	seen := map[string]bool{}
	for i, r := range recs {
		field := "logs[" + strconv.Itoa(i) + "]"
		switch {
		case r.ID == "":
			return domain.ErrValidation(field+".id", "is required")
		case len(r.ID) > maxIDLen:
			return domain.ErrValidation(field+".id", "is longer than "+strconv.Itoa(maxIDLen)+" characters")
		case seen[r.ID]:
			return domain.ErrValidation(field+".id", "duplicates "+r.ID)
		case r.Message == "":
			return domain.ErrValidation(field+".message", "is required")
		case len(r.Message) > maxMessageBytes:
			return domain.ErrValidation(field+".message", "is longer than 8 KiB")
		}
		seen[r.ID] = true
	}
	return nil
}

// ReadLogs answers "what failure mode do these logs show?".
func (a *Analyzer) ReadLogs(ctx context.Context, incidentID string, recs []LogRecord) (*LogReading, error) {
	if err := ValidateRecords(recs); err != nil {
		return nil, err
	}
	start := time.Now()
	ids := make(map[string]bool, len(recs))
	for _, r := range recs {
		ids[r.ID] = true
	}
	req := BuildLogRequest(incidentID, recs)
	out := &LogReading{Task: string(req.Task), IncidentID: incidentID, InputDigest: RequestKey(req), Records: len(recs),
		Guardrails: ScanInjection(recs), ReviewReasons: []string{}}
	rules := ReadByFlags(recs)

	decided := false
	if a.Primary != nil {
		budget := a.Budget
		if budget <= 0 {
			budget = defaultLogBudget
		}
		pctx, cancel := context.WithTimeout(ctx, budget)
		decided = a.attempt(pctx, a.Primary, req, ids, out, true)
		cancel()
	} else {
		out.Fallback = &Fallback{From: "live", Reason: a.PrimaryOff,
			Detail: map[string]string{"demo_mode": "DEMO_MODE=true: recorded answers, then the rules",
				"not_configured": "neither CLAUDE_API_KEY nor GEMINI_API_KEYS is set"}[a.PrimaryOff]}
	}
	for _, fb := range a.Fallbacks {
		if decided {
			break
		}
		decided = a.attempt(ctx, fb, req, ids, out, false)
	}
	if !decided {
		return nil, &domain.Error{Code: domain.CodeAIUnavailable, Message: "no reasoning adapter produced a valid answer",
			Detail: "the input is unchanged; retry, or review the logs manually", Context: map[string]any{"input_preserved": true}}
	}

	out.CrossCheck = CrossCheck{FlagTableMode: rules.FailureMode, Agrees: rules.FailureMode == out.Reading.FailureMode}
	if out.Reading.FailureMode == ModeUnknown || out.Reading.EvidenceStrength == "insufficient" {
		out.ReviewReasons = append(out.ReviewReasons, "evidence is insufficient to name a failure mode")
	}
	if !out.CrossCheck.Agrees {
		out.ReviewReasons = append(out.ReviewReasons,
			fmt.Sprintf("the %s answer (%s) differs from the flag table (%s)", out.DecidedBy, out.Reading.FailureMode, rules.FailureMode))
	}
	out.NeedsReview = len(out.ReviewReasons) > 0 // injection flags are recorded in guardrails; they never change the answer
	out.Timing.TotalMS = time.Since(start).Milliseconds()
	return out, nil
}

// attempt calls one adapter and applies the output guard. For the live model it
// allows one repair: the rejection reason is sent back once, if time remains.
func (a *Analyzer) attempt(ctx context.Context, r ports.Reasoning, req domain.ReasoningRequest, ids map[string]bool,
	out *LogReading, live bool) bool {
	tries := 1
	if live {
		tries = 2
	}
	for i := 0; i < tries; i++ {
		if i > 0 {
			if dl, ok := ctx.Deadline(); ok && time.Until(dl) < minRepairBudget {
				break
			}
		}
		if live {
			out.Attempts++
		}
		res, err := r.Reason(ctx, req)
		out.Timing.ModelMS += res.Latency.Milliseconds()
		out.TokensUsed += res.TokensUsed
		if err != nil {
			if errors.Is(err, ErrNoRecording) {
				return false // a recording miss is not a failure; try the next adapter
			}
			if out.Fallback == nil {
				out.Fallback = &Fallback{From: r.Name(), Reason: reasonOf(err), Detail: detailOf(err)}
			}
			return false
		}
		reading, decisions, gerr := CheckFailureMode(res.Output, ids)
		out.Guardrails = append(out.Guardrails, tag(decisions, r.Name())...)
		if gerr != nil {
			var rej *Rejection
			if errors.As(gerr, &rej) {
				req.RepairHint = "Your previous output was rejected by guardrail " + rej.Decision.Rule + ": " +
					rej.Decision.Detail + ". Return a corrected JSON object."
			}
			if out.Fallback == nil || i == tries-1 {
				out.Fallback = &Fallback{From: r.Name(), Reason: "output_rejected", Detail: gerr.Error()}
			}
			continue
		}
		out.Reading, out.Adapter, out.Model, out.Cached = reading, res.Adapter, res.Model, res.Cached
		out.DecidedBy = "ai"
		if res.Adapter == "rules" {
			out.DecidedBy = "rules"
		}
		if live {
			out.Fallback = nil // a repaired answer counts as the model's
		}
		return true
	}
	return false
}

// ErrNoRecording is returned by the recorded adapter when it has no answer for a request.
var ErrNoRecording = errors.New("no recorded answer for this input")

func tag(ds []GuardDecision, adapter string) []GuardDecision {
	for i := range ds {
		ds[i].Detail = joinNonEmpty("["+adapter+"]", ds[i].Detail)
	}
	return ds
}

func joinNonEmpty(a, b string) string {
	if b == "" {
		return a
	}
	return a + " " + b
}

func reasonOf(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if de, ok := domain.AsError(err); ok {
		if r, ok := de.Context["reason"].(string); ok {
			return r
		}
		return string(de.Code)
	}
	return "error"
}

func detailOf(err error) string {
	if de, ok := domain.AsError(err); ok {
		return de.Message
	}
	return err.Error()
}
