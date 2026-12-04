# Status
_Owner: M4. Update at every phase boundary and after every checkpoint._

| Time (BST) | Phase | Done | Next | Blockers | Judge feedback |
|---|---|---|---|---|---|
| 4 Dec ~13:00 | Planning | Problem analysis, master plan (`prompts/FINAL_PLAN.md`), SRS, architecture, team plan, security, test plan, checkpoint playbook, plan PDF | `repo-setup` → contracts freeze (H2–H3) → R1 slice | Confirm Meta LLM base URL + model; Team Leader to submit the form by 15:00 | — |
| 4 Dec 15:22 | Pre-CP1 | Plan merged to `main` (PR #1, 15:00). QA: organizer checks pass on committed fixtures and on a seed-7 rebuild (`tests/qa/run-organizer-checks.sh`, report in `docs/qa/CP1-fixture-checks.md`); A–H target numbers published for R1. CP1 slides in progress | Backend, AI and frontend push first code before 16:00; use the playbook fallback (§22.1) for the CP1 demo if nothing runs through nginx | No app code pushed yet on `backend`, `ai-and-ml-integration` or `frontend-&-deploy`; Meta LLM base URL + model still unconfirmed; form submission to be confirmed by the Team Leader | — |

## Checkpoint 1 readiness (16:00), snapshot 15:22

Minimum bar from `docs/CHECKPOINT_PLAYBOOK.md` §22.1 (target 15:15):

| Item | Owner | State at 15:22 |
|---|---|---|
| Team Submission Form sent | Team Leader | Not confirmed |
| Plan PDF + docs on `main` | all | Done (PR #1) |
| Commits from every member on GitHub | all | 3 of 4 members so far (Jahidul, Muhtasim, Swarlok) |
| `docker compose up`: nginx + api-1/api-2 + worker + Postgres | Backend | Nothing pushed yet |
| R1 correct on A–D | Anomaly detection | Nothing pushed yet; targets in `docs/qa/CP1-fixture-checks.md` |
| Meta LLM call reading a proxy log | AI & Security | Nothing pushed yet |
| Overview page | Frontend | Nothing pushed yet |
| CP1 slides + talk track | Presentation | In progress |
| Organizer fixture checks | QA | Done: all pass, incl. seed-7 rebuild |

"Nothing pushed yet" means nothing on GitHub; teammates may have local work. If the R1 engine or the UI is not running by 15:45, show the fallback: plan PDF and docs, the R1 engine from the CLI, UI screenshots.
