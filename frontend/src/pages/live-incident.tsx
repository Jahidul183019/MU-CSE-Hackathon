import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import type { BackendIncidentView } from '@/api/backend'
import type { PlatformApi } from '@/api/client'
import { useAudit, useOpsMutation } from '@/app/queries'
import { useSession } from '@/app/session'
import { SeverityBadge, StatusBadge } from '@/components/ops/badges'
import { ErrorState, KeyValue, LoadingRows, PageHeader, Panel } from '@/components/ops/panel'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { describeError } from '@/api/errors'
import { bstDateTime, pct } from '@/lib/format'

type Backend = NonNullable<PlatformApi['backend']>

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
          <p className="mt-3 text-sm text-muted-foreground">The current backend does not expose telemetry, attribution, or remediation plans for this record.</p>
        </Panel>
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
