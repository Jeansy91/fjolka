<script lang="ts">
  // How far the download of a new app version is.
  import { m } from "../../lib/paraglide/messages.js";
  import { fileSize } from "../../lib/format";
  import type { NativeAppInfo } from "../../lib/player/nativeBridge";
  import { prefs } from "../../lib/prefs.svelte";

  let { progress, label }: { progress: NonNullable<NativeAppInfo["progress"]>; label: string } = $props();

  const percent = $derived(Math.floor((progress.loaded / progress.size) * 100));
  const text = $derived(
    m.andapp_progress({
      loaded: fileSize(progress.loaded, prefs.locale),
      size: fileSize(progress.size, prefs.locale),
      percent: String(percent),
    }),
  );
</script>

<div class="loading">
  <div class="track" role="progressbar" aria-label={label} aria-valuemin="0" aria-valuemax="100" aria-valuenow={percent}>
    <span style:width="{percent}%"></span>
  </div>
  <p class="muted num">{text}</p>
</div>

<style>
  .loading {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .track {
    height: 8px;
    border-radius: 4px;
    overflow: hidden;
    background: var(--fj-track);
  }
  .track span {
    display: block;
    height: 100%;
    background: var(--fj-block);
    transition: width 0.4s linear;
  }
  p {
    margin: 0;
    line-height: 1.45;
  }
</style>
