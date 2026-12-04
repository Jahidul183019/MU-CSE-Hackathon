# QA and test plan

> Generated from `prompts/FINAL_PLAN.md` (the approved master plan). Edit the master plan first, then regenerate this file.

## 17. QA & test plan
| Level | What | Tool | Gate |
|---|---|---|---|
| Unit | SLI math, exclusions, ladder, each safety guard, each transition (+ asserts the history event), idempotency, flap detector | Go `testing`, table-driven, `-race` | every PR |
| Contract | each port: fixture adapter and live adapter return the same domain result | Go | P1 |
| Architecture | core imports no adapters or frameworks | `test/arch` + depguard | every PR |
| Scenario acceptance | A–H numbers equal `cases-part1.json` (corrected); I–R behaviours from `cases-part2.json`; **seed 7 regeneration** gives the same behaviour; no-ID grep | Go `test/scenarios` | every phase boundary |
| Agentic | trajectory replay; L2 hold → L3 execute; edited plan executed; kill switch; R fault outputs each rejected by the named guardrail | Go + Playwright | CP2+ |
| Chaos | `docker stop api-1` mid-incident; stop the worker during execution → resumes with exactly one execution; LLM breaker open → rules fallback | scripts | P1 |
| E2E UI | demo click-path at 1280×720 and 1920×1080, keyboard nav, reduced motion, loading/empty/error/AI-down states | Playwright | CP2 + final |
| Load | API p95 with method stated | `hey -z 30s -c 20` | P2 |
| Organizer checks | `python tools/check_fixtures.py`, `python tests/check_cases.py` | — | H3 |

### 17.1 Frontend plan (from the organizer frontend guide)
- **Visual direction:** a calm "night-shift NOC" dark theme with a tea-garden palette: deep tea green `#0F3D2E`, leaf `#3FA66B`, saffron warnings,
  burn red `#E5484D`, slate surfaces. Inter for UI and JetBrains Mono for IDs and evidence.
- **Foundation:** React + TypeScript + Tailwind v4 + **shadcn/ui** (tables, dialogs, tabs, toasts). **Motion** for meaningful transitions only
  (stage stepper advancing, evidence chip expand, guard checklist ticking), respecting reduced motion. Magic UI / 21st.dev only if one component clearly helps; no decoration.
- **Pages:** Ops Overview · Incidents · **Incident Commander** (8-stage stepper; Observe waterfall; **Evidence Courtroom**; blast radius; plan ladder with
  safety-guard checklist; **Pre-Flight Twin** chart; approve/edit/reject; actions + replay log; verification; close with budget) · Agent Trajectory (replay,
  kill switch, autonomy, take over) · Scenario Lab (inject, seed, rephrase fault, simulate AI outage) · Config (SLO editor with live recompute, adapter swap) ·
  Calibration · History/Audit.
- **Every page** has loading, empty, error and "AI unavailable" states. Role switcher. "Sardar proposed / Malik decided / system refused" badges. BST time. EN/বাংলা toggle.
- **Validation:** Playwright screenshots at desktop and projector sizes, keyboard and focus checks, contrast.
- **Deployment:** the build is served by the same nginx (same origin as `/api`), so the demo needs no internet. Vercel is not needed (the statement accepts local runs).
