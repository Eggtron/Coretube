<script lang="ts">
  import { del, get, post, put, type Album } from '../lib/api'
  import { attempt } from '../lib/app.svelte'
  import { media } from '../lib/format'
  import TopActions from '../components/TopActions.svelte'
  import Sheet from '../components/Sheet.svelte'
  import Plus from '@lucide/svelte/icons/plus'
  import More from '@lucide/svelte/icons/ellipsis-vertical'
  import Heart from '@lucide/svelte/icons/heart'

  let data = $state<{ favorites: Album; albums: Album[] }>()
  let editing = $state<{ id: number; name: string } | null>(null)

  const load = () => attempt(async () => { data = await get('/albums') })
  $effect(() => { load() })

  async function save(e: Event) {
    e.preventDefault()
    const a = editing!
    if (await attempt(() => (a.id ? put('/albums/' + a.id, { name: a.name }) : post('/albums', { name: a.name })), 'Gespeichert')) { editing = null; load() }
  }
  async function remove() {
    if (!confirm('Album löschen? Die Medien bleiben erhalten.')) return
    if (await attempt(() => del('/albums/' + editing!.id), 'Album gelöscht')) { editing = null; load() }
  }
</script>

{#snippet card(a: Album, href: string, fav: boolean)}
  <div class="album">
    <a {href}>
      <span class="covers" class:one={a.covers.length < 4}>
        {#each a.covers.slice(0, a.covers.length < 4 ? 1 : 4) as c}<img class="veil" src="/api/thumbs/{c}" alt="" loading="lazy" />{/each}
        {#if fav}<span class="heart"><Heart size={20} fill="currentColor" /></span>{/if}
      </span>
      <b class="cut">{a.name}</b><span class="small muted">{media(a.count)}</span>
    </a>
    {#if !fav}<button class="icon more" onclick={() => (editing = { id: a.id, name: a.name })} aria-label="{a.name} bearbeiten"><More size={20} /></button>{/if}
  </div>
{/snippet}

<div class="page full">
  <div class="head"><h1>Alben</h1><button class="icon" onclick={() => (editing = { id: 0, name: '' })} aria-label="Neues Album"><Plus /></button><TopActions /></div>
  {#if data}
    <div class="albums">
      {@render card(data.favorites, '/favorites', true)}
      {#each data.albums as a (a.id)}{@render card(a, '/album/' + a.id, false)}{/each}
    </div>
  {/if}
</div>

{#if editing}
  <Sheet title={editing.id ? 'Album bearbeiten' : 'Neues Album'} onclose={() => (editing = null)}>
    <form class="stack" onsubmit={save}>
      <!-- svelte-ignore a11y_autofocus -->
      <label class="field"><span>Name</span><input maxlength="80" required bind:value={editing.name} autofocus /></label>
      <button class="btn primary wide">Speichern</button>
      {#if editing.id}<button type="button" class="btn danger wide" onclick={remove}>Album löschen</button>{/if}
    </form>
  </Sheet>
{/if}

<style>
  .albums { display: grid; grid-template-columns: repeat(auto-fill, minmax(150px, 1fr)); gap: 18px 12px; padding-top: 8px; }
  .album { position: relative; min-width: 0; }
  .album a { display: grid; text-decoration: none; }
  .album b { padding: 8px 36px 0 0; }
  .covers { position: relative; display: grid; grid-template-columns: 1fr 1fr; gap: 2px; aspect-ratio: 1; border-radius: var(--r); overflow: hidden; background: var(--raised); }
  .covers.one { grid-template-columns: 1fr; }
  .covers img { width: 100%; height: 100%; min-height: 0; object-fit: cover; }
  .heart { position: absolute; left: 10px; bottom: 10px; color: var(--accent); filter: drop-shadow(0 0 4px rgb(0 0 0 / 0.6)); }
  .more { position: absolute; right: -10px; bottom: 2px; }
</style>
