<script lang="ts">
  import { del, get, post, put, type Subscription, type Tab } from '../lib/api'
  import { app, attempt, feeds, refreshStatus, toast } from '../lib/app.svelte'
  import { ago, count, interval, media, platformName } from '../lib/format'
  import Avatar from '../components/Avatar.svelte'
  import TopActions from '../components/TopActions.svelte'
  import Sheet from '../components/Sheet.svelte'
  import UploadSheet from '../components/UploadSheet.svelte'
  import OptionFields from '../components/OptionFields.svelte'
  import IntervalField from '../components/IntervalField.svelte'
  import Refresh from '@lucide/svelte/icons/refresh-cw'
  import ListChecks from '@lucide/svelte/icons/list-checks'
  import Alert from '@lucide/svelte/icons/triangle-alert'

  let subs = $state<Subscription[]>([])
  let tabs = $state<Record<string, Tab[]>>({})
  let loaded = $state(false)
  let q = $state('')
  let edit = $state<Subscription | null>(null)
  let adding = $state<Subscription | null>(null)
  let selecting = $state(false)
  let picked = $state<number[]>([])
  const shown = $derived(subs.filter((s) => (s.name + s.url).toLowerCase().includes(q.toLowerCase())))
  const checking = $derived(subs.some((s) => s.checking))

  const load = () => attempt(async () => {
    const r = await get('/subscriptions')
    subs = r.subscriptions
    tabs = r.tabs
    loaded = true
  })
  $effect(() => {
    load()
    const t = setInterval(() => { if (!document.hidden) load() }, checking ? 2000 : 15000)
    return () => clearInterval(t)
  })

  async function check(ids: number[]) {
    await attempt(() => post('/subscriptions/check', { ids }), ids.length === 1 ? 'Wird geprüft' : 'Abos werden geprüft')
    load()
    refreshStatus()
  }
  const update = (s: Subscription) => attempt(() => put('/subscriptions/' + s.id, s))

  const held = (n: number) => `${count(n)} ${n === 1 ? 'Download' : 'Downloads'}`
  async function toggle(s: Subscription, enabled = !s.enabled) {
    // From the list as it is stored: an open form may hold unsaved changes.
    const stored = subs.find((x) => x.id === s.id) ?? s
    const before = stored.held
    const r = await attempt(() => put<Subscription>('/subscriptions/' + s.id, { ...stored, enabled }))
    if (r) toast(enabled ? (before ? `Fortgesetzt, ${held(before)} wieder in der Warteschlange` : 'Fortgesetzt') : r.held ? `Gestoppt, ${held(r.held)} aus der Warteschlange genommen` : 'Gestoppt')
    edit = null
    await load()
    refreshStatus()
  }
  async function discard(s: Subscription) {
    if (!confirm(`${held(s.held)} verwerfen? Nach dem Fortsetzen lädt das Abo dann nur noch neue Beiträge.`)) return
    if (await attempt(() => del(`/subscriptions/${s.id}/held`).then(() => true), 'Verworfen')) { edit = null; load() }
  }
  async function save(e: Event) {
    e.preventDefault()
    if (await update(edit!)) { edit = null; load() }
  }
  async function sync(s: Subscription) {
    if (!confirm('Alle Beiträge laden, die noch nicht in deiner Sammlung sind? Von dir gelöschte bleiben gelöscht.')) return
    if (await attempt(() => post(`/subscriptions/${s.id}/sync`), 'Beiträge werden gesucht')) { edit = null; load(); refreshStatus() }
  }
  async function remove(ids: number[]) {
    if (!confirm(ids.length === 1 ? 'Dieses Abo beenden?' : `${ids.length} Abos beenden?`)) return
    const withMedia = confirm('Auch alle Medien löschen, die dazugehören? Das gilt auch für eigene Uploads.\n\nOK = Medien löschen, Abbrechen = Medien behalten')
    await attempt(async () => { for (const id of ids) await del(`/subscriptions/${id}${withMedia ? '?media' : ''}`) }, 'Abo beendet')
    if (withMedia) feeds.clear()
    edit = null; selecting = false; picked = []
    load()
  }
  async function setAll(enabled: boolean) {
    await attempt(async () => { for (const s of subs.filter((s) => picked.includes(s.id))) await put('/subscriptions/' + s.id, { ...s, enabled }) }, enabled ? 'Fortgesetzt' : 'Gestoppt')
    selecting = false; picked = []
    load()
    refreshStatus()
  }
  const pick = (id: number) => (picked = picked.includes(id) ? picked.filter((x) => x !== id) : [...picked, id])
</script>

<div class="page">
  <div class="head">
    <h1>Abos</h1>
    {#if subs.length}
      <button class="icon" onclick={() => { selecting = !selecting; picked = [] }} aria-label="Mehrere auswählen" aria-pressed={selecting}><ListChecks size={22} color={selecting ? 'var(--accent)' : 'currentColor'} /></button>
      <button class="icon" onclick={() => check(selecting ? picked : [])} disabled={selecting && !picked.length} aria-label="Alle jetzt prüfen"><Refresh size={21} class={checking ? 'spin' : ''} /></button>
    {/if}
    <TopActions />
  </div>
  <div class="stack">
    {#if subs.length > 6}<input type="search" placeholder="Abos durchsuchen" aria-label="Abos durchsuchen" bind:value={q} />{/if}
    {#if selecting}
      <div class="chips">
        <button class="chip" onclick={() => (picked = picked.length === shown.length ? [] : shown.map((s) => s.id))}>Alle</button>
        <button class="chip" disabled={!picked.length} onclick={() => setAll(true)}>Fortsetzen</button>
        <button class="chip" disabled={!picked.length} onclick={() => setAll(false)}>Stoppen</button>
        <button class="chip bad" disabled={!picked.length} onclick={() => remove(picked)}>Beenden</button>
      </div>
    {/if}
    {#if loaded && !subs.length}
      <div class="empty"><p>Du folgst noch niemandem. Füge den Link zu einem Profil oder einer Playlist hinzu, neue Beiträge werden dann automatisch geladen.</p><button class="btn primary" onclick={() => (app.adding = '')}>Profil hinzufügen</button></div>
    {:else if subs.length}
      <div class="list">
        {#each shown as s (s.id)}
          <div class="item" class:off={!s.enabled}>
            {#if selecting}<input type="checkbox" checked={picked.includes(s.id)} onchange={() => pick(s.id)} aria-label="{s.name} auswählen" />{/if}
            <button class="row grow main" onclick={() => (selecting ? pick(s.id) : (edit = $state.snapshot(s) as Subscription))}>
              <Avatar id={s.creator_id} name={s.name} has={s.has_avatar} />
              <span class="grow">
                <b class="cut" style="display:block">{s.name}</b>
                <span class="small muted cut" style="display:block">{platformName[s.platform]} · {interval(s.interval_min)}</span>
                <span class="small muted" style="display:block">
                  {#if s.checking}Wird geprüft …{:else if !s.enabled}Gestoppt{s.held ? ` · ${held(s.held)} angehalten` : ''}{:else if s.last_error}<span class="bad"><Alert size={13} style="vertical-align:-2px;display:inline" /> {s.last_error.split('\n')[0]}</span>{:else if s.last_checked}{ago(s.last_checked)}, wieder {ago(s.next_check)}{:else}Wartet{/if}
                </span>
              </span>
            </button>
            {#if !selecting}
              <button class="icon" onclick={() => check([s.id])} disabled={s.checking || !s.enabled} aria-label="{s.name} jetzt prüfen"><Refresh size={18} class={s.checking ? 'spin' : ''} /></button>
              <input type="checkbox" class="switch" checked={s.enabled} onchange={(e) => { const on = e.currentTarget.checked; e.currentTarget.checked = s.enabled; toggle(s, on) }} aria-label="{s.name} aktiv" />
            {/if}
          </div>
        {/each}
      </div>
    {/if}
  </div>
</div>

{#if edit}
  {@const s = edit}
  <Sheet title={s.name} onclose={() => (edit = null)}>
    <form class="stack" onsubmit={save}>
      {#if s.last_error}<details class="small"><summary class="bad">{s.last_error.split('\n')[0]}</summary><p class="muted pre">{s.last_error.split('\n').slice(1).join('\n')}</p></details>{/if}
      <label class="field"><span>Name</span><input maxlength="120" required bind:value={s.name} /></label>
      <IntervalField bind:value={s.interval_min} />
      {#if s.kind === 'profile' && tabs[s.platform]}
        <div class="field"><span>Bereiche</span>
          <div class="row" style="flex-wrap:wrap">
            {#each tabs[s.platform] as t}<button type="button" class="chip" class:on={s.tabs.includes(t.id)} aria-pressed={s.tabs.includes(t.id)} onclick={() => (s.tabs = s.tabs.includes(t.id) ? s.tabs.filter((x) => x !== t.id) : [...s.tabs, t.id])}>{t.name}</button>{/each}
          </div>
        </div>
      {/if}
      <OptionFields bind:o={edit} />
      <label class="field"><span>Nur Titel, die passen (regulärer Ausdruck)</span><input placeholder="z. B. (?i)tutorial|review" autocapitalize="off" autocorrect="off" bind:value={s.title_regex} /></label>
      {#if s.platform === 'youtube'}<label class="row"><span class="grow">Beiträge nur für Mitglieder überspringen</span><input type="checkbox" class="switch" bind:checked={s.skip_members} /></label>{/if}
      <button class="btn primary wide">Speichern</button>
      <div class="row">
        {#if s.creator_id}<a class="btn grow" href="/creator/{s.creator_id}">{media(s.media_count)} ansehen</a>{/if}
        <a class="btn grow" href={s.url} target="_blank" rel="noreferrer">Original</a>
      </div>
      <button type="button" class="btn wide" onclick={() => { adding = s; edit = null }}>Eigene Fotos und Videos hinzufügen</button>
      {#if s.held}<div class="row"><span class="grow small">{held(s.held)} angehalten</span><button type="button" class="btn small" onclick={() => discard(s)}>Verwerfen</button></div>{/if}
      <button type="button" class="btn wide" onclick={() => toggle(s)}>{s.enabled ? 'Abo stoppen' : 'Abo fortsetzen'}</button>
      <button type="button" class="btn wide" disabled={!s.enabled} onclick={() => sync(s)}>Alle Beiträge nachladen</button>
      <button type="button" class="btn danger wide" onclick={() => remove([s.id])}>Abo beenden</button>
    </form>
  </Sheet>
{/if}

{#if adding}<UploadSheet sub={adding} onclose={() => { adding = null; load() }} />{/if}

<style>
  .item { padding-right: 10px; gap: 6px; }
  .main { text-align: left; }
  .off .main { opacity: 0.55; }
  .item input[type='checkbox']:not(.switch) { width: 22px; height: 22px; accent-color: var(--accent); margin-right: 6px; }
</style>
