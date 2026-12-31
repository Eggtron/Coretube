<script lang="ts">
  import { app, attempt, go, link, loadState } from './lib/app.svelte'
  import { setUnauthorized } from './lib/api'
  import Login from './pages/Login.svelte'
  import Home from './pages/Home.svelte'
  import Library from './pages/Library.svelte'
  import Collection from './pages/Collection.svelte'
  import Subs from './pages/Subs.svelte'
  import Downloads from './pages/Downloads.svelte'
  import Settings from './pages/Settings.svelte'
  import AddSheet from './components/AddSheet.svelte'
  import House from '@lucide/svelte/icons/house'
  import Album from '@lucide/svelte/icons/images'
  import Plus from '@lucide/svelte/icons/plus'
  import Users from '@lucide/svelte/icons/users'
  import Gear from '@lucide/svelte/icons/settings'
  import Down from '@lucide/svelte/icons/arrow-down-to-line'

  setUnauthorized(() => (app.user = null))
  attempt(loadState)

  // Links shared to the installed app arrive as /add?url=…
  if (app.path === '/add') {
    const p = new URLSearchParams(location.search)
    app.adding = [p.get('url'), p.get('text'), p.get('title')].filter(Boolean).join(' ')
    go('/', true)
  }

  const parts = $derived(app.path.split('/').filter(Boolean))
  const nav = [
    { path: '/', name: 'Feed', icon: House },
    { path: '/library', name: 'Alben', icon: Album },
    { path: '', name: 'Hinzufügen', icon: Plus },
    { path: '/subs', name: 'Abos', icon: Users },
    { path: '/downloads', name: 'Downloads', icon: Down },
  ]
  const current = $derived(['album', 'favorites'].includes(parts[0]) ? '/library' : '/' + (parts[0] ?? ''))
</script>

<svelte:window onpopstate={() => (app.path = location.pathname)} onclick={link} />

{#if app.ready && !app.user}
  <Login />
{:else if app.user}
  <main>
    {#if parts[0] === 'library'}<Library />
    {:else if parts[0] === 'album' || parts[0] === 'creator' || parts[0] === 'video' || parts[0] === 'favorites'}
      {#key app.path}<Collection kind={parts[0]} id={Number(parts[1] ?? 0)} />{/key}
    {:else if parts[0] === 'subs'}<Subs />
    {:else if parts[0] === 'downloads'}<Downloads />
    {:else if parts[0] === 'settings'}{#key parts[1]}<Settings section={parts[1] ?? ''} />{/key}
    {:else}<Home />{/if}
  </main>
  <nav aria-label="Hauptnavigation">
    {#each nav as n}
      {#if n.path}
        {@const count = n.path === '/downloads' ? app.status.active : 0}
        <a href={n.path} class:on={current === n.path} aria-current={current === n.path ? 'page' : undefined}>
          <span class="ico"><n.icon size={23} />
            {#if count}<i>{count > 99 ? '99+' : count}</i>{:else if (n.path === '/downloads' && app.status.failed) || (n.path === '/subs' && app.status.sub_errors)}<i class="dot"></i>{/if}
          </span>{n.name}
        </a>
      {:else}
        <button class="add" onclick={() => (app.adding = '')} aria-label="Link hinzufügen"><n.icon size={26} /></button>
      {/if}
    {/each}
    <a class="gear" href="/settings" class:on={current === '/settings'} aria-current={current === '/settings' ? 'page' : undefined}><Gear size={23} />Einstellungen</a>
  </nav>
  {#if app.adding !== null}<AddSheet onclose={() => (app.adding = null)} />{/if}
{/if}

<div class="toasts" role="status" popover="manual" {@attach (el: HTMLElement) => {
  // The top layer keeps messages above open dialogs.
  if (app.toasts.length) { el.hidePopover(); el.showPopover() } else el.hidePopover()
}}>
  {#each app.toasts as t (t.id)}<div class:err={t.bad}>{t.text}</div>{/each}
</div>

<style>
  main { padding-bottom: calc(var(--nav) + var(--bottom)); min-height: 100dvh; }
  nav { position: fixed; z-index: 20; left: 0; right: 0; bottom: 0; height: calc(var(--nav) + var(--bottom)); padding-bottom: var(--bottom); display: grid; grid-template-columns: repeat(5, 1fr); background: var(--surface); border-top: 1px solid var(--line); }
  nav a { display: grid; justify-items: center; align-content: center; gap: 2px; font-size: 0.68rem; font-weight: 550; text-decoration: none; color: var(--muted); }
  nav .gear { display: none; }
  nav a.on { color: var(--text); }
  .ico { position: relative; display: grid; }
  .ico i { position: absolute; left: 13px; top: -6px; min-width: 17px; height: 17px; border-radius: 9px; padding: 0 4px; background: var(--accent); color: var(--on-accent); font: 700 0.66rem/17px system-ui; text-align: center; }
  .ico i.dot { min-width: 9px; width: 9px; height: 9px; padding: 0; left: 18px; top: -2px; }
  .add { place-self: center; width: 52px; height: 42px; border-radius: 14px; background: var(--accent); color: var(--on-accent); display: grid; place-items: center; }
  .toasts { position: fixed; inset: auto 0 calc(var(--nav) + var(--bottom) + 12px); margin: 0 auto; border: 0; background: none; padding: 0 16px; width: 100%; max-width: 480px; pointer-events: none; overflow: visible; }
  .toasts:popover-open { display: grid; gap: 8px; }
  .toasts div { background: var(--text); color: var(--bg); padding: 11px 15px; border-radius: 11px; font-size: 0.92rem; font-weight: 550; overflow-wrap: anywhere; box-shadow: 0 6px 24px rgb(0 0 0 / 0.3); }
  .toasts .err { background: #a32018; color: #fff; }
  @media (min-width: 900px) {
    main { padding: 0 0 0 84px; }
    nav { top: 0; right: auto; width: 84px; height: auto; border-top: 0; border-right: 1px solid var(--line); grid-template-columns: 1fr; grid-auto-rows: 72px; align-content: center; }
    nav .gear { display: grid; position: absolute; inset: auto 0 10px; height: 72px; }
  }
</style>
