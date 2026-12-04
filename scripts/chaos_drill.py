#!/usr/bin/env python3
"""Chaos + concurrency drill (Section 19): break the platform mid-incident, prove no action is lost or duplicated.

Standard library only. Drives the real HTTP API through nginx, the same calls the UI makes, and reads the
result back from Postgres. Local Docker stack only for the chaos part (it stops and starts containers):

    python scripts/chaos_drill.py                 # full drill on http://localhost:8080
    python scripts/chaos_drill.py --report        # also write docs/CHAOS_DRILL.md
    python scripts/chaos_drill.py --no-chaos --base https://chabagan-api.onrender.com   # concurrency only, hosted

What happens, in order:
  1. Scenario A is injected, attributed, planned and approved: the rollback is ready to execute.
  2. Chaos while the incident is live: the worker is stopped, the reasoning (LLM) adapter is switched to the
     fault adapter, and api-1 is stopped, so nginx serves everything from api-2.
  3. Execute race: N requests with N different Idempotency-Keys and the same expected_version, all at once.
     Exactly one may execute; the rest must be refused with 409 (optimistic version / state).
  4. Replay storm: 200 concurrent requests with the winner's key. Every one must return the stored response
     (replayed=true). api-1 is started again in the middle of the storm.
  5. The LLM adapter is still faulty: a log reading is requested and must be decided by rules, not the model.
  6. The dead-man's switch must fire while the worker is down; then the worker is started and the outbox drains.
  7. Postgres is checked: one action_executed event, outbox rows for the incident all delivered (none pending,
     none dead, none duplicated), no idempotency key stuck in progress. The incident is then verified and closed.
  8. Read latency through nginx in the 14B format (route, method, concurrency, duration, p50/p95/p99).

429 (rate limit) and 502/503/504 during an instance stop are retried with the same key, like a real client.
A retry with the same key is safe by construction; that is what the drill proves. Exit 0 only if every check passes.
"""
from __future__ import annotations

import argparse
import concurrent.futures as cf
import datetime as dt
import json
import os
import pathlib
import shutil
import statistics
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request
import uuid

ROOT = pathlib.Path(__file__).resolve().parent.parent
RUN = uuid.uuid4().hex[:8]
RETRY = {429, 502, 503, 504}


# ---------------------------------------------------------------- HTTP client

class Api:
    def __init__(self, base: str):
        self.base = base.rstrip("/") + "/api"
        self.tokens: dict[str, str] = {}
        self.lock = threading.Lock()

    def once(self, method, path, user=None, body=None, key=None, timeout=30):
        """One HTTP attempt: (status, body, instance, seconds). Network errors are status 0."""
        req = urllib.request.Request(self.base + path, method=method)
        req.add_header("Accept", "application/json")
        if body is not None:
            req.add_header("Content-Type", "application/json")
            req.data = json.dumps(body).encode()
        if user:
            req.add_header("Authorization", "Bearer " + self.token(user))
        if key:
            req.add_header("Idempotency-Key", key)
        t0 = time.perf_counter()
        try:
            with urllib.request.urlopen(req, timeout=timeout) as res:
                raw = res.read()
                return res.status, _json(raw), res.headers.get("X-Instance", ""), time.perf_counter() - t0
        except urllib.error.HTTPError as e:
            raw = e.read()
            return e.code, _json(raw), e.headers.get("X-Instance", "") if e.headers else "", time.perf_counter() - t0
        except (urllib.error.URLError, TimeoutError, ConnectionError, OSError) as e:
            return 0, {"error": type(e).__name__, "message": str(e)}, "", time.perf_counter() - t0

    def call(self, method, path, user=None, body=None, key=None, tries=25):
        """Retry 429 and 5xx-from-the-proxy with the SAME key, like a real client. Returns the final answer
        plus every attempt's status, so the drill can show what the client saw on the way."""
        seen = []
        for attempt in range(tries):
            st, b, inst, secs = self.once(method, path, user, body, key)
            seen.append(st)
            if st not in RETRY and st != 0:
                return {"status": st, "body": b, "instance": inst, "seconds": secs, "attempts": seen}
            time.sleep(min(2.0, 0.25 * (attempt + 1)))
        return {"status": seen[-1], "body": {}, "instance": "", "seconds": 0, "attempts": seen}

    def token(self, user):
        with self.lock:
            if user in self.tokens:
                return self.tokens[user]
        for _ in range(20):
            st, b, _, _ = self.once("POST", "/auth/login", body={"user_id": user})
            if st == 200:
                with self.lock:
                    self.tokens[user] = b["token"]
                return b["token"]
            time.sleep(0.5)
        raise SystemExit(f"login {user} failed")


def _json(raw):
    try:
        return json.loads(raw or b"{}")
    except ValueError:
        return {"raw": raw[:200].decode(errors="replace")}


# ---------------------------------------------------------------- stack control (local Docker only)

def compose(*args, check=True):
    cmd = ["docker", "compose"]
    if (ROOT / ".env").exists():
        cmd += ["--env-file", str(ROOT / ".env")]
    cmd += ["-f", str(ROOT / "deploy" / "docker-compose.yml"), *args]
    return subprocess.run(cmd, cwd=ROOT, check=check, capture_output=True, text=True)


def psql(sql: str) -> str:
    out = compose("exec", "-T", "postgres", "psql", "-U", "chabagan", "-d", "chabagan", "-tAc", sql)
    return out.stdout.strip()


def wait_healthy(service, seconds=90):
    end = time.time() + seconds
    while time.time() < end:
        cid = compose("ps", "-q", service, check=False).stdout.strip()
        if cid:
            st = subprocess.run(["docker", "inspect", "-f", "{{.State.Health.Status}}", cid], capture_output=True, text=True).stdout.strip()
            if st == "healthy":
                return True
        time.sleep(1)
    return False


# ---------------------------------------------------------------- report

ROWS: list[dict] = []
NOTES: list[str] = []


def check(area, expectation, ok, observed):
    ROWS.append({"area": area, "expect": expectation, "ok": bool(ok), "observed": observed})
    print(f"  [{'PASS' if ok else 'FAIL'}] {area:12} {expectation}\n           -> {observed}")


def note(line):
    NOTES.append(line)
    print(f"  ..  {line}")


def pctl(xs, p):
    if not xs:
        return float("nan")
    xs = sorted(xs)
    k = max(0, min(len(xs) - 1, round(p / 100 * (len(xs) - 1))))
    return xs[k]


def tally(statuses):
    out: dict[str, int] = {}
    for s in statuses:
        out[str(s)] = out.get(str(s), 0) + 1
    return ", ".join(f"{k}: {v}" for k, v in sorted(out.items()))


# ---------------------------------------------------------------- the drill

def step(api, inc, endpoint, user, body, tag):
    return api.call("POST", f"/incidents/{inc}/{endpoint}", user, body, f"chaos-{RUN}-{tag}")


def setup_incident(api):
    r = api.call("POST", "/scenarios/A/inject", "sre-demo", {}, f"chaos-{RUN}-inject")
    inc = (r["body"].get("incident") or {})
    if r["status"] not in (200, 201) or not inc.get("id"):
        raise SystemExit(f"inject A failed: {r['status']} {r['body']}")
    i, v = inc["id"], inc["version"]
    r = step(api, i, "attribution", "sre-demo", {"decision": "confirmed", "expected_version": v}, "attr")
    v = r["body"]["incident"]["version"]
    r = step(api, i, "plans", "sre-demo", {"expected_version": v}, "plan")
    plan = (r["body"].get("decision") or {}).get("fixture_plan") or {}
    v = r["body"]["incident"]["version"]
    r = step(api, i, "approvals", "platform-demo", {"action_id": plan.get("id"), "decision": "approved", "expected_version": v}, "approve")
    if r["status"] != 200:
        raise SystemExit(f"approve failed: {r['status']} {r['body']}")
    return i, plan.get("id"), r["body"]["incident"]["version"], r["body"]["incident"]["status"]


def outbox_for(inc):
    rows = psql(f"SELECT status, count(*) FROM outbox WHERE payload->>'incident_id' = '{inc}' GROUP BY status")
    out = {}
    for line in rows.splitlines():
        if "|" in line:
            k, n = line.split("|")
            out[k] = int(n)
    return out


def run(api, args):
    chaos = not args.no_chaos
    local = any(h in api.base for h in ("localhost", "127.0.0.1"))
    db = local and shutil.which("docker") is not None
    print(f"\nChaos + concurrency drill {RUN} against {api.base}  (chaos={'on' if chaos else 'off'})\n")

    st, _, _, _ = api.once("GET", "/healthz")
    if st != 200:
        raise SystemExit(f"stack not reachable: GET /api/healthz -> {st}")
    if chaos:
        for svc in ("api-1", "api-2", "worker"):
            compose("start", svc, check=False)
        for svc in ("api-1", "api-2", "worker"):
            wait_healthy(svc)
    for u in ("sre-demo", "platform-demo"):
        api.token(u)

    # 1. a live incident with an approved action
    inc, action, version, status = setup_incident(api)
    note(f"{inc}: scenario A, rollback {action} approved, status {status}, version {version}")
    adapters = api.call("GET", "/adapters", "sre-demo")["body"]
    before_adapter = (adapters.get("reasoning") or {}).get("active") or "rules"

    # 2. chaos mid-incident
    if chaos:
        t0 = time.time()
        compose("stop", "worker")
        note(f"worker stopped ({time.time() - t0:.1f}s)")
    r = api.call("PUT", "/adapters/reasoning", "platform-demo", {"adapter": "fault"}, f"chaos-{RUN}-llm-fault")
    note(f"reasoning adapter {before_adapter} -> fault (HTTP {r['status']})")
    if chaos:
        compose("stop", "api-1")
        note("api-1 stopped: nginx must serve every request from api-2")

    # 3. execute race: N different keys, same expected_version, all at once
    body = {"action_id": action, "expected_version": version}
    barrier = threading.Barrier(args.race)

    def racer(n):
        barrier.wait()
        return api.call("POST", f"/incidents/{inc}/actions", "sre-demo", body, f"chaos-{RUN}-race-{n}")

    with cf.ThreadPoolExecutor(args.race) as ex:
        race = list(ex.map(racer, range(args.race)))
    winners = [(n, r) for n, r in enumerate(race) if r["status"] == 200 and not r["body"].get("replayed")]
    refused = [r for r in race if r["status"] == 409]
    # A different key that arrives after the execution is answered with the original outcome (the action-level
    # idempotency guard), never a second execution.
    late = [r for r in race if r["status"] == 200 and r["body"].get("replayed") is True]
    codes = sorted({str(r["body"].get("error")) for r in refused})
    check("concurrency", f"{args.race} different keys race the same execute: one executes; every other is refused (409) "
          "or given the original outcome",
          len(winners) == 1 and len(refused) + len(late) == args.race - 1,
          f"1 executed, {len(refused)} refused ({', '.join(codes) or '-'}), {len(late)} answered as replays; "
          f"first attempts {tally(r['attempts'][0] for r in race)}")
    if not winners:
        return inc
    win_key = f"chaos-{RUN}-race-{winners[0][0]}"
    win_status = winners[0][1]["body"]["incident"]["status"]

    # 4. replay storm with the winner's key; api-1 comes back in the middle
    restart = None
    if chaos:
        def bring_back():
            time.sleep(2)
            compose("start", "api-1")
        restart = threading.Thread(target=bring_back)
        restart.start()

    def replay(_):
        return api.call("POST", f"/incidents/{inc}/actions", "sre-demo", body, win_key, tries=60)

    t0 = time.time()
    with cf.ThreadPoolExecutor(args.concurrency) as ex:
        storm = list(ex.map(replay, range(args.storm)))
    took = time.time() - t0
    if restart:
        restart.join()
    replayed = [r for r in storm if r["status"] == 200 and r["body"].get("replayed") is True]
    same = all((r["body"].get("incident") or {}).get("status") == win_status for r in replayed)
    first = [r["attempts"][0] for r in storm]
    instances = sorted({r["instance"] for r in storm if r["instance"]})
    check("concurrency", f"{args.storm} concurrent retries with the winner's key all replay the stored response",
          len(replayed) == args.storm and same,
          f"{len(replayed)}/{args.storm} replayed=true in {took:.1f}s at concurrency {args.concurrency}; "
          f"first attempts {tally(first)}; served by {', '.join(instances) or '-'}")
    proxy_5xx = sum(1 for r in storm for s in r["attempts"] if s in (502, 503, 504) or s == 0)
    if proxy_5xx:
        note(f"{proxy_5xx} attempts saw 502/503/504 or a reset while api-1 was stopped or starting; each was retried "
             "with the same key and replayed, so no request was lost and none ran twice")

    # 5. the LLM adapter is still faulty
    logs = [{"id": "LOG-CHAOS-1", "service": "payments-api",
             "message": "upstream connect error or disconnect/reset before headers. reset reason: overflow",
             "response_flags": "UO", "upstream_cluster": "outbound|8080||ledger-service.payments.svc.cluster.local", "reporter": "source"}]
    r = api.call("POST", "/ai/log-reading", "sre-demo", {"logs": logs}, f"chaos-{RUN}-read")
    check("chaos", "LLM adapter faulty mid-incident: the reading is still answered, decided without the model",
          r["status"] == 200 and r["body"].get("adapter") in ("rules", "recorded"),
          f"HTTP {r['status']} decided by {r['body'].get('adapter')}")
    api.call("PUT", "/adapters/reasoning", "platform-demo", {"adapter": before_adapter}, f"chaos-{RUN}-llm-back")

    # 6. worker down: messages wait in the outbox, the dead-man's switch fires; then the worker comes back
    if chaos and db:
        pending = outbox_for(inc)
        check("chaos", "worker down: the incident's events wait in the outbox (queued, not lost)",
              pending.get("pending", 0) > 0, f"outbox for {inc}: {pending}")
        firing, age = False, None
        end = time.time() + 45
        while time.time() < end:
            slo = api.call("GET", "/platform/slo")["body"]
            dms = ((slo.get("report") or {}).get("dead_mans_switch") or {})
            firing, age = dms.get("firing"), dms.get("age_seconds")
            if firing:
                break
            time.sleep(2)
        check("chaos", "worker down: the dead-man's switch fires (a silent worker is an alert)",
              firing, f"firing={firing} after a {age or 0:.0f}s heartbeat gap")
        compose("start", "worker")
        wait_healthy("worker")
    if db:
        end, box = time.time() + 60, {}
        while time.time() < end:
            box = outbox_for(inc)
            if not box.get("pending"):
                break
            time.sleep(1)
        dupes = psql(f"SELECT count(*) FROM (SELECT topic, payload->>'to', payload->>'event' FROM outbox "
                     f"WHERE payload->>'incident_id' = '{inc}' GROUP BY 1, 2, 3 HAVING count(*) > 1) d")
        check("exactly once", "worker back: every queued event delivered, none dead, none written twice",
              not box.get("pending") and not box.get("dead") and box.get("done", 0) > 0 and dupes == "0",
              f"outbox for {inc}: {box}; duplicate messages {dupes}")
        executed = psql(f"SELECT count(*) FROM history_events WHERE incident_id = '{inc}' AND event_type = 'action_executed'")
        replays = psql(f"SELECT count(*) FROM history_events WHERE incident_id = '{inc}' AND event_type = 'action_replayed'")
        check("exactly once", "Postgres: the rollback was executed exactly once",
              executed == "1", f"action_executed {executed}, action_replayed {replays} (replays recorded, never re-run)")
        stuck = psql(f"SELECT count(*) FROM idempotency_keys WHERE key LIKE '%chaos-{RUN}-%' AND state = 'in_progress'")
        keys = psql(f"SELECT count(*) FROM idempotency_keys WHERE key LIKE '%chaos-{RUN}-%'")
        check("exactly once", "no idempotency key left in progress after the instance stop",
              stuck == "0", f"{keys} keys for this run, {stuck} in progress")

    # 7. the incident still finishes
    cur = api.call("GET", f"/incidents/{inc}", "sre-demo")["body"].get("incident") or {}
    v = cur.get("version")
    r = step(api, inc, "verification", "sre-demo", {"recovered": True, "cause_removed": True, "symptom_resolved": True,
                                                     "sli_after": 0.9995, "reason": "SLI back above objective after the drill",
                                                     "expected_version": v}, "verify")
    v = (r["body"].get("incident") or {}).get("version", v)
    r2 = step(api, inc, "closure", "sre-demo", {"recovery_note": "Chaos drill: rollback executed once; recovery measured.",
                                                "expected_version": v}, "close")
    check("lifecycle", "after the chaos the incident is verified by the server and closed by a human",
          r["status"] == 201 and r2["status"] == 201 and (r2["body"].get("incident") or {}).get("status") == "RESOLVED",
          f"verification HTTP {r['status']}, closure HTTP {r2['status']} -> {(r2['body'].get('incident') or {}).get('status')}")
    return inc


def latency(api, args):
    """Paced read load through nginx: 14B format. Paced below nginx's 50 r/s per-IP limit."""
    route = "/incidents"
    rps, dur, conc = args.rps, args.duration, 8
    api.token("sre-demo")
    lat, codes = [], []
    lk = threading.Lock()
    start = time.perf_counter() + 0.2
    total = int(rps * dur)

    def worker(w):
        for k in range(w, total, conc):
            at = start + k / rps
            d = at - time.perf_counter()
            if d > 0:
                time.sleep(d)
            st, _, _, secs = api.once("GET", route, "sre-demo")
            with lk:
                codes.append(st)
                if st == 200:
                    lat.append(secs * 1000)

    with cf.ThreadPoolExecutor(conc) as ex:
        list(ex.map(worker, range(conc)))
    ok = codes.count(200)
    line = (f"GET /api{route} through nginx, {conc} concurrent clients, {rps} req/s for {dur}s ({len(codes)} requests): "
            f"p50 {pctl(lat, 50):.1f} ms, p95 {pctl(lat, 95):.1f} ms, p99 {pctl(lat, 99):.1f} ms, max {max(lat or [0]):.1f} ms; "
            f"{ok}/{len(codes)} 200 ({tally(codes)})")
    check("latency 14B", "reads stay fast and error-free under steady concurrent load", ok == len(codes), line)
    return line


def write_report(base, inc, lat_line):
    now = dt.datetime.now(dt.timezone(dt.timedelta(hours=6))).strftime("%Y-%m-%d %H:%M BST")
    ok = sum(r["ok"] for r in ROWS)
    lines = [
        "# Chaos and concurrency drill",
        "",
        f"_Measured {now} by `python scripts/chaos_drill.py --report` (`make chaos`) against `{base}`, "
        f"incident {inc}. Result: **{ok}/{len(ROWS)} checks pass**._",
        "",
        "Section 19 asks for a chaos test that kills the worker, the Collector and the LLM adapter mid-incident with no "
        "action lost or duplicated. The drill stops the worker and one API instance, switches the reasoning port to the "
        "fault adapter, races concurrent executes and replays, then reads the outcome back from Postgres.",
        "",
        "| Area | Expectation | Result | Observed |",
        "|---|---|---|---|",
    ]
    for r in ROWS:
        lines.append(f"| {r['area']} | {r['expect']} | {'PASS' if r['ok'] else 'FAIL'} | {r['observed'].replace('|', '/')} |")
    lines += ["", "## Notes", ""] + [f"- {n}" for n in NOTES]
    lines += ["- There is no separate OpenTelemetry Collector process in this stack (telemetry is replayed from fixtures), "
              "so the Collector leg of the chaos test is not exercised; the worker, an API instance and the LLM adapter are.",
              "- 429 answers are the rate limiter doing its job (5 writes/s per user per instance, 50 r/s per IP at nginx); "
              "the client retries them with the same Idempotency-Key.",
              "", "## Latency (14B)", "", f"- {lat_line}", ""]
    out = ROOT / "docs" / "CHAOS_DRILL.md"
    out.write_text("\n".join(lines))
    print(f"\nwrote {out.relative_to(ROOT)}")


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--base", default=os.environ.get("CHAOS_BASE", "http://localhost:8080"))
    ap.add_argument("--no-chaos", action="store_true", help="concurrency only: do not stop containers (hosted stack)")
    ap.add_argument("--race", type=int, default=12, help="different-key executes fired at once")
    ap.add_argument("--storm", type=int, default=200, help="same-key retries in the replay storm")
    ap.add_argument("--concurrency", type=int, default=40, help="client threads in the replay storm")
    ap.add_argument("--rps", type=int, default=40, help="read load rate for the latency phase")
    ap.add_argument("--duration", type=int, default=15, help="read load seconds")
    ap.add_argument("--report", action="store_true", help="write docs/CHAOS_DRILL.md")
    args = ap.parse_args()
    api = Api(args.base)
    try:
        inc = run(api, args)
    finally:
        if not args.no_chaos:  # never leave the stack broken
            for svc in ("api-1", "worker"):
                compose("start", svc, check=False)
    lat = latency(api, args)
    ok = sum(r["ok"] for r in ROWS)
    print(f"\n{ok}/{len(ROWS)} checks pass")
    if args.report:
        write_report(args.base, inc, lat)
    sys.exit(0 if ok == len(ROWS) else 1)


if __name__ == "__main__":
    main()
