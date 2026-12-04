# QA test report: before Checkpoint 2

_Run 4 Dec 2026, 20:15–20:35 BST. Tester: QA & Presentation._
_Local: `main` at `af99e1f` (PRs #6, #7), `make up` on Ubuntu (nginx + api-1 + api-2 + worker + Postgres), `DEMO_MODE=true`, no LLM key on this laptop._
_Deployed: https://cha-bagan-ops-ai-teal.vercel.app (live, backend on Render) and https://cha-bagan-ops-ai-demo.vercel.app (preview build)._
_Tests follow the problem statement (§5–6 "Judges should be able to", §13 acceptance and additional checks, §14 chaos) and `docs/TEST_PLAN.md`._

## Summary

| Area | Result |
|---|---|
| Organizer fixture checks, committed fixtures + seed 7 | ✅ 87/87 and 32/32, default-seed rebuild identical |
| gofmt, go vet, golangci-lint (CI config) | ✅ clean, 0 issues |
| Go unit + HTTP + architecture tests, race detector | ✅ 108 passed, 0 failed (7 Postgres-only skips, run below) |
| Postgres integration tests | ✅ all pass |
| Smoke test through nginx | ✅ 28/28 |
| R1 API acceptance vs independent oracle (`tests/qa/api_acceptance.py`) | ✅ **67/67** (was 65/67: F1 fixed) |
| AI eval (recorded answers) | ✅ 13/13, including Q (injection) |
| AI rules fallback on unseen logs (rephrasing) | ✅ answer follows content: UO → pool_overflow, UT → upstream_timeout, RL → rate_limited, UH → no_healthy_upstream, URX → retries_exhausted; injection text flagged |
| Failover (`make failover-demo`) | ✅ api-1 stopped, 6/6 served by api-2 |
| Concurrent SLO edits on two instances | ✅ one 200, one 409 `CONCURRENT_UPDATE` |
| Persistence across a full restart (`compose down` / `up`) | ✅ SLO version and objective, 6 incidents, history, A recomputed at 14.2× |
| Postgres stopped | ⚠️ writes refused (good), but **every** `/api` call is an nginx HTML 502, reads included (F9) |
| Frontend lint, typecheck, build | ✅ 0 errors (7 fast-refresh warnings), build OK |
| Playwright e2e, preview build (13 tests) | ✅ 13/13 locally and 13/13 against the deployed demo site |
| Live-mode UI against local Go stack | ✅ Scenario Lab, incident page, SLO edit + recompute, exclusion toggle, role gating; no console errors |
| Deployed live backend, read-only acceptance | ✅ 51/51 |
| Deployed permission probes (non-mutating) | ✅ agent, owner, manager → 403 on SLO edit and inject; SRE → 422/404 on bad input |
| Deployed live AI (one real call) | ✅ Claude `claude-haiku-4-5`, 200 in 3.5 s, `pool_overflow`, evidence LOG-A1, counter-evidence LOG-A3, decided by AI (F2 fixed) |

## Earlier findings: status

| ID | Finding | Now |
|---|---|---|
| F1 | Agent could change the SLO and inject | ✅ **Fixed** on `main` and deployed: `config.edit` and `scenario.inject` limited to SRE and Platform Engineer |
| F2 | Deployed live LLM `model_not_found` | ✅ **Fixed** on the deployed backend (Claude adapter). Code is on `m4/render`, **not on `main` yet** |
| F3 | Double click on Inject made two incidents | ✅ Fixed in live mode (one 201, one incident) |
| F4 | `/slo` 11 px overflow at 375 px | ✅ Fixed: every page is 375 px wide |
| F5 | Live Scenario Lab disabled | ✅ Fixed: Lab, SLO page and incident page use the Go R1 endpoints |
| F6 | `/api/readyz` public details | Open: deployed readiness shows model, endpoint host, token counts, instance name |
| F7 | No per-service indicators | Open |
| F8 | SLO defaults are Go constants | Open (stored config is editable; defaults still in code) |

## New findings

| ID | Severity | Where | Finding | Suggested fix | Owner |
|---|---|---|---|---|---|
| F9 | Medium | Local stack, Postgres down | With Postgres stopped, nginx returns an HTML `502 Bad Gateway` for every `/api` route, including read-only observations that need only fixtures. The statement (§14, R6) asks for a clearly labelled read-only degraded mode; writes must fail closed (they do). | Keep the instances in the nginx pool when only the store is down (liveness vs readiness), serve reads with a "degraded: read-only" flag, answer writes with a JSON 503. | M1 |
| F10 | High (process) | Deployment vs `main` | **The deployed backend and UI run unmerged `m4/render` code** (Claude adapter, plans, approvals, actions, kill switch, autonomy). `main` still has these as 501 stubs. `m4/render` was branched before PRs #6/#7 and **conflicts with `main` in 13 files** (`routes_detect.go`, `router.go`, `wire_*.go`, `fixture.go`, frontend `lab.tsx`, `live-incident.tsx`, `client.ts`, `backend.ts`, `.env.example`, `render.yaml`). Judges inspect the repo, and the frozen commit must match what is demoed. | Rebase `m4/render` on `main`, keep F1 role checks and CORS, merge before 22:00. | Jahidul / M1 |
| F11 | Medium | Deployed backend | One instance only (Render free plan, `…-hibernate-…`): no failover on the deployed system, and a cold start after idle. | Demo R17 on the local stack; warm the deployed site before judging. | Deploy |
| F12 | Low | Deployed backend | Security headers present locally (CSP, `X-Frame-Options`, `X-Content-Type-Options`) are missing through Vercel/Render; only HSTS is sent. | Add them in the Go middleware, not only nginx. | M1 |
| F13 | Low | `.env.example` on `m4/render` | LLM settings renamed `LLM_*` → `CLAUDE_API_*`; existing `.env` files silently fall back to recorded answers. | Note in README or accept both names. | M3 |
| N5 | Note | AI reading | Injection is flagged (`injection_suspected_ids`) but `needs_review` stays false. | Consider sending flagged readings to review. | M3 |
| N6 | Note | Incident history | A detector-declared incident's `incident detected` event is attributed to the human who pressed Inject. | Actor "detector" with "requested by". | M2 |
| N7 | Note | SLO page | Version 1 shows "last changed by default at --". | Show "built-in default". | Frontend |
| N8 | Note | Demo site `/api/*` | The preview site answers `/api/readyz` with the SPA HTML and 200. | Harmless; a 404 would be clearer. | Frontend |

N3 (build race on first `make up`) did not reproduce this time.

## Not covered

- `m4/render` Go tests, lint and a local stack build: **skipped**, the laptop ran out of memory (exit 137). Its behaviour was checked only through the deployed system, read-only.
- Plans, approvals, actions, kill switch and autonomy on the deployed system: would need writes to the shared backend (inject, approve), not done. The preview build covers A–H in the browser (13/13).
- Live LLM on the local stack (no key here); one live call on the deployed system only.
- Scenarios I–R, load test, Playwright against the live stack (the e2e suite targets the preview engine).

## How to re-run

```bash
make up && make demo-reset
tests/qa/run-organizer-checks.sh
python3 scripts/smoke_test.py && make demo-reset
python3 tests/qa/api_acceptance.py                       # local, writes
python3 tests/qa/api_acceptance.py --base https://cha-bagan-ops-ai-teal.vercel.app --read-only
python3 scripts/ai_eval.py --runs 1
make failover-demo
(cd backend && CGO_ENABLED=1 go test -race -p 2 ./...) && make test-integration
(cd frontend && npm ci && npm run build && npx playwright test --workers=2)
(cd frontend && E2E_BASE_URL=https://cha-bagan-ops-ai-demo.vercel.app npx playwright test)
```
