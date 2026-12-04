# QA test report: after Checkpoint 1

_Run 4 Dec 2026, 17:20–17:40 BST, on `main` at `ceb0520` (PR #4: R1 in the Go backend). Tester: QA & Presentation._
_Local stack: `make up` on Ubuntu (nginx + api-1 + api-2 + worker + Postgres), `DEMO_MODE=true` (no LLM key on this laptop)._

## Summary

| Area | Result |
|---|---|
| Go static checks (gofmt, vet, golangci-lint as in CI) | ✅ clean, 0 issues |
| Go unit + HTTP + architecture tests, race detector | ✅ 102 passed, 0 failed (7 Postgres tests skip here, run below) |
| Postgres integration tests (`make test-integration`) | ✅ 6/6 (one decision wins, append-only history, idempotency key once, outbox once, single leader, lifecycle) |
| Smoke test through nginx (`scripts/smoke_test.py`) | ✅ 28/28 |
| **R1 API acceptance (`tests/qa/api_acceptance.py`)** | ⚠️ 65/67: numbers all correct; **2 permission failures** (F1) |
| R1 on a **seed-7** fixture rebuild (temporary API on the new fixtures) | ✅ 46/46, so nothing is hard-coded |
| Organizer fixture checks (`tests/qa/run-organizer-checks.sh`) | ✅ all pass (incl. seed 7) |
| AI eval (`scripts/ai_eval.py`, recorded answers) | ✅ 13/13, including Q (injection flagged, answer still `pool_overflow`) |
| Failover (`make failover-demo`) | ✅ api-1 stopped, 6/6 requests 200 from api-2 |
| API robustness probes | ✅ see below |
| Frontend build, lint | ✅ build OK; lint 0 errors, 7 warnings (fast-refresh hints) |
| Playwright e2e (preview mode, 13 tests: A–H, kill switch, RBAC 403, SLO recompute, 404, landing) | ✅ 13/13 |
| Exploratory UI on https://cha-bagan-ops-ai-demo.vercel.app | ⚠️ 2 bugs (F3, F4), 2 minor notes |
| Deployed backend (read-only GETs via https://cha-bagan-ops-ai-teal.vercel.app) | ⚠️ R1 correct; **live LLM call failing** (F2) |

## R1 numbers: API vs an independent oracle

`tests/qa/api_acceptance.py` recomputes every number from the fixture rows (the statement's three exclusion rules), independently of the Go code, and compares field by field: raw and user-visible counts, requests removed per rule, burn, SLI and the page decision.

| Scenario | User-visible errors / kept | Removed by rule | Burn | Pages | Statement (corrected) |
|---|---|---|---|---|---|
| A | 4260 / 30000 | none | 142× | yes | ✅ |
| B | 18 / 25758 | canary 4242 | 0.70× | no | ✅ |
| C | 105 / 21000 | rate limit 9000 | 5× | yes (tier 3–4) | ✅ |
| D | 1200 / 30000 | retried 2400 | 40× | yes | ✅ |
| E | 12 / 30000 | none | 0.4× | no | ✅ |
| F, G | 4260 / 30000 | none | 142× | yes | — (decision scenarios) |
| H | 19704 / 30000 | none | 656.8× | yes | — |

SLO edit: 99.9% → 99% gives version 2, A recomputes to 14.2× from stored data, and the other instance serves version 2 at once (shared Postgres). Same `Idempotency-Key` twice gives one version. Validation: objective 1.5 or 0 → 422 naming `objective`; body/URL service mismatch → 422; stale version → 409 `CONCURRENT_UPDATE`. Inject A → 201 with an incident, same key again → same incident; inject B → 200, no incident ("no tier fired"); unknown scenario or service → 404; anonymous writes → 401.

## API robustness probes

| Probe | Result |
|---|---|
| Malformed JSON | 400 |
| 2 MB request body | 400 |
| Forged bearer token | 401 |
| Unknown demo user at login | 404, no substitution |
| 60 rapid writes by one user | 11 × 200, then 429 (rate limiter works) |
| Security headers on `/api` | `X-Content-Type-Options`, `X-Frame-Options: DENY`, CSP `default-src 'self'`, `X-Request-Id`, `X-Instance` |

## Findings

| ID | Severity | Where | Finding | Suggested fix | Owner |
|---|---|---|---|---|---|
| F1 | **High** | `PUT /api/slo/{service}`, `POST /api/scenarios/{id}/inject` (`backend/internal/http/routes_detect.go`) | **The AI agent account (`auto-agent`) can change the SLO (200) and inject faults (201).** No role check on either route. An agent that can loosen its own objective can silence its own pages, which breaks the "agent never authorizes itself" guardrail (R16). | Refuse `agent` with 403 on both; decide which human roles may edit the SLO (today the service owner can too; that may be intended). | M1 / M2 |
| F2 | **High (demo)** | Deployed backend (Railway), `/api/readyz` | **Live LLM calls fail**: `model_not_found`, "the model API does not offer muse-ember-1.0 to this key from this server". Every AI answer on the deployed system comes from recorded answers or rules. Confirmed at 17:50 with one real `POST /api/ai/log-reading` (scenario A logs, as `sre-demo`): 200 in 2.4 s, answer `pool_overflow` with LOG-A1/LOG-A2, but every guardrail line is marked `[recorded]`, and that replica's `/api/ai/status` then showed 1 call, 1 failure, `model_not_found`, 0 tokens. Two different Railway replicas failed the same way. | Check the key and model name on Railway (`LLM_MODEL`, `LLM_API_KEY`, `LLM_BASE_URL`); until fixed, say "recorded answers" when demoing AI on the deployed system. | M3 |
| F3 | Medium | Scenario Lab, Inject buttons (frontend) | **A double click on Inject creates two incidents** (INC-001 and INC-002 from one double click on A). The button stays enabled while the request runs. | Disable the button while pending, or reuse one idempotency key per click. | Frontend |
| F4 | Low | `/slo` at 375 px (phone) | **The SLO page is 11 px wider than the screen**: card right edges are cut off and the page scrolls sideways. All other pages fit. | Find the fixed-width element in the Objective/Exclusions cards (`min-w-0` / wrap). | Frontend |
| F5 | Low | Live site https://cha-bagan-ops-ai-teal.vercel.app | Scenario Lab says "unavailable on this backend" even though the backend now serves `/api/scenarios`, `/api/observations` and inject: the frontend enables these only in preview mode (`frontend/src/app/queries.ts`). | Wire live mode to the new R1 endpoints. | Frontend |
| F6 | Low | `/api/readyz` (public) | Readiness exposes internal details publicly (model name, upstream host, last error). | Keep detail behind auth or reduce it in production. | M1 / M3 |
| N1 | Note | All pages | The browser tab title is the same on every page; the 404 page has no `<h1>`. | Per-route titles. | Frontend |
| N2 | Note | `make smoke`, `make ai-eval` | The Makefile calls `python`; Ubuntu has only `python3`. | Use `python3` or `$(PYTHON)` in the Makefile. | M1 |
| N3 | Note | `make up`, first build | First build failed with "image chabagan-backend:dev already exists" (api and worker build the same tag in parallel); a second `make up` worked. | Build once and reuse the image for both services. | M1 |
| N4 | Note | API JSON | Numbers are unrounded (e.g. burn `141.99999999999986`, budget total `259200.00000000023`). Harmless in the UI; untidy in a live `curl`. | Round at the edge or leave as is. | M2 |

Checked and fine: no console errors on any page; no images without alt text; no unlabelled controls; no horizontal overflow at 375 px except `/slo`; deep links survive a reload; `/incidents/INC-999` says "not found" and substitutes nothing.

## Not covered

- Scenarios I–R (`cases-part2.json`): not built yet.
- Live LLM latency and correctness: no key on this laptop, and the deployed key fails (F2).
- Playwright against the live stack (`E2E_BASE_URL`): the local nginx serves the placeholder page, not the React build.
- Load test (`hey`): not run.
- No writes were made to the shared deployed backend; only GETs.

## How to re-run

```bash
make up && make demo-reset
python3 tests/qa/api_acceptance.py          # R1 acceptance; changes state, so:
make demo-reset
python3 scripts/smoke_test.py
tests/qa/run-organizer-checks.sh
(cd backend && CGO_ENABLED=1 go test -race -p 2 ./...)
make test-integration
(cd frontend && npm ci && npm run build && npx playwright test --workers=2)
```
