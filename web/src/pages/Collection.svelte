<script lang="ts">
  import { get, type Album, type CreatorRow } from '../lib/api'
  import { app, attempt, back } from '../lib/app.svelte'
  import { handle, platformName } from '../lib/format'
  import Feed from '../components/Feed.svelte'
  import Avatar from '../components/Avatar.svelte'
  import ArrowLeft from '@lucide/svelte/icons/arrow-left'

  let { kind, id }: { kind: string; id: number } = $props()
  let creator = $state<CreatorRow>()
  let title = $state('')

  // svelte-ignore state_referenced_locally
  const base: Record<string, string | number> = kind === 'favorites' ? { favorite: 1 } : { [kind]: id }

  $effect(() => {
    if (kind === 'favorites') { title = 'Favoriten'; return }
    attempt(async () => {
      if (kind === 'album') title = (await get('/albums')).albums.find((a: Album) => a.id === id)?.name ?? 'Album'
      else { creator = (await get<CreatorRow[]>('/creators')).find((c) => c.id === id); title = creator?.name ?? 'Profil' }
    })
  })
</script>

<Feed id={app.path} {base}>
  {#snippet header()}
    <button class="icon" style="margin-left:-12px" onclick={() => back()} aria-label="Zurück"><ArrowLeft /></button>
    {#if creator}
      <Avatar id={creator.id} name={creator.name} has={creator.has_avatar} size={36} />
      <span class="grow" style="padding-left:8px"><h1 style="font-size:1.05rem">{title}</h1><a class="small muted cut" style="display:block" href={creator.url} target="_blank" rel="noreferrer">{creator.handle.startsWith('UC') ? '' : handle(creator.handle) + ' · '}{platformName[creator.platform]}</a></span>
    {:else}<h1>{title}</h1>{/if}
  {/snippet}
  {#snippet empty()}
    <p>{kind === 'favorites' ? 'Tippe im Feed auf das Herz, um Favoriten zu sammeln.' : kind === 'album' ? 'Dieses Album ist leer. Halte im Feed ein Medium gedrückt, um es hinzuzufügen.' : 'Keine Medien.'}</p>
  {/snippet}
</Feed>
