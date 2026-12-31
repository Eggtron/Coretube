<script lang="ts">
  import { get, put } from '../../lib/api'
  import { app, attempt } from '../../lib/app.svelte'
  import IntervalField from '../../components/IntervalField.svelte'
  let g = $state<any>()
  $effect(() => { attempt(async () => { g = await get('/admin/settings') }) })
  async function save(e: Event) {
    e.preventDefault()
    if (await attempt(() => put('/admin/settings', g), 'Gespeichert')) app.defaultInterval = g.default_interval
  }
</script>

{#if g}
  <form class="stack card" onsubmit={save}>
    <IntervalField label="Standardintervall für neue Abos" bind:value={g.default_interval} />
    <label class="field"><span>Gleichzeitige Downloads insgesamt</span><input type="number" min="1" max="8" required bind:value={g.concurrency} /></label>
    <button class="btn primary wide">Speichern</button>
  </form>
{/if}
