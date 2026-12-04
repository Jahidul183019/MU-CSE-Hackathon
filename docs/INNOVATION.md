# Innovation

> Generated from `prompts/FINAL_PLAN.md` (the approved master plan). Edit the master plan first, then regenerate this file.

## 18. Innovation (5 marks, and the story that makes judges remember us)
Our innovation theme is **"an AI that knows when NOT to act, and can prove it."** Most incident tools stop at alerting and correlation.
We add a **pre-action simulation**, a **court-style evidence verdict** and a **learning loop**, each tied to a requirement, so innovation also earns
Functionality and AI marks.

### 18.1 Flagship: Sardar's Pre-Flight Twin ("simulate before you act")
- **What:** before any action runs, the agent "flies" each candidate action on a **digital twin** of the mesh and the GitOps controller.
  The UI shows, side by side, the **predicted SLI and burn curve for the next 10 minutes** for each option, plus a verdict chip:
  - Scenario A: **"Revert maxConnections + pending limit via Git PR → recovers in about 2 min"**.
  - Scenario G: **"Apply out of band while self-heal is on → flaps 0.7% ↔ 14% with growing back-off"** (corrected reading; Part I says 14% ↔ 100%).
    The refusal becomes a **picture**, not just a sentence.
  - gitops-flux-slow: **"Flux interval 10 min → fix silently reverted at +10 min"**. This is a **required prediction** (R11).
  - Scenario M: **"Cause removed, symptom persists (retry storm) → hold load-shedding"** (R12).
- **How it works:** `internal/core/twin`, pure Go and deterministic. It is a first-order model stepping in 10-second ticks.
  - **Inputs:** current config (sim_state), traffic λ from the scenario, observed latency, retry policy, pool and pending limits, and the controller model (self-heal on/off, interval, back-off, sync windows).
  - **Each tick:**
    - concurrency demand ≈ λ × latency (Little's law) versus the connection + pending capacity → overflow share = 503 UO rate;
    - retries add demand (×(1 + retries × failure rate)), which creates the metastable feedback loop;
    - the controller reverts an out-of-band change after its interval, unless a deny window is open.
  - **Output:** an SLI(t) series, burn(t), a verdict, and the assumptions used, shown in an "Assumptions" drawer.
- **Closing the loop (R14):** after the real verification, the twin's predicted curve is overlaid on the observed one. The **prediction error** goes to the calibration page.
- **Honesty:** labelled **"simulated, first-order model"** (14D). It never decides alone; the safety chain still decides and the human approves.
- **Analogy:** *pilots fly the simulator before a risky manoeuvre. Our sardar flies the fix before touching production, and shows the owner the flight path.*
- **Cost:** about 3 h (M2), reusing the sim cluster and the detection engine. **Fallback** if it's late: a static "predicted outcome" card from the same rules.

### 18.2 Evidence Courtroom (D2, R2)
Each candidate cause is "on trial":
- **Prosecution:** evidence that supports it (metric / log / span chips that open the raw record).
- **Defence:** evidence against it (e.g. "ledger-service 8/8 Ready, p99 41 ms, logs show 200s").
- **Verdict:** **ATTRIBUTED** or **"NOT PROVEN"** (= NEEDS_REVIEW, listing the missing evidence and one question for the operator).
- **Line for judges:** *"Our AI is not allowed to convict without evidence, and 'not proven' is a valid verdict."* It directly visualises the statement's "decline to attribute" rule.

### 18.3 Two-Key Rule (D3, R4, R15, R16)
Every action needs **two keys**: the AI proposes, **code** verifies (the safety chain with guard names), and for L2 a **human** turns the second key.
It works like a bank cheque that needs two signatures. The UI shows the keys turning: Sardar ✔ · Guards ✔/✖ · Malik ✔.

### 18.4 Correction Memory (R14)
When the owner corrects the AI, the correction is stored as a rule plus an example. The next similar incident shows **"decision changed by correction #3 (Farhana, 01:12)"**.
The AI visibly learns from its human.

### 18.5 Local touch: Budget in Taka + Bangla 2 a.m. brief
- The error budget consumed is also shown as **failed merchant payments** (count, and estimated ৳ at a configurable average ticket). This is FinTech language a manager understands.
- The operator narrative can be shown in **বাংলা**, with optional browser text-to-speech. Bangla is optional in the statement, so this is pure bonus.

| Innovation | Requirement it also scores | Demo moment | Owner | Priority |
|---|---|---|---|---|
| Pre-Flight Twin | R4, R11, R12, R14 | G flap curve vs the Git revert curve (20 s) | M2 (+M4 UI) | P1, a must for the pitch |
| Evidence Courtroom | R2 | A verdict + P "not proven" (15 s) | M3 + M4 | P0 (it *is* the attribution UI) |
| Two-Key Rule | R4, R15, R16 | F: key 2 missing → held (10 s) | M1 + M4 | P0 |
| Correction Memory | R14 | badge on the 2nd incident (10 s) | M3 | P1 |
| Taka + Bangla | UX | toggle (5 s) | M4 | P2 |
