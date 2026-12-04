import type { BackendLogReading, BackendObservation } from './backend'

export function configCandidate(result: BackendLogReading, observation: BackendObservation) {
  const reading = result.reading
  if (result.needs_review || reading.failure_mode !== 'pool_overflow' || !reading.constrained_callee) return null

  const source = observation.fixture_evidence
  const citedLogs = new Set(reading.evidence_ids ?? [])
  const start = Date.parse(observation.indicator.window.start)
  const end = Date.parse(observation.indicator.window.end)
  for (const log of observation.fixture_logs ?? []) {
    const at = Date.parse(log.timestamp)
    const cluster = log.upstream_cluster
    if (!citedLogs.has(log.id) || log.service !== reading.failing_caller || log.reporter !== 'source' ||
      !log.response_flags?.split(',').includes('UO') || !log.trace_id || !cluster || !(at >= start && at <= end)) continue

    const metric = source?.metric_series?.find((m) =>
      (m.name === 'envoy_cluster_upstream_cx_overflow' || m.name === 'envoy_cluster_upstream_rq_pending_overflow') &&
      m.labels.cluster === cluster && m.labels.reporter === 'source' && m.value > 0 &&
      Date.parse(m.window_start) <= at && Date.parse(m.window_end) >= at)
    const span = source?.trace_spans?.find((s) => s.trace_id === log.trace_id && s.service === log.service &&
      s.attributes.upstream_cluster === cluster && s.attributes.response_flags === 'UO')
    if (!metric || !span) continue

    const changes = (source?.config_revisions ?? []).filter((r) => {
      const synced = Date.parse(r.synced_at ?? '')
      return r.object_kind === 'DestinationRule' && r.object_name === reading.constrained_callee &&
        /(?:\.tcp\.maxConnections|\.http\.http1MaxPendingRequests)$/.test(r.field) &&
        r.field.includes('.connectionPool.') && r.previous_value.trim() !== '' && r.current_value.trim() !== '' &&
        Number(r.current_value) >= 0 && Number(r.current_value) < Number(r.previous_value) &&
        synced >= start - 30 * 60_000 && synced <= at && !!r.commit_sha
    })
    if (!changes.length || new Set(changes.map((r) => JSON.stringify([r.repository, r.path, r.commit_sha]))).size !== 1 ||
      new Set(changes.map((r) => r.field)).size !== changes.length) continue
    return { changes, log, metric, span }
  }
  return null
}
