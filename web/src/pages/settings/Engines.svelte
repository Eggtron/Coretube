<script lang="ts">
  import { get, post, put } from '../../lib/api'
  import { attempt } from '../../lib/app.svelte'
  let engines = $state<any[]>([])
  let g = $state<any>()
  const load = () => attempt(async () => { engines = await get('/admin/engines') })
  $effect(() => { load(); attempt(async () => { g = await get('/admin/settings') }) })
  const busy = $derived(engines.some((e) => e.busy))
  $effect(() => { if (busy) { const t = setInterval(load, 1500); return () => clearInterval(t) } })
  async function update(name: string, version = '') {
    await attempt(() => post('/admin/engines/' + name, { version }))
    engines = engines.map((e) => (e.name === name ? { ...e, busy: true } : e))
    setTimeout(load, 500)
  }
  const save = () => attempt(() => put('/admin/settings', g), 'Gespeichert')
</script>

<div class="stack">
  <p class="muted small">Wenn eine Plattform etwas ändert, hilft meist ein Update der Engine. Es wirkt sofort, ohne Neustart. Startet eine neue Version nicht, bleibt die alte aktiv.</p>
  {#each engines as e (e.name)}
    <div class="card stack">
      <div class="row"><b class="grow">{e.name}</b><span class="muted">{e.active || 'nicht installiert'}{e.pinned ? ' (fixiert)' : ''}</span></div>
      {#if e.error}<p class="bad small pre">{e.error}</p>{/if}
      <button class="btn primary" disabled={e.busy} onclick={() => update(e.name)}>{e.busy ? 'Wird installiert …' : e.pinned ? 'Auf neueste Version, Fixierung lösen' : 'Auf neueste Version aktualisieren'}</button>
      <form class="row" onsubmit={(ev) => { ev.preventDefault(); const v = String(new FormData(ev.currentTarget).get('v')).trim(); if (v) update(e.name, v) }}>
        <input class="grow" name="v" list="v-{e.name}" placeholder="z. B. {e.bundled}" aria-label="Version von {e.name}" autocomplete="off" />
        <datalist id="v-{e.name}">{#each e.versions as v}<option value={v}></option>{/each}</datalist>
        <button class="btn" disabled={e.busy}>Fixieren</button>
      </form>
      {#if e.versions.length > 1}<p class="small muted">Vorhanden: {e.versions.join(', ')}</p>{/if}
    </div>
  {/each}
  {#if g}
    <div class="card stack">
      <label class="row"><span class="grow">Täglich automatisch aktualisieren<span class="small muted" style="display:block">Fixierte Engines bleiben unverändert.</span></span><input type="checkbox" class="switch" bind:checked={g.engine_auto_update} onchange={save} /></label>
      <label class="field"><span>Kanal für yt-dlp</span><select bind:value={g.engine_channel} onchange={save}><option value="stable">Stabil</option><option value="nightly">Nightly, behebt Plattformänderungen schneller</option></select></label>
    </div>
  {/if}
</div>
