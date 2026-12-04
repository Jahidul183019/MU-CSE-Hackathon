import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import type { BackendIncidentView } from '@/api/backend'
import type { PlatformApi } from '@/api/client'
import type { LogLine } from '@/api/types'
import { useAudit, useBackendObservation, useOpsMutation } from '@/app/queries'
import { useSession } from '@/app/session'
import { Pill, SeverityBadge, StatusBadge } from '@/components/ops/badges'
import { ErrorState, KeyValue, LoadingRows, PageHeader, Panel } from '@/components/ops/panel'
import { LiveObservation } from '@/components/ops/live-observation'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { describeError } from '@/api/errors'
import { bstDateTime, pct } from '@/lib/format'

type Backend = NonNullable<PlatformApi['backend']>

function LogAnalysis({ incident, backend, logs }: { incident: string; backend: Backend; logs: LogLine[] }) {
  const { actor } = useSession()
  const analyze = useOpsMutation(() => backend.readLogs(incident, logs, actor))
  const result = analyze.data
  const reading = result?.reading
  const evidence = new Set(reading?.evidence_ids ?? [])
  const counterEvidence = new Set(reading?.counter_evidence_ids ?? [])
  const source = result?.adapter === 'metallm' ? 'Live model' : result?.adapter === 'recorded' ? 'Recorded model answer' : 'Rules'

  return (
    <Panel title="Proxy log analysis" description="Advisory reading of the backend fixture logs. This analysis does not change incident state."
      actions={<Button size="sm" onClick={() => analyze.mutate(undefined)} disabled={analyze.isPending}>{analyze.isPending ? 'Analyzing…' : 'Analyze proxy logs'}</Button>}>
      <div className="space-y-4">
        {analyze.isError ? <ErrorState title={describeError(analyze.error).title} detail={describeError(analyze.error).detail} /> : null}
        {result && reading ? (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              <Pill>{source}</Pill>
              {result.needs_review ? <Pill tone="warning">Needs human review</Pill> : null}
            </div>
            <KeyValue items={[
              ['Failure mode', reading.failure_mode.replaceAll('_', ' ')],
              ['Failing caller', reading.failing_caller || 'Unknown'],
              ['Constrained callee', reading.constrained_callee || 'Unknown'],
              ['Reason', reading.rationale],
            ]} />
            {result.fallback ? <p className="text-sm text-muted-foreground">Fallback reason: {result.fallback.reason.replaceAll('_', ' ')}.</p> : null}
            {result.review_reasons?.length ? <ul className="list-disc pl-5 text-sm">{result.review_reasons.map((reason) => <li key={reason}>{reason}</li>)}</ul> : null}
            {result.guardrails?.some((guard) => guard.result !== 'pass') ? (
              <ul className="list-disc pl-5 text-sm">
                {result.guardrails.filter((guard) => guard.result !== 'pass').map((guard, i) => (
                  <li key={`${guard.rule}-${i}`}>{guard.rule}: {guard.result}{guard.detail ? ` · ${guard.detail}` : ''}</li>
                ))}
              </ul>
            ) : null}
          </div>
        ) : null}
        <div className="space-y-2">
          {logs.map((log) => (
            <details key={log.id} className="rounded-md border px-3 py-2 text-sm">
              <summary className="cursor-pointer break-words">
                <span className="font-mono">{log.id}</span> · {log.service}
                {log.response_flags && log.response_flags !== '-' ? ` · ${log.response_flags}` : ''}
                {evidence.has(log.id) ? ' · Supporting evidence' : counterEvidence.has(log.id) ? ' · Counterevidence' : ''}
              </summary>
              <pre className="mt-2 whitespace-pre-wrap break-all text-xs text-muted-foreground">{log.message}</pre>
            </details>
          ))}
        </div>
      </div>
    </Panel>
  )
}

function Lifecycle({ view, backend }: { view: BackendIncidentView; backend: Backend }) {
  const { actor } = useSession()
  const incident = view.incident
  const latest = view.verifications?.at(-1)
  const canWrite = actor.role === 'sre' || actor.role === 'platform'
  const verify = useOpsMutation(
    (data: FormData) => {
      const recovered = data.get('recovered') === 'yes'
      const sli = String(data.get('sli') ?? '').trim()
      return backend.verification(incident.id, {
        recovered,
        cause_removed: data.has('cause_removed'),
        symptom_resolved: recovered,
        reason: String(data.get('reason')).trim(),
        ...(sli ? { sli_after: Number(sli) / 100 } : {}),
        expected_version: incident.version,
      }, actor)
    },
    () => 'Verification recorded',
  )
  const close = useOpsMutation(
    (data: FormData) => backend.closure(incident.id, {
      recovery_note: String(data.get('note')).trim(),
      budget_consumed_failures: Number(data.get('failures')),
      budget_consumed_percent: Number(data.get('budget')),
      expected_version: incident.version,
    }, actor),
    () => 'Incident closed',
  )

  return (
    <Panel title="Recovery records">
      <div className="space-y-4 text-sm">
        {view.verifications?.map((record) => (
          <div key={record.id} className="border-b pb-3">
            <KeyValue items={[
              ['Outcome', record.recovered ? 'Recovered' : 'Did not recover'],
              ['Cause removed', record.cause_removed ? 'Yes' : 'No'],
              ['Symptom resolved', record.symptom_resolved ? 'Yes' : 'No'],
              ['SLI after', pct(record.sli_after)],
              ['Recorded by', `${record.recorded_by.name || record.recorded_by.id} · ${bstDateTime(record.recorded_at)}`],
              ...(record.reason ? [['Reason', record.reason] as [string, string]] : []),
            ]} />
          </div>
        ))}
        {view.closures?.map((record) => (
          <div key={record.id} className="border-b pb-3">
            <KeyValue items={[
              [record.reopened_at ? 'Previous closure' : 'Closed by', `${record.closed_by.name || record.closed_by.id} · ${bstDateTime(record.closed_at)}`],
              ['Budget consumed', `${record.budget_consumed_failures} failures (${record.budget_consumed_percent}%)`],
              ['Recovery note', record.recovery_note],
            ]} />
          </div>
        ))}
        {!view.verifications?.length && !view.closures?.length ? <p className="text-muted-foreground">No recovery records yet.</p> : null}
        {incident.status === 'VERIFYING' && !canWrite ? <p className="text-muted-foreground">An SRE or platform engineer can record verification and closure.</p> : null}
        {incident.status === 'VERIFYING' && canWrite && !latest?.recovered ? (
          <form className="grid max-w-lg gap-3" onSubmit={(event) => { event.preventDefault(); verify.mutate(new FormData(event.currentTarget)) }}>
            <label className="grid gap-1">Did the user-visible indicator recover?
              <select name="recovered" required defaultValue="" className="rounded-md border bg-card px-2 py-1.5">
                <option value="" disabled>Select an outcome</option>
                <option value="yes">Recovered</option>
                <option value="no">Did not recover</option>
              </select>
            </label>
            <label className="flex items-center gap-2"><input type="checkbox" name="cause_removed" /> Cause removed</label>
            <label className="grid gap-1">Measured SLI after action (%) <Input name="sli" type="number" min="0" max="100" step="any" /></label>
            <label className="grid gap-1">Verification evidence and reason <Textarea name="reason" required maxLength={2000} /></label>
            <Button type="submit" disabled={verify.isPending} className="justify-self-start">Record verification</Button>
          </form>
        ) : null}
        {incident.status === 'VERIFYING' && canWrite && latest?.recovered ? (
          <form className="grid max-w-lg gap-3" onSubmit={(event) => { event.preventDefault(); close.mutate(new FormData(event.currentTarget)) }}>
            <label className="grid gap-1">Recovery note <Textarea name="note" required maxLength={2000} /></label>
            <label className="grid gap-1">Budget consumed (failed requests) <Input name="failures" type="number" min="0" step="1" required /></label>
            <label className="grid gap-1">Budget consumed (%) <Input name="budget" type="number" min="0" step="any" required /></label>
            <Button type="submit" disabled={close.isPending} className="justify-self-start">Close incident</Button>
          </form>
        ) : null}
      </div>
    </Panel>
  )
}

export function LiveIncidentPage({ id, backend }: { id: string; backend: Backend }) {
  const detail = useQuery({ queryKey: ['live-incident', id], queryFn: () => backend.incident(id), refetchInterval: 2000 })
  const history = useAudit(id)
  const observation = useBackendObservation(detail.data?.incident.scenario_id)

  if (detail.isError) {
    const error = describeError(detail.error)
    return <ErrorState title={error.title} detail={error.detail} />
  }
  if (!detail.data) return <LoadingRows rows={5} />
  const { incident } = detail.data
  return (
    <>
      <Link className="mb-3 inline-block text-sm text-primary hover:underline" to="/incidents">← Incidents</Link>
      <PageHeader title={incident.title} eyebrow={`${incident.id} · ${incident.service}`} description={incident.summary}
        actions={<><SeverityBadge severity={incident.severity} /><StatusBadge status={incident.status} /></>} />
      <div className="space-y-5">
        <Panel title="Incident record">
          <KeyValue items={[
            ['Detected', bstDateTime(incident.detected_at)],
            ['Updated', bstDateTime(incident.updated_at)],
            ['Source', incident.source],
            ...(incident.route ? [['Route', incident.route] as [string, string]] : []),
            ...(incident.scenario_id ? [['Scenario', incident.scenario_id] as [string, string]] : []),
            ...(incident.review_reason ? [['Review reason', incident.review_reason] as [string, string]] : []),
            ...(incident.escalation_reason ? [['Escalation reason', incident.escalation_reason] as [string, string]] : []),
          ]} />
          <p className="mt-3 text-sm text-muted-foreground">Configuration-change attribution and remediation plans are pending backend support.</p>
        </Panel>
        {observation.isError ? <ErrorState title={describeError(observation.error).title} /> : observation.data ? (
          <LiveObservation indicator={observation.data.indicator} title="Scenario observation under current policy" />
        ) : observation.isLoading ? <LoadingRows rows={3} /> : null}
        {observation.data?.fixture_logs?.length ? <LogAnalysis incident={id} backend={backend} logs={observation.data.fixture_logs} /> : null}
        <Lifecycle key={incident.id} view={detail.data} backend={backend} />
        <Panel title="Decision history" bodyClassName="p-0">
          {history.isError ? <div className="p-4"><ErrorState title={describeError(history.error).title} /></div> : history.isLoading ? (
            <div className="p-4"><LoadingRows rows={3} /></div>
          ) : history.data?.length ? (
            <ol className="divide-y">
              {[...history.data].sort((a, b) => b.at.localeCompare(a.at)).map((event) => (
                <li key={event.id} className="px-4 py-3 text-sm">
                  <p className="font-medium">{event.type.replaceAll('_', ' ')}</p>
                  <p className="text-xs text-muted-foreground">{event.actor} · {bstDateTime(event.at)}</p>
                  {event.note ? <p className="mt-1">{event.note}</p> : null}
                </li>
              ))}
            </ol>
          ) : <p className="p-4 text-sm text-muted-foreground">No events recorded yet.</p>}
        </Panel>
      </div>
    </>
  )
}
