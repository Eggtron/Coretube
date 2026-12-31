<script lang="ts">
  import { app } from '../lib/app.svelte'
  import Feed from '../components/Feed.svelte'
  import Settings from '@lucide/svelte/icons/settings'
</script>

<Feed id="home" strip>
  {#snippet header()}<h1>Coretube</h1><a class="icon" href="/settings" aria-label="Einstellungen"><Settings size={21} /></a>{/snippet}
  {#snippet empty()}
    <p>Noch nichts da. Folge einem Profil oder lade einen einzelnen Beitrag, dann erscheint er hier.</p>
    <button class="btn primary" onclick={() => (app.adding = '')}>Link hinzufügen</button>
  {/snippet}
</Feed>
