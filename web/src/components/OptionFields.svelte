<script lang="ts">
  import type { Options } from '../lib/api'
  let { o = $bindable() }: { o: Options } = $props()
</script>

<div class="cols">
  <label class="field"><span>Inhalt</span>
    <select bind:value={o.mode}><option value="video">Video & Bilder</option><option value="mute">Ohne Ton</option><option value="audio">Nur Ton</option></select>
  </label>
  {#if o.mode === 'audio'}
    <label class="field"><span>Audioformat</span>
      <select bind:value={o.audio_format}><option value="mp3">MP3</option><option value="m4a">M4A</option><option value="best">Original</option></select>
    </label>
  {:else}
    <label class="field"><span>Qualität bis</span>
      <select bind:value={o.quality}><option value="max">Maximum</option><option value="2160">4K</option><option value="1440">1440p</option><option value="1080">1080p</option><option value="720">720p</option><option value="480">480p</option></select>
    </label>
  {/if}
</div>
{#if o.mode !== 'audio'}
  <label class="field"><span>Videocodec</span>
    <select bind:value={o.codec}><option value="compat">Kompatibel (H.264 bevorzugt)</option><option value="best">Beste Qualität (VP9, AV1, HEVC)</option></select>
  </label>
{/if}
