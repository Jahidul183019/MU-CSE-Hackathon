// Display helpers. Times are stored in UTC and always shown in Bangladesh
// Standard Time (UTC+6), as the statement requires.

const BST = 'Asia/Dhaka'

const timeFmt = new Intl.DateTimeFormat('en-GB', { timeZone: BST, hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
const dateTimeFmt = new Intl.DateTimeFormat('en-GB', { timeZone: BST, day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit', hour12: false })

export const bstTime = (iso: string | null | undefined) => (iso ? `${timeFmt.format(new Date(iso))}` : '--')
export const bstDateTime = (iso: string | null | undefined) => (iso ? `${dateTimeFmt.format(new Date(iso))} BST` : '--')

export function pct(x: number | null | undefined, digits = 2) {
  if (x === null || x === undefined || Number.isNaN(x)) return '--'
  return `${(x * 100).toFixed(digits)}%`
}

/** Error rates span 0.04% to 66%; pick precision so small rates do not round to zero. */
export function rate(x: number | null | undefined) {
  if (x === null || x === undefined || Number.isNaN(x)) return '--'
  const p = x * 100
  return `${p >= 10 ? p.toFixed(1) : p >= 1 ? p.toFixed(2) : p.toFixed(3).replace(/0$/, '')}%`
}

export function burn(x: number | null | undefined) {
  if (x === null || x === undefined || Number.isNaN(x)) return '--'
  return `${x >= 100 ? x.toFixed(0) : x >= 10 ? x.toFixed(1) : x.toFixed(2)}x`
}

export const int = (x: number | null | undefined) => (x === null || x === undefined ? '--' : Math.round(x).toLocaleString('en-US'))

export function ago(iso: string | null | undefined, now = Date.now()) {
  if (!iso) return '--'
  const s = Math.max(0, Math.round((now - Date.parse(iso)) / 1000))
  if (s < 60) return `${s}s ago`
  const m = Math.round(s / 60)
  if (m < 60) return `${m} min ago`
  const h = Math.round(m / 60)
  return h < 48 ? `${h} h ago` : `${Math.round(h / 24)} d ago`
}

export const objectiveLabel = (o: number) => `${(o * 100).toFixed(o >= 0.999 ? 2 : 1).replace(/\.?0+$/, '')}%`
