#!/usr/bin/env python3
"""Sync the generated collection and environments into your Postman workspace.

    python postman/push_to_postman.py                # create or update in your default workspace
    python postman/push_to_postman.py --workspace <id>
    python postman/push_to_postman.py --dry-run      # show what would be sent, send nothing

The Postman API key is read from the POSTMAN_API_KEY environment variable or from the
gitignored .env file; it is sent only to api.getpostman.com and never printed. Items are
matched by name, so re-running updates them in place instead of creating copies.
Only the files in postman/ are sent (they hold no secrets: tokens come from login at run time).
Standard library only.
"""
from __future__ import annotations

import argparse
import json
import os
import sys
import urllib.error
import urllib.request
from pathlib import Path

HERE = Path(__file__).resolve().parent
API = "https://api.getpostman.com"
COLLECTIONS = [HERE / "CHA-BAGAN-OPS-AI.postman_collection.json", HERE / "CHA-BAGAN-live-cases.postman_collection.json"]
ENVIRONMENTS = [HERE / "local.postman_environment.json", HERE / "render.postman_environment.json"]


def api_key() -> str:
    key = os.environ.get("POSTMAN_API_KEY", "").strip()
    env_file = HERE.parent / ".env"
    if not key and env_file.exists():
        for line in env_file.read_text(encoding="utf-8").splitlines():
            if line.strip().startswith("POSTMAN_API_KEY="):
                key = line.split("=", 1)[1].strip().strip('"').strip("'")
    if not key:
        sys.exit("POSTMAN_API_KEY is not set: add it to .env (gitignored) or the environment. "
                 "Create one at Postman > Settings > API keys.")
    return key


def call(key: str, method: str, path: str, body: dict | None = None) -> dict:
    req = urllib.request.Request(API + path, method=method, data=None if body is None else json.dumps(body).encode())
    req.add_header("X-Api-Key", key)
    req.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            return json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as e:
        detail = e.read()[:300].decode(errors="replace")
        sys.exit(f"Postman API {method} {path.split('?')[0]} failed: {e.code} {detail}")


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--workspace", help="workspace id (default: your default workspace)")
    ap.add_argument("--dry-run", action="store_true")
    a = ap.parse_args()

    collections = [json.loads(p.read_text(encoding="utf-8")) for p in COLLECTIONS if p.exists()]
    envs = [json.loads(p.read_text(encoding="utf-8")) for p in ENVIRONMENTS]
    if a.dry_run:
        print(f"would sync collections {[c['info']['name'] for c in collections]} and environments {[e['name'] for e in envs]}")
        return 0
    key = api_key()
    me = call(key, "GET", "/me").get("user", {})
    print(f"connected to Postman as user {me.get('id')}")
    ws_q = f"?workspace={a.workspace}" if a.workspace else ""

    existing = {c["name"]: c["uid"] for c in call(key, "GET", "/collections" + ws_q).get("collections", [])}
    uid = ""
    for collection in collections:
        name = collection["info"]["name"]
        payload = {"collection": dict(collection)}
        payload["collection"]["info"] = {k: v for k, v in collection["info"].items() if k != "_postman_id"}
        if name in existing:
            uid = existing[name]
            call(key, "PUT", f"/collections/{uid}", payload)
            print(f"updated collection '{name}' ({uid})")
        else:
            uid = call(key, "POST", "/collections" + ws_q, payload)["collection"]["uid"]
            print(f"created collection '{name}' ({uid})")

    existing_env = {e["name"]: e["uid"] for e in call(key, "GET", "/environments" + ws_q).get("environments", [])}
    for env in envs:
        body = {"environment": {"name": env["name"], "values": [{"key": v["key"], "value": v["value"], "enabled": True, "type": "default"} for v in env["values"]]}}
        if env["name"] in existing_env:
            call(key, "PUT", f"/environments/{existing_env[env['name']]}", body)
            print(f"updated environment '{env['name']}'")
        else:
            call(key, "POST", "/environments" + ws_q, body)
            print(f"created environment '{env['name']}'")
    print("open it in Postman: Collections, select 'CHA-BAGAN local', Run collection. For the real-life cases,")
    print("run 'CHA-BAGAN OPS AI - real-life cases (data-driven)' with the data file postman/data/live-cases.json.")
    print(f"or run the cloud copy headless: npx newman run {API}/collections/{uid} --postman-api-key \"$POSTMAN_API_KEY\" -e postman/local.postman_environment.json")
    return 0


if __name__ == "__main__":
    sys.exit(main())
