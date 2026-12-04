import { useMemo, useState } from 'react'
import { Link } from 'react-router'
import { Input } from '@/components/ui/input'
import { SourceBadge } from '@/components/ops/badges'
import { EmptyState, ErrorState, LoadingRows, PageHeader, Panel } from '@/components/ops/panel'
import { useAudit, useIncidents } from '@/app/queries'
import { useSession } from '@/app/session'
import { describeError } from '@/api/errors'
import { bstDateTime } from '@/lib/format'

export function AuditPage() {
  const { api } = useSession()
  const live = api.mode === 'live'
  const incidents = useIncidents()
  const [selected, setSelected] = useState('')
  const incidentId = selected || incidents.data?.[0]?.id
  const q = useAudit(incidentId)
  const [filter, setFilter] = useState('')
  const rows = useMemo(() => {
    const f = filter.trim().toLowerCase()
    return (q.data ?? []).filter((e) => !f || `${e.entityId} ${e.type} ${e.actor} ${e.note}`.toLowerCase().includes(f))
  }, [q.data, filter])

  return (
    <>
      <PageHeader title="Audit log" description={live ? "Append-only decision history for the selected incident." : "Append-only decision history across all incidents."} />
      {live ? (
        <div className="mb-4 flex flex-wrap items-center gap-2 text-sm">
          <label htmlFor="audit-incident">Incident</label>
          <select id="audit-incident" className="max-w-full rounded-md border bg-card px-2 py-1.5" value={incidentId ?? ''} onChange={(e) => setSelected(e.target.value)}>
            {!incidents.data?.length ? <option value="">No incidents</option> : null}
            {incidents.data?.map((incident) => <option key={incident.id} value={incident.id}>{incident.id} · {incident.title}</option>)}
          </select>
        </div>
      ) : null}
      <Panel
        bodyClassName="p-0"
        title={`${rows.length} events`}
        actions={<Input value={filter} onChange={(e) => setFilter(e.target.value)} placeholder="Filter by incident, event, actor or text" className="h-8 w-[300px]" aria-label="Filter audit log" />}
      >
        {q.isError || (live && incidents.isError) ? (
          <div className="p-4">
            <ErrorState title={describeError(q.error ?? incidents.error).title} />
          </div>
        ) : q.isLoading ? (
          <div className="p-4">
            <LoadingRows />
          </div>
        ) : rows.length === 0 ? (
          <div className="p-4">
            <EmptyState title="No events">{live ? "No history was returned for the selected incident." : "Inject a scenario from the Scenario Lab to start the record."}</EmptyState>
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[900px] text-sm">
              <thead>
                <tr className="border-b bg-surface-raised text-left text-xs text-muted-foreground">
                  <th className="py-2 pr-3 pl-4 font-medium">Time (BST)</th>
                  <th className="py-2 pr-3 font-medium">Record</th>
                  <th className="py-2 pr-3 font-medium">Event</th>
                  <th className="py-2 pr-3 font-medium">Decided by</th>
                  <th className="py-2 pr-4 font-medium">Note</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((e) => (
                  <tr key={e.id} className="border-b align-top last:border-0">
                    <td className="py-2.5 pr-3 pl-4 font-mono text-xs whitespace-nowrap text-muted-foreground tabular">{bstDateTime(e.at)}</td>
                    <td className="py-2.5 pr-3">
                      <Link to={`/incidents/${e.entityId}`} className="font-mono text-xs underline-offset-2 hover:underline">
                        {e.entityId}
                      </Link>
                    </td>
                    <td className="py-2.5 pr-3 font-mono text-xs">{e.type}</td>
                    <td className="py-2.5 pr-3">
                      <div className="flex flex-col items-start gap-1">
                        <SourceBadge source={e.source} />
                        <span className="text-xs text-muted-foreground">{e.actor}</span>
                      </div>
                    </td>
                    <td className="py-2.5 pr-4 text-sm leading-snug">{e.note}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
    </>
  )
}
