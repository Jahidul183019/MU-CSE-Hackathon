import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { describeError } from '@/api/errors'
import { useSession } from './session'

// Polling is sufficient for this challenge (statement Section 11); 2 s keeps the
// lifecycle visibly moving without becoming load on the platform.
const POLL_MS = 2000

export function useStatus() {
  const { api } = useSession()
  return useQuery({ queryKey: ['status'], queryFn: () => api.status(), refetchInterval: 3000 })
}

export function useScenarios() {
  const { api } = useSession()
  return useQuery({ queryKey: ['scenarios'], queryFn: () => api.scenarios(), staleTime: 60_000 })
}

export function useIncidents() {
  const { api } = useSession()
  return useQuery({ queryKey: ['incidents'], queryFn: () => api.incidents(), refetchInterval: POLL_MS })
}

export function useIncident(id: string | undefined) {
  const { api } = useSession()
  return useQuery({ queryKey: ['incident', id], queryFn: () => api.incident(id as string), enabled: !!id, refetchInterval: POLL_MS })
}

export function useSlo() {
  const { api } = useSession()
  return useQuery({ queryKey: ['slo'], queryFn: () => api.slo() })
}

export function useBackendObservation(scenario?: string, configVersion?: number) {
  const { api } = useSession()
  const backend = api.backend
  return useQuery({
    queryKey: ['backend-observation', scenario, configVersion],
    queryFn: () => backend!.observation(scenario!),
    enabled: !!backend && !!scenario,
  })
}

export function useAudit(id?: string) {
  const { api } = useSession()
  return useQuery({
    queryKey: ['audit', api.mode === 'live' ? id : null],
    queryFn: () => api.audit(id),
    enabled: api.mode === 'preview' || !!id,
    refetchInterval: POLL_MS,
  })
}

export function useBackendUsers() {
  const { api } = useSession()
  return useQuery({
    queryKey: ['backend-users'],
    queryFn: () => api.backend?.users(),
    enabled: !!api.backend,
    staleTime: 60_000,
  })
}

/** A mutation that refreshes every view and reports the API's own error codes. */
/** A plain string is a success toast; { warning } is for outcomes that worked as designed but are not good news. */
type Outcome = string | { warning: string; detail?: string } | null

export function useOpsMutation<TArgs, TResult>(fn: (args: TArgs) => Promise<TResult>, success?: (r: TResult, args: TArgs) => Outcome) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: fn,
    onSuccess: (r, args) => {
      void qc.invalidateQueries()
      const msg = success?.(r, args)
      if (typeof msg === 'string') toast.success(msg)
      else if (msg) toast.warning(msg.warning, { description: msg.detail })
    },
    onError: (err) => {
      void qc.invalidateQueries()
      const e = describeError(err)
      toast.error(e.code ? `${e.code}: ${e.title}` : e.title, { description: e.detail })
    },
  })
}
