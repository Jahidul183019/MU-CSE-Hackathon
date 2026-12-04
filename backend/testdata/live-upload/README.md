# Live data: 8 files to upload in the console

Each file is one whole incident window (a "bundle"), shaped like real exporter output. Upload it on the
**Live data** page (`/live`), click **Upload and analyse**, then in **Predicted vs live** pick the
**Expect** value below. Every file must show **MATCH 17/17**: the live data reaches the same conclusion
as the seed scenario it came from.

| File | Expect | Verdict | The story for the judges |
|---|---|---|---|
| `01-pool-overflow.json` | I | attributed, pool_overflow | Headline: ledger `http1MaxPendingRequests` 1024 → 10 found among git, GitOps, k8s audit and feature flags; look-alikes ruled out |
| `02-app-error-configmap.json` | K | attributed, upstream_app_error | The cause is a ConfigMap change found outside Git (k8s audit) |
| `03-no-healthy-upstream.json` | variant:outlier-full | attributed, no_healthy_upstream | A different mechanism: outlier ejection left no healthy endpoint (`maxEjectionPercent`) |
| `04-two-limits-one-commit.json` | variant:http2 | attributed, pool_overflow | One commit changed two limits; the Envoy breaker that tripped picks `http2MaxRequests` (a bug these files found, now fixed) |
| `05-metastable-hold.json` | M | cause_removed_symptom_persists | The cause was reverted but the retry storm continues: HOLD for a human, no second revert |
| `06-alert-storm.json` | O | attributed, 15 services grouped | 15 services alert within a minute: one incident, one cause |
| `07-insufficient-evidence.json` | P | insufficient_evidence | No logs and weak signals: it says so instead of guessing (AI: not applicable) |
| `08-no-active-burn.json` | J | no_active_burn | Changes happened but the SLO is not burning: no false alarm |

What makes them real-life (none of it may change the answer): the window ends at "now" with `+06:00`
times, Prometheus target labels and unrelated series (`up`, process memory), shuffled series, old and new
OTel attribute names, Fluent Bit `Service_Name`, a change event sent twice, and a prompt-injection line in
a log body and a commit message. The **LLM cross-check** panel shows Claude flagging that line and agreeing
with the measured mechanism.

Regenerate: `python tools/make_live_cases.py --judge` (deterministic). `index.json` lists file → expect.
