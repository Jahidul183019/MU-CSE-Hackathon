import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Activity, Clock3, Download, HeartPulse, Layers, Server, type LucideIcon } from 'lucide-react'
import { advancedApi, pct, type Objective } from '@/api/advanced'
import { describeError } from '@/api/errors'
import { Button } from '@/components/ui/button'
import { Pill } from '@/components/ops/badges'
import { EmptyState, ErrorState, KeyValue, LoadingRows, PageHeader, Panel, Stat } from '@/components/ops/panel'
import { useStatus } from '@/app/queries'
import { useSession } from '@/app/session'
import { cn } from '@/lib/utils'

function ObjectiveCard({ o, title, icon: Icon }: { o: Objective; title: string; icon: LucideIcon }) {
  const measured = !o.no_data && o.total > 0
  const budget = Math.min(100, Math.max(0, o.budget_remaining * 100))
  return (
    <article className="min-w-0 rounded-xl border bg-card p-4 sm:p-5">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="flex items-center gap-2.5">
          <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-surface-raised text-primary">
            <Icon className="size-4" aria-hidden />
          </span>
          <h2 className="text-sm font-semibold">{title}</h2>
        </div>
        {!measured ? <Pill tone="neutral">No data</Pill> : o.met ? <Pill tone="good">Met</Pill> : <Pill tone="critical">Below objective</Pill>}
      </div>
      <div className="mt-4 flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <span className="font-display text-3xl font-semibold tracking-tight tabular">{measured ? pct(o.ratio) : '—'}</span>
        <span className="text-xs text-muted-foreground">Target {pct(o.objective, o.objective === 1 ? 0 : 2)}</span>
      </div>
      {measured && o.objective < 1 ? (
        <div className="mt-4 space-y-1.5">
          <div className="flex justify-between gap-2 text-xs text-muted-foreground">
            <span>Error budget remaining</span>
            <span className={cn('font-medium tabular', o.budget_remaining < 0 && 'text-critical')}>{pct(o.budget_remaining, 0)}</span>
          </div>
          <div role="meter" aria-label={`${title} error budget remaining`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={budget}
            aria-valuetext={pct(o.budget_remaining, 0)} className="h-1.5 overflow-hidden rounded-full bg-surface-raised">
            <div className={cn('h-full rounded-full motion-safe:transition-[width]', o.met ? 'bg-good' : 'bg-critical')} style={{ width: `${budget}%` }} />
          </div>
        </div>
      ) : null}
      <p className="mt-3 text-xs leading-relaxed text-muted-foreground">{o.definition}</p>
    </article>
  )
}

function SloAsCode() {
  const [format, setFormat] = useState<'openslo' | 'prometheus'>('openslo')
  const q = useQuery({ queryKey: ['slo-export', format], queryFn: () => advancedApi.exportSlo(format), staleTime: 30_000 })
  return (
    <Panel title="SLO export" description="Download the saved payments-api policy.">
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <div role="group" aria-label="Export format" className="flex flex-wrap gap-1">
          <Button size="sm" variant={format === 'openslo' ? 'secondary' : 'ghost'} aria-pressed={format === 'openslo'} onClick={() => setFormat('openslo')}>OpenSLO</Button>
          <Button size="sm" variant={format === 'prometheus' ? 'secondary' : 'ghost'} aria-pressed={format === 'prometheus'} onClick={() => setFormat('prometheus')}>Prometheus rules</Button>
        </div>
        {q.data ? <Button size="sm" variant="outline" asChild className="sm:ml-auto">
          <a download={format === 'openslo' ? 'payments-api.openslo.yaml' : 'payments-api.rules.yaml'} href={`data:text/yaml;charset=utf-8,${encodeURIComponent(q.data)}`}><Download aria-hidden /> Download YAML</a>
        </Button> : null}
      </div>
      {q.isError ? <ErrorState title={describeError(q.error).title} detail={describeError(q.error).detail} /> : null}
      {q.isLoading ? <LoadingRows rows={4} /> : null}
      {q.data ? <pre tabIndex={0} aria-label="SLO YAML preview" className="max-h-72 overflow-auto rounded-lg border bg-surface-raised p-3 font-mono text-xs leading-relaxed">{q.data}</pre> : null}
    </Panel>
  )
}

export function PlatformPage() {
  const { api } = useSession()
  const status = useStatus()
  const q = useQuery({ queryKey: ['platform-slo'], queryFn: advancedApi.platformSlo, enabled: api.mode === 'live', refetchInterval: 5000 })
  const r = q.data?.report
  const dms = r?.dead_mans_switch
  return (
    <>
      <PageHeader
        title="Platform health"
        description="Monitor API availability, latency, and the worker heartbeat. Updates every five seconds."
        actions={r ? <span role="status">{q.isError ? <Pill tone="warning" dot>Last reading</Pill> : r.healthy ? <Pill tone="good" dot>Healthy</Pill> : <Pill tone="critical" dot>Needs attention</Pill>}</span> : undefined}
      />
      {api.mode !== 'live' ? (
        <EmptyState title="Requires the live backend">The platform's own SLO is measured by the Go API. Open the console against it to see this page.</EmptyState>
      ) : null}
      {q.isError ? <ErrorState title={describeError(q.error).title} detail={describeError(q.error).detail} /> : null}
      {q.isLoading ? <LoadingRows rows={6} /> : null}
      {r ? (
        <div className="space-y-5">
          {r.findings?.length ? (
            <div role="status" className="rounded-lg border border-warning/30 bg-warning-soft px-4 py-3 text-sm">
              <p className="font-medium">Findings</p>
              <ul className="mt-1 list-disc pl-5 text-[13px] text-muted-foreground">{r.findings.map((f) => <li key={f}>{f}</li>)}</ul>
            </div>
          ) : null}
          <div className="grid gap-4 lg:grid-cols-3">
            <ObjectiveCard title="API availability" icon={Activity} o={r.availability} />
            <ObjectiveCard title="API latency" icon={Clock3} o={r.latency} />
            {r.outbox_freshness ? <ObjectiveCard title="Outbox freshness" icon={Layers} o={r.outbox_freshness} /> : null}
          </div>
          {dms ? (
            <Panel
              title={<span className="flex items-center gap-2"><HeartPulse className="size-4 text-primary" aria-hidden /> Worker heartbeat</span>}
              description="The dead-man’s switch alerts when a heartbeat stops."
              actions={dms.firing ? <Pill tone="critical" dot>Firing</Pill> : <Pill tone="good" dot>Reporting</Pill>}
            >
              <div className="grid gap-4 sm:grid-cols-3">
                <Stat label="Last worker heartbeat" value={dms.state === 'alive' || dms.state === 'stale' ? `${dms.age_seconds.toFixed(1)} s ago` : 'Unavailable'} tone={dms.firing ? 'critical' : 'good'} sub={`fires after ${dms.max_seconds} s`} />
                <Stat label="Queue depth" value={status.data?.worker.queueDepth ?? '--'} sub="pending outbox messages" />
                <Stat label="Served by" value={q.data?.instance ?? '--'} sub="each instance measures its own counters" />
              </div>
              <KeyValue className="mt-4" items={[
                ['Reason', dms.reason],
                ['Alert rule', <code key="r" className="font-mono text-xs break-all">{dms.alert_rule}</code>],
                ['If it fires', dms.consequence],
              ]} />
            </Panel>
          ) : null}
          <SloAsCode />
          <p className="flex items-start gap-2 text-xs text-muted-foreground"><Server className="size-3.5 shrink-0" aria-hidden /> {r.label}</p>
        </div>
      ) : null}
    </>
  )
}
