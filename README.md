# CHA-BAGAN OPS AI

**An agentic AI incident commander for a service mesh.** Team **Context_Limit_Exceed**, AI Builders Hackathon 2026 Grand Finale (MU CSE Fest 2026, powered by Phitron). Track: Agentic AI & Autonomous Systems, FinTech domain.

The platform decides whether an SLO is really burning, attributes the failure to one configuration object, field and commit, proposes a safe recovery from an ordered ladder, and refuses to act when a human or a second controller already owns the outcome. A bounded AI agent does the reading and proposing. Code-enforced guardrails and named humans decide what runs.

```
Collect → Observe → Correlate → Attribute → Decide → Remediate → Verify → Learn
```

Kolapata Pay and every person, service and record in this repository are fictional (statement §3).

---

## Contents

1. [Quick start](#quick-start)
2. [Demo roles](#demo-roles)
3. [Demo walkthrough](#demo-walkthrough)
4. [Configuration](#configuration)
5. [Reset and seed data](#reset-and-seed-data)
6. [Architecture](#architecture)
7. [AI approach](#ai-approach)
8. [Requirements coverage](#requirements-coverage)
9. [Testing](#testing)
10. [Repository layout](#repository-layout)
11. [External dependencies](#external-dependencies)
12. [Known limitations](#known-limitations)
13. [Attribution and licence](#attribution-and-licence)

---

## Quick start

**Prerequisites:** Docker with Compose, GNU Make, Node.js 20+ (for the web console), Python 3.10+ (for the scripts). No paid service is required: without an API key the AI runs on recorded answers and deterministic rules.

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

**Hosted deployment (optional):** the API runs on Render (`https://chabagan-api.onrender.com`) and the console on Vercel (`https://cha-bagan-ops-ai-teal.vercel.app`). The local stack above is the reference for judging.

---

## Demo roles

Seeded demo accounts, as the statement allows (§2, production identity is out of scope). Sign in from the console's user menu, or with `POST /api/auth/login {"user_id": "..."}`. Permissions are enforced on the server (`backend/internal/core/domain/actor.go`); the UI only hides buttons.

| user_id | Name | Role | Can |
|---|---|---|---|
| `sre-demo` | Rahim | SRE on call | Declare, transition, change severity, verify, **close**, reopen, take over, kill switch, configure SLOs |
| `platform-demo` | Farhana | Platform engineer | Everything the SRE can do, plus **approve** plans and merge revert PRs |
| `owner-demo` | Karim | Service owner | Review attributions, reopen |
| `manager-demo` | Nusrat | Engineering manager | Read only: error budget and incidents |
| `auto-agent` | Sardar | AI agent | Declare, propose, execute within guardrails; **never approves or closes** |

---

## Demo walkthrough

| Step | Where | What a judge sees |
|---|---|---|
| 1. Observe | **Scenario Lab**, inject A | User-visible SLI at the edge (4,260 / 30,000), each exclusion with its count and the rate without it, burn 142× on the 1 h + 5 min windows, SEV-1 |
| 2. Exclusions | Inject B and C | B: the canary carries the failures, user-visible burn 0.7×, no page. C: rate-limited requests excluded and counted |
| 3. Attribute | Incident → Attribution | `DestinationRule/ledger-service`, the pool field, old → new value, commit, author; metric, log and span links open the raw records; ruled-out alternatives |
| 4. Decide | Plan | Ordered ladder (retry → refresh → circuit-break → roll back → escalate), each action classified (idempotency, reversibility, blast radius) and checked by the 10-guard safety chain |
| 5. Refuse | Agent executes F or G | F: held for the human who changed it minutes ago. G: refused and escalated because a self-healing GitOps controller owns the object |
| 6. Remediate | Approve as `platform-demo`, execute twice | One effect, the second call returns the original outcome (`replayed: true`), both recorded |
| 7. Verify and close | Verification → Closure | Closure refused until the indicator has recovered; the closure records the error budget consumed |
| 8. Part II | **Advanced analysis**, **Live data** | Scenarios I–Q on 72 h counters; upload real-format telemetry and compare it with the seed prediction (MATCH 17/17); LLM cross-check |
| 9. Safety | Kill switch, autonomy level | The same action held at L2 and executed at L3; the kill switch stops an approved action |
| 10. Self-observation | **Platform health** | The platform's own SLO, dead-man's switch and the four alerts (`GET /api/platform/slo`) |

---

## Configuration

All settings live outside the code. Copy the committed examples and edit the copies; the copies are gitignored.

| File | Purpose |
|---|---|
| `.env.example` → `.env` | Secrets and switches: `POSTGRES_PASSWORD`, `AUTH_TOKEN_SECRET`, `CLAUDE_API_KEY`, `CLAUDE_API_MODEL`, `GEMINI_API_KEYS`, `GEMINI_MODELS`, `DEMO_MODE`, `CORS_ALLOWED_ORIGINS`. Every value is a placeholder |
| `config/platform.example.yaml` → `config/platform.yaml` | Instances, worker leases, rate limits, AI budgets. Environment variables override the file |
| SLO configuration | Objective, window, ladder and exclusion rules per service, stored in PostgreSQL and edited from **SLO and policy** (`PUT /api/slo/{service}`). Changing 99.9% to 99% recomputes burn and tiers from the stored data without re-ingesting |
| `frontend` `VITE_API_MODE` | `auto` (default), `live` (Go API) or `preview` (in-browser adapter over the fixtures, no backend) |

**AI modes:**
- `DEMO_MODE=true`, or no key set: recorded real answers, then the deterministic rules adapter. No network calls.
- With `CLAUDE_API_KEY`: Claude answers first.
- With `GEMINI_API_KEYS` as well: Gemini joins as a hedge.

`GET /api/ai/status` shows which adapter is active and never shows a key.

---

## Reset and seed data

| Data | How to load or reset it |
|---|---|
| Demo incidents | `make demo-reset` (wipe, migrate, seed, restart) or `make seed` (only when empty) |
| Scenarios A–H | Built in from `fixtures/corrected/`; inject from Scenario Lab or `POST /api/scenarios/{A-H}/inject` |
| Scenarios I–Q and variants | `fixtures/advanced/`; Advanced analysis page or `POST /api/advanced/scenarios/{id}/inject` |
| Live data examples | `backend/testdata/live-upload/` (8 one-file cases with their expected result); the full 31-case set is generated by `python3 tools/make_live_cases.py` |
| Fresh fixtures with another seed | `python3 tools/make_fixtures.py --seed <n> --out <dir>` |

Live-data datasets are append-only by design, so remove test uploads with `make demo-reset`.

---

## Architecture

Hexagonal (ports and adapters), in Go, as statement §19 requires. The domain core (`backend/internal/core/**`) imports only the standard library and other core packages. `backend/test/arch` fails the build on any violation.

```
browser ──► nginx :8080 ──┬──► api-1 ──┐
                          └──► api-2 ──┼──► PostgreSQL 16: incidents, append-only history, idempotency keys,
                               worker ─┘    transactional outbox, leases, SLO configs, live datasets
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
| Self-observation (R13) | `core/selfobs`: own SLO, dead-man's switch, four alerts (`indicator_burn`, `platform_burn`, `worker_stall`, `selfheal_revert`); `adapters/tracing`: own OTLP traces (a span per request, stage, tool call and LLM call), opt-in with `OTEL_EXPORTER_OTLP_ENDPOINT` |
| Adapters | `adapters/reasoning/{claude,gemini,hedge,recorded,rules,fault,swap}`, `adapters/store/{postgres,memory}`, `adapters/remediation/{simcluster,gitpr}`, `adapters/telemetry/{fixture,query,otlpfixture,ingest}` |

More detail:
- [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md), including the C4 context and container diagrams (§9.1);
- [`docs/adr/`](docs/adr/), five ADRs: GitOps-safe remediation, guardrails in code, composition root, shared store, hybrid attribution;
- [`docs/API.md`](docs/API.md) and [`api/openapi.yaml`](api/openapi.yaml).

---

## AI approach

| Task | Input | Output | Who decides |
|---|---|---|---|
| Read unstructured proxy logs | Log lines as untrusted, delimited text | A failure mode (pool overflow, ejection, timeout, upstream error, rate limit) with cited log IDs | The model reads; the result is cross-checked against the Envoy response-flag table, and a disagreement goes to a human |
| Attribute the cause | The AI reading plus metrics, spans and change events | Object, field, old → new value, commit, evidence links | Code corroborates by mechanism (log + overflow metric + CLIENT span + a pool **decrease**), or declines and names what is missing |
| Post-incident review | The incident history | A drafted review | Generated from the event stream; a human closes the incident |

**Models:**
- Anthropic **Claude Haiku 4.5** (`claude-haiku-4-5-20251001`).
- Optionally **Google Gemini** as a latency hedge; the first valid answer wins.
- When neither is available: recorded answers, then deterministic rules. The UI labels which one decided.

**Guardrails are code, outside the model** ([ADR 0002](docs/adr/0002-guardrails-in-code.md)):
- **Input:** prompt-injection text is flagged and never obeyed.
- **Output:** answers must match the JSON schema, cite only evidence IDs that exist, and carry no invented probabilities. A rejected answer gets one repair attempt.
- **Policy:** the model can never approve, execute or raise the autonomy level.
- **Budget:** limits on steps and actions, with detection of repeated actions.

Scenarios Q (prompt injection) and R (faulty model output from `fixtures/agentic/llm-faults.json`) exercise these guardrails.

**Observed limitation:** when every AI adapter is unavailable, the log reading returns `AI_UNAVAILABLE` with the input preserved, and an attribution request moves the incident to `NEEDS_REVIEW` (manual review) with the reason recorded. A read-only preview leaves it unchanged. Measured accuracy and latency are in [`docs/AI_EVAL.md`](docs/AI_EVAL.md).

---

## Requirements coverage

| Requirement | Status | Evidence |
|---|---|---|
| R1–R6 (Part I) and scenarios A–H | Implemented | `backend/test/workflow`, `scripts/acceptance_cp2.py` (51/51), `scripts/smoke_test.py` (28/28), Playwright (13/13) |
| Section 13 additional checks | Implemented | `backend/test/workflow/part1_checks_test.go`, `backend/test/persistence/restart_test.go` |
| R8 Observe, R10 Attribute, R11 Saga, R12 Verify | Implemented | `backend/test/advanced`, `test/core/{advanced,saga}`; matrix in [`backend/test/README.md`](backend/test/README.md) |
| R13 Self-observation | Mostly | Own SLO, metrics, logs, dead-man's switch and the four §14B alerts with firing and clearing transitions. Own traces over OTLP/HTTP: a span per API request, per stage (collect, observe, correlate, attribute, decide, approval, remediate, verify, learn), per tool call and per LLM call, opt-in with `OTEL_EXPORTER_OTLP_ENDPOINT`. Not yet: a labelled degraded mode for a telemetry backend outage (needs R7/R9) |
| R14 Learn | Implemented | Calibration, post-incident review, reused operator corrections |
| R15 Agent, R16 Guardrails | Implemented | Autonomy L0–L3, kill switch, recorded trajectories; an approval request that times out escalates and never auto-approves (`APPROVAL_TIMEOUT`, default 10m); scenarios Q and R |
| R17 Two instances behind a load balancer | Implemented | `make failover-demo`, `make chaos` ([`docs/CHAOS_DRILL.md`](docs/CHAOS_DRILL.md)) |
| R7 OpenTelemetry Collector | **Not built** | Telemetry is read from fixtures and the live-data ingest API |
| R9 Evidence by query | Partly | `GET /api/advanced/scenarios/{id}/query?lang=promql\|logql\|traceql\|changes&q=...` answers PromQL, LogQL and TraceQL subsets through the four telemetry ports (`adapters/telemetry/query`) over seed and live datasets. No live Prometheus, Loki or Tempo backend |
| Live data (real-format input) | Implemented | `POST /api/ingest/...`; [`docs/LIVE_DATA.md`](docs/LIVE_DATA.md) |

Every claim is labelled implemented, simulated, measured or not tested in [`docs/RULES_OF_EVIDENCE.md`](docs/RULES_OF_EVIDENCE.md).

---

## Testing

```bash
make test                                    # all Go tests (unit, HTTP, architecture, workflow A–H)
make test-race                               # the same with the race detector
make test-integration                        # PostgreSQL concurrency and persistence
python3 scripts/smoke_test.py                # 28 end-to-end checks through nginx
python3 scripts/acceptance_cp2.py --report   # scenarios A–H with organiser targets
```

The full list of commands is in [`docs/qa/TESTING_COMMANDS.md`](docs/qa/TESTING_COMMANDS.md). Highlights:
- the architecture test that enforces the hexagon;
- unit tests for the safety guards and AI guardrails;
- telemetry-port and evidence-by-query tests;
- replay tests that rebuild incidents from their history;
- one-wins concurrency tests on PostgreSQL;
- the restart persistence test.

CI (`.github/workflows/`) runs tests, Compose, gitleaks, golangci-lint and govulncheck.

---

## Repository layout

| Path | Contents |
|---|---|
| `backend/` | Go platform: `cmd/` (api, worker, seed), `internal/core` (domain), `internal/adapters`, `internal/http`, `migrations/`, `test/` |
| `frontend/` | React + Vite + TypeScript console ([README](frontend/README.md)) |
| `deploy/` | Docker Compose, nginx, Render and Railway configuration |
| `config/` | Platform configuration example and recorded AI answers |
| `docs/` | Architecture, ADRs, API, rules of evidence, QA reports, status |
| `scripts/` | Smoke test, acceptance report, AI eval, chaos drill |
| `tools/` | Fixture generator and checker, live-case generator, OTLP replay (organiser and team tools) |
| `statement/`, `fixtures/`, `starter/`, `stack/`, `tests/`, `examples/`, `diagrams/` | Organiser material: problem statement, fixtures, starter kit, reference telemetry stack, acceptance cases, figures |
| `postman/` | API collection for the live-data checks |

---

## External dependencies

| Dependency | Use | Required? |
|---|---|---|
| Docker, Docker Compose | Runs the whole stack | Yes |
| PostgreSQL 16, nginx 1.27 | Shared store, load balancer (container images, pinned) | Yes, via Compose |
| Go 1.26.11 toolchain and modules (`backend/go.mod`) | chi, pgx, golang-jwt, prometheus/client_golang, x/time, yaml.v3, Anthropic Go SDK | Yes, pinned |
| Node.js packages (`frontend/package-lock.json`) | React, Vite, Tailwind, shadcn/ui, TanStack Query, Recharts | Yes, pinned |
| Anthropic API (Claude Haiku 4.5) | Live log reading | No: recorded and rules fallbacks |
| Google Gemini API | Optional hedge | No |
| Render, Vercel, Supabase | Optional hosted deployment | No |

---

## Known limitations

- **R7 is not built.** There is no OpenTelemetry Collector pipeline. Telemetry comes from the organiser fixtures and the live-data ingest API.
- **R9 queries run on the platform's own adapter,** not against live Prometheus, Loki or Tempo: the `query` adapter answers PromQL, LogQL and TraceQL subsets over the seed and live datasets.
- **Own traces (R13) are opt-in and API-only.** Set `OTEL_EXPORTER_OTLP_ENDPOINT` (for example `http://localhost:4318`, the Collector in `stack/`) and the API exports a span per request, stage, tool call and LLM call. The exporter is a small standard-library OTLP/HTTP JSON client (no OpenTelemetry SDK dependency); it drops spans rather than block a request when the Collector is down. The worker does not emit traces, and spans are not yet linked from the audit history.
- **R13 alerts** are evaluated when the SLO report or `/metrics` is read, and each API instance keeps its own transition log in memory. `platform_burn` watches the platform's own API availability; `indicator_burn` watches the monitored services' indicator as recorded at detection.
- **Remediation is simulated.** It runs against a simulated cluster and a simulated Git host. Nothing touches a real cluster or repository, as the statement asks (§3).
- **The restart test restarts the Go services in-process,** not the Docker containers. It needs `TEST_DATABASE_URL`.
- **SLO history:** only the latest SLO configuration is stored as a row. Earlier settings are recoverable from each incident's history.
- **No load test or latency benchmark** was run; the statement doesn't require one (§16).

The full list, with what each test does not cover, is in [`docs/RULES_OF_EVIDENCE.md`](docs/RULES_OF_EVIDENCE.md).

---

## Attribution and licence

- **Organiser material:** the problem statement, the fixtures (`fixtures/`), the starter kit, the reference telemetry stack, the fixture tools and the acceptance cases are from the AI Builders Hackathon 2026 organisers (MU CSE Society, powered by Phitron) and are used as supplied.
- **Third-party software:** the open-source libraries and images listed under [External dependencies](#external-dependencies), each under its own licence. The Gemini key-pool logic is ported from the CivicTrust provider pool (see [`backend/README.md`](backend/README.md)).
- **AI assistance:** AI coding assistants were used during development, as the rulebook allows (§6.1). The AI features inside the application are described under [AI approach](#ai-approach).
- **Licence:** the team's code is released under the [MIT License](LICENSE).
