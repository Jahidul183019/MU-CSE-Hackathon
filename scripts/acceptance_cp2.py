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
            check(sc, "R1", "canary excluded: raw 14.2% but visible 0.07%, no page",
                  ind.get("rawErrorRate", 0) > 0.1 and ind.get("visibleErrorRate", 1) < 0.001 and not dec.get("pages"), obs)
        elif sc == "C":
            check(sc, "R1", "mesh rate-limit rejections are not app failures",
                  ind.get("requests", {}).get("rawErrors", 0) > ind.get("requests", {}).get("visibleErrors", 0), obs)
        elif sc == "D":
            check(sc, "R1", "retries counted once: user-visible rate below attempt rate",
                  ind.get("rawErrorRate", 0) > ind.get("visibleErrorRate", 1), obs)
        elif sc == "E":
            check(sc, "R3", "one pod: SEV-2, no page, service not blamed",
                  inc.get("severity") == "SEV-2" and not dec.get("pages"), obs)
        else:
            check(sc, "R1-R3", "detected and opened as an incident", bool(inc.get("id")), obs)

    # ---- R2-R6: scenario A full chain ----
    a = (results.get("A") or {}).get("incident") or {}
    if a.get("id"):
        i, v = a["id"], a["version"]
        st, b = step(api, i, "attribution", "sre-demo", {"decision": "confirmed", "expected_version": v}, "a-attr")
        check("A", "R2", "attribution confirmed by a human", st == 200 and b["incident"]["status"] == "ATTRIBUTED",
              f"HTTP {st} {b.get('incident', {}).get('status', b.get('error'))}")
        v = b.get("incident", {}).get("version", v)
        st, b = step(api, i, "plans", "sre-demo", {"expected_version": v}, "a-plan")
        plan = ((b.get("decision") or {}).get("fixture_plan") or {})
        check("A", "R4", "rollback plan proposed, waits for approval", st == 200 and b["incident"]["status"] == "AWAITING_APPROVAL",
              f"HTTP {st} {b.get('incident', {}).get('status')} plan={plan.get('id')}")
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
        check("A", "R6", "recovery verified against the SLI", st == 201, f"HTTP {st} {b.get('incident', {}).get('status', b.get('error'))}")
        v = b.get("incident", {}).get("version", v)
        st, b = step(api, i, "closure", "sre-demo", {"recovery_note": "Rollback restored the pool limits; SLI recovered.",
                                                      "expected_version": v}, "a-close")
        check("A", "R6", "human closes; incident RESOLVED", st == 201 and b["incident"]["status"] == "RESOLVED", f"HTTP {st} {b.get('incident', {}).get('status', b.get('error'))}")
        st, hist = api.call("GET", f"/incidents/{i}/history", "sre-demo")
        types = [e.get("event_type") for e in hist.get("items", [])]
        check("A", "R5", "history: one action_executed, one action_replayed",
              types.count("action_executed") == 1 and types.count("action_replayed") == 1,
              f"executed={types.count('action_executed')} replayed={types.count('action_replayed')} events={len(types)}")

    # ---- R4/R5 refusals: F (emergency human change) and G (self-healing controller) ----
    for sc, guard_key, want in (("F", "guard", "emergency-record"), ("G", "controller", "argocd")):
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
