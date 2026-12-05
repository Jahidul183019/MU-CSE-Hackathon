package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"chabagan/internal/adapters/telemetry/query"
	"chabagan/internal/core/advanced"
	"chabagan/internal/core/domain"
)

// Evidence by query (R9) through the four telemetry read ports (statement §19):
//
//	GET /api/advanced/scenarios/{id}/query?lang=promql|logql|traceql&q=...&start=&end=&limit=
//	GET /api/advanced/scenarios/{id}/query?lang=trace&q=<trace id>
//	GET /api/advanced/scenarios/{id}/query?lang=changes&kind=&name=&source=&start=&end=
//	GET /api/advanced/scenarios/{id}/query?lang=revision&q=<change id or commit sha>
//
// The scenario may be a seed, a variant or a live dataset (live:<id>); the same adapter
// serves all of them, and every result carries the evidence IDs the analysis cites.

const (
	defaultQueryLimit = 100
	maxQueryLimit     = 1000
)

func (s *server) queryEvidence(w http.ResponseWriter, r *http.Request) {
	if !s.advancedReady(w, r) {
		return
	}
	id := chi.URLParam(r, "id")
	sc, _, err := s.scenario(r, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	qs := r.URL.Query()
	lang := strings.ToLower(qs.Get("lang"))
	expr := strings.TrimSpace(qs.Get("q"))
	start, err := queryTime(qs.Get("start"), "start")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	end, err := queryTime(qs.Get("end"), "end")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	limit := defaultQueryLimit
	if v := qs.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxQueryLimit {
			s.fail(w, r, domain.ErrValidation("limit", "must be 1 to 1000"))
			return
		}
		limit = n
	}
	if expr == "" && lang != "changes" {
		s.fail(w, r, domain.ErrValidation("q", "is required for lang="+nonEmptyLang(lang)))
		return
	}
	ad := query.For(sc)
	ctx := r.Context()
	out := map[string]any{"scenario": id, "lang": lang, "query": expr,
		"adapter": "scenario (seed fixture or pushed live dataset); a Prometheus/Loki/Tempo adapter implements the same ports"}
	var ids []string
	var results any
	truncated := false
	switch lang {
	case "promql":
		series, qerr := ad.QueryRange(ctx, domain.MetricQuery{Expr: expr, Start: start, End: end, Step: sc.Step})
		err = qerr
		if len(series) > limit {
			series, truncated = series[:limit], true
		}
		for _, se := range series {
			ids = append(ids, se.Labels[advanced.SeriesIDLabel])
		}
		results = series
	case "logql":
		logs, qerr := ad.QueryLogs(ctx, domain.LogQueryRequest{Expr: expr, Start: start, End: end, Limit: limit + 1})
		err = qerr
		if len(logs) > limit {
			logs, truncated = logs[:limit], true
		}
		for _, l := range logs {
			ids = append(ids, l.ID)
		}
		results = logs
	case "traceql":
		spans, qerr := ad.SearchSpans(ctx, domain.SpanQuery{Expr: expr, Start: start, End: end, Limit: limit + 1})
		err = qerr
		if len(spans) > limit {
			spans, truncated = spans[:limit], true
		}
		for _, sp := range spans {
			ids = append(ids, sp.ID)
		}
		results = spans
	case "trace":
		spans, qerr := ad.GetTrace(ctx, expr)
		err = qerr
		for _, sp := range spans {
			ids = append(ids, sp.ID)
		}
		results = spans
	case "changes":
		f := domain.ChangeFilter{Since: start, Until: end, ObjectKind: qs.Get("kind"), ObjectName: qs.Get("name")}
		for _, src := range qs["source"] {
			f.Sources = append(f.Sources, domain.ChangeSource(src))
		}
		changes, qerr := ad.ListChanges(ctx, f)
		err = qerr
		if len(changes) > limit {
			changes, truncated = changes[:limit], true
		}
		for _, c := range changes {
			ids = append(ids, c.ID)
		}
		results = changes
	case "revision":
		c, qerr := ad.GetRevision(ctx, expr)
		err = qerr
		ids = []string{c.ID}
		results = []domain.ChangeEvent{c}
	default:
		s.fail(w, r, domain.ErrValidation("lang", "must be promql, logql, traceql, trace, changes or revision"))
		return
	}
	if err != nil {
		var se *query.SyntaxError
		if errors.As(err, &se) {
			err = &domain.Error{Code: domain.CodeValidation, Message: "invalid " + se.Lang + " query", Detail: se.Error(),
				Context: map[string]any{"field": "q", "position": se.Pos}}
		}
		s.fail(w, r, err)
		return
	}
	if ids == nil {
		ids = []string{}
	}
	out["count"], out["evidence_ids"], out["results"], out["truncated"] = len(ids), ids, results, truncated
	writeJSON(w, http.StatusOK, out)
}

func queryTime(v, field string) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, domain.ErrValidation(field, "must be an RFC 3339 time, such as 2026-12-01T10:00:00Z")
	}
	return t, nil
}

func nonEmptyLang(l string) string {
	if l == "" {
		return "<lang>"
	}
	return l
}
