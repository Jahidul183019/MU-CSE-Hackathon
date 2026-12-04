import { useMemo, useState } from 'react'
import { Link } from 'react-router'
import type { IncidentStatus, Severity } from '@/api/types'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { EmptyState, ErrorState, LoadingRows, PageHeader, Panel } from '@/components/ops/panel'
import { useIncidents } from '@/app/queries'
import { useSession } from '@/app/session'
import { describeError } from '@/api/errors'
import { IncidentTable } from './incident-table'

const SEVERITIES: Severity[] = ['SEV-1', 'SEV-2', 'SEV-3', 'UNATTRIBUTED']
const STATUSES: IncidentStatus[] = ['NEEDS_REVIEW', 'AWAITING_APPROVAL', 'EXECUTING', 'VERIFYING', 'ESCALATED', 'RESOLVED']

export function IncidentsPage() {
  const { api } = useSession()
  const q = useIncidents()
  const [severity, setSeverity] = useState<string>('all')
  const [status, setStatus] = useState<string>('all')
  const rows = useMemo(() => (q.data ?? []).filter((r) => (severity === 'all' || r.severity === severity) && (status === 'all' || r.status === status)), [q.data, severity, status])

  return (
    <>
      <PageHeader title="Incidents" description="Every incident keeps its full history. Linking evidence never removes or re-timestamps an observation." />
      <Panel
        bodyClassName="p-0"
        title={`${rows.length} of ${q.data?.length ?? 0} incidents`}
        actions={
          <>
            <Select value={severity} onValueChange={setSeverity}>
              <SelectTrigger size="sm" className="w-[150px]" aria-label="Filter by severity">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">All severities</SelectItem>
                {SEVERITIES.map((s) => (
                  <SelectItem key={s} value={s}>
                    {s}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Select value={status} onValueChange={setStatus}>
              <SelectTrigger size="sm" className="w-[170px]" aria-label="Filter by status">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">All statuses</SelectItem>
                {STATUSES.map((s) => (
                  <SelectItem key={s} value={s}>
                    {s.replace(/_/g, ' ').toLowerCase().replace(/^\w/, (c) => c.toUpperCase())}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </>
        }
      >
        {q.isError ? (
          <div className="p-4">
            <ErrorState title={describeError(q.error).title} detail={describeError(q.error).detail} />
          </div>
        ) : q.isLoading ? (
          <div className="p-4">
            <LoadingRows />
          </div>
        ) : rows.length ? (
          <IncidentTable rows={rows} />
        ) : (
          <div className="p-4">
            <EmptyState
              title={q.data?.length ? 'No incidents match these filters' : 'No incidents yet'}
              action={
                q.data?.length || api.mode === 'live' ? undefined : (
                  <Button asChild size="sm">
                    <Link to="/lab">Open Scenario Lab</Link>
                  </Button>
                )
              }
            >
              {q.data?.length ? 'Clear a filter to see more.' : api.mode === 'live' ? 'The backend has no incident records yet.' : 'Inject a baseline scenario to create the first incident.'}
            </EmptyState>
          </div>
        )}
      </Panel>
    </>
  )
}
