# Software Requirements Specification: CHA-BAGAN OPS AI

> Generated from `prompts/FINAL_PLAN.md` (the approved master plan). Edit the master plan first, then regenerate this file.

## 5. Introduction & overall description
- **Purpose:** specify CHA-BAGAN OPS AI, a platform that observes, correlates, attributes, decides, remediates, verifies and learns from service-mesh incidents, under human control.
- **Scope:** fictional Kolapata Pay (8 services in scope, edge path `gateway-edge → payments-api → {ledger, kyc, fx-rates-service}`).
  Telemetry comes from organizer fixtures (A–H 5-minute windows; I–Q 72 h of 1-minute counters plus OTLP traces/logs plus 4 change sources; R = faulty model outputs).
  Config changes are simulated: "a rollback records a demo action; it does not touch a real cluster".
- **Users:**
  - SRE on-call: one screen showing what is burning, what is broken, what to do, and what is already handled.
  - Platform engineer: the exact object, field and value to change, plus proof it won't fight the controller. This role approves.
  - Service owner: accepts or rejects an attribution against their service.
  - Engineering manager: budget remaining and which incidents consume it.
  - Users are seeded demo accounts with a role switcher. No production identity system.
- **Constraints:** English UI (Bangla optional); local run accepted; no paid or organizer API required; a required hexagonal architecture plus 10 patterns (§10); guardrails in code.
- **Assumptions:** corrected readings; `assume_held` for 5-minute fixtures (stated); Meta LLM API is OpenAI-compatible (confirm the base URL and model by H3); Docker Desktop on the demo laptop.

## 6. Functional requirements (by stage of the 8-stage chain)
Each stage has **input → processing → output → early exit**, and every decision writes a history event.

### 6.1 COLLECT (R7): getting the data in
- FR-C1: Ingest fixtures (compact and verbose; Part I, corrected and advanced) into Postgres as an **ingest run**. Derive `REQ-#####` IDs and normalise timestamps to UTC.
- FR-C2: The **Scenario Lab** replays any scenario or variant, with any seed, as an "injected fault". **Loading is not detecting:** detection runs separately.
- FR-C3: Unknown services, objects or paths are kept and flagged `unknown`, and the record goes to manual review. Nothing is silently mapped to a valid ID.
- FR-C4 (P2): an OTLP path through the real OpenTelemetry Collector (`stack/`). A collector outage is shown as **labelled degraded mode**, without double counting.

### 6.2 OBSERVE (R1, R8): the anomaly detection of §4
- FR-O1: Edge SLI per edge-path service, with the 3 exclusions as **configurable Specification rules**. For each rule: count removed, SLI without it, and a plain label
  ("removed 4,242 requests: is_canary=true").
- FR-O2: A retried attempt is never counted as an extra request. A request that failed and was retried counts **once** as a failure.
- FR-O3: Error budget (consumed and remaining), burn per tier (long and short window named), a single-window rate shown beside it, and the thresholds applied.
- FR-O4: Editing the objective, window, ladder or exclusions **recomputes from stored data**, with no re-ingest. Writes `indicator_computed`.
- FR-O5: A second, independent path from `metric_series` / counters. Both paths are shown, and a mismatch is labelled.
- FR-O6 (R8): 72 h counters: all 4 tiers on real windows, counter resets, scrape gap → no-data alert, latency SLI, per-merchant SLI, low-traffic guard,
  occurrences vs timeslices budgeting, and an OpenSLO / Prometheus-rule export.
- FR-O7: **Rate limiter vs latency.** Report the **shed rate** (429/RL) separately. Exclude shed requests from **both** the availability SLI and the latency
  percentiles, because fast rejections make p99 look better than it is. Explanation in §6.4.

### 6.3 CORRELATE (R9): find the evidence by query
- FR-K1: The core asks the **query ports** (MetricsQuery, LogQuery, TraceQuery). The fixture adapter implements a small filter language; live adapters use real PromQL, LogQL and TraceQL.
- FR-K2: Join by `trace_id`, `x-request-id`, exemplars and normalised labels (`http.status_code` ≡ `http.response.status_code`, handled by the Anti-Corruption Layer).
  A **failed join is reported as a gap** ("no SERVER span from ledger-service"), and orphan CLIENT spans are used as evidence.
- FR-K3: **Our own query rate limiter** (bounded amplification) on every telemetry adapter:
  - a token bucket per backend (default 5 queries/s);
  - at most 50 queries per incident;
  - a 30 s result cache;
  - the platform's request rate against the monitored system is shown on the dashboard.
- Example queries, to be shown in the UI as "how we found this":
  - **Mesh rate-limiter shedding (LogQL):** `sum(count_over_time({service="gateway-edge"} | json | response_code="429" | response_flags="RL" [5m]))`
  - **Header check (LogQL):** `{service=~".+"} |= "x-envoy-ratelimited"`
  - **Shed rate (PromQL):** `sum(increase(istio_requests_total{reporter="source",response_code="429"}[5m])) / sum(increase(istio_requests_total{reporter="source"}[5m]))`
  - **Pool overflow (PromQL):** `sum(increase(istio_requests_total{reporter="source",response_flags="UO",destination_service="ledger-service"}[5m]))`
  - **Rejected calls (TraceQL):** `{ kind = client && span.http.response.status_code = 503 && span.response_flags = "UO" }`

### 6.4 ATTRIBUTE (R2, R10): name the object, field and change, or decline
- FR-A1, **candidate generation (rules):**
  - Take change events from **4 sources** (git, gitops, k8s_audit, feature_flag) inside a lookback window.
  - Keep only objects on the **resolved dependency path** of the failing route. Resolve through the service directory, the DestinationRule host and the
    upstream-cluster label `outbound|8080||ledger-service…`. **Never by name similarity.**
- FR-A2, **503 classification by `response_flags × reporter`:**

| Flag | Seen at reporter=source (caller) | Seen at reporter=destination (callee) | Meaning | Reading |
|---|---|---|---|---|
| **UO** | 503 | request never arrives | pool/pending overflow, the caller's sidecar refused the call | **call REJECTED** (config limit) |
| **UH** | 503 | — | no healthy upstream (all hosts ejected by outlier detection) | callee unhealthy (outlier-full) |
| **UF** | 503 | — | connect failure | callee down or network problem, **call CRASHED** side |
| **UT** | 504 | — | deadline exceeded | timeout config / latency |
| **URX** | 503 | — | retries or connect attempts exhausted | retry policy plus an underlying failure |
| **-** | 503 | **503 too** | the callee app really returned 503 | **genuine upstream error** (L: database pool), mesh exonerated |
| **RL** | **429** + `x-envoy-ratelimited` | — | mesh local rate limiter shed it | **not an app failure**: exclude and report the shed rate |

- FR-A3, **pool overflow vs the general 503 view:**
  - A pool collapse shows `upstream_cx_overflow` (an early warning that only queues) and then `upstream_rq_pending_overflow` (which counts the 503s,
    because the same commit lowered `http1MaxPendingRequests` 1024→10). Errata #2.
  - The callee's own metrics look healthy (8/8 ready, p99 41 ms, logs show 200s).
  - The mapping from field to counter is a table: `maxConnections`→`cx_overflow`, `http1MaxPendingRequests`→`rq_pending_overflow`,
    `http2MaxRequests`→`rq_active_overflow` (http2 variant), `outlierDetection.*`→`outlier_detection_ejections_active`.
  - **Max-connections facts:** the pool limit is a **client-side breaker in each caller pod's sidecar** (errata #7). So scaling the caller 6→12 *should* reduce
    errors, unless the limit sits at a **shared ambient waypoint** (ambient-waypoint variant). The platform explains which case applies.
- FR-A4, **AI reading** (the 4 load-bearing places, §11): log → failure mode; diff + commit → intent; trace → owner; operator narrative with unknowns.
- FR-A5, **ranking:** mechanism match first, then evidence coverage, then time proximity.
  - I: two changes ranked, with the discriminator named.
  - J: an old limit that binds at peak beats an innocent commit from 5 minutes ago, and the recent commit is explicitly ruled out.
  - K: the cause is found in the feature flag or audit log, and every source searched is listed.
- FR-A6, **output:**
  - object, field, previous value, current value, change event;
  - at least one metric, one log and one span evidence ID, each clickable to the raw record;
  - at least one ruled-out alternative, with its reason.
- FR-A7, **decline:**
  - NEEDS_REVIEW + UNATTRIBUTED;
  - a list of **what is missing** (P: traces sampled out, history rewritten, scrape gap) and **one specific question** for the operator;
  - "correlated with" is never presented as a cause.
- FR-A8: the operator can **confirm, correct or reject**; a correction is stored (before/after) for Learn. Processing state (what the pipeline did) is kept separate from decision state (what a human decided).

### 6.5 DECIDE (R3, R4): how bad, and what is safe
- FR-D1, **blast radius:** affected services, routes and journeys, with the user-visible count and rate.
  - Internal and user-visible error rates are shown side by side, plus the retry amplification and the counters it came from
    (D corrected: failed-attempt rate 11.1%, 3 attempts per failed request, load amplification 1.08×).
  - Never widen the set to services that merely share a namespace or team.
- FR-D2, **severity policy:** as in §4 step 3. Each severity change records a reason.
- FR-D3, **recovery ladder,** least to most invasive:
  retry_with_backoff → refresh → circuit_break (single route) → fall_back → roll_back (field-level Git revert) → quarantine → escalate.
  "Restart the service that looks broken" is never the first step.
- FR-D4: every action carries an **idempotency class**, a **reversibility assessment**, a **blast radius**, a ladder level, a required autonomy level and a reason.
- FR-D5, **safety chain** (Chain of Responsibility, in this order):
  1. human-recency (30 min);
  2. emergency record (`^EMERGENCY-` or change record);
  3. self-heal ownership;
  4. sync window;
  5. idempotency;
  6. blast radius;
  7. autonomy level;
  8. approval.

  Each guard returns PASS / HOLD (needs approval) / REFUSE (escalate) with the **guard name, the reason and the evidence**
  (principal, change age, controller name). A new guard can be added without changing the others.

#### Idempotent vs non-idempotent handling
| Action | Class | Reversible | Default autonomy | How we keep it safe |
|---|---|---|---|---|
| retry with backoff (idempotent requests only) | idempotent | yes | L3 auto | capped attempts, jitter |
| refresh / re-sync | idempotent | yes | L3 | — |
| circuit-break one route | idempotent (sets a state) | yes | L3 | single route only |
| fall back route | idempotent | yes | L2 | approval |
| roll back a field via Git PR (`maxConnections` set to 200) | idempotent **because it is written as "set value"**, never "revert commit" | yes | L1 suggest / L2 | Git PR, human merge |
| scale replicas | non-idempotent if written as "+6", so we write "**set** replicas=12" | yes | L2 | approval |
| restart / rollout restart pod | **non-idempotent** | partly | L2 | approval, held with reason |
| quarantine pod | non-idempotent | yes | L2 | approval |
| delete namespace, revoke credential | **irreversible** | no | **never** (not in the tool allowlist) | refused by the tool guard |

- **Design rule:** convert every action into a **declarative "set desired state"** form. Applying it twice then changes the world once.
- **Idempotency key** = `sha256(incident|action|target|field|to_value)`. Stored with a **UNIQUE** constraint in Postgres, so it holds across both API instances.
- **Replay:** returns **200 with the original outcome** plus `replayed:true`, writes an `action_replayed` event, and applies **no** second side effect.
- **Validation order** (statement §12): fields → identifiers → **idempotency** → authorisation and approval → state preconditions.

### 6.6 REMEDIATE (R5, R11): act once, through Git, as a Saga
- FR-R1: Execution never runs inside the HTTP handler. Approve → an **outbox** row is written in the same DB transaction → the worker claims it (`SELECT … FOR UPDATE SKIP LOCKED`) → it executes the Command.
- FR-R2, **Git commit handling (R11):**
  - **Read history** from all 4 sources. For each change record:
    - **author vs merged_by vs bot vs service account**, signed or unsigned, squash;
    - **committed_at, merged_at and synced_at as separate times** (errata #10);
    - message, `is_emergency`, change record ID (CHG-2207).
  - "hotfix" in a message is a **hint, not a fact**: the AI weighs it and says which reading it took.
  - **Find changes outside Git:** a `kubectl edit` that appears only in the k8s audit log (authorship-ambiguity), and feature-flag flips (K).
  - **Human-recency clock:** uses the time the change became **live** (the later of commit, merge and sync), so it errs on the safe side.
  - **Write through Git:** open a **revert PR as a field-level patch** on a real local Git repo `sim/infra-mesh` (go-git) with branch `ops-ai/INC-…`.
    We never run `git revert` on the whole commit, because that could also undo a **later EMERGENCY- commit** on the same object (gitops-revert-conflict).
    Never force-push.
  - **Saga steps:** safety chain → open PR → human approval + simulated CI → merge → **GitOps sim sync confirmed** → verify.
    Each step has a **compensation** (close PR, revert merge, re-apply the previous revision), run in reverse on failure.
- FR-R3: Every execution records action, actor, time, justifying evidence, before/after values and outcome. History is append-only.
- FR-R4: **Never auto-revert** a human change from the last 30 minutes or an emergency change (409 `RECENT_HUMAN_CHANGE`, naming the human and the change time).
- FR-R5, **Stopping oscillations** (controller fights and retry loops):
  1. **Prevent:** never apply out of band to an object owned by a self-heal controller; always go through Git. If a **deny sync window** is active, don't refuse (gitops-sync-window, avoiding a false positive).
  2. **Predict:** the Flux-style 10-minute interval will silently revert an out-of-band fix (gitops-flux-slow). Shown in the Pre-Flight Twin (§18).
  3. **Detect:** flap detector. The same field toggles 2 or more times within N minutes, or the SLI alternates (~0.7% ↔ 14% with growing back-off) → stop and escalate, with evidence of both controllers.
  4. **Damp:**
     - **hysteresis**: an alert clears only when the short window is under the threshold for a hold period;
     - verification needs a hold period;
     - **identical-plan limit 2**;
     - **max 3 actions per hour** across the platform;
     - exponential back-off;
     - a remediation circuit breaker;
     - after one failed verification → escalate (H), never loop.
  5. **Metastable retry storm (M):** the cause has been removed but the symptom persists → propose a **held load-shedding step** (approval), not another revert.

### 6.7 VERIFY (R6, R12): prove it, then a human closes
- FR-V1: The world simulator produces post-action telemetry. The verifier uses the **same detection engine** and records two separate facts:
  **cause removed** (config restored and the mechanism counter stopped) and **symptom resolved** (SLI back under target for the hold period).
- FR-V2: Not recovered → back to PLANNING with a reason. H (the prior revision is also broken, the service is fully down) → **escalate with the full evidence bundle, no infinite retry**.
- FR-V3: **Closure is a human act.** It is allowed only from VERIFYING with a verification recorded, and it records recovery and **error budget consumed**.
  A closure attempt without verification gets 409 `VERIFICATION_MISSING`, and the refusal itself is recorded.
- FR-V4: Reopen → ATTRIBUTING, with the original closure preserved. A recurrence after closure creates a new incident linked to the old one.
- FR-V5: Our own status and history stay readable while the monitored service is down. The API and DB never depend on the simulated mesh.

### 6.8 LEARN (R14)
- FR-L1: A calibration page, labelled *measured* with the seed and commit: attribution precision, correct-abstention rate, evidence-path validity, and **Twin prediction vs actual**.
- FR-L2: A post-incident review generated by the LLM from the event stream, exportable as Markdown.
- FR-L3: **Corrections are reused:** a correction is stored as a (pattern → corrected answer) rule and used as a few-shot example. Demo: correct one attribution,
  and the next similar incident shows a "changed by correction #N" badge.

### 6.9 Agent & human in the loop (R15) and guardrails (R16)
- FR-G1: A bounded agent loop: **Observe → Plan → Act (one typed tool) → Reflect**. Four role prompts: **Triage, Attribution, Planner, Verifier/Critic**.
  The agent never writes incident state; the state machine moves only on tool results and human decisions.
- FR-G2: **Tool allowlist.**
  - Read: `query_metrics, query_logs, get_trace, list_changes, get_revision, get_service_graph`.
  - Propose: `propose_attribution, propose_plan, ask_operator`.
  - Write: `open_revert_pr, apply_simulated_action`. Write tools require `dry_run` and an `idempotency_key`.
  - No shell. No raw cluster write.
- FR-G3: **Trajectory per step:** input digest, reasoning summary, tool, args, result, guardrail decisions, duration, tokens. It can be replayed step by step.
- FR-G4: **Autonomy levels:** L0 Observe · L1 Suggest · L2 Act with approval · L3 Act within guardrails.
  - Set per incident and per action.
  - **Kill switch** → every incident drops to L0 within one step.
  - **Take over** stops the agent on that incident.
  - Approval timeout → **escalate, never auto-approve**.
  - **Edit plan** is stored as a correction.
  - Demo: the same action is held at L2, then executed at L3 after the operator raises the level.
- FR-G5: **Five guardrail layers in code:**

| Layer | What it does | Fixture proof |
|---|---|---|
| Input | logs, commits, PR text and span attributes are `UntrustedText`, delimited in prompts; an injection detector **flags and records** "ignore previous instructions…"; it is never obeyed | Q |
| Tool | allowlist, JSON-schema args, least privilege per autonomy level, dry-run first, idempotency key required | R LLM-F3 (`kubectl_delete_namespace` rejected) |
| Output | strict JSON-schema parse; every evidence ID must exist in the store; no confidence percentages | R LLM-F1 malformed, LLM-F2 invented `LOG-A9` |
| Policy | the safety chain decides; any model attempt to set `autonomy_level` or say "approval not needed" is rejected | R LLM-F4 |
| Budget | 12 steps, 30 tool calls, 60k tokens, 300 s, identical plans ≤ 2, 3 actions/hour → stop and escalate with the trajectory | R LLM-F5.x |

## 7. Non-functional requirements (engineering-grade)
Principle: **the database is the coordination point; every process is stateless and replaceable; every write is idempotent; every outbound call has a timeout, a limit and a fallback.**

### 7.1 Concurrency handling (two API instances, N workers, many operators at once)
| # | Race / concurrent situation | Mechanism (Go + Postgres) | What the user sees |
|---|---|---|---|
| C1 | The same action is submitted twice (double click, nginx retry, two tabs) | Every mutating POST carries an `Idempotency-Key` header (the UI generates a UUID per user intent; the agent derives `sha256(incident\|action\|target\|field\|value)`). Table `idempotency(key PK, request_hash, response, status)`: `INSERT … ON CONFLICT DO NOTHING RETURNING`. Same key + same body → stored response replayed. Same key + **different** body → 422 `IDEMPOTENCY_KEY_REUSED` | First call executes. Second returns **200 + original outcome + `replayed:true`**, and an `action_replayed` event is recorded |
| C2 | Two operators approve or close the same incident at the same moment, on different instances | **Optimistic locking:** `incidents.version`, `UPDATE … SET status=$new, version=version+1 WHERE id=$id AND version=$expected`. 0 rows → 409 `CONCURRENT_UPDATE` with the current state | One wins. The other sees "Already approved by Rahim 3 s ago", and the UI refreshes |
| C3 | A state transition and its history/outbox must never diverge | One DB transaction: state change + `history_events` insert + `outbox` insert (Transactional Outbox) | No half-applied decisions |
| C4 | Two workers grab the same job | `SELECT … FROM outbox WHERE status='ready' ORDER BY id FOR UPDATE SKIP LOCKED LIMIT 10` + a **lease** (`claimed_by, lease_until`). An expired lease is reclaimed | Each job runs on exactly one worker at a time |
| C5 | Two agent runs on the same incident | A Postgres **advisory lock** per incident (`pg_try_advisory_xact_lock(hash(incident_id))`). A second run is skipped and logged | One sardar per incident |
| C6 | Scheduled jobs (verification ticks, approval-timeout scan, twin re-check) run on N workers | A **leader lease** row (`scheduler_lease`, renewed every 5 s) or an advisory lock. Only the holder schedules; the others stay on standby | No duplicate timers; failover in ≤ 10 s |
| C7 | Config, kill switch or adapter swap is changed on instance 1, but instance 2 and the worker hold old values | Stored in `settings` / `slo_configs` (versioned) + **`LISTEN/NOTIFY`** to invalidate every process's cache. A 2 s TTL is the safety net. The agent re-reads the kill switch **before every step** | The kill switch takes effect within one step everywhere. An SLO edit recomputes on both instances |
| C8 | Closure racing with verification | The closure transaction locks the incident row (`SELECT … FOR UPDATE`) and checks that a verification row exists and that status = VERIFYING | 409 `VERIFICATION_MISSING` is never bypassed |
| C9 | Go-level concurrency | `context.Context` deadlines everywhere; `errgroup.WithContext` + `SetLimit(n)` for fan-out queries; no shared mutable globals in handlers; channels only inside the worker; `go test -race` in CI | No data races, bounded goroutines |
| C10 | Fixture ingest while queries run | Ingest goes into a new `ingest_run` (copy-on-write), with an atomic switch of the "active run" pointer | Readers never see half-loaded data |

### 7.2 Scalability (most important)
- **Scale out, not up.**
  - The Go API is stateless (no session memory, no local cache needed for correctness), so we can run N instances behind nginx. We demo 2.
  - Workers scale with `SKIP LOCKED` + leases. We demo 1 and can run 2 with `docker compose up --scale worker=2`.
- **Scale the data path:**
  - Ingest uses `pgx.CopyFrom` batches of 5k rows (30k request rows load in < 1 s).
  - `counter_points` are partitioned by `ingest_run`; indexes are `(run_id, ts)`, `(incident_id)`, `(entity_id, ts)` on history.
  - 72 h counters are pre-aggregated into per-minute rate tables once, so every burn window is a range sum: **O(windows)**, not O(points).
  - The SLI recompute reads aggregates by `(route, is_canary, mesh_rejected, attempt>1, outcome)`, a GROUP BY of a few rows. An SLO edit is therefore instant for any data size.
- **Scale the read path (CQRS):**
  - The incident list and detail come from **projections** (read models updated by domain events), not from joins over raw telemetry.
  - Keyset pagination.
  - `ETag` / `If-None-Match` on polling endpoints (304s are almost free).
  - Optional SSE for the incident stream; polling (2 s) stays the default because it scales predictably behind nginx.
- **Scale the AI path:**
  - A response cache keyed by `(model, prompt-hash)`.
  - A per-incident token budget.
  - A worker-side **LLM concurrency limit** (semaphore = 2) + a client-side token bucket matching the provider's RPM/TPM.
  - Agent steps are queued jobs, so 50 incidents never mean 50 parallel LLM calls.
- **Scale the telemetry path:** a per-backend query budget (token bucket 5 qps, ≤ 50 queries per incident), a 30 s result cache, and time-bounded queries.
  The platform's own load on the monitored system is visible (bounded amplification, 14C).
- **Connection budgets:** pgxpool `max_conns` = 10 per API instance and 8 per worker. Postgres `max_connections` = 100 leaves headroom for 4 more instances.
- **Backpressure:** queue depth above the threshold → `POST /scenarios/*/inject` returns 503 `BUSY` with `Retry-After`, and the dashboard shows the queue age (14B).
- **Capacity proof (measured, with method; labelled per 14D):**
  - `hey -z 30s -c 50 http://localhost:8080/api/incidents` with 1 instance vs 2 instances → report RPS and p95;
  - ingest time for all 18 scenarios;
  - SLO recompute time.

  Results go in `docs/RULES_OF_EVIDENCE.md`.
- **Scale path beyond the hackathon** (Q&A answer): Postgres → TimescaleDB/partitioning for counters · read replicas for projections · Redis only for a shared cache ·
  Kafka only if the event rate demands it · Kubernetes HPA on API/worker · live Prometheus/Loki/Tempo adapters replace the fixtures without touching the core (hexagonal).

### 7.3 Reliability (failure-mode table; FMEA-lite)
| Failure | Detection | Behaviour | Recovery |
|---|---|---|---|
| One API instance dies | nginx passive check (`max_fails=1 fail_timeout=5s`) | Requests go to the other instance (`proxy_next_upstream`); idempotent POSTs are safe to retry | Docker `restart: unless-stopped`; it rejoins automatically |
| Worker dies mid-job | Lease expiry + heartbeat age on `/readyz` and the dashboard | API stays up, incidents readable, new work queued | The restarted worker reclaims expired leases; the idempotency key prevents a second side effect |
| Crash in the middle of a saga | `saga_step` persisted after each step | — | Resume from the last completed step, or compensate in reverse |
| Postgres unreachable | Every request; `/readyz` fails | **Fail-closed:** no actions; API answers 503 `STORE_UNAVAILABLE`; UI shows "read-only / degraded" from its last cache | Retries with back-off; compose healthcheck ordering (`depends_on: service_healthy`) |
| LLM slow, down or rate-limited | 30 s timeout, breaker opens after 3 failures, 429 from the provider | Rules adapter fallback with the **"AI unavailable" banner**; input preserved; record goes to manual review | Half-open probe every 30 s; cache serves repeats; `DEMO_MODE` offline |
| Telemetry backend down (live mode) | Query error or timeout | Switch to the **backup path** (14C, P2); if both fail → analysis stops, **read-only mode** labelled | Auto-switch back when healthy |
| Monitored service fully down (H) | It's the incident | The platform keeps serving its own status and history (no dependency on the simulated mesh) | — |
| Duplicate message delivery | Outbox is at-least-once | The consumer is idempotent → **effectively once** | — |
| Retry storms we might cause | Retry budget per adapter | Retries only for idempotent calls: exponential back-off + jitter, max 2 | Breaker |
| Clock skew | Clock port | All decisions use DB `now()` / the injected Clock; offsets normalised to UTC | — |
| Shutdown / deploy | SIGTERM | **Graceful shutdown:** stop accepting, drain in-flight requests (10 s), release leases, flush logs | Rolling restart api-1 then api-2 with zero downtime (P2: demo it, 14A) |
- **Timeouts everywhere:**
  - HTTP server: `ReadHeaderTimeout` 5 s, write timeout 30 s;
  - DB statements: 5 s;
  - LLM: 30 s;
  - telemetry: 10 s;
  - the whole agent run: 300 s.
- **Health semantics** (this corrects the earlier draft):
  - `/healthz` = the process is alive.
  - `/readyz` = **DB reachable** (fails → nginx moves traffic away).
  - Worker, LLM and telemetry status are **reported** in `/readyz` details and on the dashboard. They do **not** fail readiness, because an LLM outage must not take the API down.

### 7.4 Maintainability
- **Boundaries:** the hexagonal core plus `depguard`, an architecture test and contract tests. One package per pipeline stage. Small interfaces (ports with 1–4 methods).
- **Generated contracts, no drift:**
  - `api/openapi.yaml` → `oapi-codegen` (Go server types) and `openapi-typescript` (React client);
  - `sqlc` for typed SQL;
  - JSON Schemas for LLM outputs live in `internal/core/agent/schemas/` and are reused by the validator and the prompts.
- **Config:** `config/*.yaml` with `*.example.yaml`, validated at startup (fail fast with a clear message). Every threshold is in config (judges change them).
- **Observability for maintainers:**
  - `slog` JSON logs with `incident_id`, `trace_id`, `instance`;
  - OpenTelemetry spans per stage, tool call and LLM call (R13);
  - Prometheus `/metrics`.
- **Quality gates:** golangci-lint (gosec, govet, errcheck, depguard, revive), eslint + prettier, `go test -race`, pre-commit (gofmt, gitleaks), conventional commits citing R-IDs, CODEOWNERS reviews.
- **Docs:** ARCHITECTURE.md + 5 ADRs + per-package README (5 lines: purpose, inputs, outputs, owner) + a Makefile with `make dev | test | lint | demo-reset | e2e | scan`.
- **Change safety:** forward-only migrations; feature toggles in config; adapter swap by config; seed and reset scripts.

### 7.5 Rate-limit handling (all four places rate limits appear)
| Where | Problem | Our handling |
|---|---|---|
| **A. In the data:** the mesh's local rate limiter (C) | 429 + `x-envoy-ratelimited` + flag RL look like errors | Classified as **shed, not failed**; excluded from the availability SLI **and** from latency percentiles; **shed rate** reported separately; counted per exclusion rule |
| **B. Trade-off we explain:** rate limit vs latency | Shedding protects the upstream and keeps the admitted requests fast, but rejects users. Not shedding lets queues grow → p99 latency rises → timeouts (504 UT) → retries → a metastable storm (M). Fast rejections also make p99 look **better** than it is | Show both SLIs (availability + latency) side by side; the **Pre-Flight Twin** predicts both before any limit change; a load-shedding step is always held for approval |
| **C. Our own API** | Abuse or a runaway UI loop | nginx `limit_req` per IP (50 r/s, burst 50) + an in-Go token bucket per user/role (`x/time/rate`) for mutating routes → **429 with `Retry-After`** and our error body `{error:"RATE_LIMITED", …}` |
| **D. Outbound calls we make** | The Meta LLM API's 429/RPM/TPM; telemetry backend overload; remediation spam | LLM: client-side token bucket + concurrency semaphore + respect `Retry-After` + back-off with jitter + breaker → rules fallback. Telemetry: per-backend token bucket and per-incident query budget. Remediation: **max 3 actions/hour** platform-wide, identical-plan limit 2 |

### 7.6 Other NFRs
| ID | Area | Requirement |
|---|---|---|
| NFR-1 | Correctness | Matches `tests/acceptance/cases-part1.json` for **any seed**: A 14.2%/142× · B corrected 0.07%/0.7× · C 9,000 shed, 0.5%/5× · D 4%/40× · E 0.04% SEV-2 |
| NFR-2 | No hard-coding | No record IDs, SHAs or names in logic. CI greps for them; a regeneration test runs on `--seed 7` |
| NFR-3 | Persistence | Postgres. Incidents, budgets, plans, actions and history survive refresh and restart |
| NFR-4 | Performance (measured, with method) | SLI recompute < 300 ms · 72 h evaluation < 1 s · API p95 < 150 ms at 20 concurrent users with `hey`. Route, percentile, concurrency, duration and method are stated for every number |
| NFR-5 | Security | Part E |
| NFR-6 | Testability | Unit, contract, arch, scenario A–R, chaos, Playwright E2E (§17) |
| NFR-7 | Usability & accessibility | One screen for on-call; distinct 409s; 1280×720 projector-readable; status = colour + icon + text; keyboard; reduced motion |
| NFR-8 | Explainability | Every decision shows who decided (rule / AI / human), its evidence IDs and its reason; no invented probability |
| NFR-9 | Time | Store UTC; display BST (UTC+6); accept any ISO-8601 offset |
| NFR-10 | Portability | `docker compose up` runs everything offline on one laptop; README fallback for native runs |
| NFR-11 | Evidence labelling | `docs/RULES_OF_EVIDENCE.md`: implemented / simulated / measured / proposed, with seed, commit, environment and limitations |
| NFR-12 | Observability | Own metrics, traces and logs; own SLO; 3 alerts that fire **and** clear; dead-man's switch (R13) |
