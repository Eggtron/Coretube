<script lang="ts">
  import { get, post, put } from '../../lib/api'
  import { attempt } from '../../lib/app.svelte'
  import { bytes } from '../../lib/format'
  import Check from '@lucide/svelte/icons/check'
  import X from '@lucide/svelte/icons/x'

  let c = $state<any>()
  let sys = $state<any>()
  let steps = $state<{ name: string; ok: boolean; error?: string; ms: number }[]>([])
  let busy = $state(false)

  const loadSys = () => attempt(async () => { sys = await get('/admin/system') })
  const load = () => attempt(async () => { c = { ...(await get('/admin/s3')), secret_key: '' } })
  $effect(() => { load(); loadSys() })
  $effect(() => {
    if (!sys?.move.running) return
    const t = setInterval(loadSys, 2000)
    return () => clearInterval(t)
  })

  async function test() {
    busy = true
    steps = (await attempt(() => post('/admin/s3/test', c))) ?? []
    busy = false
  }
  async function save(e: Event) {
    e.preventDefault()
    busy = true
    if (await attempt(() => put('/admin/s3', c), c.enabled ? 'S3 ist aktiv' : 'Gespeichert')) await load()
    busy = false
  }
  async function move(to: string) {
    const q = to === 's3' ? 'Alle Dateien vom Server nach S3 verschieben?' : 'Alle Dateien aus S3 auf den Server zurückholen? Dafür muss genug Speicherplatz frei sein.'
    if (to !== 'stop' && !confirm(q)) return
    await attempt(() => post('/admin/storage/move', { to }))
    loadSys()
  }
  function hetzner(loc: string) {
    c.endpoint = `https://${loc}.your-objectstorage.com`
    c.region = loc
    c.path_style = false
  }
</script>

<div class="stack">
  {#if sys}
    <div class="card stack">
      <div class="row"><span class="grow">Auf dem Server</span><span class="muted">{sys.usage.local.files} Dateien · {bytes(sys.usage.local.size)}</span></div>
      <div class="row"><span class="grow">In S3</span><span class="muted">{sys.usage.s3.files} Dateien · {bytes(sys.usage.s3.size)}</span></div>
      <div class="row"><span class="grow">Frei auf dem Server</span><span class="muted">{bytes(sys.disk_free)} von {bytes(sys.disk_total)}</span></div>
      {#if sys.move.running || sys.move.failed}
        <p class="small">{sys.move.running ? 'Übertragung läuft' : 'Letzte Übertragung'}: {sys.move.done} von {sys.move.total}{#if sys.move.failed}, <span class="bad">{sys.move.failed} fehlgeschlagen: {sys.move.error}</span>{/if}</p>
      {/if}
      {#if sys.move.running}<button class="btn" onclick={() => move('stop')}>Übertragung anhalten</button>
      {:else}
        {#if c?.bucket && c.has_secret && sys.usage.local.files}<button class="btn" onclick={() => move('s3')}>Vorhandene Dateien nach S3 verschieben</button>{/if}
        {#if sys.usage.s3.files}<button class="btn" onclick={() => move('local')}>Dateien auf den Server zurückholen</button>{/if}
      {/if}
    </div>
  {/if}
  {#if c}
    <form class="card stack" onsubmit={save}>
      <label class="row"><span class="grow"><b>Neue Downloads in S3 speichern</b><span class="small muted" style="display:block">Vorschaubilder und Datenbank bleiben auf dem Server.</span></span><input type="checkbox" class="switch" bind:checked={c.enabled} /></label>
      <div class="field"><span>Hetzner-Standort übernehmen</span>
        <div class="row" style="flex-wrap:wrap">{#each [['fsn1', 'Falkenstein'], ['nbg1', 'Nürnberg'], ['hel1', 'Helsinki']] as [l, n]}<button type="button" class="chip" class:on={c.region === l && c.endpoint.includes('your-objectstorage')} onclick={() => hetzner(l)}>{n}</button>{/each}</div>
      </div>
      <label class="field"><span>Endpoint</span><input type="text" inputmode="url" autocapitalize="off" autocorrect="off" placeholder="https://fsn1.your-objectstorage.com" required bind:value={c.endpoint} /></label>
      <div class="cols">
        <label class="field"><span>Bucket</span><input autocapitalize="off" autocorrect="off" required bind:value={c.bucket} /></label>
        <label class="field"><span>Region</span><input autocapitalize="off" autocorrect="off" bind:value={c.region} /></label>
      </div>
      <label class="field"><span>Access Key</span><input autocapitalize="off" autocorrect="off" autocomplete="off" required bind:value={c.access_key} /></label>
      <label class="field"><span>Secret Key</span><input type="password" autocomplete="off" placeholder={c.has_secret ? 'Gespeichert, leer lassen zum Behalten' : ''} required={!c.has_secret} bind:value={c.secret_key} /></label>
      <label class="field"><span>Ordner im Bucket (optional)</span><input autocapitalize="off" autocorrect="off" placeholder="coretube" bind:value={c.prefix} /></label>
      <label class="row"><span class="grow">Direkt aus S3 abspielen<span class="small muted" style="display:block">Zeitlich begrenzte Links statt Umweg über den Server. Schneller und spart Traffic.</span></span><input type="checkbox" class="switch" bind:checked={c.direct} /></label>
      <label class="row"><span class="grow">Path-Style-Adressen<span class="small muted" style="display:block">Für MinIO nötig, bei Hetzner aus lassen.</span></span><input type="checkbox" class="switch" bind:checked={c.path_style} /></label>
      {#if steps.length}
        <div class="stack" style="gap:6px" role="status">
          {#each steps as s}<div class="row small" style="align-items:flex-start">{#if s.ok}<Check size={18} color="var(--ok)" />{:else}<X size={18} color="var(--bad)" />{/if}<span class="grow">{s.name}{#if s.error}<span class="bad pre" style="display:block">{s.error}</span>{/if}</span><span class="muted">{s.ms} ms</span></div>{/each}
        </div>
      {/if}
      <div class="row"><button type="button" class="btn grow" onclick={test} disabled={busy}>{busy ? 'Prüft …' : 'Verbindung testen'}</button><button class="btn primary grow" disabled={busy}>Speichern</button></div>
    </form>
  {/if}
</div>
