package httpapi

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestEvidenceByQuery(t *testing.T) {
	h := newHarness(t, withIngest(t))
	get := func(id, rawQuery string) resp {
		return h.do(http.MethodGet, "/api/advanced/scenarios/"+id+"/query?"+rawQuery, "sre-demo", "", "")
	}
	q := func(lang, expr string) string { return "lang=" + lang + "&q=" + url.QueryEscape(expr) }

	// PromQL finds the evidence series the analysis cites.
	r := get("I", q("promql", `istio_requests_total{reporter="source",response_flags="UO"}`))
	if r.status != http.StatusOK || r.body["count"] != float64(1) {
		t.Fatalf("promql: %d %v", r.status, r.body)
	}
	ids := r.body["evidence_ids"].([]any)
	if !strings.HasPrefix(ids[0].(string), "MET-I-") {
		t.Fatalf("evidence id: %v", ids)
	}
	a := h.do(http.MethodGet, "/api/advanced/scenarios/I", "sre-demo", "", "")
	cited := false
	for _, e := range a.body["evidence_ids"].([]any) {
		cited = cited || e == ids[0]
	}
	if !cited {
		t.Fatalf("the UO series %v should be evidence the analysis cites", ids[0])
	}

	r = get("I", q("logql", `{service="payments-api"} |= "overflow"`)+"&limit=2")
	if r.status != http.StatusOK || r.body["count"] != float64(2) || r.body["truncated"] != true {
		t.Fatalf("logql: %d %v", r.status, r.body["count"])
	}
	r = get("I", q("traceql", `{ kind = client && status = error }`)+"&limit=1")
	if r.status != http.StatusOK || r.body["count"] != float64(1) {
		t.Fatalf("traceql: %d %v", r.status, r.body)
	}
	traceID := r.body["results"].([]any)[0].(map[string]any)["trace_id"].(string)
	if r = get("I", q("trace", traceID)); r.status != http.StatusOK || r.body["count"].(float64) < 2 {
		t.Fatalf("trace: %d %v", r.status, r.body["count"])
	}
	r = get("I", "lang=changes&source=git")
	if r.status != http.StatusOK || r.body["count"].(float64) < 1 {
		t.Fatalf("changes: %d %v", r.status, r.body)
	}
	chg := r.body["evidence_ids"].([]any)[0].(string)
	if r = get("I", q("revision", chg)); r.status != http.StatusOK || r.body["evidence_ids"].([]any)[0] != chg {
		t.Fatalf("revision: %d %v", r.status, r.body)
	}

	// Errors name the problem.
	r = get("I", q("promql", `rate(x[5m])`))
	if r.status != http.StatusUnprocessableEntity || fmt.Sprint(r.body["context"]) == "<nil>" || !strings.Contains(fmt.Sprint(r.body), "position") {
		t.Fatalf("bad promql: %d %v", r.status, r.body)
	}
	for _, bad := range []string{"lang=sql&q=x", "lang=promql", q("promql", "up") + "&limit=0", q("promql", "up") + "&start=yesterday"} {
		if r = get("I", bad); r.status != http.StatusUnprocessableEntity {
			t.Fatalf("%s: want 422, got %d", bad, r.status)
		}
	}
	if r = get("I", q("trace", "nope")); r.status != http.StatusNotFound {
		t.Fatalf("unknown trace: %d", r.status)
	}
	if r = get("Z", q("promql", "up")); r.status != http.StatusNotFound {
		t.Fatalf("unknown scenario: %d", r.status)
	}

	// The same queries work on pushed live data.
	raw, err := os.ReadFile("../../../fixtures/advanced/scenario-I.json")
	if err != nil {
		t.Fatal(err)
	}
	h.do(http.MethodPost, "/api/ingest/datasets", "sre-demo", "q-ds", `{"id":"q-live","service":"payments-api"}`)
	if r = h.do(http.MethodPost, "/api/ingest/datasets/q-live/bundle", "sre-demo", "q-b", string(raw)); r.status != http.StatusAccepted {
		t.Fatalf("push: %d", r.status)
	}
	r = get("live:q-live", q("promql", `istio_requests_total{reporter="source",response_flags="UO"}`))
	if r.status != http.StatusOK || r.body["count"] != float64(1) {
		t.Fatalf("live promql: %d %v", r.status, r.body)
	}
}
