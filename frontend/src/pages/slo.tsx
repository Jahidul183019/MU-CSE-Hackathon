import { useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Save, Undo2 } from 'lucide-react'
import type { BurnPolicy, SloConfig } from '@/api/types'
import { previewIndicator } from '@/api/client'
import { describeError } from '@/api/errors'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { Pill } from '@/components/ops/badges'
import { ErrorState, KeyValue, LoadingRows, PageHeader, Panel, Stat } from '@/components/ops/panel'
import { useBackendObservation, useOpsMutation, useScenarios, useSlo } from '@/app/queries'
import { useSession } from '@/app/session'
import { bstDateTime, burn, objectiveLabel, pct, rate } from '@/lib/format'

const PRESETS = [0.999, 0.995, 0.99]

function Comparison({ draft, saved, scenarioId }: { draft: SloConfig; saved: SloConfig; scenarioId: string }) {
  const before = useQuery({ queryKey: ['preview-ind', scenarioId, saved], queryFn: () => previewIndicator(scenarioId, saved) })
  const after = useQuery({ queryKey: ['preview-ind', scenarioId, draft], queryFn: () => previewIndicator(scenarioId, draft) })
  if (!before.data || !after.data) return <LoadingRows rows={3} />
  const rows: [string, string, string][] = [
    ['Edge SLI', pct(before.data.sli, 3), pct(after.data.sli, 3)],
    ['User-visible error rate', rate(before.data.visibleErrorRate), rate(after.data.visibleErrorRate)],
    ['Burn (5 min)', burn(before.data.singleWindowBurn), burn(after.data.singleWindowBurn)],
    ['Budget remaining', pct(before.data.budget.remainingFraction, 2), pct(after.data.budget.remainingFraction, 2)],
    ['Tiers firing', before.data.tiers.filter((t) => t.fires).map((t) => t.tier).join(', ') || 'none', after.data.tiers.filter((t) => t.fires).map((t) => t.tier).join(', ') || 'none'],
    ['Pages', before.data.pages ? 'Yes' : 'No', after.data.pages ? 'Yes' : 'No'],
  ]
  return (
    <table className="w-full text-sm">
      <caption className="sr-only">Indicator with the saved and the draft configuration</caption>
      <thead>
        <tr className="border-b bg-surface-raised text-left text-xs text-muted-foreground">
          <th className="py-2 pr-3 font-medium">Scenario {scenarioId}</th>
          <th className="py-2 pr-3 text-right font-medium">Saved v{saved.version}</th>
          <th className="py-2 text-right font-medium">Draft</th>
        </tr>
      </thead>
      <tbody>
        {rows.map(([k, a, b]) => (
          <tr key={k} className="border-b last:border-0">
            <td className="py-2 pr-3">{k}</td>
            <td className="py-2 pr-3 text-right font-mono tabular text-muted-foreground">{a}</td>
            <td className={`py-2 text-right font-mono tabular ${a !== b ? 'font-medium text-warning' : ''}`}>{b}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

export function SloPage() {
  const { api, actor } = useSession()
  const live = api.mode === 'live'
  const canEdit = !live || actor.role === 'sre' || actor.role === 'platform'
  const q = useSlo()
  const scenarios = useScenarios()
  const [draft, setDraft] = useState<SloConfig | null>(null)
  const [scenarioId, setScenarioId] = useState('A')
  const [objectiveText, setObjectiveText] = useState('')
  const observation = useBackendObservation(scenarioId, q.data?.version)
  const indicator = observation.data?.indicator

  // Reset the draft whenever a new saved config arrives (adjusting state during render, not in an effect).
  const [syncedFrom, setSyncedFrom] = useState<SloConfig | undefined>(undefined)
  if (q.data && q.data !== syncedFrom) {
    setSyncedFrom(q.data)
    setDraft(q.data)
    setObjectiveText((q.data.objective * 100).toString())
  }

  const save = useOpsMutation(
    (d: SloConfig) => api.updateSlo(d, actor),
    (c) => `Saved v${c.version}: the saved policy is used for subsequent SLI calculations`,
  )
  const dirty = useMemo(() => JSON.stringify(draft) !== JSON.stringify(q.data), [draft, q.data])

  if (q.isError) return <ErrorState title={describeError(q.error).title} />
  if (!draft || !q.data) return <LoadingRows rows={6} />

  const objectiveValid = draft.objective > 0.5 && draft.objective < 1
  const setObjective = (pctValue: number) => {
    setObjectiveText(String(pctValue))
    setDraft({ ...draft, objective: pctValue / 100 })
  }

  return (
    <>
      <PageHeader
        title="SLO and policy"
        description={live ? "Save the policy to recalculate the selected fixture on the live server." : "Edit the objective, budget window and exclusions to recompute the indicator."}
        actions={
          <>
            <Button
              variant="ghost"
              onClick={() => {
                setDraft(q.data)
                setObjectiveText((q.data.objective * 100).toString())
              }}
              disabled={!dirty}
            >
              <Undo2 /> Discard
            </Button>
            <Button onClick={() => save.mutate(draft)} disabled={!canEdit || !dirty || !objectiveValid || save.isPending}>
              <Save /> Save and recompute
            </Button>
          </>
        }
      />

      {!canEdit ? <p className="mb-4 text-sm text-muted-foreground">Choose an SRE or platform engineer to save changes.</p> : null}
      <div className="grid gap-6 xl:grid-cols-2">
        <div className="min-w-0 space-y-6">
          <Panel title={`Objective for ${draft.service}`} tag="R1" description={`Version ${q.data.version}, last changed by ${q.data.updatedBy} at ${bstDateTime(q.data.updatedAt)}`}>
            <div className="grid gap-5 sm:grid-cols-2">
              <div>
                <Label htmlFor="objective" className="text-xs text-muted-foreground">
                  Objective (%)
                </Label>
                <Input
                  id="objective"
                  inputMode="decimal"
                  className="mt-1.5 font-mono"
                  value={objectiveText}
                  aria-invalid={!objectiveValid}
                  onChange={(e) => {
                    setObjectiveText(e.target.value)
                    const v = Number(e.target.value)
                    if (!Number.isNaN(v)) setDraft({ ...draft, objective: v / 100 })
                  }}
                />
                {!objectiveValid ? <p className="mt-1 text-xs text-critical">Enter a value above 50 and below 100, for example 99.9</p> : null}
                <ToggleGroup type="single" className="mt-2" value={String(draft.objective)} onValueChange={(v) => v && setObjective(Number(v) * 100)}>
                  {PRESETS.map((p) => (
                    <ToggleGroupItem key={p} value={String(p)} size="sm" className="font-mono text-xs">
                      {objectiveLabel(p)}
                    </ToggleGroupItem>
                  ))}
                </ToggleGroup>
              </div>
              <div>
                <Label htmlFor="window" className="text-xs text-muted-foreground">
                  Error budget window (days)
                </Label>
                <Input
                  id="window"
                  type="number"
                  min={1}
                  max={90}
                  className="mt-1.5 font-mono"
                  value={draft.windowDays}
                  onChange={(e) => setDraft({ ...draft, windowDays: Math.max(1, Math.round(Number(e.target.value) || 1)) })}
                />
                <p className="mt-1.5 text-xs text-muted-foreground">Allowed error rate {rate(1 - draft.objective)}</p>
              </div>
            </div>
          </Panel>

          <Panel title="Exclusion rules" description="Switch a rule off to see the indicator a naive dashboard would compute">
            <ul className="divide-y">
              {draft.exclusions.map((e, i) => (
                <li key={e.id} className="flex items-center justify-between gap-4 py-3 first:pt-0 last:pb-0">
                  <div>
                    <div className="text-sm font-medium">{e.label}</div>
                    <div className="font-mono text-xs text-muted-foreground">{e.match}</div>
                  </div>
                  <Switch
                    checked={e.enabled}
                    aria-label={`${e.label} exclusion`}
                    onCheckedChange={(on) => setDraft({ ...draft, exclusions: draft.exclusions.map((x, j) => (j === i ? { ...x, enabled: on } : x)) })}
                  />
                </li>
              ))}
            </ul>
          </Panel>

          <Panel title="Burn ladder" description="Fixed by the statement. All four tiers produce a visible, recorded decision.">
            <div className="overflow-x-auto"><table className="w-full text-sm">
              <thead>
                <tr className="border-b bg-surface-raised text-left text-xs text-muted-foreground">
                  <th className="py-2 pr-3 font-medium">Tier</th>
                  <th className="py-2 pr-3 font-medium">Long window</th>
                  <th className="py-2 pr-3 font-medium">Short window</th>
                  <th className="py-2 text-right font-medium">Threshold</th>
                </tr>
              </thead>
              <tbody>
                {draft.ladder.map((t) => (
                  <tr key={t.tier} className="border-b last:border-0">
                    <td className="py-2 pr-3">{t.tier}</td>
                    <td className="py-2 pr-3 font-mono">{t.long}</td>
                    <td className="py-2 pr-3 font-mono">{t.short}</td>
                    <td className="py-2 text-right font-mono tabular">{burn(t.factor)}</td>
                  </tr>
                ))}
              </tbody>
            </table></div>
            <div className="mt-4">
              <Label className="text-xs text-muted-foreground">Windows longer than the fixture</Label>
              <ToggleGroup type="single" variant="outline" className="mt-1.5 flex-wrap" value={draft.burnPolicy} onValueChange={(v) => v && setDraft({ ...draft, burnPolicy: v as BurnPolicy })}>
                <ToggleGroupItem value="assume_held" size="sm">
                  Rate held (Appendix C)
                </ToggleGroupItem>
                <ToggleGroupItem value="clean_prior" size="sm">
                  Clean prior (Section 17)
                </ToggleGroupItem>
              </ToggleGroup>
            </div>
          </Panel>
        </div>

        <div className="space-y-6">
          <Panel
            title={live ? "Saved server calculation" : "Effect of the draft"}
            description={live ? (dirty ? 'Save to recalculate with the draft policy.' : `Using saved policy v${q.data.version}`) : dirty ? 'Unsaved changes, computed from the same stored requests' : 'No unsaved changes'}
            actions={
              <Select value={scenarioId} onValueChange={setScenarioId}>
                <SelectTrigger size="sm" className="w-[min(220px,64vw)]" aria-label="Scenario to preview">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {(scenarios.data ?? [])
                    .filter((s) => s.available)
                    .map((s) => (
                      <SelectItem key={s.id} value={s.id}>
                        {s.id} · {s.title}
                      </SelectItem>
                    ))}
                </SelectContent>
              </Select>
            }
          >
            {!live ? <Comparison draft={draft} saved={q.data} scenarioId={scenarioId} /> : observation.isError ? (
              <ErrorState title={describeError(observation.error).title} />
            ) : indicator ? (
              <KeyValue items={[
                ['Edge SLI', pct(indicator.sli, 3)],
                ['User-visible error rate', rate(indicator.visibleErrorRate)],
                ['Burn (5 min)', burn(indicator.singleWindowBurn)],
                ['Page decision', indicator.pages ? 'Pages' : 'No page'],
                ['Policy version', indicator.configVersion],
              ]} />
            ) : <LoadingRows rows={3} />}
          </Panel>

          <Panel title="Safety policy" description="Read by the safety chain on every proposed action">
            <KeyValue
              items={[
                ['Human change hold', `${draft.humanChangeHoldMinutes} minutes`],
                ['Emergency pattern', <span key="p" className="font-mono">{draft.emergencyPattern}</span>],
                ['Self-heal controllers', 'Read from GitOps telemetry (argocd_app_info self_heal)'],
                ['Approver role', 'Platform Engineer'],
                ['Approval timeout', 'Escalates; never auto-approves'],
              ]}
            />
          </Panel>

          <div className="grid grid-cols-2 gap-4 rounded-lg border bg-card p-6">
            <Stat label="Budget per window" value={((1 - draft.objective) * 100 * draft.windowDays * 86400).toLocaleString('en-US', { maximumFractionDigits: 0 })} sub="failures at 100 requests per second" />
            <div className="flex items-end justify-end">
              <Pill tone={dirty ? 'warning' : 'good'}>{dirty ? 'Draft not saved' : `Saved v${q.data.version}`}</Pill>
            </div>
          </div>
        </div>
      </div>
    </>
  )
}
