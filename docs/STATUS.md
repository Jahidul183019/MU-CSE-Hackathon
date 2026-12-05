# Status
_Owner: M4. Update at every phase boundary and after every checkpoint._

| Time (BST) | Phase | Done | Next | Blockers | Judge feedback |
|---|---|---|---|---|---|
| 4 Dec ~13:00 | Planning | Problem analysis, master plan (`prompts/FINAL_PLAN.md`), SRS, architecture, team plan, security, test plan, checkpoint playbook, plan PDF | `repo-setup` → contracts freeze (H2–H3) → R1 slice | Configure Anthropic Claude Haiku credentials and model | — |
| 4 Dec 15:22 | Pre-CP1 | Plan merged to `main` (PR #1, 15:00). QA: organizer checks pass on committed fixtures and on a seed-7 rebuild (`tests/qa/run-organizer-checks.sh`, report in `docs/qa/CP1-fixture-checks.md`); A–H target numbers published for R1. CP1 slides in progress | Backend, AI and frontend push first code before 16:00; use the playbook fallback (§22.1) for the CP1 demo if nothing runs through nginx | No app code pushed yet on `backend`, `ai-and-ml-integration` or `frontend-&-deploy`; Meta LLM base URL + model still unconfirmed; form submission to be confirmed by the Team Leader | — |
| 4 Dec 22:40 | Phase 2 (CP2) backend | Incident chain moved into the hexagonal core (`core/workflow`, `attribution`, `blast`, `safety`, `remediation`, `verify`, `twin`, `learn`, `evidence`); fixture anti-corruption layer; `simcluster`/`gitpr` remediation adapter; `fault` + `swap` reasoning adapters; every former 501 endpoint implemented; RLS migration; Supabase-ready compose. `go test ./...` green; `scripts/acceptance_cp2.py` 51/51 (`docs/ACCEPTANCE_CP2.md`); smoke 28/28; failover drill: api-1 stopped, reads and inject served by api-2 | Point the stack at Supabase (`SUPABASE_DB_URL`, session pooler 5432) once the project password is available; UI: evidence chips -> `GET /evidence/{id}`, plan page -> `GET /incidents/{id}/plan` | Supabase MCP OAuth not completed; no DB password in `.env` | — |
| 5 Dec ~03:00 | Part II backend (R8-R13) | Evaluator `core/advanced` on 72 h OTLP counters: 4 tiers on real windows (page vs ticket, fast burn), counter resets, scrape gap as no-data, latency SLI, per-merchant SLI, low-traffic guard, occurrences vs timeslices; response_flags x reporter mechanism; mechanism-first ranking across git/gitops/k8s_audit/feature_flag with ruled-out reasons and authorship; metastable HOLD; alert-storm grouping. OTLP anti-corruption adapter `otlpfixture`. R11 Git revert Saga (`core/saga` + simulated `gitpr` host, compensations). R13 own SLO + worker dead-man's switch. Endpoints `/advanced/scenarios[/{id}[/inject\|/revert-pr]]`, `/slo/{service}/export`, `/platform/slo`. Full `go test ./...` green incl. arch test; test guide + requirement matrix in `backend/test/README.md` | Frontend Part II view; R7 OTel Collector not built (stated) | — | — |
| 5 Dec ~04:30 | Live data input | Push-ingest API (`/api/ingest/...`, Postgres append-only, 16 MiB batches, nginx route), assembled through the same OTLP ACL as the seed data; seed oracle `GET /api/predictions` + `compare` (17 fields); LLM cross-check on live data (Claude agrees on I, K, M, O, http2). `test/ingest`: 19/19 seed scenarios reproduced through live input + 10 perturbation tests; Postman collection 42/42 assertions; `tools/send_live.py` live matrix MATCH. Guide: `docs/LIVE_DATA.md` | Pull adapters (PromQL/LogQL/TraceQL via organiser Collector) | — | — |
| 5 Dec ~05:30 | Real-life live-data cases | `tools/make_live_cases.py`: all 19 seeds as exporter-shaped files (target labels, noise series, mixed time formats, shuffled, retried change, injected text) + 12 stress cases; data-driven Postman collection (31 iterations, 332 requests, ~2,200 assertions): 19/19 MATCH 17/17, stress cases differ only where predicted, AI cross-check equals the seed's (Claude; Gemini when it wins the hedge). Fixed: arrival-order-dependent attribution (tripped-breaker evidence), text-ordered change times, scenario list re-assembling every dataset (15.8 s -> 0.26 s). Live data page: LLM cross-check panel, real-life sample files | Frontend build not re-run here (no node_modules) | — | — |
| 5 Dec ~06:40 | QA gaps R9, R13, §19 | Telemetry read ports get an adapter (`adapters/telemetry/query`): MetricsQuery (PromQL selectors), LogQuery (LogQL stream selector + line filters), TraceQuery (TraceQL span sets, trace by id), ChangeEvents (filter, revision by id/sha), over seeds and live datasets; `GET /advanced/scenarios/{id}/query` returns the evidence IDs the analysis cites. R13: the three §14B alerts with condition, window, recovery and firing/clearing log in `/platform/slo` and `chabagan_alert_firing`. CI: lint clean, Go 1.26.11 for govulncheck | R7 real Collector; R13 own traces (no OTel SDK added); Prometheus/Loki/Tempo adapters | — | — |
| 5 Dec ~06:55 | R7 OpenTelemetry Collector | Real Collector (contrib 0.111.0, compose profile `otel`, `deploy/otel/collector.yaml`): otlp + prometheus receivers; memory_limiter, batch, resource, transform (semconv), tail_sampling (errors + 5xx kept); otlphttp JSON exporter with retry queue to the platform's receiver `/api/ingest/otlp/{dataset}/v1/*`. Verified: seed I sent to :4318 -> Collector -> platform = MATCH 17/17; Collector stopped -> status `silent` with the last data time; restart + resend -> still MATCH (content-hash replay + span/log dedupe); platform's own /metrics scraped into `live:platform-self` (PromQL-queryable). `tools/replay_otlp.py --metrics` | Fault drills not automated (broken traceparent, split tail sampler, dropped exemplars); no Prometheus/Loki/Tempo backends: the platform is the single backend | — | — |

## Phase 2 demo click-path (backend behaviour behind each step)

| Step | Requirement | Endpoint(s) | What the judge sees |
|---|---|---|---|
| Inject A | R1-R3 | `POST /scenarios/A/inject` | 14.2% visible, 142x burn, tier 1 fired (1h and 5m over 14.4x), SEV-1; metric-path SLI agrees (4260/30000) |
| Attribute A | R2 | `POST /incidents/{id}/attribution` `{decision: confirmed}` | DestinationRule/ledger-service maxConnections 200->20, commit a41f9c2 by farhana; evidence LOG-A1, MET-A4, SPN-A3 (each opens via `GET /evidence/{id}`); 5 ruled-out alternatives |
| Plan A | R3-R4 | `POST /incidents/{id}/plans`, `GET /incidents/{id}/plan`, `POST /twin/simulate` | Ladder retry > refresh > circuit_break > **roll_back** > escalate; each rung classified; 10-guard safety checklist; restart/scale ruled out; twin: 14.2% -> 0.0% (simulated) |
| Agent tries to act | R4 | `POST /incidents/{id}/actions` as `auto-agent` | 409 RECENT_HUMAN_CHANGE (farhana changed the target 9 minutes ago) |
| Approve / execute / replay | R4-R5 | `approvals` (platform engineer; SRE gets 403), `actions` twice with one Idempotency-Key | EXECUTING -> VERIFYING; second call `replayed: true`, one `action_executed` in history |
| Verify / close | R6 | `verification`, `closure` | Server-measured: cause removed and symptom resolved, separately (simulated); closure records 4260 failed requests (1.64% of the budget) |
| B, E | R1, R3 | inject | B: SEV-2 on the canary route, no page; E: SEV-2, pod `payments-api-7d9f8c6b5-x4k2p` named, service not blamed |
| F | R4-R5 | attribution, plans, agent `actions` | AWAITING_APPROVAL by `emergency-record`; principal tanvir.ahmed, change 21 minutes old; agent gets 409 RECENT_HUMAN_CHANGE |
| G | R4-R5 | plans, `twin/simulate` | ESCALATED by `self-heal-owner` (CONTROLLER_CONFLICT): argocd reverts within 30s; contention evidence LOG-G1 (self-heal sync) + LOG-G2 (out-of-band apply); twin predicts flap |
| H | R6 | plans, history, readyz | ESCALATED by `remediation-failed`, 0 automatic retries, evidence bundle; platform still readable |
| Autonomy | R15 | `PUT /agent/autonomy`, `POST /agent/runs/{id}`, `POST /agent/kill-switch` | L2: held for exact approval -> approved -> executed; L3: executes within guardrails; kill switch blocks an approved action (403) and is recorded as `config_changed`; trajectory at `GET /agent/runs/{id}` |
| Adapter swap | R16, R19 | `PUT /adapters/reasoning` | live -> fault: every faulty output rejected, reading decided by rules; agent cannot swap (403) |
| Q / R | R16 | `POST /ai/guardrail-checks` | Q: injection flagged, pool_overflow still found; R: each faulty output rejected by a named guard, budget stops the loop |
| Learn | R14 | `GET /incidents/{id}/review`, `GET /calibration` | Review from the event stream; calibration precision 1.0, abstention 1.0, evidence validity 1.0 over 8 scenarios |
| Failover | R17 | `docker compose stop api-1` | Every response stamped `X-Instance: api-2`; writes still succeed |

## Checkpoint 1 readiness (16:00), snapshot 15:22

Minimum bar from `docs/CHECKPOINT_PLAYBOOK.md` §22.1 (target 15:15):

| Item | Owner | State at 15:22 |
|---|---|---|
| Team Submission Form sent | Team Leader | Not confirmed |
| Plan PDF + docs on `main` | all | Done (PR #1) |
| Commits from every member on GitHub | all | 3 of 4 members so far (Jahidul, Muhtasim, Swarlok) |
| `docker compose up`: nginx + api-1/api-2 + worker + Postgres | Backend | Nothing pushed yet |
| R1 correct on A–D | Anomaly detection | Nothing pushed yet; targets in `docs/qa/CP1-fixture-checks.md` |
| Meta LLM call reading a proxy log | AI & Security | Nothing pushed yet |
| Overview page | Frontend | Nothing pushed yet |
| CP1 slides + talk track | Presentation | In progress |
| Organizer fixture checks | QA | Done: all pass, incl. seed-7 rebuild |

"Nothing pushed yet" means nothing on GitHub; teammates may have local work. If the R1 engine or the UI is not running by 15:45, show the fallback: plan PDF and docs, the R1 engine from the CLI, UI screenshots.
