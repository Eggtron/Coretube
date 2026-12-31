<script lang="ts">
  import { untrack } from 'svelte'
  import { post, type Media } from '../lib/api'
  import { app, attempt, forget, go } from '../lib/app.svelte'
  import Studio from './Studio.svelte'
  import Picture from './Picture.svelte'
  import Slide from './Slide.svelte'
  import Veil from './Veil.svelte'
  import AlbumPicker from './AlbumPicker.svelte'
  import ArrowLeft from '@lucide/svelte/icons/arrow-left'

  let { items = $bindable(), start, onclose, onmore }: { items: Media[]; start: number; onclose: (index: number) => void; onmore: () => void } = $props()
  // svelte-ignore state_referenced_locally
  let cur = $state(start)
  let muted = $state(false)
  let picking = $state<number | null>(null)
  let el: HTMLElement
  let then: (() => void) | null = null
  let studio = $state<{ m: Media; file: number; at: number; still: boolean } | null>(null)
  let through = false // leaving the studio and the viewer in one go

  // The browser's back gesture closes the viewer instead of leaving the page.
  $effect(() => {
    history.pushState({ viewer: true }, '')
    const pop = () => {
      if (studio) { studio = null; if (!through) { el.focus(); return } }
      onclose(cur)
      then?.()
    }
    addEventListener('popstate', pop)
    document.body.style.overflow = 'hidden'
    el.scrollTop = start * el.clientHeight
    el.focus()
    const o = untrack(() => app.open), m = untrack(() => items[start])
    app.open = null
    const clip = m?.files.find((f) => f.kind === 'video')
    if (o && o.id === m?.id && clip) enter(m, clip.id, o.at)
    return () => { removeEventListener('popstate', pop); document.body.style.overflow = '' }
  })

  function enter(m: Media, file: number, at: number) {
    history.pushState({ studio: true }, '')
    studio = { m, file, at, still: m.files.find((f) => f.id === file)?.kind === 'image' }
  }
  function snapshots(id: number) {
    then = () => go('/video/' + id)
    through = true
    history.go(-2)
  }

  function leave(next: (() => void) | null = null) {
    then = next
    history.back()
  }

  function scrolled() {
    const i = Math.round(el.scrollTop / el.clientHeight)
    if (i !== cur && items[i]) cur = i
    if (i > items.length - 6) onmore()
  }

  function key(e: KeyboardEvent) {
    if (picking !== null || studio) return
    if (e.key === 'Escape') leave()
    const d = e.key === 'ArrowDown' ? 1 : e.key === 'ArrowUp' ? -1 : 0
    if (d) { e.preventDefault(); el.scrollTo({ top: (cur + d) * el.clientHeight, behavior: 'smooth' }) }
  }

  async function remove(m: Media) {
    if (!confirm('Dieses Medium endgültig löschen? Abos laden es nicht erneut.')) return
    if (!(await attempt(() => post('/media/actions', { ids: [m.id], action: 'delete' }), 'Gelöscht'))) return
    forget([m.id])
    items = items.filter((x) => x.id !== m.id)
    if (!items.length) leave()
    else if (cur >= items.length) cur = items.length - 1
  }
</script>

<svelte:window onkeydown={key} onresize={() => (el.scrollTop = cur * el.clientHeight)} />

<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
<div class="viewer" bind:this={el} onscroll={scrolled} tabindex="0" role="feed" aria-label="Medien">
  {#each items as m, i (m.id)}
    <article>
      {#if Math.abs(i - cur) <= 1}
        <Slide {m} active={i === cur && !studio} bind:muted onalbum={() => (picking = m.id)} ondelete={() => remove(m)} onleave={leave} onstudio={(file, at) => enter(m, file, at)} />
      {/if}
    </article>
  {/each}
</div>
<button class="icon close" onclick={() => leave()} aria-label="Zurück"><ArrowLeft /></button>
<div class="veil-switch"><Veil /></div>
{#if studio}{@const s = studio}{#if s.still}<Picture m={s.m} file={s.file} onclose={() => history.back()} />{:else}<Studio m={s.m} file={s.file} at={s.at} {muted} onclose={() => history.back()} onsnapshots={() => snapshots(s.m.id)} />{/if}{/if}
{#if picking !== null}<AlbumPicker ids={[picking]} onclose={() => (picking = null)} />{/if}

<style>
  .viewer { position: fixed; inset: 0; z-index: 50; background: #000; color: #fff; overflow-y: auto; scroll-snap-type: y mandatory; overscroll-behavior: contain; scrollbar-width: none; outline: none; }
  .viewer::-webkit-scrollbar { display: none; }
  article { position: relative; height: 100%; scroll-snap-align: start; scroll-snap-stop: always; overflow: hidden; }
  .veil-switch { position: fixed; z-index: 51; top: calc(var(--top) + 8px); right: 8px; color: #fff; background: rgb(0 0 0 / 0.4); border-radius: 50%; }
  .close { position: fixed; z-index: 51; top: calc(var(--top) + 8px); left: 8px; color: #fff; background: rgb(0 0 0 / 0.4); }
</style>
