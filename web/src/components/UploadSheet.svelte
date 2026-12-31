<script lang="ts">
  import { post, type Subscription } from '../lib/api'
  import { feeds, refreshStatus, toast } from '../lib/app.svelte'
  import { bytes, media } from '../lib/format'
  import { upload } from '../lib/upload'
  import Sheet from './Sheet.svelte'
  import ImagePlus from '@lucide/svelte/icons/image-plus'

  let { sub, onclose }: { sub: Subscription; onclose: () => void } = $props()
  let files = $state.raw<File[]>([])
  let title = $state('')
  let together = $state(false)
  let error = $state('')
  let busy = $state(false)
  let step = $state('')
  let sent = $state(0)
  const total = $derived(files.reduce((n, f) => n + f.size, 0))
  let stop = new AbortController()

  function pick(e: Event & { currentTarget: HTMLInputElement }) {
    files = [...(e.currentTarget.files ?? [])]
    error = ''
  }
  function close() {
    if (busy && !confirm('Upload abbrechen? Bereits hinzugefügte Medien bleiben erhalten.')) return
    stop.abort()
    onclose()
  }

  async function submit(e: Event) {
    e.preventDefault()
    busy = true
    error = ''
    sent = 0
    stop = new AbortController()
    // A sleeping phone would pause the upload.
    const lock = await navigator.wakeLock?.request('screen').catch(() => null)
    const all = files
    const groups = together && all.length > 1 ? [all] : all.map((f) => [f])
    let done = 0, before = 0, n = 0
    try {
      for (const g of groups) {
        const uploads = []
        for (const f of g) {
          step = `Datei ${++n} von ${all.length}`
          uploads.push(await upload(f, stop.signal, (s) => (sent = before + s)))
          before += f.size
        }
        step = 'Wird verarbeitet'
        await post(`/subscriptions/${sub.id}/media`, {
          uploads, title: title.trim() || g[0].name.replace(/\.\w+$/, ''), published_at: Math.floor(g[0].lastModified / 1000),
        })
        done++
      }
      toast(`${media(done)} hinzugefügt`)
      onclose()
    } catch (err) {
      if (!stop.signal.aborted) {
        error = `${groups[done][0].name}: ${(err as Error).message}`
        if (done) error += ` (${media(done)} davor hinzugefügt)`
        files = groups.slice(done).flat() // so that trying again adds nothing twice
      }
    } finally {
      lock?.release()
      busy = false
      if (done) { feeds.clear(); refreshStatus() }
    }
  }
</script>

<Sheet title="Zu {sub.name} hinzufügen" onclose={close}>
  <form class="stack" onsubmit={submit}>
    <label class="btn wide pick" class:off={busy}>
      <ImagePlus size={20} />{files.length ? `${files.length === 1 ? '1 Datei' : `${files.length} Dateien`} · ${bytes(total)}` : 'Fotos und Videos wählen'}
      <input type="file" multiple accept="image/*,video/*,.mkv" onchange={pick} disabled={busy} aria-label="Fotos und Videos wählen" />
    </label>
    {#if files.length}
      {#if files.length > 1}<label class="row"><span class="grow">Als einen Beitrag speichern</span><input type="checkbox" class="switch" bind:checked={together} disabled={busy} /></label>{/if}
      <label class="field"><span>Titel (sonst der Dateiname)</span><input maxlength="500" bind:value={title} disabled={busy} /></label>
    {/if}
    {#if busy}
      <div class="field"><span role="status">{step}</span><progress max={total} value={sent} aria-label="Fortschritt"></progress></div>
    {/if}
    {#if error}<p class="bad small" role="alert">{error}</p>{/if}
    <button class="btn primary wide" disabled={busy || !files.length}>{busy ? 'Wird hochgeladen …' : 'Hinzufügen'}</button>
  </form>
</Sheet>

<style>
  .pick { position: relative; min-height: 64px; cursor: pointer; }
  .pick input { position: absolute; inset: 0; width: 100%; height: 100%; opacity: 0; cursor: pointer; }
  .pick:focus-within { outline: 2px solid var(--accent); outline-offset: 2px; }
  .off { opacity: 0.6; }
  progress { width: 100%; accent-color: var(--accent); }
</style>
