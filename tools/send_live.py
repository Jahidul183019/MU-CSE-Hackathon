#!/usr/bin/env python3
"""Send a scenario's telemetry to the platform's live ingest API as a real client would,
then compare the platform's answer with the seed prediction.

    python tools/send_live.py I                          # split, chunk and push scenario I as dataset "send-i"
    python tools/send_live.py K --shift-to-now           # timestamps moved so the window ends now
    python tools/send_live.py I --drop traces            # what if the traces never arrive?
    python tools/send_live.py I --drop stats             # Envoy cluster stats not exported
    python tools/send_live.py I --old-semconv            # spans carry http.status_code only
    python tools/send_live.py --variant http2            # a Part II variant
    python tools/send_live.py I --base https://chabagan-api.onrender.com

Uses only the standard library. Metrics go as fixture-shaped grids (in time chunks) and,
for every fifth series, as Prometheus-style timestamped samples; traces and logs as
OTLP/JSON; change events as JSON. Every batch carries an Idempotency-Key.
The compare step is the prediction check: with no --drop/--old-semconv the result must
be MATCH; with them, see docs/LIVE_DATA.md for the predicted differences.
"""
from __future__ import annotations

import argparse
import json
import random
import sys
import time
import urllib.error
import urllib.request
import uuid
from datetime import datetime, timedelta, timezone
from pathlib import Path

FIXTURES = Path(__file__).resolve().parent.parent / "fixtures" / "advanced"


def call(base, method, path, token=None, body=None, key=None):
    data = None if body is None else (body if isinstance(body, bytes) else json.dumps(body).encode())
    req = urllib.request.Request(base + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    if key:
        req.add_header("Idempotency-Key", key)
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            return r.status, json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw or b"{}")
        except json.JSONDecodeError:
            return e.code, {"raw": raw[:300].decode(errors="replace")}


def shift_nanos(obj, delta_ns):
    if isinstance(obj, dict):
        return {k: (str(int(v) + delta_ns) if k.endswith("UnixNano") and isinstance(v, str) else shift_nanos(v, delta_ns)) for k, v in obj.items()}
    if isinstance(obj, list):
        return [shift_nanos(x, delta_ns) for x in obj]
    return obj


def rename_status(obj):
    if isinstance(obj, dict):
        return {k: (("http.status_code" if v == "http.response.status_code" else v) if k == "key" else rename_status(v)) for k, v in obj.items()}
    if isinstance(obj, list):
        return [rename_status(x) for x in obj]
    return obj


def utc(ts: str) -> datetime:
    """Parse RFC 3339 (any offset, e.g. +06:00 BST) and convert to UTC."""
    return datetime.fromisoformat(ts.replace("Z", "+00:00")).astimezone(timezone.utc)


def batches(doc, rng, chunks=3, per_batch=7):
    start = utc(doc["window"]["start"])
    step = doc["window"].get("step_seconds", 60)
    series = []
    for i, c in enumerate(doc["counters"]):
        vals = c["values"]
        per = -(-len(vals) // chunks)
        for k in range(chunks):
            lo, hi = k * per, min((k + 1) * per, len(vals))
            if lo >= hi:
                continue
            s = {"name": c["name"], "labels": c["labels"]}
            if c.get("type"):
                s["type"] = c["type"]
            if i % 5 == 0:  # Prometheus-style samples; a missed scrape is simply absent
                s["samples"] = [{"t": int((start + timedelta(seconds=j * step)).timestamp()), "v": vals[j]} for j in range(lo, hi) if vals[j] is not None]
                if not s["samples"]:
                    continue
            else:
                s["start"] = (start + timedelta(seconds=lo * step)).strftime("%Y-%m-%dT%H:%M:%SZ")
                s["step_seconds"] = step
                s["values"] = vals[lo:hi]
            series.append(s)
    rng.shuffle(series)
    out = [("metrics", {"series": series[i:i + per_batch]}) for i in range(0, len(series), per_batch)]
    out += [("traces", {"resourceSpans": [rs]}) for rs in doc["otlp"]["traces"].get("resourceSpans", [])]
    out += [("logs", {"resourceLogs": [rl]}) for rl in doc["otlp"]["logs"].get("resourceLogs", [])]
    ch = doc.get("change_events", [])
    if ch:
        out.append(("changes", {"changes": ch}))
    rng.shuffle(out)
    return out


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("scenario", nargs="?", default="I")
    ap.add_argument("--variant")
    ap.add_argument("--base", default="http://localhost:8080")
    ap.add_argument("--user", default="sre-demo")
    ap.add_argument("--dataset")
    ap.add_argument("--shift-to-now", action="store_true")
    ap.add_argument("--drop", choices=["traces", "stats", "logs", "changes"])
    ap.add_argument("--old-semconv", action="store_true")
    ap.add_argument("--seed", type=int, default=42)
    a = ap.parse_args()

    path = FIXTURES / "variants" / f"{a.variant}.json" if a.variant else FIXTURES / f"scenario-{a.scenario}.json"
    expect = f"variant:{a.variant}" if a.variant else a.scenario
    doc = json.loads(path.read_text(encoding="utf-8"))
    if a.shift_to_now:
        start = utc(doc["window"]["start"])
        points = max(len(c["values"]) for c in doc["counters"])
        new_start = datetime.now(timezone.utc).replace(second=0, microsecond=0) - timedelta(minutes=points)
        delta = new_start - start
        doc["window"]["start"] = new_start.strftime("%Y-%m-%dT%H:%M:%SZ")
        doc["otlp"] = shift_nanos(doc["otlp"], int(delta.total_seconds() * 1e9))
        for c in doc.get("change_events", []):
            at = utc(c["at"]) + delta
            c["at"] = at.strftime("%Y-%m-%dT%H:%M:%SZ")
    if a.drop == "traces":
        doc["otlp"]["traces"]["resourceSpans"] = []
    elif a.drop == "logs":
        doc["otlp"]["logs"]["resourceLogs"] = []
    elif a.drop == "changes":
        doc["change_events"] = []
    elif a.drop == "stats":
        doc["counters"] = [c for c in doc["counters"] if not c["name"].startswith("envoy_")]
    if a.old_semconv:
        doc["otlp"] = rename_status(doc["otlp"])

    st, body = call(a.base, "POST", "/api/auth/login", body={"user_id": a.user})
    if st != 200:
        print("login failed:", st, body)
        return 2
    token = body["token"]
    ds = a.dataset or ("send-" + expect.replace("variant:", "v-").lower() + "-" + uuid.uuid4().hex[:6])
    st, body = call(a.base, "POST", "/api/ingest/datasets", token, {"id": ds, "title": f"send_live {expect}"}, str(uuid.uuid4()))
    if st != 201:
        print("create dataset failed:", st, body)
        return 2
    plan = batches(doc, random.Random(a.seed))
    t0 = time.time()
    sent = {"metrics": 0, "traces": 0, "logs": 0, "changes": 0}
    for kind, payload in plan:
        key = str(uuid.uuid4())  # one key per batch: a retry below is replayed, never stored twice
        for attempt in range(6):
            st, body = call(a.base, "POST", f"/api/ingest/datasets/{ds}/{kind}", token, payload, key)
            if st != 429:
                break
            time.sleep(float((body.get("context") or {}).get("retry_after_seconds", 1)) + 0.2 * attempt)  # honour Retry-After
        if st != 202:
            print(f"{kind} batch refused: {st} {body}")
            return 1
        sent[kind] += 1
    print(f"dataset {ds}: {len(plan)} batches {sent} in {time.time() - t0:.1f}s")
    st, info = call(a.base, "GET", f"/api/ingest/datasets/{ds}", token)
    h = info.get("handling", {})
    print(f"handling: {h.get('series')} series x {h.get('points_per_series')} pts ({h.get('hours')} h), {h.get('spans')} spans, "
          f"{h.get('logs')} logs, {h.get('changes')} changes, {h.get('no_data_steps')} no-data steps; warnings: {h.get('warnings')}")
    st, cmp = call(a.base, "GET", f"/api/ingest/datasets/{ds}/compare?expect={expect}", token)
    if st != 200:
        print("compare failed:", st, cmp)
        return 1
    live = cmp["live"]
    print(f"live:    verdict={live['verdict']} mechanism={live['mechanism']} top={live.get('top_object')} {live.get('top_field')} {live.get('top_change')}")
    print(f"compare with seed {expect}: {cmp['result']} ({cmp['fields_compared']} fields)")
    for d in cmp["differences"]:
        print(f"  - {d['field']}: predicted {d['predicted']!r}, live {d['live']!r}")
    st, ai = call(a.base, "GET", f"/api/advanced/scenarios/live:{ds}?ai=true", token)
    if st == 200:
        r = ai["ai"]
        by = (r.get("reading") or {}).get("decided_by")
        print(f"AI cross-check: {r['agreement']} (decided by {by}): {r['reason']}")
    expected_match = not (a.drop or a.old_semconv)
    if a.old_semconv:
        expected_match = True  # normalised: still a MATCH
    if a.drop:
        print("(a --drop run is expected to differ: see docs/LIVE_DATA.md for the predicted differences)")
        return 0
    return 0 if (cmp["result"] == "MATCH") == expected_match else 1


if __name__ == "__main__":
    sys.exit(main())
