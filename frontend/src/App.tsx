import { lazy, Suspense, useEffect, useState } from 'react'
import { BrowserRouter, Route, Routes } from 'react-router'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MotionConfig } from 'motion/react'
import { resolveApi, type PlatformApi } from '@/api/client'
import { TooltipProvider } from '@/components/ui/tooltip'
import { Toaster } from '@/components/ui/sonner'
import { AppLayout } from '@/app/layout'
import { SessionProvider } from '@/app/session'
import { EmptyState } from '@/components/ops/panel'

// Each screen is its own chunk; charts load only on screens that draw them.
const WelcomePage = lazy(() => import('@/pages/welcome').then((m) => ({ default: m.WelcomePage })))
const AuditPage = lazy(() => import('@/pages/audit').then((m) => ({ default: m.AuditPage })))
const IncidentPage = lazy(() => import('@/pages/incident').then((m) => ({ default: m.IncidentPage })))
const IncidentsPage = lazy(() => import('@/pages/incidents').then((m) => ({ default: m.IncidentsPage })))
const LabPage = lazy(() => import('@/pages/lab').then((m) => ({ default: m.LabPage })))
const OverviewPage = lazy(() => import('@/pages/overview').then((m) => ({ default: m.OverviewPage })))
const SloPage = lazy(() => import('@/pages/slo').then((m) => ({ default: m.SloPage })))
const AdvancedListPage = lazy(() => import('@/pages/advanced').then((m) => ({ default: m.AdvancedListPage })))
const AdvancedDetailPage = lazy(() => import('@/pages/advanced').then((m) => ({ default: m.AdvancedDetailPage })))
const PlatformPage = lazy(() => import('@/pages/platform').then((m) => ({ default: m.PlatformPage })))
const LiveDataPage = lazy(() => import('@/pages/live-data').then((m) => ({ default: m.LiveDataPage })))
const ConcurrencyLabPage = lazy(() => import('@/pages/concurrency-lab').then((m) => ({ default: m.ConcurrencyLabPage })))

const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: true, staleTime: 1000 } },
})

function NotFound() {
  return <EmptyState title="Page not found">The address does not match any screen. No other page was substituted.</EmptyState>
}

export default function App() {
  const [api, setApi] = useState<PlatformApi | null>(null)
  useEffect(() => {
    void resolveApi().then(setApi)
  }, [])

  if (!api)
    return (
      <div className="flex min-h-dvh items-center justify-center text-sm text-muted-foreground" role="status">
        Connecting to the platform
      </div>
    )

  return (
    <MotionConfig reducedMotion="user">
    <QueryClientProvider client={queryClient}>
      <SessionProvider api={api}>
        <TooltipProvider delayDuration={200}>
          <BrowserRouter>
            <Routes>
              <Route
                index
                element={
                  <Suspense fallback={null}>
                    <WelcomePage />
                  </Suspense>
                }
              />
              <Route element={<AppLayout />}>
                <Route path="overview" element={<OverviewPage />} />
                <Route path="incidents" element={<IncidentsPage />} />
                <Route path="incidents/:id" element={<IncidentPage />} />
                <Route path="lab" element={<LabPage />} />
                <Route path="advanced" element={<AdvancedListPage />} />
                <Route path="advanced/:id" element={<AdvancedDetailPage />} />
                <Route path="slo" element={<SloPage />} />
                <Route path="platform" element={<PlatformPage />} />
                <Route path="concurrency" element={<ConcurrencyLabPage />} />
                <Route path="live" element={<LiveDataPage />} />
                <Route path="audit" element={<AuditPage />} />
                <Route path="*" element={<NotFound />} />
              </Route>
            </Routes>
          </BrowserRouter>
          <Toaster position="bottom-right" />
        </TooltipProvider>
      </SessionProvider>
    </QueryClientProvider>
    </MotionConfig>
  )
}
