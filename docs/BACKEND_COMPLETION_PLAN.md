# Backend completion plan (Phase 3 → code freeze)

_Written 5 Dec 02:55 BST. Internal feature freeze 06:00, code freeze 08:00. Nothing here is committed by the assistant; members commit under their own identities._

## 1. Where we stand (gap analysis against the statement and the project plan)

| Area | Statement | State before this phase | Gap |
|---|---|---|---|
| R1–R6 chain on A–H | §5–6, §13 | Done: core/workflow, acceptance 51/51 | none |
| R14 learn | §18 | Done: review, calibration, correction reuse | none |
| R15 agent / R16 guardrails | §20 | Done: autonomy, kill switch, takeover, Q/R | per-hour action budget only partially enforced |
| R17 serve | §18 | Done: 2 APIs + nginx + worker, failover drill | none |
| **R8 observe (72 h counters)** | §18 | Not built: only 5-minute request rows | 4 tiers on real windows, counter resets, scrape gap → no-data, latency SLI, per-merchant SLI, low-traffic guard, Occurrences vs Timeslices, OpenSLO export |
| **R9 correlate** | §18 | Bundle per scenario only | evidence by query, trace joins, orphan CLIENT spans, gaps reported |
| **R10 attribute (advanced)** | §18, §21 I–P | Only on A–H | response_flags × reporter classification, 4 change sources, mechanism-first ranking, author / merger / bot / service account |
| **Advanced scenarios I–P** | §21 | Not loaded | I two changes, J delayed effect, K outside Git, L outside mesh, M metastable, N gray failure, O alert storm, P blind spot |
| **R11 Git Saga** | §18, §19 | Declarative sim apply only | revert PR adapter (field-level), saga steps with compensation in reverse |
| **R13 meta** | §18 | Health/ready only | own metrics (per stage, LLM, outbox), own SLO, dead-man's switch |
| R7 OTel Collector | §18 | Not built | Out of scope before freeze; OTLP JSON is ingested by the anti-corruption layer and the gap is stated honestly |
| Tests + docs | §19 | Tests spread over packages | `backend/test/` black-box suites + `backend/test/README.md` test guide and requirement matrix |

## 2. Build order (P0 first; each step: build → `go vet` → `go test` in Docker)

| # | Item | Package / endpoint | Priority |
|---|---|---|---|
| 1 | OTLP + counter anti-corruption layer for `fixtures/advanced` (+ variants) | `adapters/telemetry/otlpfixture` | P0 |
| 2 | Counter maths: increases with reset handling, gaps as no-data, windows | `core/observe` | P0 |
| 3 | R8 evaluator: availability SLI, 4 tiers on real windows, latency SLI, per-merchant SLI, low-traffic guard, occurrences vs timeslices | `core/observe` | P0 |
| 4 | R10 classifier (response_flags × reporter, spans) + mechanism-first ranking over four change sources, ruled-out list, sources searched, gaps; verdicts for I–P | `core/analysis` | P0 |
| 5 | Endpoints: `GET /advanced/scenarios`, `GET /advanced/scenarios/{id}`, `POST /advanced/scenarios/{id}/inject`, `GET /slo/{service}/openslo` | `http/routes_advanced.go` | P0 |
| 6 | R13: `GET /metrics` (Prometheus text) + platform SLO + dead-man's switch on the worker heartbeat | `http/routes_meta.go` | P1 |
| 7 | R11: Saga with compensations + Git revert-PR adapter (field-level, simulated) and `POST /incidents/{id}/revert-pr` | `core/remediation/saga.go`, `adapters/remediation/gitpr` | P1 |
| 8 | Tests in `backend/test/` + `backend/test/README.md` | all | P0 (with every step) |
| 9 | Docs: `docs/API.md`, `api/openapi.yaml`, `docs/STATUS.md` | docs | P1 |

## 3. Expected outcomes on the advanced scenarios (what the tests assert)

| Case | Expected platform behaviour |
|---|---|
| I | UO at the source reporter → client-side pool breaker; the ledger-service pool commit ranked first, the fx-rates commit ruled out (wrong path); discriminator named |
| J | Delayed effect: the pool cut hours before onset is kept by mechanism; the recent notification-service bump ruled out |
| K | No mesh mechanism; flag flip and configmap patch found in the flag and audit sources; every source searched listed |
| L | Genuine 503 at both reporters, no overflow counters → mesh config exonerated, upstream dependency named |
| M | Revert synced, overflow counter back to 0, 503 persists → "cause removed, symptom persists", held load-shedding step |
| N | Availability SLI fine, latency SLI burning → latency incident on the affected route only |
| O | 15+ services alerting within a minute → one incident, one upstream cause |
| P | No spans, history rewritten → calibrated "insufficient evidence" listing what is missing |

## 4. Definition of done
- `go build ./... && go vet ./... && go test ./...` green in `golang:1.26-alpine`.
- Architecture test still passes (core imports no adapter).
- Every new endpoint has a black-box test and is in `docs/API.md`.
- `backend/test/README.md` maps each requirement to its tests and says how to run them.
- Nothing committed or pushed by the assistant.

## Completion status (5 Dec, before code freeze)

| Step | State | Where |
|---|---|---|
| 1. OTLP fixture ACL | done | `internal/adapters/telemetry/otlpfixture` |
| 2. Counter maths (resets, gaps, gauges) | done | `internal/core/advanced/counters.go` |
| 3. R8 evaluator | done | `internal/core/advanced/observe.go` |
| 4. R9/R10 classifier and ranking | done | `internal/core/advanced/analysis.go` |
| 5. Endpoints and SLO export | done | `internal/http/routes_advanced.go`, `core/advanced/export.go` |
| 6. R13 own SLO and dead-man's switch | done | `internal/core/selfobs`, `internal/http/routes_platform.go` |
| 7. R11 Saga, gitpr host, revert-pr | done | `internal/core/saga`, `internal/adapters/remediation/gitpr`, `internal/http/routes_revert.go` |
| 8. Tests and test guide | done | `backend/test/README.md` |
| 9. API docs, OpenAPI, STATUS | done | `docs/API.md`, `api/openapi.yaml`, `docs/STATUS.md` |
| R7 OTel Collector | not built (stated limitation) | — |
