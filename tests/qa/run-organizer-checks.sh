#!/usr/bin/env bash
# QA gate: run the organizer's fixture and case checks.
#
#   tests/qa/run-organizer-checks.sh            # committed fixtures + seed 7 regeneration
#   tests/qa/run-organizer-checks.sh 42         # use another seed for the regeneration step
#
# Steps:
#   1. tools/check_fixtures.py and tests/check_cases.py on the committed fixtures/
#   2. regenerate with the default seed and confirm fixtures/ is byte-identical
#   3. regenerate with a different seed (judges may do this) and re-run both checks
# Exits non-zero if any step fails. Needs only python3 (standard library).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
SEED="${1:-7}"
PY="${PYTHON:-python3}"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
cd "$ROOT"

fail=0
step() { printf '\n== %s\n' "$1"; }
run() {
  local label="$1"; shift
  local out
  if out="$("$@" 2>&1)"; then
    printf 'ok    %s (%s checks passed)\n' "$label" "$(grep -c '^PASS' <<<"$out" || true)"
  else
    printf 'FAIL  %s\n' "$label"
    grep -v '^PASS' <<<"$out" | sed 's/^/      /'
    fail=1
  fi
}

step "1. Committed fixtures"
run "check_fixtures (fixtures/)" "$PY" -I tools/check_fixtures.py
run "check_cases (fixtures/)" "$PY" -I tests/check_cases.py

step "2. Regenerate with the default seed; fixtures/ must not differ"
"$PY" -I tools/make_fixtures.py --out "$WORK/default" >/dev/null
if diff -rq fixtures "$WORK/default" >"$WORK/diff.txt"; then
  echo "ok    fixtures/ is identical to a fresh default-seed build"
else
  echo "FAIL  fixtures/ differs from a fresh default-seed build:"
  sed 's/^/      /' "$WORK/diff.txt"
  fail=1
fi

step "3. Regenerate with seed $SEED and re-check"
"$PY" -I tools/make_fixtures.py --out "$WORK/seed" --seed "$SEED" >/dev/null
run "check_fixtures (seed $SEED)" "$PY" -I tools/check_fixtures.py --dir "$WORK/seed"
run "check_cases (seed $SEED)" "$PY" -I tests/check_cases.py --fixtures "$WORK/seed"

echo
if [ "$fail" -eq 0 ]; then echo "ALL ORGANIZER CHECKS PASSED"; else echo "ORGANIZER CHECKS FAILED"; fi
exit "$fail"
