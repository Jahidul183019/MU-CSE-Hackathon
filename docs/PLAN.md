# Team plan, Gantt and Git rules

> Generated from `prompts/FINAL_PLAN.md` (the approved master plan). Edit the master plan first, then regenerate this file.

## 13. Four teammates in parallel
| Member | Role | Owns (code) | Also owns |
|---|---|---|---|
| **M1 Backend & Platform lead** | Go API, DB, infra | domain/ports contracts, lifecycle, safety chain, outbox/worker, remediation saga + Git PR + GitOps sim, `docker-compose` + **nginx + 2 instances**, migrations 0001-0099 | repo-setup, CI, ARCHITECTURE.md, ADRs |
| **M2 Anomaly Detection & Data** | observe/correlate | fixture ingest, SLI/exclusions/burn ladder/budget, 72 h counters (R8), latency/merchant SLI, correlation queries + query rate limiter, blast radius & severity, rules-based attribution, **Pre-Flight Twin** simulator | SLO explanation for judges, RULES_OF_EVIDENCE.md |
| **M3 AI Integration & Security** | agent/AI/security | Claude Haiku adapter, prompts, agent loop + tools + trajectory, 5 guardrails, fault adapter (R), injection (Q), Learn/calibration/PIR, autonomy + kill switch | SECURITY.md, threat model, Strix/ARTEX/gosec scans |
| **M4 Frontend, QA & Presentation** | UI/UX, testing, slides | React app (all pages), nginx static deploy build, Playwright E2E, scenario A–R acceptance runs, demo script | phase slides (CP1, CP2, final, Top-15 pitch), README, STATUS.md, submission form check |

QA is shared: each developer writes unit tests for their own packages. M4 owns the end-to-end and acceptance matrix, and runs it at every phase boundary.

## 14. Gantt chart (4 Dec 12:00 → 5 Dec 08:00 BST)
```mermaid
gantt
  title CHA-BAGAN OPS AI build plan (BST)
  dateFormat YYYY-MM-DD HH:mm
  axisFormat %H:%M
  section Milestones
  Submit team form              :milestone, 2026-12-04 15:00, 0m
  CP1 problem+plan+initial dev  :milestone, 2026-12-04 16:00, 0m
  CP2 core functionality        :milestone, 2026-12-04 22:00, 0m
  Feature freeze                :milestone, 2026-12-05 06:00, 0m
  Code freeze + final review    :milestone, 2026-12-05 08:00, 0m
  section M1 Backend & Platform
  Repo, CI, contracts (OpenAPI, ports, domain), schema v1 :m1a, 2026-12-04 12:00, 75m
  Compose - nginx + api-1/api-2 + worker + pg, healthz/readyz :m1b, after m1a, 60m
  Lifecycle + event store + incidents API :m1c, after m1b, 60m
  CP1 prep + demo                :m1d, 2026-12-04 15:15, 45m
  Safety chain + approvals + distinct 409s :m1e, 2026-12-04 16:00, 120m
  Outbox worker + idempotent actions + replay :m1f, after m1e, 90m
  Sim cluster + GitOps sim + verify/closure :m1g, after m1f, 75m
  CP2 prep + demo                :m1h, 2026-12-04 21:15, 45m
  Git PR saga + field-level revert + compensations (R11) :m1i, 2026-12-04 22:00, 180m
  R17 failover demo + chaos test :m1j, after m1i, 60m
  Sleep                          :m1k, 2026-12-05 02:00, 90m
  R13 own metrics/alerts + hardening :m1l, 2026-12-05 03:30, 150m
  Freeze - fixes, preflight, tag  :m1m, 2026-12-05 06:00, 105m
  section M2 Anomaly Detection
  Fixture ingest (UTC, seeds) + request table :m2a, 2026-12-04 12:00, 90m
  SLI + exclusions + budget + burn ladder (R1) + recompute :m2b, after m2a, 105m
  CP1 prep + demo                :m2c, 2026-12-04 15:15, 45m
  Metric-path SLI + correlation queries + rate limiter :m2d, 2026-12-04 16:00, 90m
  Rules attribution - flags x reporter, candidates, ruled-out (R2) :m2e, after m2d, 90m
  Blast radius + severity (R3), E/B/C/D :m2f, after m2e, 75m
  CP2 prep + demo                :m2g, 2026-12-04 21:15, 45m
  72h counters - tiers, resets, gap, latency, merchant (R8) :m2h, 2026-12-04 22:00, 150m
  Pre-Flight Twin + R12 cause vs symptom, M/N/O/P :m2i, after m2h, 90m
  Sleep                          :m2j, 2026-12-05 02:00, 90m
  Variants (http2, waypoint, outlier), I/J/K/L :m2k, 2026-12-05 03:30, 150m
  Freeze - fixes + evidence doc   :m2l, 2026-12-05 06:00, 105m
  section M3 AI & Security
  Claude Haiku adapter hello-world + JSON schema + cache/breaker :m3a, 2026-12-04 12:00, 90m
  Agent loop + tools + trajectory skeleton :m3b, after m3a, 105m
  CP1 prep + demo                :m3c, 2026-12-04 15:15, 45m
  AI log->failure mode + commit intent + narrative (R2) :m3d, 2026-12-04 16:00, 120m
  5 guardrails + fault adapter (R) + injection (Q) :m3e, after m3d, 120m
  Autonomy L0-L3 + kill switch + approvals UX contract :m3f, after m3e, 75m
  CP2 prep + demo                :m3g, 2026-12-04 21:15, 45m
  Sleep                          :m3h, 2026-12-04 22:30, 90m
  Learn - calibration, PIR, correction reuse (R14) :m3i, 2026-12-05 00:00, 150m
  Security scan 1 - gosec/govulncheck/gitleaks/trivy + Strix quick :m3j, after m3i, 90m
  Fix findings + SECURITY.md     :m3k, after m3j, 90m
  Security scan 2 + freeze fixes :m3l, 2026-12-05 06:00, 105m
  section M4 Frontend, QA, Slides
  Vite+Tailwind+shadcn scaffold, design tokens, API client :m4a, 2026-12-04 12:00, 75m
  Overview + Scenario Lab + Observe panel (R1 UI) :m4b, after m4a, 105m
  CP1 slides + script + demo     :m4c, 2026-12-04 15:00, 60m
  Incident Commander (attribution, plan, safety checklist) :m4d, 2026-12-04 16:00, 150m
  Trajectory replay + approvals + verify/close UI :m4e, after m4d, 105m
  CP2 slides + E2E run A-H       :m4f, 2026-12-04 21:00, 60m
  Twin view + calibration + config editor + Bangla :m4g, 2026-12-04 22:00, 180m
  Playwright E2E + acceptance matrix A-R :m4h, after m4g, 60m
  Sleep                          :m4i, 2026-12-05 02:00, 90m
  UI polish + Guided Tour + /trace page + explainer sheets :m4j, 2026-12-05 03:30, 150m
  README + final slides + freeze checklist :m4k, 2026-12-05 06:00, 105m
```
**What we show at each checkpoint:**
- **CP1, 16:00:** the plan PDF, the repo with commits from all four members, and R1 live through nginx (inject A/B/C/D → honest SLI, change the SLO to 99% and watch it recompute). Also a Claude Haiku call reading a proxy log, and the agent skeleton.
- **CP2, 22:00:** the full chain A–H with approval, replay and closure; F/G refusals; Q/R guardrails; the agent trajectory.
- **Final review, 08:00:** Part II scenarios, failover, security report, tests.

**Sync rituals and sleep:**
- 10-minute stand-ups at 13:00, 15:00, 19:00, 23:00, 03:30 and 06:00.
- Staggered sleep: M3 22:30–00:00; M1, M2 and M4 02:00–03:30 (at least one person awake at all times, with M3 on watch).

## 15. Zero merge conflicts: the rules
1. **Directory ownership** in `.github/CODEOWNERS` (table §12). You edit only your own folders. Anything else goes through a small PR that the owner approves.
2. **Contracts first (H2–H3):** M1 merges `api/openapi.yaml`, `internal/core/domain/*.go` and `internal/core/ports/*.go`, and they are **frozen**.
   Changes after that need a 5-minute PR approved by every affected owner.
3. **No shared hot files:**
   - Routes: each owner has `routes_<area>.go`, mounted once by M1 in `router.go` (stubs created at H2).
   - Wiring: one file per area, `cmd/api/wire_<area>.go`.
   - Migrations: numbered ranges per member.
   - Config: one file per owner.
   - The frontend API client is **generated** from OpenAPI, never hand-edited.
   - `go.mod` is owned by M1 and `package.json` by M4; ask the owner to add a dependency.
4. **Trunk-based with short branches:** `m2/r1-burn-ladder`. Rebase on `main` at least hourly; PRs stay under about 300 lines and merge within 60 minutes. `main` is always green (CI: `go vet`, `golangci-lint`, `go test -race`, `npm run build`, gitleaks).
5. **Commit identity and messages:** each member commits from their own git identity, with conventional messages that cite requirements, e.g.
   `feat(R1): burn-rate ladder with two windows`. Never squash or rewrite history (rulebook).
6. **Docs:** one owner per doc file. `STATUS.md` belongs to M4; others post updates in the team chat.
