package telemetry_test

// Contract test for the scenario-backed telemetry read adapter (statement §19): the
// MetricsQuery, LogQuery, TraceQuery and ChangeEvents ports answer PromQL, LogQL and TraceQL
// subsets over the same data the analysis reads, and reject what they cannot evaluate.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"chabagan/internal/adapters/telemetry/otlpfixture"
	"chabagan/internal/adapters/telemetry/query"
	"chabagan/internal/core/domain"
)

func TestQueryAdapterAnswersTheFourPorts(t *testing.T) {
	sc, err := otlpfixture.LoadFile(scenarioI, "I")
	if err != nil {
		t.Fatal(err)
	}
	ad, ctx := query.For(sc), context.Background()

	// PromQL: name plus matchers, including a regex and a negative matcher.
	series, err := ad.QueryRange(ctx, domain.MetricQuery{Expr: `istio_requests_total{reporter="source", destination_service="ledger-service", response_flags=~"UO|UH"}`})
	if err != nil || len(series) != 2 {
		t.Fatalf("promql: %d series, %v", len(series), err)
	}
	for _, s := range series {
		if s.Labels["series_id"] == "" || len(s.Samples) != sc.Points {
			t.Fatalf("series must keep its evidence id and every point: %v %d", s.Labels, len(s.Samples))
		}
	}
	all, _ := ad.QueryRange(ctx, domain.MetricQuery{Expr: `{__name__=~"envoy_.*"}`})
	not, _ := ad.QueryRange(ctx, domain.MetricQuery{Expr: `{__name__=~"envoy_.*", workload!="payments-api"}`})
	if len(all) != 4 || len(not) != 0 {
		t.Fatalf("envoy selectors: %d, %d", len(all), len(not))
	}
	// A time window trims samples; a missing label reads as "".
	from := sc.Start.Add(time.Hour)
	win, _ := ad.QueryRange(ctx, domain.MetricQuery{Expr: `payments_requests_total{outcome="error", pod=""}`, Start: from, End: from.Add(9 * time.Minute)})
	if len(win) != 1 || len(win[0].Samples) != 10 {
		t.Fatalf("window: %d series", len(win))
	}

	// LogQL: stream selector and line filters.
	logs, err := ad.QueryLogs(ctx, domain.LogQueryRequest{Expr: `{service="payments-api", level=~"WARN|ERROR"} |= "overflow"`})
	if err != nil || len(logs) == 0 {
		t.Fatalf("logql: %d, %v", len(logs), err)
	}
	for i, l := range logs {
		if !strings.Contains(l.Message, "overflow") || l.Service != "payments-api" || (i > 0 && l.At.Before(logs[i-1].At)) {
			t.Fatalf("log %d does not match or is out of order: %+v", i, l)
		}
	}
	none, _ := ad.QueryLogs(ctx, domain.LogQueryRequest{Expr: `{service="payments-api"} |= "overflow" != "overflow"`})
	capped, _ := ad.QueryLogs(ctx, domain.LogQueryRequest{Expr: `{service=~".+"}`, Limit: 3})
	if len(none) != 0 || len(capped) != 3 {
		t.Fatalf("filters/limit: %d %d", len(none), len(capped))
	}

	// TraceQL: client spans that failed, by status code and by status.
	failed, err := ad.SearchSpans(ctx, domain.SpanQuery{Expr: `{ resource.service.name = "payments-api" && kind = client && span.http.status_code >= 500 }`})
	if err != nil || len(failed) == 0 {
		t.Fatalf("traceql: %d, %v", len(failed), err)
	}
	byStatus, _ := ad.SearchSpans(ctx, domain.SpanQuery{Expr: `{ .service.name = "payments-api" && kind = CLIENT && status = error }`})
	if len(byStatus) != len(failed) {
		t.Fatalf("status = error must equal status_code >= 500: %d vs %d", len(byStatus), len(failed))
	}
	for _, sp := range failed {
		if sp.Kind != "CLIENT" || sp.StatusCode < 500 {
			t.Fatalf("span does not match: %+v", sp)
		}
	}
	trace, err := ad.GetTrace(ctx, failed[0].TraceID)
	if err != nil || len(trace) < 2 {
		t.Fatalf("trace by id: %d %v", len(trace), err)
	}
	if _, err := ad.GetTrace(ctx, "no-such-trace"); err == nil {
		t.Fatal("an unknown trace must be not found")
	}

	// ChangeEvents: filter by source, and look a change up by evidence ID.
	git, _ := ad.ListChanges(ctx, domain.ChangeFilter{Sources: []domain.ChangeSource{domain.ChangeSourceGit}})
	if len(git) == 0 {
		t.Fatal("no git changes")
	}
	for _, c := range git {
		if c.Source != domain.ChangeSourceGit {
			t.Fatalf("source filter: %+v", c)
		}
	}
	rev, err := ad.GetRevision(ctx, git[0].ID)
	if err != nil || rev.ID != git[0].ID {
		t.Fatalf("revision: %v %v", rev.ID, err)
	}

	// Rejected with the position of the problem.
	for _, bad := range []struct{ port, expr string }{
		{"promql", `rate(istio_requests_total[5m])`},
		{"promql", `istio_requests_total{reporter=}`},
		{"logql", `service="x"`},
		{"logql", `{service="x"} | json`},
		{"traceql", `{ kind = client || status = error }`},
		{"traceql", `{ duration > 100 }`},
		{"traceql", `{ span.http.status_code =~ "5.." }`},
	} {
		var err error
		switch bad.port {
		case "promql":
			_, err = ad.QueryRange(ctx, domain.MetricQuery{Expr: bad.expr})
		case "logql":
			_, err = ad.QueryLogs(ctx, domain.LogQueryRequest{Expr: bad.expr})
		default:
			_, err = ad.SearchSpans(ctx, domain.SpanQuery{Expr: bad.expr})
		}
		var se *query.SyntaxError
		if !errors.As(err, &se) || se.Pos < 1 {
			t.Fatalf("%s %q must be a syntax error with a position, got %v", bad.port, bad.expr, err)
		}
	}
}
