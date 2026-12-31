<script lang="ts">
  import { post, type Options, type Target } from '../lib/api'
  import { app, attempt, go, refreshStatus, toast } from '../lib/app.svelte'
  import Sheet from './Sheet.svelte'
  import OptionFields from './OptionFields.svelte'
  import IntervalField from './IntervalField.svelte'
  import Clipboard from '@lucide/svelte/icons/clipboard-paste'

  let { onclose }: { onclose: () => void } = $props()
  let text = $state(app.adding ?? '')
  let target = $state<Target | null>(null)
  let error = $state('')
  let busy = $state(false)
  const saved = JSON.parse(localStorage.getItem('options') ?? 'null')
  let o = $state<Options>({ mode: 'video', quality: '1080', codec: 'compat', audio_format: 'mp3', ...saved })
  let intervalMin = $state(app.defaultInterval)
  let backfill = $state(-1)
  let tabs = $state<string[]>([])

  let run = 0
  $effect(() => {
    const t = text.trim()
    const mine = ++run
    target = null
    error = ''
    if (!t) return
    const timer = setTimeout(async () => {
      try {
        const r = await post<Target>('/resolve', { text: t })
        if (mine === run) { target = r; tabs = [...r.default_tabs] }
      } catch (e) { if (mine === run) error = (e as Error).message }
    }, 250)
    return () => clearTimeout(timer)
  })

  async function paste() {
    try { text = await navigator.clipboard.readText() } catch { toast('Bitte den Link von Hand einfügen', true) }
  }

  async function submit(e: Event) {
    e.preventDefault()
    if (!target) return
    busy = true
    localStorage.setItem('options', JSON.stringify(o))
    if (target.kind === 'item') {
      const r = await attempt(() => post('/jobs', { text: target!.url, ...o }))
      if (r) { toast(r.added ? 'Download gestartet' : 'Dieser Download läuft bereits'); refreshStatus(); onclose() }
    } else {
      const r = await attempt(() => post('/subscriptions', { text: target!.url, interval_min: intervalMin, backfill, tabs, skip_members: true, ...o }), 'Du folgst jetzt diesem Profil')
      if (r) { refreshStatus(); onclose(); go('/subs') }
    }
    busy = false
  }
</script>

<Sheet title="Link hinzufügen" {onclose}>
  <form class="stack" onsubmit={submit}>
    <div class="row">
      <!-- svelte-ignore a11y_autofocus -->
      <input class="grow" type="text" inputmode="url" autocapitalize="off" autocorrect="off" autocomplete="off" placeholder="Beitrag oder Profil von YouTube, TikTok, Instagram …" aria-label="Link" bind:value={text} autofocus />
      <button type="button" class="btn" onclick={paste} aria-label="Einfügen"><Clipboard size={20} /></button>
    </div>
    {#if error}<p class="bad small">{error}</p>{/if}
    {#if target}
      <p class="small muted">
        {target.platform_name} · {target.kind === 'item' ? 'Einzelner Beitrag' : target.kind === 'playlist' ? 'Playlist' : `Profil ${target.handle}`}
        {#if target.subscribed}<span class="ok"> · wird bereits verfolgt</span>{/if}
        {#if target.downloaded}<span class="ok"> · schon in der Sammlung</span>{/if}
      </p>
      {#if target.kind !== 'item'}
        {#if target.tabs.length}
          <div class="field"><span>Bereiche</span>
            <div class="row" style="flex-wrap:wrap">
              {#each target.tabs as t}
                <button type="button" class="chip" class:on={tabs.includes(t.id)} aria-pressed={tabs.includes(t.id)} onclick={() => (tabs = tabs.includes(t.id) ? tabs.filter((x) => x !== t.id) : [...tabs, t.id])}>{t.name}</button>
              {/each}
            </div>
          </div>
        {/if}
        <div class="cols">
          <IntervalField bind:value={intervalMin} />
          <label class="field"><span>Zum Start laden</span>
            <select bind:value={backfill}>
              <option value={-1}>alles</option><option value={0}>nur Neues</option><option value={5}>letzte 5</option><option value={10}>letzte 10</option><option value={30}>letzte 30</option><option value={100}>letzte 100</option><option value={500}>letzte 500</option>
            </select>
          </label>
        </div>
        {#if backfill < 0}<p class="small muted">Lädt alle vorhandenen Beiträge. Das kann bei großen Profilen lange dauern und viel Speicher belegen.</p>{:else if tabs.length > 1 && backfill}<p class="small muted">Gilt je Bereich.</p>{/if}
      {/if}
      <OptionFields bind:o />
    {/if}
    <button class="btn primary wide" disabled={!target || busy || (target.kind !== 'item' && target.subscribed)}>{target && target.kind !== 'item' ? 'Folgen' : 'Herunterladen'}</button>
  </form>
</Sheet>
