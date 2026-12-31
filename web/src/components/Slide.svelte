<script lang="ts">
  import { post, type Media } from '../lib/api'
  import { ago, clock, platformName, stamp } from '../lib/format'
  import { look } from '../lib/frames'
  import { app, attempt, go } from '../lib/app.svelte'
  import Avatar from './Avatar.svelte'
  import Heart from '@lucide/svelte/icons/heart'
  import FolderPlus from '@lucide/svelte/icons/folder-plus'
  import Download from '@lucide/svelte/icons/download'
  import External from '@lucide/svelte/icons/external-link'
  import Trash from '@lucide/svelte/icons/trash-2'
  import Volume from '@lucide/svelte/icons/volume-2'
  import VolumeX from '@lucide/svelte/icons/volume-x'
  import Maximize from '@lucide/svelte/icons/maximize'
  import Camera from '@lucide/svelte/icons/camera'
  import Scan from '@lucide/svelte/icons/scan-search'
  import Wand from '@lucide/svelte/icons/wand-sparkles'
  import Play from '@lucide/svelte/icons/play'

  let { m, active, muted = $bindable(), onalbum, ondelete, onleave, onstudio }: {
    m: Media; active: boolean; muted: boolean; onalbum: () => void; ondelete: () => void; onleave: (then: () => void) => void; onstudio: (file: number, at: number) => void
  } = $props()

  const visuals = $derived(m.files.filter((f) => f.kind !== 'audio').sort((a, b) => Number(b.ai) - Number(a.ai))) // the AI's version first
  const sound = $derived(m.files.find((f) => f.kind === 'audio'))
  let cx = $state(0) // position in a gallery
  let strip = $state<HTMLElement>()
  $effect(() => { if (visuals[0]?.ai) strip?.scrollTo({ left: 0, behavior: 'instant' }) }) // a new AI version comes into view
  let video = $state<HTMLVideoElement>()
  let audio = $state<HTMLAudioElement>()
  const player = $derived<HTMLMediaElement | undefined>(visuals[cx]?.kind === 'video' ? video : audio)
  let time = $state(0)
  let duration = $state(0)
  let paused = $state(true)
  let open = $state(false)
  let failed = $state(false)

  $effect(() => {
    const p = player
    if (!p) return
    if (!active) { p.pause(); return }
    if (p !== audio) audio?.pause()
    p.muted = muted
    p.play().catch(() => {
      // Browsers may refuse sound until the page was touched.
      if (p.muted || !p.isConnected) return
      muted = true
      p.muted = true
      p.play().catch(() => {})
    })
  })

  let lastTap = 0
  let tapTimer: ReturnType<typeof setTimeout>
  function tap() {
    const t = Date.now()
    if (t - lastTap < 280) {
      clearTimeout(tapTimer)
      lastTap = 0
      if (!m.favorite) favorite()
      return
    }
    lastTap = t
    tapTimer = setTimeout(() => { if (player) player.paused ? player.play() : player.pause() }, 280)
  }

  async function favorite() {
    m.favorite = !m.favorite
    const r = await attempt(() => post('/media/actions', { ids: [m.id], action: m.favorite ? 'favorite' : 'unfavorite' }))
    if (!r) m.favorite = !m.favorite
  }

  async function save() {
    const files = m.snap_at !== null ? [visuals[cx]] : m.files
    for (const f of files) {
      const a = document.createElement('a')
      a.href = `/api/files/${f.id}?download`
      a.download = ''
      a.click()
      if (files.length > 1) await new Promise((r) => setTimeout(r, 700))
    }
  }

  function fullscreen() {
    const v = video as any
    if (v?.requestFullscreen) v.requestFullscreen()
    else v?.webkitEnterFullscreen?.()
  }

  const events = {
    ontimeupdate: (e: Event) => { if (e.currentTarget === player) time = player!.currentTime },
    ondurationchange: (e: Event) => { if (e.currentTarget === player) duration = player!.duration },
    onplay: () => (paused = false),
    onpause: () => (paused = true),
    onerror: () => (failed = true),
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div class="stage" onclick={tap}>
  {#if visuals.length === 0}
    <img class="cover veil veil-full" src={m.has_thumb ? `/api/thumbs/${m.id}` : '/icon.svg'} alt="" />
  {:else}
    <div class="strip" bind:this={strip} onscroll={(e) => (cx = Math.round(e.currentTarget.scrollLeft / e.currentTarget.clientWidth))}>
      {#each visuals as f, i (f.id)}
        <div class="cell">
          {#if f.kind === 'image'}
            <img class="veil veil-full" src="/api/files/{f.id}" alt={m.title} loading={i === 0 ? 'eager' : 'lazy'} />
          {:else if i === cx}
            <!-- svelte-ignore a11y_media_has_caption -->
            <video class="veil veil-full" style:--look={look(m)} bind:this={video} src="/api/files/{f.id}" poster={m.has_thumb && i === 0 ? `/api/thumbs/${m.id}` : undefined} playsinline loop={m.duration < 120} preload={active ? 'auto' : 'metadata'} {...events}></video>
          {/if}
        </div>
      {/each}
    </div>
  {/if}
  {#if sound}<audio bind:this={audio} src="/api/files/{sound.id}" loop={visuals.length > 0} preload="metadata" {...events}></audio>{/if}
  {#if player && paused && active && !failed}<span class="big"><Play size={64} fill="currentColor" /></span>{/if}
  {#if failed}<p class="fail">Kann hier nicht abgespielt werden. Lade die Datei herunter oder wähle „Kompatibel“ als Videocodec.</p>{/if}
</div>

{#if visuals.length > 1}<div class="count">{visuals[0].ai ? (visuals[cx]?.ai ? 'KI' : 'Original') : `${cx + 1} / ${visuals.length}`}</div>{/if}

<div class="actions">
  {#if player}<button onclick={() => (muted = !muted)} aria-label={muted ? 'Ton an' : 'Ton aus'}>{#if muted}<VolumeX />{:else}<Volume />{/if}</button>{/if}
  {#if visuals[cx]?.kind === 'video'}<button onclick={() => onstudio(visuals[cx].id, video?.currentTime ?? 0)} aria-label="Einzelbilder, Zoom und Helligkeit"><Scan /></button>
  {:else if visuals[cx]}<button onclick={() => onstudio(visuals[cx].id, 0)} aria-label={m.snap_at !== null ? 'Vergrößern und mit KI schärfen' : 'Vergrößern'}>{#if m.snap_at !== null}<Wand />{:else}<Scan />{/if}</button>{/if}
  <button onclick={favorite} aria-label="Favorit" aria-pressed={m.favorite}><Heart fill={m.favorite ? 'var(--accent)' : 'none'} color={m.favorite ? 'var(--accent)' : 'currentColor'} /></button>
  <button onclick={onalbum} aria-label="Zu Album"><FolderPlus /></button>
  <button onclick={save} aria-label="Auf das Gerät laden"><Download /></button>
  {#if visuals[cx]?.kind === 'video' && !app.veiled}<button onclick={fullscreen} aria-label="Vollbild"><Maximize /></button>{/if}
  {#if m.source_url}<a href={m.source_url} target="_blank" rel="noreferrer" aria-label="Original öffnen"><External /></a>{/if}
  <button onclick={ondelete} aria-label="Löschen"><Trash /></button>
</div>

<div class="info">
  {#if m.creator}
    {@const c = m.creator}
    <button class="row who" onclick={() => onleave(() => go(`/creator/${c.id}`))}><Avatar id={c.id} name={c.name} has={c.has_avatar} size={36} /><b class="cut">{c.name}</b></button>
  {/if}
  <button class="text" class:open onclick={() => (open = !open)} aria-expanded={open}>{open ? m.description || m.title : m.title}</button>
  <p class="small dim">{platformName[m.platform]}{m.source_url || m.snap_at !== null ? '' : ' · Eigener Upload'} · {ago(m.published_at)}</p>
  {#if m.snap_at !== null}
    {@const p = m.parent}
    {#if p}<button class="origin" onclick={() => onleave(() => { app.open = { id: p.id, at: m.snap_at! }; go('/video/' + p.id) })}><Camera size={16} /><span class="cut">Snapshot bei {stamp(m.snap_at)} · Im Video zeigen</span></button>
    {:else}<p class="small dim">Snapshot bei {stamp(m.snap_at)} · Video gelöscht</p>{/if}
  {:else if m.snapshots}
    <button class="origin" onclick={() => onleave(() => go('/video/' + m.id))}><Camera size={16} />{m.snapshots === 1 ? '1 Snapshot' : `${m.snapshots} Snapshots`}</button>
  {/if}
  {#if player && duration > 0 && Number.isFinite(duration)}
    <div class="seek"><span>{clock(time)}</span><input type="range" min="0" max={duration} step="0.1" value={time} aria-label="Position" oninput={(e) => { player!.currentTime = Number(e.currentTarget.value) }} /><span>{clock(duration)}</span></div>
  {/if}
</div>

<style>
  .stage, .strip, .cell { position: absolute; inset: 0; }
  .strip { display: flex; overflow-x: auto; overflow-y: hidden; scroll-snap-type: x mandatory; scrollbar-width: none; }
  .strip::-webkit-scrollbar { display: none; }
  .cell { position: relative; inset: auto; flex: 0 0 100%; height: 100%; scroll-snap-align: start; scroll-snap-stop: always; }
  .cell img, .cell video, .cover { width: 100%; height: 100%; object-fit: contain; }
  .cover { position: absolute; inset: 0; margin: auto; max-width: 420px; padding: 24px; }
  .big { position: absolute; inset: 0; margin: auto; width: 64px; height: 64px; opacity: 0.75; pointer-events: none; filter: drop-shadow(0 2px 10px #000); }
  .fail { position: absolute; inset: 40% 80px auto 24px; text-align: center; background: rgb(0 0 0 / 0.7); padding: 14px; border-radius: 12px; font-size: 0.9rem; }
  .count { position: absolute; top: calc(var(--top) + 18px); left: 50%; transform: translateX(-50%); background: rgb(0 0 0 / 0.5); border-radius: 12px; padding: 2px 10px; font-size: 0.82rem; }
  .actions { position: absolute; right: 6px; bottom: calc(var(--bottom) + 96px); display: grid; gap: 2px; filter: drop-shadow(0 1px 3px rgb(0 0 0 / 0.8)); }
  .actions > * { width: 48px; height: 48px; display: grid; place-items: center; color: #fff; }
  .info { position: absolute; left: 0; right: 0; bottom: 0; padding: 60px 64px calc(var(--bottom) + 12px) 16px; background: linear-gradient(transparent, rgb(0 0 0 / 0.75)); display: grid; gap: 6px; pointer-events: none; }
  .info > :global(*) { pointer-events: auto; min-width: 0; }
  .who { justify-self: start; max-width: 100%; }
  .text { text-align: left; font-size: 0.94rem; display: -webkit-box; -webkit-line-clamp: 2; line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; overflow-wrap: anywhere; }
  .text.open { display: block; max-height: 40dvh; overflow-y: auto; white-space: pre-wrap; }
  .origin { justify-self: start; max-width: 100%; display: flex; align-items: center; gap: 7px; min-height: 36px; padding: 0 12px; border-radius: 18px; background: rgb(255 255 255 / 0.18); font-size: 0.84rem; font-weight: 600; }
  .dim { opacity: 0.75; }
  .seek { display: flex; align-items: center; gap: 10px; font-size: 0.78rem; font-variant-numeric: tabular-nums; margin-right: -48px; }
  @media (max-height: 560px) { .actions { grid-auto-flow: column; grid-template-rows: repeat(4, 48px); bottom: calc(var(--bottom) + 64px); } }
  .seek input { flex: 1; min-width: 0; accent-color: var(--accent); height: 28px; }
</style>
