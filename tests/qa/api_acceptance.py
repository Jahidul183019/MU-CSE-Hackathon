#!/usr/bin/env python3
"""QA acceptance tests for the R1 detection API, run through nginx.

Standard library only. The expected numbers are computed here, independently of the
backend, straight from the fixture rows (the three exclusion rules of the statement),
so the test also holds for a regenerated fixture set.

    python3 tests/qa/api_acceptance.py                                   # http://localhost:8080, fixtures/corrected
    python3 tests/qa/api_acceptance.py --base http://localhost:8090 --fixtures /path/to/seed7/corrected

Mutating checks (SLO edit, scenario inject) change state: run `make demo-reset` afterwards.
The SLO is restored to its starting objective at the end.
"""
from __future__ import annotations

import argparse
import json
import math
import sys
import urllib.error
import urllib.request
import uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
RULES = {
    "canary-route": lambda r: r["is_canary"],
    "mesh-local-rate-limit": lambda r: r["mesh_rejected"],
    "retried-attempt": lambda r: r["attempt_number"] > 1,
}
RESULTS: list[tuple[str, bool, str]] = []


def check(name: str, ok: bool, detail: str = "") -> None:
    RESULTS.append((name, bool(ok), detail))
    print(f"  [{'PASS' if ok else 'FAIL'}] {name}" + (f"  ({detail})" if detail else ""))


def call(base, method, path, token=None, body=None, key=None):
    req = urllib.request.Request(base + path, method=method)
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    if key:
        req.add_header("Idempotency-Key", key)
    try:
        with urllib.request.urlopen(req, data=data, timeout=20) as res:
            raw = res.read()
            return res.status, (json.loads(raw) if raw else {})
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, (json.loads(raw) if raw else {})
        except json.JSONDecodeError:
            return e.code, {"raw": raw.decode(errors="replace")}


def expected_from_fixture(path: Path, objective: float) -> dict:
    d = json.loads(path.read_text(encoding="utf-8"))
    cols = d["request_observations"]["columns"]
    rows = [dict(zip(cols, r)) for r in d["request_observations"]["rows"]]
    removed = {k: sum(1 for r in rows if f(r)) for k, f in RULES.items()}
    kept = [r for r in rows if not any(f(r) for f in RULES.values())]
    errs = sum(r["outcome"] == "error" for r in kept)
    rate = errs / len(kept) if kept else 0.0
    return {"raw": len(rows), "rawErrors": sum(r["outcome"] == "error" for r in rows), "visible": len(kept),
            "visibleErrors": errs, "removed": removed, "rate": rate, "burn": rate / (1 - objective)}


def close(a: float, b: float, rel: float = 1e-6) -> bool:
    return math.isclose(a, b, rel_tol=rel, abs_tol=1e-9)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://localhost:8080")
    ap.add_argument("--fixtures", default=str(ROOT / "fixtures/corrected"))
    ap.add_argument("--read-only", action="store_true", help="skip SLO edits and scenario injection")
    args = ap.parse_args()
    base, fx = args.base.rstrip("/"), Path(args.fixtures)
    print(f"R1 acceptance against {base}, oracle from {fx}\n")

    st, slo = call(base, "GET", "/api/slo")
    check("GET /api/slo answers", st == 200 and "objective" in slo, f"{st}")
    objective0, version0 = slo.get("objective", 0.999), slo.get("version")
    st, scen = call(base, "GET", "/api/scenarios")
    ids = [s["id"] for s in scen.get("items", [])]
    check("GET /api/scenarios lists A-H", st == 200 and all(x in ids for x in "ABCDEFGH"), ",".join(ids))

    print("\nR1 numbers per scenario (API vs independent oracle)")
    for sid in "ABCDEFGH":
        f = fx / f"scenario-{sid}.compact.json"
        if not f.exists():
            check(f"{sid}: fixture present", False, str(f))
            continue
        exp = expected_from_fixture(f, objective0)
        st, body = call(base, "GET", f"/api/observations?scenario={sid}")
        ind = body.get("indicator", {})
        req = ind.get("requests", {})
        got_removed = {e["ruleId"]: e["removed"] for e in ind.get("exclusions", [])}
        ok_counts = (st == 200 and req.get("raw") == exp["raw"] and req.get("rawErrors") == exp["rawErrors"]
                     and req.get("visible") == exp["visible"] and req.get("visibleErrors") == exp["visibleErrors"])
        check(f"{sid}: request counts", ok_counts,
              f"api {req.get('visibleErrors')}/{req.get('visible')} raw {req.get('rawErrors')}/{req.get('raw')}; "
              f"oracle {exp['visibleErrors']}/{exp['visible']} raw {exp['rawErrors']}/{exp['raw']}")
        check(f"{sid}: removed per exclusion rule", got_removed == exp["removed"], f"api {got_removed} oracle {exp['removed']}")
        burn = ind.get("singleWindowBurn", -1)
        check(f"{sid}: burn rate", close(burn, exp["burn"]), f"api {burn:.4f}x oracle {exp['burn']:.4f}x")
        ladder = slo.get("ladder", [])
        exp_pages = any(exp["burn"] >= t["factor"] for t in ladder)  # assume_held: every window burns at the observed rate
        check(f"{sid}: pages decision", ind.get("pages") == exp_pages, f"api {ind.get('pages')} oracle {exp_pages}")
        sli = ind.get("sli")
        check(f"{sid}: SLI = 1 - user-visible error rate", sli is not None and close(sli, 1 - exp["rate"]), f"{sli}")

    print("\nStatement cases (tests/acceptance/cases-part1.json, corrected readings)")
    spec = json.loads((ROOT / "tests/acceptance/cases-part1.json").read_text(encoding="utf-8"))
    if fx.resolve() == (ROOT / "fixtures/corrected").resolve():
        for case in spec["cases"]:
            uv = (case.get("corrected") or {}).get("user_visible") or case.get("user_visible")
            if not uv or "errors" not in uv:
                continue
            st, body = call(base, "GET", f"/api/observations?scenario={case['id']}")
            req = body.get("indicator", {}).get("requests", {})
            ok = req.get("visibleErrors") == uv["errors"] and req.get("visible") == uv["total"]
            detail = f"api {req.get('visibleErrors')}/{req.get('visible')} spec {uv['errors']}/{uv['total']}"
            if "burn_rate" in uv:
                b = body["indicator"].get("singleWindowBurn", -1)
                ok = ok and close(round(b, 1), float(uv["burn_rate"]), 1e-3)
                detail += f", burn {b:.2f}x spec {uv['burn_rate']}x"
            check(f"{case['id']}: matches the statement", ok, detail)
    else:
        print("  (skipped: statement numbers are for the committed seed only)")

    print("\nErrors and unknown inputs")
    st, body = call(base, "GET", "/api/observations?scenario=ZZ")
    check("unknown scenario -> 404 NOT_FOUND", st == 404 and body.get("error") == "NOT_FOUND", f"{st} {body.get('error')}")
    st, body = call(base, "GET", "/api/slo/no-such-service")
    check("unknown service -> 404 NOT_FOUND", st == 404 and body.get("error") == "NOT_FOUND", f"{st} {body.get('error')}")
    st, body = call(base, "PUT", "/api/slo/payments-api", body={"objective": 0.99})
    check("anonymous SLO edit -> 401", st == 401, f"{st} {body.get('error')}")
    st, body = call(base, "POST", "/api/scenarios/A/inject", body={})
    check("anonymous inject -> 401", st == 401, f"{st} {body.get('error')}")

    if args.read_only:
        return summary()

    tokens = {}
    for user in ("sre-demo", "platform-demo", "owner-demo", "manager-demo", "auto-agent"):
        st, body = call(base, "POST", "/api/auth/login", body={"user_id": user})
        tokens[user] = body.get("token")
    sre = tokens["sre-demo"]
    check("demo users sign in", all(tokens.values()))

    print("\nSLO edit and recompute (R1)")
    st, cur = call(base, "GET", "/api/slo/payments-api")
    v = cur.get("version")
    bad = dict(cur, objective=1.5)
    st, body = call(base, "PUT", "/api/slo/payments-api", sre, bad, str(uuid.uuid4()))
    check("objective 1.5 -> 422 names the field", st == 422 and body.get("context", {}).get("field") == "objective",
          f"{st} {body.get('error')} {body.get('context')}")
    st, body = call(base, "PUT", "/api/slo/payments-api", sre, dict(cur, objective=0), str(uuid.uuid4()))
    check("objective 0 -> 422", st == 422, f"{st} {body.get('error')}")
    st, body = call(base, "PUT", "/api/slo/payments-api", sre, dict(cur, service="ledger-service"), str(uuid.uuid4()))
    check("service in body differs from URL -> 422", st == 422, f"{st} {body.get('error')}")
    st, body = call(base, "PUT", "/api/slo/payments-api", sre, dict(cur, objective=0.99, version=(v or 1) + 7), str(uuid.uuid4()))
    check("stale/foreign version -> 409 CONCURRENT_UPDATE", st == 409 and body.get("error") == "CONCURRENT_UPDATE", f"{st} {body.get('error')}")

    key = str(uuid.uuid4())
    st, saved = call(base, "PUT", "/api/slo/payments-api", sre, dict(cur, objective=0.99), key)
    check("SRE sets objective 99% -> 200, version +1", st == 200 and saved.get("version") == (v or 0) + 1,
          f"{st} v{v} -> v{saved.get('version')}")
    st2, again = call(base, "PUT", "/api/slo/payments-api", sre, dict(cur, objective=0.99), key)
    check("same Idempotency-Key replays, no second version", st2 in (200, 201) and again.get("version") == saved.get("version"),
          f"{st2} v{again.get('version')}")
    exp_a = expected_from_fixture(fx / "scenario-A.compact.json", 0.99)
    st, body = call(base, "GET", "/api/observations?scenario=A")
    b = body.get("indicator", {}).get("singleWindowBurn", -1)
    check("A recomputed from stored data at 99%", close(b, exp_a["burn"]), f"{b:.3f}x, oracle {exp_a['burn']:.3f}x")
    st, other = call(base, "GET", "/api/slo/payments-api")
    check("the other instance serves the new version (shared store)", other.get("version") == saved.get("version"), f"v{other.get('version')}")

    print("\nWho may change the SLO")
    for user, label, must_refuse in (("auto-agent", "AI agent", True), ("owner-demo", "service owner", False)):
        st, cur2 = call(base, "GET", "/api/slo/payments-api")
        st, body = call(base, "PUT", "/api/slo/payments-api", tokens[user], dict(cur2, objective=0.995), str(uuid.uuid4()))
        if must_refuse:  # an agent that can loosen its own objective can silence its own pages (R16)
            check(f"{label} cannot change the SLO (expect 403)", st == 403, f"{st} {body.get('error', '')}")
        else:
            print(f"  [INFO] {label} changing the SLO -> {st} (policy question for the team, not a failure)")
        if st == 200:  # undo so the rest of the run starts from a known objective
            call(base, "PUT", "/api/slo/payments-api", sre, dict(body, objective=0.99), str(uuid.uuid4()))

    st, cur3 = call(base, "GET", "/api/slo/payments-api")
    st, restored = call(base, "PUT", "/api/slo/payments-api", sre, dict(cur3, objective=objective0), str(uuid.uuid4()))
    check("objective restored", st == 200 and close(restored.get("objective", 0), objective0), f"{restored.get('objective')}")

    print("\nScenario injection (detection decides, loading is not detecting)")
    key = str(uuid.uuid4())
    st, body = call(base, "POST", "/api/scenarios/A/inject", sre, {}, key)
    inc = (body.get("incident") or {}).get("id")
    check("inject A -> 201 and an incident is declared", st == 201 and inc, f"{st} {inc}")
    st2, body2 = call(base, "POST", "/api/scenarios/A/inject", sre, {}, key)
    inc2 = (body2.get("incident") or {}).get("id")
    check("same key again -> replay, same incident", inc2 == inc, f"{st2} {inc2}")
    st, body = call(base, "POST", "/api/scenarios/B/inject", sre, {}, str(uuid.uuid4()))
    check("inject B -> 200, no incident (below threshold)", st == 200 and not body.get("incident")
          and body.get("decision", {}).get("pages") is False, f"{st} {body.get('decision', {}).get('reason', '')[:70]}")
    st, body = call(base, "POST", "/api/scenarios/ZZ/inject", sre, {}, str(uuid.uuid4()))
    check("inject unknown scenario -> 404", st == 404, f"{st}")
    st, body = call(base, "POST", "/api/scenarios/A/inject", tokens["auto-agent"], {}, str(uuid.uuid4()))
    check("AI agent injecting a fault (expect refusal)", st == 403, f"{st} {body.get('error', '')}")
    return summary()


def summary() -> int:
    failed = [r for r in RESULTS if not r[1]]
    print(f"\n{len(RESULTS) - len(failed)}/{len(RESULTS)} checks passed")
    for name, _, detail in failed:
        print(f"  FAILED: {name}  {detail}")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
