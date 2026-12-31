<script lang="ts">
  import { post, put, type Media } from '../lib/api'
  import { app, attempt, feeds } from '../lib/app.svelte'
  import { stamp } from '../lib/format'
  import { applyLook, autoBrightness, evenly, frameAt, inside, loadFrames, look } from '../lib/frames'
  import { Enhancer } from '../lib/enhance'
  import { distance, sharpness } from '../lib/stack'
  import { upload } from '../lib/upload'
  import Veil from './Veil.svelte'
  import ArrowLeft from '@lucide/svelte/icons/arrow-left'
  import Play from '@lucide/svelte/icons/play'
  import Pause from '@lucide/svelte/icons/pause'
  import StepBack from '@lucide/svelte/icons/step-back'
  import StepForward from '@lucide/svelte/icons/step-forward'
  import Rewind from '@lucide/svelte/icons/rewind'
  import Forward from '@lucide/svelte/icons/fast-forward'
  import Sun from '@lucide/svelte/icons/sun'
  import Sparkles from '@lucide/svelte/icons/sparkles'
  import Focus from '@lucide/svelte/icons/focus'
  import Gauge from '@lucide/svelte/icons/gauge'
  import Camera from '@lucide/svelte/icons/camera'
  import ZoomIn from '@lucide/svelte/icons/zoom-in'
  import ZoomOut from '@lucide/svelte/icons/zoom-out'

  let { m, file, at, muted, onclose, onsnapshots }: { m: Media; file: number; at: number; muted: boolean; onclose: () => void; onsnapshots: () => void } = $props()

  const exact = 'requestVideoFrameCallback' in HTMLVideoElement.prototype // tells which picture is on screen
  let video: HTMLVideoElement
  let canvas: HTMLCanvasElement
  let root: HTMLElement
  let stage: HTMLElement
  let ready = $state(false)
  let failed = $state(false)
  let paused = $state(true)

  // --- Frames ---

  let times = $state.raw<number[]>([0])
  let index = $state(0)
  let moving = false // a seek is under way
  let queued: number | null = null // only the latest wish counts
  let shown = -1 // media time of the picture on screen
  let start = 0 // pending correction of the time line

  function opened() {
    if (ready) return
    ready = true
    times = evenly(video.duration, 30)
    // Phones paint a video only once it has played.
    video.play().catch(() => {})
    video.pause()
    index = frameAt(times, at)
    seek(at)
    attempt(async () => {
      const r = await loadFrames(file, video.duration)
      const t = queued ?? (moving || shown < 0 ? video.currentTime : shown)
      times = r.times
      start = r.start
      rebase()
      index = frameAt(times, t)
    })
  }

  // Browsers disagree on whether a file that starts late is shifted to zero.
  function rebase() {
    if (!start || shown < 0) return
    const off = (d: number) => Math.min(...times.map((t) => Math.abs(t - d - shown)))
    if (off(start) < off(0)) times = times.map((t) => t - start)
    start = 0
  }

  $effect(() => {
    if (!exact) return
    let id = 0
    const frame = (_: number, meta: { mediaTime: number }) => {
      shown = meta.mediaTime
      rebase()
      if (!moving && queued === null && !job) index = frameAt(times, shown)
      render()
      id = video.requestVideoFrameCallback(frame)
    }
    id = video.requestVideoFrameCallback(frame)
    return () => video.cancelVideoFrameCallback(id)
  })

  function seek(t: number) {
    if (moving) { queued = t; return }
    moving = true
    video.currentTime = t
  }
  function seeked() {
    moving = false
    if (queued !== null) { const t = queued; queued = null; seek(t) }
    else render()
  }
  function show(i: number) {
    cancel()
    video.pause()
    index = Math.min(times.length - 1, Math.max(0, i))
    seek(inside(times, index))
  }
  const step = (d: number) => show(index + d)
  const jump = (sec: number) => show(frameAt(times, times[index] + sec))
  function toggle() {
    if (job) show(job.at)
    stacked = null
    if (!video.paused) { video.pause(); return }
    if (index >= times.length - 1) show(0)
    video.play().catch(() => {})
  }

  // Holding a button keeps stepping, as fast as the pictures arrive.
  let holding: ReturnType<typeof setInterval> | undefined
  function hold(e: PointerEvent, d: number) {
    if (e.button) return
    ;(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId)
    step(d)
    let n = 0
    clearInterval(holding)
    holding = setInterval(() => { if (++n > 4 && !moving) step(d) }, 80)
  }
  const release = () => clearInterval(holding)

  const speeds = [1, 0.5, 0.25, 0.1]
  let speed = $state(1)
  $effect(() => { video.playbackRate = speed; video.defaultPlaybackRate = speed })

  /** Waits until the picture that was asked for is really there. */
  async function settled(wanted = index) {
    const until = performance.now() + 5000
    let late = 0
    while (performance.now() < until) {
      const there = !moving && queued === null && video.readyState >= 2
      if (there && (!exact || frameAt(times, shown) === wanted)) return
      if (there && !late) late = performance.now() + 150 // it may not announce itself
      if (there && performance.now() > late) return
      await new Promise((r) => setTimeout(r, 8))
    }
  }

  // --- Sharper ---

  let enhancer = $state.raw<Enhancer>()
  let stacked = $state.raw<ImageData | null>(null) // this frame without its noise
  let compare = $state(false)
  const enhanced = $derived(!!enhancer?.works && (!!stacked || m.sharpness > 0 || m.clarity > 0))
  function render() {
    if (enhanced && !job && vw && video.readyState >= 2) enhancer!.draw(stacked ?? video, vw, vh, m.sharpness, m.clarity)
  }
  $effect(() => {
    const e = new Enhancer(canvas, () => render())
    enhancer = e
    return () => e.free()
  })
  $effect(render)
  $effect(() => {
    if (exact || paused || !enhanced) return
    let id = 0
    const loop = () => { render(); id = requestAnimationFrame(loop) }
    loop()
    return () => cancelAnimationFrame(id)
  })

  // Work that looks at several frames. Any other wish ends it.
  let job = $state<{ label: string; at: number; done: number; total: number } | null>(null)
  let ticket = 0
  let worker: Worker | undefined
  let note = $state('')
  let noted: ReturnType<typeof setTimeout> | undefined
  function say(s: string) {
    note = s
    clearTimeout(noted)
    noted = setTimeout(() => (note = ''), 2600)
  }
  function cancel() {
    ticket++
    job = null
    stacked = null
    note = ''
    worker?.terminate()
    worker = undefined
  }
  const paper = document.createElement('canvas').getContext('2d', { willReadFrequently: true })!
  function read(x: number, y: number, w: number, h: number, W: number, H: number): ImageData {
    paper.canvas.width = W
    paper.canvas.height = H
    paper.drawImage(video, x, y, w, h, 0, 0, W, H)
    return paper.getImageData(0, 0, W, H)
  }

  async function sharpest() {
    await settled()
    cancel()
    video.pause()
    const at = index, mine = ticket
    let lo = at, hi = at
    while (lo > 0 && at - lo < 15 && times[at] - times[lo - 1] <= 0.5) lo--
    while (hi < times.length - 1 && hi - at < 15 && times[hi + 1] - times[at] <= 0.5) hi++
    const a = area(), k = Math.min(1, 960 / Math.max(a.w, a.h))
    const found: { score: number; tiny: Uint8ClampedArray }[] = []
    job = { label: 'Suche', at, done: 0, total: hi - lo + 1 }
    for (let i = lo; i <= hi; i++) {
      seek(inside(times, i))
      await settled(i)
      if (mine !== ticket) return
      const W = Math.max(1, Math.round(a.w * k)), H = Math.max(1, Math.round(a.h * k))
      found.push({ score: sharpness(read(a.x, a.y, a.w, a.h, W, H).data, W, H), tiny: read(0, 0, vw, vh, 16, 16).data })
      job.done++
    }
    // Not across a cut.
    let best = at
    for (const d of [-1, 1]) for (let i = at + d; i >= lo && i <= hi && distance(found[i - lo].tiny, found[i - d - lo].tiny) < 25; i += d) {
      if (found[i - lo].score > found[best - lo].score) best = i
    }
    if (found[best - lo].score < found[at - lo].score * 1.03) best = at
    show(best)
    say(best === at ? 'Schärfer wird es in der Nähe nicht' : `${Math.abs(best - at)} ${Math.abs(best - at) === 1 ? 'Bild' : 'Bilder'} ${best > at ? 'weiter' : 'zurück'} ist es am schärfsten`)
  }

  async function denoise() {
    if (stacked) { stacked = null; return }
    await settled()
    cancel()
    video.pause()
    const at = index, mine = ticket
    const near: number[] = []
    for (let i = Math.max(0, at - 4); i <= Math.min(times.length - 1, at + 4); i++) if (i !== at) near.push(i)
    const w = (worker = new Worker(new URL('../lib/stack.worker.ts', import.meta.url), { type: 'module' }))
    const send = (d: ImageData | null) => new Promise<Uint8ClampedArray<ArrayBuffer> | null>((ok, no) => {
      w.onmessage = (e) => ok(e.data)
      w.onerror = () => no(new Error('Das Rauschen konnte nicht entfernt werden'))
      w.postMessage(d, d ? [d.data.buffer] : [])
    })
    job = { label: 'Entrauschen', at, done: 0, total: near.length + 1 }
    await attempt(async () => {
      for (const i of [at, ...near]) {
        seek(inside(times, i))
        await settled(i)
        if (mine !== ticket) return
        await send(read(0, 0, vw, vh, vw, vh))
        if (mine !== ticket) return
        job!.done++
      }
      const d = await send(null)
      seek(inside(times, at))
      await settled(at)
      if (mine !== ticket) return
      cancel()
      stacked = new ImageData(d!, vw, vh)
    })
    if (mine === ticket) show(at) // it failed
  }

  // --- Zoom ---

  const MAX = 16
  let sw = $state(0), sh = $state(0), vw = $state(0), vh = $state(0)
  let raw = $state({ z: 1, x: 0, y: 0 })
  const fit = $derived(vw && vh ? Math.min(sw / vw, sh / vh) : 0)
  const bw = $derived(vw * fit), bh = $derived(vh * fit)
  const keep = (at: number, size: number, room: number) => (size <= room ? (room - size) / 2 : Math.min(0, Math.max(room - size, at)))
  // Always covers the stage or sits in its middle, also after turning the phone.
  const view = $derived({ z: raw.z, x: keep(raw.x, bw * raw.z, sw), y: keep(raw.y, bh * raw.z, sh) })
  const zoomed = $derived(view.z > 1.01)
  /** The part of the video in view, in its own pixels. */
  function area() {
    if (!zoomed) return { x: 0, y: 0, w: vw, h: vh }
    const s = fit * view.z
    const x = Math.max(0, Math.round(-view.x / s)), y = Math.max(0, Math.round(-view.y / s))
    return { x, y, w: Math.max(1, Math.min(vw - x, Math.round(sw / s))), h: Math.max(1, Math.min(vh - y, Math.round(sh / s))) }
  }

  function zoom(z: number, px = sw / 2, py = sh / 2) {
    z = Math.min(MAX, Math.max(1, z))
    const k = z / view.z
    raw = { z, x: px - (px - view.x) * k, y: py - (py - view.y) * k }
  }

  const fingers = new Map<number, { x: number; y: number }>()
  let tapped = { t: 0, x: 0, y: 0 }
  let travelled = 0
  const local = (e: PointerEvent | WheelEvent) => { const r = stage.getBoundingClientRect(); return { x: e.clientX - r.left, y: e.clientY - r.top } }
  const grip = () => {
    const [a, b = a] = [...fingers.values()]
    return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, d: Math.hypot(a.x - b.x, a.y - b.y) }
  }
  function down(e: PointerEvent) {
    if (e.button) return
    stage.setPointerCapture(e.pointerId)
    if (!fingers.size) travelled = 0
    fingers.set(e.pointerId, local(e))
    if (fingers.size > 1) travelled = 99
  }
  function move(e: PointerEvent) {
    if (!fingers.has(e.pointerId) || fingers.size > 2) return
    const a = grip()
    fingers.set(e.pointerId, local(e))
    const b = grip()
    travelled += Math.hypot(b.x - a.x, b.y - a.y)
    const z = a.d > 10 && b.d > 10 ? Math.min(MAX, Math.max(1, view.z * (b.d / a.d))) : view.z
    const k = z / view.z
    raw = { z, x: b.x - (a.x - view.x) * k, y: b.y - (a.y - view.y) * k }
  }
  function up(e: PointerEvent) {
    if (!fingers.delete(e.pointerId) || e.type !== 'pointerup' || travelled > 10) return
    const p = local(e), t = e.timeStamp
    if (t - tapped.t < 320 && Math.hypot(p.x - tapped.x, p.y - tapped.y) < 40) {
      zoom(zoomed ? 1 : 3, p.x, p.y)
      tapped.t = 0
    } else tapped = { t, ...p }
  }
  $effect(() => {
    const wheel = (e: WheelEvent) => {
      e.preventDefault()
      const p = local(e)
      zoom(view.z * Math.exp(-e.deltaY * (e.ctrlKey ? 0.01 : 0.002)), p.x, p.y)
    }
    stage.addEventListener('wheel', wheel, { passive: false })
    return () => stage.removeEventListener('wheel', wheel)
  })

  // --- Brightness ---

  let tuning = $state<'' | 'light' | 'sharp'>('')
  let saver: ReturnType<typeof setTimeout> | undefined
  function tuned() {
    clearTimeout(saver)
    saver = setTimeout(store, 600)
  }
  function store() {
    clearTimeout(saver)
    saver = undefined
    attempt(() => put(`/media/${m.id}/look`, { brightness: m.brightness, contrast: m.contrast, sharpness: m.sharpness, clarity: m.clarity }))
  }
  function set(b: number, c: number) { m.brightness = b; m.contrast = c; tuned() }
  function auto() {
    const c = document.createElement('canvas')
    c.width = c.height = 64
    const x = c.getContext('2d')!
    x.drawImage(video, 0, 0, 64, 64)
    set(autoBrightness(x.getImageData(0, 0, 64, 64).data), 1)
  }

  // --- Snapshots ---

  let part = $state(true) // save only what the zoom shows
  let saving = $state(false)
  let done = $state(false)
  let flash = $state(0)
  let last = $state('')
  const stop = new AbortController()

  async function snapshot() {
    if (saving || !ready || job) return
    saving = true
    await attempt(async () => {
      video.pause()
      await settled()
      render()
      const { x, y, w, h } = part ? area() : { x: 0, y: 0, w: vw, h: vh }
      const when = times[index]
      const c = document.createElement('canvas')
      c.width = w; c.height = h
      const g = c.getContext('2d')!
      g.drawImage(enhanced ? canvas : video, x, y, w, h, 0, 0, w, h)
      if (look(m)) {
        const d = g.getImageData(0, 0, w, h)
        applyLook(d.data, m.brightness, m.contrast)
        g.putImageData(d, 0, 0)
      }
      flash++
      // Small cut-outs stay lossless, they will be looked at closely.
      const type = w * h < 1_300_000 ? 'png' : 'jpeg'
      const blob = await new Promise<Blob | null>((r) => c.toBlob(r, 'image/' + type, 0.95))
      if (!blob) throw new Error('Das Bild konnte nicht erstellt werden')
      const up = await upload(new File([blob], 'snapshot.' + type), stop.signal, () => {})
      await post(`/media/${m.id}/snapshots`, { upload: up, at: Math.max(0, when) })
      m.snapshots++
      app.snaps++
      feeds.clear()
      if (last) URL.revokeObjectURL(last)
      last = URL.createObjectURL(blob)
      done = true
      setTimeout(() => (done = false), 1400)
    })
    saving = false
  }

  function key(e: KeyboardEvent) {
    if (e.metaKey || e.ctrlKey || e.altKey) return
    const slider = (e.target as HTMLElement).tagName === 'INPUT'
    const k = e.key
    if (k === 'Escape') onclose()
    else if (k === ' ' && (e.target as HTMLElement).tagName !== 'BUTTON') toggle()
    else if (!slider && k === 'ArrowLeft') e.shiftKey ? jump(-1) : step(-1)
    else if (!slider && k === 'ArrowRight') e.shiftKey ? jump(1) : step(1)
    else if (k === '+') zoom(view.z * 1.5)
    else if (k === '-') zoom(view.z / 1.5)
    else if (k === '0') zoom(1)
    else if (k === 's') { if (!e.repeat) snapshot() }
    else return
    e.preventDefault()
  }

  $effect(() => {
    root.focus()
    return () => {
      clearInterval(holding)
      cancel()
      if (saver) store()
      if (last) URL.revokeObjectURL(last)
    }
  })
</script>

<svelte:window onkeydown={key} />

<div class="studio" bind:this={root} tabindex="-1" role="dialog" aria-modal="true" aria-label="Einzelbilder">
  <div class="top">
    <button class="icon" onclick={onclose} aria-label="Einzelbilder schließen"><ArrowLeft /></button>
    <span class="grow time" role="status"><b>{stamp(times[index])}</b><span class="dim small">Bild {index + 1} von {times.length}</span></span>
    <Veil />
  </div>

  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="stage" bind:this={stage} bind:clientWidth={sw} bind:clientHeight={sh} onpointerdown={down} onpointermove={move} onpointerup={up} onpointercancel={up}>
    <!-- svelte-ignore a11y_media_has_caption -->
    <video bind:this={video} class="veil veil-full" style:--look={compare ? undefined : look(m)} src="/api/files/{file}?proxy" playsinline preload="auto" muted={muted || speed < 1}
      style:width="{bw}px" style:height="{bh}px" style:transform="translate({view.x}px, {view.y}px) scale({view.z})"
      onloadedmetadata={() => { vw = video.videoWidth; vh = video.videoHeight }} onloadeddata={opened} onseeked={seeked}
      ontimeupdate={() => { if (!exact && !video.paused) index = frameAt(times, video.currentTime) }}
      onplay={() => (paused = false)} onpause={() => (paused = true)} onerror={() => (failed = true)}></video>
    <canvas bind:this={canvas} class="veil veil-full" hidden={!enhanced || compare} style:--look={look(m)}
      style:width="{bw}px" style:height="{bh}px" style:transform="translate({view.x}px, {view.y}px) scale({view.z})"></canvas>
    {#if failed}<p class="fail">Dieses Video kann der Browser nicht abspielen.</p>{:else if !ready}<p class="fail">Lädt …</p>{/if}
    {#key flash}{#if flash}<div class="flash"></div>{/if}{/key}
  </div>
  {#if m.snapshots}
    <button class="shots" onclick={onsnapshots} aria-label="{m.snapshots} Snapshots dieses Videos ansehen">{#if last}<img class="veil" src={last} alt="" />{:else}<Camera size={20} />{/if}<i>{m.snapshots}</i></button>
  {/if}

  {#if job}
    <div class="job" role="status"><span>{job.label} …</span><progress max={job.total} value={job.done}></progress><button onclick={() => show(job!.at)}>Abbrechen</button></div>
  {:else if note}<p class="job" role="status">{note}</p>{/if}
  {#if (enhanced || look(m)) && !job}
    <button class="pill compare" aria-pressed={compare} onpointerdown={(e) => { e.currentTarget.setPointerCapture(e.pointerId); compare = true }} onpointerup={() => (compare = false)} onpointercancel={() => (compare = false)}
      onclick={(e) => { if (!e.detail) compare = !compare }} oncontextmenu={(e) => e.preventDefault()}>{compare ? 'Original' : 'Vergleichen'}</button>
  {/if}

  <div class="panel">
    {#if tuning === 'sharp'}
      <div class="tune">
        {#each [['sharpness', 'Schärfe'], ['clarity', 'Klarheit']] as const as [k, n]}
          <label><span>{n}</span><input type="range" min="0" max="1" step="0.05" value={m[k]} disabled={!enhancer?.works} oninput={(e) => { m[k] = Number(e.currentTarget.value); tuned() }} /><output>{Math.round(m[k] * 100)} %</output></label>
        {/each}
        <div class="row"><button class="pill grow" onclick={sharpest} disabled={!ready || !!job}><Focus size={17} />Schärfstes Bild</button><button class="pill grow" class:on={stacked} aria-pressed={!!stacked} onclick={denoise} disabled={!ready || !!job || !enhancer?.works}>Entrauschen</button></div>
      </div>
    {:else if tuning}
      <div class="tune">
        <label><span>Helligkeit</span><input type="range" min="0.5" max="3" step="0.05" value={m.brightness} oninput={(e) => set(Number(e.currentTarget.value), m.contrast)} /><output>{Math.round(m.brightness * 100)} %</output></label>
        <label><span>Kontrast</span><input type="range" min="0.5" max="2" step="0.05" value={m.contrast} oninput={(e) => set(m.brightness, Number(e.currentTarget.value))} /><output>{Math.round(m.contrast * 100)} %</output></label>
        <div class="row"><button class="pill grow" onclick={auto} disabled={!ready}>Automatisch</button><button class="pill grow" onclick={() => set(1, 1)} disabled={!look(m)}>Zurücksetzen</button></div>
      </div>
    {/if}
    <input class="scrub" type="range" min="0" max={times.length - 1} step="1" value={index} disabled={!ready} aria-label="Bild" aria-valuetext="Bild {index + 1}, {stamp(times[index])}" oninput={(e) => show(Number(e.currentTarget.value))} />
    <div class="keys">
      <button onclick={() => jump(-1)} disabled={!ready} aria-label="1 Sekunde zurück"><Rewind size={22} /></button>
      <button class="frame" onpointerdown={(e) => hold(e, -1)} onpointerup={release} onpointercancel={release} onclick={(e) => { if (!e.detail) step(-1) }} oncontextmenu={(e) => e.preventDefault()} disabled={!ready} aria-label="1 Bild zurück"><StepBack size={24} /></button>
      <button onclick={toggle} disabled={!ready} aria-label={paused ? 'Abspielen' : 'Pause'}>{#if paused}<Play size={28} fill="currentColor" />{:else}<Pause size={28} fill="currentColor" />{/if}</button>
      <button class="frame" onpointerdown={(e) => hold(e, 1)} onpointerup={release} onpointercancel={release} onclick={(e) => { if (!e.detail) step(1) }} oncontextmenu={(e) => e.preventDefault()} disabled={!ready} aria-label="1 Bild vor"><StepForward size={24} /></button>
      <button onclick={() => jump(1)} disabled={!ready} aria-label="1 Sekunde vor"><Forward size={22} /></button>
    </div>
    <div class="tools">
      <button class="pill" onclick={() => (speed = speeds[(speeds.indexOf(speed) + 1) % speeds.length])} aria-label="Tempo {speed.toLocaleString('de')}-fach"><Gauge size={17} />{speed.toLocaleString('de')}×</button>
      <button class="pill" class:on={tuning === 'light'} class:set={look(m)} onclick={() => (tuning = tuning === 'light' ? '' : 'light')} aria-expanded={tuning === 'light'} aria-label="Helligkeit"><Sun size={18} /></button>
      <button class="pill" class:on={tuning === 'sharp'} class:set={enhanced} onclick={() => (tuning = tuning === 'sharp' ? '' : 'sharp')} aria-expanded={tuning === 'sharp'} aria-label="Schärfe"><Sparkles size={18} /></button>
      <span class="pill zoom">
        <button onclick={() => zoom(view.z / 1.5)} disabled={!zoomed} aria-label="Verkleinern"><ZoomOut size={18} /></button>
        <button class="z" onclick={() => zoom(zoomed ? 1 : 3)} aria-label="Zoom {view.z.toFixed(1)}-fach, umschalten">{view.z.toLocaleString('de', { maximumFractionDigits: 1 })}×</button>
        <button onclick={() => zoom(view.z * 1.5)} disabled={view.z >= MAX} aria-label="Vergrößern"><ZoomIn size={18} /></button>
      </span>
    </div>
    <div class="row">
      <button class="btn primary grow" onclick={snapshot} disabled={!ready || saving || !!job}><Camera size={20} />{saving ? 'Wird gespeichert …' : done ? 'Gespeichert' : zoomed && part ? 'Ausschnitt speichern' : 'Snapshot speichern'}</button>
      {#if zoomed}<button class="pill" class:on={!part} aria-pressed={!part} onclick={() => (part = !part)}>Ganzes Bild</button>{/if}
    </div>
  </div>
</div>

<style>
  .studio { position: fixed; inset: 0; z-index: 60; background: #000; color: #fff; display: grid; grid-template: auto minmax(0, 1fr) auto / minmax(0, 1fr); outline: none; user-select: none; -webkit-user-select: none; -webkit-touch-callout: none; overscroll-behavior: contain; touch-action: manipulation; }
  .top { grid-area: 1 / 1; display: flex; align-items: center; gap: 8px; padding: calc(var(--top) + 8px) 8px 6px; }
  .time { display: grid; line-height: 1.25; font-variant-numeric: tabular-nums; }
  .dim { opacity: 0.7; }
  .stage { grid-area: 2 / 1; position: relative; overflow: hidden; touch-action: none; cursor: grab; }
  .stage:active { cursor: grabbing; }
  video, canvas { position: absolute; left: 0; top: 0; max-width: none; transform-origin: 0 0; will-change: transform; pointer-events: none; }
  .fail { position: absolute; inset: 45% 20px auto; text-align: center; opacity: 0.8; }
  .flash { position: absolute; inset: 0; background: #fff; opacity: 0; animation: flash 0.35s ease-out; pointer-events: none; }
  @keyframes flash { from { opacity: 0.8; } }
  .shots { grid-area: 2 / 1; place-self: end start; margin: 10px; width: 46px; height: 46px; border-radius: 10px; background: rgb(40 40 40 / 0.9); box-shadow: 0 0 0 2px #fff; display: grid; place-items: center; position: relative; }
  .shots img { position: absolute; inset: 0; width: 100%; height: 100%; clip-path: inset(0 round 10px); object-fit: cover; border-radius: 10px; }
  .shots i { position: absolute; top: -8px; right: -8px; min-width: 20px; height: 20px; padding: 0 5px; border-radius: 10px; background: var(--accent); color: var(--on-accent); font: 700 0.72rem/20px system-ui; }
  .panel { grid-area: 3 / 1; display: grid; gap: 10px; padding: 10px 14px calc(var(--bottom) + 12px); background: #121416; width: 100%; max-width: 620px; margin: 0 auto; border-radius: 16px 16px 0 0; }
  .panel > * { min-width: 0; }
  input[type='range'] { width: 100%; min-width: 0; height: 30px; margin: 0; accent-color: var(--accent); }
  .btn :global(svg) { flex: none; }
  .keys { display: grid; grid-template-columns: repeat(5, 1fr); gap: 6px; }
  .keys button { height: 50px; display: grid; place-items: center; border-radius: 12px; touch-action: none; }
  .keys .frame { background: #2a2e32; }
  .keys button:active { background: #3a3f44; }
  .pill.set:not(.on) { box-shadow: inset 0 0 0 2px var(--accent); }
  .job { grid-area: 2 / 1; position: relative; place-self: start center; white-space: nowrap; margin: 12px; padding: 8px 14px; border-radius: 14px; background: rgb(20 22 24 / 0.9); display: flex; align-items: center; gap: 10px; font-size: 0.88rem; max-width: calc(100% - 24px); }
  .job progress { width: 70px; accent-color: var(--accent); }
  .job button { font-weight: 700; min-height: 32px; }
  .pill.compare { grid-area: 2 / 1; position: relative; place-self: end; margin: 10px; background: rgb(40 40 40 / 0.85); touch-action: none; }
  .tools { display: flex; gap: 6px; justify-content: space-between; }
  .pill { min-height: 44px; padding: 0 13px; border-radius: 12px; background: #2a2e32; display: inline-flex; align-items: center; justify-content: center; gap: 6px; font-size: 0.9rem; font-weight: 600; font-variant-numeric: tabular-nums; white-space: nowrap; }
  .pill.on { background: #fff; color: #111; }
  .zoom { padding: 0; gap: 0; }
  .zoom button { width: 44px; height: 44px; display: grid; place-items: center; }
  .zoom .z { width: 50px; }
  .tune { display: grid; gap: 4px; }
  .tune label { display: grid; grid-template-columns: 84px 1fr 52px; align-items: center; gap: 8px; font-size: 0.88rem; }
  .tune output { text-align: right; font-variant-numeric: tabular-nums; }
  @media (max-height: 520px) and (orientation: landscape) {
    .studio { grid-template: auto minmax(0, 1fr) / minmax(0, 1fr) 330px; }
    .top { grid-area: 1 / 2; }
    .stage { grid-area: 1 / 1 / 3 / 2; }
    .shots { grid-area: 2 / 1; }
    .pill { padding: 0 9px; }
    .zoom { padding: 0; }
    .zoom button { width: 38px; }
    .panel { grid-area: 2 / 2; align-self: end; border-radius: 0; max-height: 100%; overflow-y: auto; }
  }
</style>
