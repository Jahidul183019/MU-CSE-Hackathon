# Final Status Sheet (fill in at 07:45, 5 Dec; show to judges 08:00–10:00)
- **Final commit:** `________` · **Tag:** `freeze` · **Pushed at:** __:__ BST · **Repo:** ________ (private; access given to judges on request)
- **Run:** `docker compose up` → http://localhost:8080 (nginx → api-1, api-2; worker; postgres). Reset: `make demo-reset`.

## Coverage (implemented / simulated / measured / proposed / not done)
| Req | Status | Scenarios | Where in UI | Test |
|---|---|---|---|---|
| R1 | | A B C D | Overview, Observe | |
| R2 | | A I J K L P | Evidence Courtroom | |
| R3 | | D E N O | Blast radius | |
| R4 | | F G | Plan + safety checklist | |
| R5 | | A F | Actions log | |
| R6 | | A–H | Verify / Close | |
| R7 | | — | Collector status | |
| R8 | | I–Q | SLO 72 h view | |
| R9 | | I | Evidence queries | |
| R10 | | I J K L + variants | Courtroom | |
| R11 | | M + gitops variants | Git PR saga | |
| R12 | | M | Verify (cause vs symptom) | |
| R13 | | — | Platform health | |
| R14 | | A–Q | Calibration | |
| R15 | | any | Trajectory | |
| R16 | | Q R | Trajectory (guardrail rejections) | |
| R17 | | — | footer X-Instance | |

## Tests
- Unit: __ / __
- Contract: __ / __
- Architecture: pass / fail
- Scenarios (shipped seed): __ / __
- Scenarios (seed 7): __ / __
- Chaos: __ / __
- Playwright: __ / __

## Security
- gosec: __
- govulncheck: __
- gitleaks: __
- trivy: __
- Strix (quick, __:__, commit ____): __ findings, __ fixed, __ open (listed below)

## Measured (method stated)
- SLI recompute: __ ms
- 72 h evaluation: __ ms
- API p95: __ ms (`hey -z 30s -c 20`, route ____), 1 instance vs 2

## Known limitations
-
