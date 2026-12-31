<script lang="ts">
  import { untrack, type Snippet } from 'svelte'
  import { get, post, type CreatorRow, type Media } from '../lib/api'
  import { app, attempt, feeds, forget } from '../lib/app.svelte'
  import { ago, clock, platformName, stamp } from '../lib/format'
  import Avatar from './Avatar.svelte'
  import Sheet from './Sheet.svelte'
  import Viewer from './Viewer.svelte'
  import TopActions from './TopActions.svelte'
  import Veil from './Veil.svelte'
  import AlbumPicker from './AlbumPicker.svelte'
  import Search from '@lucide/svelte/icons/search'
  import Sliders from '@lucide/svelte/icons/sliders-horizontal'
  import Grid from '@lucide/svelte/icons/grid-3x3'
  import Rows from '@lucide/svelte/icons/rows-3'
  import Camera from '@lucide/svelte/icons/camera'
  import Heart from '@lucide/svelte/icons/heart'
  import Layers from '@lucide/svelte/icons/layers'
  import Music from '@lucide/svelte/icons/music'
  import CheckCircle from '@lucide/svelte/icons/circle-check'
  import FolderPlus from '@lucide/svelte/icons/folder-plus'
  import FolderMinus from '@lucide/svelte/icons/folder-minus'
  import Trash from '@lucide/svelte/icons/trash-2'
  import X from '@lucide/svelte/icons/x'

  // `base` fixes part of the filter, e.g. { album: 3 }.
  let { base = {}, id, header, strip = false, empty }: { base?: Record<string, string | number>; id: string; header: Snippet; strip?: boolean; empty: Snippet } = $props()

  const blank = { q: '', platform: '', kind: '', creator: '', sort: 'downloaded', dir: untrack(() => (base.video ? 'asc' : 'desc')) } // a video first, then its snapshots
  // svelte-ignore state_referenced_locally
  const key = 'filter:' + id
  let f = $state({ ...blank, ...JSON.parse(sessionStorage.getItem(key) ?? '{}') })
  let view = $state(localStorage.getItem('view') ?? 'grid')
  let items = $state<Media[]>([])
  let next = $state('')
  let latest = $state(0)
  let loading = $state(false)
  let loaded = $state(false)
  let creators = $state<CreatorRow[]>([])
  let searching = $state(!!f.q)
  let sorting = $state(false)
  let viewing = $state<number | null>(null)
  let selecting = $state(false)
  let picked = $state<number[]>([])
  let picking = $state(false)
  let sentinel: HTMLElement

  const query = $derived.by(() => {
    const p = new URLSearchParams()
    for (const [k, v] of Object.entries({ ...f, ...base })) if (v !== '') p.set(k, String(v))
    return p.toString()
  })
  const filtered = $derived(!!(f.q || f.platform || f.kind || f.creator))
  const fresh = $derived(loaded && !f.q && app.status.latest > latest && latest > 0)

  let run = 0
  async function load(more = false) {
    if (more && (loading || !next)) return
    const mine = ++run
    loading = true
    const r = await attempt(() => get<{ items: Media[]; next: string }>(`/media?${query}${more ? '&cursor=' + next : ''}`))
    if (mine !== run) return
    loading = false
    loaded = true
    if (!r) { if (more) next = ''; return }
    if (more) {
      const have = new Set(items.map((m) => m.id))
      items.push(...r.items.filter((m) => !have.has(m.id)))
    } else {
      items = r.items
      latest = Math.max(app.status.latest, ...r.items.map((m) => m.id), 0)
    }
    next = r.next
  }

  $effect(() => {
    const q = query
    sessionStorage.setItem(key, JSON.stringify(f))
    const cached = feeds.get(q)
    untrack(() => {
      if (cached && !loaded) {
        items = cached.items; next = cached.next; latest = cached.latest; loaded = true
        requestAnimationFrame(() => scrollTo(0, cached.scroll))
      }
    })
    const t = cached && untrack(() => loaded && items.length === cached.items.length) ? 0 : setTimeout(() => load(), untrack(() => (f.q ? 250 : 0)))
    feeds.delete(q)
    return () => {
      clearTimeout(t)
      if (untrack(() => loaded)) feeds.set(q, untrack(() => ({ items: $state.snapshot(items) as Media[], next, latest, scroll: lastScroll })))
    }
  })

  let lastScroll = 0
  $effect(() => {
    const s = () => { if (viewing === null) lastScroll = scrollY }
    addEventListener('scroll', s, { passive: true })
    const o = new IntersectionObserver((e) => { if (e[0].isIntersecting) load(true) }, { rootMargin: '900px' })
    o.observe(sentinel)
    if (strip) attempt(async () => { creators = await get('/creators') })
    return () => { removeEventListener('scroll', s); o.disconnect() }
  })

  // A snapshot's "show in video" leads here.
  $effect(() => {
    if (!app.open || !loaded || loading) return
    const i = items.findIndex((m) => m.id === app.open!.id)
    if (i >= 0) viewing = i
    else app.open = null
  })

  function reload() {
    scrollTo({ top: 0 })
    feeds.clear()
    load()
    if (strip) attempt(async () => { creators = await get('/creators') })
  }

  // A long press starts a selection, as in photo apps.
  let press: ReturnType<typeof setTimeout>
  let pressed = false
  function down(m: Media) {
    pressed = false
    press = setTimeout(() => { pressed = true; selecting = true; toggle(m.id) }, 480)
  }
  function click(i: number) {
    clearTimeout(press)
    if (pressed) { pressed = false; return }
    if (selecting) toggle(items[i].id)
    else viewing = i
  }
  function toggle(mid: number) { picked = picked.includes(mid) ? picked.filter((x) => x !== mid) : [...picked, mid] }
  function done() { selecting = false; picked = [] }

  async function act(action: string, msg: string) {
    if (action === 'delete' && !confirm(`${picked.length} Medien endgültig löschen? Abos laden sie nicht erneut.`)) return
    if (!(await attempt(() => post('/media/actions', { ids: picked, action, album: base.album }), msg))) return
    if (action === 'favorite') for (const m of items) if (picked.includes(m.id)) m.favorite = true
    if (action === 'delete' || action === 'album_remove') {
      if (action === 'delete') forget(picked)
      items = items.filter((m) => !picked.includes(m.id))
    }
    done()
  }

  let snaps = app.snaps
  function closed(i: number) {
    viewing = null
    if (snaps !== app.snaps && (base.video || f.kind === 'snapshot')) load()
    snaps = app.snaps
    document.querySelector(`[data-i="${i}"]`)?.scrollIntoView({ block: 'nearest' })
  }
</script>

<div class="page full">
  <div class="head">
    {@render header()}
    <button class="icon" onclick={() => { searching = !searching; if (!searching) f.q = '' }} aria-label="Suchen" aria-pressed={searching}><Search size={21} /></button>
    <button class="icon" onclick={() => { view = view === 'grid' ? 'list' : 'grid'; localStorage.setItem('view', view) }} aria-label={view === 'grid' ? 'Große Ansicht' : 'Rasteransicht'}>{#if view === 'grid'}<Rows size={21} />{:else}<Grid size={21} />{/if}</button>
    <button class="icon" onclick={() => (sorting = true)} aria-label="Sortieren und filtern"><Sliders size={21} color={filtered || f.sort !== 'downloaded' || f.dir !== blank.dir ? 'var(--accent)' : 'currentColor'} /></button>
    {#if strip}<TopActions />{:else}<Veil />{/if}
  </div>

  {#if searching}
    <!-- svelte-ignore a11y_autofocus -->
    <input class="search" type="search" placeholder="Titel, Beschreibung oder Name" aria-label="Suche" bind:value={f.q} autofocus />
  {/if}

  {#if strip && creators.length > 1}
    <div class="chips people">
      {#each creators as c (c.id)}
        <button class="person" class:on={f.creator === String(c.id)} class:off={f.creator && f.creator !== String(c.id)} aria-pressed={f.creator === String(c.id)} onclick={() => (f.creator = f.creator === String(c.id) ? '' : String(c.id))}>
          <span class="ring"><Avatar id={c.id} name={c.name} has={c.has_avatar} size={54} /></span><span class="cut small">{c.name}</span>
        </button>
      {/each}
    </div>
  {/if}

  {#if base.creator}
    <div class="chips kinds">
      {#each [['', 'Alle'], ['video', 'Videos'], ['image', 'Bilder'], ['snapshot', 'Snapshots']] as [k, n]}<button class="chip" class:on={f.kind === k} aria-pressed={f.kind === k} onclick={() => (f.kind = k)}>{n}</button>{/each}
    </div>
  {/if}

  {#if fresh}<button class="btn primary small new" onclick={reload}>Neue Downloads anzeigen</button>{/if}

  {#if loaded && !items.length && !loading}
    <div class="empty">
      {#if f.kind === 'snapshot' && !f.q}<p>Noch keine Snapshots. Öffne ein Video und tippe rechts auf die Lupe, um einzelne Bilder zu speichern.</p>{:else if filtered}<p>Nichts gefunden.</p><button class="btn" onclick={() => (f = { ...blank })}>Filter zurücksetzen</button>{:else}{@render empty()}{/if}
    </div>
  {/if}

  <div class={view}>
    {#each items as m, i (m.id)}
      {#if f.kind === 'snapshot' && (i === 0 || items[i - 1].parent?.id !== m.parent?.id)}
        {#if m.parent}<a class="from" href="/video/{m.parent.id}">{#if m.parent.has_thumb}<img class="veil" src="/api/thumbs/{m.parent.id}" alt="" loading="lazy" />{/if}<span class="grow"><span class="small muted">Aus dem Video</span><b class="cut">{m.parent.title || 'Ohne Titel'}</b></span></a>
        {:else}<p class="from small muted">Video gelöscht</p>{/if}
      {/if}
      <button class="tile" data-i={i} class:sel={picked.includes(m.id)} aria-label={m.title || 'Medium öffnen'} onpointerdown={() => down(m)} onpointerup={() => clearTimeout(press)} onpointercancel={() => clearTimeout(press)} onpointerleave={() => clearTimeout(press)} oncontextmenu={(e) => e.preventDefault()} onclick={() => click(i)}>
        <span class="pic" style:aspect-ratio={view === 'list' && m.width ? `${Math.max(0.8, m.width / m.height)}` : undefined}>
          {#if m.has_thumb}<img class="veil" src="/api/thumbs/{m.id}" alt="" loading="lazy" draggable="false" />{:else}<Music size={30} />{/if}
          <span class="badge">{#if m.snap_at !== null}<Camera size={14} />{stamp(m.snap_at)}{:else if m.kind === 'gallery'}<Layers size={14} />{:else if m.kind === 'audio'}<Music size={14} />{/if}{#if m.duration && m.kind !== 'gallery'}{clock(m.duration)}{/if}</span>
          {#if m.favorite}<span class="fav"><Heart size={14} fill="currentColor" /></span>{/if}
          {#if picked.includes(m.id)}<span class="mark"><CheckCircle size={28} /></span>{/if}
        </span>
        {#if view === 'list'}
          <span class="meta">
            {#if m.creator}<Avatar id={m.creator.id} name={m.creator.name} has={m.creator.has_avatar} size={36} />{/if}
            <span class="grow"><span class="title">{m.title || 'Ohne Titel'}</span><span class="small muted cut" style="display:block">{m.creator?.name} · {platformName[m.platform]} · {ago(f.sort === 'published' ? m.published_at : m.downloaded_at)}</span></span>
          </span>
        {/if}
      </button>
    {/each}
  </div>
  <div bind:this={sentinel}></div>
  {#if loading}<p class="muted small" style="text-align:center;padding:20px">Lädt …</p>{/if}
</div>

{#if selecting}
  <div class="bar">
    <button class="icon" onclick={done} aria-label="Auswahl beenden"><X /></button>
    <span class="grow">{picked.length} ausgewählt</span>
    <button class="icon" disabled={!picked.length} onclick={() => act('favorite', 'Zu Favoriten hinzugefügt')} aria-label="Zu Favoriten"><Heart /></button>
    <button class="icon" disabled={!picked.length} onclick={() => (picking = true)} aria-label="Zu Album"><FolderPlus /></button>
    {#if base.album}<button class="icon" disabled={!picked.length} onclick={() => act('album_remove', 'Aus dem Album entfernt')} aria-label="Aus Album entfernen"><FolderMinus /></button>{/if}
    <button class="icon" disabled={!picked.length} onclick={() => act('delete', 'Gelöscht')} aria-label="Löschen"><Trash /></button>
  </div>
{/if}

{#if picking}<AlbumPicker ids={picked} onclose={() => { picking = false; done() }} />{/if}
{#if viewing !== null}<Viewer bind:items start={viewing} onclose={closed} onmore={() => load(true)} />{/if}

{#if sorting}
  <Sheet title="Sortieren und filtern" onclose={() => (sorting = false)}>
    <div class="stack">
      <div class="cols">
        <label class="field"><span>Sortieren nach</span><select bind:value={f.sort}><option value="downloaded">Download</option><option value="published">Veröffentlichung</option></select></label>
        <label class="field"><span>Reihenfolge</span><select bind:value={f.dir}><option value="desc">Neueste zuerst</option><option value="asc">Älteste zuerst</option></select></label>
        <label class="field"><span>Plattform</span><select bind:value={f.platform}><option value="">Alle</option>{#each Object.entries(platformName) as [k, n]}<option value={k}>{n}</option>{/each}</select></label>
        <label class="field"><span>Art</span><select bind:value={f.kind}><option value="">Alle</option><option value="video">Videos</option><option value="image">Bilder</option><option value="audio">Audio</option><option value="snapshot">Snapshots</option></select></label>
      </div>
      {#if strip}
        <label class="field"><span>Profil</span><select bind:value={f.creator}><option value="">Alle</option>{#each [...creators].sort((a, b) => a.name.localeCompare(b.name)) as c}<option value={String(c.id)}>{c.name} ({c.count})</option>{/each}</select></label>
      {/if}
      <div class="row">
        <button class="btn grow" onclick={() => (f = { ...blank })}>Zurücksetzen</button>
        <button class="btn grow" onclick={() => { sorting = false; selecting = true }}>Auswählen</button>
        <button class="btn primary grow" onclick={() => (sorting = false)}>Fertig</button>
      </div>
    </div>
  </Sheet>
{/if}

<style>
  .kinds { padding-block: 4px 12px; }
  .from { grid-column: 1 / -1; display: flex; align-items: center; gap: 10px; min-height: 56px; margin: 0; padding: 12px 13px 6px; text-decoration: none; }
  .from img { width: 36px; height: 48px; object-fit: cover; border-radius: 6px; flex: none; clip-path: inset(0 round 6px); }
  .from b, .from .small { display: block; }
  .search { margin: 4px 0 10px; }
  .people { gap: 12px; padding-block: 6px 12px; }
  .person { flex: none; width: 66px; display: grid; justify-items: center; gap: 4px; }
  .person .cut { width: 100%; text-align: center; font-size: 0.74rem; color: var(--muted); }
  .ring { padding: 3px; border-radius: 50%; border: 2px solid var(--line); }
  .person.on .ring { border-color: var(--accent); }
  .person.on .cut { color: var(--text); }
  .person.off { opacity: 0.45; }
  .new { display: flex; margin: 0 auto 10px; position: sticky; top: calc(var(--top) + 8px); z-index: 5; }
  .grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(max(110px, 14%), 1fr)); gap: 3px; margin: 0 -13px; }
  .list { background: none; overflow: visible; display: grid; gap: 20px; grid-template-columns: repeat(auto-fill, minmax(min(100%, 320px), 1fr)); align-items: start; }
  .list > * + * { border: 0; }
  .tile { display: block; text-align: left; min-width: 0; user-select: none; -webkit-user-select: none; -webkit-touch-callout: none; touch-action: manipulation; }
  .pic { position: relative; display: grid; place-items: center; background: var(--raised); color: var(--muted); aspect-ratio: 3 / 4; overflow: hidden; border-radius: 4px; }
  .list .pic { border-radius: var(--r); }
  .pic img { position: absolute; width: 100%; height: 100%; object-fit: cover; }
  .sel .pic img { transform: scale(0.9); border-radius: 8px; }
  .badge { position: absolute; right: 5px; bottom: 5px; display: flex; gap: 4px; align-items: center; color: #fff; font-size: 0.74rem; font-weight: 600; font-variant-numeric: tabular-nums; background: rgb(0 0 0 / 0.6); border-radius: 5px; padding: 1px 5px; }
  .badge:empty { display: none; }
  .fav { position: absolute; left: 6px; bottom: 6px; color: #fff; filter: drop-shadow(0 0 3px #000); }
  .mark { position: absolute; top: 8px; right: 8px; color: var(--on-accent); background: var(--accent); border-radius: 50%; }
  .meta { display: flex; gap: 10px; padding-top: 10px; }
  .title { display: -webkit-box; -webkit-line-clamp: 2; line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; font-weight: 550; line-height: 1.3; overflow-wrap: anywhere; }
  .bar { position: fixed; z-index: 30; left: 0; right: 0; bottom: 0; display: flex; align-items: center; gap: 2px; background: var(--surface); border-top: 1px solid var(--line); padding: 6px 8px calc(6px + var(--bottom)); }
</style>
