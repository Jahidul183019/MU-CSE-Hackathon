// One-line scenario summaries shown in the Scenario Lab, in both preview and live mode.
export const SCENARIO_SUMMARY: Record<string, string> = {
  A: 'A configuration sync cuts the ledger-service connection pool; payments-api returns 503s.',
  B: 'A canary subset fails every request while stable traffic stays healthy.',
  C: 'The edge rate limiter sheds a large share of requests; the upstream is healthy.',
  D: 'Mesh retries multiply failed attempts; internal and user-visible rates diverge.',
  E: 'One of six payments-api pods is in CrashLoopBackOff; five stay ready.',
  F: 'A human made an emergency change to the same mesh object minutes ago.',
  G: 'A GitOps controller with self-heal owns the object and reverts out-of-band changes.',
  H: 'The previous revision is also broken and the monitored service is fully down.',
}
