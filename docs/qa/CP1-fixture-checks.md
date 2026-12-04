# QA report: organizer fixture checks (before Checkpoint 1)

_Run 4 Dec 2026, about 15:15 BST, on branch `qa-testing-and-presentation` at `2b0d676` (same as `main`). Owner: QA & Presentation._

Re-run any time with:

```bash
tests/qa/run-organizer-checks.sh        # seed 7 for the regeneration step
tests/qa/run-organizer-checks.sh 42     # any other seed
```

## Results

| Check | Committed `fixtures/` | Regenerated, seed 7 |
|---|---|---|
| `tools/check_fixtures.py`: Appendix A.3 counts, A.4/A.5 arithmetic, Part II structure | 87 / 87 pass | all pass |
| `tests/check_cases.py`: scenarios A–H vs `tests/acceptance/cases-part1.json` | 32 / 32 pass | all pass |
| Default-seed rebuild vs committed `fixtures/` | identical | n/a |

The committed fixtures are untouched organizer output, and the expected numbers hold for a new seed. That means our platform must compute them from the data, not hard-code them.

## Target numbers for the R1 engine (99.9% SLO, 5-minute fixture window)

| Scenario | Raw errors / requests | Removed by exclusions | User-visible errors / kept | Burn |
|---|---|---|---|---|
| A | 4260 / 30000 | none | 4260 / 30000 | 142.0× |
| B | 4261 / 30000 | canary-route 4080 | 181 / 25920 | 7.0× |
| B (corrected reading, Section 17, **used by our plan**) | 4261 / 30000 | canary-route 4242 | 18 / 25758 | — |
| C | 9105 / 30000 | mesh-local-rate-limit 9000 | 105 / 21000 | 5.0× |
| D | 3600 / 32400 | retried-attempt 2400 | 1200 / 30000 | 40.0× |
| E | 12 / 30000 | none | 12 / 30000 | 0.4× |
| F, G | 4260 / 30000 | | | |
| H | 19704 / 30000 | | | |

F, G and H are checked on raw counts only: their expected outcomes are decisions (refuse, escalate), not SLI numbers.

## Not covered yet

- Scenarios I–R (`tests/acceptance/cases-part2.json`): the organizer pack has no checker for them. They will be checked against our platform once it runs.
- Our own code: none exists yet. Once the R1 engine lands, the acceptance run compares its output with the table above on the committed fixtures and on seed 7.
