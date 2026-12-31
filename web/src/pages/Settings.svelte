<script lang="ts">
  import { post } from '../lib/api'
  import { app, attempt, go } from '../lib/app.svelte'
  import Account from './settings/Account.svelte'
  import General from './settings/General.svelte'
  import Storage from './settings/Storage.svelte'
  import Engines from './settings/Engines.svelte'
  import Platforms from './settings/Platforms.svelte'
  import Users from './settings/Users.svelte'
  import ArrowLeft from '@lucide/svelte/icons/arrow-left'
  import Chevron from '@lucide/svelte/icons/chevron-right'
  import User from '@lucide/svelte/icons/circle-user-round'
  import Sliders from '@lucide/svelte/icons/sliders-horizontal'
  import Cloud from '@lucide/svelte/icons/cloud'
  import Cpu from '@lucide/svelte/icons/cpu'
  import Globe from '@lucide/svelte/icons/globe'
  import UsersIcon from '@lucide/svelte/icons/users'

  let { section }: { section: string } = $props()
  const pages: Record<string, { name: string; hint: string; icon: any; page: any; admin: boolean }> = {
    account: { name: 'Konto', hint: 'Passwort, 2FA, Passkeys, Geräte', icon: User, page: Account, admin: false },
    general: { name: 'Allgemein', hint: 'Standardintervall, parallele Downloads', icon: Sliders, page: General, admin: true },
    storage: { name: 'Speicher', hint: 'Server oder S3, Verbindung testen', icon: Cloud, page: Storage, admin: true },
    engines: { name: 'Engines', hint: 'yt-dlp und gallery-dl aktualisieren', icon: Cpu, page: Engines, admin: true },
    platforms: { name: 'Plattformen', hint: 'Cookies, Proxy, Argumente', icon: Globe, page: Platforms, admin: true },
    users: { name: 'Benutzer', hint: 'Konten verwalten', icon: UsersIcon, page: Users, admin: true },
  }
  const current = $derived(pages[section]?.admin && !app.user?.admin ? undefined : pages[section])

  async function logout() {
    if (await attempt(() => post('/logout'))) location.href = '/'
  }
</script>

<div class="page">
  <div class="head">
    <a class="icon" style="margin-left:-12px" href={current ? '/settings' : '/'} aria-label="Zurück"><ArrowLeft /></a>
    <h1>{current?.name ?? 'Einstellungen'}</h1>
  </div>
  {#if current}
    <current.page />
  {:else}
    <div class="stack">
      <div class="list">
        {#each Object.entries(pages).filter(([, p]) => !p.admin || app.user?.admin) as [k, p]}
          <a class="item" href="/settings/{k}"><p.icon size={22} /><span class="grow"><b>{p.name}</b><span class="small muted cut" style="display:block">{p.hint}</span></span><Chevron size={18} color="var(--muted)" /></a>
        {/each}
      </div>
      <button class="btn wide" onclick={logout}>{app.user?.name} abmelden</button>
      <p class="small muted" style="text-align:center">Coretube {app.version}</p>
    </div>
  {/if}
</div>
