<script lang="ts">
  import { del, get, post, type Job } from '../lib/api'
  import { app, attempt, refreshStatus } from '../lib/app.svelte'
  import { ago, now, platformName } from '../lib/format'
  import TopActions from '../components/TopActions.svelte'
  import X from '@lucide/svelte/icons/x'
  import Rotate from '@lucide/svelte/icons/rotate-cw'

  let jobs = $state<Job[]>([])
  let loaded = $state(false)
  const active = $derived(jobs.filter((j) => j.status === 'running' || j.status === 'queued'))
  const failed = $derived(jobs.filter((j) => j.status === 'failed'))
  const finished = $derived(jobs.filter((j) => j.status === 'done'))
  const busy = $derived(active.length > 0)

  const load = () => attempt(async () => { jobs = await get('/jobs'); loaded = true })
  $effect(() => {
    load()
    const t = setInterval(() => { if (!document.hidden) load() }, busy ? 1500 : 10000)
    return () => clearInterval(t)
  })
  async function run(fn: () => Promise<unknown>) { await attempt(fn); load(); refreshStatus() }
</script>

{#snippet row(j: Job)}
  <div class="item">
    <div class="grow">
      <b class="title">{j.title || j.url}</b>
      <p class="small muted">
        {platformName[j.platform]}{j.mode === 'audio' ? ' · nur Ton' : j.mode === 'mute' ? ' · ohne Ton' : ''} ·
        {#if j.status === 'running'}{j.progress ? `${Math.round(j.progress)} %` : 'läuft'}{j.speed && !j.speed.startsWith('Unknown') && j.speed !== 'NA' ? ` · ${j.speed}` : ''}
        {:else if j.status === 'queued'}{j.next_attempt > now() ? `neuer Versuch ${ago(j.next_attempt)}` : 'wartet'}
        {:else}{ago(j.finished_at)}{/if}
      </p>
      {#if j.status === 'running'}<div class="track"><span style:width="{j.progress}%"></span></div>{/if}
      {#if j.error}<details class="small"><summary class="bad">{j.error.split('\n')[0]}</summary><p class="muted pre">{j.error.split('\n').slice(1).join('\n')}</p></details>{/if}
    </div>
    {#if j.status === 'failed' || (j.status === 'queued' && j.next_attempt > now())}<button class="icon" onclick={() => run(() => post(`/jobs/${j.id}/retry`))} aria-label="Erneut versuchen"><Rotate size={19} /></button>{/if}
    <button class="icon" onclick={() => run(() => del('/jobs/' + j.id))} aria-label={j.status === 'running' ? 'Abbrechen' : 'Entfernen'}><X size={20} /></button>
  </div>
{/snippet}

<div class="page">
  <div class="head"><h1>Downloads</h1><TopActions /></div>
  <div class="stack">
    {#if loaded && !jobs.length}<p class="empty">Keine Downloads.</p>{/if}
    {#if active.length}<h2>Aktiv ({Math.max(active.length, app.status.active)})</h2><div class="list">{#each active as j (j.id)}{@render row(j)}{/each}</div>{/if}
    {#if failed.length}
      <div class="row"><h2 class="grow">Fehlgeschlagen ({failed.length})</h2>
        <button class="btn small" onclick={() => run(() => post('/jobs/clear', { status: 'retry_failed' }))}>Alle erneut</button>
        <button class="btn small" onclick={() => run(() => post('/jobs/clear', { status: 'failed' }))}>Leeren</button></div>
      <div class="list">{#each failed as j (j.id)}{@render row(j)}{/each}</div>
    {/if}
    {#if finished.length}
      <div class="row"><h2 class="grow">Fertig</h2><button class="btn small" onclick={() => run(() => post('/jobs/clear', { status: 'done' }))}>Leeren</button></div>
      <div class="list">{#each finished as j (j.id)}{@render row(j)}{/each}</div>
    {/if}
  </div>
</div>

<style>
  .item { gap: 0; padding-right: 4px; }
  .title { display: -webkit-box; -webkit-line-clamp: 2; line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; font-weight: 550; line-height: 1.3; overflow-wrap: anywhere; }
  .track { height: 4px; border-radius: 2px; background: var(--line); margin-top: 7px; overflow: hidden; }
  .track span { display: block; height: 100%; background: var(--accent); transition: width 0.5s; }
</style>
