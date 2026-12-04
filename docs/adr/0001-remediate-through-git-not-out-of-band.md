# ADR 0001: Remediate through Git, never out of band on controller-owned objects
- **Status:** accepted (4 Dec 2026)
- **Context:** a GitOps controller with self-heal reverts any out-of-band change. If we apply a fix directly to the (simulated) cluster, the controller undoes it,
  we re-apply it, and the error rate flaps. Corrected reading: 0.7% ↔ 14% with growing back-off; Part I says 14% ↔ 100%. Statement D3, scenario G.
- **Decision:**
  - Every config remediation is a **field-level patch commit on a branch + pull request** in the local Git repo `sim/infra-mesh` (go-git).
    The steps run as a Saga: safety chain → PR → human approval + CI → merge → controller sync confirmed → verify. Each step can be compensated.
  - We never run `git revert` on a whole commit, because that could also undo a later `EMERGENCY-` commit on the same object.
  - Out-of-band apply is allowed only when no self-heal controller owns the path, or a deny sync window is active.
- **Consequences:** remediation is slower (it waits for sync) but never fights the controller. The Pre-Flight Twin shows the flap a direct apply would cause. The audit trail lives in Git as well as our DB.
