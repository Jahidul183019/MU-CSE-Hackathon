import { useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight, CircleCheck, Plus } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { ErrorState, LoadingRows, Panel } from '@/components/ops/panel'
import { SeverityBadge, StatusBadge } from '@/components/ops/badges'
import { useSession } from '@/app/session'
import { useAudit, useIncident, useIncidents, useSlo, useStatus } from '@/app/queries'
import { describeError } from '@/api/errors'
import { ago, bstTime, burn, int, objectiveLabel, pct, rate } from '@/lib/format'
import { cn } from '@/lib/utils'
import { IncidentTable } from './incident-table'

/** The four questions an on-call engineer asks first, answered for one incident. */
function NeedsAttention({ id }: { id: string }) {
  const q = useIncident(id)
  if (q.isError) {
    const error = describeError(q.error)
    return <ErrorState title={error.title} detail={error.detail} />
  }
  const inc = q.data
  if (!inc) return <LoadingRows rows={3} />
  const primary = inc.plan?.actions.find((a) => a.ladderLevel !== 'refresh' && a.ladderLevel !== 'escalate')
  const answers: [string, ReactNode][] = [
    [
      'Impact',
      inc.indicator.pages ? (
        <>
          <span className="font-mono text-critical tabular">{rate(inc.indicator.visibleErrorRate)}</span> of user requests failing; burn{' '}
          <span className="font-mono tabular">{burn(inc.indicator.singleWindowBurn)}</span> over 5 min
        </>
      ) : (
        <>
          Not paging. Edge error rate <span className="font-mono tabular">{rate(inc.indicator.visibleErrorRate)}</span>; dashboard reads{' '}
          <span className="font-mono tabular">{rate(inc.indicator.rawErrorRate)}</span>
        </>
      ),
    ],
    [
      'Cause',
      inc.attribution.state === 'attributed' ? (
        <>
          <span className="font-mono text-[13px]">{inc.attribution.object}</span>
          {inc.attribution.changes.length ? (
            <span className="block text-muted-foreground">{inc.attribution.changes.map((c) => `${c.field.split('.').pop()} ${c.previousValue} → ${c.currentValue}`).join(', ')}</span>
          ) : null}
        </>
      ) : (
        <span className="text-warning">Not proven; sent for human review</span>
      ),
    ],
    ['Proposed action', primary ? `${primary.title} (${primary.ladderLevel.replace(/_/g, ' ')})` : 'Observe only'],
    [
      'Waiting on',
      primary?.verdict === 'refused'
        ? `Refused by policy: ${primary.verdictReason}`
        : primary?.verdict === 'needs-approval'
          ? `Approval. ${primary.verdictReason}`
          : inc.status === 'NEEDS_REVIEW'
            ? 'Operator review'
            : 'No approval pending',
    ],
  ]
  return (
    <div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <span className="font-mono text-xs text-muted-foreground">{inc.id}</span>
        <h3 className="text-[15px] font-semibold">{inc.title}</h3>
        <div className="flex items-center gap-1.5">
          <SeverityBadge severity={inc.severity} />
          <StatusBadge status={inc.status} />
        </div>
        <span className="text-xs text-muted-foreground">detected {ago(inc.detectedAt)}</span>
      </div>
      <dl className="mt-4 grid gap-px overflow-hidden rounded-md border bg-border sm:grid-cols-2">
        {answers.map(([k, v]) => (
          <div key={k} className="bg-card px-3.5 py-3">
            <dt className="text-xs text-muted-foreground">{k}</dt>
            <dd className="mt-1 text-[13px] leading-relaxed">{v}</dd>
          </div>
        ))}
      </dl>
    </div>
  )
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-4 py-2 text-[13px]">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 truncate text-right">{children}</dd>
    </div>
  )
}

function Dot({ tone }: { tone: 'good' | 'warning' | 'critical' | 'neutral' }) {
  return <span className={cn('mr-1.5 inline-block size-1.5 -translate-y-px rounded-full', tone === 'good' ? 'bg-good' : tone === 'warning' ? 'bg-warning' : tone === 'critical' ? 'bg-critical' : 'bg-faint')} aria-hidden />
}

const EVENT_LABEL: Record<string, string> = {
  incident_detected: 'Detected',
  indicator_computed: 'Indicator computed',
  cause_attributed: 'Cause attributed',
  cause_declined: 'Attribution declined',
  severity_changed: 'Severity changed',
  plan_proposed: 'Plan proposed',
  approval_requested: 'Approval requested',
  action_executed: 'Action executed',
  action_replayed: 'Replay absorbed',
  action_refused: 'Action refused',
  recovery_verified: 'Recovery verified',
  incident_resolved: 'Resolved',
  incident_escalated: 'Escalated',
  status_changed: 'Status changed',
  operator_correction: 'Operator correction',
}

export function OverviewPage() {
  const { api } = useSession()
  const live = api.mode === 'live'
  const [queue, setQueue] = useState<'open' | 'review' | 'recent'>('open')
  const incidents = useIncidents()
  const slo = useSlo()
  const status = useStatus()
  const rows = [...(incidents.data ?? [])].sort((a, b) => b.updatedAt.localeCompare(a.updatedAt))
  const open = rows.filter((r) => r.status !== 'RESOLVED')
  const review = open.filter((r) => r.status === 'AWAITING_APPROVAL' || r.status === 'NEEDS_REVIEW' || r.status === 'ESCALATED')
  const queueRows = queue === 'recent' ? rows : queue === 'review' ? review : open
  const consumed = rows.reduce((s, r) => s + (r.budgetConsumedFraction ?? 0), 0)
  const focus = open.find((r) => r.severity === 'SEV-1') ?? review[0] ?? open[0]
  const audit = useAudit(focus?.id ?? rows[0]?.id)
  const budgetUsed = Math.min(100, Math.max(0, consumed * 100))
  const st = status.data
  const events = [...(audit.data ?? [])].sort((a, b) => b.at.localeCompare(a.at)).slice(0, 7)

  return (
    <>
      <header className="mb-6 flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Overview</h1>
          <p className="mt-1 text-sm text-muted-foreground">Kolapata Pay <span aria-hidden>·</span> <span className="font-mono text-xs">payments-api</span></p>
        </div>
        {live ? null : <Button asChild variant="outline">
          <Link to="/lab"><Plus /> Inject scenario</Link>
        </Button>}
      </header>

      <div className="grid items-start gap-5 xl:grid-cols-[minmax(0,1fr)_300px]">
        <div className="min-w-0 space-y-5">
          <Panel
            title="Incident queue"
            bodyClassName="p-0"
            actions={
              <Button variant="ghost" size="sm" asChild>
                <Link to="/incidents">All incidents <ArrowUpRight /></Link>
              </Button>
            }
          >
            <div role="group" aria-label="Incident queue filters" className="flex flex-wrap gap-x-3 border-b px-4 sm:gap-x-5">
              {([
                ['open', 'Open', open.length],
                ['review', 'Needs human', review.length],
                ['recent', 'Recent', rows.length],
              ] as const).map(([value, label, count]) => (
                <button
                  key={value}
                  type="button"
                  aria-pressed={queue === value}
                  onClick={() => setQueue(value)}
                  className={cn(
                    '-mb-px flex min-h-10 items-center gap-1.5 border-b-2 px-0.5 text-xs font-medium transition-colors sm:text-sm',
                    queue === value ? 'border-primary text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground',
                  )}
                >
                  {label}
                  {incidents.data ? <span className="font-mono text-[11px] text-muted-foreground tabular">{int(count)}</span> : null}
                </button>
              ))}
            </div>
            {incidents.isError ? (
              <div className="p-4">
                <ErrorState title={describeError(incidents.error).title} detail={describeError(incidents.error).detail} />
              </div>
            ) : incidents.isLoading ? (
              <div className="p-4"><LoadingRows rows={3} /></div>
            ) : queueRows.length ? (
              <IncidentTable rows={queueRows.slice(0, 6)} compact />
            ) : (
              <div className="flex min-h-36 items-start gap-3 px-4 py-7 sm:px-6">
                <CircleCheck className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden />
                <div>
                  <p className="text-sm font-medium">{queue === 'open' ? 'No open incidents' : queue === 'review' ? 'No incidents need human review' : 'No incidents recorded'}</p>
                  {queue === 'open' && st?.mode === 'preview' ? <p className="mt-1 text-sm text-muted-foreground">Run a scenario to populate the queue.</p> : null}
                </div>
              </div>
            )}
          </Panel>

          {focus && !live ? (
            <Panel
              title="Priority incident"
              actions={
                <Button asChild variant="ghost" size="sm">
                  <Link to={`/incidents/${focus.id}`}>Incident details <ArrowUpRight /></Link>
                </Button>
              }
            >
              <NeedsAttention id={focus.id} />
            </Panel>
          ) : null}
        </div>

        <aside aria-label="Service health and activity" className="min-w-0 space-y-5">
          {live ? null : <Panel title="Error budget" bodyClassName="px-4 pt-3 pb-2">
            <div className="flex items-baseline justify-between">
              <span className="text-2xl font-semibold tracking-tight tabular">{incidents.isSuccess ? pct(1 - budgetUsed / 100, 2) : '—'}</span>
              <span className="text-xs text-muted-foreground">remaining</span>
            </div>
            {incidents.isSuccess ? (
              <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-muted" role="meter" aria-label="Error budget used" aria-valuemin={0} aria-valuemax={100} aria-valuenow={budgetUsed}>
                <div className={cn('h-full rounded-full', consumed > 0.5 ? 'bg-critical' : consumed > 0.05 ? 'bg-warning' : 'bg-primary')} style={{ width: `${budgetUsed}%` }} />
              </div>
            ) : null}
            <dl className="mt-2 divide-y">
              <Row label="Objective">{slo.data ? objectiveLabel(slo.data.objective) : '--'}</Row>
              <Row label="Window">{slo.data ? `${slo.data.windowDays} days` : '--'}</Row>
              <Row label="Policy">
                <Link to="/slo" className="underline-offset-2 hover:underline">
                  {slo.data ? `v${slo.data.version}` : '--'}
                </Link>
              </Row>
            </dl>
          </Panel>}

          <Panel title="Platform" bodyClassName="px-4 py-1">
            <dl className="divide-y">
              <Row label="API">
                <Dot tone={st?.mode === 'live' ? (st.apiHealthy ? 'good' : 'critical') : 'neutral'} />
                {st ? (st.mode === 'live' ? st.instance : 'Preview, in browser') : '--'}
              </Row>
              <Row label="Worker">
                <Dot tone={st?.worker.state === 'up' ? 'good' : st?.worker.state === 'down' ? 'critical' : 'neutral'} />
                {st?.worker.state === 'up' ? `Up, heartbeat ${st.worker.heartbeatAgeSeconds ?? '--'} s` : st?.worker.state === 'down' ? 'Down' : 'Not reported'}
              </Row>
              <Row label="Reasoning">
                <Dot tone={!st ? 'neutral' : st.reasoning.breaker === 'open' ? 'warning' : 'good'} />
                {st ? ({ llm: 'Model', rules: 'Rules fallback', recorded: 'Recorded answers', off: 'Unavailable', fault: 'Fault injected' }[st.reasoning.adapter]) : '--'}
              </Row>
              {live ? <Row label="State store">{st ? (st.storeReachable ? 'Reachable' : 'Unavailable') : '—'}</Row> : <Row label="Autonomy">{st ? st.autonomy : '--'}</Row>}
              {live ? null : <Row label="Kill switch">
                {st?.killSwitch ? (
                  <span className="text-critical">
                    <Dot tone="critical" />
                    On
                  </span>
                ) : (
                  'Off'
                )}
              </Row>}
            </dl>
          </Panel>

          <Panel
            title={live ? "Incident activity" : "Activity"}
            description={live ? focus?.id ?? rows[0]?.id : undefined}
            bodyClassName="p-0"
            actions={
              <Button variant="ghost" size="sm" asChild>
                <Link to="/audit">Audit log</Link>
              </Button>
            }
          >
            {events.length ? (
              <ol className="divide-y">
                {events.map((e) => (
                  <li key={e.id} className="px-4 py-2.5">
                    <div className="flex items-baseline justify-between gap-3 text-[13px]">
                      <span className="font-medium">{EVENT_LABEL[e.type] ?? e.type}</span>
                      <span className="font-mono text-[11px] text-muted-foreground tabular">{bstTime(e.at)}</span>
                    </div>
                    <p className="mt-0.5 line-clamp-2 text-xs leading-relaxed text-muted-foreground">
                      <Link to={`/incidents/${e.entityId}`} className="font-mono text-foreground underline-offset-2 hover:underline">
                        {e.entityId}
                      </Link>{' '}
                      · {e.actor}
                    </p>
                  </li>
                ))}
              </ol>
            ) : (
              <p className="px-4 py-6 text-center text-[13px] text-muted-foreground">No activity yet.</p>
            )}
          </Panel>
        </aside>
      </div>
    </>
  )
}
