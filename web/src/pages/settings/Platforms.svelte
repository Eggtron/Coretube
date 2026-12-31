<script lang="ts">
  import { get, post, put } from '../../lib/api'
  import { attempt } from '../../lib/app.svelte'
  import Sheet from '../../components/Sheet.svelte'
  let list = $state<any[]>([])
  let p = $state<any>(null)
  let cookies = $state('')
  let url = $state('')
  let result = $state<any>(null)
  let busy = $state(false)
  const orders = [['yt-dlp'], ['gallery-dl'], ['yt-dlp', 'gallery-dl'], ['gallery-dl', 'yt-dlp']]
  const load = () => attempt(async () => { list = await get('/admin/platforms') })
  $effect(() => { load() })
  function open(x: any) { p = $state.snapshot(x); cookies = ''; url = ''; result = null }

  async function save(e: Event) {
    e.preventDefault()
    const ok = await attempt(async () => {
      await put('/admin/platforms/' + p.id, p)
      if (cookies.trim()) { await put(`/admin/platforms/${p.id}/cookies`, { cookies }); p.has_cookies = true; cookies = '' }
      return true
    }, 'Gespeichert')
    if (ok) load()
  }
  async function dropCookies() {
    if (await attempt(() => put(`/admin/platforms/${p.id}/cookies`, { cookies: '' }), 'Cookies gelöscht')) { p.has_cookies = false; load() }
  }
  async function test() {
    busy = true
    result = null
    try { result = await post(`/admin/platforms/${p.id}/test`, { url }) } catch (e) { result = { error: (e as Error).message } }
    busy = false
  }
  async function file(e: Event & { currentTarget: HTMLInputElement }) {
    cookies = (await e.currentTarget.files?.[0]?.text()) ?? ''
  }
</script>

<div class="stack">
  <p class="muted small">Instagram braucht Cookies eines angemeldeten Kontos. YouTube sperrt Rechenzentren wie Hetzner oft, dann helfen Cookies oder ein Proxy. Nutze dafür am besten ein Zweitkonto, denn Plattformen können automatisierte Konten sperren.</p>
  <div class="list">
    {#each list as x (x.id)}
      <button class="item" onclick={() => open(x)}><span class="grow"><b>{x.name}</b><span class="small muted" style="display:block">{x.download_engines.join(', dann ')}</span></span><span class="small" class:ok={x.has_cookies} class:muted={!x.has_cookies}>{x.has_cookies ? 'Cookies' : 'Keine Cookies'}{x.proxy ? ' · Proxy' : ''}</span></button>
    {/each}
  </div>
</div>

{#if p}
  <Sheet title={p.name} onclose={() => (p = null)}>
    <form class="stack" onsubmit={save}>
      <div class="field"><span>Cookies (cookies.txt im Netscape-Format){p.has_cookies ? ', gespeichert' : ''}</span>
        <input type="file" accept=".txt,text/plain" onchange={file} aria-label="cookies.txt auswählen" />
        <textarea rows="3" placeholder="… oder Inhalt hier einfügen" aria-label="Cookies" autocapitalize="off" autocomplete="off" spellcheck="false" bind:value={cookies}></textarea>
        {#if p.has_cookies}<button type="button" class="btn small danger" onclick={dropCookies}>Gespeicherte Cookies löschen</button>{/if}
      </div>
      <label class="field"><span>Proxy</span><input placeholder="socks5://benutzer:passwort@host:1080" autocapitalize="off" autocorrect="off" autocomplete="off" bind:value={p.proxy} /></label>
      <div class="cols">
        <label class="field"><span>Pause zwischen Downloads (s)</span><input type="number" min="0" max="3600" required bind:value={p.pause} /></label>
        <label class="field"><span>Parallel</span><input type="number" min="1" max="8" required bind:value={p.parallel} /></label>
        {#each [['list_engines', 'Profile lesen mit'], ['download_engines', 'Laden mit']] as [k, n]}
          <label class="field"><span>{n}</span><select value={p[k].join()} onchange={(e) => (p[k] = e.currentTarget.value.split(','))}>{#each orders as o}<option value={o.join()}>{o.join(', dann ')}</option>{/each}</select></label>
        {/each}
      </div>
      <label class="field"><span>Zusätzliche Argumente für yt-dlp</span><textarea rows="2" spellcheck="false" autocapitalize="off" placeholder="--extractor-args &quot;youtube:player_client=tv&quot;" bind:value={p.ytdlp_args}></textarea></label>
      <label class="field"><span>Zusätzliche Argumente für gallery-dl</span><textarea rows="2" spellcheck="false" autocapitalize="off" placeholder="--option extractor.instagram.api=graphql" bind:value={p.gallery_args}></textarea></label>
      <div class="row"><button type="button" class="btn grow" onclick={() => (p = { ...p, ...p.defaults })}>Standardwerte</button><button class="btn primary grow">Speichern</button></div>
      {#if p.id !== 'other'}
        <div class="field"><span>Gespeicherte Einstellungen testen</span>
          <div class="row"><input class="grow" inputmode="url" autocapitalize="off" placeholder="Link zu einem Profil" aria-label="Profil zum Testen" bind:value={url} /><button type="button" class="btn" disabled={!url || busy} onclick={test}>{busy ? 'Prüft …' : 'Testen'}</button></div>
          {#if result?.error}<p class="bad small pre">{result.error}</p>
          {:else if result}<p class="ok small">{result.name || result.handle}: {result.entries.length} Beiträge gelesen</p>{#each result.entries as e}<p class="small muted cut">{e.title || e.id}</p>{/each}{/if}
        </div>
      {/if}
    </form>
  </Sheet>
{/if}
