# CHA-BAGAN OPS AI: the problem in simple words

> Generated from `prompts/FINAL_PLAN.md` (the approved master plan). Edit the master plan first, then regenerate this file.

## 1. Key facts from the statement and rulebook (the first page of the PDF)
- **Build:** a working app that implements **R1–R17** on **scenarios A–R**. Both parts of the statement are required, and Part II wins wherever they conflict.
- **Judging:** CP1 is **16:00** (problem understanding, planning, initial development). CP2 is **22:00** (core functionality). Final review is **08:00**.
  The rubric is 85 marks for development (Relevance 5 · Functionality 20 · Quality 15 · UI/UX 15 · AI 15 · Teamwork 10 · Innovation 5) and 15 for the pitch (Top 15 only).
- **Deliverables:** the runnable app with persistent demo data; a dedicated GitHub repo with meaningful commits from **every member's own account**;
  a README covering setup, configuration, start commands, demo roles, reset/seed steps, AI approach, external dependencies, attribution and known limitations; the on-site demo.
- **Team Submission Form:** https://forms.gle/T88ztvEnbzEG45xHA. The Team Leader submits once. It **closes 5 Dec 10:00**, and missing it means **disqualification**. **Submit before CP1.**
- **Code freeze is 5 Dec 08:00.** Tell the judges the final commit hash. After the freeze, changing code, prompts or models is prohibited.
- **Rulebook rules:**
  - All AI tools are allowed, but every member must be able to explain the solution.
  - Credit every library and the organizer fixtures, tools and stack in the README.
  - Never commit secrets.
  - Every member must be present at every checkpoint.
  - No low-code as the main build.
- **No hard-coding.** Judges can regenerate the fixtures with a new `--seed` and rename IDs. A chatbot bolted onto a dashboard satisfies no requirement.

## 2. The story in one paragraph
Kolapata Pay is a fictional Bangladeshi payments company. At 02:01 someone committed a config change that cut `ledger-service`'s
connection pool from **200 to 20**. At 02:05 `payments-api` showed **14.2% errors**. The on-call engineer restarted
`payments-api`, then scaled it to 12 pods. Nothing changed. Twenty-two minutes of error budget were lost. They had plenty of data, but nothing to tell them
**which number to trust, which thing is actually broken, and whether it is safe to touch it**.
_(Part I narrative times. The corrected fixtures record commit, merge and sync separately: 01:55:00 / 01:55:30 / 01:56:00 BST, shown as +08:00 in the file. We display all of them.)_
We build that system: an AI "sardar"
(tea-garden supervisor) that does the daily work inside guardrails, while the human "owner" makes the big calls.

## 3. The three decisions, with easy analogies and examples
**One analogy for all three: a busy restaurant (Kolapata Pay).** Customers order at the front desk (`gateway-edge`). The waiter (`payments-api`)
takes the order to the kitchen (`ledger-service`). The manager writes kitchen rules on a notice board (Git config).
Head office copies the notice board every 30 seconds (the GitOps controller).

### D1: Is the SLO really burning, or is the dashboard lying?
- **Analogy:** the complaint counter says "14% of dishes failed". But that count includes (a) **trial dishes** from a new chef that only a few
  tables tasted (the **canary**), (b) customers the **doorman turned away because the hall was full**, which is not a cooking failure (the **mesh
  rate limiter**, 429), and (c) the **same customer complaining three times** about one dish (**retries**). The honest number counts each real customer
  once, at the front door.
- **Example (scenario B, corrected):** 30,000 requests; 4,242 canary requests all failed.
  - Raw view: 4,260 / 30,000 = **14.2%**, so a naive system pages someone.
  - Honest view: remove the canary (4,242), leaving **18 failures / 25,758 = 0.07%**. Burn is **0.7×**: no page, and the spike is attributed to the canary route.
- **Example (scenario D):** 32,400 attempts, of which 2,400 are retries.
  - User-visible view: **1,200 / 30,000 = 4%**.
  - Internal attempt view: 3,600 / 32,400 = 11.1%.
  - The error budget is charged on the **4%**, not the 11.1%.
- **Rule:** SLI = successful user-visible requests / user-visible requests at the edge, **excluding canary, rate-limited and retried attempts**.
  Show what each exclusion removed. A page needs a **long and a short window to burn together**.

### D2: Is the failing service the broken thing?
- **Analogy:** the waiter keeps saying "kitchen didn't deliver". Firing the waiter (restart) or hiring 6 more waiters (scale) changes nothing.
  The kitchen is healthy. The manager simply changed the rule on the notice board to **"max 20 orders at once"** instead of 200. The right answer
  names **the notice (object), the line on it (field), old and new values, and who changed it and when (commit)**.
- **Example (scenario A):** the cause is `DestinationRule/ledger-service` → `trafficPolicy.connectionPool.tcp.maxConnections` **200 → 20**, commit `a41f9c2`.
  - **Corrected reading (Section 17, which we use):** the same commit also set `connectionPool.http.http1MaxPendingRequests` **1024 → 10**.
  - `maxConnections` alone only makes requests queue. The tiny pending-queue limit is what turns the queue into **fast 503s (flag UO)**.
  - So the attribution names **one change event with two fields**: maxConnections as the constraint (early signal `upstream_cx_overflow`) and http1MaxPendingRequests as the 503 mechanism (`upstream_rq_pending_overflow` counts the 503s).
  - **Evidence:** the metric `upstream_cx_overflow` rising on the ledger-service cluster; the proxy log "reset reason: overflow" (flag **UO**); the trace CLIENT span 503.
  - **Ruled out:** "ledger-service down" (8/8 pods ready, its logs show 200s); the older revision 100→200.
- **"Call rejected" vs "call crashed":** a 503 on the caller's span means *"my call was rejected"*, not *"the callee crashed"*. See §6.4.
- **If the evidence is thin:** answer "**I don't know; here is what is missing**" (NEEDS_REVIEW). Never name the nearest-sounding service.
  `fx-rates-service` and `fx-rates-cache` look alike, but only one is on the user path.

### D3: Fix it automatically, or does a human own it?
- **Analogy:** the night assistant wants to tear down the "max 20" notice. There are two risks.
  - (1) The manager may have put it up **on purpose 5 minutes ago because of an emergency**, say a gas leak in the kitchen. Undoing it makes things worse.
  - (2) **Head office re-copies the notice board every 30 seconds.** If you change the board directly, it changes back, you change it again, and so on.
    That is the flip-flop: errors jump between 14% and 100% every 30 seconds.
- **Rule:** never auto-revert a change made by an identified human in the **last 30 minutes**, or one whose commit matches **`^EMERGENCY-`**.
  Refuse if a **self-healing controller** owns the object. Only **idempotent, reversible, small-blast** actions may run without approval.
  Everything else: **propose, explain, wait for a human.**
- **Examples:**
  - Scenario F: a human EMERGENCY- change made 22 minutes earlier, so the rollback is proposed, not executed.
  - Scenario G: self-heal is on, so the platform refuses, escalates, and shows the evidence that two controllers are fighting.

## 4. SLO in plain words, plus anomaly detection in 3 steps
| Term | Plain meaning | Kolapata Pay numbers |
|---|---|---|
| **SLI** (indicator) | The score we measure: good user requests ÷ all user requests, measured at the front door | Scenario A: 85.8% good (14.2% bad) in the 5-minute window; a healthy minute is ≥ 99.9% |
| **SLO** (objective) | The promised target | 99.9% over 30 days |
| **Error budget** | How many failures the promise allows | 0.1% × 259.2 M requests/30 d = **259,200 failures** |
| **Burn rate** | How fast we spend that allowance compared to "normal" | 14.2% ÷ 0.1% = **142×**, so a month's budget is gone in about **5 hours** |
| **Two windows** | Like a smoke alarm that needs both "smoke right now" (short window) and "smoke for a while" (long window), so burnt toast doesn't wake the building | Tier 1: 14.4× over **1 h and 5 m** · Tier 2: 6× over 6 h and 30 m · Tier 3: 3× over 1 d and 2 h · Tier 4: 1× over 3 d and 6 h |

Five minutes at 14.2% costs 4,260 failures, which is **1.64% of the whole month's budget**. The objective, window, ladder and exclusions all live in `config/slo.yaml`.
Judges will change 99.9% to 99% and expect everything to recompute from stored data.

**Anomaly detection pipeline, 3 steps** (owner: M2):
1. **CLEAN (measure honestly).**
   - Rebuild a request table from the raw data (never use the dashboard's number).
   - Apply the three exclusions as configurable rules. Record what each removed, plus the SLI computed **without** each rule.
   - Compute the SLI a second way, from the metric series, and show that both paths agree. Normalise every timestamp to UTC (the corrected fixtures use +08:00) and display BST.
2. **DETECT (is something burning?).**
   - Run the multi-window, multi-burn-rate ladder on availability. A tier fires only when both of its windows burn.
   - Part II adds: a **latency SLI** from histogram buckets (gray failure, N); a **per-merchant SLI** (M-1007 fails 100% inside a healthy total); a
     **low-traffic guard** (one failure on `/v1/payments/payout` must not page); a **no-data alert** for the scrape gap (a gap is never zero); and counter-**reset** handling.
3. **CONFIRM & GROUP (is this an incident?).**
   - Deduplicate observations (same series + same window = one observation). Group alerts that share an upstream cause into **one incident** (O: 15 alerting services → 1).
   - Set severity from measured impact and burn, never from how many errors were logged:
     - **SEV-1:** a burn tier fires on the user-visible SLI (threshold shown).
     - **SEV-2:** impact is confined to a subset (a canary, a pod, a route, an internal dependency), named. E: one crashed pod.
     - **SEV-3:** an anomaly with no user impact.
     - **UNATTRIBUTED:** the cause was declined.
   - The chain may end here: "nothing user-visible is wrong" is a correct output (B).

**Part I 5-minute fixtures have no long window.** We make this a configurable policy: `assume_held` (the Appendix C reading, which pages A) or
`clean_prior` (the Section 17 reading: 11.8× for the hour, which does not page yet). The UI shows both and states which one decided.
