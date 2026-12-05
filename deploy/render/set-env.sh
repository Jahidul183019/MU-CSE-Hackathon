#!/usr/bin/env bash
# Set the CHA-BAGAN OPS AI backend environment on Render through the Render REST API
# (the Render CLI cannot edit environment variables).
#
#   bash deploy/render/set-env.sh                  # chabagan-api only
#   bash deploy/render/set-env.sh --also-us        # also chabagan-api-us
#   bash deploy/render/set-env.sh --deploy         # then start a deploy
#   bash deploy/render/set-env.sh --gemini-keys-file ~/gemini.keys   # one key per line (or comma separated)
#   bash deploy/render/set-env.sh --otlp-only --also-us   # only OTLP_INGEST_TOKEN (R7 receiver); nothing else changes
#
# Render access: RENDER_API_KEY if set, else the token of the logged-in Render CLI
# (`render login`, stored in ~/.render/cli.yaml), else RENDER_API_KEY in the repo's gitignored
# .env, else a prompt.
# OTLP_INGEST_TOKEN (R7 Collector receiver) comes from OTLP_INGEST_TOKEN_RENDER in the
# environment or in .env; when neither has it, Render's value is left as it is.
# CLAUDE_API_KEY and GEMINI_API_KEYS come from the environment, the keys file, or a hidden
# prompt; leave a prompt empty to keep the value Render already has.
# Secrets are never printed, logged or written anywhere but Render.
# It sets or deletes only the keys listed below. DATABASE_URL and AUTH_TOKEN_SECRET, which the
# Blueprint created, are left as they are.
set -euo pipefail

API=https://api.render.com/v1
# python3, or python where python3 is only the Windows Store placeholder.
PY=python3; "$PY" -c 1 2>/dev/null || PY=python
SERVICES=(srv-dc9aorgm7kps73fuv85g)        # chabagan-api (Singapore)
US_SERVICE=srv-dc9b66bm8hqs738s1nl0         # chabagan-api-us
DEPLOY=false
GEMINI_FILE=
OTLP_ONLY=false
ENV_FILE="$(cd "$(dirname "$0")/../.." && pwd)/.env"
# Reads KEY from the repo's .env without echoing it (values may contain any character).
dotenv() { [[ -f "$ENV_FILE" ]] && "$PY" - "$ENV_FILE" "$1" <<'PY' || true
import sys
for line in open(sys.argv[1], encoding="utf-8"):
    k, sep, v = line.strip().partition("=")
    if sep and k == sys.argv[2]:
        sys.stdout.write(v.strip().strip('"').strip("'"))
PY
}
while [[ $# -gt 0 ]]; do
  case "$1" in
    --also-us) SERVICES+=("$US_SERVICE") ;;
    --deploy) DEPLOY=true ;;
    --gemini-keys-file) GEMINI_FILE=${2:?--gemini-keys-file needs a path}; shift ;;
    --otlp-only) OTLP_ONLY=true ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
  shift
done

# Plain settings, the same values as render.yaml.
PLAIN=(
  "PORT=8080"
  "INSTANCE_ID=render-sg"
  "HTTP_ADDR=:8080"
  "WORKER_METRICS_ADDR=:9101"
  "LOG_LEVEL=info"
  "APP_VERSION=render-free"
  "CONFIG_FILE=/app/config/platform.example.yaml"
  "FIXTURES_DIR=/app/fixtures/corrected"
  "CORS_ALLOWED_ORIGINS=https://cha-bagan-ops-ai-teal.vercel.app"
  "FRONTEND_ORIGIN=https://cha-bagan-ops-ai-teal.vercel.app"
  "DB_MAX_CONNS_API=3"
  "DB_MAX_CONNS_WORKER=2"
  "CLAUDE_API_MODEL=claude-haiku-4-5-20251001"
  "GEMINI_MODELS=gemini-3.5-flash-lite,gemini-3.5-flash,gemini-flash-lite-latest"
  "GEMINI_HEDGE_MS=4000"
  "AI_HEDGE_MS=3000"
  "LLM_TIMEOUT_S=15"
  "LLM_BUDGET_S=20"
  "DEMO_MODE=false"
)
# Left over from the Meta model, or not valid with Claude Haiku 4.5 (it rejects effort).
REMOVE=(LLM_API_KEY LLM_BASE_URL LLM_MODEL LLM_REASONING_EFFORT CLAUDE_API_EFFORT)

if [[ -z "${RENDER_API_KEY:-}" && -f "$HOME/.render/cli.yaml" ]]; then
  # The Render CLI's own login token (it has no command for env vars, but its token works on the API).
  RENDER_API_KEY=$("$PY" - "$HOME/.render/cli.yaml" <<'PY' || true
import re, sys, time
text = open(sys.argv[1]).read()
key = re.search(r"^\s+key:\s*(\S+)", text, re.M)
exp = re.search(r"^\s+expires_at:\s*(\d+)", text, re.M)
if key and (not exp or int(exp.group(1)) > time.time() + 60):
    sys.stdout.write(key.group(1).strip("'\""))
PY
)
  [[ -n "$RENDER_API_KEY" ]] && echo "Using the Render CLI login token." || echo "The Render CLI token is missing or expired (run: render login)."
fi
if [[ -z "${RENDER_API_KEY:-}" ]]; then
  RENDER_API_KEY=$(dotenv RENDER_API_KEY)
  [[ -n "$RENDER_API_KEY" ]] && echo "Using RENDER_API_KEY from .env."
fi
if [[ -z "${RENDER_API_KEY:-}" ]]; then
  read -rsp "Render API key (Account Settings > API Keys): " RENDER_API_KEY; echo
fi
[[ -n "$RENDER_API_KEY" ]] || { echo "a Render API key or CLI login is required" >&2; exit 1; }
OTLP_INGEST_TOKEN=${OTLP_INGEST_TOKEN_RENDER:-$(dotenv OTLP_INGEST_TOKEN_RENDER)}
if $OTLP_ONLY; then
  [[ -n "$OTLP_INGEST_TOKEN" ]] || { echo "--otlp-only: set OTLP_INGEST_TOKEN_RENDER in .env first" >&2; exit 1; }
  PLAIN=(); REMOVE=(); CLAUDE_API_KEY=; GEMINI_API_KEYS=
fi
if ! $OTLP_ONLY && [[ -z "${CLAUDE_API_KEY:-}" ]]; then
  read -rsp "Claude API key (sk-ant-...; empty = keep Render's value): " CLAUDE_API_KEY; echo
fi
if [[ -z "${GEMINI_API_KEYS:-}" && -n "$GEMINI_FILE" ]]; then
  GEMINI_API_KEYS=$(grep -v '^[[:space:]]*#' "$GEMINI_FILE" | tr -s '[:space:],' ',' | sed 's/^,//; s/,$//')
fi
if ! $OTLP_ONLY && [[ -z "${GEMINI_API_KEYS:-}" ]]; then
  read -rsp "Gemini API keys, comma separated (empty = keep Render's value): " GEMINI_API_KEYS; echo
fi
export RENDER_API_KEY CLAUDE_API_KEY GEMINI_API_KEYS OTLP_INGEST_TOKEN
SECRETS=()
[[ -n "$OTLP_INGEST_TOKEN" ]] && SECRETS+=(OTLP_INGEST_TOKEN)
[[ -n "$CLAUDE_API_KEY" ]] && SECRETS+=(CLAUDE_API_KEY)
[[ -n "$GEMINI_API_KEYS" ]] && SECRETS+=(GEMINI_API_KEYS)
[[ -n "$GEMINI_API_KEYS" ]] && echo "Gemini pool: $(tr ',' '\n' <<<"$GEMINI_API_KEYS" | grep -c .) keys."

# The auth header goes through a here-string, so the key is not in the process list.
render_api() { # method path [json-body-on-stdin]
  local method=$1 path=$2
  if [[ $method == PUT || $method == POST ]]; then
    curl -sS -o /dev/null -w '%{http_code}' -X "$method" "$API$path" \
      -H @- -H 'Content-Type: application/json' -H 'Accept: application/json' \
      --data-binary @"${BODY_FILE}" <<<"Authorization: Bearer $RENDER_API_KEY"
  else
    curl -sS -o /dev/null -w '%{http_code}' -X "$method" "$API$path" \
      -H @- -H 'Accept: application/json' <<<"Authorization: Bearer $RENDER_API_KEY"
  fi
}

BODY_FILE=$(mktemp)
trap 'rm -f "$BODY_FILE"' EXIT
chmod 600 "$BODY_FILE"

# Writes {"value": <value>} to the private body file; the value never appears on a command line.
body_for() { "$PY" -c 'import json,os,sys; sys.stdout.write(json.dumps({"value": os.environ[sys.argv[1]]}))' "$1" >"$BODY_FILE"; }

fail=0
for svc in "${SERVICES[@]}"; do
  echo "== $svc"
  for kv in ${PLAIN[@]+"${PLAIN[@]}"}; do
    key=${kv%%=*}
    export _VAL=${kv#*=}
    body_for _VAL
    code=$(render_api PUT "/services/$svc/env-vars/$key")
    echo "  set    $key = ${kv#*=}  [HTTP $code]"
    [[ $code == 200 || $code == 201 ]] || fail=1
  done
  for key in ${SECRETS[@]+"${SECRETS[@]}"}; do
    body_for "$key"
    code=$(render_api PUT "/services/$svc/env-vars/$key")
    echo "  set    $key = (hidden)  [HTTP $code]"
    [[ $code == 200 || $code == 201 ]] || fail=1
  done
  for key in ${REMOVE[@]+"${REMOVE[@]}"}; do
    code=$(render_api DELETE "/services/$svc/env-vars/$key")
    case $code in
      200|204) echo "  delete $key  [HTTP $code]" ;;
      404) echo "  delete $key  (was not set)" ;;
      *) echo "  delete $key  [HTTP $code]"; fail=1 ;;
    esac
  done
  if $DEPLOY; then
    printf '{"clearCache":"do_not_clear"}' >"$BODY_FILE"
    code=$(render_api POST "/services/$svc/deploys")
    echo "  deploy started  [HTTP $code]"
  fi
done
unset _VAL
if [[ $fail -ne 0 ]]; then
  echo "Some calls failed. 401 = wrong Render API key; 404 = wrong service ID." >&2
  exit 1
fi
echo "Done. Changes take effect on the next deploy (use --deploy, or: render deploys create <service-id>)."
