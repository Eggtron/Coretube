import { ApiError, get, type Media } from './api'

export const app = $state({
  ready: false,
  setup: false,
  user: null as null | { id: number; name: string; admin: boolean },
  version: '',
  defaultInterval: 60,
  path: location.pathname,
  veiled: true, // media are blurred; on again whenever the app is opened
  adding: null as null | string, // text for the "add" sheet
  open: null as null | { id: number; at: number }, // video to open at a time, once its feed is loaded
  snaps: 0, // goes up with every snapshot taken
  status: { active: 0, failed: 0, sub_errors: 0, latest: 0 },
  toasts: [] as { id: number; text: string; bad: boolean }[],
})

export async function loadState() {
  const s = await get('/state')
  app.setup = s.setup
  app.user = s.user
  app.version = s.version ?? ''
  app.defaultInterval = s.default_interval ?? 60
  app.ready = true
  if (s.user) refreshStatus()
}

export function veil(on: boolean) {
  app.veiled = on
  document.documentElement.classList.toggle('veiled', on)
}

// An installed app often resumes instead of loading again.
let hiddenAt = 0
document.addEventListener('visibilitychange', () => {
  if (document.hidden) hiddenAt = Date.now()
  else if (hiddenAt && Date.now() - hiddenAt > 5 * 60_000) veil(true)
})
addEventListener('pageshow', (e) => { if (e.persisted) veil(true) })

let timer: ReturnType<typeof setTimeout>
/** Polls quickly while downloads run and slowly otherwise. */
export async function refreshStatus() {
  clearTimeout(timer)
  if (!app.user) return
  try {
    if (!document.hidden) app.status = await get('/status')
  } catch { /* the next poll tries again */ }
  timer = setTimeout(refreshStatus, app.status.active ? 4000 : 20000)
}

let toastId = 0
export function toast(text: string, bad = false) {
  const id = ++toastId
  app.toasts.push({ id, text, bad })
  setTimeout(() => { app.toasts = app.toasts.filter((t) => t.id !== id) }, bad ? 6000 : 2800)
}

/** Runs an action and shows its error, if any. */
export async function attempt<T>(fn: () => Promise<T>, done?: string): Promise<T | undefined> {
  try {
    const r = await fn()
    if (done) toast(done)
    return r
  } catch (e) {
    toast(e instanceof ApiError ? e.message : String(e), true)
  }
}

export function go(path: string, replace = false) {
  if (path !== app.path) history[replace ? 'replaceState' : 'pushState'](null, '', path)
  app.path = path
  scrollTo(0, 0)
}

export function back(fallback = '/') {
  if (history.length > 1) history.back()
  else go(fallback, true)
}

/** Click handler that keeps internal links inside the app. */
export function link(e: MouseEvent) {
  const a = (e.target as HTMLElement).closest('a')
  if (!a || a.target || a.hasAttribute('download') || e.metaKey || e.ctrlKey || e.shiftKey || a.origin !== location.origin || a.pathname.startsWith('/api/')) return
  e.preventDefault()
  go(a.pathname)
}

// Feeds survive navigation, so "back" returns to the same spot.
export interface FeedState { items: Media[]; next: string; scroll: number; latest: number }
export const feeds = new Map<string, FeedState>()

export function forget(ids: number[]) {
  for (const f of feeds.values()) f.items = f.items.filter((m) => !ids.includes(m.id))
}
