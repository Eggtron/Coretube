export class ApiError extends Error {
  constructor(public status: number, msg: string) { super(msg) }
}

let onUnauthorized = () => {}
export const setUnauthorized = (fn: () => void) => { onUnauthorized = fn }

export async function api<T = any>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response
  try {
    res = await fetch('/api' + path, {
      method,
      headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new ApiError(0, 'Keine Verbindung zum Server')
  }
  const data = await res.json().catch(() => null)
  if (!res.ok) {
    if (res.status === 401 && !path.startsWith('/login')) onUnauthorized()
    throw new ApiError(res.status, data?.error ?? `Fehler ${res.status}`)
  }
  return data as T
}

export const get = <T = any>(p: string) => api<T>('GET', p)
export const post = <T = any>(p: string, b: unknown = {}) => api<T>('POST', p, b)
export const put = <T = any>(p: string, b: unknown) => api<T>('PUT', p, b)
export const del = <T = any>(p: string) => api<T>('DELETE', p)

export type Platform = 'youtube' | 'tiktok' | 'instagram' | 'other'
export interface Creator { id: number; platform: Platform; handle: string; name: string; url: string; has_avatar: boolean }
export interface CreatorRow extends Creator { count: number; snapshots: number; latest: number; subscription_id: number | null }
export interface MediaFile { id: number; kind: 'video' | 'image' | 'audio'; mime: string; size: number; width: number; height: number; ai: boolean }
export interface AiInfo { available: boolean; missing: Record<string, number> }
export interface AiOptions { model: 'fast' | 'natural' | 'strong'; soft: 1 | 2 | 3; faces: boolean }
export interface Enhancing extends AiInfo { file: MediaFile | null; state: '' | 'wait' | 'load' | 'work' | 'done' | 'failed'; done: number; faces: number; options: AiOptions; error: string }
export interface Media {
  id: number; platform: Platform; kind: 'video' | 'image' | 'gallery' | 'audio'; title: string; description: string; source_url: string
  duration: number; width: number; height: number; size: number; has_thumb: boolean; published_at: number; downloaded_at: number
  favorite: boolean; creator: Creator | null; files: MediaFile[]
  brightness: number; contrast: number; sharpness: number; clarity: number
  snapshots: number // taken from this video
  snap_at: number | null // set on snapshots
  parent: { id: number; title: string; has_thumb: boolean } | null
}
export interface Options { mode: string; quality: string; codec: string; audio_format: string }
export interface Tab { id: string; name: string }
export interface Subscription extends Options {
  id: number; creator_id: number | null; platform: Platform; kind: string; url: string; name: string; enabled: boolean
  interval_min: number; tabs: string[]; title_regex: string; skip_members: boolean; backfill: number; initialized: boolean
  last_checked: number; next_check: number; last_error: string; fail_count: number; media_count: number; has_avatar: boolean; held: number; checking: boolean
}
export interface Job extends Options {
  id: number; subscription_id: number | null; platform: Platform; url: string; title: string; status: 'queued' | 'running' | 'done' | 'failed'
  attempts: number; next_attempt: number; error: string; media_id: number | null; finished_at: number; progress: number; speed: string
}
export interface JobStats {
  failed: number; held: number; done: number; size: number
  queues: { platform: Platform; running: number; waiting: number; later: number; paused: number; eta: number }[]
}
export interface Album { id: number; name: string; count: number; covers: number[] }
export interface Target {
  platform: Platform; kind: 'profile' | 'playlist' | 'item'; url: string; handle: string; platform_name: string
  tabs: Tab[]; default_tabs: string[]; subscribed: boolean; downloaded: boolean
}
