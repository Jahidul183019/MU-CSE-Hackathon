# CHA-BAGAN OPS AI: backend (Go)

Owner: **M1 (Backend & Platform)**. The platform the rest of the team builds on: the incident lifecycle, the append-only history,
idempotent and concurrency-safe writes, the outbox worker, and two stateless API instances behind nginx (R17).

```
browser ──► nginx :8080 ──┬──► api-1 :8001 ──┐
                          └──► api-2 :8002 ──┼──► PostgreSQL 16 (the single coordination point)
                                    worker ──┘    outbox · heartbeat · leader-elected scheduler
```

## Run it (only Docker needed)
```bash
make up            # build + start everything      → http://localhost:8080
make demo-reset    # wipe DB, migrate, seed 4 demo incidents, restart services
make smoke         # 19 end-to-end checks through nginx
make failover-demo # stop api-1, watch api-2 serve every request, restart api-1
make test          # unit + HTTP + architecture tests (Go runs in a container)
make test-integration  # Postgres concurrency tests
make lint-ci       # golangci-lint, the same as CI (depguard hexagonal rule, gosec, …)
```
Windows PowerShell: `.\scripts\dev.ps1 up | demo-reset | smoke | failover-demo | test`.
If module downloads fail with `x509: certificate signed by unknown authority`, see [`certs/README.md`](certs/README.md).

**Demo users** (`GET /api/auth/users`, sign in with `POST /api/auth/login {"user_id": "..."}`):

| user_id | Name | Role | Can |
|---|---|---|---|
| `sre-demo` | Rahim | sre | declare, transition, severity, verify, **close**, reopen, take over, kill switch, config |
| `platform-demo` | Farhana | platform_engineer | everything the SRE can do, plus **approve** |
| `owner-demo` | Karim | service_owner | review attributions, reopen |
| `manager-demo` | Nusrat | eng_manager | read only (budget and incidents) |
| `auto-agent` | Sardar | agent | declare, transition, severity, propose, execute, verify; **never close or approve** |

The server decides (`domain/actor.go` permission matrix). The UI only hides buttons.

## Layout (hexagonal, statement Section 19)
| Path | What | Owner |
|---|---|---|
| `internal/core/domain` | Types: statuses, severities, actors and permissions, error codes, history events, telemetry and action contracts | M1 (frozen) |
| `internal/core/ports` | Interfaces: driven (`MetricsQuery`, `LogQuery`, `TraceQuery`, `ChangeEvents`, `Remediation`, `Reasoning`, `Notification`, `Clock`, `AuditStore`) and driving (`IncidentCommand`) | M1 (frozen) |
| `internal/core/lifecycle` | State pattern: one rule table, `Check(from, to, via, actor, reason)` | M1 |
| `internal/core/incident` | Application service: validation → authorization → state, with history + outbox in one transaction | M1 |
| `internal/core/events` | Observer bus for domain events (`incident.*`) | M1 |
| `internal/core/agent` | AI contracts, guardrails, flag-table rules, the log analyzer (pure Go) | M3 |
| `internal/adapters/reasoning/{claude,recorded,rules}` | Anthropic Claude Haiku, recorded answers (DEMO_MODE), deterministic rules | M3 |
| `internal/adapters/store/postgres` | AuditStore, transactional outbox (`SKIP LOCKED` + lease + backoff), idempotency keys, leases, heartbeat, advisory-lock migrations | M1 |
| `internal/adapters/store/memory` | In-memory AuditStore for unit tests | M1 |
| `internal/http` | chi router, error contract, auth, rate limiting, idempotency, ETag; `routes_detect.go` (M2) and `routes_agent.go` (M3) are owned by those members | M1 / M2 / M3 |
| `internal/worker` | Outbox dispatcher, heartbeat, leader-elected scheduler | M1 |
| `internal/platform` | Config, logging + Prometheus metrics, bootstrap shared by every binary | M1 |
| `cmd/api`, `cmd/worker`, `cmd/seed` | Composition roots. `wire_core.go` (M1), `wire_detect.go` (M2), `wire_agent.go` (M3) | each owner |
| `migrations/` | `0001–0099` M1 · `0100–0199` M2 · `0200–0299` M3 (embedded, applied at startup under an advisory lock) | per range |
| `test/arch` | Fails the build if `internal/core/**` imports anything but the standard library and the core | M1 |

The core imports **only the standard library**. This is enforced twice: by `test/arch` (`go test`) and by depguard (`golangci-lint`).

## Guarantees (and the test that proves each one)
| Guarantee | How | Proof |
|---|---|---|
| Invalid move keeps the state, gets a distinct 409, and the refusal is recorded | lifecycle rule table + `transition_refused` in its own transaction | `incident/service_test.go`, smoke |
| Closure only from VERIFYING with a recovered verification, by a human | `Close` checks the status, the latest verification and `actor.IsHuman()`; `closure_refused` recorded | service test, smoke |
| Reopen keeps the closure; resume keeps the escalation reason | `closures.reopened_at`; the escalation reason is not overwritten | service test, smoke |
| Same request twice = one effect, two records | `Idempotency-Key` → UNIQUE row (reserve / complete / release); replay → 200 + `replayed: true` + `request_replayed` event | `router_test.go`, smoke |
| Two operators at once: one wins | `version` optimistic lock + `SELECT … FOR UPDATE`; the loser gets `CONCURRENT_UPDATE` | `postgres_test.go` (8 racers), smoke (across api-1/api-2) |
| History cannot be rewritten | DB trigger rejects UPDATE/DELETE on `history_events` | `TestHistoryIsAppendOnly` |
| A job runs on one worker at a time | outbox `FOR UPDATE SKIP LOCKED` + lease, exponential backoff, `dead` after max attempts | `TestOutboxClaimedOnceAcrossWorkers` |
| One scheduler across N workers | `leases` row with expiry (leader election) | `TestSingleSchedulerLeader`, `worker_test.go` |
| An instance dies, the service stays up | nginx passive checks + `proxy_next_upstream` (safe for POST because of idempotency keys) | `make failover-demo` |
| A lost DB moves traffic away | `/readyz` → 503 when the store is unreachable (worker and outbox are reported, not critical) | `routes_ops.go` |

## Error contract
Every error is `{"error": CODE, "message": "...", "detail": "what to do", "context": {...}, "request_id": "..."}`.
The full list is in `api/openapi.yaml`. The important ones:

| Code | HTTP | When |
|---|---|---|
| `VALIDATION` | 422 | a field is missing or invalid; `context.field` names it (unknown JSON fields too) |
| `UNAUTHENTICATED` / `FORBIDDEN` | 401 / 403 | not signed in / role lacks the permission; `context.held_by` names who has it |
| `NOT_FOUND` | 404 | unknown incident; never substituted |
| `INVALID_TRANSITION` | 409 | the lifecycle does not allow it; `context.current_status` and `allowed` |
| `VERIFICATION_MISSING` | 409 | closure without a recovered verification |
| `CONCURRENT_UPDATE` | 409 | stale `expected_version` / `If-Match` |
| `IDEMPOTENCY_KEY_REUSED` | 422 | the same key with a different body |
| `RATE_LIMITED` | 429 | per-user token bucket; `Retry-After` |
| `STORE_UNAVAILABLE` | 503 | Postgres unreachable: fail closed |
| `NOT_IMPLEMENTED` | 501 | in the contract, not landed yet; `context.owner` and `eta` |

## For M2 and M3: plugging in without touching M1 files
1. Add your routes in **your** file (`internal/http/routes_detect.go` or `routes_agent.go`). Replace a `s.notYet(...)` with your handler.
   Use `s.mutating(api)` for writes so you get auth, rate limiting and idempotency for free. Use `s.fail(w, r, err)` with a `*domain.Error`.
2. Put dependencies in your `DetectDeps` / `AgentDeps` struct, and build them in `cmd/api/wire_detect.go` / `wire_agent.go`.
3. Background work: register subscribers or scheduled jobs in `cmd/worker/wire_detect.go` / `wire_agent.go`
   (`bus.Subscribe("incident.detected", …)`, `sched.Register(worker.Job{…})`).
4. Schema: add `migrations/01xx_*.sql` (M2) or `02xx_*.sql` (M3). Migrations apply automatically on startup.
5. Move incidents only through `IncidentCommand` (`app.Incidents`), so history, versioning and the outbox stay correct.

## AI: proxy logs -> failure mode (M3, live at Checkpoint 1)
`POST /api/ai/log-reading` (signed in, `Idempotency-Key`) takes log records in the fixture format and returns the mesh
failure mode, evidence and counter-evidence IDs, a rationale, unknowns, and the full guardrail trail. `GET /api/ai/status`
shows the mode (`live` | `demo` | `rules_only`), model and breaker state, never the key.

```
records ─► input guard (injection flagged) ─► Claude Haiku (Anthropic Messages API, JSON-schema output)
        ─► output guard (schema, evidence IDs exist, no self-authorization, no confidence %) ─► one repair if rejected
        ─► else recorded real answers (DEMO_MODE) ─► else Envoy flag-table rules
        ─► cross-check vs flag table: disagreement or insufficient evidence = needs_review
```
- Measured: live p50 about 1.4 s, p95 about 2.3 s; cache hit about 20 ms; DEMO_MODE about 13 ms. See [`docs/AI_EVAL.md`](../docs/AI_EVAL.md).
- `make ai-eval` (13 cases + latency report), `make ai-record` (refresh DEMO_MODE answers), `make test-ai-live`.
- Keys: `CLAUDE_API_KEY` and `GEMINI_API_KEYS` (comma-separated) in `.env` (gitignored), read by the API containers only. The browser never sees them.
- Latency hedge: Claude starts at once; the Gemini key pool joins after `AI_HEDGE_MS` (3000) or as soon as Claude fails, and the first valid answer wins. Inside the pool, keys rotate round-robin; a rate-limited or rejected key rests (provider's retry time, 6 h for an invalid key) and the next key is tried; a busy or slow model rests 2 min and the next model in `GEMINI_MODELS` starts (staggered by `GEMINI_HEDGE_MS`). Ported from the CivicTrust provider pool. `/api/ai/status` shows `live` (Claude) and `backup` (Gemini: key count, resting keys by index, answers per model; never a key).

## Configuration
`config/platform.example.yaml` (committed). Copy it to `config/platform.yaml` (gitignored) to override.
The environment wins over the file: `DATABASE_URL`, `INSTANCE_ID`, `HTTP_ADDR`, `AUTH_TOKEN_SECRET`, `LOG_LEVEL`, `APP_VERSION`, `WORKER_METRICS_ADDR`,
`CLAUDE_API_MODEL`, `CLAUDE_API_EFFORT`, `CLAUDE_API_KEY`, `GEMINI_API_KEYS`, `GEMINI_MODELS`, `GEMINI_HEDGE_MS`, `AI_HEDGE_MS`, `LLM_TIMEOUT_S`, `LLM_BUDGET_S`, `DEMO_MODE`, `AI_RECORDINGS_FILE`.
See `/.env.example`.

## Credits
Anthropic Claude Haiku (`claude-haiku-4-5-20251001`) for AI job 1 ·
chi (MIT) · pgx (MIT) · prometheus/client_golang (Apache-2.0) · golang-jwt (MIT) · golang.org/x/time (BSD-3) · yaml.v3 (MIT/Apache-2.0) ·
PostgreSQL · nginx · Docker images `golang`, `alpine`, `postgres`, `nginx`, `golangci-lint`.
