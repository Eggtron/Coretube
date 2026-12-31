<script lang="ts">
  import Veil from './Veil.svelte'
  import Settings from '@lucide/svelte/icons/settings'
</script>

<!-- Right end of the main pages' header. Wide screens have the settings in the sidebar. -->
<a class="icon" href="/settings" aria-label="Einstellungen"><Settings size={21} /></a>
<Veil />

<style>
  @media (min-width: 900px) { a { display: none; } }
</style>
