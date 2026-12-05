# Final Status Sheet (5 Dec; show to judges 08:00–10:00)
- **Code freeze:** 09:30 BST, 5 Dec · **Final commit:** `9ad2291` (merge of PR #26, R13 own traces) · **Tag:** `freeze` → `9ad2291` (pushed) · **Merged at:** 08:06 BST · **Repo:** https://github.com/Jahidul183019/MU-CSE-Hackathon (private; access given to judges on request)
  - `cc127ac` (08:31, "Update README.md") is on `main` after it with an identical file tree (no content change), so the frozen code is the same. If anything that changes files is merged before 09:30, move the tag and re-run the tests below.
- **Run:** `make up` (`docker compose up -d --build`) → http://localhost:8080 (nginx → api-1, api-2; worker; postgres). Reset: `make demo-reset`. Failover: `make failover-demo`. Chaos: `make chaos`.
- **Hosted:** https://cha-bagan-ops-ai-teal.vercel.app (Vercel, auto-deploys `main`) → Go API + worker on Render.
- Every number below was **measured on 5 Dec between 08:05 and 08:30 BST** on commit `9ad2291` unless a row says otherwise.

## Coverage (implemented / simulated / measured / proposed / not done)
| Req | Status | Scenarios | Where in UI | Test |
|---|---|---|---|---|
| R1 | Implemented | A B C D | Overview, Scenario Lab, Incident | `test/workflow` (A–D readings), Playwright A–D, `tests/check_cases.py` |
| R2 | Implemented (live model + rules fallback) | A I J K L P | Incident → Proxy log analysis, attribution | `test/workflow`, `test/advanced` (I J K L P), `internal/adapters/reasoning/*` |
| R3 | Implemented | D E N O | Incident → Blast radius | `test/workflow` `TestSeverityAndBlastRadius`, `test/advanced` (N O) |
| R4 | Implemented | F G | Incident → Plan, recovery ladder, decision table | `test/core/safety` (19), `test/workflow` F and G, Playwright F G |
| R5 | Simulated (simulated cluster; idempotent, recorded) | A F | Incident → Actions | `internal/http` `TestSameKeyTwiceOneEffectTwoRecords`, Postgres `TestIdempotencyKeyReservedOnce`, chaos drill |
| R6 | Simulated verification; closure implemented | A–H | Incident → Verification, Close | `test/workflow` `TestScenarioAFullChain`, Playwright A and H |
| R7 | Implemented, opt-in (`--profile otel`, `deploy/otel/collector.yaml`) | — | No UI; API dataset status reports `silent` when the Collector stops | Per STATUS.md 06:55: seed I via Collector → MATCH 17/17; **not re-run for this sheet** |
| R8 | Implemented | I–Q | Advanced analysis → Service-level indicators | `test/advanced` `TestR8ObserveOnSeventyTwoHours`, `test/core/advanced` |
| R9 | Partly (PromQL/LogQL/TraceQL subsets over seed and live data; no live Prometheus, Loki or Tempo) | I | Advanced analysis (evidence IDs); API `/advanced/scenarios/{id}/query` | `test/adapters/telemetry` `TestQueryAdapterAnswersTheFourPorts` |
| R10 | Implemented | I J K L + variants | Advanced analysis → Evidence and attribution | `test/advanced` (I–L + 10 variants), `test/ingest` |
| R11 | Simulated (simulated Git host; real saga with compensations) | M + gitops variants | Advanced analysis → Git remediation simulation | `test/core/saga` (7) |
| R12 | Implemented | M | Advanced analysis M (cause removed, symptom persists) | `test/advanced` `TestMMetastableCauseRemovedSymptomPersists` |
| R13 | Mostly (own SLO, metrics, logs, dead-man's switch, four §14B alerts, own traces opt-in; no labelled degraded mode) | — | Platform health | `test/core/selfobs` (5), `test/core` alert tests |
| R14 | Implemented | A–Q | API `GET /calibration`, incident review (no separate page) | `test/workflow` `TestCalibration`, history replay tests |
| R15 | Implemented (L0–L3, kill switch, approval timeout escalates) | any | Incident → Agent trajectory; top bar autonomy and kill switch | `internal/core/agent` (13), Playwright kill switch |
| R16 | Implemented | Q R | Scenario Lab → Guardrail checks | `test/advanced` Q, `test/ingest` injected-text test, `test/adapters/reasoning` |
| R17 | Implemented | — | Top bar `Live · api-N`; `X-Instance` header | `make failover-demo`, chaos drill (10/10) |

## Tests
Go run the way CI runs it: Go 1.26.11 (pinned in `go.mod`), `-race`, Postgres integration tests on a throwaway Postgres 16.
- Unit: **81 / 81** (`internal/core/*`, worker, config, `test/core/*`)
- Contract: **75 / 75**:
  - HTTP API 37;
  - Postgres integration 7: one decision wins, append-only history, one idempotency key, outbox claimed once, a single scheduler leader, the error budget surviving a restart;
  - reasoning adapters 20;
  - tracing 6;
  - adapter swap and telemetry 5.
- Architecture: **pass** (`test/arch`: the core imports only the stdlib and the core; `depguard` in golangci-lint)
- Scenarios (shipped seed): **48 / 48** platform tests (`test/workflow` 22, `test/advanced` 13, `test/ingest` 13); organiser checks **119 / 119** (87 fixture + 32 case checks)
- Scenarios (seed 7): **48 / 48** platform tests on fixtures regenerated with seed 7 (38 fixture files differ from the shipped ones); organiser checks **119 / 119**
- Chaos: **10 / 10** (`make chaos`, measured 5 Dec 03:27 BST on the local stack, `docs/CHAOS_DRILL.md`; not re-run on `9ad2291`)
- Playwright: **13 / 13** (preview build: A–H, RBAC 403, kill switch, SLO recompute, 404, landing); the live-stack spec is skipped unless `E2E_BASE_URL` is set
- Total Go: **205 passed, 0 failed, 1 skipped** (`TestLiveClaudeAPI`, needs an API key). CI (`backend`, `fixtures`) green on `9ad2291`.

## Security
- gosec: **0 issues** (golangci-lint in CI on `9ad2291`; G115 excluded; 18 inline suppressions in production code, each with a stated reason)
- govulncheck: **0 vulnerabilities reachable from our code**; 1 known vulnerability in an imported package that our code does not call (CI on `9ad2291`)
- gitleaks: **no leaks found** (CI on `9ad2291`)
- trivy (`trivy fs`, 5 Dec ~08:35, `9ad2291`):
  - **0** dependency vulnerabilities (`go.mod`, `package-lock.json`);
  - **0** secrets;
  - **3** misconfigurations: 1 HIGH (DS-0002: `frontend/Dockerfile` runs nginx as root) and 2 LOW (DS-0026: no `HEALTHCHECK` in `backend/Dockerfile` and `deploy/railway/Dockerfile`; compose defines health checks).
- Strix: **not run**. No Strix report exists for the final build.

## Measured (method stated)
- SLI recompute: **0.01 ms** per scenario (A), **0.08 ms** for all of A–H. In-process Go benchmark of `detect.Compute`, Go 1.26.11, Apple M2 Pro.
- 72 h evaluation: **2.6 ms** for scenario I (`advanced.Analyze`, same benchmark); loading all 19 Part II 72 h fixtures takes **160 ms**.
- API p95, `GET /api/incidents` (26 KB), 20 concurrent clients for 30 s (a hey-style Go client):
  - **1 instance:** **8.5 ms** (p50 4.1 ms, p99 11.1 ms, 4,136 req/s).
  - **2 instances:** **~9.0 ms** (4,013 req/s combined). No gain on one laptop: both instances share the same CPU cores and the same Postgres.
  - **Through nginx:** the per-IP limit served 52 req/s and shed 99.8% with 429 (p95 1.2 ms).
  - Measured on the local Docker stack (images built 5 Dec 04:20 BST, not rebuilt from `9ad2291`).
- Hosted Concurrency lab (Vercel → Render, 3 DB connections): 100 incidents in 1,432 ms (70/s) with 32 workers vs 4,685 ms (21/s) with 1 worker, a 3.3× speed-up; 6/6 checks.

## Known limitations
- **Simulated actions.** Remediation runs on a simulated cluster and a simulated Git host. Verification uses the simulated SLI after the action.
- **R7:** the Collector is opt-in. There are no pull adapters (PromQL/LogQL/TraceQL against a live Prometheus, Loki or Tempo).
- **R9:** query subsets only, over seed and live datasets.
- **R13:** no labelled degraded mode for a telemetry-backend outage.
- **R13 alert transitions** are kept in memory per API instance.
- **Out-of-date README:** its coverage table still says "R7 Not built"; STATUS.md and `deploy/otel/` show the Collector was added.
- **Go 1.27 failures:** on Go 1.27 (newer than the pinned 1.26.11), `TestIngestCornerCases` fails (the 422 names a different field) and `TestFanOutDeclaresEachJobOnceWithDuplicates` can fail under full-suite load (its peak-parallelism assertion is timing-dependent). Both pass on the pinned toolchain and in CI.
- **Container root user:** the frontend/edge image runs nginx as root (trivy DS-0002).
- **Dev token secret:** a public dev token secret is the fallback when none is configured (startup warns). Production must set its own.
- **Concurrency lab:** worker goroutines have no `recover()`; synthetic lab incidents are permanent (append-only, hidden from the incident list).
- **Hosted limits:** the free Render plan sleeps after 15 min idle (~50 s cold start) and allows 3 DB connections.
- **No Strix scan:** no AI pentest (Strix) was run on the final build.
