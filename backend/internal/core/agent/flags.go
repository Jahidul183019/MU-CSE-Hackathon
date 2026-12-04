package agent

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// The deterministic reading: Envoy response_flags x reporter (plan section 6.4, FR-A2).
// It is the fallback when the model is unavailable, and the cross-check for every
// model answer: when the two disagree, the reading goes to a human (NEEDS_REVIEW).

type flagRule struct {
	mode    FailureMode
	outcome string
	meaning string
}

var flagTable = map[string]flagRule{
	"UO":  {ModePoolOverflow, "rejected", "connection pool or pending-request overflow: the caller's sidecar refused the call"},
	"UH":  {ModeNoHealthyUpstream, "callee_unhealthy", "no healthy upstream: every host of the callee is ejected or not ready"},
	"UF":  {ModeConnectFailure, "crashed", "upstream connect failure: the callee could not be reached"},
	"UT":  {ModeUpstreamTimeout, "timed_out", "upstream request timeout: the deadline expired"},
	"URX": {ModeRetriesExhausted, "crashed", "retries or connect attempts exhausted on top of an underlying failure"},
	"RL":  {ModeRateLimited, "shed", "shed by the mesh rate limiter: not an application failure"},
}

// Text signals used when a record has no response_flags (OTLP and verbose formats).
var textSignals = []struct {
	needle string
	flag   string
}{
	{"reset reason: overflow", "UO"},
	{"upstream_rq_pending_overflow", "UO"},
	{"no healthy upstream", "UH"},
	{"upstream request timeout", "UT"},
	{"local_rate_limited", "RL"},
	{"x-envoy-ratelimited", "RL"},
	{"retry exhausted", "URX"},
	{"connection failure", "UF"},
	{"connection refused", "UF"},
}

type classified struct {
	rec     LogRecord
	flag    string // effective flag, "" when none
	mode    FailureMode
	outcome string
	status  int
	why     string
	byText  bool
}

func classify(r LogRecord) classified {
	c := classified{rec: r, status: statusOf(r.Message)}
	flag := strings.ToUpper(strings.TrimSpace(r.ResponseFlags))
	if flag == "" || flag == "-" {
		low := strings.ToLower(r.Message)
		for _, s := range textSignals {
			if strings.Contains(low, s.needle) {
				flag, c.byText = s.flag, true
				break
			}
		}
	}
	if rule, ok := flagTable[flag]; ok {
		c.flag, c.mode, c.outcome, c.why = flag, rule.mode, rule.outcome, rule.meaning
		return c
	}
	if crashLoop.MatchString(r.Message) {
		c.mode, c.outcome, c.why, c.byText = ModeUpstreamAppError, "crashed", "the workload is crash-looping: a pod failure, not a mesh limit", true
		return c
	}
	switch {
	case c.status >= 500 || strings.EqualFold(r.Level, "error"):
		c.mode, c.outcome, c.why = ModeUpstreamAppError, "app_error", "a 5xx or error with no mesh flag: the application itself failed"
	case c.status >= 200 && c.status < 400:
		c.mode, c.outcome, c.why = ModeHealthy, "ok", "served successfully"
	default:
		c.mode, c.outcome, c.why = ModeUnknown, "unknown", "no flag, status or known signal"
	}
	return c
}

// ReadByFlags turns log records into a reading using only the flag table.
func ReadByFlags(records []LogRecord) FailureModeReading {
	cs := make([]classified, len(records))
	counts := map[FailureMode]int{}
	var order []FailureMode
	for i, r := range records {
		cs[i] = classify(r)
		m := cs[i].mode
		if m == ModeHealthy || m == ModeUnknown {
			continue
		}
		if counts[m] == 0 {
			order = append(order, m)
		}
		counts[m]++
	}
	out := FailureModeReading{EvidenceIDs: []string{}, CounterEvidenceIDs: []string{}, Unknowns: []string{}, InjectionSuspectedIDs: []string{}}
	for _, d := range ScanInjection(records) {
		if d.Result == "flag" {
			out.InjectionSuspectedIDs = append(out.InjectionSuspectedIDs, d.SourceIDs...)
		}
	}

	if len(order) == 0 { // nothing failing
		healthy := 0
		for _, c := range cs {
			if c.mode == ModeHealthy {
				healthy++
				out.EvidenceIDs = append(out.EvidenceIDs, c.rec.ID)
			}
		}
		if healthy == 0 {
			out.FailureMode, out.CallOutcome, out.EvidenceStrength = ModeUnknown, "unknown", "insufficient"
			out.Rationale = "No record carries a mesh response flag, a status code or a known failure signal, so the failure mode cannot be read from these logs."
			out.Unknowns = []string{"response_flags or status codes for the failing requests", "proxy logs from the caller's sidecar (reporter=source)"}
			out.EvidenceIDs = []string{}
			return out
		}
		out.FailureMode, out.CallOutcome, out.EvidenceStrength = ModeHealthy, "ok", strength(healthy)
		out.Rationale = fmt.Sprintf("%d record(s) show requests served successfully and none carries a failure flag (%s).", healthy, strings.Join(out.EvidenceIDs, ", "))
		return out
	}

	best := order[0]
	for _, m := range order[1:] {
		if counts[m] > counts[best] {
			best = m
		}
	}
	var first classified
	for _, c := range cs {
		if c.mode == best {
			if len(out.EvidenceIDs) == 0 {
				first = c
			}
			out.EvidenceIDs = append(out.EvidenceIDs, c.rec.ID)
		}
	}
	out.FailureMode, out.CallOutcome = best, first.outcome
	out.FailingCaller, out.ConstrainedCallee = callerCallee(first)
	if out.CallOutcome == "crashed" && out.FailureMode == ModeUpstreamAppError { // the reporting pod itself is failing
		out.FailingCaller, out.ConstrainedCallee = "", first.rec.Service
	}
	if out.FailureMode == ModeRateLimited { // shed at the edge: the reporting service did the shedding
		out.ConstrainedCallee = first.rec.Service
		out.FailingCaller = ""
	}
	for _, c := range cs {
		if c.mode == ModeHealthy && out.ConstrainedCallee != "" && c.rec.Service == out.ConstrainedCallee {
			out.CounterEvidenceIDs = append(out.CounterEvidenceIDs, c.rec.ID)
		}
	}
	out.EvidenceStrength = strength(len(out.EvidenceIDs))

	source := "response_flags=" + first.flag
	switch {
	case first.byText && first.flag == "":
		source = "the message text"
	case first.byText:
		source = "message text implying " + first.flag
	case first.flag == "":
		source = "status " + strconv.Itoa(first.status)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d of %d record(s) (%s) show %s: %s.", len(out.EvidenceIDs), len(records),
		strings.Join(out.EvidenceIDs, ", "), source, first.why)
	if len(out.CounterEvidenceIDs) > 0 {
		fmt.Fprintf(&b, " %s shows %s serving successfully, so the callee is not crashed: the call was refused on the way.",
			strings.Join(out.CounterEvidenceIDs, ", "), out.ConstrainedCallee)
	}
	if len(order) > 1 {
		fmt.Fprintf(&b, " Other failure signals are also present; this is the most frequent one.")
	}
	out.Rationale = b.String()
	out.Unknowns = unknownsFor(best)
	return out
}

func strength(n int) string {
	switch {
	case n >= 2:
		return "strong"
	case n == 1:
		return "partial"
	default:
		return "insufficient"
	}
}

func unknownsFor(m FailureMode) []string {
	switch m {
	case ModePoolOverflow:
		return []string{"which change set the pool or pending-request limit (needs the change history)"}
	case ModeRetriesExhausted:
		return []string{"the underlying failure that the retries could not get past"}
	case ModeNoHealthyUpstream:
		return []string{"why every callee host is unhealthy (pod status, outlier ejections)"}
	case ModeUpstreamAppError:
		return []string{"the callee's own logs or traces for the failing requests"}
	default:
		return []string{}
	}
}

// callerCallee reads both sides of the call. A source-reported failure names the
// reporting service as the caller and the upstream cluster as the callee.
func callerCallee(c classified) (caller, callee string) {
	callee = upstreamName(c.rec.UpstreamCluster)
	if callee == "" {
		var m map[string]any
		if json.Unmarshal([]byte(c.rec.Message), &m) == nil {
			if s, ok := m["upstream"].(string); ok {
				callee = s
			}
		}
	}
	if strings.EqualFold(c.rec.Reporter, "destination") {
		return "", c.rec.Service
	}
	return c.rec.Service, callee
}

// upstreamName turns "outbound|8080||ledger-service.payments.svc.cluster.local" into "ledger-service".
func upstreamName(cluster string) string {
	if cluster == "" {
		return ""
	}
	parts := strings.Split(cluster, "|")
	host := parts[len(parts)-1]
	if i := strings.IndexByte(host, '.'); i > 0 {
		host = host[:i]
	}
	return host
}

var (
	crashLoop    = regexp.MustCompile(`(?i)crashloopbackoff|oomkilled|back-off restarting failed container`)
	statusInText = regexp.MustCompile(`(?i)\b(?:returned|status|code|http)\D{0,3}([1-5]\d\d)\b`)
)

// statusOf reads an HTTP status from a JSON field, else from text such as "upstream returned 503".
func statusOf(message string) int {
	var m map[string]any
	if json.Unmarshal([]byte(message), &m) == nil {
		for _, k := range []string{"code", "status", "status_code", "http.response.status_code"} {
			if v, ok := m[k].(float64); ok {
				return int(v)
			}
		}
		if s, ok := m["msg"].(string); ok {
			message = s
		}
	}
	if sm := statusInText.FindStringSubmatch(message); sm != nil {
		n, _ := strconv.Atoi(sm[1])
		return n
	}
	return 0
}
