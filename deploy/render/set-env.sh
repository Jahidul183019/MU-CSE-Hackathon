#!/usr/bin/env bash
# Set the CHA-BAGAN OPS AI backend environment on Render through the Render REST API
# (the Render CLI cannot edit environment variables).
#
#   bash deploy/render/set-env.sh                  # chabagan-api only
#   bash deploy/render/set-env.sh --also-us        # also chabagan-api-us
#   bash deploy/render/set-env.sh --deploy         # then start a deploy
#
# Secrets are asked for at the prompt (or read from RENDER_API_KEY / CLAUDE_API_KEY in the
# environment). They are never printed, logged or written to disk.
# It sets or deletes only the keys listed below. DATABASE_URL and AUTH_TOKEN_SECRET, which the
# Blueprint created, are left as they are.
set -euo pipefail

API=https://api.render.com/v1
SERVICES=(srv-dc9aorgm7kps73fuv85g)        # chabagan-api (Singapore)
US_SERVICE=srv-dc9b66bm8hqs738s1nl0         # chabagan-api-us
DEPLOY=false
for arg in "$@"; do
  case "$arg" in
    --also-us) SERVICES+=("$US_SERVICE") ;;
    --deploy) DEPLOY=true ;;
    *) echo "unknown option: $arg" >&2; exit 2 ;;
  esac
done

# Plain settings, the same values as render.yaml.
PLAIN=(
  "PORT=8080"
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
  "LLM_TIMEOUT_S=15"
  "LLM_BUDGET_S=20"
  "DEMO_MODE=false"
)
# Left over from the Meta model, or not valid with Claude Haiku 4.5 (it rejects effort).
REMOVE=(LLM_API_KEY LLM_BASE_URL LLM_MODEL LLM_REASONING_EFFORT CLAUDE_API_EFFORT)

if [[ -z "${RENDER_API_KEY:-}" ]]; then
  read -rsp "Render API key (Account Settings > API Keys): " RENDER_API_KEY; echo
fi
if [[ -z "${CLAUDE_API_KEY:-}" ]]; then
  read -rsp "Claude API key (sk-ant-...): " CLAUDE_API_KEY; echo
fi
[[ -n "$RENDER_API_KEY" && -n "$CLAUDE_API_KEY" ]] || { echo "both keys are required" >&2; exit 1; }
export RENDER_API_KEY CLAUDE_API_KEY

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
body_for() { python3 -c 'import json,os,sys; sys.stdout.write(json.dumps({"value": os.environ[sys.argv[1]]}))' "$1" >"$BODY_FILE"; }

fail=0
for svc in "${SERVICES[@]}"; do
  echo "== $svc"
  for kv in "${PLAIN[@]}"; do
    key=${kv%%=*}
    export _VAL=${kv#*=}
    body_for _VAL
    code=$(render_api PUT "/services/$svc/env-vars/$key")
    echo "  set    $key = ${kv#*=}  [HTTP $code]"
    [[ $code == 200 || $code == 201 ]] || fail=1
  done
  body_for CLAUDE_API_KEY
  code=$(render_api PUT "/services/$svc/env-vars/CLAUDE_API_KEY")
  echo "  set    CLAUDE_API_KEY = (hidden)  [HTTP $code]"
  [[ $code == 200 || $code == 201 ]] || fail=1
  for key in "${REMOVE[@]}"; do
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
