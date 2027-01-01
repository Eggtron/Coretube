<script lang="ts">
  import { del, get, post, type Job, type JobStats } from '../lib/api'
  import { app, attempt, refreshStatus } from '../lib/app.svelte'
  import { ago, bytes, count, now, platformName, rough } from '../lib/format'
  import TopActions from '../components/TopActions.svelte'
  import X from '@lucide/svelte/icons/x'
  import Rotate from '@lucide/svelte/icons/rotate-cw'

  let jobs = $state<Job[]>([])
  let stats = $state<JobStats>()
  let loaded = $state(false)
  let all = $state(false) // the whole queue, not only what comes next
  let trouble = $state<HTMLElement>()
  const running = $derived(jobs.filter((j) => j.status === 'running'))
  const queued = $derived(jobs.filter((j) => j.status === 'queued'))
  const failed = $derived(jobs.filter((j) => j.status === 'failed'))
  const finished = $derived(jobs.filter((j) => j.status === 'done'))
  const busy = $derived(running.length + queued.length > 0)
  const waiting = $derived(stats?.queues.reduce((n, q) => n + q.waiting, 0) ?? 0)
  // The platforms load side by side, so the slowest one decides.
  const eta = $derived.by(() => {
    const s = Math.max(0, ...(stats?.queues.map((q) => q.eta) ?? []))
    return s ? (stats!.queues.every((q) => q.eta) ? rough(s) : rough(s).replace('ca.', 'mind.')) : ''
  })
  const speed = $derived(running.reduce((n, j) => {
    const [, v, u] = j.speed?.match(/^([\d.]+)\s*([KMG]?)i?B\/s/) ?? []
    return n + (v ? Number(v) * 1024 ** ' KMG'.indexOf(u || ' ') : 0)
  }, 0))

  const load = () => attempt(async () => { [jobs, stats] = await Promise.all([get<Job[]>('/jobs'), get<JobStats>('/jobs/stats')]); loaded = true })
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
    {#if stats && (jobs.length || stats.done)}
      <div class="kpis">
        <div><span>Laufen</span><b>{count(running.length)}</b><small>{speed ? `${bytes(speed)}/s` : running.length ? 'startet' : 'nichts aktiv'}</small></div>
        <div><span>Warten</span><b>{count(waiting)}</b><small>{!waiting ? 'alles erledigt' : eta ? `noch ${eta}` : 'Restzeit folgt'}</small></div>
        <div><span>Geladen, 24 Std.</span><b>{count(stats.done)}</b><small>{bytes(stats.size)}</small></div>
        <button class:bad={stats.failed} disabled={!stats.failed} onclick={() => trouble?.scrollIntoView({ behavior: 'smooth' })}><span>Fehler</span><b>{count(stats.failed)}</b><small>{stats.failed ? 'ansehen' : 'keine'}</small></button>
      </div>
      {#if stats.queues.length}
        <div class="list">
          {#each stats.queues as q (q.platform)}
            <div class="item queue"><b class="grow">{platformName[q.platform]}</b>
              <span class="small muted">{q.paused ? `Pause bis ${new Date(q.paused * 1000).toLocaleTimeString('de', { hour: '2-digit', minute: '2-digit' })}` : `${count(q.running)} aktiv`} · {count(q.waiting)} {q.waiting === 1 ? 'wartet' : 'warten'}{q.later ? ` · davon ${count(q.later)} später erneut` : ''}{q.eta && stats.queues.length > 1 ? ` · ${rough(q.eta)}` : ''}</span></div>
          {/each}
        </div>
      {/if}
    {/if}
    {#if stats?.held}<p class="small muted" style="margin:0">{count(stats.held)} {stats.held === 1 ? 'Download ist' : 'Downloads sind'} angehalten, weil das <a href="/subs">Abo gestoppt</a> ist.</p>{/if}
    {#if running.length}<h2>Läuft gerade</h2><div class="list">{#each running as j (j.id)}{@render row(j)}{/each}</div>{/if}
    {#if queued.length}
      <h2>Als Nächstes</h2>
      <div class="list">{#each all ? queued : queued.slice(0, 5) as j (j.id)}{@render row(j)}{/each}</div>
      {#if queued.length > 5}<button class="btn" onclick={() => (all = !all)}>{all ? 'Weniger anzeigen' : queued.length < waiting ? `Die nächsten ${count(queued.length)} anzeigen` : `Alle ${count(queued.length)} anzeigen`}</button>{/if}
    {/if}
    {#if failed.length}
      <div class="row" style="scroll-margin-top: 14px" bind:this={trouble}><h2 class="grow">Fehlgeschlagen ({count(stats?.failed ?? failed.length)})</h2>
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
  .kpis { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; }
  .kpis > * { display: grid; gap: 2px; text-align: left; padding: 13px 15px; border-radius: 14px; background: var(--surface); color: inherit; opacity: 1; }
  .kpis span, .kpis small { font-size: 0.82rem; color: var(--muted); }
  .kpis b { font-size: 1.7rem; line-height: 1.15; font-variant-numeric: tabular-nums; }
  .kpis .bad b { color: var(--bad); }
  @media (min-width: 640px) { .kpis { grid-template-columns: repeat(4, minmax(0, 1fr)); } }
  .queue b { flex: 1 0 auto; }
  .queue { flex-wrap: wrap; column-gap: 12px; padding-right: 14px; }
  .title { display: -webkit-box; -webkit-line-clamp: 2; line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; font-weight: 550; line-height: 1.3; overflow-wrap: anywhere; }
  .track { height: 4px; border-radius: 2px; background: var(--line); margin-top: 7px; overflow: hidden; }
  .track span { display: block; height: 100%; background: var(--accent); transition: width 0.5s; }
</style>
