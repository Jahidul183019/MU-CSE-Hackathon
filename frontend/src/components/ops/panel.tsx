import { AlertCircle, Inbox } from 'lucide-react'
import type { ReactNode } from 'react'
import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

export function Panel({
  title,
  description,
  actions,
  children,
  className,
  bodyClassName,
  tag,
  id,
}: {
  title?: ReactNode
  description?: ReactNode
  actions?: ReactNode
  children: ReactNode
  className?: string
  bodyClassName?: string
  /** Requirement or stage tag shown beside the title, for example "R1". */
  tag?: string
  id?: string
}) {
  return (
    <section id={id} className={cn('overflow-hidden rounded-xl border bg-card', className)}>
      {(title || actions) && (
        <header className="flex flex-wrap items-center justify-between gap-3 border-b px-4 py-3">
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              {title ? <h2 className="text-sm font-semibold">{title}</h2> : null}
              {tag ? <span className="rounded-[4px] border px-1 font-mono text-[10px] leading-4 text-muted-foreground">{tag}</span> : null}
            </div>
            {description ? <p className="mt-0.5 text-[13px] text-muted-foreground">{description}</p> : null}
          </div>
          {actions ? <div className="flex shrink-0 items-center gap-2">{actions}</div> : null}
        </header>
      )}
      <div className={cn('p-4', bodyClassName)}>{children}</div>
    </section>
  )
}

export function Stat({
  label,
  value,
  sub,
  tone,
  className,
}: {
  label: ReactNode
  value: ReactNode
  sub?: ReactNode
  tone?: 'critical' | 'good' | 'warning' | 'default'
  className?: string
}) {
  return (
    <div className={cn('min-w-0', className)}>
      <div className="text-[13px] text-muted-foreground">{label}</div>
      <div
        className={cn(
          'mt-1 text-2xl leading-8 font-semibold tracking-tight tabular',
          tone === 'critical' && 'text-critical',
          tone === 'good' && 'text-good',
          tone === 'warning' && 'text-warning',
        )}
      >
        {value}
      </div>
      {sub ? <div className="mt-0.5 text-xs text-faint">{sub}</div> : null}
    </div>
  )
}

export function PageHeader({ title, description, actions, eyebrow }: { title: ReactNode; description?: ReactNode; actions?: ReactNode; eyebrow?: ReactNode }) {
  return (
    <div className="mb-6 flex flex-wrap items-end justify-between gap-4 border-b pb-5">
      <div className="min-w-0">
        {eyebrow ? <div className="mb-1 text-[13px] text-muted-foreground">{eyebrow}</div> : null}
        <h1 className="font-display text-[clamp(2rem,3.6vw,3rem)] leading-[1.06] tracking-[-0.035em]">{title}</h1>
        {description ? <p className="mt-1 max-w-2xl text-sm text-muted-foreground">{description}</p> : null}
      </div>
      {actions ? <div className="flex flex-wrap items-center gap-2">{actions}</div> : null}
    </div>
  )
}

/** A row of figures in one bordered strip, separated by hairlines. */
export function StatStrip({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cn('grid gap-px overflow-hidden rounded-lg border bg-border [&>*]:bg-card [&>*]:px-4 [&>*]:py-3.5', className)}>{children}</div>
}

export function EmptyState({ title, children, action }: { title: string; children?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center justify-center gap-2 rounded-lg border border-dashed px-6 py-10 text-center">
      <Inbox className="size-5 text-muted-foreground" aria-hidden />
      <p className="text-sm font-medium">{title}</p>
      {children ? <p className="max-w-md text-sm text-muted-foreground">{children}</p> : null}
      {action ? <div className="mt-2">{action}</div> : null}
    </div>
  )
}

export function ErrorState({ title, detail }: { title: string; detail?: string }) {
  return (
    <div role="alert" className="flex items-start gap-3 rounded-lg border border-critical/30 bg-critical-soft px-4 py-3 text-sm">
      <AlertCircle className="mt-0.5 size-4 shrink-0 text-critical" aria-hidden />
      <div>
        <p className="font-medium text-critical">{title}</p>
        {detail ? <p className="mt-0.5 text-muted-foreground">{detail}</p> : null}
      </div>
    </div>
  )
}

export function LoadingRows({ rows = 4 }: { rows?: number }) {
  return (
    <div className="space-y-2" aria-busy="true" aria-label="Loading">
      {Array.from({ length: rows }, (_, i) => (
        <Skeleton key={i} className="h-9 w-full" />
      ))}
    </div>
  )
}

export function KeyValue({ items, className }: { items: [ReactNode, ReactNode][]; className?: string }) {
  return (
    <dl className={cn('grid grid-cols-[minmax(7rem,auto)_1fr] gap-x-4 gap-y-1.5 text-sm', className)}>
      {items.map(([k, v], i) => (
        <div key={i} className="contents">
          <dt className="text-muted-foreground">{k}</dt>
          <dd className="min-w-0 break-words">{v}</dd>
        </div>
      ))}
    </dl>
  )
}
