<script lang="ts">
  let { id, name, has, size = 44 }: { id: number | null; name: string; has: boolean; size?: number } = $props()
  const letter = $derived((name.replace(/^@/, '')[0] ?? '?').toUpperCase())
</script>

{#if has && id}
  <img class="veil veil-tiny" src="/api/avatars/{id}" alt="" width={size} height={size} loading="lazy" style:width="{size}px" style:height="{size}px" />
{:else}
  <span style:width="{size}px" style:height="{size}px" style:font-size="{size * 0.42}px" aria-hidden="true">{letter}</span>
{/if}

<style>
  img, span { border-radius: 50%; object-fit: cover; flex: none; background: var(--raised); }
  span { display: grid; place-items: center; font-weight: 700; color: var(--muted); }
</style>
