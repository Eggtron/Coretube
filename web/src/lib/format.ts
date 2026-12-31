export const now = () => Date.now() / 1000

const rel = new Intl.RelativeTimeFormat('de', { numeric: 'auto', style: 'short' })

/** "vor 5 Min." or "in 2 Std." */
export function ago(ts: number): string {
  const d = ts - now()
  const a = Math.abs(d)
  if (a < 60) return d > 0 ? 'gleich' : 'gerade eben'
  if (a < 3600) return rel.format(Math.round(d / 60), 'minute')
  if (a < 86400) return rel.format(Math.round(d / 3600), 'hour')
  if (a < 86400 * 7) return rel.format(Math.round(d / 86400), 'day')
  return new Date(ts * 1000).toLocaleDateString('de', { day: 'numeric', month: 'short', year: 'numeric' })
}

export function bytes(n: number): string {
  const u = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  while (n >= 1000 && i < u.length - 1) { n /= 1000; i++ }
  return n.toLocaleString('de', { maximumFractionDigits: n < 10 && i > 1 ? 1 : 0 }) + ' ' + u[i]
}

export function clock(s: number): string {
  s = Math.max(0, Math.round(s || 0))
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), x = String(s % 60).padStart(2, '0')
  return h ? `${h}:${String(m).padStart(2, '0')}:${x}` : `${m}:${x}`
}

/** Like clock, with hundredths: "0:12,43" */
export function stamp(s: number): string {
  const c = Math.floor(Math.max(0, s || 0) * 100 + 1e-6)
  return `${clock(Math.floor(c / 100))},${String(c % 100).padStart(2, '0')}`
}

/** A rough length of time: "ca. 5 Std." */
export function rough(s: number): string {
  if (s < 90) return 'ca. 1 Min.'
  if (s < 5400) return `ca. ${Math.round(s / 60)} Min.`
  if (s < 86400 * 2) return `ca. ${Math.round(s / 3600)} Std.`
  return `ca. ${Math.round(s / 86400)} Tage`
}

export const count = (n: number) => n.toLocaleString('de')

export function interval(min: number): string {
  if (min % 1440 === 0) return min === 1440 ? 'täglich' : `alle ${min / 1440} Tage`
  if (min % 60 === 0) return min === 60 ? 'stündlich' : `alle ${min / 60} Std.`
  return `alle ${min} Min.`
}

export const platformName: Record<string, string> = { youtube: 'YouTube', tiktok: 'TikTok', instagram: 'Instagram', other: 'Andere' }
export const handle = (h: string) => (h.startsWith('@') || h.startsWith('UC') ? h : '@' + h)
export const media = (n: number) => (n === 1 ? '1 Medium' : `${n} Medien`)
