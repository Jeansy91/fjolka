<script lang="ts">
  // Where to listen: the person's other devices and Chromecast.
  import { m } from "../../lib/paraglide/messages.js";
  import { player } from "../../lib/player.svelte";
  import CastDevices from "./CastDevices.svelte";
  import Icon from "../ui/Icon.svelte";
  import PlaybackDevices from "./PlaybackDevices.svelte";

  let { onclose }: { onclose: () => void } = $props();

  // While casting, the Chromecast and its volume come first, not below a long
  // list. Decided on opening, so nothing jumps while the panel is open.
  const castFirst = player.casting;
</script>

<aside class="card picker" aria-label={m.devices()}>
  <div class="head">
    <h2>{m.devices()}</h2>
    <button type="button" class="icon-btn" aria-label={m.close()} onclick={onclose}><Icon name="close" /></button>
  </div>

  {#if castFirst}<CastDevices onpicked={onclose} />{/if}
  <PlaybackDevices />
  {#if !castFirst}<CastDevices onpicked={onclose} />{/if}
</aside>

<style>
  .picker {
    position: fixed;
    right: 16px;
    bottom: calc(var(--fj-player-h) + 12px);
    width: min(420px, calc(100vw - 32px));
    max-height: min(680px, calc(100dvh - var(--fj-player-h) - var(--fj-header-h) - 24px));
    z-index: 40;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 16px;
    padding: 18px;
    box-shadow: 0 24px 60px -20px rgb(0 0 0 / 0.4);
  }
  /* Stays in reach while a long list scrolls. */
  .head {
    position: sticky;
    top: -18px;
    z-index: 1;
    margin: -18px 0 -8px;
    padding: 18px 0 8px 4px;
    background: var(--fj-surface);
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
  }
  h2 {
    font-size: 18px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
  /* A sheet on phones: full width, right above the player. */
  @media (max-width: 640px) {
    .picker {
      right: 0;
      left: 0;
      bottom: var(--fj-player-h);
      width: auto;
      max-height: calc(100dvh - var(--fj-player-h) - var(--fj-header-h));
      border-radius: 24px 24px 0 0;
      padding: 16px 12px 20px;
    }
    .head {
      top: -16px;
      margin-top: -16px;
      padding-top: 16px;
    }
  }
</style>
