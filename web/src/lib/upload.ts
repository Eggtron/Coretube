import { ApiError, del, post } from './api'

const CHUNK = 4 << 20 // the server's limit per request

/** Sends a file in chunks and repeats those that fail. */
export async function upload(f: File, signal: AbortSignal, progress: (sent: number) => void): Promise<{ id: string; size: number }> {
  const { id } = await post('/uploads', { name: f.name, size: f.size })
  try {
    for (let at = 0; at < f.size; at += CHUNK) {
      const part = f.slice(at, at + CHUNK)
      for (let n = 0; ; n++) {
        signal.throwIfAborted()
        let status = 0, msg = 'Keine Verbindung zum Server'
        try {
          const r = await fetch(`/api/uploads/${id}?offset=${at}`, { method: 'PUT', body: part, signal })
          if (r.ok) break
          status = r.status
          msg = (await r.json().catch(() => null))?.error ?? `Fehler ${status}`
        } catch (e) { if (signal.aborted) throw e }
        if ((status >= 400 && status < 500) || n >= 6) throw new ApiError(status, msg)
        await new Promise((r) => setTimeout(r, 1000 * 2 ** n))
      }
      progress(Math.min(at + CHUNK, f.size))
    }
  } catch (e) {
    del('/uploads/' + id).catch(() => {})
    throw e
  }
  return { id, size: f.size }
}
