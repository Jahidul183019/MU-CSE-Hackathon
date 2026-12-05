#!/usr/bin/env python3
"""Send an advanced scenario's OTLP traces and logs to a Collector (Part II, R7).

    python tools/replay_otlp.py I                       # to http://localhost:4318
    python tools/replay_otlp.py M --endpoint http://collector:4318
    python tools/replay_otlp.py I --shift-to-now        # move timestamps so data lands "now"
    python tools/replay_otlp.py I --split               # R7 fault: spans of one trace go to two
                                                        # Collector replicas (see stack/faults/)
    python tools/replay_otlp.py --variant http2         # a Part II variant file
    python tools/replay_otlp.py I --metrics             # also the 72 h counters as OTLP metrics
    python tools/replay_otlp.py I --metrics --endpoint http://localhost:8080/api/ingest/otlp/collector-i --token local-otlp-dev-token
                                                        # no Collector: post straight to the platform's receiver

Uses only the standard library (OTLP/HTTP with JSON encoding).
"""
from __future__ import annotations

import argparse
import json
import time
import urllib.request
from pathlib import Path

FIXTURES = Path(__file__).resolve().parent.parent / "fixtures" / "advanced"


def shift(obj, delta_ns: int):
    if isinstance(obj, dict):
        return {k: (str(int(v) + delta_ns) if k.endswith("UnixNano") and isinstance(v, str) else shift(v, delta_ns)) for k, v in obj.items()}
    if isinstance(obj, list):
        return [shift(x, delta_ns) for x in obj]
    return obj


TOKEN = ""


def post(url: str, body: dict) -> int:
    headers = {"Content-Type": "application/json"}
    if TOKEN:
        headers["X-OTLP-Token"] = TOKEN
    req = urllib.request.Request(url, data=json.dumps(body).encode(), headers=headers, method="POST")
    with urllib.request.urlopen(req, timeout=10) as r:
        return r.status


def split_traces(traces: dict) -> tuple[dict, dict]:
    """Alternate spans between two payloads, as a load balancer without trace-ID routing would."""
    a, b = {"resourceSpans": []}, {"resourceSpans": []}
    n = 0
    for rs in traces["resourceSpans"]:
        ra = {"resource": rs["resource"], "scopeSpans": []}
        rb = {"resource": rs["resource"], "scopeSpans": []}
        for ss in rs["scopeSpans"]:
            sa, sb = [], []
            for sp in ss["spans"]:
                (sa if n % 2 == 0 else sb).append(sp)
                n += 1
            ra["scopeSpans"].append({"scope": ss["scope"], "spans": sa})
            rb["scopeSpans"].append({"scope": ss["scope"], "spans": sb})
        a["resourceSpans"].append(ra)
        b["resourceSpans"].append(rb)
    return a, b


def metrics_batches(doc: dict, delta_ns: int, per: int = 4) -> list[dict]:
    """The fixture's 1-minute counters as OTLP/JSON metrics (sums, or gauges), a few series per export."""
    from datetime import datetime
    start_ns = int(datetime.fromisoformat(doc["window"]["start"]).timestamp()) * 10**9 + delta_ns
    step_ns = int(doc["window"].get("step_seconds", 60)) * 10**9
    out, metrics = [], []
    for c in doc.get("counters", []):
        attrs = [{"key": k, "value": {"stringValue": v}} for k, v in c.get("labels", {}).items()]
        pts = [{"attributes": attrs, "timeUnixNano": str(start_ns + i * step_ns), "asDouble": v}
               for i, v in enumerate(c.get("values", [])) if v is not None]  # a missed scrape sends nothing
        m = {"name": c["name"]}
        if c.get("type") == "gauge":
            m["gauge"] = {"dataPoints": pts}
        else:
            m["sum"] = {"dataPoints": pts, "aggregationTemporality": 2, "isMonotonic": True}
        metrics.append(m)
        if len(metrics) == per:
            out.append(metrics)
            metrics = []
    if metrics:
        out.append(metrics)
    return [{"resourceMetrics": [{"resource": {"attributes": []}, "scopeMetrics": [{"scope": {"name": "replay_otlp"}, "metrics": ms}]}]} for ms in out]


def main() -> None:
    global TOKEN
    ap = argparse.ArgumentParser()
    ap.add_argument("scenario", nargs="?", help="I..Q")
    ap.add_argument("--variant", help="name of a file in fixtures/advanced/variants/ (without .json)")
    ap.add_argument("--split", action="store_true", help="send alternate spans to --endpoint and --endpoint-b")
    ap.add_argument("--endpoint-b", default="http://localhost:14318")
    ap.add_argument("--endpoint", default="http://localhost:4318")
    ap.add_argument("--shift-to-now", action="store_true")
    ap.add_argument("--metrics", action="store_true", help="also send the counters as OTLP metrics")
    ap.add_argument("--token", default="", help="X-OTLP-Token, when --endpoint is the platform's receiver itself")
    a = ap.parse_args()
    TOKEN = a.token
    if not (a.scenario or a.variant):
        ap.error("give a scenario (I..Q) or --variant NAME")
    path = FIXTURES / "variants" / f"{a.variant}.json" if a.variant else FIXTURES / f"scenario-{a.scenario}.json"
    doc = json.loads(path.read_text(encoding="utf-8"))
    traces, logs = doc["otlp"]["traces"], doc["otlp"]["logs"]
    delta = 0
    if a.shift_to_now:
        from datetime import datetime
        end_ns = int(datetime.fromisoformat(doc["window"]["end"]).timestamp() * 1e9)
        delta = time.time_ns() - end_ns
        traces, logs = shift(traces, delta), shift(logs, delta)
    if traces.get("resourceSpans") and a.split:
        ta, tb = split_traces(traces)
        print("traces A:", post(a.endpoint + "/v1/traces", ta), "traces B:", post(a.endpoint_b + "/v1/traces", tb))
    elif traces.get("resourceSpans"):
        print("traces:", post(a.endpoint + "/v1/traces", traces))
    if logs.get("resourceLogs"):
        print("logs:", post(a.endpoint + "/v1/logs", logs))
    if a.metrics:
        codes = [post(a.endpoint + "/v1/metrics", b) for b in metrics_batches(doc, delta)]
        print(f"metrics: {len(codes)} exports, status {sorted(set(codes))}")


if __name__ == "__main__":
    main()
