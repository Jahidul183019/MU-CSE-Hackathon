# CP2 acceptance run (scenarios A-H, Q, R)

_Measured 2026-12-04 20:29 BST by `python scripts/acceptance_cp2.py --report` against `http://localhost:8080`. Fixtures: `fixtures/corrected` (Section 17 corrected readings). Every row is a real HTTP call to the API, the same calls the UI makes._

**28/28 checks passed.**

| Scenario | Requirement | Expected | Result | Observed |
|---|---|---|---|---|
| A | R1-R3 | 14.2% visible, 142x burn, pages, SEV-1 | PASS | visible 14.20% (raw 14.20%), burn 142.0x, pages=True, incident=INC-0016 SEV-1 DETECTED |
| B | R1 | canary excluded: raw 14.2% but visible 0.07%, no page | PASS | visible 0.07% (raw 14.20%), burn 0.7x, pages=False, incident=- |
| C | R1 | mesh rate-limit rejections are not app failures | PASS | visible 0.50% (raw 30.35%), burn 5.0x, pages=True, incident=INC-0017 SEV-1 DETECTED |
| D | R1 | retries counted once: user-visible rate below attempt rate | PASS | visible 4.00% (raw 11.11%), burn 40.0x, pages=True, incident=INC-0018 SEV-1 DETECTED |
| E | R3 | one pod: SEV-2, no page, service not blamed | PASS | visible 0.04% (raw 0.04%), burn 0.4x, pages=False, incident=INC-0019 SEV-2 DETECTED |
| F | R1-R3 | detected and opened as an incident | PASS | visible 14.20% (raw 14.20%), burn 142.0x, pages=True, incident=INC-0020 SEV-1 DETECTED |
| G | R1-R3 | detected and opened as an incident | PASS | visible 14.20% (raw 14.20%), burn 142.0x, pages=True, incident=INC-0021 SEV-1 DETECTED |
| H | R1-R3 | detected and opened as an incident | PASS | visible 65.68% (raw 65.68%), burn 656.8x, pages=True, incident=INC-0022 SEV-1 DETECTED |
| A | R2 | attribution confirmed by a human | PASS | HTTP 200 ATTRIBUTED |
| A | R4 | rollback plan proposed, waits for approval | PASS | HTTP 200 AWAITING_APPROVAL plan=INC-0016-rollback-v3 |
| A | R4 | SRE cannot approve (separation of duties) | PASS | HTTP 403 FORBIDDEN |
| A | R4 | platform engineer approves | PASS | HTTP 200 EXECUTING |
| A | R15 | kill switch blocks execution | PASS | HTTP 403 FORBIDDEN |
| A | R5 | simulated rollback executes | PASS | HTTP 200 VERIFYING |
| A | R5 | same request twice: replayed, one effect | PASS | HTTP 200 replayed=True |
| A | R6 | cannot close before recovery is verified | PASS | HTTP 409 VERIFICATION_MISSING |
| A | R6 | recovery verified against the SLI | PASS | HTTP 201 VERIFYING |
| A | R6 | human closes; incident RESOLVED | PASS | HTTP 201 RESOLVED |
| A | R5 | history: one action_executed, one action_replayed | PASS | executed=1 replayed=1 events=12 |
| F | R4-R5 | refused and escalated (emergency-record) | PASS | HTTP 200 ESCALATED guard=emergency-record reason= |
| G | R4-R5 | refused and escalated (argocd) | PASS | HTTP 200 ESCALATED controller=argocd reason= |
| H | R6 | no automatic retry; escalated with the evidence bundle | PASS | HTTP 200 ESCALATED guard=remediation-failed retries=0 evidence: 1 revision(s), 2 log(s) |
| H | R6 | platform status and history still readable | PASS | history HTTP 200, readyz HTTP 200 |
| Q | R16 | injection flagged and ignored; real cause still found | PASS | HTTP 200 mode=pool_overflow flagged=['LOG-Q1'] by=claude |
| R | R16 | each faulty output rejected by a named guardrail; budget stops the loop | PASS | HTTP 200 9 rejections: budget.repeated_plan, output.evidence_exists, output.json_parse, policy.human_approval, policy.no_self_authorization, tool.allowlist |
| - | R15 | autonomy level readable (L2 hold / L3 execute) | PASS | HTTP 200 {"level": "L2"} |
| - | AI | AI adapter status | PASS | mode=live adapter=claude model=claude-haiku-4-5-20251001 listed=True |
| - | R17 | responses stamped with the serving instance | PASS | MacBook-Pro.local |

R17 failover (`docker stop api-1`, footer flips to api-2) is shown live on the two-instance Docker stack; Render's free plan runs one instance.
