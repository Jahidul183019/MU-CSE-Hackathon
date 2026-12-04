package httpapi

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"chabagan/internal/adapters/reasoning/rules"
	"chabagan/internal/adapters/telemetry/ingest"
	"chabagan/internal/core/agent"
	"chabagan/internal/core/ports"
)

func withIngest(t *testing.T) func(*Deps) {
	adv := withAdvanced(t)
	return func(d *Deps) {
		adv(d)
		d.Advanced.Live = &ingest.Source{Store: ingest.NewMemoryStore()}
		d.Agent.Logs = &agent.Analyzer{PrimaryOff: "not_configured", Fallbacks: []ports.Reasoning{rules.New()}}
	}
}

func TestIngestPushAnalyzeCompare(t *testing.T) {
	h := newHarness(t, withIngest(t))
	r := h.do(http.MethodPost, "/api/ingest/datasets", "sre-demo", "k-ds", `{"id":"checkout-live","title":"real K window"}`)
	if r.status != http.StatusCreated || r.body["scenario_id"] != "live:checkout-live" {
		t.Fatalf("create: %d %v", r.status, r.body)
	}
	raw, err := os.ReadFile("../../../fixtures/advanced/scenario-K.json")
	if err != nil {
		t.Fatal(err)
	}
	r = h.do(http.MethodPost, "/api/ingest/datasets/checkout-live/bundle", "sre-demo", "k-b1", string(raw))
	if r.status != http.StatusAccepted || r.body["stored"] != true {
		t.Fatalf("bundle push (%d bytes, above the 2 MiB API cap): %d %v", len(raw), r.status, r.body)
	}
	// The live dataset is a scenario like any other.
	r = h.do(http.MethodGet, "/api/advanced/scenarios/live:checkout-live?view=attribution", "sre-demo", "", "")
	if r.status != http.StatusOK || r.body["verdict"] != "attributed" {
		t.Fatalf("live analysis: %d %v", r.status, r.body["verdict"])
	}
	r = h.do(http.MethodGet, "/api/ingest/datasets/checkout-live/compare?expect=K", "sre-demo", "", "")
	if r.status != http.StatusOK || r.body["result"] != "MATCH" {
		t.Fatalf("compare with seed K: %d %v", r.status, r.body["differences"])
	}
	r = h.do(http.MethodGet, "/api/ingest/datasets/checkout-live/compare?expect=I", "sre-demo", "", "")
	if r.body["result"] != "DIFF" {
		t.Fatal("K data must not match the I prediction")
	}
	r = h.do(http.MethodGet, "/api/ingest/datasets/checkout-live", "sre-demo", "", "")
	if r.status != http.StatusOK || r.body["handling"] == nil {
		t.Fatalf("status: %d %v", r.status, r.body)
	}
	r = h.do(http.MethodGet, "/api/predictions", "sre-demo", "", "")
	if items, _ := r.body["items"].([]any); len(items) < 19 {
		t.Fatalf("predictions: %d", len(items))
	}
	r = h.do(http.MethodGet, "/api/advanced/scenarios", "sre-demo", "", "")
	found := false
	for _, it := range r.body["items"].([]any) {
		found = found || it.(map[string]any)["id"] == "live:checkout-live"
	}
	if !found {
		t.Fatal("live datasets are listed with the seed scenarios")
	}
	// Inject and the revert saga work on live data unchanged.
	r = h.do(http.MethodPost, "/api/advanced/scenarios/live:checkout-live/inject", "sre-demo", "k-inj", "")
	if r.status != http.StatusCreated || r.body["ai"] == nil {
		t.Fatalf("inject live: %d %v", r.status, r.body)
	}
}

func TestIngestAICrossCheckAgreesOnSeedI(t *testing.T) {
	h := newHarness(t, withIngest(t))
	r := h.do(http.MethodGet, "/api/advanced/scenarios/I?ai=true", "sre-demo", "", "")
	ai, _ := r.body["ai"].(map[string]any)
	if r.status != http.StatusOK || ai["agreement"] != "agree" || ai["expected_mode"] != "pool_overflow" {
		t.Fatalf("AI cross-check on I: %d %v", r.status, ai)
	}
	if reading, _ := ai["reading"].(map[string]any); reading["decided_by"] != "rules" {
		t.Fatalf("with no model configured the rules adapter decides, labelled: %v", reading["decided_by"])
	}
}

func TestIngestRejections(t *testing.T) {
	h := newHarness(t, withIngest(t))
	h.do(http.MethodPost, "/api/ingest/datasets", "sre-demo", "k-ds2", `{"id":"rej"}`)
	cases := []struct {
		user, path, body string
		status           int
	}{
		{"sre-demo", "/api/ingest/datasets", `{"id":"Bad Name!"}`, http.StatusUnprocessableEntity},
		{"sre-demo", "/api/ingest/datasets/rej/metrics", `{"series":[{"labels":{}}]}`, http.StatusUnprocessableEntity},
		{"sre-demo", "/api/ingest/datasets/rej/blobs", `{}`, http.StatusUnprocessableEntity},
		{"sre-demo", "/api/ingest/datasets/nope/metrics", `{"series":[{"name":"x","samples":[{"t":1,"v":1}]}]}`, http.StatusNotFound},
		{"auto-agent", "/api/ingest/datasets/rej/metrics", `{"series":[{"name":"x","samples":[{"t":1,"v":1}]}]}`, http.StatusForbidden},
	}
	for i, c := range cases {
		r := h.do(http.MethodPost, c.path, c.user, "k-rej-"+string(rune('a'+i)), c.body)
		if r.status != c.status {
			t.Fatalf("%s %s: %d %v, want %d", c.user, c.path, r.status, r.body, c.status)
		}
	}
	// Over 16 MiB is refused whole.
	big := `{"series":[{"name":"x","labels":{"pad":"` + strings.Repeat("a", 17<<20) + `"},"samples":[{"t":1,"v":1}]}]}`
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/api/ingest/datasets/rej/metrics", bytes.NewBufferString(big))
	req.Header.Set("Authorization", "Bearer "+h.tokens["sre-demo"])
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "k-big")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusBadRequest && res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized batch: %d", res.StatusCode)
	}
	r := h.do(http.MethodGet, "/api/ingest/datasets/rej", "sre-demo", "", "")
	if b, _ := r.body["batches"].([]any); len(b) != 0 {
		t.Fatalf("rejected batches must store nothing: %v", b)
	}
}

// Corner cases found by probing the running stack; each was a real defect.
func TestIngestCornerCases(t *testing.T) {
	h := newHarness(t, withIngest(t))
	n := 0
	key := func() string {
		n++
		return "cc-" + strings.Repeat("k", 3) + string(rune('A'+n%26)) + strings.Repeat("x", n/26)
	}
	push := func(ds, kind, body string) (int, map[string]any) {
		r := h.do(http.MethodPost, "/api/ingest/datasets/"+ds+"/"+kind, "sre-demo", key(), body)
		return r.status, r.body
	}
	if r := h.do(http.MethodPost, "/api/ingest/datasets", "sre-demo", key(), `{"id":"cc","step_seconds":60}`); r.status != http.StatusCreated || r.body["created"] != true {
		t.Fatalf("create: %d %v", r.status, r.body)
	}
	// Re-create: same settings -> 200 created=false; different settings -> 409 naming the field.
	if r := h.do(http.MethodPost, "/api/ingest/datasets", "sre-demo", key(), `{"id":"cc"}`); r.status != http.StatusOK || r.body["created"] != false {
		t.Fatalf("re-create same: %d %v", r.status, r.body)
	}
	if r := h.do(http.MethodPost, "/api/ingest/datasets", "sre-demo", key(), `{"id":"cc","step_seconds":30}`); r.status != http.StatusConflict || r.body["error"] != "CONFLICT" {
		t.Fatalf("re-create different: %d %v", r.status, r.body)
	}
	for _, c := range []struct{ body, field string }{
		{`{"id":"t1","title":"` + strings.Repeat("x", 201) + `"}`, "title"},
		{`{"id":"t2","service":"Payments API"}`, "service"},
		{`{"id":"t3","start":"1971-01-01T00:00:00Z"}`, "start"},
	} {
		if r := h.do(http.MethodPost, "/api/ingest/datasets", "sre-demo", key(), c.body); r.status != http.StatusUnprocessableEntity || !strings.Contains(fmt.Sprint(r.body), c.field) {
			t.Fatalf("create %s: %d %v", c.field, r.status, r.body)
		}
	}
	// No metrics yet: never "healthy", a 422 that says what is missing.
	if r := h.do(http.MethodGet, "/api/advanced/scenarios/live:cc", "sre-demo", "", ""); r.status != http.StatusUnprocessableEntity {
		t.Fatalf("empty dataset analysis: %d %v", r.status, r.body["verdict"])
	}
	rejected := []struct{ kind, body, field string }{
		// A batch the parser cannot read is refused at push time, never stored to poison the dataset.
		{"traces", `{"resourceSpans":[{"resource":{"attributes":[]},"scopeSpans":[{"spans":[{"traceId":"a","spanId":"b","name":"x","kind":"SPAN_KIND_CLIENT","startTimeUnixNano":"1","endTimeUnixNano":"2"}]}]}]}`, "spans.kind"},
		{"traces", `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"a","spanId":"b","startTimeUnixNano":1,"endTimeUnixNano":2}]}]}]}`, "startTimeUnixNano"},
		{"metrics", `{"series":[{"name":"x","samples":[{"t":1796428800,"v":1}]}]} {"junk":1}`, "single JSON object"},
		{"metrics", `{"series":[{"name":"x","samples":[{"t":1796428800,"v":-5}]}]}`, "samples[0].v"},
		{"metrics", `{"series":[{"name":"x","start":"2026-12-05T00:00:00Z","values":[1,-2]}]}`, "values[1]"},
		{"metrics", `{"series":[{"name":"x","samples":[{"t":40000000,"v":1}]}]}`, "samples[0].t"},
		{"metrics", `{"series":[{"name":"x","samples":[{"t":"9999-01-01T00:00:00Z","v":1}]}]}`, "samples[0].t"},
		{"metrics", `{"series":[{"name":"x","start":"2026-12-05T00:00:00Z","step_seconds":1,"values":[1]}]}`, "step_seconds"},
	}
	for _, c := range rejected {
		if st, b := push("cc", c.kind, c.body); st != http.StatusUnprocessableEntity || !strings.Contains(fmt.Sprint(b), c.field) {
			t.Fatalf("%s %s: %d %v, want 422 naming %s", c.kind, c.body[:40], st, b, c.field)
		}
	}
	if r := h.do(http.MethodGet, "/api/ingest/datasets/cc", "sre-demo", "", ""); len(r.body["batches"].([]any)) != 0 {
		t.Fatal("rejected batches must store nothing")
	}
	// A gauge may go negative.
	if st, b := push("cc", "metrics", `{"series":[{"name":"temp","type":"gauge","samples":[{"t":1796428800,"v":-3}]}]}`); st != http.StatusAccepted {
		t.Fatalf("negative gauge: %d %v", st, b)
	}
	// 10 days of data: only the most recent 7 are assembled (bounded memory), the rest counted.
	h.do(http.MethodPost, "/api/ingest/datasets", "sre-demo", key(), `{"id":"long"}`)
	if st, b := push("long", "metrics", `{"series":[{"name":"x","samples":[{"t":"2026-11-25T00:00:00Z","v":1},{"t":"2026-12-05T00:00:00Z","v":2}]}]}`); st != http.StatusAccepted {
		t.Fatalf("10 days: %d %v", st, b)
	}
	hd := h.do(http.MethodGet, "/api/ingest/datasets/long", "sre-demo", "", "").body["handling"].(map[string]any)
	if hd["points_per_series"].(float64) != 7*24*60 || hd["samples_outside_window_dropped"].(float64) != 1 {
		t.Fatalf("window cap: %v", hd)
	}
	// Samples before an explicit start are dropped and counted; off-grid ones snapped.
	h.do(http.MethodPost, "/api/ingest/datasets", "sre-demo", key(), `{"id":"grid","start":"2026-12-05T00:00:00Z"}`)
	push("grid", "metrics", `{"series":[{"name":"x","samples":[{"t":"2026-12-04T23:00:00Z","v":1},{"t":"2026-12-05T00:00:00Z","v":2},{"t":"2026-12-05T00:01:20Z","v":3},{"t":1796428920000,"v":4}]}]}`)
	hd = h.do(http.MethodGet, "/api/ingest/datasets/grid", "sre-demo", "", "").body["handling"].(map[string]any)
	if hd["samples_outside_window_dropped"].(float64) != 1 || hd["off_grid_samples_snapped"].(float64) != 1 || hd["points_per_series"].(float64) != 3 {
		t.Fatalf("grid handling: %v", hd)
	}
}

// QA findings on live data (5 Dec): the dataset's own service is measured, a raised pool limit
// is never blamed (or reverted), no SLI is never "healthy", a second inject of the same data
// answers the open incident, and a replayed push says so consistently.
func TestIngestQAFindings(t *testing.T) {
	h := newHarness(t, withIngest(t))
	cum := func(perMin float64, from int) string {
		v := make([]string, 120)
		x := 0.0
		for i := range v {
			if i >= from {
				x += perMin
			}
			v[i] = fmt.Sprint(x)
		}
		return "[" + strings.Join(v, ",") + "]"
	}
	grid := func(name, labels, values string) string {
		return fmt.Sprintf(`{"name":%q,"labels":%s,"start":"2026-12-05T00:00:00Z","step_seconds":60,"values":%s}`, name, labels, values)
	}
	push := func(ds, kind, key, body string) {
		t.Helper()
		if r := h.do(http.MethodPost, "/api/ingest/datasets/"+ds+"/"+kind, "sre-demo", key, body); r.status != http.StatusAccepted {
			t.Fatalf("push %s %s: %d %v", ds, kind, r.status, r.body)
		}
	}

	// #2: the SLO is measured on the dataset's service, not payments-api.
	h.do(http.MethodPost, "/api/ingest/datasets", "sre-demo", "k-qa-c", `{"id":"qa-checkout","service":"checkout-api"}`)
	push("qa-checkout", "metrics", "k-qa-c1", `{"series":[`+
		grid("istio_requests_total", `{"reporter":"destination","destination_service":"checkout-api","response_code":"200","response_flags":"-"}`, cum(750, 0))+","+
		grid("istio_requests_total", `{"reporter":"destination","destination_service":"checkout-api","response_code":"500","response_flags":"-"}`, cum(250, 0))+`]}`)
	r := h.do(http.MethodGet, "/api/advanced/scenarios/live:qa-checkout", "sre-demo", "", "")
	obs, _ := r.body["observation"].(map[string]any)
	avail, _ := obs["availability"].(map[string]any)
	if r.status != http.StatusOK || obs["service"] != "checkout-api" || r.body["caller"] != "checkout-api" || avail["pages"] != true {
		t.Fatalf("checkout-api must be measured and page at 25%% errors: %d service=%v caller=%v pages=%v", r.status, obs["service"], r.body["caller"], avail["pages"])
	}
	// Minor: a second inject of the same data (new key) returns the open incident.
	first := h.do(http.MethodPost, "/api/advanced/scenarios/live:qa-checkout/inject", "sre-demo", "k-qa-i1", "")
	second := h.do(http.MethodPost, "/api/advanced/scenarios/live:qa-checkout/inject", "sre-demo", "k-qa-i2", "")
	i1, _ := first.body["incident"].(map[string]any)
	i2, _ := second.body["incident"].(map[string]any)
	if first.status != http.StatusCreated || second.status != http.StatusOK || i1 == nil || i2 == nil || i1["id"] != i2["id"] || i1["service"] != "checkout-api" {
		t.Fatalf("inject twice: %d/%d %v vs %v", first.status, second.status, i1, i2)
	}

	// #4: no SLI series for the service is refused, never "healthy".
	h.do(http.MethodPost, "/api/ingest/datasets", "sre-demo", "k-qa-n", `{"id":"qa-nosli","service":"payments-api"}`)
	push("qa-nosli", "metrics", "k-qa-n1", `{"series":[`+grid("node_cpu_seconds_total", `{"cpu":"0","mode":"idle"}`, cum(30, 0))+`]}`)
	r = h.do(http.MethodGet, "/api/advanced/scenarios/live:qa-nosli", "sre-demo", "", "")
	if r.status != http.StatusUnprocessableEntity || !strings.Contains(fmt.Sprint(r.body), "no SLI series for payments-api") {
		t.Fatalf("no SLI must be 422: %d %v", r.status, r.body)
	}

	// #3: raising a pool limit cannot cause an overflow: ruled out, never attributed or reverted.
	h.do(http.MethodPost, "/api/ingest/datasets", "sre-demo", "k-qa-r", `{"id":"qa-raise","service":"payments-api"}`)
	push("qa-raise", "metrics", "k-qa-r1", `{"series":[`+
		grid("istio_requests_total", `{"reporter":"destination","destination_service":"payments-api","response_code":"200","response_flags":"-"}`, cum(1000, 0))+","+
		grid("istio_requests_total", `{"reporter":"source","source_workload":"payments-api","destination_service":"inventory-service","response_code":"503","response_flags":"UO"}`, cum(150, 100))+","+
		grid("envoy_cluster_upstream_cx_overflow", `{"cluster":"outbound|8080||inventory-service.payments.svc.cluster.local"}`, cum(160, 100))+`]}`)
	push("qa-raise", "changes", "k-qa-r2", `{"changes":[{"source":"git","at":"2026-12-05T01:30:00Z","repo":"infra/mesh","sha":"abc1234",
		"author":"dev@example.test","merged_by":"dev@example.test","signed":true,"path":"destinationrules/inventory-service.yaml",
		"field":"trafficPolicy.connectionPool.tcp.maxConnections","previous":"100","current":"500","message":"more headroom"}]}`)
	r = h.do(http.MethodGet, "/api/advanced/scenarios/live:qa-raise?view=attribution", "sre-demo", "", "")
	cands, _ := r.body["candidates"].([]any)
	if r.status != http.StatusOK || r.body["verdict"] == "attributed" || len(cands) != 0 || !strings.Contains(fmt.Sprint(r.body["ruled_out"]), "not a decrease") {
		t.Fatalf("a raised limit must be ruled out: %d verdict=%v candidates=%v ruled_out=%v", r.status, r.body["verdict"], cands, r.body["ruled_out"])
	}
	if s, _ := r.body["summary"].(string); strings.HasSuffix(strings.TrimSpace(s), "Missing:") {
		t.Fatalf("summary ends with an empty Missing: %q", s)
	}

	// Minor: a replayed push says replay and replayed alike.
	body := `{"series":[` + grid("up", `{"job":"x"}`, cum(0, 0)) + `]}`
	push("qa-raise", "metrics", "k-qa-rep", body)
	r = h.do(http.MethodPost, "/api/ingest/datasets/qa-raise/metrics", "sre-demo", "k-qa-rep", body)
	if r.body["replayed"] != true || r.body["replay"] != true {
		t.Fatalf("replay flags: %v", r.body)
	}
}
