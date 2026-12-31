<script lang="ts">
  import type { AiInfo } from '../lib/api'
  import { ai, remember, toLoad } from '../lib/ai.svelte'

  let { info, disabled = false }: { info: AiInfo | null; disabled?: boolean } = $props()

  const models = [['fast', 'Schnell'], ['natural', 'Natürlich'], ['strong', 'Kräftig']] as const
  const softness = [[1, 'leicht'], [2, 'mittel'], [3, 'stark']] as const
  const about = $derived(toLoad(info) || { fast: 'Sekunden, glättet eher', natural: 'Haut, Haare und Stoff bekommen Struktur', strong: 'Viel Struktur, erfindet auch mehr' }[ai.model])
</script>

<div class="ai" onchange={remember}>
  <div class="seg" role="radiogroup" aria-label="Modell">
    {#each models as [v, n]}<label class:on={ai.model === v}><input type="radio" name="ai-model" value={v} bind:group={ai.model} {disabled} />{n}</label>{/each}
  </div>
  <p>{about}</p>
  {#if ai.model !== 'fast'}
    <div class="line"><span>Original ist unscharf</span>
      <div class="seg" role="radiogroup" aria-label="So unscharf ist das Original">
        {#each softness as [v, n]}<label class:on={ai.soft === v}><input type="radio" name="ai-soft" value={v} bind:group={ai.soft} {disabled} />{n}</label>{/each}
      </div>
    </div>
  {/if}
  <label class="line"><span>Gesichter verbessern</span><input type="checkbox" class="switch" bind:checked={ai.faces} {disabled} /></label>
</div>

<style>
  .ai { display: grid; gap: 8px; font-size: 0.88rem; }
  .ai p { margin: 0; font-size: 0.8rem; opacity: 0.7; text-align: center; }
  .seg { display: flex; padding: 3px; border-radius: 12px; background: #2a2e32; }
  .seg label { flex: 1; min-height: 38px; padding: 0 11px; display: grid; place-items: center; border-radius: 9px; font-weight: 600; cursor: pointer; position: relative; }
  .seg label.on { background: #fff; color: #111; }
  .seg label:focus-within { outline: 2px solid var(--accent); }
  .seg input { position: absolute; opacity: 0; inset: 0; margin: 0; }
  .line { display: flex; align-items: center; justify-content: space-between; gap: 10px; min-height: 40px; }
</style>
