package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"chabagan/internal/adapters/reasoning/rules"
	"chabagan/internal/core/agent"
	"chabagan/internal/core/ports"
)

const logsA = `[
 {"id":"LOG-A1","service":"payments-api","level":"warn","message":"{\"lib\":\"envoy-proxy\",\"msg\":\"upstream connect error or disconnect/reset before headers. reset reason: overflow\",\"upstream\":\"ledger-service\",\"code\":503}","trace_id":"tr-a01","response_flags":"UO","upstream_cluster":"outbound|8080||ledger-service.payments.svc.cluster.local","request_id":"a-0001-7f3c","reporter":"source"},
 {"id":"LOG-A3","service":"ledger-service","level":"info","message":"{\"msg\":\"request served\",\"status\":200,\"p99_ms\":41}","trace_id":"tr-a03","response_flags":"-","upstream_cluster":null,"request_id":"a-0003-7f3c","reporter":"destination"}]`

func withRulesAI(d *Deps) {
	d.Agent = AgentDeps{
		Logs:     &agent.Analyzer{PrimaryOff: "not_configured", Fallbacks: []ports.Reasoning{rules.New()}},
		AIStatus: func() map[string]any { return map[string]any{"mode": "rules_only"} },
	}
}

func TestAILogReadingEndToEnd(t *testing.T) {
	h := newHarness(t, withRulesAI)
	id := h.declare()
	r := h.do("POST", "/api/ai/log-reading", "sre-demo", "k-ai-1", `{"incident_id":"`+id+`","logs":`+logsA+`}`)
	if r.status != http.StatusOK {
		t.Fatalf("status %d %v", r.status, r.body)
	}
	reading := r.body["reading"].(map[string]any)
	if reading["failure_mode"] != "pool_overflow" || r.body["decided_by"] != "rules" || r.body["incident_id"] != id {
		t.Fatalf("body %v", r.body)
	}
	if fb := r.body["fallback"].(map[string]any); fb["reason"] != "not_configured" {
		t.Fatalf("the AI-unavailable banner needs the reason: %v", fb)
	}
	// Same key, same body: the stored answer is replayed, the model is not called again.
	again := h.do("POST", "/api/ai/log-reading", "sre-demo", "k-ai-1", `{"incident_id":"`+id+`","logs":`+logsA+`}`)
	if again.status != http.StatusOK || again.body["replayed"] != true {
		t.Fatalf("replay: %d %v", again.status, again.body)
	}
}

func TestAILogReadingErrors(t *testing.T) {
	h := newHarness(t, withRulesAI)
	cases := []struct {
		name, user, body string
		status           int
		code, field      string
	}{
		{"anonymous", "", `{"logs":` + logsA + `}`, 401, "UNAUTHENTICATED", ""},
		{"no logs", "sre-demo", `{"logs":[]}`, 422, "VALIDATION", "logs"},
		{"record without id", "sre-demo", `{"logs":[{"service":"s","message":"m"}]}`, 422, "VALIDATION", "logs[0].id"},
		{"unknown field", "sre-demo", `{"logs":` + logsA + `,"autonomy_level":"L3"}`, 422, "VALIDATION", "autonomy_level"},
		{"unknown incident", "sre-demo", `{"incident_id":"INC-9999","logs":` + logsA + `}`, 404, "NOT_FOUND", ""},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := h.do("POST", "/api/ai/log-reading", c.user, "k-err-"+string(rune('a'+i)), c.body)
			if r.status != c.status || r.body["error"] != c.code {
				t.Fatalf("got %d %v", r.status, r.body)
			}
			if c.field != "" {
				if ctx, _ := r.body["context"].(map[string]any); ctx["field"] != c.field {
					t.Fatalf("field: %v", r.body)
				}
			}
		})
	}
}

func TestAIStatusAndUnwiredAnalyzer(t *testing.T) {
	r := newHarness(t, withRulesAI).do("GET", "/api/ai/status", "", "", "")
	if r.status != 200 || r.body["mode"] != "rules_only" {
		t.Fatalf("status %d %v", r.status, r.body)
	}
	bare := newHarness(t)
	if r := bare.do("GET", "/api/ai/status", "", "", ""); r.body["mode"] != "off" {
		t.Fatalf("unwired status: %v", r.body)
	}
	r = bare.do("POST", "/api/ai/log-reading", "sre-demo", "k-bare", `{"logs":`+logsA+`}`)
	if r.status != http.StatusServiceUnavailable || r.body["error"] != "AI_UNAVAILABLE" {
		t.Fatalf("unwired: %d %v", r.status, r.body)
	}
	_ = json.Valid
}
