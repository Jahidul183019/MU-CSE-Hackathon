import { useNavigate } from 'react-router'
import { Lock, Play, RotateCcw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { EmptyState, ErrorState, LoadingRows, PageHeader, Panel } from '@/components/ops/panel'
import { useOpsMutation, useScenarios } from '@/app/queries'
import { useSession } from '@/app/session'
import { describeError } from '@/api/errors'
import type { ScenarioInfo } from '@/api/types'

const DECISION = ['', 'Is it burning?', 'What is broken?', 'Human or auto?']

function ScenarioRow({ s, onInject, busy }: { s: ScenarioInfo; onInject: () => void; busy: boolean }) {
  return (
    <li>
      <article className="grid gap-3 px-4 py-3.5 sm:grid-cols-[2rem_minmax(0,1fr)_auto] sm:items-center sm:gap-4">
        <span className="flex size-7 items-center justify-center rounded-md border bg-surface-raised font-mono text-xs font-medium">{s.id}</span>
        <div className="min-w-0">
          <h3 className="text-sm font-medium">{s.title}</h3>
          <p className="mt-0.5 text-[13px] leading-relaxed text-muted-foreground">{s.summary}</p>
          <div className="mt-2 flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
            {s.requirements.map((r) => (
              <span key={r} className="rounded-[4px] border px-1 font-mono text-[10px] leading-4">
                {r}
              </span>
            ))}
            {s.decisions.length ? <span className="ml-1">{s.decisions.map((d) => DECISION[d]).join(' · ')}</span> : null}
          </div>
        </div>
        <div className="flex items-center gap-3 sm:justify-end">
          {s.available ? (
            <Button size="sm" variant="outline" onClick={onInject} disabled={busy} aria-label={`Inject scenario ${s.id}`}>
              <Play /> Inject
            </Button>
          ) : (
            <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
              <Lock className="size-3.5" aria-hidden /> Live backend
            </span>
          )}
        </div>
      </article>
    </li>
  )
}

export function LabPage() {
  const { api, actor } = useSession()
  const navigate = useNavigate()
  const q = useScenarios()
  const inject = useOpsMutation(
    (id: string) => api.injectScenario(id, actor),
    (inc) => `${inc.id} created from scenario ${inc.scenarioId}: ${inc.severity}, ${inc.status.replace(/_/g, ' ').toLowerCase()}`,
  )
  const reset = useOpsMutation(
    () => api.reset(),
    () => 'Demo state reset',
  )
  const part1 = q.data?.filter((s) => s.available) ?? []
  const part2 = q.data?.filter((s) => !s.available) ?? []

  if (api.mode === 'live') return (
    <>
      <PageHeader title="Scenario Lab" />
      <EmptyState title="Scenario replay is unavailable on this backend">
        The current Go backend has scaffolded the scenario routes. Fixture replay is available in preview mode.
      </EmptyState>
    </>
  )

  return (
    <>
      <PageHeader
        title="Scenario Lab"
        description="Replay a fixture as an injected fault. Detection, attribution and the safety decision then run on their own."
        actions={
          <Button variant="outline" onClick={() => reset.mutate(undefined)} disabled={reset.isPending}>
            <RotateCcw /> Reset demo state
          </Button>
        }
      />
      {q.isError ? <ErrorState title={describeError(q.error).title} /> : null}
      {q.isLoading ? <LoadingRows rows={6} /> : null}

      {part1.length ? (
        <Panel title="Baseline scenarios" tag="R1-R6" description="Five-minute windows at 100 requests per second, corrected readings" bodyClassName="p-0">
          <ul className="divide-y">
            {part1.map((s) => (
              <ScenarioRow
                key={s.id}
                s={s}
                busy={inject.isPending}
                onInject={() =>
                  inject.mutate(s.id, {
                    onSuccess: (inc) => navigate(`/incidents/${inc.id}`),
                  })
                }
              />
            ))}
          </ul>
        </Panel>
      ) : null}

      {part2.length ? (
        <Panel className="mt-6" title="Advanced scenarios" tag="R7-R17" description="72-hour counters, OTLP traces and logs, four change sources and the agentic fault set" bodyClassName="p-0">
          <ul className="divide-y">
            {part2.map((s) => (
              <ScenarioRow key={s.id} s={s} busy onInject={() => undefined} />
            ))}
          </ul>
        </Panel>
      ) : null}
    </>
  )
}
