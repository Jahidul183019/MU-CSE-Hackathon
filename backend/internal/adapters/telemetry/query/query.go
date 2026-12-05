// Package query is the scenario-backed adapter for the four telemetry read ports of
// statement §19: MetricsQuery (a PromQL vector-selector subset), LogQuery (a LogQL stream
// selector with line filters), TraceQuery (a TraceQL span-condition subset) and
// ChangeEvents. It serves the seed fixtures and live (pushed) datasets alike, because both
// assemble into an advanced.Scenario. A Prometheus, Loki or Tempo adapter would implement
// the same ports against the real backends; the core never sees the difference.
//
// Supported syntax (anything else is rejected with the position of the problem):
//
//	PromQL   metric_name{label="v", other!="v", re=~"a|b", nre!~"x.*"}   (selector only)
//	LogQL    {service="payments-api", level=~"warn|error"} |= "overflow" != "health" |~ "50[0-9]"
//	TraceQL  { resource.service.name = "payments-api" && kind = client && span.http.status_code >= 500 && duration > 100ms }
package query

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"chabagan/internal/core/advanced"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// Adapter answers the read ports from one assembled scenario.
type Adapter struct{ sc *advanced.Scenario }

// For returns the adapter for one scenario (seed, variant or live dataset).
func For(sc *advanced.Scenario) Adapter { return Adapter{sc: sc} }

var (
	_ ports.MetricsQuery = Adapter{}
	_ ports.LogQuery     = Adapter{}
	_ ports.TraceQuery   = Adapter{}
	_ ports.ChangeEvents = Adapter{}
)

// SyntaxError reports where a query could not be parsed.
type SyntaxError struct {
	Lang string
	Pos  int
	Msg  string
}

func (e *SyntaxError) Error() string {
	return fmt.Sprintf("%s at position %d: %s", e.Lang, e.Pos, e.Msg)
}

// ---- MetricsQuery ----------------------------------------------------------------

// QueryRange evaluates a vector selector over [Start, End] at the scenario's native step.
func (a Adapter) QueryRange(_ context.Context, q domain.MetricQuery) ([]domain.Series, error) {
	name, ms, err := parsePromQL(q.Expr)
	if err != nil {
		return nil, err
	}
	out := []domain.Series{}
	for _, s := range a.sc.Series {
		if name != "" && s.Name != name {
			continue
		}
		get := func(k string) string {
			if k == "__name__" {
				return s.Name
			}
			return s.Labels[k]
		}
		if !matchAll(ms, get) {
			continue
		}
		cp := domain.Series{Name: s.Name, Labels: s.Labels, Samples: []domain.Sample{}}
		for _, p := range s.Samples {
			if inRange(p.At, q.Start, q.End) {
				cp.Samples = append(cp.Samples, p)
			}
		}
		out = append(out, cp)
	}
	return out, nil
}

func parsePromQL(expr string) (string, []matcher, error) {
	l := &lexer{lang: "promql", s: expr}
	name := l.ident()
	l.ws()
	if l.peek('(') {
		return "", nil, l.errf("function %s(...) is not supported: this adapter evaluates vector selectors, rates and burn come from the analysis", name)
	}
	var ms []matcher
	if l.peek('{') {
		var err error
		if ms, err = l.matchers(); err != nil {
			return "", nil, err
		}
	}
	l.ws()
	if l.peek('[') {
		return "", nil, l.errf("range selectors [..] are not supported: use start and end")
	}
	if !l.done() {
		return "", nil, l.errf("unexpected %q", l.rest())
	}
	if name == "" && len(ms) == 0 {
		return "", nil, l.errf("empty selector: give a metric name or {label matchers}")
	}
	return name, ms, nil
}

// ---- LogQuery --------------------------------------------------------------------

type lineFilter struct {
	op string
	s  string
	re *regexp.Regexp
}

// QueryLogs evaluates a stream selector and line filters, oldest first.
func (a Adapter) QueryLogs(_ context.Context, q domain.LogQueryRequest) ([]domain.LogLine, error) {
	ms, filters, err := parseLogQL(q.Expr)
	if err != nil {
		return nil, err
	}
	out := []domain.LogLine{}
	for _, ln := range a.sc.Logs {
		if !inRange(ln.At, q.Start, q.End) {
			continue
		}
		get := func(k string) string {
			switch k {
			case "service", "service_name", "service.name":
				return ln.Service
			case "level", "severity":
				return ln.Level
			case "trace_id":
				return ln.TraceID
			}
			return ln.Attributes[k]
		}
		if !matchAll(ms, get) || !lineMatches(filters, ln.Message) {
			continue
		}
		out = append(out, ln)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, nil
}

func parseLogQL(expr string) ([]matcher, []lineFilter, error) {
	l := &lexer{lang: "logql", s: expr}
	l.ws()
	if !l.peek('{') {
		return nil, nil, l.errf("a LogQL query starts with a stream selector {label=\"value\"}")
	}
	ms, err := l.matchers()
	if err != nil {
		return nil, nil, err
	}
	if len(ms) == 0 {
		return nil, nil, l.errf("the stream selector needs at least one matcher")
	}
	var fs []lineFilter
	for {
		l.ws()
		if l.done() {
			return ms, fs, nil
		}
		op := l.op("|=", "!=", "|~", "!~")
		if op == "" {
			if l.peek('|') {
				return nil, nil, l.errf("parsers and label filters (| json, | logfmt, | label=...) are not supported, only line filters")
			}
			return nil, nil, l.errf("expected a line filter (|=, !=, |~, !~), got %q", l.rest())
		}
		v, err := l.str()
		if err != nil {
			return nil, nil, err
		}
		f := lineFilter{op: op, s: v}
		if strings.HasSuffix(op, "~") {
			if f.re, err = regexp.Compile(v); err != nil {
				return nil, nil, l.errf("bad regular expression %q: %v", v, err)
			}
		}
		fs = append(fs, f)
	}
}

func lineMatches(fs []lineFilter, msg string) bool {
	for _, f := range fs {
		ok := false
		switch f.op {
		case "|=":
			ok = strings.Contains(msg, f.s)
		case "!=":
			ok = !strings.Contains(msg, f.s)
		case "|~":
			ok = f.re.MatchString(msg)
		case "!~":
			ok = !f.re.MatchString(msg)
		}
		if !ok {
			return false
		}
	}
	return true
}

// ---- TraceQuery ------------------------------------------------------------------

type spanCond struct {
	field, op, raw string
	num            float64
	numeric        bool
	re             *regexp.Regexp
}

// GetTrace returns every span of one trace, in start order.
func (a Adapter) GetTrace(_ context.Context, traceID string) ([]domain.Span, error) {
	out := []domain.Span{}
	for _, sp := range a.sc.Spans {
		if sp.TraceID == traceID {
			out = append(out, sp)
		}
	}
	if len(out) == 0 {
		return nil, domain.ErrNotFound("trace", traceID)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out, nil
}

// SearchSpans evaluates a TraceQL span condition set ({ a && b && ... }).
func (a Adapter) SearchSpans(_ context.Context, q domain.SpanQuery) ([]domain.Span, error) {
	conds, err := parseTraceQL(q.Expr)
	if err != nil {
		return nil, err
	}
	out := []domain.Span{}
	for _, sp := range a.sc.Spans {
		if !inRange(sp.Start, q.Start, q.End) {
			continue
		}
		ok := true
		for _, c := range conds {
			if !c.match(sp) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, sp)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, nil
}

func parseTraceQL(expr string) ([]spanCond, error) {
	l := &lexer{lang: "traceql", s: expr}
	l.ws()
	if !l.eat("{") {
		return nil, l.errf("a TraceQL query is a span set { condition && ... }")
	}
	var conds []spanCond
	for {
		l.ws()
		if l.eat("}") {
			break
		}
		if len(conds) > 0 {
			if l.peekStr("||") {
				return nil, l.errf("only && is supported between conditions")
			}
			if !l.eat("&&") {
				return nil, l.errf("expected && or }")
			}
			l.ws()
		}
		field := l.ident()
		if field == "" {
			return nil, l.errf("expected a field such as resource.service.name, kind, status, span.http.status_code or duration")
		}
		op := l.op("=~", "!~", "!=", ">=", "<=", "=", ">", "<")
		if op == "" {
			return nil, l.errf("expected an operator after %s", field)
		}
		raw, err := l.value()
		if err != nil {
			return nil, err
		}
		c := spanCond{field: field, op: op, raw: raw}
		_, _, c.numeric = spanField(domain.Span{}, field)
		switch {
		case c.numeric && strings.Contains(op, "~"):
			return nil, l.errf("%s is numeric: use = != > >= < <=", field)
		case c.numeric && field == "duration":
			d, err := time.ParseDuration(raw)
			if err != nil {
				return nil, l.errf("duration needs a unit, such as 250ms or 1s: %q", raw)
			}
			c.num = float64(d)
		case c.numeric:
			if c.num, err = strconv.ParseFloat(raw, 64); err != nil {
				return nil, l.errf("%s needs a number, got %q", field, raw)
			}
		case strings.Contains(op, ">") || strings.Contains(op, "<"):
			return nil, l.errf("%s is a string: use = != =~ !~", field)
		case strings.Contains(op, "~"):
			if c.re, err = regexp.Compile("^(?:" + raw + ")$"); err != nil {
				return nil, l.errf("bad regular expression %q: %v", raw, err)
			}
		}
		conds = append(conds, c)
	}
	l.ws()
	if !l.done() {
		return nil, l.errf("pipelines and aggregates after the span set are not supported: %q", l.rest())
	}
	return conds, nil
}

// spanField reads a TraceQL field from a span: its string value, or its numeric value.
func spanField(sp domain.Span, f string) (string, float64, bool) {
	switch f {
	case "resource.service.name", ".service.name", "service.name", "service":
		return sp.Service, 0, false
	case "kind", "span:kind":
		return strings.ToLower(sp.Kind), 0, false
	case "status", "span:status":
		if sp.StatusCode >= 500 {
			return "error", 0, false
		}
		return "ok", 0, false
	case "trace:id", "trace_id", "traceid":
		return sp.TraceID, 0, false
	case "span.http.status_code", ".http.status_code", "http.status_code",
		"span.http.response.status_code", ".http.response.status_code", "http.response.status_code", "status_code":
		return "", float64(sp.StatusCode), true
	case "duration", "span:duration":
		return "", float64(sp.Duration), true
	}
	k := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(f, "span."), "resource."), ".")
	return sp.Attributes[k], 0, false
}

func (c spanCond) match(sp domain.Span) bool {
	s, n, _ := spanField(sp, c.field)
	if c.numeric {
		switch c.op {
		case "=":
			return n == c.num
		case "!=":
			return n != c.num
		case ">":
			return n > c.num
		case ">=":
			return n >= c.num
		case "<":
			return n < c.num
		case "<=":
			return n <= c.num
		}
		return false
	}
	want := c.raw
	if c.field == "kind" || c.field == "span:kind" {
		want = strings.ToLower(want)
	}
	switch c.op {
	case "=":
		return s == want
	case "!=":
		return s != want
	case "=~":
		return c.re.MatchString(s)
	case "!~":
		return !c.re.MatchString(s)
	}
	return false
}

// ---- ChangeEvents ----------------------------------------------------------------

// ListChanges filters the scenario's change events (all four sources), oldest first.
func (a Adapter) ListChanges(_ context.Context, f domain.ChangeFilter) ([]domain.ChangeEvent, error) {
	out := []domain.ChangeEvent{}
	for _, c := range a.sc.Changes {
		if at, ok := c.LiveAt(); ok && !inRange(at, f.Since, f.Until) {
			continue
		}
		if f.ObjectKind != "" && !strings.EqualFold(c.ObjectKind, f.ObjectKind) {
			continue
		}
		if f.ObjectName != "" && c.ObjectName != f.ObjectName {
			continue
		}
		if len(f.Sources) > 0 && !hasSource(f.Sources, c.Source) {
			continue
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		ai, _ := out[i].LiveAt()
		aj, _ := out[j].LiveAt()
		return ai.Before(aj)
	})
	return out, nil
}

// GetRevision finds a change by its evidence ID, its commit SHA, or a SHA prefix (7+ characters).
func (a Adapter) GetRevision(_ context.Context, id string) (domain.ChangeEvent, error) {
	for _, c := range a.sc.Changes {
		if c.ID == id || (c.CommitSHA != "" && (c.CommitSHA == id || (len(id) >= 7 && strings.HasPrefix(c.CommitSHA, id)))) {
			return c, nil
		}
	}
	return domain.ChangeEvent{}, domain.ErrNotFound("change revision", id)
}

func hasSource(ss []domain.ChangeSource, s domain.ChangeSource) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// ---- shared ----------------------------------------------------------------------

func inRange(t, start, end time.Time) bool {
	return (start.IsZero() || !t.Before(start)) && (end.IsZero() || !t.After(end))
}

type matcher struct {
	name, op, value string
	re              *regexp.Regexp
}

func matchAll(ms []matcher, get func(string) string) bool {
	for _, m := range ms {
		v := get(m.name) // a missing label reads as "", as in Prometheus and Loki
		ok := false
		switch m.op {
		case "=":
			ok = v == m.value
		case "!=":
			ok = v != m.value
		case "=~":
			ok = m.re.MatchString(v)
		case "!~":
			ok = !m.re.MatchString(v)
		}
		if !ok {
			return false
		}
	}
	return true
}

type lexer struct {
	lang string
	s    string
	i    int
}

func (l *lexer) errf(format string, args ...any) error {
	return &SyntaxError{Lang: l.lang, Pos: l.i + 1, Msg: fmt.Sprintf(format, args...)}
}
func (l *lexer) ws() {
	for l.i < len(l.s) && unicode.IsSpace(rune(l.s[l.i])) {
		l.i++
	}
}
func (l *lexer) done() bool            { return l.i >= len(l.s) }
func (l *lexer) rest() string          { return l.s[l.i:] }
func (l *lexer) peek(c byte) bool      { return l.i < len(l.s) && l.s[l.i] == c }
func (l *lexer) peekStr(p string) bool { return strings.HasPrefix(l.s[l.i:], p) }
func (l *lexer) eat(p string) bool {
	if l.peekStr(p) {
		l.i += len(p)
		return true
	}
	return false
}

func isIdent(c byte) bool {
	return c == '_' || c == '.' || c == ':' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func (l *lexer) ident() string {
	l.ws()
	start := l.i
	for l.i < len(l.s) && isIdent(l.s[l.i]) {
		l.i++
	}
	return l.s[start:l.i]
}

func (l *lexer) op(ops ...string) string {
	l.ws()
	for _, o := range ops {
		if l.eat(o) {
			return o
		}
	}
	return ""
}

func (l *lexer) str() (string, error) {
	l.ws()
	if !l.peek('"') && !l.peek('`') {
		return "", l.errf("expected a quoted string")
	}
	q, err := strconv.QuotedPrefix(l.s[l.i:])
	if err != nil {
		return "", l.errf("unterminated string")
	}
	l.i += len(q)
	v, err := strconv.Unquote(q)
	if err != nil {
		return "", l.errf("bad string %s", q)
	}
	return v, nil
}

// value reads a quoted string or a bare token (number, duration, keyword).
func (l *lexer) value() (string, error) {
	l.ws()
	if l.peek('"') || l.peek('`') {
		return l.str()
	}
	start := l.i
	for l.i < len(l.s) && !unicode.IsSpace(rune(l.s[l.i])) && !strings.ContainsRune("&|}", rune(l.s[l.i])) {
		l.i++
	}
	if l.i == start {
		return "", l.errf("expected a value")
	}
	return l.s[start:l.i], nil
}

func (l *lexer) matchers() ([]matcher, error) {
	if !l.eat("{") {
		return nil, l.errf("expected '{'")
	}
	ms := []matcher{}
	for {
		l.ws()
		if l.eat("}") {
			return ms, nil
		}
		if len(ms) > 0 && !l.eat(",") {
			return nil, l.errf("expected ',' or '}'")
		}
		name := l.ident()
		if name == "" {
			return nil, l.errf("expected a label name")
		}
		op := l.op("=~", "!~", "!=", "=")
		if op == "" {
			return nil, l.errf("expected =, !=, =~ or !~ after %s", name)
		}
		v, err := l.str()
		if err != nil {
			return nil, err
		}
		m := matcher{name: name, op: op, value: v}
		if strings.HasSuffix(op, "~") {
			if m.re, err = regexp.Compile("^(?:" + v + ")$"); err != nil {
				return nil, l.errf("bad regular expression %q: %v", v, err)
			}
		}
		ms = append(ms, m)
	}
}
