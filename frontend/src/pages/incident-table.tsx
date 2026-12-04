import { Link } from 'react-router'
import { ChevronRight } from 'lucide-react'
import type { IncidentSummary } from '@/api/types'
import { SeverityBadge, StatusBadge } from '@/components/ops/badges'
import { ago, burn, rate } from '@/lib/format'
import { cn } from '@/lib/utils'

export function IncidentTable({ rows, compact = false }: { rows: IncidentSummary[]; compact?: boolean }) {
  return (
    <div className="overflow-x-auto">
      <table className={cn('w-full text-sm', !compact && 'min-w-[760px]')}>
        <caption className="sr-only">Incidents</caption>
        <thead>
          <tr className="border-b bg-surface-raised text-left text-xs text-muted-foreground">
            <th className="py-2 pr-3 pl-4 font-medium">Incident</th>
            <th className={cn('py-2 pr-3 font-medium', compact && 'hidden md:table-cell')}>Severity</th>
            <th className="py-2 pr-3 font-medium">Status</th>
            {!compact ? <th className="py-2 pr-3 font-medium">Attributed cause</th> : null}
            <th className={cn('py-2 pr-3 text-right font-medium', compact && 'hidden sm:table-cell')}>{compact ? 'User error rate' : 'User-visible'}</th>
            <th className={cn('py-2 pr-3 text-right font-medium', compact && 'hidden lg:table-cell')}>Burn</th>
            {!compact ? <th className="py-2 pr-3 text-right font-medium">Updated</th> : null}
            <th className={cn('w-8', compact && 'hidden sm:table-cell')} />
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.id} className="group relative border-b last:border-0 hover:bg-accent/50">
              <td className="py-3 pr-3 pl-4">
                <Link to={`/incidents/${r.id}`} className="font-medium outline-none after:absolute after:inset-0 focus-visible:underline">
                  {!compact ? <span className="mr-2 font-mono text-xs text-muted-foreground">{r.id}</span> : null}
                  <span>{r.title}</span>
                </Link>
                <div className="mt-0.5 text-xs text-muted-foreground">{compact ? <><span className="font-mono">{r.id}</span> · {r.service}</> : <>{r.scenarioId ? `Scenario ${r.scenarioId} · ` : ""}{r.service}</>}</div>
                {compact ? <SeverityBadge severity={r.severity} className="mt-1 md:hidden" /> : null}
              </td>
              <td className={cn('py-3 pr-3', compact && 'hidden md:table-cell')}>
                <SeverityBadge severity={r.severity} />
              </td>
              <td className="py-3 pr-3">
                <StatusBadge status={r.status} />
              </td>
              {!compact ? (
                <td className="max-w-[260px] truncate py-3 pr-3 font-mono text-xs" title={r.cause ?? undefined}>
                  {r.cause ?? <span className="font-sans text-muted-foreground">Not attributed</span>}
                </td>
              ) : null}
              <td className={cn('py-3 pr-3 text-right font-mono tabular', compact && 'hidden sm:table-cell')}>{rate(r.visibleErrorRate)}</td>
              <td className={cn('py-3 pr-3 text-right font-mono tabular', compact && 'hidden lg:table-cell', r.burn !== null && r.burn >= 14.4 && 'text-critical')}>{burn(r.burn)}</td>
              {!compact ? <td className="py-3 pr-3 text-right text-xs text-muted-foreground">{ago(r.updatedAt)}</td> : null}
              <td className={cn('pr-3 text-muted-foreground', compact && 'hidden sm:table-cell')}>
                <ChevronRight className="size-4 transition-transform group-hover:translate-x-0.5" aria-hidden />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
