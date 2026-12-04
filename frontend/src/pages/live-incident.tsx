import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link } from 'react-router'
import type { BackendIncident, BackendIncidentView, BackendObservation, FixtureAgentInput, FixtureWorkflowInput, FixtureWorkflowStep } from '@/api/backend'
import type { ConfigRevision, HistoryEvent } from '@/api/types'
import { configCandidate } from '@/api/config-candidate'
import type { PlatformApi } from '@/api/client'
import { useAudit, useBackendObservation, useOpsMutation, useStatus } from '@/app/queries'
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

function BoundedAgent({ incident, backend, routes, history }: {
  incident: BackendIncident; backend: Backend; routes: string[]; history: HistoryEvent[]
}) {
  const { actor } = useSession()
  const status = useStatus()
  const pending = !!incident.labels?.agent_refresh_pending
  const pendingRoute = incident.labels?.agent_refresh_route ?? ''
  const [route, setRoute] = useState<string>()
  const [note, setNote] = useState('')
  const selectedRoute = route ?? pendingRoute
  const runs = history.filter((event) => event.type === 'fixture_agent_run').toReversed()
  const run = useOpsMutation(
    (command: FixtureAgentInput['command']) => backend.runAgent(incident.id, {
      command, route: selectedRoute, note: note.trim(), expected_version: incident.version,
    }, actor),
    () => 'Agent trajectory recorded',
  )
  const canOperate = actor.role === 'sre' || actor.role === 'platform'
  const level = status.data?.killSwitch ? 'L0' : status.data?.autonomy
  const takenOver = !!incident.labels?.agent_operator_takeover
  const stopped = !!incident.labels?.agent_refresh_stopped
  return (
    <Panel title="Agent trajectory" description="The bounded agent can publish a refreshed fixture observation. Simulated Git rollback still requires separate approval.">
      <div className="space-y-4 text-sm">
        {level ? <Pill>{level}</Pill> : null}
        {pending ? <p className="text-muted-foreground">Pending exact approval for {pendingRoute || 'all routes'}.</p> : null}
        {canOperate && !takenOver && !stopped && incident.status !== 'RESOLVED' ? (
          <div className="space-y-3">
            <label className="grid max-w-lg gap-1">Refresh scope
              <select value={selectedRoute} onChange={(e) => setRoute(e.target.value)} className="min-w-0 rounded-md border bg-card px-2 py-1.5">
                <option value="">All routes</option>
                {routes.filter(Boolean).map((entry) => <option key={entry} value={entry}>{entry}</option>)}
              </select>
            </label>
            <label className="grid max-w-lg gap-1">Agent control note
              <Input value={note} onChange={(e) => setNote(e.target.value)} maxLength={1500} />
            </label>
            <div className="flex flex-wrap gap-2">
              <Button disabled={run.isPending || !level || (pending && selectedRoute !== pendingRoute && !note.trim())} onClick={() => run.mutate('run')}>Run bounded agent</Button>
              {actor.role === 'platform' && pending && selectedRoute === pendingRoute && (level === 'L2' || level === 'L3') ? (
                <Button variant="outline" disabled={run.isPending} onClick={() => run.mutate('approve')}>Approve exact refresh</Button>
              ) : null}
              <Button variant="outline" disabled={!note.trim() || run.isPending} onClick={() => run.mutate('takeover')}>Take over agent</Button>
            </div>
          </div>
        ) : null}
        {run.isError ? <ErrorState title={describeError(run.error).title} detail={describeError(run.error).detail} /> : null}
        {runs.length ? <ol className="space-y-2">
          {runs.map((event) => (
            <li key={event.id} className="rounded-md border px-3 py-2">
              <p className="font-medium capitalize">{String(event.data?.outcome ?? 'Recorded')}</p>
              <p className="text-muted-foreground">{event.note}</p>
              <p className="text-xs text-muted-foreground">{event.actor} · {bstDateTime(event.at)}</p>
              <details className="mt-1">
                <summary className="cursor-pointer text-primary">Replay steps and guard decisions</summary>
                <pre className="mt-2 whitespace-pre-wrap break-all text-xs">{JSON.stringify(event.data, null, 2)}</pre>
              </details>
            </li>
          ))}
        </ol> : <p className="text-muted-foreground">No agent runs recorded yet.</p>}
      </div>
    </Panel>
  )
}

function LogAnalysis({ incident, backend, observation, onCandidate }: { incident: string; backend: Backend; observation: BackendObservation; onCandidate: (available: boolean) => void }) {
  const { actor } = useSession()
  const logs = observation.fixture_logs ?? []
  const analyze = useOpsMutation(() => backend.readLogs(incident, logs, actor), (result) => {
    onCandidate(!!configCandidate(result, observation))
    return null
  })
  const result = analyze.data
  const reading = result?.reading
  const candidate = result ? configCandidate(result, observation) : null
  const evidence = new Set(reading?.evidence_ids ?? [])
  const counterEvidence = new Set(reading?.counter_evidence_ids ?? [])
  const source = result?.decided_by === 'ai' && result?.adapter !== 'recorded' ? 'Live model' : result?.adapter === 'recorded' ? 'Recorded model answer' : 'Rules'

  return (
    <Panel title="Proxy log analysis" description="Advisory reading of the backend fixture logs. This analysis does not change incident state."
      actions={<Button size="sm" onClick={() => { onCandidate(false); analyze.mutate(undefined) }} disabled={analyze.isPending}>{analyze.isPending ? 'Analyzing…' : 'Analyze proxy logs'}</Button>}>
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
            <section aria-label="Configuration-change correlation" className="space-y-2 rounded-md border p-3 text-sm">
              <h3 className="font-medium">Configuration-change correlation</h3>
              {candidate ? (
                <>
                  <p className="text-muted-foreground">Candidate for human review. The source-side overflow log, counter, and matching trace agree.</p>
                  <KeyValue items={[
                    ['Object', `${candidate.changes[0].object_kind}/${candidate.changes[0].object_name}`],
                    ['Revision', `${candidate.changes[0].commit_sha} · ${candidate.changes[0].author}`],
                    ['Synced', bstDateTime(candidate.changes[0].synced_at)],
                    ...candidate.changes.map((change): [string, string] => [change.field, `${change.previous_value} → ${change.current_value}`]),
                    ['Evidence', `${candidate.log.id} · ${candidate.metric.id} · ${candidate.span.id}`],
                  ]} />
                  <details><summary className="cursor-pointer">Inspect counter, span and revisions</summary>
                    <pre className="mt-2 whitespace-pre-wrap break-all text-xs">{JSON.stringify({ metric: candidate.metric, span: candidate.span, revisions: candidate.changes }, null, 2)}</pre>
                  </details>
                </>
              ) : <p className="text-muted-foreground">No configuration change attributed. A unique prior sync, matching overflow telemetry, and a conclusive log reading are required.</p>}
            </section>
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

function FixtureWorkflow({ incident, backend, history, observation, candidate }: {
  incident: BackendIncident; backend: Backend; history: HistoryEvent[]; observation?: BackendObservation; candidate: boolean
}) {
  const { actor } = useSession()
  const paused = useStatus().data?.killSwitch
  const [note, setNote] = useState('')
  const change = useOpsMutation(
    ({ step, input }: { step: FixtureWorkflowStep; input: FixtureWorkflowInput }) => backend.fixtureWorkflow(incident.id, step, input, actor),
    (result) => result.replayed ? 'Replay suppressed: the simulated action ran once.' : `Recorded · ${result.incident.status.toLowerCase().replaceAll('_', ' ')}`,
  )
  const submit = (step: FixtureWorkflowStep, input: Omit<FixtureWorkflowInput, 'expected_version'> = {}, version = incident.version) =>
    change.mutate({ step, input: { ...input, expected_version: version } })
  const canOperate = actor.role === 'sre' || actor.role === 'platform'
  const cause = history.findLast((event) => event.type === 'cause_attributed')?.data?.fixture_cause as
    { changes: ConfigRevision[]; evidence: string[]; adapter: string } | undefined
  const plan = history.findLast((event) => event.type === 'plan_proposed')?.data?.fixture_plan as
    { id: string; changes: ConfigRevision[]; checks: string[] } | undefined
  const execution = history.findLast((event) => event.type === 'action_executed')?.data
  const refusal = history.findLast((event) => event.type === 'action_refused')
  const reviewing = ['DETECTED', 'ATTRIBUTING', 'NEEDS_REVIEW'].includes(incident.status)
  const needsSafetyReview = observation?.fixture_evidence?.controllers?.some((entry) => entry.self_heal) ||
    observation?.fixture_evidence?.config_revisions?.some((entry) => entry.is_emergency) ||
    !!observation?.fixture_evidence?.remediation_attempt
  const replayVersion = execution?.request_version

  return (
    <Panel title="Attribution and remediation" description="Confirmed decisions persist in the audit log. Rollback changes fixture state only.">
      <div className="space-y-4 text-sm">
        {cause ? <KeyValue items={[
          ['Confirmed revision', cause.changes[0]?.commit_sha],
          ['Evidence', cause.evidence.join(' · ')],
          ['Log reader', cause.adapter],
        ]} /> : null}
        {reviewing && canOperate ? (
          <div className="space-y-2">
            {!candidate ? <p className="text-muted-foreground">Analyze the proxy logs to review a configuration candidate.</p> : null}
            <label className="grid max-w-lg gap-1">Attribution review note
              <Textarea value={note} onChange={(event) => setNote(event.target.value)} maxLength={1500} />
            </label>
            <div className="flex flex-wrap gap-2">
              <Button disabled={!candidate || change.isPending} onClick={() => submit('attribution', { decision: 'confirmed', note })}>Confirm attribution</Button>
              <Button variant="outline" disabled={!note.trim() || change.isPending} onClick={() => submit('attribution', { decision: 'rejected', note })}>Record insufficient evidence</Button>
              {needsSafetyReview && incident.status === 'NEEDS_REVIEW' ? <Button variant="outline" disabled={change.isPending} onClick={() => submit('plans')}>Check remediation safety</Button> : null}
            </div>
          </div>
        ) : null}
        {canOperate && (incident.status === 'ATTRIBUTED' || incident.status === 'PLANNING') ? (
          <Button disabled={change.isPending} onClick={() => submit('plans')}>Propose simulated rollback</Button>
        ) : null}
        {plan ? (
          <div className="space-y-2 rounded-md border p-3">
            <p className="font-medium">Recovery ladder · Rollback</p>
            <ul className="list-disc space-y-1 pl-5">{plan.changes.map((entry) => (
              <li key={entry.field}><span className="font-mono break-all">{entry.field}</span> · {entry.current_value} → {entry.previous_value}</li>
            ))}</ul>
            <ul className="list-disc pl-5 text-muted-foreground">{plan.checks.map((check) => <li key={check}>{check}</li>)}</ul>
            {incident.status === 'AWAITING_APPROVAL' ? actor.role === 'platform' ? (
              <div className="flex flex-wrap gap-2">
                <Button disabled={change.isPending} onClick={() => submit('approvals', { action_id: plan.id, decision: 'approved' })}>Approve rollback</Button>
                <Button variant="outline" disabled={change.isPending} onClick={() => submit('approvals', { action_id: plan.id, decision: 'rejected' })}>Reject rollback</Button>
              </div>
            ) : <p className="text-muted-foreground">The platform engineer must approve this change.</p> : null}
            {canOperate && incident.status === 'EXECUTING' ? (
              <Button disabled={change.isPending || paused === true} onClick={() => submit('actions', { action_id: plan.id })}>Run simulated rollback</Button>
            ) : null}
            {canOperate && execution?.action_id === plan.id && typeof replayVersion === 'number' && incident.status === 'VERIFYING' ? (
              <Button variant="outline" disabled={change.isPending} onClick={() => submit('actions', { action_id: plan.id }, replayVersion)}>Replay same action</Button>
            ) : null}
          </div>
        ) : null}
        {refusal && incident.status === 'ESCALATED' ? <p className="font-medium text-warning">{refusal.note}</p> : null}
        {paused && incident.status === 'EXECUTING' ? <p className="text-warning">Release the kill switch before running remediation.</p> : null}
        {change.isError ? <ErrorState title={describeError(change.error).title} detail={describeError(change.error).detail} /> : null}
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
  const [candidate, setCandidate] = useState(false)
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
        </Panel>
        {observation.isError ? <ErrorState title={describeError(observation.error).title} /> : observation.data ? (
          <LiveObservation indicator={observation.data.indicator} routes={observation.data.routes} title="Scenario observation under current policy" />
        ) : observation.isLoading ? <LoadingRows rows={3} /> : null}
        {observation.data?.fixture_logs?.length ? <LogAnalysis incident={id} backend={backend} observation={observation.data} onCandidate={setCandidate} /> : null}
        {incident.source === 'detector' && incident.scenario_id ? (
          <>
            <FixtureWorkflow incident={incident} backend={backend} history={history.data ?? []} observation={observation.data} candidate={candidate} />
            <BoundedAgent incident={incident} backend={backend} routes={Object.keys(observation.data?.routes ?? {})} history={history.data ?? []} />
          </>
        ) : null}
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
                  {event.data && Object.keys(event.data).length ? (
                    <details className="mt-2">
                      <summary className="cursor-pointer text-xs font-medium text-primary">Decision evidence and guard checks</summary>
                      <pre className="mt-2 whitespace-pre-wrap break-all text-xs text-muted-foreground">{JSON.stringify(event.data, null, 2)}</pre>
                    </details>
                  ) : null}
                </li>
              ))}
            </ol>
          ) : <p className="p-4 text-sm text-muted-foreground">No events recorded yet.</p>}
        </Panel>
      </div>
    </>
  )
}
