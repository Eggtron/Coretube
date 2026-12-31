<script lang="ts">
  import { interval } from '../lib/format'
  let { value = $bindable(), label = 'Prüfintervall' }: { value: number; label?: string } = $props()
  const presets = [15, 30, 60, 180, 360, 720, 1440]
  let custom = $state(!presets.includes(value))
</script>

<div class="field">
  <span>{label}</span>
  <select aria-label={label} value={custom ? 'custom' : String(value)} onchange={(e) => { const v = e.currentTarget.value; custom = v === 'custom'; if (!custom) value = Number(v) }}>
    {#each presets as p}<option value={String(p)}>{interval(p)}</option>{/each}
    <option value="custom">Eigener Wert …</option>
  </select>
  {#if custom}<label class="row"><input type="number" min="5" max="43200" bind:value aria-label="Intervall in Minuten" /><span class="muted">Minuten</span></label>{/if}
</div>
