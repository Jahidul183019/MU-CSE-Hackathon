import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'
import type { Actor, PlatformApi } from '@/api/client'
import type { Role } from '@/api/types'

// Seeded demo identities. Role switching is sufficient for the challenge
// (statement Section 2); these are fictional people, not accounts.
export const DEMO_USERS: Record<Role, { name: string; title: string; can: string }> = {
  sre: { name: 'Arif Hossain', title: 'SRE on call', can: 'Investigate, verify and close incidents' },
  platform: { name: 'Sadia Karim', title: 'Platform Engineer', can: 'Approve or reject remediations on the mesh' },
  owner: { name: 'Imran Kabir', title: 'Service Owner', can: 'Accept or reject attributions on their service' },
  manager: { name: 'Laila Chowdhury', title: 'Engineering Manager', can: 'Watch error budgets and incident cost' },
}

type Theme = 'dark' | 'light'

interface SessionValue {
  api: PlatformApi
  role: Role
  setRole: (r: Role) => void
  actor: Actor
  theme: Theme
  toggleTheme: () => void
}

const SessionContext = createContext<SessionValue | null>(null)

export function SessionProvider({ api, children }: { api: PlatformApi; children: ReactNode }) {
  const [role, setRoleState] = useState<Role>(() => (localStorage.getItem('chabagan.role') as Role | null) ?? 'sre')
  const [theme, setTheme] = useState<Theme>(() => (localStorage.getItem('chabagan.theme') as Theme | null) ?? 'light')

  useEffect(() => {
    document.documentElement.classList.toggle('dark', theme === 'dark')
    document.documentElement.style.colorScheme = theme
    localStorage.setItem('chabagan.theme', theme)
  }, [theme])

  const setRole = useCallback((r: Role) => {
    setRoleState(r)
    localStorage.setItem('chabagan.role', r)
  }, [])

  const value = useMemo<SessionValue>(
    () => ({
      api,
      role,
      setRole,
      actor: { name: DEMO_USERS[role].name, role },
      theme,
      toggleTheme: () => setTheme((t) => (t === 'dark' ? 'light' : 'dark')),
    }),
    [api, role, setRole, theme],
  )
  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>
}

export function useSession() {
  const v = useContext(SessionContext)
  if (!v) throw new Error('useSession must be used inside SessionProvider')
  return v
}
