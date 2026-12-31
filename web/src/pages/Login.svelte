<script lang="ts">
  import { post } from '../lib/api'
  import { app, attempt, loadState } from '../lib/app.svelte'
  import * as passkey from '../lib/passkey'
  import Key from '@lucide/svelte/icons/key-round'

  let username = $state('')
  let password = $state('')
  let code = $state('')
  let ticket = $state('')
  let error = $state('')
  let busy = $state(false)

  async function run(fn: () => Promise<void>) {
    busy = true
    error = ''
    try { await fn() } catch (e) { error = (e as Error).message }
    busy = false
  }

  const submit = (e: Event) => {
    e.preventDefault()
    run(async () => {
      if (app.setup) await post('/setup', { code, username, password })
      else if (ticket) await post('/login/totp', { ticket, code })
      else {
        const r = await post('/login', { username, password })
        if (r.ticket) { ticket = r.ticket; code = ''; return }
      }
      await loadState()
    })
  }

  const withPasskey = () => run(async () => {
    const { options, ticket } = await post('/login/passkey/begin')
    let cred
    try { cred = await passkey.login(options) } catch { return } // cancelled
    await post('/login/passkey/finish?ticket=' + ticket, cred)
    await loadState()
  })
</script>

<div class="wrap">
  <form class="stack" onsubmit={submit}>
    <img src="/icon.svg" alt="" width="64" height="64" />
    <h1>{app.setup ? 'Coretube einrichten' : ticket ? 'Zweiter Faktor' : 'Coretube'}</h1>
    {#if ticket}
      <p class="muted small">Code aus deiner Authenticator-App oder ein Wiederherstellungscode.</p>
      <!-- svelte-ignore a11y_autofocus -->
      <label class="field"><span>Code</span><input autocomplete="one-time-code" inputmode="text" autocapitalize="off" bind:value={code} required autofocus /></label>
    {:else}
      {#if app.setup}
        <p class="muted small">Der Setup-Code steht im Log des Containers.</p>
        <label class="field"><span>Setup-Code</span><input autocapitalize="off" autocomplete="off" bind:value={code} required /></label>
      {/if}
      <label class="field"><span>Benutzername</span><input autocomplete="username" autocapitalize="off" autocorrect="off" bind:value={username} required /></label>
      <label class="field"><span>Passwort</span><input type="password" autocomplete={app.setup ? 'new-password' : 'current-password'} minlength={app.setup ? 10 : undefined} bind:value={password} required /></label>
    {/if}
    {#if error}<p class="bad small" role="alert">{error}</p>{/if}
    <button class="btn primary wide" disabled={busy}>{app.setup ? 'Admin anlegen' : 'Anmelden'}</button>
    {#if ticket}<button type="button" class="btn wide" onclick={() => { ticket = ''; error = '' }}>Zurück</button>
    {:else if !app.setup && passkey.supported()}<button type="button" class="btn wide" disabled={busy} onclick={withPasskey}><Key size={18} />Mit Passkey anmelden</button>{/if}
  </form>
</div>

<style>
  .wrap { min-height: 100dvh; display: grid; place-items: center; padding: 24px; }
  form { width: 100%; max-width: 340px; }
</style>
