<script lang="ts">
  import { del, get, post } from '../../lib/api'
  import { attempt, toast } from '../../lib/app.svelte'
  import { ago } from '../../lib/format'
  import * as passkey from '../../lib/passkey'
  import Sheet from '../../components/Sheet.svelte'
  import Trash from '@lucide/svelte/icons/trash-2'

  let a = $state<any>()
  let sheet = $state<'' | 'password' | 'totp' | 'totp-off' | 'passkey'>('')
  let password = $state('')
  let next = $state('')
  let name = $state('')
  let code = $state('')
  let setup = $state<{ qr: string; secret: string; url: string } | null>(null)
  let codes = $state<string[] | null>(null)

  const load = () => attempt(async () => { a = await get('/account') })
  $effect(() => { load() })

  function show(s: typeof sheet) { sheet = s; password = next = name = code = ''; setup = null; codes = null }

  async function submit(e: Event) {
    e.preventDefault()
    if (sheet === 'password') {
      if (await attempt(() => post('/account/password', { current: password, new: next }), 'Passwort geändert, andere Geräte wurden abgemeldet')) show('')
    } else if (sheet === 'totp-off') {
      if (await attempt(() => post('/account/totp/disable', { password }), '2FA ist aus')) show('')
    } else if (sheet === 'totp' && !setup) {
      setup = (await attempt(() => post('/account/totp/begin', { password }))) ?? null
    } else if (sheet === 'totp') {
      codes = (await attempt(() => post('/account/totp/enable', { code }), '2FA ist aktiv'))?.recovery_codes ?? null
    } else {
      const r = await attempt(() => post('/account/passkeys/begin', { password }))
      if (!r) return
      let cred
      try { cred = await passkey.create(r.options) } catch (e) { toast('Passkey wurde nicht angelegt', true); return }
      if (await attempt(() => post(`/account/passkeys/finish?ticket=${r.ticket}&name=${encodeURIComponent(name)}`, cred), 'Passkey angelegt')) show('')
    }
    load()
  }
  async function drop(path: string, q: string) { if (confirm(q)) { await attempt(() => del(path)); load() } }

  function device(ua: string) {
    const os = /iPhone|iPad/.test(ua) ? 'iOS' : /Android/.test(ua) ? 'Android' : /Mac OS/.test(ua) ? 'macOS' : /Windows/.test(ua) ? 'Windows' : /Linux/.test(ua) ? 'Linux' : 'Unbekanntes Gerät'
    const b = /Firefox|FxiOS/.test(ua) ? 'Firefox' : /Edg/.test(ua) ? 'Edge' : /Chrome|CriOS/.test(ua) ? 'Chrome' : /Safari/.test(ua) ? 'Safari' : ''
    return b ? `${b} auf ${os}` : os
  }
</script>

{#if a}
  <div class="stack">
    <div class="list">
      <button class="item" onclick={() => show('password')}><span class="grow">Passwort ändern</span></button>
      <button class="item" onclick={() => show(a.totp ? 'totp-off' : 'totp')}>
        <span class="grow">Zwei-Faktor-Anmeldung<span class="small muted" style="display:block">{a.totp ? `Aktiv, noch ${a.recovery_codes} Wiederherstellungscodes` : 'Code aus einer Authenticator-App'}</span></span>
        <span class="small" class:ok={a.totp} class:muted={!a.totp}>{a.totp ? 'An' : 'Aus'}</span>
      </button>
    </div>
    <h2>Passkeys</h2>
    {#if a.passkeys.length}
      <div class="list">
        {#each a.passkeys as k (k.id)}
          <div class="item"><span class="grow"><b class="cut" style="display:block">{k.name}</b><span class="small muted">{k.last_used ? `Zuletzt genutzt ${ago(k.last_used)}` : `Angelegt ${ago(k.created_at)}`}</span></span>
            <button class="icon" onclick={() => drop('/account/passkeys/' + k.id, 'Passkey löschen?')} aria-label="Passkey löschen"><Trash size={19} /></button></div>
        {/each}
      </div>
    {/if}
    {#if passkey.supported()}<button class="btn wide" onclick={() => show('passkey')}>Passkey hinzufügen</button>
    {:else}<p class="small muted">Passkeys brauchen eine HTTPS-Verbindung.</p>{/if}
    <h2>Angemeldete Geräte</h2>
    <div class="list">
      {#each a.sessions as s (s.id)}
        <div class="item"><span class="grow">{device(s.user_agent)}<span class="small muted" style="display:block">{s.current ? 'Dieses Gerät' : `Aktiv ${ago(s.last_seen)}`}</span></span>
          {#if !s.current}<button class="btn small" onclick={() => drop('/account/sessions/' + s.id, 'Gerät abmelden?')}>Abmelden</button>{/if}</div>
      {/each}
    </div>
  </div>
{/if}

{#if sheet}
  <Sheet title={{ password: 'Passwort ändern', totp: '2FA einrichten', 'totp-off': '2FA ausschalten', passkey: 'Passkey hinzufügen' }[sheet]} onclose={() => show('')}>
    {#if codes}
      <div class="stack">
        <p>Bewahre diese Codes sicher auf. Jeder ersetzt einmalig den Code aus der App, falls du dein Gerät verlierst.</p>
        <pre class="card" style="background:var(--raised);margin:0;user-select:all">{codes.join('\n')}</pre>
        <button class="btn primary wide" onclick={() => show('')}>Codes sind gesichert</button>
      </div>
    {:else}
      <form class="stack" onsubmit={submit}>
        {#if setup}
          <img src={setup.qr} alt="QR-Code für die Authenticator-App" width="200" height="200" style="margin:auto;border-radius:10px;background:#fff" />
          <p class="small muted pre" style="text-align:center">Mit der Authenticator-App scannen, <a href={setup.url}>direkt öffnen</a> oder eingeben: <span style="user-select:all">{setup.secret}</span></p>
          <!-- svelte-ignore a11y_autofocus -->
          <label class="field"><span>Code aus der App</span><input inputmode="numeric" autocomplete="one-time-code" required bind:value={code} autofocus /></label>
        {:else}
          {#if sheet === 'passkey'}<label class="field"><span>Name</span><input placeholder="z. B. iPhone" maxlength="60" bind:value={name} /></label>{/if}
          <label class="field"><span>Aktuelles Passwort</span><input type="password" autocomplete="current-password" required bind:value={password} /></label>
          {#if sheet === 'password'}<label class="field"><span>Neues Passwort (mindestens 10 Zeichen)</span><input type="password" autocomplete="new-password" minlength="10" required bind:value={next} /></label>{/if}
        {/if}
        <button class="btn primary wide">{sheet === 'totp-off' ? 'Ausschalten' : sheet === 'password' ? 'Ändern' : 'Weiter'}</button>
      </form>
    {/if}
  </Sheet>
{/if}
