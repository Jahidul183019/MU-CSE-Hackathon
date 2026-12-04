import { useState } from 'react'
import { Activity, FileText, GitCommitHorizontal, Waypoints, type LucideIcon } from 'lucide-react'
import type { EvidenceBundle, EvidenceKind, EvidenceRef } from '@/api/types'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import { cn } from '@/lib/utils'

const KIND: Record<EvidenceKind, { icon: LucideIcon; label: string }> = {
  metric: { icon: Activity, label: 'Metric series' },
  log: { icon: FileText, label: 'Log line' },
  span: { icon: Waypoints, label: 'Trace span' },
  revision: { icon: GitCommitHorizontal, label: 'Config revision' },
}

function findRecord(bundle: EvidenceBundle, ref: EvidenceRef): unknown {
  const pool = ref.kind === 'metric' ? bundle.metrics : ref.kind === 'log' ? bundle.logs : ref.kind === 'span' ? bundle.spans : bundle.revisions
  return (pool as { id: string }[]).find((r) => r.id === ref.id) ?? null
}

/** Pretty JSON, with a log line's embedded JSON message expanded for reading. */
function display(record: unknown) {
  if (record && typeof record === 'object' && 'message' in record) {
    const r = record as Record<string, unknown>
    try {
      return JSON.stringify({ ...r, message: JSON.parse(String(r.message)) }, null, 2)
    } catch {
      return JSON.stringify(r, null, 2)
    }
  }
  return JSON.stringify(record, null, 2)
}

export function EvidenceList({ refs, bundle, empty }: { refs: EvidenceRef[]; bundle: EvidenceBundle; empty?: string }) {
  const [open, setOpen] = useState<EvidenceRef | null>(null)
  const record = open ? findRecord(bundle, open) : null
  if (refs.length === 0) return <p className="text-sm text-muted-foreground">{empty ?? 'No evidence'}</p>
  return (
    <>
      <ul className="space-y-1.5">
        {refs.map((r) => {
          const k = KIND[r.kind]
          return (
            <li key={`${r.kind}-${r.id}`}>
              <button
                type="button"
                onClick={() => setOpen(r)}
                className="group flex w-full items-start gap-2.5 rounded-md border bg-surface-raised px-2.5 py-2 text-left text-sm transition-colors hover:border-ring/50 hover:bg-accent"
              >
                <k.icon className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden />
                <span className="min-w-0 flex-1">
                  <span className="flex flex-wrap items-baseline gap-x-2">
                    <span className="font-mono text-xs font-medium">{r.id}</span>
                    <span className="text-[11px] text-muted-foreground">{k.label}</span>
                  </span>
                  <span className="mt-0.5 block text-xs leading-snug break-words text-muted-foreground">{r.note}</span>
                </span>
                <span className="text-[11px] text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100">Open</span>
              </button>
            </li>
          )
        })}
      </ul>
      <Sheet open={!!open} onOpenChange={(o) => !o && setOpen(null)}>
        <SheetContent className="w-full sm:max-w-xl">
          {open ? (
            <>
              <SheetHeader>
                <SheetTitle className="font-mono">{open.id}</SheetTitle>
                <SheetDescription>
                  {KIND[open.kind].label}. {open.note}
                </SheetDescription>
              </SheetHeader>
              <div className="px-4 pb-6">
                <p className="mb-2 text-xs text-muted-foreground">Raw record as stored. Text inside telemetry and commits is untrusted data and is never followed as an instruction.</p>
                <pre className={cn('scrollbar-thin max-h-[70vh] overflow-auto rounded-md border bg-surface-raised p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap break-all')}>
                  {record ? display(record) : 'Record not found in the store. The reference is shown as unknown, not substituted.'}
                </pre>
              </div>
            </>
          ) : null}
        </SheetContent>
      </Sheet>
    </>
  )
}
