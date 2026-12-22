<script lang="ts">
  // Where to listen: the person's other devices and, below, Chromecast.
  import { m } from "../lib/paraglide/messages.js";
  import { cast } from "../lib/cast.svelte";
  import { toast } from "../lib/toast.svelte";
  import Icon from "./Icon.svelte";
  import PlaybackDevices from "./PlaybackDevices.svelte";

  let { onclose }: { onclose: () => void } = $props();

  // The Chromecast can't reach an address that only this computer knows.
  function castClick() {
    if (!cast.connected && cast.localAddress) toast.show(m.cast_local_toast());
    cast.toggleSession();
  }
</script>

<aside class="card picker" aria-label={m.devices()}>
  <div class="head">
    <h2>{m.devices()}</h2>
    <button type="button" class="icon-btn" aria-label={m.close()} onclick={onclose}><Icon name="close" /></button>
  </div>

  <PlaybackDevices />

  <!-- Chromecast: a block of its own. -->
  {#if cast.showButton}
    <section class="cast" aria-label="Chromecast">
      <h3>Chromecast</h3>
      <button type="button" class="row" class:on={cast.connected} onclick={castClick}>
        <Icon name="cast" size={22} />
        <span class="name">{cast.connected ? cast.deviceName || m.cast_device_fallback() : m.cast_label()}</span>
        {#if cast.connected}<span class="stop">{m.devices_cast_end()}</span>{/if}
      </button>
    </section>
  {/if}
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
  .cast {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  h3 {
    font-size: 13px;
    font-weight: 600;
    color: var(--fj-muted);
    letter-spacing: 0;
    padding-left: 4px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 52px;
    padding: 0 14px;
    border: 0;
    border-radius: 16px;
    background: color-mix(in srgb, var(--fj-text) 5%, transparent);
    text-align: left;
    font-weight: 600;
  }
  .row.on {
    background: var(--fj-tint);
  }
  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .stop {
    font-size: 14px;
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
