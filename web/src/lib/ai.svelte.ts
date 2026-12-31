import type { AiInfo, AiOptions, Enhancing } from './api'
import { bytes } from './format'

const stored = () => { try { return JSON.parse(localStorage.getItem('ai') || '{}') } catch { return {} } }

/** How pictures are sharpened, the same everywhere and remembered on this device. */
export const ai = $state<AiOptions>({ model: 'natural', soft: 2, faces: localStorage.getItem('ai-faces') !== 'off', ...stored() })
export const remember = () => localStorage.setItem('ai', JSON.stringify(ai))

/** What has to be fetched first, as text. */
export function toLoad(info: AiInfo | null): string {
  const n = (info?.missing?.[ai.model] ?? 0) + (ai.faces ? info?.missing?.faces ?? 0 : 0)
  return n ? `Lädt beim ersten Mal ${bytes(n)}` : ''
}

/** Tells from the progress so far how long it will take. */
export class Clock {
  private from: { t: number; done: number } | null = null
  text(s: Pick<Enhancing, 'state' | 'done'>): string {
    const names: Record<string, string> = { wait: 'Wartet auf die KI', load: 'Lädt KI-Modell', work: 'KI rechnet' }
    const name = names[s.state] ?? 'KI'
    if (s.state !== 'work') { this.from = null; return name }
    const t = performance.now()
    if (!s.done) return name // still getting ready
    this.from ??= { t, done: s.done }
    const got = s.done - this.from.done, took = (t - this.from.t) / 1000
    if (got < 0.05 || took < 4) return name
    const left = ((1 - s.done) / got) * took
    return left < 5 ? 'Gleich fertig' : left < 90 ? `Noch ca. ${Math.ceil(left / 5) * 5} Sek.` : `Noch ca. ${Math.round(left / 60)} Min.`
  }
}
