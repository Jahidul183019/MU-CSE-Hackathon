<div align="center">

<img src="frontend/public/favicon.svg" alt="CHA-BAGAN OPS AI logo" width="140">

# CHA-BAGAN OPS AI
### *Find the change. Fix it safely.*

**Backend**

[![Go](https://img.shields.io/badge/Go_1.26-00ADD8?style=for-the-badge&logo=go&logoColor=white)](https://go.dev/)
[![chi](https://img.shields.io/badge/chi_router-00ADD8?style=for-the-badge)](https://go-chi.io/)
[![pgx](https://img.shields.io/badge/pgx_v5-336791?style=for-the-badge)](https://github.com/jackc/pgx)
[![Prometheus client](https://img.shields.io/badge/Prometheus_client-E6522C?style=for-the-badge&logo=prometheus&logoColor=white)](https://github.com/prometheus/client_golang)
[![JWT](https://img.shields.io/badge/golang--jwt-000000?style=for-the-badge&logo=jsonwebtokens&logoColor=white)](https://github.com/golang-jwt/jwt)

**Frontend**

[![React](https://img.shields.io/badge/React_19-20232A?style=for-the-badge&logo=react&logoColor=61DAFB)](https://react.dev/)
[![TypeScript](https://img.shields.io/badge/TypeScript-3178C6?style=for-the-badge&logo=typescript&logoColor=white)](https://www.typescriptlang.org/)
[![Vite](https://img.shields.io/badge/Vite_8-646CFF?style=for-the-badge&logo=vite&logoColor=white)](https://vite.dev/)
[![Tailwind CSS](https://img.shields.io/badge/Tailwind_CSS_4-06B6D4?style=for-the-badge&logo=tailwindcss&logoColor=white)](https://tailwindcss.com/)
[![shadcn/ui](https://img.shields.io/badge/shadcn%2Fui-000000?style=for-the-badge&logo=shadcnui&logoColor=white)](https://ui.shadcn.com/)
[![TanStack Query](https://img.shields.io/badge/TanStack_Query-FF4154?style=for-the-badge&logo=reactquery&logoColor=white)](https://tanstack.com/query)
[![Recharts](https://img.shields.io/badge/Recharts-22B5BF?style=for-the-badge)](https://recharts.org/)

**AI**

[![Claude](https://img.shields.io/badge/Claude_Haiku_4.5-D97757?style=for-the-badge&logo=claude&logoColor=white)](https://www.anthropic.com/claude)
[![Google Gemini](https://img.shields.io/badge/Google_Gemini_(hedge)-8E75B2?style=for-the-badge&logo=googlegemini&logoColor=white)](https://ai.google.dev/)

**Data and observability**

[![PostgreSQL](https://img.shields.io/badge/PostgreSQL_16-4169E1?style=for-the-badge&logo=postgresql&logoColor=white)](https://www.postgresql.org/)
[![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry_Collector-000000?style=for-the-badge&logo=opentelemetry&logoColor=white)](https://opentelemetry.io/)
[![OpenSLO](https://img.shields.io/badge/OpenSLO_export-555555?style=for-the-badge)](https://openslo.com/)
[![Envoy](https://img.shields.io/badge/Envoy_%2F_Istio_telemetry-AC6199?style=for-the-badge&logo=envoyproxy&logoColor=white)](https://www.envoyproxy.io/)

**Hosting, delivery and tooling**

[![Docker](https://img.shields.io/badge/Docker_Compose-2496ED?style=for-the-badge&logo=docker&logoColor=white)](https://www.docker.com/)
[![nginx](https://img.shields.io/badge/nginx_1.27-009639?style=for-the-badge&logo=nginx&logoColor=white)](https://nginx.org/)
[![Render](https://img.shields.io/badge/Render-46E3B7?style=for-the-badge&logo=render&logoColor=black)](https://render.com/)
[![Vercel](https://img.shields.io/badge/Vercel-000000?style=for-the-badge&logo=vercel&logoColor=white)](https://vercel.com/)
[![Supabase](https://img.shields.io/badge/Supabase-3FCF8E?style=for-the-badge&logo=supabase&logoColor=white)](https://supabase.com/)
[![GitHub Actions](https://img.shields.io/badge/GitHub_Actions-2088FF?style=for-the-badge&logo=githubactions&logoColor=white)](https://github.com/features/actions)
[![Playwright](https://img.shields.io/badge/Playwright-2EAD33?style=for-the-badge&logo=playwright&logoColor=white)](https://playwright.dev/)
[![golangci-lint](https://img.shields.io/badge/golangci--lint-00ADD8?style=for-the-badge)](https://golangci-lint.run/)
[![Claude Code](https://img.shields.io/badge/Claude_Code-D97757?style=for-the-badge&logo=claude&logoColor=white)](https://claude.com/claude-code)

<p align="center">
  <strong>Live demo: <a href="https://cha-bagan-ops-ai-teal.vercel.app">cha-bagan-ops-ai-teal.vercel.app</a> (no password; choose a demo role) · API: <a href="https://chabagan-api.onrender.com/api/readyz">chabagan-api.onrender.com</a></strong>
</p>

<p align="center">
  An agentic AI incident commander for a service mesh. It decides whether an SLO is really burning, attributes the failure to one configuration object, field and commit, proposes a safe recovery from an ordered ladder, and refuses to act when a human or a second controller already owns the outcome. A bounded AI agent does the reading and proposing; code-enforced guardrails and named humans decide what runs.
</p>

<p align="center">
  <em>Entry for the <strong>AI Builders Hackathon 2026 Grand Finale</strong> (MU CSE Fest 2026, powered by Phitron) by Team <strong>Context_Limit_Exceed</strong>. Track: Agentic AI &amp; Autonomous Systems, FinTech domain. Kolapata Pay and every person, service and record in this repository are fictional (statement §3).</em>
</p>

```
Collect → Observe → Correlate → Attribute → Decide → Remediate → Verify → Learn
```

---

</div>

| Document | What's in it |
|---|---|
| [`docs/CHA-BAGAN-OPS-AI_Project-Plan.pdf`](docs/CHA-BAGAN-OPS-AI_Project-Plan.pdf) | Master plan: problem analysis, SRS, architecture, AI design, team plan and Gantt chart, security and QA, checkpoint playbooks |
| [`docs/FINAL_STATUS_TEMPLATE.md`](docs/FINAL_STATUS_TEMPLATE.md) | Final status sheet: R1–R17 coverage, test and security results, measured performance, known limitations |
| [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) | Hexagonal design, C4 context and container diagrams |
| [`docs/adr/`](docs/adr/) | Five ADRs: GitOps-safe remediation, guardrails in code, composition root, shared store, hybrid attribution |
| [`docs/API.md`](docs/API.md) · [`api/openapi.yaml`](api/openapi.yaml) | HTTP API reference and OpenAPI contract |
| [`docs/LIVE_DATA.md`](docs/LIVE_DATA.md) | Live data input: data contract, ingest API, seed oracle and 17-field comparison |
| [`docs/CHAOS_DRILL.md`](docs/CHAOS_DRILL.md) | Chaos and concurrency drill: instance and worker stopped, LLM faulted, exactly-once checked in Postgres |
| [`docs/RULES_OF_EVIDENCE.md`](docs/RULES_OF_EVIDENCE.md) | Every claim labelled implemented, simulated, measured or not tested |
| [`docs/AI_EVAL.md`](docs/AI_EVAL.md) | Measured AI accuracy and latency |
| [`docs/SECURITY.md`](docs/SECURITY.md) | Threat model and security controls |
| [`docs/qa/TESTING_COMMANDS.md`](docs/qa/TESTING_COMMANDS.md) | Every test command, with what it covers |
| [`docs/explain/`](docs/explain/) | One explainer sheet per team role |
| [`docs/STATUS.md`](docs/STATUS.md) | Phase-by-phase progress log |

---

## Why it's different

Most monitoring tools say *something is wrong*. CHA-BAGAN OPS AI says **what is true, what is broken, and when not to touch it**, and proves each answer:

- **Honest SLI.** Measured at the edge as the customer felt it, with canary, rate-limited and retried traffic removed, and each exclusion shown with its count. The same 14.2% raw error rate is a 142× page in scenario A and a 0.7× no-page canary in scenario B.
- **Mechanism, not recency.** Attribution comes from Envoy `response_flags` × reporter, proxy stats and orphan trace spans, then ranks changes from Git, GitOps, the Kubernetes audit log and feature flags by whether they *could* cause that mechanism. With too little evidence it says **"not proven"** and lists what is missing.
- **Knows when not to act.** A 10-guard safety chain holds a rollback when a human changed the object minutes ago, and refuses when a self-healing GitOps controller owns it.
- **Exactly once, everywhere.** Idempotency keys, optimistic versions and a transactional outbox in Postgres keep every action single across two API instances, retries and a crashed worker. The **Concurrency lab** proves it live.

## Roles

Seeded demo accounts, as the statement allows (§2; production identity is out of scope). Sign in from the console's user menu or with `POST /api/auth/login {"user_id": "..."}`. Permissions are enforced on the server (`backend/internal/core/domain/actor.go`); the UI only hides buttons.

| user_id | Name | Role | Can |
|---|---|---|---|
| `sre-demo` | Rahim | SRE on call | Declare, transition, change severity, verify, **close**, reopen, take over, kill switch, configure SLOs |
| `platform-demo` | Farhana | Platform engineer | Everything the SRE can do, plus **approve** plans and merge revert PRs |
| `owner-demo` | Karim | Service owner | Review attributions, reopen |
| `manager-demo` | Nusrat | Engineering manager | Read only: error budget and incidents |
| `auto-agent` | Sardar | AI agent | Declare, propose, execute within guardrails; **never approves or closes** |

## How the AI works

| Task | Model | What it does | Who decides |
|---|---|---|---|
| Read proxy logs | Claude Haiku 4.5, Gemini as a latency hedge | Names a failure mode (pool overflow, ejection, timeout, upstream error, rate limit) from log lines passed as untrusted, delimited text, citing log IDs | Cross-checked against the Envoy response-flag table; a disagreement goes to a human |
| Attribute the cause | Code, using the AI reading | Object, field, old → new value, commit and evidence links | Code corroborates by mechanism (log + overflow metric + CLIENT span + a pool **decrease**) or declines and names what is missing |
| Part II analysis (I–Q) | Deterministic code | 72 h SLIs, mechanism-first ranking across four change sources, verdict | Code only; the AI is not in the decision path |
| Live-data cross-check | Claude / Gemini | Independent reading of uploaded telemetry, shown beside the code's verdict | Informational |
| Post-incident review | Generated from the event stream | Drafted review | A human closes the incident |

**Guardrails are code, outside the model** ([ADR 0002](docs/adr/0002-guardrails-in-code.md)):
- **Input:** prompt-injection text is flagged and never obeyed (scenario Q).
- **Output:** answers must match the JSON schema, cite only evidence IDs that exist and carry no invented probabilities; a rejected answer gets one repair attempt (scenario R: 9 faulty plans, 8 rejected, 1 held).
- **Policy:** the model can never approve, execute or raise the autonomy level.
- **Budget:** limits on steps and actions, with detection of repeated actions.

**Fallbacks:** with no key, or `DEMO_MODE=true`, recorded real answers run, then the deterministic rules adapter. When every adapter is down, log reading returns `AI_UNAVAILABLE` with the input preserved, and an attribution request moves the incident to `NEEDS_REVIEW`. The UI labels which adapter decided; `GET /api/ai/status` shows it and never shows a key.

## Architecture

Hexagonal (ports and adapters) in Go, as statement §19 requires. The domain core (`backend/internal/core/**`) imports only the standard library and other core packages; `backend/test/arch` and `depguard` fail the build on any violation.

```mermaid
flowchart TB
    subgraph Client["Browser · React console"]
        UI["Overview · Incidents · Scenario Lab · Advanced analysis<br/>Live data · Concurrency lab · SLO and policy · Audit log · Platform health"]
    end

    subgraph Edge["nginx :8080"]
        LB["Static console · /api round-robin<br/>Per-IP rate limit"]
    end

    subgraph API["Go API × 2 (api-1, api-2) · stateless"]
        HTTP["HTTP adapter<br/>Auth, RBAC, idempotency keys, ETags, NDJSON streams"]
        Core["Hexagonal core<br/>detect · advanced · attribution · blast · safety chain<br/>lifecycle · saga · agent · selfobs · conclab"]
        HTTP --> Core
    end

    Worker["Worker<br/>Outbox delivery, leases, heartbeat"]

    subgraph Data["PostgreSQL 16 · shared store"]
        DB[("Incidents · append-only history · idempotency keys<br/>transactional outbox · leases · SLO configs · live datasets")]
    end

    subgraph AI["AI adapters"]
        LLM["Claude Haiku 4.5 → Gemini hedge<br/>→ recorded answers → rules"]
    end

    Sim["Simulated cluster and Git host<br/>(remediation, revert PR saga)"]
    Tel["Telemetry<br/>Organiser fixtures · live ingest · OTel Collector"]

    UI <--> LB
    LB <--> HTTP
    Core <--> DB
    Worker <--> DB
    Core <--> LLM
    Core --> Sim
    Tel --> Core
```

| Concern | Where |
|---|---|
| SLI, exclusions, burn ladder | `core/detect` (request path and metric path), `core/advanced` (72 h counters, R8) |
| Attribution | `core/attribution` (Part I), `core/advanced` (mechanism-first ranking across four change sources, R10) |
| Blast radius, severity | `core/blast` |
| Safety chain (Chain of Responsibility) | `core/safety/chain.go`: kill switch, human recency, emergency, self-heal owner, remediation failed, sync window, idempotency, blast radius, autonomy, approval |
| Lifecycle (State) and history | `core/lifecycle`, `core/incident`; history is append-only and the state can be rebuilt from it (`incident/projection.go`) |
| Revert saga (R11) | `core/saga` with the simulated Git host `adapters/remediation/gitpr` |
| Bounded agent and guardrails (R15, R16) | `core/agent`, `core/incident/fixture_agent.go` |
| Self-observation (R13) | `core/selfobs`: own SLO, dead-man's switch, four alerts (`indicator_burn`, `platform_burn`, `worker_stall`, `selfheal_revert`); `adapters/tracing`: own OTLP traces, opt-in |
| Concurrency lab | `core/conclab` (worker pool, idempotent claims, contention, verification), streamed by `internal/http/routes_lab.go` |
| Adapters | `adapters/reasoning/{claude,gemini,hedge,recorded,rules,fault,swap}`, `adapters/store/{postgres,memory}`, `adapters/remediation/{simcluster,gitpr}`, `adapters/telemetry/{fixture,query,otlpfixture,ingest}` |

## Safeguards

- **Two-key rule:** the AI proposes, the code checks and a named Platform Engineer approves. Other roles get HTTP 403.
- **Exactly-once actions:** idempotency keys are a `UNIQUE` row in Postgres, so a replay returns the stored outcome (`replayed: true`) across both API instances.
- **Optimistic versions:** two concurrent edits cannot both win; the loser gets `409 CONCURRENT_UPDATE` with the current state.
- **Append-only audit:** every detection, attribution, approval, action, replay and policy change is recorded with who and when.
- **Kill switch:** one switch drops autonomy to L0 and blocks even approved actions.
- **Approval timeout:** an unanswered approval escalates (`APPROVAL_TIMEOUT`, default 10 min) and never auto-approves.
- **Simulated remediation:** nothing touches a real cluster or repository (statement §3).
- **Secrets:** `.env` is gitignored, examples use placeholders, gitleaks runs in CI, and API keys live only in the Go backend.

## Feature status

| Area | Status |
|---|---|
| R1–R6, scenarios A–H | **Implemented**: honest SLI with exclusions, attribution with evidence, blast radius and severity, recovery ladder with the 10-guard safety chain, idempotent simulated execution, verification and closure |
| R7 OpenTelemetry Collector | **Implemented, opt-in**: Collector `contrib 0.111.0` (`deploy/otel/collector.yaml`, compose profile `otel`) → platform receiver `POST /api/ingest/otlp/{dataset}/v1/{signal}`; replay with `tools/replay_otlp.py` |
| R8 Observe (72 h) | **Implemented**: four burn tiers on real windows, latency SLI, per-merchant SLI, counter resets, scrape gaps as no-data, low-traffic guard, occurrences vs timeslices |
| R9 Evidence by query | **Partly**: PromQL, LogQL and TraceQL subsets through the four telemetry ports over seed and live datasets (`GET /api/advanced/scenarios/{id}/query`); no live Prometheus, Loki or Tempo |
| R10 Attribute (Part II) | **Implemented**: `response_flags` × reporter mechanism, ranking across Git, GitOps, Kubernetes audit and feature flags, ruled-out reasons, "not proven" |
| R11 Git remediation saga | **Simulated host, real saga**: branch → field-level patch → PR → CI → human merge → GitOps sync, with compensations in reverse |
| R12 Verify | **Implemented**: cause removed and symptom resolved recorded separately (metastable scenario M is held) |
| R13 Self-observation | **Mostly**: own SLO, metrics, logs, dead-man's switch, four §14B alerts, own OTLP traces (opt-in); no labelled degraded mode for a telemetry-backend outage |
| R14 Learn | **Implemented**: calibration, post-incident review, reused operator corrections |
| R15 Agent, R16 Guardrails | **Implemented**: autonomy L0–L3, kill switch, recorded trajectories, approval timeout; scenarios Q and R |
| R17 Two instances | **Implemented**: `make failover-demo`, chaos drill 10/10 |
| Live data input | **Implemented**: push real-format metrics, OTLP traces and logs and change events per dataset; the same evaluator; 17-field predicted-vs-live comparison (real-life sample: MATCH 17/17) |
| Concurrency lab | **Implemented**: declares 100–500 real incidents in parallel through the incident service and Postgres, with duplicate submissions and contended edits, then re-reads Postgres to prove: each job declared once, duplicates suppressed, no lost update, concurrency bounded, no goroutine leak |
| Platform health | **Implemented**: the platform's own SLOs, worker heartbeat with dead-man's switch, OpenSLO and Prometheus-rules export |

Every claim is labelled implemented, simulated, measured or not tested in [`docs/RULES_OF_EVIDENCE.md`](docs/RULES_OF_EVIDENCE.md).

## Demo walkthrough

| Step | Where | What a judge sees |
|---|---|---|
| 1. Observe | **Scenario Lab**, inject A | User-visible SLI at the edge (4,260 / 30,000), each exclusion with its count, burn 142× on the 1 h + 5 min windows, SEV-1 |
| 2. Exclusions | Inject B and C | B: the canary carries the failures, user-visible burn 0.7×, no page. C: rate-limited requests excluded and counted |
| 3. Attribute | Incident → Proxy log analysis, attribution | `DestinationRule/ledger-service`, the pool field, old → new value, commit and author; evidence links open the raw records; ruled-out alternatives |
| 4. Decide | Plan | Ordered ladder (retry → refresh → circuit-break → roll back → escalate), each action classified and checked by the safety chain |
| 5. Refuse | Scenarios F and G | F: held for the human who changed it minutes ago. G: escalated because a self-healing GitOps controller owns the object |
| 6. Remediate | Approve as `platform-demo`, execute twice | One effect; the second call returns the original outcome (`replayed: true`) |
| 7. Verify and close | Verification → Closure | Closure refused until the indicator has recovered; the closure records the error budget consumed |
| 8. Part II | **Advanced analysis** | Scenarios I–Q on 72 h telemetry; open a revert PR, see it wait for a human merge, approve it, then inject a CI failure and watch the saga compensate |
| 9. Live data | **Live data** | Upload real-format telemetry (or the real-life sample), see the verdict and the 17-field comparison with the seed prediction |
| 10. Concurrency | **Concurrency lab** | 300 incidents across 32 goroutines, 96 writers racing 6 incidents, every check re-read from Postgres; a sequential baseline for the speed-up |
| 11. Safety | Kill switch, autonomy level | The same action held at L2 and executed at L3; the kill switch stops an approved action |
| 12. Self-observation | **Platform health** | Own SLOs, dead-man's switch, the four alerts and the OpenSLO export |

## Hosting

The console runs on **Vercel**, deployed automatically from `main` (`frontend/vercel.json` proxies `/api` to Render and serves the SPA). The Go API and worker run on **Render** (Singapore), backed by PostgreSQL on **Supabase**. The free Render plan sleeps after 15 idle minutes (about 50 s to wake) and gives the API 3 database connections. **The local Docker stack is the reference for judging.**

## Run it locally

**Prerequisites:** Docker with Compose, GNU Make, Node.js 20.19+ or 22 (for the console), Python 3.10+ (for the scripts). No paid service is required: without an API key the AI runs on recorded answers and deterministic rules.

```bash
git clone https://github.com/Jahidul183019/MU-CSE-Hackathon.git
cd MU-CSE-Hackathon
cp .env.example .env                 # optional: add CLAUDE_API_KEY / GEMINI_API_KEYS; never commit .env

make up                              # nginx + api-1 + api-2 + worker + PostgreSQL 16 → http://localhost:8080
make demo-reset                      # fresh database with the demo incidents

npm --prefix frontend ci
npm --prefix frontend run dev        # web console → http://localhost:5173 (proxies /api to :8080)
```

To serve the console from the same nginx instead of the Vite dev server:

```bash
npm --prefix frontend run build
FRONTEND_DIST=../frontend/dist docker compose --env-file .env -f deploy/docker-compose.yml up -d --build
```

To add the OpenTelemetry Collector (R7) and replay a scenario through it:

```bash
docker compose --env-file .env -f deploy/docker-compose.yml --profile otel up -d otel-collector
python3 tools/replay_otlp.py I --metrics      # OTLP to http://localhost:4318 → the platform's receiver
```

Check that it is healthy: `curl http://localhost:8080/api/readyz` (dependency-aware readiness), then `python3 scripts/smoke_test.py` (28 end-to-end checks through nginx).

| Command | What it does |
|---|---|
| `make up` / `make down` | Build and start / stop the stack (data is kept) |
| `make demo-reset` | Wipe the database, migrate, seed the demo incidents, restart services |
| `make seed` | Add the demo incidents only if the database is empty |
| `make failover-demo` | Stop api-1, show api-2 serving every request, start api-1 again (R17) |
| `make chaos` | Chaos and concurrency drill; writes `docs/CHAOS_DRILL.md` |
| `make test` / `make test-race` | Go unit, HTTP, architecture and workflow tests (in Docker) / with the race detector |
| `make test-integration` | PostgreSQL concurrency tests (optimistic locking, idempotency, SKIP LOCKED, leases) |
| `make lint` / `make lint-ci` | gofmt and go vet / golangci-lint as CI runs it |
| `make ai-eval` | AI correctness and measured latency; writes `docs/AI_EVAL.md` |
| `make logs`, `make ps`, `make psql` | Follow logs, show service health, open psql |

Windows PowerShell: `.\scripts\dev.ps1 up | demo-reset | smoke | failover-demo | test`.

### Configuration

All settings live outside the code. Copy the committed examples and edit the copies; the copies are gitignored.

| File | Purpose |
|---|---|
| `.env.example` → `.env` | Secrets and switches: `POSTGRES_PASSWORD`, `AUTH_TOKEN_SECRET`, `CLAUDE_API_KEY`, `CLAUDE_API_MODEL`, `GEMINI_API_KEYS`, `GEMINI_MODELS`, `DEMO_MODE`, `CORS_ALLOWED_ORIGINS`, `APPROVAL_TIMEOUT`, `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTLP_INGEST_TOKEN`. Every value is a placeholder |
| `config/platform.example.yaml` → `config/platform.yaml` | Instances, demo users, worker leases, rate limits, AI budgets. Environment variables override the file |
| SLO configuration | Objective, window, ladder and exclusion rules per service, stored in PostgreSQL and edited from **SLO and policy** (`PUT /api/slo/{service}`). Changing 99.9% to 99% recomputes burn from the stored data without re-ingesting |
| `frontend` `VITE_API_MODE` | `auto` (default), `live` (Go API) or `preview` (in-browser adapter over the fixtures, no backend) |

### Reset and seed data

| Data | How to load or reset it |
|---|---|
| Demo incidents | `make demo-reset` (wipe, migrate, seed, restart) or `make seed` (only when empty) |
| Scenarios A–H | Built in from `fixtures/corrected/`; inject from Scenario Lab or `POST /api/scenarios/{A-H}/inject` |
| Scenarios I–Q and variants | `fixtures/advanced/`; Advanced analysis page or `POST /api/advanced/scenarios/{id}/inject` |
| Live data examples | `backend/testdata/live-upload/` (8 one-file cases with their expected result) and `frontend/public/samples/`; the full 31-case set is generated by `python3 tools/make_live_cases.py` |
| Fresh fixtures with another seed | `python3 tools/make_fixtures.py --seed <n> --out <dir>` |

Live datasets and Concurrency-lab incidents are append-only by design (lab incidents are hidden from the incident list); remove them with `make demo-reset`.

## Testing

Measured on the final commit, run the way CI runs it (Go 1.26.11, race detector, Postgres integration tests). Details in [`docs/FINAL_STATUS_TEMPLATE.md`](docs/FINAL_STATUS_TEMPLATE.md).

| Suite | Result |
|---|---|
| Go: unit · contract · architecture · scenarios | **205 passed, 0 failed** (81 · 75 · 1 · 48), 1 skipped (live Claude test, needs a key) |
| Scenarios on fixtures regenerated with seed 7 | **48 / 48**; organiser checks **119 / 119** on shipped and seed-7 fixtures |
| Playwright end-to-end | **13 / 13** (A–H, RBAC 403, kill switch, SLO recompute, 404, landing) |
| Smoke test through nginx | **28 / 28** |
| Acceptance (A–H against organiser targets) | **51 / 51** |
| Chaos and concurrency drill | **10 / 10** |
| Security | gosec 0 issues · govulncheck 0 reachable vulnerabilities · gitleaks no leaks · trivy 0 vulnerable dependencies, 0 secrets |

```bash
make test                                    # all Go tests (unit, HTTP, architecture, workflow A–H)
make test-race                               # the same with the race detector
make test-integration                        # PostgreSQL concurrency and persistence
tests/qa/run-organizer-checks.sh 7           # organiser fixture checks, shipped and regenerated with seed 7
python3 scripts/smoke_test.py                # 28 end-to-end checks through nginx
python3 scripts/acceptance_cp2.py --report   # scenarios A–H with organiser targets
(cd frontend && npx playwright test)         # UI end-to-end on the preview build
```

**Measured performance** (method in the status sheet):
- SLI recompute: 0.01 ms per scenario.
- 72 h evaluation: 2.6 ms for scenario I.
- API p95: 8.5 ms at 20 concurrent clients on one instance (`GET /api/incidents`, about 4,100 req/s).
- Concurrency lab: about 1,600 incidents/s locally, and a 13.8× speed-up over one worker.

CI (`.github/workflows/`) runs the tests, the Compose two-instance smoke test, gitleaks, golangci-lint (with gosec and depguard) and govulncheck.

## Known limitations

- **Simulated actions.** Remediation runs against a simulated cluster and a simulated Git host. Nothing touches a real cluster or repository (statement §3).
- **R7:** the Collector is opt-in (compose profile `otel`). There are no pull adapters against a live Prometheus, Loki or Tempo.
- **R9:** queries run on the platform's own adapter (PromQL, LogQL and TraceQL subsets over the seed and live datasets).
- **R13: own traces are opt-in and API-only.** Set `OTEL_EXPORTER_OTLP_ENDPOINT` and the API exports a span per request, stage, tool call and LLM call over a small standard-library OTLP/HTTP client. Spans are dropped rather than block a request. The worker does not emit traces.
- **R13: alerts** are evaluated when the SLO report or `/metrics` is read. Each API instance keeps its own transition log in memory. There is no labelled degraded mode for a telemetry-backend outage.
- **Restart test:** it restarts the Go services in-process, not the Docker containers, and needs `TEST_DATABASE_URL`.
- **SLO history:** only the latest SLO configuration is stored as a row. Earlier settings are recoverable from each incident's history.
- **Go toolchain:** use the pinned 1.26.11. On Go 1.27, two tests fail (an ingest validation message and a timing-dependent Concurrency lab assertion).
- **Container user:** the frontend/edge image runs nginx as root (trivy DS-0002).
- **Concurrency lab:** worker goroutines have no `recover()`.
- **Hosted limits:** on the hosted free plan the API has 3 database connections, so the hosted lab reaches about 70 incidents/s.

The full list, with what each test does not cover, is in [`docs/RULES_OF_EVIDENCE.md`](docs/RULES_OF_EVIDENCE.md).

## Repository layout

| Path | Contents |
|---|---|
| `backend/` | Go platform: `cmd/` (api, worker, seed), `internal/core` (domain), `internal/adapters`, `internal/http`, `migrations/`, `test/` |
| `frontend/` | React + Vite + TypeScript console ([README](frontend/README.md)), Playwright tests in `e2e/` |
| `deploy/` | Docker Compose, nginx, OpenTelemetry Collector (`otel/`), Render and Railway configuration |
| `config/` | Platform configuration example and recorded AI answers |
| `docs/` | Architecture, ADRs, API, rules of evidence, QA reports, status, project plan |
| `scripts/` | Smoke test, acceptance report, AI eval, chaos drill |
| `tools/` | Fixture generator and checker, live-case generator, OTLP replay (organiser and team tools) |
| `statement/`, `fixtures/`, `starter/`, `stack/`, `tests/`, `examples/`, `diagrams/` | Organiser material: problem statement, fixtures, starter kit, reference telemetry stack, acceptance cases, figures |
| `postman/` | API collections for the live-data checks |

## Team

**Context_Limit_Exceed**

| Role | Member |
|---|---|
| Team Leader | Syed Muhtasim Alam (Apon) ([muhtasim-apon](https://github.com/muhtasim-apon)) |
| Frontend | Md. Jahidul Islam ([Jahidul183019](https://github.com/Jahidul183019)) |
| AI Integration | Taeen |
| QA | Swarlok Samadder ([Swarlok](https://github.com/Swarlok)) |

## AI tools used

Declared as the rulebook requires (§6.1).

| Tool | Used for |
|---|---|
| Anthropic Claude Haiku 4.5 (`claude-haiku-4-5-20251001`) | In the product: reading proxy logs into a failure mode; live-data cross-check |
| Google Gemini (`gemini-3.5-flash-lite`, backups `gemini-3.5-flash`, `gemini-flash-lite-latest`) | In the product: optional latency hedge; the first valid answer wins |
| Recorded answers and a deterministic rules adapter | In the product: the fallback when no model is available (not AI) |
| Claude Code (Anthropic) | In development: writing and reviewing code, tests and documentation, with team review |

## External dependencies

| Dependency | Use | Required? |
|---|---|---|
| Docker, Docker Compose | Runs the whole stack | Yes |
| PostgreSQL 16, nginx 1.27 | Shared store, load balancer (container images, pinned) | Yes, via Compose |
| Go 1.26.11 toolchain and modules (`backend/go.mod`) | chi, pgx, golang-jwt, prometheus/client_golang, x/time, yaml.v3, Anthropic Go SDK | Yes, pinned |
| Node.js packages (`frontend/package-lock.json`) | React, Vite, Tailwind, shadcn/ui, TanStack Query, Recharts, Motion | Yes, pinned |
| OpenTelemetry Collector contrib 0.111.0 | R7 telemetry pipeline | No: opt-in profile |
| Anthropic API (Claude Haiku 4.5) | Live log reading | No: recorded and rules fallbacks |
| Google Gemini API | Optional hedge | No |
| Render, Vercel, Supabase | Optional hosted deployment | No |

## Data and licences

- **Organiser material:** the problem statement, the fixtures (`fixtures/`), the starter kit, the reference telemetry stack, the fixture tools and the acceptance cases are from the AI Builders Hackathon 2026 organisers (MU CSE Society, powered by Phitron) and are used as supplied.
- **Images:** credits for the landing-page photographs are in [`frontend/public/images/sreemangal/CREDITS.md`](frontend/public/images/sreemangal/CREDITS.md).
- **Third-party software:** the open-source libraries and images listed under [External dependencies](#external-dependencies), each under its own licence. The Gemini key-pool logic is ported from the CivicTrust provider pool (see [`backend/README.md`](backend/README.md)).
- **Code:** the team's code is released under the [MIT License](LICENSE).
