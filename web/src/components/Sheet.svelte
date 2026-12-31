<script lang="ts">
  import type { Snippet } from 'svelte'
  import X from '@lucide/svelte/icons/x'
  let { title, onclose, children }: { title: string; onclose: () => void; children: Snippet } = $props()
  let el: HTMLDialogElement
  $effect(() => { el.showModal() })

  // The on-screen keyboard covers the page instead of resizing it, so the
  // sheet follows the part that stays visible.
  $effect(() => {
    const v = window.visualViewport
    if (!v) return
    const fit = () => {
      const hidden = v.scale > 1.01 ? 0 : Math.max(0, Math.round(innerHeight - v.height - v.offsetTop)) // not while zoomed in
      const was = el.classList.contains('kb')
      el.classList.toggle('kb', hidden > 80)
      el.style.setProperty('--kb', `${hidden > 80 ? hidden : 0}px`)
      el.style.setProperty('--vh', `${Math.round(v.height)}px`)
      if (hidden > 80 && !was) document.activeElement?.scrollIntoView({ block: 'nearest' })
    }
    fit()
    v.addEventListener('resize', fit)
    v.addEventListener('scroll', fit)
    return () => { v.removeEventListener('resize', fit); v.removeEventListener('scroll', fit) }
  })
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<dialog bind:this={el} oncancel={(e) => { e.preventDefault(); onclose() }} onclick={(e) => { if (e.target === el) onclose() }} aria-label={title}>
  <div class="in">
    <div class="head"><h2 class="grow cut">{title}</h2><button class="icon" onclick={onclose} aria-label="Schließen"><X size={22} /></button></div>
    {@render children()}
  </div>
</dialog>

<style>
  dialog { border: 0; padding: 0; color: inherit; background: var(--surface); width: 100%; max-width: 560px; max-height: 92dvh; margin: auto auto 0; border-radius: 20px 20px 0 0; overflow-y: auto; overscroll-behavior: contain; animation: up 0.2s ease-out; }
  dialog:global(.kb) { margin-bottom: var(--kb); max-height: calc(var(--vh) - 8px); scroll-padding: 64px 0 12px; }
  dialog:global(.kb) .in { padding-bottom: 14px; }
  dialog::backdrop { background: rgb(0 0 0 / 0.55); }
  .in { padding: 6px 16px calc(20px + var(--bottom)); }
  .head { position: sticky; top: 0; background: var(--surface); z-index: 1; margin-bottom: 8px; }
  @keyframes up { from { transform: translateY(40px); opacity: 0; } }
  @media (min-width: 700px) { dialog { margin: auto; border-radius: 20px; } dialog:global(.kb) { margin-bottom: calc(var(--kb) + 4px); } }
</style>
