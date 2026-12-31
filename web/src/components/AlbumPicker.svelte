<script lang="ts">
  import { get, post, type Album } from '../lib/api'
  import { attempt, toast } from '../lib/app.svelte'
  import Sheet from './Sheet.svelte'
  import Check from '@lucide/svelte/icons/check'
  import Plus from '@lucide/svelte/icons/plus'

  let { ids, onclose }: { ids: number[]; onclose: () => void } = $props()
  let albums = $state<Album[]>([])
  let inside = $state<number[]>([])
  let name = $state('')

  $effect(() => {
    attempt(async () => {
      albums = (await get('/albums')).albums
      if (ids.length === 1) inside = await get(`/media/${ids[0]}/albums`)
    })
  })

  async function toggle(a: Album) {
    const has = inside.includes(a.id)
    const r = await attempt(() => post('/media/actions', { ids, action: has ? 'album_remove' : 'album_add', album: a.id }))
    if (!r) return
    inside = has ? inside.filter((x) => x !== a.id) : [...inside, a.id]
    toast(has ? `Aus „${a.name}“ entfernt` : `Zu „${a.name}“ hinzugefügt`)
  }

  async function create(e: Event) {
    e.preventDefault()
    const r = await attempt(() => post('/albums', { name }))
    if (!r) return
    const a = { ...r, count: 0, covers: [] }
    albums = [a, ...albums]
    name = ''
    toggle(a)
  }
</script>

<Sheet title={ids.length > 1 ? `${ids.length} Medien zu Album hinzufügen` : 'Zu Album hinzufügen'} {onclose}>
  <div class="stack">
    <form class="row" onsubmit={create}>
      <input class="grow" placeholder="Neues Album" aria-label="Name des neuen Albums" maxlength="80" bind:value={name} />
      <button class="btn" disabled={!name.trim()} aria-label="Album anlegen"><Plus size={20} /></button>
    </form>
    {#if albums.length}
      <div class="list">
        {#each albums as a (a.id)}
          <button class="item" onclick={() => toggle(a)} aria-pressed={inside.includes(a.id)}>
            <span class="grow cut">{a.name}</span>
            {#if inside.includes(a.id)}<Check size={20} color="var(--accent)" />{/if}
          </button>
        {/each}
      </div>
    {/if}
  </div>
</Sheet>
