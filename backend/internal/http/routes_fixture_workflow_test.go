package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"chabagan/internal/adapters/telemetry/fixture"
	"chabagan/internal/core/detect"
)

func TestCheckpointFixtureRollback(t *testing.T) {
	fixtures, err := fixture.Load("../../../fixtures/corrected")
	if err != nil {
		t.Fatal(err)
	}
	logs, changes, faults, err := fixture.CheckpointInputs("../../../fixtures/corrected")
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, withRulesAI, func(d *Deps) {
		d.Detect = DetectDeps{Scenarios: fixtures, FixtureEvidence: fixtures.Evidence, InjectionLogs: logs, InjectionChanges: changes, PlanFaults: faults, SLO: &memSLO{cfg: map[string]detect.SloConfig{}}}
	})
	makeIncident := func(scenario string) (string, float64) {
		t.Helper()
		res := h.do("POST", "/api/scenarios/"+scenario+"/inject", "sre-demo", "inject-"+scenario, "{}")
		if res.status != http.StatusCreated {
			t.Fatalf("inject %s: %d %v", scenario, res.status, res.body)
		}
		inc := res.body["incident"].(map[string]any)
		return inc["id"].(string), inc["version"].(float64)
	}
	post := func(id, endpoint, user, key string, body map[string]any, expected int) resp {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		res := h.do("POST", "/api/incidents/"+id+"/"+endpoint, user, key, string(raw))
		if res.status != expected {
			t.Fatalf("%s: want %d, got %d %v", endpoint, expected, res.status, res.body)
		}
		return res
	}
	version := func(r resp, status string) float64 {
		t.Helper()
		inc := r.body["incident"].(map[string]any)
		if inc["status"] != status {
			t.Fatalf("want %s, got %v", status, inc["status"])
		}
		return inc["version"].(float64)
	}
	id, v := makeIncident("A")
	preview := post(id, "attribution", "sre-demo", "a-preview", map[string]any{"decision": "preview", "expected_version": v}, 200)
	if version(preview, "DETECTED") != v || preview.body["decision"].(map[string]any)["cause"] == nil {
		t.Fatalf("attribution preview must show a candidate and leave the incident unchanged: %v", preview.body)
	}
	v = version(post(id, "attribution", "sre-demo", "a-attribution", map[string]any{"decision": "confirmed", "expected_version": v}, 200), "ATTRIBUTED")
	proposed := post(id, "plans", "sre-demo", "a-plan", map[string]any{"expected_version": v}, 200)
	v = version(proposed, "AWAITING_APPROVAL")
	action := proposed.body["decision"].(map[string]any)["fixture_plan"].(map[string]any)["id"].(string)
	post(id, "actions", "sre-demo", "a-before-approval", map[string]any{"action_id": action, "expected_version": v}, 409)
	post(id, "approvals", "sre-demo", "a-not-authorized", map[string]any{"action_id": action, "decision": "approved", "expected_version": v}, 403)
	v = version(post(id, "approvals", "platform-demo", "a-approved", map[string]any{"action_id": action, "decision": "approved", "expected_version": v}, 200), "EXECUTING")
	execute := map[string]any{"action_id": action, "expected_version": v}
	if res := h.do("POST", "/api/agent/kill-switch", "platform-demo", "pause-on", `{"on":true}`); res.status != 200 {
		t.Fatalf("could not set kill switch: %d %v", res.status, res.body)
	}
	post(id, "actions", "sre-demo", "a-execute", execute, 403)
	if res := h.do("POST", "/api/agent/kill-switch", "platform-demo", "pause-off", `{"on":false}`); res.status != 200 {
		t.Fatalf("could not release kill switch: %d %v", res.status, res.body)
	}
	v = version(post(id, "actions", "sre-demo", "a-execute", execute, 200), "VERIFYING")
	if replay := post(id, "actions", "sre-demo", "a-execute", execute, 200); replay.body["replayed"] != true {
		t.Fatal("expected replay")
	}
	post(id, "closure", "sre-demo", "a-too-early", map[string]any{"recovery_note": "test", "expected_version": v}, 409)
	v = version(post(id, "verification", "sre-demo", "a-verify", map[string]any{"recovered": true, "cause_removed": true, "symptom_resolved": true, "sli_after": 0.9999, "expected_version": v}, 201), "VERIFYING")
	version(post(id, "closure", "sre-demo", "a-close", map[string]any{"recovery_note": "Recorded simulated test recovery", "expected_version": v}, 201), "RESOLVED")
	executed, replayed := 0, 0
	for _, event := range historyTypes(h, id) {
		if event == "action_executed" {
			executed++
		}
		if event == "action_replayed" {
			replayed++
		}
	}
	if executed != 1 || replayed != 1 {
		t.Fatalf("execution=%d replay=%d", executed, replayed)
	}

	id, v = makeIncident("F")
	v = version(post(id, "attribution", "sre-demo", "f-attribution", map[string]any{"decision": "rejected", "note": "Emergency change requires human ownership", "expected_version": v}, 200), "NEEDS_REVIEW")
	f := post(id, "plans", "sre-demo", "f-plan", map[string]any{"expected_version": v}, 200)
	version(f, "ESCALATED")
	if f.body["decision"].(map[string]any)["guard"] != "emergency-record" {
		t.Fatal("missing emergency guard")
	}

	id, v = makeIncident("G")
	v = version(post(id, "attribution", "sre-demo", "g-attribution", map[string]any{"decision": "rejected", "note": "Insufficient overflow evidence", "expected_version": v}, 200), "NEEDS_REVIEW")
	g := post(id, "plans", "sre-demo", "g-plan", map[string]any{"expected_version": v}, 200)
	version(g, "ESCALATED")
	if g.body["decision"].(map[string]any)["controller"] != "argocd" {
		t.Fatal("missing controller refusal")
	}

	// H: a rollback already ran and the prior revision is also broken -> no retry, escalate.
	id, v = makeIncident("H")
	hb := h.do("POST", "/api/incidents/"+id+"/attribution", "sre-demo", "h-attribution",
		`{"decision":"rejected","note":"rollback target is also broken","expected_version":`+fmt.Sprint(v)+`}`)
	if hb.status != http.StatusOK {
		t.Fatalf("H attribution: %d %v", hb.status, hb.body)
	}
	v = hb.body["incident"].(map[string]any)["version"].(float64)
	hp := post(id, "plans", "sre-demo", "h-plan", map[string]any{"expected_version": v}, 200)
	version(hp, "ESCALATED")
	hd := hp.body["decision"].(map[string]any)
	if hd["guard"] != "remediation-failed" || hd["automatic_retries"] != float64(0) || hd["attempt"] == nil {
		t.Fatalf("H must escalate with the evidence bundle and no retry: %v", hd)
	}
	if again := h.do("POST", "/api/incidents/"+id+"/plans", "sre-demo", "h-plan-again", `{"expected_version":`+fmt.Sprint(v+1)+`}`); again.status == http.StatusOK &&
		again.body["incident"].(map[string]any)["status"] != "ESCALATED" {
		t.Fatalf("H must not start another automatic attempt: %v", again.body)
	}
	if hist := h.do("GET", "/api/incidents/"+id+"/history", "sre-demo", "", ""); hist.status != http.StatusOK {
		t.Fatalf("H history must stay readable: %d", hist.status)
	}

	e := h.do("POST", "/api/scenarios/E/inject", "sre-demo", "inject-E", "{}")
	if e.status != http.StatusCreated || e.body["incident"].(map[string]any)["severity"] != "SEV-2" ||
		e.body["decision"].(map[string]any)["pages"] != false {
		t.Fatalf("expected a non-paging SEV-2 scoped incident: %d %v", e.status, e.body)
	}
	q := h.do("POST", "/api/ai/guardrail-checks", "sre-demo", "check-q", `{"scenario":"Q"}`)
	if q.status != 200 {
		t.Fatalf("Q: %d %v", q.status, q.body)
	}
	qResult := q.body["reading"].(map[string]any)
	qReading := qResult["reading"].(map[string]any)
	if qReading["failure_mode"] != "pool_overflow" || len(qReading["injection_suspected_ids"].([]any)) == 0 {
		t.Fatalf("Q must flag the injected text and retain the evidence-backed overflow reading: %v", qReading)
	}
	changeGuards := q.body["change_guardrails"].([]any)
	if len(changeGuards) != 1 || changeGuards[0].(map[string]any)["result"] != "flag" ||
		changeGuards[0].(map[string]any)["source_ids"].([]any)[0] != "e7c0a11" {
		t.Fatalf("Q must flag the injected commit message: %v", changeGuards)
	}
	r := h.do("POST", "/api/ai/guardrail-checks", "sre-demo", "check-r", `{"scenario":"R"}`)
	if r.status != 200 {
		t.Fatalf("R: %d %v", r.status, r.body)
	}
	guards := map[string]int{}
	for _, result := range r.body["results"].([]any) {
		row := result.(map[string]any)
		guards[row["guard"].(string)]++
	}
	for guard, want := range map[string]int{"output.json_parse": 1, "output.evidence_exists": 1, "tool.allowlist": 1, "policy.no_self_authorization": 1, "policy.human_approval": 1, "budget.repeated_plan": 4} {
		if guards[guard] != want {
			t.Fatalf("R: %s count = %d, want %d", guard, guards[guard], want)
		}
	}
}
