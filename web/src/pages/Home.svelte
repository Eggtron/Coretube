<script lang="ts">
  import { app } from '../lib/app.svelte'
  import Feed from '../components/Feed.svelte'
</script>

<Feed id="home" strip>
  {#snippet header()}<h1>Coretube</h1>{/snippet}
  {#snippet empty()}
    <p>Noch nichts da. Folge einem Profil oder lade einen einzelnen Beitrag, dann erscheint er hier.</p>
    <button class="btn primary" onclick={() => (app.adding = '')}>Link hinzufügen</button>
  {/snippet}
</Feed>
