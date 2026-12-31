<script lang="ts">
  import { app, veil } from '../lib/app.svelte'
</script>

<!-- The switch for blurred pictures. -->
<button class="icon" aria-pressed={app.veiled} aria-label="NSFW: Medien unscharf" title={app.veiled ? 'Medien scharf anzeigen' : 'Medien unscharf anzeigen'} onclick={() => veil(!app.veiled)}><span class:on={app.veiled}>NSFW</span></button>

<style>
  span { font-size: 0.66rem; font-weight: 750; line-height: 1; padding: 7px 5px; border-radius: 8px; box-shadow: inset 0 0 0 1.5px currentColor; opacity: 0.75; }
  .on { background: var(--accent); color: var(--on-accent); box-shadow: none; opacity: 1; }
</style>
