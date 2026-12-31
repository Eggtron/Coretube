<script lang="ts">
  import { del, get, post, type Enhancing, type Media } from '../lib/api'
  import { app, attempt, feeds } from '../lib/app.svelte'
  import { stamp } from '../lib/format'
  import { Zoom } from '../lib/zoom.svelte'
  import Veil from './Veil.svelte'
  import ArrowLeft from '@lucide/svelte/icons/arrow-left'
  import Wand from '@lucide/svelte/icons/wand-sparkles'
  import Trash from '@lucide/svelte/icons/trash-2'

  let { m, file, onclose }: { m: Media; file: number; onclose: () => void } = $props()

  let root: HTMLElement
  const zoom = new Zoom()
  const snapshot = $derived(m.snap_at !== null)
  const original = $derived(m.files.find((f) => !f.ai && (snapshot || f.id === file)) ?? m.files[0])
  const better = $derived(m.files.find((f) => f.ai))
  let compare = $state(false)
  let shown = $state(0) // the AI file that has arrived

  let ai = $state<Enhancing | null>(null)
  let faces = $state(localStorage.getItem('ai-faces') !== 'off')
  const busy = $derived(ai?.state === 'wait' || ai?.state === 'load' || ai?.state === 'work')
  const doing = $derived(ai?.state === 'wait' ? 'Wartet, bis die KI frei ist' : ai?.state === 'load' ? 'Lädt das Gesichter-Modell (340 MB, nur einmal)' : 'Die KI rechnet')

  async function refresh() {
    const r = await get<Enhancing>(`/media/${m.id}/enhance`)
    const f = r.file
    if (f?.id !== better?.id) {
      m.files = f ? [...m.files.filter((x) => !x.ai), f] : m.files.filter((x) => !x.ai)
      feeds.clear()
    }
    ai = r
  }
  $effect(() => { if (snapshot) attempt(refresh) })
  $effect(() => {
    if (!busy) return
    const id = setInterval(() => refresh().catch(() => {}), 700) // keeps trying through a lost connection
    return () => clearInterval(id)
  })
  const start = () => attempt(async () => {
    localStorage.setItem('ai-faces', faces ? 'on' : 'off')
    await post(`/media/${m.id}/enhance`, { faces })
    await refresh()
  })
  const drop = () => attempt(async () => { await del(`/media/${m.id}/enhance`); await refresh() })

  function key(e: KeyboardEvent) {
    if (e.metaKey || e.ctrlKey || e.altKey) return
    if (e.key === 'Escape') onclose()
    else if (e.key === '+') zoom.to(zoom.view.z * 1.5)
    else if (e.key === '-') zoom.to(zoom.view.z / 1.5)
    else if (e.key === '0') zoom.to(1)
    else return
    e.preventDefault()
  }
  $effect(() => root.focus())
</script>

<svelte:window onkeydown={key} />

<div class="studio" bind:this={root} tabindex="-1" role="dialog" aria-modal="true" aria-label="Bild vergrößern">
  <div class="top">
    <button class="icon" onclick={onclose} aria-label="Bild schließen"><ArrowLeft /></button>
    <span class="grow title"><b class="cut">{m.title || 'Bild'}</b>{#if m.snap_at !== null}<span class="dim small">Snapshot bei {stamp(m.snap_at)}</span>{/if}</span>
    <Veil />
  </div>
  <div class="stage" use:zoom.attach bind:clientWidth={zoom.sw} bind:clientHeight={zoom.sh}>
    <img class="veil veil-full" src="/api/files/{original.id}" alt={m.title} draggable="false" bind:naturalWidth={zoom.vw} bind:naturalHeight={zoom.vh}
      style:width="{zoom.bw}px" style:height="{zoom.bh}px" style:transform={zoom.transform} />
    {#if better}
      <img class="veil veil-full" src="/api/files/{better.id}" alt="Von der KI geschärft" draggable="false" onload={() => (shown = better.id)} style:visibility={compare || shown !== better.id ? 'hidden' : 'visible'}
        style:width="{zoom.bw}px" style:height="{zoom.bh}px" style:transform={zoom.transform} />
    {/if}
  </div>
  {#if better && shown === better.id}
    <span class="tag">{compare ? 'Original' : 'KI'}</span>
    <button class="pill compare" aria-pressed={compare} onpointerdown={(e) => { e.currentTarget.setPointerCapture(e.pointerId); compare = true }} onpointerup={() => (compare = false)} onpointercancel={() => (compare = false)}
      onclick={(e) => { if (!e.detail) compare = !compare }} oncontextmenu={(e) => e.preventDefault()}>Vergleichen</button>
  {/if}

  {#if snapshot && ai?.available}
    <div class="panel">
      {#if busy}
        <p class="row" role="status"><span class="grow">{doing} …</span><button class="pill" onclick={drop}>Abbrechen</button></p>
        <progress max="1" value={ai.state === 'wait' ? undefined : ai.done}></progress>
      {:else}
        {#if ai.state === 'failed'}<p class="small error" role="alert">{ai.error}</p>
        {:else if ai.state === 'done' && ai.with_faces && !ai.faces}<p class="small dim">Kein Gesicht gefunden, der Rest ist geschärft.</p>{/if}
        <label class="row"><span class="grow">Gesichter verbessern<span class="dim small">{faces && !ai.faces_ready ? 'Lädt beim ersten Mal 340 MB' : 'Details werden geschätzt, Gesichter können leicht abweichen'}</span></span><input type="checkbox" class="switch" bind:checked={faces} /></label>
        <div class="row">
          <button class="btn primary grow" onclick={start}><Wand size={20} />{better ? 'Neu berechnen' : 'Mit KI schärfen'}</button>
          {#if better}<button class="pill" onclick={drop} aria-label="KI-Version löschen"><Trash size={18} /></button>{/if}
        </div>
      {/if}
    </div>
  {/if}
</div>

<style>
  .studio { position: fixed; inset: 0; z-index: 60; background: #000; color: #fff; display: grid; grid-template: auto minmax(0, 1fr) auto / minmax(0, 1fr); outline: none; user-select: none; -webkit-user-select: none; -webkit-touch-callout: none; overscroll-behavior: contain; touch-action: manipulation; }
  .top { grid-area: 1 / 1; display: flex; align-items: center; gap: 8px; padding: calc(var(--top) + 8px) 8px 6px; }
  .title { display: grid; min-width: 0; line-height: 1.25; }
  .dim { opacity: 0.7; }
  .stage { grid-area: 2 / 1; position: relative; overflow: hidden; touch-action: none; cursor: grab; }
  .stage:active { cursor: grabbing; }
  .stage img { position: absolute; left: 0; top: 0; max-width: none; transform-origin: 0 0; will-change: transform; pointer-events: none; }
  .tag { grid-area: 2 / 1; position: relative; place-self: end start; margin: 10px; padding: 5px 11px; border-radius: 12px; background: rgb(40 40 40 / 0.85); font-size: 0.82rem; font-weight: 700; pointer-events: none; }
  .pill { min-height: 44px; padding: 0 14px; border-radius: 12px; background: #2a2e32; display: inline-flex; align-items: center; font-size: 0.9rem; font-weight: 600; }
  .pill.compare { grid-area: 2 / 1; position: relative; place-self: end; margin: 10px; background: rgb(40 40 40 / 0.85); touch-action: none; }
  .panel { grid-area: 3 / 1; display: grid; gap: 12px; padding: 14px 14px calc(var(--bottom) + 12px); background: #121416; width: 100%; max-width: 620px; margin: 0 auto; border-radius: 16px 16px 0 0; }
  .panel p { margin: 0; }
  .panel label .small { display: block; font-weight: 400; }
  .error { color: #ff9c8a; }
  progress { width: 100%; accent-color: var(--accent); }
</style>
