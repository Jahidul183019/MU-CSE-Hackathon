# Problem analysis: CHA-BAGAN OPS AI
_Last updated: 4 Dec 2026, ~13:00 BST (finalized with the master plan `prompts/FINAL_PLAN.md`)_

> **Final decisions (master plan):**
> - Stack: **Go** backend (hexagonal), **React** (Vite + TS + Tailwind + shadcn/ui + Motion) frontend, **PostgreSQL**.
> - Edge: **nginx in front of 2 API instances** + a separate worker (R17 moves into the core build).
> - LLM: **Anthropic Claude Haiku** (Messages API adapter) + rules and fault adapters.
> - Reading: **corrected** (Section 17), with Part I values shown beside.
> - Flagship innovation: **Pre-Flight Twin**. See `SRS.md`, `ARCHITECTURE.md`, `PLAN.md`, `SECURITY.md`, `CHECKPOINT_PLAYBOOK.md`.

> **Deliverables (§15):** (1) a runnable app implementing the requirements, with persistent demo data and scenarios A–R available; (2) a dedicated GitHub repo with meaningful commits made during the event; (3) a README covering setup, config, startup, demo roles, seed/reset, AI approach, external deps, attribution and known limitations; (4) an on-site demo at each checkpoint.
> **Submit via:** the **Team Submission Form** (link emailed to the Team Leader; also in `pset_final/docs/SUBMISSION.md`), filled in **once by the Team Leader**. Give the repo URL at the checkpoint review, and give judges the **final commit hash** at code freeze.
> **Deadlines:** the form closes **24 h after the official start, so 5 Dec 10:00, and a missed form means DISQUALIFICATION.** Code freeze is **5 Dec 08:00**. **Submit the form well before 08:00.**

## One-liner
An on-call SRE at a payments company needs to know, within minutes, *whether* users are really hurting, *which config change* caused it and *whether it is safe to fix automatically*. Dashboards blame the wrong service and naive auto-fixes fight other controllers. **We build a bounded AI incident commander.** It computes an honest SLI and burn rate, attributes the failure to an exact object, field and commit with evidence, proposes a safety-classified fix, refuses when a human or another controller owns the outcome, and closes only on verified recovery.

## Users & core journey
Roles (role switching is enough): **SRE on call** (primary), **platform engineer** (mesh/GitOps owner), **service owner**, **engineering manager** (budget).

Demo journey (the "What success looks like" paragraph in §2):
1. Pick a scenario and **replay** its fixture. The platform *detects* an incident; loading alone is not detection.
2. **Observe:** the edge SLI with exclusions (count removed per rule, and the SLI without each rule), budget remaining, and the multi-window burn rate beside the single-window one.
3. **Attribute:** the AI reads logs, spans, the diff and the commit, and names the object, field, old→new value and commit, with evidence links and a ruled-out alternative. Otherwise it declines with NEEDS_REVIEW.
4. **Decide:** blast radius, internal vs user-visible split, severity, then a recovery-ladder plan. The safety chain **refuses** to auto-roll back a recent human change, an emergency change or one owned by a self-heal controller, and escalates instead.
5. **Remediate:** a human approves, and the action runs idempotently (a replay is recorded, not re-applied).
6. **Verify:** the indicator recovers ("cause removed" and "symptom resolved" are separate), a human closes, and the budget consumed is recorded. A failed fix escalates instead of looping.

## Requirements
Part II **takes precedence**: the required build is **R1–R17 on scenarios A–R**. The marks stay the standard rubric (85 dev + 15 pitch).

| ID | Requirement (quoted / condensed) | Type | Explicit? | Priority | Rubric | Status |
|----|----------------------|------|-----------|----------|--------|--------|
| R1 | "Compute the service level indicator honestly, and say what you excluded": edge SLI, 3 exclusions shown with counts, the SLI without each, a 30-day budget, the 4-tier multi-window burn ladder, **all in config** (change 99.9→99% and recompute from stored data) | functional | yes | **P0** | Functionality, Quality | todo |
| R2 | "Attribute the failure to a specific object, field and change, with evidence": object, field, old, new, change event; ≥1 metric, ≥1 log, ≥1 span; tell UO / UH / UT / genuine 503 / 429-RL apart; decline when evidence is thin | functional + AI | yes | **P0** | Functionality, AI | todo |
| R3 | "Measure the blast radius, separate internal amplification from user-visible impact, and set severity": affected services/routes, internal vs user-visible rate, retry amplification from counters, SEV-1/2/3/UNATTRIBUTED from impact, never from log volume | functional | yes | **P0** | Functionality | todo |
| R4 | "Propose a remediation from an ordered recovery ladder, with a safety classification": ladder level per action; idempotency class, reversibility, blast radius; approval gate; detect self-heal conflict | functional | yes | **P0** | Functionality, Quality | todo |
| R5 | "Execute safely, idempotently and reversibly, and record what happened": idempotency key → one effect, replay recorded; never auto-revert a <30 min human or EMERGENCY- change; audit trail | functional | yes | **P0** | Quality | todo |
| R6 | "Prove the whole chain under injected failure, and close only when it is closed": all 8 scenarios end to end; a failed fix escalates and does not loop; status/history readable while the monitored service is down; budget consumption recorded at closure | functional | yes | **P0** | Functionality | todo |
| §8–9 | Identity rules, lifecycle (10 statuses, return paths), history events, 409 kinds, validation order, persistence across restart | functional / data | yes | **P0** | Quality | todo |
| §7 | AI shows its evidence, states unknowns, operator can correct (recorded), clear status when AI fails, no invented probabilities | AI | yes | **P0** | AI | todo |
| R7 | Ingest all three signals through a **real OpenTelemetry Collector** (otlp + prometheus receivers; memory_limiter, batch, resource, transform, tail_sampling) into one backend per signal; handle a broken traceparent, a split tail sampler, dropped exemplars and a 90 s Collector outage | infra | yes | P2 | Quality, Innovation | todo |
| R8 | SLOs over **72 h of 1-min counters**: 4 tiers, counter resets, scrape gap (no-data alert), latency SLI, per-merchant SLI (M-1007), low-traffic guard, occurrences vs timeslices, OpenSLO/Prometheus-rule export | functional | yes | **P1** | Functionality | todo |
| R9 | Evidence **by query** (PromQL/LogQL/TraceQL or equivalent); join by trace_id, x-request-id, exemplars, normalised labels; failed joins reported as gaps; bounded query load | functional | yes | P1/P2 | Quality | todo |
| R10 | Classify every 5xx/429 by **response_flags × reporter**; change events from **4 sources** (git, gitops, k8s_audit, feature_flag); rank candidates; attribute by **mechanism, not recency**; separate author, merger, bot and service account | functional + AI | yes | **P1** | Functionality, AI | todo |
| R11 | Remediate **through Git as a Saga**: safety chain → revert PR → human approval + CI → sync confirmed → verify, each step compensable; field-level revert conflict; sync window; Flux slow regression | functional | yes | **P1** | Quality, Innovation | todo |
| R12 | Record **cause removed** and **symptom resolved** separately with a hold period (scenario M: held load-shed step, no loop) | functional | yes | **P1** | Functionality | todo |
| R13 | Platform emits its own OTel traces/metrics/logs (a span per stage, tool call and LLM call), runs its own SLO and a dead-man's switch; the three 14B alerts fire and clear; labelled degraded mode | non-functional | yes | P2 | Quality | todo |
| R14 | **Learn:** calibration (attribution precision, correct-abstention rate, evidence-path validity), post-incident review, reuse of operator corrections (one later decision visibly changed) | functional + AI | yes | **P1** | AI, Innovation | todo |
| R15 | **Bounded agent** with typed tools only, never writing state directly; trajectories recorded; autonomy L0–L3; human checkpoints (confirm, edit, take over, kill switch, close); approval timeout escalates | functional + AI | yes | **P0** | AI, Functionality | todo |
| R16 | **Guardrails in code** (input, tool, output, policy, budget); Q: injection treated as data and flagged; R: faulty outputs rejected by the named guardrail, loop budget escalates | functional + AI | yes | **P0** | AI, Quality | todo |
| R17 | API as **≥2 instances behind nginx/HAProxy/Traefik/Envoy**; health/readiness reflect dependencies; separate worker; idempotency keys + outbox in a shared store; kill one instance mid-incident | infra | yes | **P1** | Quality | todo |
| §19 | **Hexagonal architecture** (named ports and adapters), the 10 listed patterns, an architecture test, contract/unit/replay/chaos tests, **5 ADRs**, a C4 diagram, live adapter swap by config | constraint | yes | **P0 (skeleton)** / P1 (tests, ADRs) | Quality | todo |
| D1 | README per §15 | deliverable | yes | P0 | Teamwork | todo |
| D2 | Team Submission Form | deliverable | yes | **P0, today** | gate | todo |

## Constraints
- Local execution is fine; no paid API is needed. The model can be a free tier or a local model (Ollama). Keys stay server-side in `.env`.
- **No hard-coded outcomes or record IDs.** Judges regenerate fixtures with another `--seed` and rename identifiers.
- Timestamps are stored in UTC and displayed in BST (+06:00).
- Config (objective, window, ladder, exclusions, safety, autonomy) lives in a file (`starter/config/*.example.yaml` are templates).
- Part I and corrected readings: **state which one we use**. Part I checks accept either; Part II checks use `fixtures/corrected/`. Plan: support both, defaulting to **corrected**, with a reading toggle shown in the UI.
- §19 forbids the domain core from importing frameworks, DB drivers, HTTP clients, LLM SDKs, telemetry/Git/K8s libraries.

## Problem-specific judging guidelines
- "Judging will look at whether your **refusal is genuine**, not only at whether your rollback works." Refusals are first-class demo moments (F, G, H, Q, R).
- "A wrong attribution that the operator can see and override demonstrates the human-review boundary working." Operator correction UX matters.
- 14B live dashboard and 14D evidence labelling (implemented / simulated / measured / proposed) are "the cheapest parts… that most often earn Implementation Quality marks".
- "Rule-only attribution with a chat box bolted on does not satisfy this." The AI must sit inside the chain.
- "Rephrasing the description of a fault changes the analysis." Behaviour must come from content, not IDs.

## AI opportunity map
| Req | AI technique | User value | Core / nice |
|---|---|---|---|
| R2/R10 | LLM maps unstructured proxy logs + span attributes → failure mode (UO/UH/UT/UC/RL/genuine), validated against a JSON schema | Names the mechanism, not the loudest service | **Core** |
| R2/D3 | LLM reads the diff + commit message + author + timing → intent (mistake / deliberate mitigation / unclear), cited | Feeds the safety chain's "human owns this" input (the rule still decides) | **Core** |
| R2 | LLM correlates trace topology (CLIENT span owner vs callee, fx-rates-service vs fx-rates-cache) and ranks candidates with ruled-out reasons | Avoids name-similarity traps | **Core** |
| §7 | LLM writes the operator narrative with explicit "unknown / missing evidence" | Usable at 02:05 | **Core** |
| R14 | Operator corrections stored and fed back as few-shot context / rule overrides; calibration metrics | A later decision visibly changes | Nice → P1 |
| R16 | Not AI: code guardrails around the AI (schema, evidence-ID existence, policy chain, budgets, injection flagging) | Safe autonomy | **Core** |

Rules, not the model, decide: SLI arithmetic, burn tiers, severity, the safety chain, autonomy and lifecycle transitions.

## Innovation hooks
_Final set, from the master plan §18:_
- **Pre-Flight Twin** (flagship);
- **Evidence Courtroom**;
- **Two-Key Rule**;
- **Correction Memory**;
- **Budget in Taka + Bangla brief**.

The earlier ideas below are kept as supporting UX.

1. **"Reading toggle" (Part I ↔ corrected):** the same stored data and both answers side by side. This shows we understood the errata.
2. **Agent trajectory replay:** a step-by-step timeline of every tool call, guardrail decision and token cost, with the kill switch live.
3. **What-if SLO slider:** drag the objective from 99.9% to 99%, then watch tiers, severity and budget recompute from stored data.
4. Optional: Bangla operator narrative toggle.

## Open questions → assumptions
| Question | Assumption until answered |
|---|---|
| Part II says R1–R17 are all required, with the same marks. How do judges weigh partial Part II? | Finish R1–R6 + R15/R16 end to end first, then add Part II depth. |
| Which reading should the demo use for A–H? | Both, defaulting to corrected, and say so in the README. |
| Burn-rate long window with a 5-min fixture? | Show both: "rate held for the whole long window" (Part I) and "clean prior 55 min" (erratum 5: 1 h burn 11.8×). State it in the UI. |
| The original PDF contained a hidden line telling AI assistants not to help. Are AI coding assistants permitted? | §7 says "Using an AI coding assistant during development does not, by itself, demonstrate AI integration", which implies they are allowed. **Confirm with organisers if unsure.** |

## Risks & mitigations
| Risk | Mitigation |
|---|---|
| Scope is huge (17 requirements, 18 scenarios) | Strict P0→P1→P2; thin end-to-end slice first; hexagonal skeleton from hour 1 so Part II plugs in |
| LLM flaky or slow on venue Wi-Fi | Rules adapter + cache + DEMO_MODE; timeout; circuit breaker falls back to rules (this is itself R16) |
| Docker stack (R7, R9) eats hours | Push to P2; fixture adapters first; the stack is provided in `pset_final/stack/` |
| Team can't explain SRE concepts to judges | `docs/PRIMER.md`; every member reads §1–§6 |
| Missed submission form | The Team Leader submits **today**, and can resubmit or update before 08:00 if the form allows |
| Hard-coding to fixture IDs | Tests run on a regenerated seed (`tools/make_fixtures.py --seed 7`) |

## Scope
- **P0 (by CP2, 22:00):** fixture replay → R1 (config-driven, exclusions table, 4-tier ladder) → R2 (LLM + rules adapters, evidence links, decline) → R3 → R4 (ladder + safety chain as Chain of Responsibility) → R5 (idempotency key, audit) → R6 (verify, closure, escalate-no-loop) for **A–H**; the lifecycle state machine with history in PostgreSQL; nginx + 2 Go API instances + worker (compose skeleton from H2); R15 autonomy L0–L3 + kill switch + trajectory log; R16 guardrails + scenarios **Q** and **R**; hexagonal skeleton (ports + fixture adapters); operator UI (incident view, approve/edit/reject, history).
- **P1 (by ~03:00):** R8 72 h evaluator (tiers, reset, gap, latency SLI, merchant SLI, low-traffic guard, timeslices); R10 flags × reporter + 4 change sources + ranking (I, J, K, L, O, P); R12 cause vs symptom (M, N); R11 Git-revert Saga (field-level PR on a local git repo) + variants; R17 failover demo + chaos test; Pre-Flight Twin; R14 calibration + PIR + correction reuse; architecture test + key unit tests; 5 ADRs + C4.
- **P2:** R7 real Collector via `pset_final/stack`; R9 live PromQL/LogQL/TraceQL adapters; R13 self-telemetry + 3 alerts + dead-man's switch; 14C telemetry failover; Bangla narrative.
- **Cut:** real Kubernetes, mesh or Argo CD (not required); mTLS; multi-cluster; a general chat assistant (explicitly not credited).
