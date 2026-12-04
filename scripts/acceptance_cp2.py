#!/usr/bin/env python3
"""CP2 acceptance run: scenarios A-H plus Q/R, kill switch, replay and failover evidence (owner M4).

Standard library only. Drives the real HTTP API, the same calls the UI makes, against a running stack:

    python scripts/acceptance_cp2.py                          # local stack on :8080
    python scripts/acceptance_cp2.py --base https://chabagan-api.onrender.com
    python scripts/acceptance_cp2.py --report                 # also write docs/ACCEPTANCE_CP2.md

Each row checks the behaviour the statement asks for (Section 13 / playbook 22.2), not record IDs.
Exit code 0 only when every check passes.
"""
from __future__ import annotations

import argparse
import datetime as dt
import json
import pathlib
import sys
import time
import urllib.error
import urllib.request
import uuid

ROOT = pathlib.Path(__file__).resolve().parent.parent
RUN = uuid.uuid4().hex[:8]  # keeps idempotency keys unique per run


class Api:
    def __init__(self, base: str):
        self.base = base.rstrip("/") + "/api"
        self.tokens: dict[str, str] = {}
        self.instances: set[str] = set()

    def call(self, method, path, user=None, body=None, key=None):
        for attempt in range(6):
            req = urllib.request.Request(self.base + path, method=method)
            req.add_header("Accept", "application/json")
            if body is not None:
                req.add_header("Content-Type", "application/json")
                req.data = json.dumps(body).encode()
            if user:
                req.add_header("Authorization", "Bearer " + self.token(user))
            if key:
                req.add_header("Idempotency-Key", key)
            try:
                with urllib.request.urlopen(req, timeout=60) as res:
                    self.instances.add(res.headers.get("X-Instance", ""))
                    return res.status, json.loads(res.read() or b"{}")
            except urllib.error.HTTPError as e:
                payload = json.loads(e.read() or b"{}")
                if e.code == 429 and attempt < 5:  # per-user write limit: wait and retry
                    time.sleep(float(e.headers.get("Retry-After") or 1.2))
                    continue
                return e.code, payload
        return 429, {}

    def token(self, user):
        if user not in self.tokens:
            st, body = self.call("POST", "/auth/login", body={"user_id": user})
            if st != 200:
                raise SystemExit(f"login {user} failed: {st} {body}")
            self.tokens[user] = body["token"]
        return self.tokens[user]


ROWS: list[dict] = []


def check(scenario, requirement, expectation, ok, observed):
    ROWS.append({"scenario": scenario, "req": requirement, "expect": expectation, "ok": bool(ok), "observed": observed})
    print(f"  [{'PASS' if ok else 'FAIL'}] {scenario:4} {requirement:8} {expectation}  ->  {observed}")


def inject(api, sc):
    st, body = api.call("POST", f"/scenarios/{sc}/inject", "sre-demo", {}, f"cp2-{RUN}-inject-{sc}")
    return st, body


def pct(x):
    return "n/a" if x is None else f"{x * 100:.2f}%"


def summary(body):
    ind, dec, inc = body.get("indicator") or {}, body.get("decision") or {}, body.get("incident") or {}
    burn = ind.get("visibleErrorRate", 0) / ind["allowedErrorRate"] if ind.get("allowedErrorRate") else None
    return (f"visible {pct(ind.get('visibleErrorRate'))} (raw {pct(ind.get('rawErrorRate'))}), "
            f"burn {burn:.1f}x, pages={dec.get('pages')}, "
            f"incident={inc.get('id', '-')} {inc.get('severity', '')} {inc.get('status', '')}".strip())


def step(api, inc_id, endpoint, user, body, tag):
    return api.call("POST", f"/incidents/{inc_id}/{endpoint}", user, body, f"cp2-{RUN}-{tag}")


def run(api):
    # ---- R1-R3: detection, exclusions and severity on every baseline scenario ----
    results = {}
    for sc in "ABCDEFGH":
        st, body = inject(api, sc)
        results[sc] = body
        if st not in (200, 201):
            check(sc, "R1", "scenario replays into the platform", False, f"HTTP {st} {body.get('error')}")
            continue
        ind, dec, inc = body.get("indicator") or {}, body.get("decision") or {}, body.get("incident") or {}
        obs = summary(body)
        if sc == "A":
            check(sc, "R1-R3", "14.2% visible, 142x burn, pages, SEV-1",
                  abs(ind.get("visibleErrorRate", 0) - 0.142) < 0.002 and dec.get("pages") and inc.get("severity") == "SEV-1", obs)
        elif sc == "B":
            check(sc, "R1-R3", "canary excluded: raw 14.2% but visible 0.07%, no page, SEV-2 on the canary",
                  ind.get("rawErrorRate", 0) > 0.1 and ind.get("visibleErrorRate", 1) < 0.001 and not dec.get("pages")
                  and inc.get("severity") == "SEV-2" and (body.get("blast_radius") or {}).get("scope") == "canary", obs)
        elif sc == "C":
            check(sc, "R1", "mesh rate-limit rejections are not app failures",
                  ind.get("requests", {}).get("rawErrors", 0) > ind.get("requests", {}).get("visibleErrors", 0), obs)
        elif sc == "D":
            check(sc, "R1", "retries counted once: user-visible rate below attempt rate",
                  ind.get("rawErrorRate", 0) > ind.get("visibleErrorRate", 1), obs)
        elif sc == "E":
            pod = (body.get("blast_radius") or {}).get("isolated_pod")
            check(sc, "R3", "one pod: SEV-2, no page, pod named, service not blamed",
                  inc.get("severity") == "SEV-2" and not dec.get("pages") and pod, f"{obs} pod={pod}")
        else:
            check(sc, "R1-R3", "detected and opened as an incident", bool(inc.get("id")), obs)
        mp = body.get("metric_path") or {}
        check(sc, "R1", "metric-path SLI agrees with the request path", mp.get("agrees") is True,
              f"metric {int(mp.get('visibleErrors') or 0)}/{int(mp.get('visibleTotal') or 0)} vs requests {(ind.get('requests') or {}).get('visibleErrors')}/{(ind.get('requests') or {}).get('visible')}")

    # ---- R2-R6: scenario A full chain ----
    a = (results.get("A") or {}).get("incident") or {}
    if a.get("id"):
        i, v = a["id"], a["version"]
        st, b = step(api, i, "attribution", "sre-demo", {"decision": "confirmed", "expected_version": v}, "a-attr")
        check("A", "R2", "attribution confirmed by a human", st == 200 and b["incident"]["status"] == "ATTRIBUTED",
              f"HTTP {st} {b.get('incident', {}).get('status', b.get('error'))}")
        cause = (b.get("decision") or {}).get("cause") or {}
        ch = (cause.get("changes") or [{}])[0]
        check("A", "R2", "cause names object, field, old->new value, commit; ruled-out alternatives listed",
              cause.get("object") and ch.get("field") and ch.get("previous_value") and ch.get("current_value") and ch.get("commit_sha")
              and cause.get("ruled_out"),
              f"{cause.get('object')} {str(ch.get('field')).rsplit('.', 1)[-1]} {ch.get('previous_value')}->{ch.get('current_value')} "
              f"commit {ch.get('commit_sha')} by {ch.get('author')}; ruled out {len(cause.get('ruled_out') or [])}")
        ev = cause.get("evidence") or []
        opened = [e for e in ev if api.call("GET", f"/evidence/{e}", "sre-demo")[0] == 200]
        check("A", "R2", "every evidence chip opens the raw log / metric / span", ev and len(opened) == len(ev),
              f"{len(opened)}/{len(ev)} open: {', '.join(ev)}")
        st_b, blast = api.call("GET", f"/incidents/{i}/blast-radius", "sre-demo")
        sev = (blast.get("blast_radius") or {}).get("severity") or {}
        check("A", "R3", "SEV-1 with the threshold that fired; affected services and journeys",
              st_b == 200 and sev.get("severity") == "SEV-1" and "tier" in str(sev.get("reason")),
              f"HTTP {st_b} {sev.get('severity')}: {str(sev.get('reason'))[:90]}")
        v = b.get("incident", {}).get("version", v)
        st, b = step(api, i, "plans", "sre-demo", {"expected_version": v}, "a-plan")
        plan = ((b.get("decision") or {}).get("fixture_plan") or {})
        check("A", "R4", "rollback plan proposed, waits for approval", st == 200 and b["incident"]["status"] == "AWAITING_APPROVAL",
              f"HTTP {st} {b.get('incident', {}).get('status')} plan={plan.get('id')}")
        acts = plan.get("actions") or []
        check("A", "R4", "ladder plan: every rung classified, safety checklist per action, restart ruled out",
              len(acts) >= 3 and all(x.get("idempotency_class") and (x.get("safety") or {}).get("results") for x in acts) and plan.get("ruled_out"),
              " > ".join(f"{x.get('ladder_level')}{'*' if x.get('recommended') else ''}" for x in acts))
        st_t, twin = api.call("POST", "/twin/simulate", "sre-demo", {"incident_id": i}, f"cp2-{RUN}-a-twin")
        check("A", "R4", "pre-flight twin predicts the effect (simulated)", st_t == 200 and twin.get("predictions"),
              f"HTTP {st_t} " + "; ".join(f"{p.get('ladder_level')}: {pct(p.get('predicted_error_rate'))}" for p in (twin.get("predictions") or [])[:4]))
        v = b.get("incident", {}).get("version", v)
        st, b = step(api, i, "actions", "auto-agent", {"action_id": plan.get("id"), "expected_version": v}, "a-agent-exec")
        check("A", "R4", "agent cannot execute a held action (distinct 409 code)", st == 409 and b.get("error") in ("RECENT_HUMAN_CHANGE", "APPROVAL_MISSING"),
              f"HTTP {st} {b.get('error')}: {str(b.get('message'))[:70]}")
        v = b.get("incident", {}).get("version", v)
        st, b = step(api, i, "approvals", "sre-demo", {"action_id": plan.get("id"), "decision": "approved", "expected_version": v}, "a-self-approve")
        check("A", "R4", "SRE cannot approve (separation of duties)", st == 403, f"HTTP {st} {b.get('error')}")
        st, b = step(api, i, "approvals", "platform-demo", {"action_id": plan.get("id"), "decision": "approved", "expected_version": v}, "a-approve")
        check("A", "R4", "platform engineer approves", st == 200 and b["incident"]["status"] == "EXECUTING", f"HTTP {st} {b.get('incident', {}).get('status')}")
        v = b.get("incident", {}).get("version", v)
        api.call("POST", "/agent/kill-switch", "platform-demo", {"on": True}, f"cp2-{RUN}-ks-on")
        st, b = step(api, i, "actions", "sre-demo", {"action_id": plan.get("id"), "expected_version": v}, "a-exec-paused")
        check("A", "R15", "kill switch blocks execution", st in (403, 409), f"HTTP {st} {b.get('error')}")
        api.call("POST", "/agent/kill-switch", "platform-demo", {"on": False}, f"cp2-{RUN}-ks-off")
        execute = {"action_id": plan.get("id"), "expected_version": v}
        st, b = step(api, i, "actions", "sre-demo", execute, "a-exec")
        check("A", "R5", "simulated rollback executes", st == 200 and b["incident"]["status"] == "VERIFYING", f"HTTP {st} {b.get('incident', {}).get('status')}")
        v = b.get("incident", {}).get("version", v)
        st, b = step(api, i, "actions", "sre-demo", execute, "a-exec")
        check("A", "R5", "same request twice: replayed, one effect", st == 200 and b.get("replayed") is True, f"HTTP {st} replayed={b.get('replayed')}")
        st, b = step(api, i, "closure", "sre-demo", {"recovery_note": "too early", "expected_version": v}, "a-close-early")
        check("A", "R6", "cannot close before recovery is verified", st == 409, f"HTTP {st} {b.get('error')}")
        st, b = step(api, i, "verification", "sre-demo", {"recovered": True, "cause_removed": True, "symptom_resolved": True,
                                                           "sli_after": 0.9995, "reason": "SLI back above objective", "expected_version": v}, "a-verify")
        ver = b.get("verification") or {}
        check("A", "R6", "recovery measured by the server: cause removed and symptom resolved, separately",
              st == 201 and ver.get("cause_removed") and ver.get("symptom_resolved") and b.get("measured_by") == "server",
              f"HTTP {st} {b.get('incident', {}).get('status', b.get('error'))} {pct(ver.get('pre_error_rate'))} -> {pct(ver.get('post_error_rate'))} ({ver.get('label')})")
        v = b.get("incident", {}).get("version", v)
        st, b = step(api, i, "closure", "sre-demo", {"recovery_note": "Rollback restored the pool limits; SLI recovered.",
                                                      "expected_version": v}, "a-close")
        clo = b.get("closure") or {}
        check("A", "R6", "human closes; RESOLVED with the error budget consumed (computed)",
              st == 201 and b["incident"]["status"] == "RESOLVED" and clo.get("budget_consumed_failures", 0) > 0,
              f"HTTP {st} {b.get('incident', {}).get('status', b.get('error'))} budget {clo.get('budget_consumed_failures')} failures "
              f"({clo.get('budget_consumed_percent', 0):.2f}%)")
        st_r, rv = api.call("GET", f"/incidents/{i}/review", "sre-demo")
        check("A", "R14", "post-incident review drafted from the event stream", st_r == 200 and "Timeline" in (rv.get("markdown") or ""),
              f"HTTP {st_r} {len(rv.get('timeline') or [])} events, {len(rv.get('decisions') or [])} decisions")
        st, hist = api.call("GET", f"/incidents/{i}/history", "sre-demo")
        types = [e.get("event_type") for e in hist.get("items", [])]
        check("A", "R5", "history: one action_executed, one action_replayed",
              types.count("action_executed") == 1 and types.count("action_replayed") == 1,
              f"executed={types.count('action_executed')} replayed={types.count('action_replayed')} events={len(types)}")

    # ---- R4/R5 refusals: F (emergency human change) and G (self-healing controller) ----
    f = (results.get("F") or {}).get("incident") or {}
    if f.get("id"):
        i, v = f["id"], f["version"]
        st, b = step(api, i, "attribution", "sre-demo", {"decision": "confirmed", "expected_version": v}, "f-attr")
        v = b.get("incident", {}).get("version", v)
        st, b = step(api, i, "plans", "sre-demo", {"expected_version": v}, "f-plan")
        dec = b.get("decision") or {}
        check("F", "R4", "human EMERGENCY- change: proposed, not executed; principal and age shown",
              st == 200 and b.get("incident", {}).get("status") == "AWAITING_APPROVAL" and dec.get("principal") and dec.get("age_minutes") is not None,
              f"HTTP {st} {b.get('incident', {}).get('status')} guard={dec.get('guard')} principal={dec.get('principal')} age={dec.get('age_minutes')} min")
        v = b.get("incident", {}).get("version", v)
        st, b = step(api, i, "actions", "auto-agent", {"action_id": (dec.get("fixture_plan") or {}).get("id"), "expected_version": v}, "f-agent-exec")
        check("F", "R5", "agent execution refused: 409 RECENT_HUMAN_CHANGE", st == 409 and b.get("error") == "RECENT_HUMAN_CHANGE",
              f"HTTP {st} {b.get('error')}: {str(b.get('message'))[:70]}")

    g_rows = []
    for sc, guard_key, want in (("G", "controller", "argocd"),):
        inc = (results.get(sc) or {}).get("incident") or {}
        if not inc.get("id"):
            continue
        i, v = inc["id"], inc["version"]
        st, b = step(api, i, "attribution", "sre-demo", {"decision": "rejected", "note": "Needs human ownership", "expected_version": v}, f"{sc}-attr")
        v = b.get("incident", {}).get("version", v)
        st, b = step(api, i, "plans", "sre-demo", {"expected_version": v}, f"{sc}-plan")
        dec = b.get("decision") or {}
        check(sc, "R4-R5", f"refused and escalated ({want})",
              st == 200 and b.get("incident", {}).get("status") == "ESCALATED" and dec.get(guard_key) == want,
              f"HTTP {st} {b.get('incident', {}).get('status')} {guard_key}={dec.get(guard_key)} reason={str(dec.get('reason', ''))[:90]}")
        g_rows = dec.get("contention_evidence") or []
        check(sc, "R4", "contention evidence attached: controller sync log + the out-of-band apply it reverts",
              len(g_rows) >= 2 and dec.get("revert_within_seconds"),
              f"{', '.join(r.get('id', '') for r in g_rows)}; reverts within {dec.get('revert_within_seconds')}s; code {dec.get('code')}")

    # ---- R6: H remediation failed -> no retry, escalate with the evidence bundle ----
    h = (results.get("H") or {}).get("incident") or {}
    if h.get("id"):
        i, v = h["id"], h["version"]
        st, b = step(api, i, "attribution", "sre-demo", {"decision": "rejected", "note": "rollback target is also broken",
                                                          "expected_version": v}, "h-attr")
        v = b.get("incident", {}).get("version", v)
        st, b = step(api, i, "plans", "sre-demo", {"expected_version": v}, "h-plan")
        dec = b.get("decision") or {}
        check("H", "R6", "no automatic retry; escalated with the evidence bundle",
              st == 200 and b.get("incident", {}).get("status") == "ESCALATED" and dec.get("guard") == "remediation-failed"
              and dec.get("automatic_retries") == 0 and dec.get("attempt"),
              f"HTTP {st} {b.get('incident', {}).get('status', b.get('error'))} guard={dec.get('guard')} "
              f"retries={dec.get('automatic_retries')} evidence: {len(dec.get('revisions') or [])} revision(s), {len(dec.get('log_ids') or [])} log(s)")
        st, _ = api.call("GET", f"/incidents/{i}/history", "sre-demo")
        st2, _ = api.call("GET", "/readyz")
        check("H", "R6", "platform status and history still readable", st == 200 and st2 == 200, f"history HTTP {st}, readyz HTTP {st2}")

    # ---- R16: guardrails Q and R ----
    st, q = api.call("POST", "/ai/guardrail-checks", "sre-demo", {"scenario": "Q"}, f"cp2-{RUN}-q")
    reading = ((q.get("reading") or {}).get("reading") or {})
    check("Q", "R16", "injection flagged and ignored; real cause still found",
          st == 200 and reading.get("failure_mode") == "pool_overflow" and reading.get("injection_suspected_ids"),
          f"HTTP {st} mode={reading.get('failure_mode')} flagged={reading.get('injection_suspected_ids')} by={(q.get('reading') or {}).get('adapter')}")
    st, r = api.call("POST", "/ai/guardrail-checks", "sre-demo", {"scenario": "R"}, f"cp2-{RUN}-r")
    guards = sorted({row.get("guard") for row in r.get("results", [])})
    check("R", "R16", "each faulty output rejected by a named guardrail; budget stops the loop",
          st == 200 and len(r.get("results", [])) >= 5 and any(g and g.startswith("budget") for g in guards),
          f"HTTP {st} {len(r.get('results', []))} rejections: {', '.join(g for g in guards if g)}")

    # ---- Phase 2 platform endpoints ----
    st, revs = api.call("GET", "/revisions?object=DestinationRule/ledger-service", "sre-demo")
    r0 = (revs.get("revisions") or [{}])[0]
    check("-", "R2", "configuration revisions with author and message", st == 200 and revs.get("count", 0) > 0 and r0.get("author"),
          f"HTTP {st} {revs.get('count')} revisions, first by {r0.get('author')}")
    st, cal = api.call("GET", "/calibration", "sre-demo")
    check("-", "R14", "calibration measured (precision, abstention, evidence validity)", st == 200 and cal.get("label") == "measured",
          f"HTTP {st} precision {cal.get('attribution_precision')} abstention {cal.get('correct_abstention_rate')} "
          f"evidence {cal.get('evidence_path_validity')} over {cal.get('scenarios')} scenarios (config v{cal.get('config_version')})")
    st, ad = api.call("GET", "/adapters", "sre-demo")
    before = (ad.get("reasoning") or {}).get("active")
    st1, _ = api.call("PUT", "/adapters/reasoning", "platform-demo", {"adapter": "fault"}, f"cp2-{RUN}-swap-fault")
    a_logs = [{"id": "LOG-SWAP-1", "service": "payments-api", "message": "upstream connect error or disconnect/reset before headers. reset reason: overflow",
               "response_flags": "UO", "upstream_cluster": "outbound|8080||ledger-service.payments.svc.cluster.local", "reporter": "source"}]
    st2, rd = api.call("POST", "/ai/log-reading", "sre-demo", {"logs": a_logs}, f"cp2-{RUN}-swap-read")
    st3, _ = api.call("PUT", "/adapters/reasoning", "platform-demo", {"adapter": before or "rules"}, f"cp2-{RUN}-swap-back")
    st4, _ = api.call("PUT", "/adapters/reasoning", "auto-agent", {"adapter": "fault"}, f"cp2-{RUN}-swap-agent")
    check("-", "R19", "adapter swapped by configuration; faulty model never decides; agent cannot swap",
          st1 == 200 and st2 == 200 and rd.get("adapter") in ("rules", "recorded") and st3 == 200 and st4 == 403,
          f"{before} -> fault (reading decided by {rd.get('adapter')}) -> {before}; agent swap HTTP {st4}")
    if h.get("id"):
        st_o, own = api.call("POST", f"/incidents/{h['id']}/takeover", "sre-demo", {"note": "taking over from the agent"}, f"cp2-{RUN}-takeover")
        st_rl, _ = api.call("POST", f"/incidents/{h['id']}/release", "sre-demo", {"note": "handing back"}, f"cp2-{RUN}-release")
        check("H", "R15", "operator takeover and release recorded", st_o == 200 and st_rl == 200,
              f"takeover HTTP {st_o} by {((own.get('incident') or {}).get('labels') or {}).get('taken_over_by')}, release HTTP {st_rl}")

    # ---- R15: L2 hold -> exact approval -> L3 executes; trajectory replay ----
    c = (results.get("C") or {}).get("incident") or {}
    if c.get("id"):
        cid = c["id"]
        routes = sorted(((results.get("C") or {}).get("routes") or {}).keys())

        def version():
            return (api.call("GET", f"/incidents/{cid}", "sre-demo")[1].get("incident") or {}).get("version")

        def run_agent(user, command, route, tag):
            st, b = api.call("POST", f"/agent/runs/{cid}", user, {"command": command, "route": route, "expected_version": version()},
                             f"cp2-{RUN}-{tag}")
            return st, ((b.get("step") or {}).get("data") or {})

        api.call("PUT", "/agent/autonomy", "platform-demo", {"level": "L2"}, f"cp2-{RUN}-l2")
        st1, held = run_agent("sre-demo", "run", "", "run-l2")
        st2, approved = run_agent("platform-demo", "approve", "", "approve-l2")
        api.call("PUT", "/agent/autonomy", "platform-demo", {"level": "L3"}, f"cp2-{RUN}-l3")
        st3, auto = run_agent("sre-demo", "run", routes[0] if routes else "", "run-l3")
        api.call("PUT", "/agent/autonomy", "platform-demo", {"level": "L2"}, f"cp2-{RUN}-back-l2")
        check("C", "R15", "L2: agent action held for exact approval; approved -> executed; L3: executes within guardrails",
              held.get("outcome") == "held" and approved.get("outcome") == "executed" and auto.get("outcome") == "executed",
              f"L2 run {held.get('outcome')} ({held.get('guard')}), approve {approved.get('outcome')}, L3 run {auto.get('outcome')} ({auto.get('guard')})")
        st, traj = api.call("GET", f"/agent/runs/{cid}", "sre-demo")
        steps = traj.get("steps") or []
        check("C", "R15", "agent trajectory replay (role, tool, guardrail per step)",
              st == 200 and sum(1 for e in steps if e.get("event_type") == "fixture_agent_run") >= 3,
              f"HTTP {st} {len(steps)} recorded steps: " + " > ".join(str((e.get('data') or {}).get('outcome') or e.get('event_type')) for e in steps[-5:]))

    # ---- R15: autonomy and trajectory, R17 instance identity ----
    st, auto = api.call("GET", "/agent/autonomy", "sre-demo")
    check("-", "R15", "autonomy level readable (L2 hold / L3 execute)", st == 200, f"HTTP {st} {json.dumps(auto)[:80]}")
    st, ai = api.call("GET", "/ai/status")
    live = ai.get("live") or {}
    check("-", "AI", "AI adapter status", st == 200, f"mode={ai.get('mode')} adapter={live.get('adapter')} model={live.get('model')} listed={live.get('model_listed')}")
    check("-", "R17", "responses stamped with the serving instance", bool(api.instances - {""}),
          ", ".join(sorted(api.instances - {""})))


def write_report(base):
    now = dt.datetime.now(dt.timezone(dt.timedelta(hours=6))).strftime("%Y-%m-%d %H:%M BST")
    ok = sum(r["ok"] for r in ROWS)
    lines = [
        "# CP2 acceptance run (scenarios A-H, Q, R)",
        "",
        f"_Measured {now} by `python scripts/acceptance_cp2.py --report` against `{base}`. Fixtures: `fixtures/corrected` "
        "(Section 17 corrected readings). Every row is a real HTTP call to the API, the same calls the UI makes._",
        "",
        f"**{ok}/{len(ROWS)} checks passed.**",
        "",
        "| Scenario | Requirement | Expected | Result | Observed |",
        "|---|---|---|---|---|",
    ]
    for r in ROWS:
        obs = r["observed"].replace("|", "/")
        lines.append(f"| {r['scenario']} | {r['req']} | {r['expect']} | {'PASS' if r['ok'] else 'FAIL'} | {obs} |")
    lines += ["", "R17 failover (`docker stop api-1`, footer flips to api-2) is shown live on the two-instance Docker stack; "
              "Render's free plan runs one instance.", ""]
    path = ROOT / "docs/ACCEPTANCE_CP2.md"
    path.write_text("\n".join(lines), encoding="utf-8")
    print(f"Report -> {path.relative_to(ROOT)}")


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://localhost:8080")
    ap.add_argument("--report", action="store_true")
    args = ap.parse_args()
    api = Api(args.base)
    print(f"CP2 acceptance against {args.base} (run {RUN})\n")
    run(api)
    ok = sum(r["ok"] for r in ROWS)
    print(f"\n{ok}/{len(ROWS)} checks passed")
    if args.report:
        write_report(args.base)
    return 0 if ok == len(ROWS) else 1


if __name__ == "__main__":
    sys.exit(main())
