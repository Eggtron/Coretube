import { get } from './api'

/** Index of the frame shown at time t: the last one that started by then. */
export function frameAt(times: number[], t: number): number {
  let lo = 0, hi = times.length - 1
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1
    if (times[mid] <= t + 1e-4) lo = mid
    else hi = mid - 1
  }
  return lo
}

/**
 * A time that shows frame i: just after its start, so rounding cannot land on
 * the one before. Not its middle, because browsers misjudge how long frames of
 * uneven length last and would already show the next.
 */
export function inside(times: number[], i: number): number {
  const next = times[i + 1] ?? times[i] + 0.016
  return times[i] + Math.min(0.004, (next - times[i]) / 4)
}

export const evenly = (duration: number, fps: number) => Array.from({ length: Math.max(1, Math.round(duration * fps)) }, (_, i) => i / fps)

export async function loadFrames(file: number, duration: number): Promise<{ times: number[]; start: number }> {
  const r = await get<{ start: number; fps: number; frames: number[] }>(`/files/${file}/frames`)
  return { times: r.frames.length ? r.frames : evenly(duration, r.fps || 30), start: r.start }
}

export const look = (m: { brightness: number; contrast: number }) =>
  m.brightness === 1 && m.contrast === 1 ? undefined : `brightness(${m.brightness}) contrast(${m.contrast})`

/** The same arithmetic as the CSS filters, for pixels that are saved. */
export function applyLook(d: Uint8ClampedArray, brightness: number, contrast: number) {
  const lut = new Uint8ClampedArray(256)
  for (let v = 0; v < 256; v++) lut[v] = (Math.min(1, (v / 255) * brightness) - 0.5) * contrast * 255 + 127.5
  for (let i = 0; i < d.length; i += 4) { d[i] = lut[d[i]]; d[i + 1] = lut[d[i + 1]]; d[i + 2] = lut[d[i + 2]] }
}

/** Brightness that makes a dark picture easy to see without washing it out. */
export function autoBrightness(d: Uint8ClampedArray): number {
  const l: number[] = []
  for (let i = 0; i < d.length; i += 4) l.push(0.2126 * d[i] + 0.7152 * d[i + 1] + 0.0722 * d[i + 2])
  l.sort((a, b) => a - b)
  const mean = l.reduce((a, b) => a + b, 0) / l.length
  const b = Math.min(245 / Math.max(1, l[Math.floor(l.length * 0.92)]), 115 / Math.max(1, mean))
  return Math.round(Math.min(3, Math.max(1, b)) * 20) / 20
}
