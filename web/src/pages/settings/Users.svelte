<script lang="ts">
  import { del, get, post, put } from '../../lib/api'
  import { app, attempt } from '../../lib/app.svelte'
  import { bytes, media } from '../../lib/format'
  import Sheet from '../../components/Sheet.svelte'
  let users = $state<any[]>([])
  let u = $state<any>(null)
  const load = () => attempt(async () => { users = await get('/admin/users') })
  $effect(() => { load() })
  async function save(e: Event) {
    e.preventDefault()
    const r = await attempt(() => (u.id ? put('/admin/users/' + u.id, { admin: u.admin, disabled: u.disabled, password: u.password }) : post('/admin/users', { username: u.name, password: u.password, admin: u.admin })), 'Gespeichert')
    if (r) { u = null; load() }
  }
  async function reset() {
    if (confirm('2FA und Passkeys dieses Kontos entfernen?') && (await attempt(() => put('/admin/users/' + u.id, { reset_2fa: true }), 'Zurückgesetzt'))) { u = null; load() }
  }
  async function remove() {
    if (confirm(`${u.name} mit allen Medien und Abos endgültig löschen?`) && (await attempt(() => del('/admin/users/' + u.id), 'Konto gelöscht'))) { u = null; load() }
  }
</script>

<div class="stack">
  <p class="muted small">Jedes Konto hat eigene Abos, Medien und Alben.</p>
  <div class="list">
    {#each users as x (x.id)}
      <button class="item" disabled={x.id === app.user?.id} onclick={() => (u = { ...x, password: '' })}>
        <span class="grow"><b>{x.name}</b><span class="small muted" style="display:block">{x.admin ? 'Admin · ' : ''}{media(x.count)} · {bytes(x.size)}{x.totp ? ' · 2FA' : ''}{x.passkeys ? ' · Passkey' : ''}</span></span>
        {#if x.id === app.user?.id}<span class="small">Du</span>{:else if x.disabled}<span class="small bad">Gesperrt</span>{/if}
      </button>
    {/each}
  </div>
  <button class="btn wide" onclick={() => (u = { id: 0, name: '', password: '', admin: false })}>Benutzer anlegen</button>
</div>

{#if u}
  <Sheet title={u.id ? u.name : 'Benutzer anlegen'} onclose={() => (u = null)}>
    <form class="stack" onsubmit={save}>
      {#if !u.id}<label class="field"><span>Benutzername</span><input autocapitalize="off" autocomplete="off" required bind:value={u.name} /></label>{/if}
      <label class="field"><span>{u.id ? 'Neues Passwort (leer = unverändert)' : 'Passwort (mindestens 10 Zeichen)'}</span><input type="password" autocomplete="new-password" minlength="10" required={!u.id} bind:value={u.password} /></label>
      <label class="row"><span class="grow">Admin</span><input type="checkbox" class="switch" bind:checked={u.admin} /></label>
      {#if u.id}<label class="row"><span class="grow">Gesperrt</span><input type="checkbox" class="switch" bind:checked={u.disabled} /></label>{/if}
      <button class="btn primary wide">Speichern</button>
      {#if u.id}<button type="button" class="btn wide" onclick={reset}>2FA und Passkeys zurücksetzen</button><button type="button" class="btn danger wide" onclick={remove}>Konto löschen</button>{/if}
    </form>
  </Sheet>
{/if}
